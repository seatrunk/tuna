#ifndef TUNA_BASE_H
#define TUNA_BASE_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>

#ifndef TUNA_MAX_INPUT_BYTES
#define TUNA_MAX_INPUT_BYTES ((size_t)256 * 1024 * 1024)
#endif

#ifndef TUNA_MAX_MEMORY_BYTES
#define TUNA_MAX_MEMORY_BYTES (SIZE_MAX / 2 < UINT64_C(8589934592) ? SIZE_MAX / 2 : (size_t)UINT64_C(8589934592))
#endif

#define TUNA_MAX_JSON_DEPTH 10000
#define TUNA_NONE UINT32_MAX

typedef enum tuna_result {
    TUNA_OK = 0,
    TUNA_ERROR_MEMORY,
    TUNA_ERROR_INPUT,
    TUNA_ERROR_IO
} tuna_result;

typedef struct tuna_slice {
    const char *ptr;
    size_t len;
} tuna_slice;

#define TUNA_SLICE_INIT(text) {(text), sizeof(text) - 1u}
#define TUNA_SLICE(text) ((tuna_slice)TUNA_SLICE_INIT(text))

static inline tuna_slice tuna_slice_make(const char *ptr, size_t len) {
    tuna_slice value;
    value.ptr = ptr;
    value.len = len;
    return value;
}

static inline tuna_slice tuna_slice_text(const char *text) {
    return tuna_slice_make(text, strlen(text));
}

static inline bool tuna_slice_equal(tuna_slice a, tuna_slice b) {
    return a.len == b.len && (a.len == 0 || memcmp(a.ptr, b.ptr, a.len) == 0);
}

static inline int tuna_slice_compare(tuna_slice a, tuna_slice b) {
    size_t shared = a.len < b.len ? a.len : b.len;
    int order = shared == 0 ? 0 : memcmp(a.ptr, b.ptr, shared);
    if (order != 0) {
        return order;
    }
    return a.len < b.len ? -1 : a.len > b.len ? 1 : 0;
}

static inline bool tuna_slice_has_prefix(tuna_slice value, tuna_slice prefix) {
    return value.len >= prefix.len && (prefix.len == 0 || memcmp(value.ptr, prefix.ptr, prefix.len) == 0);
}

static inline bool tuna_size_add(size_t a, size_t b, size_t *result) {
    if (a > SIZE_MAX - b) {
        return false;
    }
    *result = a + b;
    return true;
}

static inline bool tuna_size_multiply(size_t a, size_t b, size_t *result) {
    if (b != 0 && a > SIZE_MAX / b) {
        return false;
    }
    *result = a * b;
    return true;
}

typedef int (*tuna_compare_u32)(const void *context, uint32_t a, uint32_t b);

void tuna_sort_u32(uint32_t *values, uint32_t *scratch, size_t count, tuna_compare_u32 compare, const void *context);
uint64_t tuna_hash(tuna_slice value, uint64_t seed);

#endif
