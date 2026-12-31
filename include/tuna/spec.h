#ifndef TUNA_SPEC_H
#define TUNA_SPEC_H

#include "tuna/os.h"

tuna_result tuna_spec_check(tuna_arena *arena, const char *path, const tuna_plan *plan,
                            tuna_errors *errors, tuna_io_error *error);

#endif
