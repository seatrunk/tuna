#ifndef TUNA_PLAN_H
#define TUNA_PLAN_H

#include "tuna/arena.h"
#include "yyjson.h"

typedef enum tuna_field_name {
    TUNA_FIELD_ID,
    TUNA_FIELD_DEPENDS_ON,
    TUNA_FIELD_FILES_SCOPE,
    TUNA_FIELD_VERIFICATION,
    TUNA_FIELD_STATUS,
    TUNA_FIELD_ATTEMPTS,
    TUNA_FIELD_TIER,
    TUNA_FIELD_STARTED_AT,
    TUNA_FIELD_LAST_ERROR,
    TUNA_FIELD_BLOCKED_REASON,
    TUNA_FIELD_MAX_ATTEMPTS,
    TUNA_FIELD_REOPEN_HISTORY,
    TUNA_FIELD_SPEC_ID,
    TUNA_FIELD_TASKS
} tuna_field_name;

typedef enum tuna_status {
    TUNA_PENDING,
    TUNA_RUNNING,
    TUNA_IN_REVIEW,
    TUNA_DONE,
    TUNA_BLOCKED,
    TUNA_INVALID_STATUS
} tuna_status;

/* value is a borrowed scalar or original container. Appended history entries
 * are streamed separately so edits never clone the original history array. */
typedef struct tuna_field {
    bool present;
    bool valid;
    yyjson_val *value;
    bool is_array;
} tuna_field;

typedef struct tuna_list {
    const tuna_slice *items;
    uint32_t count;
} tuna_list;

typedef struct tuna_error {
    const char *code;
    tuna_slice task_id;
    tuna_slice message;
} tuna_error;

typedef struct tuna_errors {
    tuna_error *items;
    size_t count;
    size_t capacity;
} tuna_errors;

typedef struct tuna_plan_data tuna_plan_data;
typedef struct tuna_task_data tuna_task_data;

typedef struct tuna_task {
    tuna_task_data *data;
    tuna_slice id;
    tuna_status status;
} tuna_task;

typedef struct tuna_plan {
    tuna_task *tasks;
    uint32_t count;
    tuna_arena *arena;
    tuna_plan_data *data;
} tuna_plan;

/* Input and arena must outlive the plan and all borrowed fields. */
tuna_result tuna_plan_parse(tuna_arena *arena, tuna_slice data, tuna_plan *plan, const char **error);
tuna_field tuna_plan_field(const tuna_plan *plan, tuna_field_name name);
tuna_field tuna_task_field(const tuna_task *task, tuna_field_name name);
bool tuna_task_is_object(const tuna_task *task);
tuna_slice tuna_spec_id(const tuna_plan *plan);
int64_t tuna_max_attempts(const tuna_plan *plan);
int64_t tuna_task_max_attempts(const tuna_task *task, const tuna_plan *plan);
int64_t tuna_task_attempts(const tuna_task *task);
tuna_slice tuna_task_string(const tuna_task *task, tuna_field_name name);
tuna_slice tuna_task_id(const tuna_task *task);
tuna_slice tuna_task_verification(const tuna_task *task);
tuna_status tuna_task_status(const tuna_task *task);

/* List is empty if malformed. Entries retains each non-string as a NULL slice. */
tuna_list tuna_task_list(const tuna_task *task, tuna_field_name name);
tuna_list tuna_task_entries(const tuna_task *task, tuna_field_name name);
tuna_slice tuna_task_scope_raw(const tuna_task *task, uint32_t index);

/* The error list starts zeroed and borrows task_id, code and message. */
tuna_result tuna_error_add(tuna_arena *arena, tuna_errors *errors, const char *code,
                           tuna_slice task_id, tuna_slice message);
tuna_result tuna_join(tuna_arena *arena, const tuna_slice *items, size_t count, tuna_slice *out);

#endif
