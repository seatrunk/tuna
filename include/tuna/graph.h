#ifndef TUNA_GRAPH_H
#define TUNA_GRAPH_H

#include "tuna/plan.h"

typedef struct tuna_graph tuna_graph;
typedef struct tuna_indices {
    const uint32_t *items;
    uint32_t count;
} tuna_indices;

/* The graph borrows the unmodified plan. Duplicate IDs resolve to the first
 * eligible task. Missing or empty IDs resolve to TUNA_NONE. */
tuna_result tuna_graph_build(tuna_arena *arena, const tuna_plan *plan, tuna_graph **graph);
uint32_t tuna_graph_find(const tuna_graph *graph, tuna_slice id);

/* Borrowed indices in file order, excluding the starting vertex. Traversals
 * reuse the graph's work arrays and invalidate the previous traversal. */
tuna_indices tuna_graph_ancestors(tuna_graph *graph, uint32_t index);

#endif
