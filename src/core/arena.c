#include "tuna/arena.h"

#include <stdlib.h>

#include "tuna/fault.h"

#define TUNA_ARENA_ALIGNMENT ((size_t)16)
#define TUNA_ARENA_HEADER ((size_t)32)
#define TUNA_ARENA_FIRST_BLOCK ((size_t)64 * 1024)
#define TUNA_ARENA_MAX_STEP ((size_t)64 * 1024 * 1024)

struct tuna_arena_block {
    tuna_arena_block *previous;
    size_t capacity;
    size_t used;
};

_Static_assert(sizeof(struct tuna_arena_block) <= 32, "arena header must fit its reserved space");

static char *block_data(tuna_arena_block *block) {
    return (char *)block + TUNA_ARENA_HEADER;
}

static bool round_up(size_t size, size_t *result) {
    size_t padded;
    if (!tuna_size_add(size, TUNA_ARENA_ALIGNMENT - 1, &padded)) {
        return false;
    }
    *result = padded & ~(TUNA_ARENA_ALIGNMENT - 1);
    return true;
}

void tuna_arena_init(tuna_arena *arena, size_t limit) {
    memset(arena, 0, sizeof(*arena));
    arena->limit = limit;
    arena->next_capacity = TUNA_ARENA_FIRST_BLOCK;
}

static void free_block(tuna_arena *arena, tuna_arena_block *block) {
    arena->reserved -= block->capacity + TUNA_ARENA_HEADER;
    arena->stats.reserved = arena->reserved;
    free(block);
}

void tuna_arena_destroy(tuna_arena *arena) {
    while (arena->head != NULL) {
        tuna_arena_block *previous = arena->head->previous;
        free_block(arena, arena->head);
        arena->head = previous;
    }
    if (arena->spare != NULL) {
        free_block(arena, arena->spare);
        arena->spare = NULL;
    }
}

static bool push_block(tuna_arena *arena, size_t size) {
    tuna_arena_block *block;
    size_t available;
    size_t capacity = size;
    if (arena->spare != NULL && arena->spare->capacity >= size) {
        block = arena->spare;
        arena->spare = NULL;
        block->used = 0;
        block->previous = arena->head;
        arena->head = block;
        return true;
    }
    if (arena->spare != NULL) {
        free_block(arena, arena->spare);
        arena->spare = NULL;
    }
    available = arena->limit > arena->reserved ? arena->limit - arena->reserved : 0;
    if (available < TUNA_ARENA_HEADER || size > available - TUNA_ARENA_HEADER) {
        arena->limit_reached = true;
        return false;
    }
#ifndef TUNA_ARENA_ISOLATED
    if (arena->next_capacity > capacity) {
        capacity = arena->next_capacity;
    }
    if (capacity > available - TUNA_ARENA_HEADER) {
        capacity = size;
    }
    if (arena->next_capacity < TUNA_ARENA_MAX_STEP) {
        arena->next_capacity *= 2;
    }
#endif
    block = malloc(capacity + TUNA_ARENA_HEADER);
    if (block == NULL) {
        return false;
    }
    block->previous = arena->head;
    block->capacity = capacity;
    block->used = 0;
    arena->head = block;
    arena->reserved += capacity + TUNA_ARENA_HEADER;
    arena->stats.reserved = arena->reserved;
    if (arena->stats.reserved > arena->stats.peak_reserved) {
        arena->stats.peak_reserved = arena->stats.reserved;
    }
    arena->stats.blocks++;
    return true;
}

void *tuna_arena_alloc(tuna_arena *arena, size_t size) {
    size_t rounded;
    char *result;
    if (TUNA_FAULT(TUNA_FAULT_ALLOC)) {
        return NULL;
    }
    if (size == 0) {
        size = 1;
    }
#ifdef TUNA_ARENA_ISOLATED
    rounded = size;
    if (!push_block(arena, size)) {
        return NULL;
    }
#else
    if (!round_up(size, &rounded)) {
        arena->limit_reached = true;
        return NULL;
    }
    if (arena->head == NULL || rounded > arena->head->capacity - arena->head->used) {
        if (!push_block(arena, rounded)) {
            return NULL;
        }
    }
#endif
    result = block_data(arena->head) + arena->head->used;
    arena->head->used += rounded;
    arena->stats.requested += size;
    arena->stats.used += rounded;
    arena->stats.allocations++;
    return result;
}

void *tuna_arena_array(tuna_arena *arena, size_t count, size_t size) {
    size_t bytes;
    if (!tuna_size_multiply(count, size, &bytes)) {
        arena->limit_reached = true;
        return NULL;
    }
    return tuna_arena_alloc(arena, bytes);
}

void *tuna_arena_zeroed(tuna_arena *arena, size_t count, size_t size) {
    void *result = tuna_arena_array(arena, count, size);
    if (result != NULL) {
        memset(result, 0, count * size);
    }
    return result;
}

void *tuna_arena_resize(tuna_arena *arena, void *ptr, size_t old_size, size_t new_size) {
    void *result;
    if (ptr == NULL) {
        return tuna_arena_alloc(arena, new_size);
    }
    if (new_size <= old_size) {
        return ptr;
    }
#ifndef TUNA_ARENA_ISOLATED
    {
        size_t old_rounded;
        size_t new_rounded;
        tuna_arena_block *head = arena->head;
        if (!round_up(old_size == 0 ? 1 : old_size, &old_rounded) || !round_up(new_size, &new_rounded)) {
            arena->limit_reached = true;
            return NULL;
        }
        if (head->used >= old_rounded && (char *)ptr == block_data(head) + (head->used - old_rounded) &&
            new_rounded - old_rounded <= head->capacity - head->used) {
            if (TUNA_FAULT(TUNA_FAULT_ALLOC)) {
                return NULL;
            }
            head->used += new_rounded - old_rounded;
            arena->stats.requested += new_size - old_size;
            arena->stats.used += new_rounded - old_rounded;
            return ptr;
        }
    }
#endif
    result = tuna_arena_alloc(arena, new_size);
    if (result != NULL) {
        memcpy(result, ptr, old_size);
    }
    return result;
}

char *tuna_arena_text(tuna_arena *arena, tuna_slice value) {
    size_t size;
    char *result;
    if (!tuna_size_add(value.len, 1, &size)) {
        return NULL;
    }
    result = tuna_arena_alloc(arena, size);
    if (result == NULL) {
        return NULL;
    }
    if (value.len > 0) {
        memcpy(result, value.ptr, value.len);
    }
    result[value.len] = '\0';
    return result;
}

tuna_arena_mark tuna_arena_position(const tuna_arena *arena) {
    tuna_arena_mark mark;
    mark.block = arena->head;
    mark.used = arena->head == NULL ? 0 : arena->head->used;
    return mark;
}

void tuna_arena_release(tuna_arena *arena, tuna_arena_mark mark) {
    while (arena->head != mark.block) {
        tuna_arena_block *block = arena->head;
        arena->head = block->previous;
#ifndef TUNA_ARENA_ISOLATED
        if (arena->spare == NULL) {
            arena->spare = block;
            continue;
        }
        if (arena->spare->capacity < block->capacity) {
            tuna_arena_block *smaller = arena->spare;
            arena->spare = block;
            block = smaller;
        }
#endif
        free_block(arena, block);
    }
    if (arena->head != NULL) {
        arena->head->used = mark.used;
    }
}
