#ifndef TUNA_PLAN_PRIVATE_H
#define TUNA_PLAN_PRIVATE_H

#include "tuna/json.h"
#include "tuna/plan.h"

/* Offsets reference the unchanged input. Only newly written values lack a
 * source span. The document is immutable for the lifetime of the arena. */
typedef struct tuna_span {
    uint32_t offset;
    uint32_t length;
} tuna_span;

typedef struct tuna_member {
    yyjson_val *value;
    tuna_span raw;
} tuna_member;

typedef struct tuna_extra {
    yyjson_val *key;
    tuna_span raw;
} tuna_extra;

typedef struct tuna_extras {
    tuna_extra *items;
    uint32_t count;
} tuna_extras;

typedef struct tuna_reopen_entry {
    tuna_slice at;
    tuna_slice reason;
    tuna_slice previous;
    int64_t extra;
    struct tuna_reopen_entry *next;
} tuna_reopen_entry;

struct tuna_task_data {
    const char *source;
    tuna_span raw;
    tuna_member fields[TUNA_FIELD_REOPEN_HISTORY + 1];
    tuna_extras extras;
    tuna_list dependencies;
    tuna_list scope;
    tuna_span *scope_raw;
    tuna_reopen_entry *first_entry;
    tuna_reopen_entry *last_entry;
    bool object;
    bool dependencies_valid;
    bool scope_valid;
};

struct tuna_plan_data {
    tuna_slice source;
    yyjson_doc *document;
    tuna_member fields[TUNA_FIELD_TASKS + 1];
    tuna_extras extras;
};

static inline tuna_slice tuna_span_slice(const char *source, tuna_span span) {
    return tuna_slice_make(source + span.offset, span.length);
}

extern const tuna_slice tuna_field_names[TUNA_FIELD_TASKS + 1];
extern const tuna_slice tuna_status_names[TUNA_INVALID_STATUS];

/* Return the width of one valid UTF-8 scalar or zero on an invalid sequence. */
size_t tuna_decode_rune(const unsigned char *p, size_t remaining, uint32_t *rune);

/* Inspect the original quoted token before indexing a decoded member name. */
const char *tuna_key_error(tuna_slice token, bool root);

/* Token offsets for already validated data. Scanning strings skips complete
 * escape pairs, so whitespace, quotes and delimiters in a value stay intact. */
size_t tuna_string_end(tuna_slice input, size_t position);
size_t tuna_skip_separators(tuna_slice input, size_t position);
bool tuna_take_value(tuna_slice input, size_t *position, tuna_span *span);

#endif
