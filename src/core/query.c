#include "tuna/validate.h"

#include "graph_private.h"

#define TUNA_BLOCKER_BITS 64u

static void separator(tuna_writer *out, bool *first) {
    if (!*first) {
        tuna_write_text(out, ",");
    }
    *first = false;
}

static void write_blocked(tuna_writer *out, const tuna_plan *plan) {
    uint32_t i;
    bool first = true;
    tuna_write_text(out, ",\"blocked_tasks\":[");
    for (i = 0; i < plan->count && out->result == TUNA_OK; i++) {
        const tuna_task *task = &plan->tasks[i];
        if (task->status == TUNA_BLOCKED) {
            separator(out, &first);
            tuna_write_string(out, task->id);
        }
    }
    tuna_write_text(out, "]");
}

tuna_result tuna_query_next(tuna_writer *out, const tuna_graph *graph) {
    uint32_t i;
    bool first = true;
    if (out == NULL || graph == NULL) {
        return TUNA_ERROR_INPUT;
    }
    tuna_write_text(out, "{\"ready\":[");
    for (i = 0; i < graph->plan->count && out->result == TUNA_OK; i++) {
        const tuna_task *task = &graph->plan->tasks[i];
        const tuna_vertex *node = &graph->vertices[i];
        if (task->status == TUNA_PENDING && node->unmet == 0 && !node->busy_scope) {
            separator(out, &first);
            tuna_write_task(out, task, NULL);
        }
    }
    tuna_write_text(out, "]");
    write_blocked(out, graph->plan);
    tuna_write_text(out, "}");
    return out->result;
}

static void write_stall(tuna_writer *out, bool *first, const tuna_task *tasks, uint32_t task, uint32_t blocker) {
    separator(out, first);
    tuna_write_text(out, "{\"task_id\":");
    tuna_write_string(out, tasks[task].id);
    tuna_write_text(out, ",\"blocked_by\":");
    tuna_write_string(out, tasks[blocker].id);
    tuna_write_text(out, "}");
}

/* A single bounded bitset per vertex propagates up to 64 blockers in one
 * dependency-first pass. Bit order and outer iteration both follow the file. */
static void write_masked_stalls(tuna_writer *out, const tuna_graph *g) {
    const tuna_task *tasks = g->plan->tasks;
    uint32_t blocked[TUNA_BLOCKER_BITS] = {0};
    uint32_t count = 0;
    uint32_t i;
    bool first = true;
    for (i = 0; i < g->plan->count; i++) {
        if (tasks[i].status == TUNA_BLOCKED) {
            if (count >= TUNA_BLOCKER_BITS) {
                out->result = TUNA_ERROR_INPUT;
                return;
            }
            g->bits[i] = UINT64_C(1) << count;
            blocked[count++] = i;
        }
    }
    for (i = 0; i < g->plan->count; i++) {
        uint32_t task = g->order[i];
        const tuna_vertex *node = &g->vertices[task];
        uint32_t edge;
        for (edge = node->begin; edge < node->end; edge++) {
            g->bits[task] |= g->bits[g->edges[edge]];
        }
    }
    for (i = 0; i < g->plan->count && out->result == TUNA_OK; i++) {
        if (tasks[i].status == TUNA_PENDING) {
            uint64_t mask = g->bits[i];
            uint32_t bit = 0;
            while (mask != 0 && bit < count && out->result == TUNA_OK) {
                if ((mask & UINT64_C(1)) != 0) {
                    write_stall(out, &first, tasks, i, blocked[bit]);
                }
                bit++;
                mask >>= 1;
            }
        }
    }
}

/* For larger sets, compress dependency paths on which the set of blockers
 * does not change. An empty set has no representative. Branches with a
 * proven containment relation can share the larger set's representative. */
static void prepare_representatives(const tuna_graph *g) {
    uint32_t *refs = g->scratch;
    uint32_t i;
    for (i = 0; i < g->plan->count; i++) {
        uint32_t task = g->order[i];
        const tuna_vertex *node = &g->vertices[task];
        uint32_t ref = g->plan->tasks[task].status == TUNA_BLOCKED ? task : TUNA_NONE;
        uint32_t edge;
        for (edge = node->begin; edge < node->end && ref != task; edge++) {
            uint32_t dep = refs[g->edges[edge]];
            if (dep == TUNA_NONE || dep == ref) {
                continue;
            }
            if (ref == TUNA_NONE) {
                ref = dep;
            } else {
                const tuna_vertex *a = &g->vertices[ref];
                const tuna_vertex *b = &g->vertices[dep];
                if (a->component < b->component) {
                    ref = a->chain == b->chain || a->component >= b->subtree ? dep : task;
                } else if (a->chain != b->chain && b->component < a->subtree) {
                    ref = task;
                }
            }
        }
        refs[task] = ref;
    }
}

static uint32_t collect_blockers(const tuna_graph *g, uint32_t start, uint64_t stamp) {
    uint32_t used = 0;
    uint32_t count = 0;
    g->bits[start] = stamp;
    g->stack[used++] = start;
    while (used > 0) {
        uint32_t task = g->stack[--used];
        const tuna_vertex *node = &g->vertices[task];
        uint32_t edge;
        if (g->plan->tasks[task].status == TUNA_BLOCKED) {
            g->values[count++] = task;
        }
        for (edge = node->begin; edge < node->end; edge++) {
            uint32_t dep = g->scratch[g->edges[edge]];
            if (dep != TUNA_NONE && g->bits[dep] != stamp) {
                g->bits[dep] = stamp;
                g->stack[used++] = dep;
            }
        }
    }
    if (count > g->plan->count / 8) {
        uint32_t i;
        count = 0;
        for (i = 0; i < g->plan->count; i++) {
            if (g->bits[i] == stamp && g->plan->tasks[i].status == TUNA_BLOCKED) {
                g->values[count++] = i;
            }
        }
    } else {
        tuna_sort_u32(g->values, g->stack, count, tuna_compare_indices, NULL);
    }
    return count;
}

static void write_stalls(tuna_writer *out, const tuna_graph *g, uint32_t blocked) {
    const tuna_task *tasks = g->plan->tasks;
    uint32_t previous = TUNA_NONE;
    uint32_t count = 0;
    uint32_t i;
    bool first = true;
    if (blocked == 0 || out->result != TUNA_OK) {
        return;
    }
    memset(g->bits, 0, (size_t)g->plan->count * sizeof(*g->bits));
    if (blocked <= TUNA_BLOCKER_BITS) {
        write_masked_stalls(out, g);
        return;
    }
    prepare_representatives(g);
    /* Store at most one row, reused by tasks with the same representative. */
    for (i = 0; i < g->plan->count && out->result == TUNA_OK; i++) {
        uint32_t ref = g->scratch[i];
        uint32_t j;
        if (tasks[i].status != TUNA_PENDING || ref == TUNA_NONE) {
            continue;
        }
        if (ref != previous) {
            count = collect_blockers(g, ref, (uint64_t)i + 1);
            previous = ref;
        }
        for (j = 0; j < count && out->result == TUNA_OK; j++) {
            write_stall(out, &first, tasks, i, g->values[j]);
        }
    }
}

tuna_result tuna_query_status(tuna_writer *out, const tuna_graph *graph) {
    const tuna_plan *plan;
    uint32_t counts[TUNA_INVALID_STATUS] = {0};
    uint32_t i;
    if (out == NULL || graph == NULL) {
        return TUNA_ERROR_INPUT;
    }
    plan = graph->plan;
    for (i = 0; i < plan->count; i++) {
        tuna_status status = plan->tasks[i].status;
        if ((unsigned)status >= (unsigned)TUNA_INVALID_STATUS || graph->vertices[i].cycle) {
            return TUNA_ERROR_INPUT;
        }
        counts[status]++;
    }
    tuna_write_text(out, "{\"spec_id\":");
    tuna_write_string(out, tuna_spec_id(plan));
    tuna_write_text(out, ",\"max_attempts\":");
    tuna_write_int(out, tuna_max_attempts(plan));
    tuna_write_text(out, ",\"complete\":");
    tuna_write_bool(out, plan->count != 0 && counts[TUNA_DONE] == plan->count);
    tuna_write_text(out, ",\"counts\":{\"total\":");
    tuna_write_int(out, plan->count);
    tuna_write_text(out, ",\"pending\":");
    tuna_write_int(out, counts[TUNA_PENDING]);
    tuna_write_text(out, ",\"running\":");
    tuna_write_int(out, counts[TUNA_RUNNING]);
    tuna_write_text(out, ",\"in_review\":");
    tuna_write_int(out, counts[TUNA_IN_REVIEW]);
    tuna_write_text(out, ",\"done\":");
    tuna_write_int(out, counts[TUNA_DONE]);
    tuna_write_text(out, ",\"blocked\":");
    tuna_write_int(out, counts[TUNA_BLOCKED]);
    tuna_write_text(out, "}");
    write_blocked(out, plan);
    tuna_write_text(out, ",\"stalled_tasks\":[");
    if (counts[TUNA_PENDING] != 0) {
        write_stalls(out, graph, counts[TUNA_BLOCKED]);
    }
    tuna_write_text(out, "],\"tasks\":[");
    for (i = 0; i < plan->count && out->result == TUNA_OK; i++) {
        if (i != 0) {
            tuna_write_text(out, ",");
        }
        tuna_write_task(out, &plan->tasks[i], NULL);
    }
    tuna_write_text(out, "]}");
    return out->result;
}
