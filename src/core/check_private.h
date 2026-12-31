#ifndef TUNA_CHECK_PRIVATE_H
#define TUNA_CHECK_PRIVATE_H

#include "tuna/check.h"

typedef enum tuna_path_kind {
    TUNA_PATH_INVALID,
    TUNA_PATH_CLEAN,
    TUNA_PATH_REWRITE
} tuna_path_kind;

/* A rewrite never expands a valid path. Callers may pack all rewrites
 * together into one buffer sized from the input lengths. */
tuna_path_kind tuna_classify_path(tuna_slice path);
tuna_slice tuna_clean_path(tuna_slice path, char *buffer);

#endif
