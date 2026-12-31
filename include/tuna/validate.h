#ifndef TUNA_VALIDATE_H
#define TUNA_VALIDATE_H

#include "tuna/graph.h"
#include "tuna/writer.h"

/* Append structural diagnostics after any existing header errors.
 * Domain failures return TUNA_OK and populate errors. */
tuna_result tuna_structural(tuna_arena *arena, const tuna_plan *plan, tuna_graph **graph, tuna_errors *errors);

/* Return the earliest matching pair in input slot order. Either output
 * path may be NULL. Keep both tasks and the arena alive for borrowed paths. */
tuna_result tuna_collides(tuna_arena *arena, const tuna_task *a, const tuna_task *b,
                          bool *collides, tuna_slice *path_a, tuna_slice *path_b);

/* Emit only the data object. Require successful structural validation. */
tuna_result tuna_query_next(tuna_writer *out, const tuna_graph *graph);
tuna_result tuna_query_status(tuna_writer *out, const tuna_graph *graph);

#endif
