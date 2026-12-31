#include "tuna/validate.h"

#include "check_private.h"
#include "graph_private.h"

#define RETURN_IF_FAILED(call) do { \
    tuna_result call_result = (call); \
    if (call_result != TUNA_OK) { \
        return call_result; \
    } \
} while (0)

typedef struct diagnostics {
    tuna_arena *arena;
    tuna_errors *errors;
} diagnostics;

typedef struct scope_slot {
    tuna_slice path;
    uint32_t task;
    uint32_t group;
} scope_slot;

typedef struct scope_range {
    uint32_t end;       /* End of this exact path. */
    uint32_t through;   /* Also includes all descendants of a directory. */
    uint32_t parent;    /* Nearest indexed directory strictly above. */
    uint32_t run_end;   /* Skip a contiguous dependency chain. */
    uint32_t next_busy;
    bool busy_above;
} scope_range;

typedef struct scope_index {
    const tuna_graph *graph;
    uint32_t *offset;
    scope_slot *slots;
    uint32_t *order;
    scope_range *ranges;
    uint32_t count;
} scope_index;

typedef struct scope_hit {
    uint32_t a;
    uint32_t b;
} scope_hit;

static uint32_t chain_of(const scope_index *index, uint32_t task) {
    return index->graph == NULL ? task : index->graph->vertices[task].chain;
}

static int compare_paths(const void *context, uint32_t a, uint32_t b) {
    const scope_index *index = context;
    const scope_slot *x = &index->slots[a];
    const scope_slot *y = &index->slots[b];
    int order = tuna_slice_compare(tuna_scope_key(x->path), tuna_scope_key(y->path));
    if (order != 0) {
        return order;
    }
    order = tuna_compare_indices(NULL, chain_of(index, x->task), chain_of(index, y->task));
    return order != 0 ? order : tuna_compare_indices(NULL, x->task, y->task);
}

static tuna_result collect_paths(tuna_arena *arena, scope_index *index, const tuna_task *tasks, uint32_t count) {
    uint32_t total = 0;
    uint32_t i;
    size_t bytes = 0;
    char *next = NULL;
    index->offset = tuna_arena_array(arena, (size_t)count + 1, sizeof(*index->offset));
    if (index->offset == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    for (i = 0; i < count; i++) {
        index->offset[i] = total;
        if (index->graph == NULL || tasks[i].id.len != 0) {
            tuna_list entries = tuna_task_entries(&tasks[i], TUNA_FIELD_FILES_SCOPE);
            if (entries.count >= UINT32_MAX - total) {
                return TUNA_ERROR_MEMORY;
            }
            total += entries.count;
        }
    }
    index->offset[count] = total;
    if (total == 0) {
        return TUNA_OK;
    }
    index->slots = tuna_arena_array(arena, total, sizeof(*index->slots));
    index->order = tuna_arena_array(arena, total, sizeof(*index->order));
    if (index->slots == NULL || index->order == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    for (i = 0; i < count; i++) {
        uint32_t j;
        tuna_list entries;
        if (index->offset[i] == index->offset[i + 1]) {
            continue;
        }
        entries = tuna_task_entries(&tasks[i], TUNA_FIELD_FILES_SCOPE);
        for (j = 0; j < entries.count; j++) {
            uint32_t pos = index->offset[i] + j;
            scope_slot *slot = &index->slots[pos];
            tuna_path_kind kind = tuna_classify_path(entries.items[j]);
            slot->task = i;
            slot->group = TUNA_NONE;
            slot->path = entries.items[j];
            if (kind == TUNA_PATH_INVALID) {
                slot->path = tuna_slice_make(NULL, 0);
                continue;
            }
            if (index->graph != NULL && tasks[i].status == TUNA_DONE) {
                continue;
            }
            if (kind == TUNA_PATH_REWRITE) {
                if (!tuna_size_add(bytes, slot->path.len, &bytes)) {
                    return TUNA_ERROR_MEMORY;
                }
                slot->group = 0; /* Mark for the packed rewrite below. */
            }
            index->order[index->count++] = pos;
        }
    }
    if (bytes != 0) {
        next = tuna_arena_alloc(arena, bytes);
        if (next == NULL) {
            return TUNA_ERROR_MEMORY;
        }
        for (i = 0; i < index->count; i++) {
            scope_slot *slot = &index->slots[index->order[i]];
            if (slot->group == 0) {
                slot->path = tuna_clean_path(slot->path, next);
                next += slot->path.len;
                slot->group = TUNA_NONE;
            }
        }
    }
    return TUNA_OK;
}

static tuna_slice key_at(const scope_index *index, uint32_t position) {
    return tuna_scope_key(index->slots[index->order[position]].path);
}

static void index_ranges(scope_index *index) {
    uint32_t i;
    uint32_t open = TUNA_NONE;
    uint32_t busy = TUNA_NONE;
    uint32_t last_chain = TUNA_NONE;
    uint32_t stop = index->count;
    for (i = index->count; i > 0; i--) {
        uint32_t task = index->slots[index->order[i - 1]].task;
        uint32_t chain = chain_of(index, task);
        if (chain != last_chain) {
            last_chain = chain;
            stop = i;
        }
        if (index->graph != NULL) {
            tuna_status status = index->graph->plan->tasks[task].status;
            if (status == TUNA_RUNNING || status == TUNA_IN_REVIEW) {
                busy = i - 1;
            }
        }
        index->ranges[i - 1].run_end = stop;
        index->ranges[i - 1].next_busy = busy;
    }
    /* Equal keys form one group. Directory prefixes form nested intervals
     * in bytewise sort order, so parent links double as a stack. The empty
     * root key sorts before every path and remains open to the end. */
    i = 0;
    while (i < index->count) {
        scope_range *range = &index->ranges[i];
        tuna_slice key = key_at(index, i);
        uint32_t end = i;
        while (open != TUNA_NONE && !tuna_slice_has_prefix(key, key_at(index, open))) {
            index->ranges[open].through = i;
            open = index->ranges[open].parent;
        }
        range->parent = open;
        range->busy_above = open != TUNA_NONE &&
            (index->ranges[open].busy_above || index->ranges[open].next_busy < index->ranges[open].end);
        while (end < index->count && tuna_slice_equal(key_at(index, end), key)) {
            index->slots[index->order[end]].group = i;
            end++;
        }
        range->end = end;
        range->through = end;
        if (key.len == 0 || tuna_is_dir(key)) {
            open = i;
        }
        i = end;
    }
    while (open != TUNA_NONE) {
        index->ranges[open].through = index->count;
        open = index->ranges[open].parent;
    }
    /* next checks all running/review tasks, even related ones. */
    if (index->graph != NULL) {
        for (i = 0; i < index->count; i++) {
            const scope_slot *slot = &index->slots[index->order[i]];
            const scope_range *range = &index->ranges[slot->group];
            if (range->busy_above || range->next_busy < range->through) {
                index->graph->vertices[slot->task].busy_scope = true;
            }
        }
    }
}

static tuna_result build_index(tuna_arena *arena, const tuna_graph *graph, const tuna_task *tasks,
                               uint32_t count, scope_index *index) {
    tuna_arena_mark mark;
    uint32_t *scratch;
    uint32_t i;
    uint32_t used = 0;
    memset(index, 0, sizeof(*index));
    index->graph = graph;
    RETURN_IF_FAILED(collect_paths(arena, index, tasks, count));
    if (index->count == 0) {
        return TUNA_OK;
    }
    mark = tuna_arena_position(arena);
    scratch = tuna_arena_array(arena, index->count, sizeof(*scratch));
    if (scratch == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    tuna_sort_u32(index->order, scratch, index->count, compare_paths, index);
    tuna_arena_release(arena, mark);
    /* Stable sorting retains the earliest spelling for each (task,key). */
    for (i = 0; i < index->count; i++) {
        uint32_t pos = index->order[i];
        if (used != 0) {
            const scope_slot *prior = &index->slots[index->order[used - 1]];
            const scope_slot *slot = &index->slots[pos];
            if (prior->task == slot->task &&
                tuna_slice_equal(tuna_scope_key(prior->path), tuna_scope_key(slot->path))) {
                continue;
            }
        }
        index->order[used++] = pos;
    }
    index->count = used;
    index->ranges = tuna_arena_array(arena, used, sizeof(*index->ranges));
    if (index->ranges == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    index_ranges(index);
    return TUNA_OK;
}

/* Enumerate one row in original slot order. No task pair is tested for
 * reachability until a matching path pair has been found. */
static uint32_t find_hits(const scope_index *index, uint32_t task, scope_hit *hits, uint32_t *others) {
    uint32_t chain = chain_of(index, task);
    uint32_t used = 0;
    uint32_t a;
    for (a = index->offset[task]; a < index->offset[task + 1]; a++) {
        uint32_t group = index->slots[a].group;
        while (group != TUNA_NONE) {
            const scope_range *range = &index->ranges[group];
            uint32_t end = group == index->slots[a].group ? range->through : range->end;
            uint32_t pos = group;
            while (pos < end) {
                uint32_t b = index->order[pos];
                uint32_t other = index->slots[b].task;
                if (chain_of(index, other) == chain) {
                    pos = index->ranges[pos].run_end;
                    continue;
                }
                if (other > task) {
                    scope_hit *hit = &hits[other];
                    if (hit->a == TUNA_NONE) {
                        hit->a = a;
                        hit->b = b;
                        others[used++] = other;
                    } else if (hit->a == a && hit->b > b) {
                        hit->b = b;
                    }
                }
                pos++;
            }
            group = range->parent;
        }
        if (index->graph == NULL && used != 0) {
            break;
        }
    }
    return used;
}

tuna_result tuna_collides(tuna_arena *arena, const tuna_task *a, const tuna_task *b,
                          bool *collides, tuna_slice *path_a, tuna_slice *path_b) {
    tuna_list left;
    tuna_list right;
    tuna_arena_mark mark;
    tuna_result result;
    tuna_slice x = {NULL, 0};
    tuna_slice y = {NULL, 0};
    if (arena == NULL || collides == NULL) {
        return TUNA_ERROR_INPUT;
    }
    *collides = false;
    if (path_a != NULL) {
        *path_a = x;
    }
    if (path_b != NULL) {
        *path_b = y;
    }
    if (a == NULL || b == NULL) {
        return TUNA_OK;
    }
    left = tuna_task_entries(a, TUNA_FIELD_FILES_SCOPE);
    right = tuna_task_entries(b, TUNA_FIELD_FILES_SCOPE);
    if (left.count == 0 || right.count == 0) {
        return TUNA_OK;
    }
    mark = tuna_arena_position(arena);
    if (left.count == 1 && right.count == 1) {
        result = tuna_normalize_path(arena, left.items[0], &x);
        if (result == TUNA_OK && x.ptr != NULL) {
            result = tuna_normalize_path(arena, right.items[0], &y);
            *collides = result == TUNA_OK && y.ptr != NULL && tuna_overlaps(x, y);
        }
    } else {
        const tuna_task pair[] = {*a, *b};
        scope_index index;
        scope_hit hits[2];
        uint32_t other;
        memset(hits, 0xff, sizeof(hits));
        result = build_index(arena, NULL, pair, 2, &index);
        if (result == TUNA_OK && find_hits(&index, 0, hits, &other) != 0) {
            x = index.slots[hits[other].a].path;
            y = index.slots[hits[other].b].path;
            *collides = true;
        }
    }
    if (!*collides || (path_a == NULL && path_b == NULL)) {
        tuna_arena_release(arena, mark);
    } else {
        if (path_a != NULL) {
            *path_a = x;
        }
        if (path_b != NULL) {
            *path_b = y;
        }
    }
    return result;
}

static tuna_result report(diagnostics *d, const char *code, tuna_slice id, const char *message) {
    return tuna_error_add(d->arena, d->errors, code, id, tuna_slice_text(message));
}

static tuna_result report_with_value(diagnostics *d, const char *code, tuna_slice id,
                                     const char *prefix, tuna_slice value) {
    tuna_slice parts[] = {tuna_slice_text(prefix), value};
    tuna_slice message;
    RETURN_IF_FAILED(tuna_join(d->arena, parts, 2, &message));
    return tuna_error_add(d->arena, d->errors, code, id, message);
}

static tuna_result report_hits(diagnostics *d, tuna_graph *g, const scope_index *index,
                               scope_hit *hits, uint32_t task) {
    uint32_t count = find_hits(index, task, hits, g->values);
    uint32_t i;
    tuna_sort_u32(g->values, g->scratch, count, tuna_compare_indices, NULL);
    for (i = 0; i < count; i++) {
        uint32_t other = g->values[i];
        const scope_hit hit = hits[other];
        hits[other].a = TUNA_NONE;
        if (!tuna_graph_related(g, task, other)) {
            tuna_slice id = g->plan->tasks[task].id;
            tuna_slice parts[] = {
                TUNA_SLICE_INIT("scope collision: "), id, TUNA_SLICE_INIT(" ("), index->slots[hit.a].path,
                TUNA_SLICE_INIT(") and "), g->plan->tasks[other].id, TUNA_SLICE_INIT(" ("),
                index->slots[hit.b].path, TUNA_SLICE_INIT(")")
            };
            tuna_slice message;
            RETURN_IF_FAILED(tuna_join(d->arena, parts, sizeof(parts) / sizeof(parts[0]), &message));
            RETURN_IF_FAILED(tuna_error_add(d->arena, d->errors, "SCOPE_COLLISION", id, message));
        }
    }
    return TUNA_OK;
}

static tuna_result validate_task(diagnostics *d, tuna_graph *g, const scope_index *index,
                                 scope_hit *hits, uint32_t i) {
    const tuna_task *task = &g->plan->tasks[i];
    const tuna_vertex *row = &g->vertices[i];
    tuna_slice id = task->id;
    tuna_field field;
    const char *reason;
    uint32_t j;
    if (id.len == 0) {
        return report(d, "MISSING_FIELD", TUNA_SLICE(""), "task must be an object with a non-empty string id");
    }
    if (tuna_graph_find(g, id) != i) {
        RETURN_IF_FAILED(report_with_value(d, "DUPLICATE_TASK_ID", id, "duplicate task id: ", id));
    }
    if (row->end != row->stop) {
        tuna_list deps = tuna_task_list(task, TUNA_FIELD_DEPENDS_ON);
        for (j = row->end; j < row->stop; j++) {
            RETURN_IF_FAILED(report_with_value(d, "UNKNOWN_DEPENDENCY", id, "unknown dependency: ",
                                               deps.items[g->edges[j]]));
        }
    }
    if (!tuna_task_field(task, TUNA_FIELD_STATUS).valid) {
        RETURN_IF_FAILED(report(d, "INVALID_STATUS", id, "status must be pending, running, in_review, done or blocked"));
    }
    field = tuna_task_field(task, TUNA_FIELD_ATTEMPTS);
    if (field.present && !field.valid) {
        RETURN_IF_FAILED(report(d, "INVALID_ATTEMPTS", id, "attempts must be a nonnegative integer"));
    }
    field = tuna_task_field(task, TUNA_FIELD_MAX_ATTEMPTS);
    if (field.present && !field.valid) {
        RETURN_IF_FAILED(report(d, "INVALID_MAX_ATTEMPTS", id, "max_attempts must be an integer >= 1"));
    }
    field = tuna_task_field(task, TUNA_FIELD_DEPENDS_ON);
    if (field.present && !field.valid) {
        RETURN_IF_FAILED(report(d, "MISSING_FIELD", id, field.is_array ?
            "depends_on entries must be strings" : "depends_on must be an array or null"));
    }
    if (!tuna_task_field(task, TUNA_FIELD_TIER).valid) {
        RETURN_IF_FAILED(report(d, "INVALID_TIER", id, "tier must be low, medium or high"));
    }
    if (row->cycle) {
        tuna_slice message;
        RETURN_IF_FAILED(tuna_graph_cycle_message(d->arena, g, i, &message));
        RETURN_IF_FAILED(tuna_error_add(d->arena, d->errors, "CYCLE_DETECTED", id, message));
    }
    field = tuna_task_field(task, TUNA_FIELD_FILES_SCOPE);
    if (!field.is_array) {
        RETURN_IF_FAILED(report(d, "MISSING_FIELD", id, "files_scope must be an array"));
    } else if (index->offset[i] == index->offset[i + 1]) {
        RETURN_IF_FAILED(report(d, "EMPTY_FILES_SCOPE", id, "files_scope must not be empty"));
    } else {
        for (j = index->offset[i]; j < index->offset[i + 1]; j++) {
            if (index->slots[j].path.ptr == NULL) {
                tuna_slice raw = tuna_task_scope_raw(task, j - index->offset[i]);
                RETURN_IF_FAILED(report_with_value(d, "INVALID_PATH", id, "invalid files_scope path: ", raw));
            }
        }
    }
    if (hits != NULL && task->status != TUNA_DONE) {
        RETURN_IF_FAILED(report_hits(d, g, index, hits, i));
    }
    reason = tuna_verification_error(tuna_task_verification(task));
    if (reason != NULL) {
        RETURN_IF_FAILED(report(d, "INVALID_VERIFICATION", id, reason));
    }
    return TUNA_OK;
}

tuna_result tuna_structural(tuna_arena *arena, const tuna_plan *plan, tuna_graph **graph, tuna_errors *errors) {
    diagnostics d = {arena, errors};
    tuna_slice empty = TUNA_SLICE("");
    tuna_graph *g;
    tuna_field field;
    tuna_arena_mark mark;
    scope_index index;
    scope_hit *hits = NULL;
    size_t prior;
    uint32_t i;
    if (arena == NULL || errors == NULL) {
        return TUNA_ERROR_INPUT;
    }
    if (graph != NULL) {
        *graph = NULL;
    }
    if (plan == NULL) {
        return report(&d, "MISSING_FIELD", empty, "tasks must be an array");
    }
    if (!tuna_plan_field(plan, TUNA_FIELD_SPEC_ID).valid) {
        RETURN_IF_FAILED(report(&d, "MISSING_FIELD", empty, "spec_id must be a string"));
    }
    if (!tuna_plan_field(plan, TUNA_FIELD_TASKS).valid) {
        return report(&d, "MISSING_FIELD", empty, "tasks must be an array");
    }
    field = tuna_plan_field(plan, TUNA_FIELD_MAX_ATTEMPTS);
    if (field.present && !field.valid) {
        RETURN_IF_FAILED(report(&d, "INVALID_MAX_ATTEMPTS", empty, "max_attempts must be an integer >= 1"));
    }
    RETURN_IF_FAILED(tuna_graph_build(arena, plan, &g));
    mark = tuna_arena_position(arena);
    prior = errors->count;
    RETURN_IF_FAILED(build_index(arena, g, plan->tasks, plan->count, &index));
    if (index.count > 1) {
        hits = tuna_arena_array(arena, plan->count, sizeof(*hits));
        if (hits == NULL) {
            return TUNA_ERROR_MEMORY;
        }
        memset(hits, 0xff, (size_t)plan->count * sizeof(*hits));
    }
    for (i = 0; i < plan->count; i++) {
        RETURN_IF_FAILED(validate_task(&d, g, &index, hits, i));
    }
    /* Successful queries need only the graph and its cached readiness. */
    if (prior == errors->count) {
        tuna_arena_release(arena, mark);
    }
    if (graph != NULL) {
        *graph = g;
    }
    return TUNA_OK;
}
