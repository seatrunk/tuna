#include "tuna/state.h"

#include <stdio.h>

#include "check_private.h"
#include "plan_private.h"
#include "tuna/validate.h"

typedef struct id_index {
    uint32_t *slots;
    size_t count;
} id_index;

/* Identifiers can repeat in a malformed plan. Writes always target the first
 * occurrence, including when a dependency refers to a repeated identifier. */
static size_t id_slot(const tuna_plan *plan, const id_index *index, tuna_slice id) {
    size_t slot = (size_t)(tuna_hash(id, 0) % index->count);
    while (index->slots[slot] != 0 && !tuna_slice_equal(plan->tasks[index->slots[slot] - 1].id, id)) {
        if (++slot == index->count) {
            slot = 0;
        }
    }
    return slot;
}

static tuna_result index_ids(tuna_plan *plan, id_index *index) {
    uint32_t i;
    if (!tuna_size_multiply(plan->count, 2, &index->count) ||
        !tuna_size_add(index->count, 1, &index->count)) {
        return TUNA_ERROR_MEMORY;
    }
    index->slots = tuna_arena_zeroed(plan->arena, index->count, sizeof(*index->slots));
    if (index->slots == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    for (i = 0; i < plan->count; i++) {
        size_t slot = id_slot(plan, index, plan->tasks[i].id);
        if (index->slots[slot] == 0) {
            index->slots[slot] = i + 1;
        }
    }
    return TUNA_OK;
}

static tuna_task *find(tuna_plan *plan, const id_index *index, tuna_slice id) {
    uint32_t i;
    if (index != NULL && index->slots != NULL) {
        uint32_t entry = index->slots[id_slot(plan, index, id)];
        return entry == 0 ? NULL : &plan->tasks[entry - 1];
    }
    for (i = 0; i < plan->count; i++) {
        if (tuna_slice_equal(plan->tasks[i].id, id)) {
            return &plan->tasks[i];
        }
    }
    return NULL;
}

static tuna_result failure(tuna_arena *arena, tuna_errors *errors, const char *code, tuna_slice id,
                           const tuna_slice *detail, size_t count) {
    tuna_slice parts[9];
    tuna_slice message;
    if (count > sizeof(parts) / sizeof(*parts) - 3) {
        return TUNA_ERROR_INPUT;
    }
    parts[0] = TUNA_SLICE("task ");
    if (tuna_quote(arena, id, &parts[1]) != TUNA_OK) {
        return TUNA_ERROR_MEMORY;
    }
    parts[2] = TUNA_SLICE(": ");
    memcpy(parts + 3, detail, count * sizeof(*detail));
    if (tuna_join(arena, parts, count + 3, &message) != TUNA_OK) {
        return TUNA_ERROR_MEMORY;
    }
    return tuna_error_add(arena, errors, code, id, message);
}

static tuna_result transition_error(tuna_arena *arena, tuna_errors *errors, const tuna_request *request,
                                    const tuna_task *task) {
    tuna_slice parts[2];
    char prefix[80];
    if (request->action == TUNA_START) {
        parts[0] = TUNA_SLICE("cannot start from status ");
    } else if (request->action == TUNA_REOPEN) {
        parts[0] = TUNA_SLICE("cannot reopen from status ");
    } else {
        int n = snprintf(prefix, sizeof(prefix), "cannot record kind %d from status ", (int)request->action);
        if (n < 0 || (size_t)n >= sizeof(prefix)) {
            return TUNA_ERROR_INPUT;
        }
        parts[0] = tuna_slice_make(prefix, (size_t)n);
    }
    if (tuna_quote(arena, tuna_task_string(task, TUNA_FIELD_STATUS), &parts[1]) != TUNA_OK) {
        return TUNA_ERROR_MEMORY;
    }
    return failure(arena, errors, "INVALID_TRANSITION", request->id, parts, 2);
}

static tuna_result check_dependencies(tuna_plan *plan, const tuna_task *task, tuna_errors *errors) {
    tuna_list deps = tuna_task_list(task, TUNA_FIELD_DEPENDS_ON);
    tuna_arena_mark mark = tuna_arena_position(plan->arena);
    id_index index = {0};
    size_t count = 0;
    tuna_slice *parts = NULL;
    uint32_t i;
    if (deps.count > 1 && index_ids(plan, &index) != TUNA_OK) {
        return TUNA_ERROR_MEMORY;
    }
    for (i = 0; i < deps.count; i++) {
        const tuna_task *dep = find(plan, &index, deps.items[i]);
        if (dep != NULL && dep->status == TUNA_DONE) {
            continue;
        }
        if (parts == NULL) {
            size_t capacity;
            if (!tuna_size_multiply(deps.count - i, 2, &capacity)) {
                return TUNA_ERROR_MEMORY;
            }
            parts = tuna_arena_array(plan->arena, capacity, sizeof(*parts));
            if (parts == NULL) {
                return TUNA_ERROR_MEMORY;
            }
            parts[count++] = TUNA_SLICE("dependencies not done: ");
        } else {
            parts[count++] = TUNA_SLICE(", ");
        }
        if (tuna_quote(plan->arena, deps.items[i], &parts[count++]) != TUNA_OK) {
            return TUNA_ERROR_MEMORY;
        }
    }
    if (count != 0) {
        tuna_slice detail;
        if (tuna_join(plan->arena, parts, count, &detail) != TUNA_OK) {
            return TUNA_ERROR_MEMORY;
        }
        return failure(plan->arena, errors, "UNMET_DEPENDENCIES", task->id, &detail, 1);
    }
    tuna_arena_release(plan->arena, mark);
    return TUNA_OK;
}

static bool active(tuna_status status) {
    return status == TUNA_RUNNING || status == TUNA_IN_REVIEW;
}

static tuna_result invalid_field(tuna_plan *plan, const tuna_task *task, const char *reason, const char **error) {
    tuna_slice parts[] = {TUNA_SLICE("task "), {0}, TUNA_SLICE(": "), tuna_slice_text(reason), TUNA_SLICE("\0")};
    tuna_slice message;
    if (tuna_quote(plan->arena, task->id, &parts[1]) != TUNA_OK ||
        tuna_join(plan->arena, parts, sizeof(parts) / sizeof(*parts), &message) != TUNA_OK) {
        return TUNA_ERROR_MEMORY;
    }
    *error = message.ptr;
    return TUNA_ERROR_INPUT;
}

/* Validate the inputs to this start before the tolerant list accessors can
 * turn malformed fields into empty lists. Scan each relevant path once,
 * including active scopes when the candidate's own list is empty. */
static tuna_result check_start_inputs(tuna_plan *plan, const tuna_task *task, const char **error) {
    tuna_field dependencies = tuna_task_field(task, TUNA_FIELD_DEPENDS_ON);
    uint32_t i;
    if (dependencies.present && !dependencies.valid) {
        return invalid_field(plan, task, "depends_on must be an array of strings or null", error);
    }
    for (i = 0; i < plan->count; i++) {
        const tuna_task *row = &plan->tasks[i];
        tuna_field field;
        tuna_list paths;
        uint32_t j;
        if (row != task && !active(row->status)) {
            continue;
        }
        field = tuna_task_field(row, TUNA_FIELD_FILES_SCOPE);
        if (!field.is_array) {
            return invalid_field(plan, row, "files_scope must be an array", error);
        }
        paths = tuna_task_entries(row, TUNA_FIELD_FILES_SCOPE);
        /* [] is unambiguous for collision checks, even though validate
         * requires a nonempty scope. */
        if (paths.count != 0 && !field.valid) {
            return invalid_field(plan, row, "files_scope entries must be strings", error);
        }
        for (j = 0; j < paths.count; j++) {
            if (tuna_classify_path(paths.items[j]) == TUNA_PATH_INVALID) {
                return invalid_field(plan, row, "files_scope contains an invalid path", error);
            }
        }
    }
    return TUNA_OK;
}

static tuna_result check_scopes(tuna_plan *plan, const tuna_task *task, tuna_errors *errors) {
    uint32_t i;
    if (tuna_task_list(task, TUNA_FIELD_FILES_SCOPE).count == 0) {
        return TUNA_OK;
    }
    for (i = 0; i < plan->count; i++) {
        const tuna_task *other = &plan->tasks[i];
        tuna_arena_mark mark;
        tuna_slice a;
        tuna_slice b;
        bool overlaps;
        tuna_result result;
        if (other == task || !active(other->status) || tuna_task_list(other, TUNA_FIELD_FILES_SCOPE).count == 0) {
            continue;
        }
        mark = tuna_arena_position(plan->arena);
        result = tuna_collides(plan->arena, task, other, &overlaps, &a, &b);
        if (result != TUNA_OK) {
            return result;
        }
        if (overlaps) {
            tuna_slice parts[6];
            parts[0] = TUNA_SLICE("scope ");
            parts[2] = TUNA_SLICE(" collides with task ");
            parts[4] = TUNA_SLICE(" scope ");
            if (tuna_quote(plan->arena, a, &parts[1]) != TUNA_OK ||
                tuna_quote(plan->arena, other->id, &parts[3]) != TUNA_OK ||
                tuna_quote(plan->arena, b, &parts[5]) != TUNA_OK) {
                return TUNA_ERROR_MEMORY;
            }
            return failure(plan->arena, errors, "SCOPE_COLLISION", task->id, parts, 6);
        }
        tuna_arena_release(plan->arena, mark);
    }
    return TUNA_OK;
}

static bool allowed(tuna_action action, tuna_status status) {
    switch (action) {
        case TUNA_START: return status == TUNA_PENDING;
        case TUNA_REVIEW: return active(status);
        case TUNA_SUCCESS: return active(status) || status == TUNA_DONE;
        case TUNA_BLOCK: return active(status) || status == TUNA_PENDING || status == TUNA_BLOCKED;
        case TUNA_FAIL: return active(status);
        case TUNA_REOPEN: return status == TUNA_BLOCKED;
        default: return false;
    }
}

static bool unchanged(tuna_action action, tuna_status status) {
    return (action == TUNA_REVIEW && status == TUNA_IN_REVIEW) ||
           (action == TUNA_SUCCESS && status == TUNA_DONE) ||
           (action == TUNA_BLOCK && status == TUNA_BLOCKED);
}

/* Reserve all replacement scalars before mutating anything. A failed
 * validation, overflow or allocation must leave every member untouched. */
typedef struct replacements {
    yyjson_val status;
    yyjson_val tier;
    yyjson_val attempts;
    yyjson_val reason;
    yyjson_val timestamp;
    tuna_reopen_entry entry;
} replacements;

static void set_member(tuna_task *task, tuna_field_name name, yyjson_val *replacement) {
    tuna_member *member = &task->data->fields[name];
    member->value = replacement;
    member->raw.length = 0;
    member->raw.offset = 0;
}

static void set_string(tuna_task *task, tuna_field_name name, yyjson_val *value, tuna_slice text) {
    (void)yyjson_set_strn(value, text.ptr == NULL ? "" : text.ptr, text.len);
    set_member(task, name, value);
}

static void set_status(tuna_task *task, replacements *values, tuna_status status) {
    set_string(task, TUNA_FIELD_STATUS, &values->status, tuna_status_names[status]);
    task->status = status;
}

static void fail_task(tuna_task *task, const tuna_request *request, replacements *values,
                      int64_t attempts, bool escalate) {
    tuna_slice tier = tuna_task_string(task, TUNA_FIELD_TIER);
    (void)yyjson_set_sint(&values->attempts, attempts);
    set_member(task, TUNA_FIELD_ATTEMPTS, &values->attempts);
    if (tuna_slice_equal(tier, TUNA_SLICE("low"))) {
        set_string(task, TUNA_FIELD_TIER, &values->tier, TUNA_SLICE("medium"));
    } else if (tuna_slice_equal(tier, TUNA_SLICE("medium"))) {
        set_string(task, TUNA_FIELD_TIER, &values->tier, TUNA_SLICE("high"));
    }
    set_member(task, TUNA_FIELD_STARTED_AT, NULL);
    if (request->has_reason) {
        set_string(task, TUNA_FIELD_LAST_ERROR, &values->reason, request->reason);
    }
    if (escalate) {
        if (request->has_reason) {
            set_member(task, TUNA_FIELD_BLOCKED_REASON, &values->reason);
        } else {
            set_string(task, TUNA_FIELD_BLOCKED_REASON, &values->reason, TUNA_SLICE("max_attempts reached"));
        }
    }
    set_status(task, values, escalate ? TUNA_BLOCKED : TUNA_PENDING);
}

static void reopen_task(tuna_task *task, const tuna_request *request, replacements *values,
                        int64_t extra, int64_t new_limit) {
    tuna_reopen_entry *entry = &values->entry;
    entry->at = request->now;
    entry->reason = request->reason;
    entry->previous = tuna_task_string(task, TUNA_FIELD_BLOCKED_REASON);
    entry->extra = extra;
    if (task->data->last_entry == NULL) {
        task->data->first_entry = entry;
    } else {
        task->data->last_entry->next = entry;
    }
    task->data->last_entry = entry;
    set_status(task, values, TUNA_PENDING);
    set_member(task, TUNA_FIELD_BLOCKED_REASON, NULL);
    set_member(task, TUNA_FIELD_STARTED_AT, NULL);
    if (extra != 0) {
        (void)yyjson_set_sint(&values->attempts, new_limit);
        set_member(task, TUNA_FIELD_MAX_ATTEMPTS, &values->attempts);
    }
}

static tuna_result apply_change(tuna_plan *plan, const tuna_request *request, tuna_task *task,
                                tuna_change *change, const char **error) {
    replacements *values;
    int64_t attempts = 0;
    int64_t limit = 0;
    int64_t extra = 0;
    bool escalate = false;
    if (request->action == TUNA_FAIL || request->action == TUNA_REOPEN) {
        tuna_field field = tuna_task_field(task, TUNA_FIELD_ATTEMPTS);
        if (field.present && !field.valid) {
            return invalid_field(plan, task, "attempts must be a nonnegative 64-bit integer", error);
        }
        attempts = tuna_task_attempts(task);
        limit = tuna_task_max_attempts(task, plan);
    }
    if (request->action == TUNA_FAIL && attempts == INT64_MAX) {
        *error = "attempts exceeds integer range";
        return TUNA_ERROR_INPUT;
    }
    if (request->action == TUNA_REOPEN) {
        tuna_field history = tuna_task_field(task, TUNA_FIELD_REOPEN_HISTORY);
        if (history.present && !history.valid) {
            *error = "reopen_history must be an array of objects";
            return TUNA_ERROR_INPUT;
        }
        if (request->has_extra && (request->extra_attempts < 1 || request->extra_attempts > 1000000)) {
            *error = "invalid extra attempts";
            return TUNA_ERROR_INPUT;
        }
        extra = request->has_extra ? request->extra_attempts : attempts >= limit ? 1 : 0;
        if (attempts > limit) {
            limit = attempts;
        }
        if (extra > INT64_MAX - limit) {
            *error = "max_attempts exceeds integer range";
            return TUNA_ERROR_INPUT;
        }
    }
    values = tuna_arena_zeroed(plan->arena, 1, sizeof(*values));
    if (values == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    switch (request->action) {
        case TUNA_START:
            set_status(task, values, TUNA_RUNNING);
            set_string(task, TUNA_FIELD_STARTED_AT, &values->timestamp, request->now);
            break;
        case TUNA_REVIEW:
            set_status(task, values, TUNA_IN_REVIEW);
            break;
        case TUNA_SUCCESS:
            set_status(task, values, TUNA_DONE);
            break;
        case TUNA_BLOCK:
            set_status(task, values, TUNA_BLOCKED);
            set_string(task, TUNA_FIELD_BLOCKED_REASON, &values->reason, request->reason);
            set_member(task, TUNA_FIELD_STARTED_AT, NULL);
            escalate = true;
            break;
        case TUNA_FAIL:
            attempts++;
            escalate = attempts >= limit;
            fail_task(task, request, values, attempts, escalate);
            break;
        case TUNA_REOPEN:
            reopen_task(task, request, values, extra, limit + extra);
            break;
        default:
            return TUNA_ERROR_INPUT;
    }
    change->task = task;
    change->changed = true;
    change->escalate = escalate;
    return TUNA_OK;
}

static tuna_result apply_request(tuna_plan *plan, const tuna_request *request, tuna_change *change,
                                 tuna_errors *errors, const char **error) {
    tuna_task *task;
    tuna_result result;
    size_t initial_count = errors->count;
    memset(change, 0, sizeof(*change));
    task = find(plan, NULL, request->id);
    if (task == NULL) {
        tuna_slice detail = TUNA_SLICE("not found");
        return failure(plan->arena, errors, "TASK_NOT_FOUND", request->id, &detail, 1);
    }
    if (!allowed(request->action, task->status)) {
        return transition_error(plan->arena, errors, request, task);
    }
    if (unchanged(request->action, task->status)) {
        change->task = task;
        change->escalate = request->action == TUNA_BLOCK;
        return TUNA_OK;
    }
    if (request->action == TUNA_START) {
        result = check_start_inputs(plan, task, error);
        if (result != TUNA_OK) {
            return result;
        }
        result = check_dependencies(plan, task, errors);
        if (result != TUNA_OK || errors->count != initial_count) {
            return result;
        }
        result = check_scopes(plan, task, errors);
        if (result != TUNA_OK || errors->count != initial_count) {
            return result;
        }
    }
    return apply_change(plan, request, task, change, error);
}

tuna_result tuna_state_apply(tuna_plan *plan, const tuna_request *request, tuna_change *change,
                             tuna_errors *errors, const char **error) {
    const char *detail = NULL;
    tuna_result result = apply_request(plan, request, change, errors, &detail);
    if (error != NULL) {
        if (result != TUNA_OK && detail == NULL) {
            detail = result == TUNA_ERROR_MEMORY ? "out of memory" : "invalid state change";
        }
        *error = detail;
    }
    return result;
}
