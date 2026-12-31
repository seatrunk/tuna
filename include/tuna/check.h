#ifndef TUNA_CHECK_H
#define TUNA_CHECK_H

#include "tuna/arena.h"

/* Unicode White_Space width at the start of text, or zero. */
size_t tuna_space_width(tuna_slice text);
tuna_slice tuna_trim_space(tuna_slice text);

/* An invalid path yields a NULL slice. Clean paths borrow the input. */
tuna_result tuna_normalize_path(tuna_arena *arena, tuna_slice path, tuna_slice *out);
bool tuna_is_dir(tuna_slice path);
bool tuna_overlaps(tuna_slice a, tuna_slice b);

/* NULL indicates success. The reason is static and needs no deallocation. */
const char *tuna_verification_error(tuna_slice value);

#endif
