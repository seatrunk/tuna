#ifndef TUNA_JSON_H
#define TUNA_JSON_H

#include "tuna/arena.h"
#include "yyjson.h"

tuna_result tuna_json_read(tuna_arena *arena, tuna_slice input, yyjson_doc **document, const char **error);
tuna_slice tuna_json_string(yyjson_val *value);
bool tuna_json_integer(yyjson_val *value, int64_t *number);
bool tuna_json_utc_timestamp(tuna_slice text);
tuna_result tuna_quote(tuna_arena *arena, tuna_slice text, tuna_slice *quoted);

#endif
