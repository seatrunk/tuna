#include "graph_private.h"

int tuna_compare_indices(const void *context, uint32_t a, uint32_t b) {
    (void)context;
    return a < b ? -1 : a > b ? 1 : 0;
}

static int compare_ids(const void *context, uint32_t a, uint32_t b) {
    const tuna_task *tasks = context;
    return tuna_slice_compare(tasks[a].id, tasks[b].id);
}

uint32_t tuna_graph_find(const tuna_graph *graph, tuna_slice id) {
    uint32_t first = 0;
    uint32_t last;
    if (graph == NULL || id.len == 0) {
        return TUNA_NONE;
    }
    last = graph->plan->count;
    while (first < last) {
        uint32_t mid = first + (last - first) / 2;
        if (tuna_slice_compare(graph->plan->tasks[graph->ids[mid]].id, id) < 0) {
            first = mid + 1;
        } else {
            last = mid;
        }
    }
    if (first < graph->plan->count && tuna_slice_equal(graph->plan->tasks[graph->ids[first]].id, id)) {
        return graph->ids[first];
    }
    return TUNA_NONE;
}

static int compare_slots(const void *context, uint32_t a, uint32_t b) {
    const tuna_slice *ids = context;
    int order = tuna_slice_compare(ids[a], ids[b]);
    return order != 0 ? order : tuna_compare_indices(NULL, a, b);
}

static uint32_t distinct_unknowns(uint32_t *slots, uint32_t count, const tuna_slice *ids, uint32_t *scratch) {
    uint32_t i;
    uint32_t used = 0;
    if (count < 2) {
        return count;
    }
    tuna_sort_u32(slots, scratch, count, compare_slots, ids);
    for (i = 0; i < count; i++) {
        if (used == 0 || !tuna_slice_equal(ids[slots[used - 1]], ids[slots[i]])) {
            slots[used++] = slots[i];
        }
    }
    tuna_sort_u32(slots, scratch, used, tuna_compare_indices, NULL);
    return used;
}

static tuna_result build_edges(tuna_arena *arena, tuna_graph *g) {
    const tuna_plan *plan = g->plan;
    uint32_t total = 0;
    uint32_t used = 0;
    uint32_t max_row = 0;
    uint32_t i;
    uint32_t *scratch = g->scratch;
    tuna_arena_mark mark;
    for (i = 0; i < plan->count; i++) {
        const tuna_task *task = &plan->tasks[i];
        g->ids[i] = i;
        if (task->id.len != 0) {
            tuna_list deps = tuna_task_list(task, TUNA_FIELD_DEPENDS_ON);
            if (deps.count >= UINT32_MAX - total) {
                return TUNA_ERROR_MEMORY;
            }
            total += deps.count;
            if (deps.count > max_row) {
                max_row = deps.count;
            }
        }
    }
    /* A stable index also gives exact first-occurrence semantics for duplicates. */
    tuna_sort_u32(g->ids, g->scratch, plan->count, compare_ids, plan->tasks);
    if (total == 0) {
        return TUNA_OK;
    }
    g->edges = tuna_arena_array(arena, total, sizeof(*g->edges));
    if (g->edges == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    mark = tuna_arena_position(arena);
    if (max_row > plan->count) {
        scratch = tuna_arena_array(arena, max_row, sizeof(*scratch));
        if (scratch == NULL) {
            return TUNA_ERROR_MEMORY;
        }
    }
    for (i = 0; i < plan->count; i++) {
        const tuna_task *task = &plan->tasks[i];
        tuna_vertex *row = &g->vertices[i];
        tuna_list deps;
        uint32_t slot;
        uint32_t unknown;
        uint32_t count;
        if (task->id.len == 0) {
            continue;
        }
        deps = tuna_task_list(task, TUNA_FIELD_DEPENDS_ON);
        row->begin = used;
        unknown = used + deps.count;
        for (slot = 0; slot < deps.count; slot++) {
            uint32_t dep = tuna_graph_find(g, deps.items[slot]);
            if (dep == TUNA_NONE) {
                g->edges[--unknown] = slot;
            } else if (g->seen[dep] != i + 1) {
                g->seen[dep] = i + 1;
                g->edges[used++] = dep;
                if (plan->tasks[dep].status != TUNA_DONE) {
                    row->unmet++;
                }
            }
        }
        row->end = used;
        count = row->begin + deps.count - unknown;
        if (count > 0) {
            count = distinct_unknowns(g->edges + unknown, count, deps.items, scratch);
            memmove(g->edges + used, g->edges + unknown, count * sizeof(*g->edges));
            used += count;
        }
        row->stop = used;
    }
    tuna_arena_release(arena, mark);
    memset(g->seen, 0, (size_t)plan->count * sizeof(*g->seen));
    return TUNA_OK;
}

/* Iterative Tarjan. The frame stack records the current path. A separate
 * stack holds discovered vertices still awaiting a component. "floor" is
 * initially the low link, then becomes the smallest reachable rank. */
static void components(tuna_graph *g) {
    uint32_t root;
    uint32_t counter = 0;
    uint32_t emitted = 0;
    uint32_t pending = 0;
    uint32_t depth = 0;
    for (root = 0; root < g->plan->count; root++) {
        if (g->seen[root] != 0) {
            continue;
        }
        g->stack[depth++] = root;
        while (depth != 0) {
            uint32_t v = g->stack[depth - 1];
            tuna_vertex *node = &g->vertices[v];
            if (g->seen[v] == 0) {
                g->seen[v] = ++counter;
                node->floor = counter;
                node->component = TUNA_NONE;
                node->subtree = emitted;
                g->scratch[v] = node->begin;
                g->values[pending++] = v;
            }
            if (g->scratch[v] < node->end) {
                uint32_t w = g->edges[g->scratch[v]++];
                if (g->seen[w] == 0) {
                    g->stack[depth++] = w;
                } else if (g->vertices[w].component == TUNA_NONE && g->seen[w] < node->floor) {
                    node->floor = g->seen[w];
                }
                if (v == w) {
                    node->cycle = true;
                }
                continue;
            }
            depth--;
            if (depth != 0) {
                tuna_vertex *parent = &g->vertices[g->stack[depth - 1]];
                if (node->floor < parent->floor) {
                    parent->floor = node->floor;
                }
            }
            if (node->floor == g->seen[v]) {
                uint32_t rank = emitted;
                uint32_t first = v;
                uint32_t w;
                bool cyclic = node->cycle;
                do {
                    w = g->values[--pending];
                    g->vertices[w].component = rank;
                    g->vertices[w].subtree = node->subtree;
                    g->vertices[w].cycle = false;
                    g->order[emitted++] = w;
                    if (w < first) {
                        first = w;
                    }
                } while (w != v);
                g->vertices[first].cycle = cyclic || emitted - rank > 1;
            }
        }
    }
    g->stamp = counter;
}

/* Each chain is a path through the component DAG. Two members of one
 * chain are always related. This skips whole ranges in a shared scope,
 * including deep plans with redundant dependency edges. */
static void assign_chains(tuna_graph *g) {
    uint32_t *successor = g->stack;
    uint32_t *length = g->scratch;
    uint32_t start = 0;
    uint32_t remaining = g->plan->count;
    /* Reserve the longest continuation of each path first. A short side
     * branch should not break a chain of tasks sharing the same scope. */
    memset(length, 0, (size_t)remaining * sizeof(*length));
    memset(successor, 0xff, (size_t)remaining * sizeof(*successor));
    while (remaining > 0) {
        const tuna_vertex *v = &g->vertices[g->order[--remaining]];
        uint32_t edge;
        for (edge = v->begin; edge < v->end; edge++) {
            uint32_t rank = g->vertices[g->edges[edge]].component;
            if (rank != v->component && length[rank] <= length[v->component]) {
                length[rank] = length[v->component] + 1;
                successor[rank] = v->component;
            }
        }
    }
    /* In forward order, length is now the chosen chain length at each
     * completed component. Each predecessor can be extended at most once. */
    while (start < g->plan->count) {
        uint32_t end = start;
        uint32_t floor = start;
        uint32_t chain = start;
        uint32_t prefix = 0;
        uint32_t i;
        while (end < g->plan->count && g->vertices[g->order[end]].component == start) {
            const tuna_vertex *v = &g->vertices[g->order[end++]];
            uint32_t edge;
            for (edge = v->begin; edge < v->end; edge++) {
                const tuna_vertex *dep = &g->vertices[g->edges[edge]];
                if (dep->component == start) {
                    continue;
                }
                if (dep->floor < floor) {
                    floor = dep->floor;
                }
                if (successor[dep->component] == start && length[dep->component] > prefix) {
                    chain = dep->chain;
                    prefix = length[dep->component];
                }
            }
        }
        length[start] = prefix + 1;
        for (i = start; i < end; i++) {
            tuna_vertex *v = &g->vertices[g->order[i]];
            v->chain = chain;
            v->floor = floor;
        }
        start = end;
    }
}

tuna_result tuna_graph_build(tuna_arena *arena, const tuna_plan *plan, tuna_graph **graph) {
    tuna_graph *g;
    tuna_result result;
    uint32_t n;
    if (arena == NULL || plan == NULL || graph == NULL) {
        return TUNA_ERROR_INPUT;
    }
    *graph = NULL;
    n = plan->count;
    if (n == UINT32_MAX) {
        return TUNA_ERROR_MEMORY;
    }
    g = tuna_arena_zeroed(arena, 1, sizeof(*g));
    if (g == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    g->plan = plan;
    if (n != 0) {
        g->vertices = tuna_arena_zeroed(arena, n, sizeof(*g->vertices));
        g->ids = tuna_arena_array(arena, n, sizeof(*g->ids));
        g->order = tuna_arena_array(arena, n, sizeof(*g->order));
        g->seen = tuna_arena_zeroed(arena, n, sizeof(*g->seen));
        g->stack = tuna_arena_array(arena, n, sizeof(*g->stack));
        g->values = tuna_arena_array(arena, n, sizeof(*g->values));
        g->scratch = tuna_arena_array(arena, n, sizeof(*g->scratch));
        g->bits = tuna_arena_array(arena, n, sizeof(*g->bits));
        if (g->vertices == NULL || g->ids == NULL || g->order == NULL || g->seen == NULL ||
            g->stack == NULL || g->values == NULL || g->scratch == NULL || g->bits == NULL) {
            return TUNA_ERROR_MEMORY;
        }
        result = build_edges(arena, g);
        if (result != TUNA_OK) {
            return result;
        }
        components(g);
        assign_chains(g);
    }
    *graph = g;
    return TUNA_OK;
}

static void begin_walk(tuna_graph *g) {
    if (g->stamp == UINT32_MAX) {
        memset(g->seen, 0, (size_t)g->plan->count * sizeof(*g->seen));
        g->stamp = 0;
    }
    g->stamp++;
}

tuna_indices tuna_graph_ancestors(tuna_graph *g, uint32_t index) {
    tuna_indices result = {NULL, 0};
    uint32_t used = 0;
    if (g == NULL || index >= g->plan->count) {
        return result;
    }
    begin_walk(g);
    g->seen[index] = g->stamp;
    g->stack[used++] = index;
    while (used > 0) {
        const tuna_vertex *node = &g->vertices[g->stack[--used]];
        uint32_t i;
        for (i = node->begin; i < node->end; i++) {
            uint32_t w = g->edges[i];
            if (g->seen[w] != g->stamp) {
                g->seen[w] = g->stamp;
                g->stack[used++] = w;
                g->values[result.count++] = w;
            }
        }
    }
    tuna_sort_u32(g->values, g->scratch, result.count, tuna_compare_indices, NULL);
    result.items = g->values;
    return result;
}

bool tuna_graph_related(tuna_graph *g, uint32_t a, uint32_t b) {
    uint32_t used = 0;
    const tuna_vertex *target;
    if (g->vertices[a].component < g->vertices[b].component) {
        uint32_t swap = a;
        a = b;
        b = swap;
    }
    target = &g->vertices[b];
    begin_walk(g);
    g->stack[used++] = a;
    g->seen[a] = g->stamp;
    while (used != 0) {
        const tuna_vertex *v = &g->vertices[g->stack[--used]];
        uint32_t edge;
        /* All components emitted while the DFS root was open are
         * reachable from that root, including the root's own component. */
        if (target->chain == v->chain || target->component >= v->subtree) {
            return true;
        }
        if (target->component < v->floor) {
            continue;
        }
        for (edge = v->begin; edge < v->end; edge++) {
            uint32_t w = g->edges[edge];
            if (g->seen[w] != g->stamp && g->vertices[w].component >= target->component) {
                g->seen[w] = g->stamp;
                g->stack[used++] = w;
            }
        }
    }
    return false;
}

tuna_result tuna_graph_cycle_message(tuna_arena *arena, tuna_graph *g, uint32_t start, tuna_slice *message) {
    static const char prefix[] = "dependency cycle: ";
    static const char arrow[] = " -> ";
    const tuna_task *tasks = g->plan->tasks;
    uint32_t *queue = g->stack;
    uint32_t *parent = g->scratch;
    uint32_t head = 0;
    uint32_t length = 0;
    uint32_t closing = TUNA_NONE;
    uint32_t v;
    size_t bytes = sizeof(prefix) - 1;
    char *text;
    char *next;
    begin_walk(g);
    queue[length++] = start;
    g->seen[start] = g->stamp;
    /* Breadth first from the lowest file index gives the shortest cycle
     * through it. Dependency order resolves ties, including self edges. */
    while (head < length && closing == TUNA_NONE) {
        const tuna_vertex *node;
        uint32_t edge;
        v = queue[head++];
        node = &g->vertices[v];
        for (edge = node->begin; edge < node->end; edge++) {
            uint32_t w = g->edges[edge];
            if (w == start) {
                closing = v;
                break;
            }
            if (g->vertices[w].component == node->component && g->seen[w] != g->stamp) {
                parent[w] = v;
                g->seen[w] = g->stamp;
                queue[length++] = w;
            }
        }
    }
    if (closing == TUNA_NONE) {
        return TUNA_ERROR_INPUT;
    }
    if (!tuna_size_add(bytes, tasks[start].id.len, &bytes)) {
        return TUNA_ERROR_MEMORY;
    }
    for (v = closing; ; v = parent[v]) {
        if (!tuna_size_add(bytes, sizeof(arrow) - 1, &bytes) || !tuna_size_add(bytes, tasks[v].id.len, &bytes)) {
            return TUNA_ERROR_MEMORY;
        }
        if (v == start) {
            break;
        }
    }
    text = tuna_arena_alloc(arena, bytes);
    if (text == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    next = text + bytes - tasks[start].id.len;
    memcpy(next, tasks[start].id.ptr, tasks[start].id.len);
    for (v = closing; ; v = parent[v]) {
        next -= sizeof(arrow) - 1;
        memcpy(next, arrow, sizeof(arrow) - 1);
        next -= tasks[v].id.len;
        memcpy(next, tasks[v].id.ptr, tasks[v].id.len);
        if (v == start) {
            break;
        }
    }
    memcpy(text, prefix, sizeof(prefix) - 1);
    *message = tuna_slice_make(text, bytes);
    return TUNA_OK;
}
