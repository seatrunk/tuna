#ifndef TUNA_ARENA_H
#define TUNA_ARENA_H

#include "tuna/base.h"

typedef struct tuna_arena_stats {
    uint64_t requested;
    uint64_t used;
    uint64_t reserved;
    uint64_t peak_reserved;
    uint64_t allocations;
    uint64_t blocks;
} tuna_arena_stats;

typedef struct tuna_arena_block tuna_arena_block;

typedef struct tuna_arena {
    tuna_arena_block *head;
    tuna_arena_block *spare;
    size_t limit;
    size_t reserved;
    size_t next_capacity;
    bool limit_reached;
    tuna_arena_stats stats;
} tuna_arena;

typedef struct tuna_arena_mark {
    tuna_arena_block *block;
    size_t used;
} tuna_arena_mark;

void tuna_arena_init(tuna_arena *arena, size_t limit);
void tuna_arena_destroy(tuna_arena *arena);
void *tuna_arena_alloc(tuna_arena *arena, size_t size);
void *tuna_arena_array(tuna_arena *arena, size_t count, size_t size);
void *tuna_arena_zeroed(tuna_arena *arena, size_t count, size_t size);
void *tuna_arena_resize(tuna_arena *arena, void *ptr, size_t old_size, size_t new_size);
char *tuna_arena_text(tuna_arena *arena, tuna_slice value);
tuna_arena_mark tuna_arena_position(const tuna_arena *arena);
void tuna_arena_release(tuna_arena *arena, tuna_arena_mark mark);

#endif
