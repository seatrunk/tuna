#include "tuna/json.h"

#include "plan_private.h"

static void *json_allocate(void *context, size_t size) {
    return tuna_arena_alloc(context, size);
}

static void *json_resize(void *context, void *memory, size_t old_size, size_t size) {
    return tuna_arena_resize(context, memory, old_size, size);
}

static void json_release(void *context, void *memory) {
    (void)context;
    (void)memory;
}

size_t tuna_decode_rune(const unsigned char *p, size_t remaining, uint32_t *rune) {
    size_t width;
    size_t i;
    uint32_t value;
    if (remaining == 0) {
        return 0;
    }
    if (*p < 0x80) {
        *rune = *p;
        return 1;
    }
    if (*p < 0xc2 || *p > 0xf4) {
        return 0;
    }
    width = *p < 0xe0 ? 2u : *p < 0xf0 ? 3u : 4u;
    if (width > remaining) {
        return 0;
    }
    value = *p & (0x7fu >> width);
    for (i = 1; i < width; i++) {
        if ((p[i] & 0xc0u) != 0x80u) {
            return 0;
        }
        value = (value << 6) | (p[i] & 0x3fu);
    }
    if ((width == 3 && value < 0x800) || (width == 4 && value < 0x10000) ||
        (value >= 0xd800 && value <= 0xdfff) || value > 0x10ffff) {
        return 0;
    }
    *rune = value;
    return width;
}

static uint32_t escaped_unit(tuna_slice input, size_t position) {
    uint32_t unit = 0;
    size_t i;
    if (position > input.len || input.len - position < 6 ||
        input.ptr[position] != '\\' || input.ptr[position + 1] != 'u') {
        return UINT32_MAX;
    }
    for (i = position + 2; i < position + 6; i++) {
        unsigned char c = (unsigned char)input.ptr[i];
        unit <<= 4;
        if (c >= '0' && c <= '9') {
            unit |= (uint32_t)(c - '0');
        } else if (c >= 'a' && c <= 'f') {
            unit |= (uint32_t)(c - 'a' + 10);
        } else if (c >= 'A' && c <= 'F') {
            unit |= (uint32_t)(c - 'A' + 10);
        } else {
            return UINT32_MAX;
        }
    }
    return unit;
}

static bool append_bytes(char *output, size_t capacity, size_t *used, const char *data, size_t count) {
    if (*used > capacity || count > capacity - *used) {
        return false;
    }
    if (output != NULL && count != 0) {
        memcpy(output + *used, data, count);
    }
    *used += count;
    return true;
}

/* Replace each bad byte or unpaired UTF-16 unit with U+FFFD in the decoded
 * view. A strict second parse still checks the entire document. Raw values
 * keep their source spans. In key mode, report the first invalid unit and
 * return success only for an unmodified token. */
static bool scan_strings(tuna_slice input, char *output, size_t capacity, size_t *used,
                         size_t *bad_width) {
    size_t position = 0;
    size_t start = 0;
    bool quoted = false;
    *used = 0;
    while (position < input.len) {
        unsigned char c = (unsigned char)input.ptr[position];
        size_t invalid;
        if (c == '"') {
            quoted = !quoted;
            position++;
            continue;
        }
        if (!quoted) {
            position++;
            continue;
        }
        if (c < 0x20) {
            return false;
        }
        if (c == '\\') {
            uint32_t unit;
            if (input.len - position < 2) {
                return false;
            }
            if (input.ptr[position + 1] != 'u') {
                char next = input.ptr[position + 1];
                if (next == '\0' || strchr("\"\\/bfnrt", next) == NULL) {
                    return false;
                }
                position += 2;
                continue;
            }
            unit = escaped_unit(input, position);
            if (unit == UINT32_MAX) {
                return false;
            }
            if (unit < 0xd800 || unit > 0xdfff) {
                position += 6;
                continue;
            }
            if (unit < 0xdc00) {
                uint32_t low = escaped_unit(input, position + 6);
                if (low >= 0xdc00 && low <= 0xdfff) {
                    position += 12;
                    continue;
                }
            }
            invalid = 6;
        } else if (c >= 0x80) {
            uint32_t rune;
            size_t width = tuna_decode_rune((const unsigned char *)input.ptr + position,
                                            input.len - position, &rune);
            if (width != 0) {
                position += width;
                continue;
            }
            invalid = 1;
        } else {
            position++;
            continue;
        }
        if (bad_width != NULL) {
            *bad_width = invalid;
            return false;
        }
        if (!append_bytes(output, capacity, used, input.ptr + start, position - start) ||
            !append_bytes(output, capacity, used, "\xef\xbf\xbd", 3)) {
            return false;
        }
        position += invalid;
        start = position;
    }
    if (bad_width != NULL) {
        return !quoted;
    }
    return !quoted && start != 0 &&
           append_bytes(output, capacity, used, input.ptr + start, input.len - start);
}

const char *tuna_key_error(tuna_slice token, bool root) {
    size_t bad_width = 0;
    size_t used;
    /* Syntax is already checked. Only an encoding repair can change the name. */
    if (scan_strings(token, NULL, 0, &used, &bad_width)) {
        return NULL;
    }
    if (bad_width == 1) {
        return root ? "invalid UTF-8 in plan root key" : "invalid UTF-8 in task key";
    }
    if (bad_width == 6) {
        return root ? "unpaired surrogate in plan root key" : "unpaired surrogate in task key";
    }
    return root ? "invalid plan root key" : "invalid task key";
}

static yyjson_doc *read_repaired(tuna_slice input, const yyjson_alc *allocator, yyjson_read_err *detail) {
    size_t limit;
    size_t length;
    size_t allocation;
    size_t used;
    char *copy = NULL;
    /* The largest expansion replaces one invalid byte with three UTF-8 bytes.
     * Measure first, then let the reader reuse the exact padded allocation. */
    if (!tuna_size_multiply(input.len, 3, &limit) ||
        !scan_strings(input, NULL, limit, &length, NULL)) {
        return NULL;
    }
    if (tuna_size_add(length, YYJSON_PADDING_SIZE, &allocation)) {
        copy = tuna_arena_alloc(allocator->ctx, allocation);
    }
    if (copy == NULL) {
        detail->code = YYJSON_READ_ERROR_MEMORY_ALLOCATION;
        detail->msg = "out of memory";
        return NULL;
    }
    if (!scan_strings(input, copy, length, &used, NULL) || used != length) {
        return NULL;
    }
    memset(copy + length, 0, YYJSON_PADDING_SIZE);
    return yyjson_read_opts(copy, length, YYJSON_READ_NUMBER_AS_RAW | YYJSON_READ_INSITU,
                            allocator, detail);
}

tuna_result tuna_json_read(tuna_arena *arena, tuna_slice input, yyjson_doc **document, const char **error) {
    yyjson_alc allocator = {json_allocate, json_resize, json_release, arena};
    yyjson_read_err detail = {0};
    tuna_arena_mark mark;
    const char *ignored;
    if (error == NULL) {
        error = &ignored;
    }
    *document = NULL;
    *error = NULL;
    if (input.len > TUNA_MAX_INPUT_BYTES || input.len > UINT32_MAX) {
        *error = "JSON input exceeds size limit";
        return TUNA_ERROR_INPUT;
    }
    if (input.ptr == NULL || input.len == 0) {
        *error = "unexpected end of JSON input";
        return TUNA_ERROR_INPUT;
    }
    /* Enforce the nesting limit before allocating the reader's document,
     * including when linked with an unlimited reader. */
    if (input.len > TUNA_MAX_JSON_DEPTH) {
        size_t cursor = 0;
        tuna_span span;
        if (!tuna_take_value(input, &cursor, &span)) {
            *error = "invalid or excessively nested JSON input";
            return TUNA_ERROR_INPUT;
        }
    }
    mark = tuna_arena_position(arena);
    /* The reader copies the input when READ_INSITU is absent. */
    *document = yyjson_read_opts((char *)(uintptr_t)input.ptr, input.len, YYJSON_READ_NUMBER_AS_RAW,
                                 &allocator, &detail);
    if (*document == NULL && detail.code == YYJSON_READ_ERROR_INVALID_STRING) {
        tuna_arena_release(arena, mark);
        *document = read_repaired(input, &allocator, &detail);
    }
    if (*document == NULL) {
        *error = detail.msg != NULL ? detail.msg : "invalid JSON input";
        if (detail.code == YYJSON_READ_ERROR_EMPTY_CONTENT || detail.code == YYJSON_READ_ERROR_UNEXPECTED_END) {
            *error = "unexpected end of JSON input";
        }
        if (detail.code == YYJSON_READ_ERROR_MEMORY_ALLOCATION) {
            return TUNA_ERROR_MEMORY;
        }
        return TUNA_ERROR_INPUT;
    }
    return TUNA_OK;
}

tuna_slice tuna_json_string(yyjson_val *value) {
    if (!yyjson_is_str(value)) {
        return tuna_slice_make(NULL, 0);
    }
    return tuna_slice_make(yyjson_get_str(value), yyjson_get_len(value));
}

bool tuna_json_integer(yyjson_val *value, int64_t *number) {
    const char *text;
    uint64_t magnitude = 0;
    uint64_t limit;
    size_t i;
    size_t size;
    bool negative;
    if (yyjson_is_sint(value)) {
        *number = yyjson_get_sint(value);
        return true;
    }
    if (!yyjson_is_raw(value)) {
        return false;
    }
    text = yyjson_get_raw(value);
    size = yyjson_get_len(value);
    negative = size != 0 && text[0] == '-';
    i = negative ? 1u : 0u;
    if (size == i || size - i > 19) {
        return false;
    }
    limit = (uint64_t)INT64_MAX + (negative ? 1u : 0u);
    for (; i < size; i++) {
        unsigned digit = (unsigned)(text[i] - '0');
        if (digit > 9 || magnitude > (limit - digit) / 10) {
            return false;
        }
        magnitude = magnitude * 10 + digit;
    }
    if (magnitude > (uint64_t)INT64_MAX) {
        *number = INT64_MIN;
    } else {
        *number = negative ? -(int64_t)magnitude : (int64_t)magnitude;
    }
    return true;
}

static int decimal_digits(const char *p, size_t count) {
    int value = 0;
    size_t i;
    for (i = 0; i < count; i++) {
        if (p[i] < '0' || p[i] > '9') {
            return -1;
        }
        value = value * 10 + (p[i] - '0');
    }
    return value;
}

bool tuna_json_utc_timestamp(tuna_slice text) {
    static const int days[] = {0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31};
    const char *p = text.ptr;
    size_t colon;
    size_t end;
    int year;
    int month;
    int day;
    int hour;
    int minute;
    int second;
    int leap;
    if (text.len < 19 || p[4] != '-' || p[7] != '-' || p[10] != 'T') {
        return false;
    }
    year = decimal_digits(p, 4);
    month = decimal_digits(p + 5, 2);
    day = decimal_digits(p + 8, 2);
    leap = month == 2 && year % 4 == 0 && (year % 100 != 0 || year % 400 == 0);
    if (year < 0 || month < 1 || month > 12 || day < 1 || day > days[month] + leap) {
        return false;
    }
    colon = p[12] == ':' ? 12u : 13u;
    if (p[colon] != ':' || p[colon + 3] != ':' || text.len <= colon + 6) {
        return false;
    }
    hour = decimal_digits(p + 11, colon - 11);
    minute = decimal_digits(p + colon + 1, 2);
    second = decimal_digits(p + colon + 4, 2);
    if (hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59) {
        return false;
    }
    end = colon + 6;
    if (p[end] == '.' || p[end] == ',') {
        size_t first = ++end;
        while (end < text.len && p[end] >= '0' && p[end] <= '9') {
            end++;
        }
        if (end == first) {
            return false;
        }
    }
    return (text.len - end == 1 && p[end] == 'Z') ||
           (text.len - end == 6 && (p[end] == '-' || p[end] == '+') && memcmp(p + end + 1, "00:00", 5) == 0);
}

size_t tuna_string_end(tuna_slice input, size_t position) {
    position++;
    while (position < input.len) {
        char c = input.ptr[position++];
        if (c == '"') {
            break;
        }
        if (c == '\\' && position < input.len) {
            position++;
        }
    }
    return position;
}

size_t tuna_skip_separators(tuna_slice input, size_t position) {
    while (position < input.len) {
        char c = input.ptr[position];
        if ((unsigned char)c > 32 && c != ':' && c != ',') {
            break;
        }
        position++;
    }
    return position;
}

bool tuna_take_value(tuna_slice input, size_t *position, tuna_span *span) {
    size_t start = tuna_skip_separators(input, *position);
    size_t end = start;
    if (start >= input.len) {
        return false;
    }
    if (input.ptr[start] == '"') {
        end = tuna_string_end(input, start);
    } else if (input.ptr[start] == '{' || input.ptr[start] == '[') {
        size_t depth = 0;
        do {
            char c = input.ptr[end];
            if (c == '"') {
                end = tuna_string_end(input, end);
                continue;
            }
            if (c == '{' || c == '[') {
                if (++depth > TUNA_MAX_JSON_DEPTH) {
                    return false;
                }
            } else if (c == '}' || c == ']') {
                depth--;
            }
            end++;
        } while (depth != 0 && end < input.len);
        if (depth != 0) {
            return false;
        }
    } else {
        while (end < input.len) {
            char c = input.ptr[end];
            if ((unsigned char)c <= 32 || c == ',' || c == ']' || c == '}') {
                break;
            }
            end++;
        }
    }
    if (end <= start || end > UINT32_MAX) {
        return false;
    }
    span->offset = (uint32_t)start;
    span->length = (uint32_t)(end - start);
    *position = end;
    return true;
}
