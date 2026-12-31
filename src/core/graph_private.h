#ifndef TUNA_GRAPH_PRIVATE_H
#define TUNA_GRAPH_PRIVATE_H

#include "tuna/graph.h"

typedef struct tuna_vertex {
    /* Known dependency vertices in [begin, end), then distinct unknown
     * dependency slots in [end, stop). Both retain input order. */
    uint32_t begin;
    uint32_t end;
    uint32_t stop;
    uint32_t unmet;
    uint32_t component;
    uint32_t chain;
    uint32_t floor;
    uint32_t subtree;
    bool cycle;
    bool busy_scope;
} tuna_vertex;

struct tuna_graph {
    const tuna_plan *plan;
    tuna_vertex *vertices;
    uint32_t *ids;
    uint32_t *edges;
    uint32_t *order; /* Components in dependency-first order. */
    uint32_t *seen;
    uint32_t *stack;
    uint32_t *values;
    uint32_t *scratch;
    uint64_t *bits;
    uint32_t stamp;
};

int tuna_compare_indices(const void *context, uint32_t a, uint32_t b);
bool tuna_graph_related(tuna_graph *graph, uint32_t a, uint32_t b);
tuna_result tuna_graph_cycle_message(tuna_arena *arena, tuna_graph *graph, uint32_t start, tuna_slice *message);

#endif
