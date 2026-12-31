#include "tuna/plan.h"

#include "plan_private.h"

const tuna_slice tuna_field_names[TUNA_FIELD_TASKS + 1] = {
    TUNA_SLICE_INIT("id"),             TUNA_SLICE_INIT("depends_on"),  TUNA_SLICE_INIT("files_scope"),
    TUNA_SLICE_INIT("verification"),   TUNA_SLICE_INIT("status"),      TUNA_SLICE_INIT("attempts"),
    TUNA_SLICE_INIT("tier"),           TUNA_SLICE_INIT("started_at"),  TUNA_SLICE_INIT("last_error"),
    TUNA_SLICE_INIT("blocked_reason"), TUNA_SLICE_INIT("max_attempts"), TUNA_SLICE_INIT("reopen_history"),
    TUNA_SLICE_INIT("spec_id"),        TUNA_SLICE_INIT("tasks")
};

const tuna_slice tuna_status_names[TUNA_INVALID_STATUS] = {
    TUNA_SLICE_INIT("pending"), TUNA_SLICE_INIT("running"), TUNA_SLICE_INIT("in_review"),
    TUNA_SLICE_INIT("done"), TUNA_SLICE_INIT("blocked")
};

typedef struct layout {
    size_t entries;
    size_t scopes;
    size_t extras;
    size_t max_extras;
} layout;

typedef struct storage {
    tuna_slice *entries;
    tuna_span *scopes;
    tuna_extra *extras;
    tuna_extra *unsorted;
    uint32_t *order;
    uint32_t *scratch;
    const char *key_error;
} storage;

static tuna_status parse_status(tuna_slice text) {
    unsigned i;
    for (i = 0; i < TUNA_INVALID_STATUS; i++) {
        if (tuna_slice_equal(text, tuna_status_names[i])) {
            return (tuna_status)i;
        }
    }
    return TUNA_INVALID_STATUS;
}

static tuna_member *known(tuna_member *fields, bool root, tuna_slice key) {
    unsigned i;
    if (root) {
        if (tuna_slice_equal(key, tuna_field_names[TUNA_FIELD_SPEC_ID])) {
            return &fields[TUNA_FIELD_SPEC_ID];
        }
        if (tuna_slice_equal(key, tuna_field_names[TUNA_FIELD_TASKS])) {
            return &fields[TUNA_FIELD_TASKS];
        }
        if (tuna_slice_equal(key, tuna_field_names[TUNA_FIELD_MAX_ATTEMPTS])) {
            return &fields[TUNA_FIELD_MAX_ATTEMPTS];
        }
        return NULL;
    }
    for (i = 0; i <= TUNA_FIELD_REOPEN_HISTORY; i++) {
        if (tuna_slice_equal(key, tuna_field_names[i])) {
            return &fields[i];
        }
    }
    return NULL;
}

/* Size every variable-length column before allocating it. A duplicate known
 * field replaces its predecessor, including the length of a string list. */
static bool measure_object(yyjson_val *object, tuna_member *fields, bool root, layout *sizes) {
    yyjson_obj_iter iter = yyjson_obj_iter_with(object);
    yyjson_val *key;
    size_t extras = 0;
    while ((key = yyjson_obj_iter_next(&iter)) != NULL) {
        tuna_member *member = known(fields, root, tuna_json_string(key));
        if (member != NULL) {
            member->value = yyjson_obj_iter_get_val(key);
        } else {
            extras++;
        }
    }
    if (extras > sizes->max_extras) {
        sizes->max_extras = extras;
    }
    if (!root) {
        size_t deps = yyjson_arr_size(fields[TUNA_FIELD_DEPENDS_ON].value);
        size_t scopes = yyjson_arr_size(fields[TUNA_FIELD_FILES_SCOPE].value);
        if (!tuna_size_add(sizes->entries, deps, &sizes->entries) ||
            !tuna_size_add(sizes->entries, scopes, &sizes->entries) ||
            !tuna_size_add(sizes->scopes, scopes, &sizes->scopes)) {
            return false;
        }
    }
    return extras <= UINT32_MAX && tuna_size_add(sizes->extras, extras, &sizes->extras);
}

static bool allocate_storage(tuna_arena *arena, const layout *sizes, storage *pool, tuna_arena_mark *mark) {
    if (sizes->entries != 0) {
        pool->entries = tuna_arena_array(arena, sizes->entries, sizeof(*pool->entries));
        if (pool->entries == NULL) {
            return false;
        }
    }
    if (sizes->scopes != 0) {
        pool->scopes = tuna_arena_array(arena, sizes->scopes, sizeof(*pool->scopes));
        if (pool->scopes == NULL) {
            return false;
        }
    }
    if (sizes->extras != 0) {
        pool->extras = tuna_arena_array(arena, sizes->extras, sizeof(*pool->extras));
        if (pool->extras == NULL) {
            return false;
        }
    }
    *mark = tuna_arena_position(arena);
    if (sizes->max_extras != 0) {
        pool->unsorted = tuna_arena_array(arena, sizes->max_extras, sizeof(*pool->unsorted));
        pool->order = tuna_arena_array(arena, sizes->max_extras, sizeof(*pool->order));
        pool->scratch = tuna_arena_array(arena, sizes->max_extras, sizeof(*pool->scratch));
        if (pool->unsorted == NULL || pool->order == NULL || pool->scratch == NULL) {
            return false;
        }
    }
    return true;
}

static int compare_extra(const void *context, uint32_t a, uint32_t b) {
    const tuna_extra *entries = context;
    return tuna_slice_compare(tuna_json_string(entries[a].key), tuna_json_string(entries[b].key));
}

static bool read_object(tuna_slice input, size_t *cursor, yyjson_val *object, tuna_member *fields,
                        bool root, tuna_extras *extras, storage *pool) {
    yyjson_obj_iter iter = yyjson_obj_iter_with(object);
    yyjson_val *key;
    uint32_t count = 0;
    uint32_t i;
    size_t position = tuna_skip_separators(input, *cursor);
    if (position >= input.len || input.ptr[position] != '{') {
        return false;
    }
    position++;
    while ((key = yyjson_obj_iter_next(&iter)) != NULL) {
        tuna_slice name = tuna_json_string(key);
        tuna_member *member = known(fields, root, name);
        size_t start;
        tuna_span span;
        position = tuna_skip_separators(input, position);
        if (position >= input.len || input.ptr[position] != '"') {
            return false;
        }
        start = position;
        position = tuna_string_end(input, start);
        /* Repaired names can collapse into a single key during the stable
         * sort. Every repair inserts U+FFFD (EF BF BD), so only unknown names
         * containing its first byte need a second look at the source token. */
        if (member == NULL && memchr(name.ptr, 0xef, name.len) != NULL) {
            pool->key_error = tuna_key_error(tuna_slice_make(input.ptr + start, position - start), root);
            if (pool->key_error != NULL) {
                return false;
            }
        }
        if (!tuna_take_value(input, &position, &span)) {
            return false;
        }
        if (member != NULL) {
            member->raw = span;
        } else {
            pool->unsorted[count].key = key;
            pool->unsorted[count].raw = span;
            pool->order[count] = count;
            count++;
        }
    }
    position = tuna_skip_separators(input, position);
    if (position >= input.len || input.ptr[position] != '}') {
        return false;
    }
    *cursor = position + 1;
    if (count > 1) {
        tuna_sort_u32(pool->order, pool->scratch, count, compare_extra, pool->unsorted);
    }
    /* A stable sort leaves the last occurrence at the end of each run. */
    extras->items = pool->extras;
    for (i = 0; i < count; i++) {
        if (i + 1 < count && compare_extra(pool->unsorted, pool->order[i], pool->order[i + 1]) == 0) {
            continue;
        }
        *pool->extras++ = pool->unsorted[pool->order[i]];
        extras->count++;
    }
    return true;
}

static bool read_list(tuna_slice input, const tuna_member *member, tuna_list *list, bool *valid,
                      tuna_span **raw, storage *pool) {
    yyjson_arr_iter iter;
    yyjson_val *item;
    size_t cursor;
    if (!yyjson_is_arr(member->value)) {
        *valid = raw == NULL && yyjson_is_null(member->value);
        return true;
    }
    list->items = pool->entries;
    if (raw != NULL) {
        *raw = pool->scopes;
    }
    *valid = raw == NULL || yyjson_arr_size(member->value) != 0;
    cursor = (size_t)member->raw.offset + 1;
    iter = yyjson_arr_iter_with(member->value);
    while ((item = yyjson_arr_iter_next(&iter)) != NULL) {
        if (!yyjson_is_str(item)) {
            *valid = false;
        }
        *pool->entries++ = tuna_json_string(item);
        if (raw != NULL && !tuna_take_value(input, &cursor, pool->scopes++)) {
            return false;
        }
        list->count++;
    }
    return true;
}

static bool read_tasks(tuna_plan *plan, storage *pool) {
    tuna_plan_data *data = plan->data;
    tuna_member *tasks = &data->fields[TUNA_FIELD_TASKS];
    tuna_slice input = data->source;
    size_t position = (size_t)tasks->raw.offset + 1;
    yyjson_arr_iter iter;
    uint32_t i;
    if (plan->count == 0) {
        return true;
    }
    iter = yyjson_arr_iter_with(tasks->value);
    for (i = 0; i < plan->count; i++) {
        tuna_task *task = &plan->tasks[i];
        tuna_task_data *row = task->data;
        yyjson_val *item = yyjson_arr_iter_next(&iter);
        row->source = input.ptr;
        task->status = TUNA_INVALID_STATUS;
        if (!row->object) {
            if (!tuna_take_value(input, &position, &row->raw)) {
                return false;
            }
            continue;
        }
        if (!read_object(input, &position, item, row->fields, false, &row->extras, pool) ||
            !read_list(input, &row->fields[TUNA_FIELD_DEPENDS_ON], &row->dependencies,
                       &row->dependencies_valid, NULL, pool) ||
            !read_list(input, &row->fields[TUNA_FIELD_FILES_SCOPE], &row->scope,
                       &row->scope_valid, &row->scope_raw, pool)) {
            return false;
        }
        task->id = tuna_json_string(row->fields[TUNA_FIELD_ID].value);
        task->status = parse_status(tuna_json_string(row->fields[TUNA_FIELD_STATUS].value));
    }
    return true;
}

static tuna_result index_plan(tuna_plan *plan, const char **error) {
    tuna_plan_data *data = plan->data;
    yyjson_val *root = yyjson_doc_get_root(data->document);
    yyjson_val *tasks;
    layout sizes = {0};
    storage pool = {0};
    tuna_arena_mark mark;
    size_t position = 0;
    bool ok;
    if (!measure_object(root, data->fields, true, &sizes)) {
        return TUNA_ERROR_MEMORY;
    }
    tasks = data->fields[TUNA_FIELD_TASKS].value;
    if (yyjson_arr_size(tasks) > UINT32_MAX) {
        return TUNA_ERROR_INPUT;
    }
    plan->count = (uint32_t)yyjson_arr_size(tasks);
    if (plan->count != 0) {
        yyjson_arr_iter iter = yyjson_arr_iter_with(tasks);
        tuna_task_data *rows = tuna_arena_zeroed(plan->arena, plan->count, sizeof(*rows));
        uint32_t i;
        plan->tasks = tuna_arena_zeroed(plan->arena, plan->count, sizeof(*plan->tasks));
        if (rows == NULL || plan->tasks == NULL) {
            return TUNA_ERROR_MEMORY;
        }
        for (i = 0; i < plan->count; i++) {
            yyjson_val *item = yyjson_arr_iter_next(&iter);
            plan->tasks[i].data = rows + i;
            rows[i].object = yyjson_is_obj(item);
            if (rows[i].object && !measure_object(item, rows[i].fields, false, &sizes)) {
                return TUNA_ERROR_MEMORY;
            }
        }
    }
    if (!allocate_storage(plan->arena, &sizes, &pool, &mark)) {
        return TUNA_ERROR_MEMORY;
    }
    ok = read_object(data->source, &position, root, data->fields, true, &data->extras, &pool) &&
         read_tasks(plan, &pool);
    tuna_arena_release(plan->arena, mark);
    if (!ok) {
        *error = pool.key_error;
    }
    return ok ? TUNA_OK : TUNA_ERROR_INPUT;
}

tuna_result tuna_plan_parse(tuna_arena *arena, tuna_slice data, tuna_plan *plan, const char **error) {
    tuna_arena_mark mark = tuna_arena_position(arena);
    tuna_plan candidate = {0};
    yyjson_doc *document;
    const char *ignored;
    tuna_result result;
    if (error == NULL) {
        error = &ignored;
    }
    result = tuna_json_read(arena, data, &document, error);
    if (result != TUNA_OK) {
        tuna_arena_release(arena, mark);
        return result;
    }
    if (!yyjson_is_obj(yyjson_doc_get_root(document))) {
        *error = "plan root must be an object";
        tuna_arena_release(arena, mark);
        return TUNA_ERROR_INPUT;
    }
    candidate.arena = arena;
    candidate.data = tuna_arena_zeroed(arena, 1, sizeof(*candidate.data));
    if (candidate.data == NULL) {
        *error = "out of memory";
        tuna_arena_release(arena, mark);
        return TUNA_ERROR_MEMORY;
    }
    candidate.data->source = data;
    candidate.data->document = document;
    result = index_plan(&candidate, error);
    if (result != TUNA_OK) {
        if (*error == NULL) {
            *error = result == TUNA_ERROR_MEMORY ? "out of memory" : "invalid JSON structure";
        }
        tuna_arena_release(arena, mark);
        return result;
    }
    *plan = candidate;
    return TUNA_OK;
}

static tuna_field inspect(yyjson_val *value) {
    tuna_field field;
    field.present = value != NULL;
    field.valid = false;
    field.value = value;
    field.is_array = yyjson_is_arr(value);
    return field;
}

tuna_field tuna_plan_field(const tuna_plan *plan, tuna_field_name name) {
    tuna_field field;
    int64_t n;
    if (plan == NULL || plan->data == NULL ||
        (name != TUNA_FIELD_SPEC_ID && name != TUNA_FIELD_TASKS && name != TUNA_FIELD_MAX_ATTEMPTS)) {
        return inspect(NULL);
    }
    field = inspect(plan->data->fields[name].value);
    if (name == TUNA_FIELD_MAX_ATTEMPTS) {
        field.valid = tuna_json_integer(field.value, &n) && n > 0;
    } else {
        field.valid = name == TUNA_FIELD_SPEC_ID ? yyjson_is_str(field.value) : field.is_array;
    }
    return field;
}

static bool history_valid(yyjson_val *history) {
    yyjson_arr_iter iter;
    yyjson_val *entry;
    if (!yyjson_is_arr(history)) {
        return false;
    }
    iter = yyjson_arr_iter_with(history);
    while ((entry = yyjson_arr_iter_next(&iter)) != NULL) {
        if (!yyjson_is_obj(entry)) {
            return false;
        }
    }
    return true;
}

tuna_field tuna_task_field(const tuna_task *task, tuna_field_name name) {
    tuna_field field;
    tuna_slice text;
    int64_t n;
    if (!tuna_task_is_object(task) || (unsigned)name > TUNA_FIELD_REOPEN_HISTORY) {
        return inspect(NULL);
    }
    field = inspect(task->data->fields[name].value);
    switch (name) {
        case TUNA_FIELD_DEPENDS_ON:
            field.valid = task->data->dependencies_valid;
            break;
        case TUNA_FIELD_FILES_SCOPE:
            field.valid = task->data->scope_valid;
            break;
        case TUNA_FIELD_STATUS:
            field.valid = task->status != TUNA_INVALID_STATUS;
            break;
        case TUNA_FIELD_ATTEMPTS:
            field.valid = tuna_json_integer(field.value, &n) && n >= 0;
            break;
        case TUNA_FIELD_TIER:
            text = tuna_json_string(field.value);
            field.valid = tuna_slice_equal(text, TUNA_SLICE("low")) || tuna_slice_equal(text, TUNA_SLICE("medium")) ||
                          tuna_slice_equal(text, TUNA_SLICE("high"));
            break;
        case TUNA_FIELD_STARTED_AT:
            field.valid = tuna_json_utc_timestamp(tuna_json_string(field.value));
            break;
        case TUNA_FIELD_MAX_ATTEMPTS:
            field.valid = tuna_json_integer(field.value, &n) && n > 0;
            break;
        case TUNA_FIELD_REOPEN_HISTORY:
            if (task->data->first_entry != NULL) {
                field.is_array = true;
                field.present = true;
                field.valid = true;
            } else {
                field.valid = history_valid(field.value);
            }
            break;
        default:
            field.valid = yyjson_is_str(field.value);
            break;
    }
    return field;
}

bool tuna_task_is_object(const tuna_task *task) {
    return task != NULL && task->data != NULL && task->data->object;
}

tuna_slice tuna_spec_id(const tuna_plan *plan) {
    return tuna_json_string(tuna_plan_field(plan, TUNA_FIELD_SPEC_ID).value);
}

int64_t tuna_max_attempts(const tuna_plan *plan) {
    int64_t n;
    if (plan != NULL && plan->data != NULL &&
        tuna_json_integer(plan->data->fields[TUNA_FIELD_MAX_ATTEMPTS].value, &n) && n > 0) {
        return n;
    }
    return 3;
}

int64_t tuna_task_max_attempts(const tuna_task *task, const tuna_plan *plan) {
    int64_t n;
    if (tuna_task_is_object(task) &&
        tuna_json_integer(task->data->fields[TUNA_FIELD_MAX_ATTEMPTS].value, &n) && n > 0) {
        return n;
    }
    return tuna_max_attempts(plan);
}

int64_t tuna_task_attempts(const tuna_task *task) {
    int64_t n;
    if (tuna_task_is_object(task) && tuna_json_integer(task->data->fields[TUNA_FIELD_ATTEMPTS].value, &n)) {
        return n;
    }
    return 0;
}

tuna_slice tuna_task_string(const tuna_task *task, tuna_field_name name) {
    if (!tuna_task_is_object(task) || (unsigned)name > TUNA_FIELD_REOPEN_HISTORY) {
        return tuna_slice_make(NULL, 0);
    }
    return tuna_json_string(task->data->fields[name].value);
}

tuna_slice tuna_task_id(const tuna_task *task) {
    return task == NULL ? tuna_slice_make(NULL, 0) : task->id;
}

tuna_slice tuna_task_verification(const tuna_task *task) {
    return tuna_task_string(task, TUNA_FIELD_VERIFICATION);
}

tuna_status tuna_task_status(const tuna_task *task) {
    return task == NULL ? TUNA_INVALID_STATUS : task->status;
}

tuna_list tuna_task_entries(const tuna_task *task, tuna_field_name name) {
    tuna_list empty = {0};
    if (tuna_task_is_object(task)) {
        if (name == TUNA_FIELD_DEPENDS_ON) {
            return task->data->dependencies;
        }
        if (name == TUNA_FIELD_FILES_SCOPE) {
            return task->data->scope;
        }
    }
    return empty;
}

tuna_list tuna_task_list(const tuna_task *task, tuna_field_name name) {
    tuna_list empty = {0};
    return tuna_task_field(task, name).valid ? tuna_task_entries(task, name) : empty;
}

tuna_slice tuna_task_scope_raw(const tuna_task *task, uint32_t index) {
    if (!tuna_task_is_object(task) || index >= task->data->scope.count) {
        return tuna_slice_make(NULL, 0);
    }
    return tuna_span_slice(task->data->source, task->data->scope_raw[index]);
}

tuna_result tuna_error_add(tuna_arena *arena, tuna_errors *errors, const char *code,
                           tuna_slice task_id, tuna_slice message) {
    tuna_error *item;
    if (errors->count == errors->capacity) {
        size_t count = errors->capacity == 0 ? 8 : errors->capacity;
        size_t old_bytes;
        size_t bytes;
        tuna_error *items;
        if ((errors->capacity != 0 && !tuna_size_add(count, count, &count)) ||
            !tuna_size_multiply(errors->capacity, sizeof(*items), &old_bytes) ||
            !tuna_size_multiply(count, sizeof(*items), &bytes)) {
            return TUNA_ERROR_MEMORY;
        }
        items = tuna_arena_resize(arena, errors->items, old_bytes, bytes);
        if (items == NULL) {
            return TUNA_ERROR_MEMORY;
        }
        errors->items = items;
        errors->capacity = count;
    }
    item = &errors->items[errors->count++];
    item->code = code;
    item->task_id = task_id;
    item->message = message;
    return TUNA_OK;
}

tuna_result tuna_join(tuna_arena *arena, const tuna_slice *items, size_t count, tuna_slice *out) {
    size_t i;
    size_t length = 0;
    char *data;
    for (i = 0; i < count; i++) {
        if (!tuna_size_add(length, items[i].len, &length)) {
            return TUNA_ERROR_MEMORY;
        }
    }
    data = tuna_arena_alloc(arena, length);
    if (data == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    length = 0;
    for (i = 0; i < count; i++) {
        if (items[i].len != 0) {
            memcpy(data + length, items[i].ptr, items[i].len);
            length += items[i].len;
        }
    }
    *out = tuna_slice_make(data, length);
    return TUNA_OK;
}
