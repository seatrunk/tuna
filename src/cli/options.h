#ifndef TUNA_OPTIONS_H
#define TUNA_OPTIONS_H

#include "tuna/state.h"

typedef enum tuna_command {
    TUNA_CMD_VERSION,
    TUNA_CMD_VALIDATE,
    TUNA_CMD_NEXT,
    TUNA_CMD_STATUS,
    TUNA_CMD_START,
    TUNA_CMD_RECORD
} tuna_command;

typedef struct tuna_options {
    tuna_command command;
    const char *name;
    const char *tasks;
    const char *spec;
    tuna_request request;
} tuna_options;

bool tuna_parse_options(tuna_arena *arena, int argc, char **argv, const char *root, tuna_options *options);
bool tuna_valid_utf8(tuna_slice text);

#endif
