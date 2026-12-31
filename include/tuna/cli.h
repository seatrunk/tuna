#ifndef TUNA_CLI_H
#define TUNA_CLI_H

#include "tuna/arena.h"

/* UTF-8 argument vector excluding the executable name. */
int tuna_cli(tuna_arena *arena, int argc, char **argv, const char *root);

#endif
