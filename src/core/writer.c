#include "tuna/writer.h"

#include "plan_private.h"
#include "unicode_print.h"

static const char hex[] = "0123456789abcdef";

void tuna_writer_init(tuna_writer *writer, tuna_write_fn write, void *context) {
    writer->write = write;
    writer->context = context;
    writer->result = TUNA_OK;
    writer->used = 0;
}

tuna_result tuna_writer_flush(tuna_writer *writer) {
    if (writer->result == TUNA_OK && writer->used != 0) {
        writer->result = writer->write(writer->context, writer->buffer, writer->used);
        writer->used = 0;
    }
    return writer->result;
}

void tuna_write_raw(tuna_writer *writer, tuna_slice data) {
    if (writer->result != TUNA_OK || data.len == 0) {
        return;
    }
    if (data.len > sizeof(writer->buffer) - writer->used) {
        if (tuna_writer_flush(writer) != TUNA_OK) {
            return;
        }
        if (data.len >= sizeof(writer->buffer)) {
            writer->result = writer->write(writer->context, data.ptr, data.len);
            return;
        }
    }
    memcpy(writer->buffer + writer->used, data.ptr, data.len);
    writer->used += data.len;
}

static void write_char(tuna_writer *writer, char c) {
    if (writer->result != TUNA_OK) {
        return;
    }
    if (writer->used == sizeof(writer->buffer) && tuna_writer_flush(writer) != TUNA_OK) {
        return;
    }
    writer->buffer[writer->used++] = c;
}

void tuna_write_text(tuna_writer *writer, const char *text) {
    tuna_write_raw(writer, tuna_slice_text(text));
}

void tuna_write_int(tuna_writer *writer, int64_t value) {
    char text[21];
    size_t cursor = sizeof(text);
    uint64_t magnitude = value < 0 ? (uint64_t)(-(value + 1)) + 1 : (uint64_t)value;
    do {
        text[--cursor] = (char)('0' + magnitude % 10);
        magnitude /= 10;
    } while (magnitude != 0);
    if (value < 0) {
        text[--cursor] = '-';
    }
    tuna_write_raw(writer, tuna_slice_make(text + cursor, sizeof(text) - cursor));
}

void tuna_write_bool(tuna_writer *writer, bool value) {
    tuna_write_raw(writer, value ? TUNA_SLICE("true") : TUNA_SLICE("false"));
}

static char escape_char(uint32_t c) {
    switch (c) {
        case '"': return '"';
        case '\\': return '\\';
        case '\b': return 'b';
        case '\f': return 'f';
        case '\n': return 'n';
        case '\r': return 'r';
        case '\t': return 't';
        default: return 0;
    }
}

static void write_string(tuna_writer *writer, tuna_slice text, bool escape_html) {
    size_t cursor = 0;
    size_t start = 0;
    write_char(writer, '"');
    while (cursor < text.len && writer->result == TUNA_OK) {
        unsigned char c = (unsigned char)text.ptr[cursor];
        size_t width = 1;
        uint32_t rune = c;
        char short_escape;
        if (c >= 0x80) {
            width = tuna_decode_rune((const unsigned char *)text.ptr + cursor, text.len - cursor, &rune);
            if (width == 0) {
                rune = 0xfffd;
                width = 1;
            } else if (rune != 0x2028 && rune != 0x2029) {
                cursor += width;
                continue;
            }
        } else if (c >= 32 && c != '"' && c != '\\' && (!escape_html || (c != '<' && c != '>' && c != '&'))) {
            cursor++;
            continue;
        }
        tuna_write_raw(writer, tuna_slice_make(text.ptr + start, cursor - start));
        short_escape = escape_char(rune);
        if (short_escape != 0) {
            write_char(writer, '\\');
            write_char(writer, short_escape);
        } else {
            char escaped[6] = {'\\', 'u', hex[(rune >> 12) & 15], hex[(rune >> 8) & 15],
                               hex[(rune >> 4) & 15], hex[rune & 15]};
            tuna_write_raw(writer, tuna_slice_make(escaped, sizeof(escaped)));
        }
        cursor += width;
        start = cursor;
    }
    if (text.len > start) {
        tuna_write_raw(writer, tuna_slice_make(text.ptr + start, text.len - start));
    }
    write_char(writer, '"');
}

void tuna_write_string(tuna_writer *writer, tuna_slice value) {
    write_string(writer, value, false);
}

void tuna_write_errors(tuna_writer *writer, const tuna_errors *errors) {
    size_t i;
    write_char(writer, '[');
    for (i = 0; i < errors->count && writer->result == TUNA_OK; i++) {
        const tuna_error *item = &errors->items[i];
        if (i != 0) {
            write_char(writer, ',');
        }
        tuna_write_raw(writer, TUNA_SLICE("{\"code\":"));
        tuna_write_string(writer, tuna_slice_text(item->code));
        tuna_write_raw(writer, TUNA_SLICE(",\"task_id\":"));
        tuna_write_string(writer, item->task_id);
        tuna_write_raw(writer, TUNA_SLICE(",\"message\":"));
        tuna_write_string(writer, item->message);
        write_char(writer, '}');
    }
    write_char(writer, ']');
}

static bool printable(uint32_t rune) {
    bool bmp = rune < 0x10000;
    size_t left = 0;
    size_t right = bmp ? tuna_printable_bmp_count : tuna_printable_supplementary_count;
    if (rune < 128) {
        return rune >= 32 && rune != 127;
    }
    while (left < right) {
        size_t mid = left + (right - left) / 2;
        uint32_t from = bmp ? tuna_printable_bmp[mid][0] : tuna_printable_supplementary[mid][0];
        uint32_t to = bmp ? tuna_printable_bmp[mid][1] : tuna_printable_supplementary[mid][1];
        if (rune < from) {
            right = mid;
        } else if (rune > to) {
            left = mid + 1;
        } else {
            return true;
        }
    }
    return false;
}

/* Quoted identifiers in diagnostics have a different escaping contract from
 * JSON strings. The completed diagnostic is JSON-encoded exactly once. */
tuna_result tuna_quote(tuna_arena *arena, tuna_slice text, tuna_slice *quoted) {
    size_t capacity;
    size_t position = 0;
    size_t length = 0;
    char *result;
    if (!tuna_size_multiply(text.len, 4, &capacity) || !tuna_size_add(capacity, 2, &capacity)) {
        return TUNA_ERROR_MEMORY;
    }
    result = tuna_arena_alloc(arena, capacity);
    if (result == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    result[length++] = '"';
    while (position < text.len) {
        const unsigned char *p = (const unsigned char *)text.ptr + position;
        uint32_t rune = *p;
        size_t width = tuna_decode_rune(p, text.len - position, &rune);
        char short_escape = escape_char(rune);
        if (rune == '\a' || rune == '\v') {
            short_escape = rune == '\a' ? 'a' : 'v';
        }
        if (short_escape != 0) {
            result[length++] = '\\';
            result[length++] = short_escape;
        } else if (width != 0 && printable(rune)) {
            memcpy(result + length, p, width);
            length += width;
        } else {
            unsigned digits = width < 2 ? 2u : rune < 0x10000 ? 4u : 8u;
            result[length++] = '\\';
            result[length++] = digits == 2 ? 'x' : digits == 4 ? 'u' : 'U';
            while (digits != 0) {
                digits--;
                result[length++] = hex[(rune >> (4 * digits)) & 15];
            }
        }
        position += width != 0 ? width : 1;
    }
    result[length++] = '"';
    *quoted = tuna_slice_make(result, length);
    return TUNA_OK;
}

typedef struct format {
    tuna_writer *out;
    size_t depth;
    bool pretty;
    bool envelope;
} format;

static void indent(format *f) {
    static const char spaces[] = "                                                                ";
    size_t remaining;
    if (!f->pretty) {
        return;
    }
    write_char(f->out, '\n');
    remaining = f->depth * 2;
    while (remaining > 0 && f->out->result == TUNA_OK) {
        size_t size = remaining < sizeof(spaces) - 1 ? remaining : sizeof(spaces) - 1;
        tuna_write_raw(f->out, tuna_slice_make(spaces, size));
        remaining -= size;
    }
}

static void open_container(format *f, char c) {
    write_char(f->out, c);
    f->depth++;
}

static void separate(format *f, bool *first) {
    if (!*first) {
        write_char(f->out, ',');
    }
    *first = false;
    indent(f);
}

static void close_container(format *f, char c, bool empty) {
    f->depth--;
    if (!empty) {
        indent(f);
    }
    write_char(f->out, c);
}

static void key(format *f, bool *first, tuna_slice name, bool escape_html) {
    separate(f, first);
    write_string(f->out, name, escape_html);
    tuna_write_raw(f->out, f->pretty ? TUNA_SLICE(": ") : TUNA_SLICE(":"));
}

/* Skip plain ASCII in whole words without alignment or padding assumptions. */
static size_t ascii_prefix(const unsigned char *p, size_t length) {
    size_t i = 0;
    while (length - i >= sizeof(uint64_t)) {
        uint64_t word;
        memcpy(&word, p + i, sizeof(word));
        if ((word & UINT64_C(0x8080808080808080)) != 0) {
            break;
        }
        i += sizeof(word);
    }
    while (i < length && p[i] < 0x80) {
        i++;
    }
    return i;
}

/* Preserve the source token, including existing escapes, on disk. In the
 * envelope, repair each malformed byte and escape literal U+2028/U+2029.
 * The parser has already checked delimiters and escape syntax. */
static void raw_token(format *f, tuna_slice token) {
    size_t start = 0;
    if (f->envelope && token.len != 0 && token.ptr[0] == '"') {
        const unsigned char *p = (const unsigned char *)token.ptr;
        size_t cursor = 1;
        while (cursor < token.len && f->out->result == TUNA_OK) {
            uint32_t rune = 0;
            size_t width;
            if (p[cursor] < 0x80) {
                cursor += ascii_prefix(p + cursor, token.len - cursor);
                continue;
            }
            width = tuna_decode_rune(p + cursor, token.len - cursor, &rune);
            if (width != 0 && rune != 0x2028 && rune != 0x2029) {
                cursor += width;
                continue;
            }
            tuna_write_raw(f->out, tuna_slice_make(token.ptr + start, cursor - start));
            if (width == 0) {
                tuna_write_raw(f->out, TUNA_SLICE("\xef\xbf\xbd"));
                cursor++;
            } else {
                tuna_write_raw(f->out, rune == 0x2028 ? TUNA_SLICE("\\u2028") : TUNA_SLICE("\\u2029"));
                cursor += width;
            }
            start = cursor;
        }
    }
    if (start < token.len) {
        tuna_write_raw(f->out, tuna_slice_make(token.ptr + start, token.len - start));
    }
}

/* Formatting validated source tokens instead of re-encoding a tree retains
 * arbitrary-precision numbers, original string escapes and nested key order.
 * Only a depth counter is needed even at the reader's nesting limit. */
static void raw_value(format *f, tuna_slice raw) {
    size_t pos = 0;
    char previous = 0;
    if (raw.len == 0 || (raw.ptr[0] != '[' && raw.ptr[0] != '{')) {
        raw_token(f, raw);
        return;
    }
    while (pos < raw.len && f->out->result == TUNA_OK) {
        char c = raw.ptr[pos];
        if ((unsigned char)c <= 32) {
            pos++;
            continue;
        }
        if (c == ']' || c == '}') {
            close_container(f, c, previous == '[' || previous == '{');
            pos++;
        } else {
            if (previous == '[' || previous == '{' || previous == ',') {
                indent(f);
            }
            if (c == '[' || c == '{') {
                open_container(f, c);
                pos++;
            } else if (c == ',' || c == ':') {
                write_char(f->out, c);
                if (f->pretty && c == ':') {
                    write_char(f->out, ' ');
                }
                pos++;
            } else {
                size_t start = pos;
                if (c == '"') {
                    pos = tuna_string_end(raw, pos);
                } else {
                    while (pos < raw.len && (unsigned char)raw.ptr[pos] > 32 &&
                           raw.ptr[pos] != ',' && raw.ptr[pos] != ']' && raw.ptr[pos] != '}') {
                        pos++;
                    }
                }
                raw_token(f, tuna_slice_make(raw.ptr + start, pos - start));
            }
        }
        previous = c;
    }
}

static void write_history(format *f, const tuna_task_data *data) {
    const tuna_member *history = &data->fields[TUNA_FIELD_REOPEN_HISTORY];
    const tuna_reopen_entry *entry;
    tuna_slice raw = tuna_span_slice(data->source, history->raw);
    size_t pos = 1;
    size_t i;
    bool first = true;
    open_container(f, '[');
    for (i = 0; i < yyjson_arr_size(history->value) && f->out->result == TUNA_OK; i++) {
        tuna_span span;
        if (!tuna_take_value(raw, &pos, &span)) {
            f->out->result = TUNA_ERROR_INPUT;
            return;
        }
        separate(f, &first);
        raw_value(f, tuna_span_slice(raw.ptr, span));
    }
    for (entry = data->first_entry; entry != NULL && f->out->result == TUNA_OK; entry = entry->next) {
        bool empty = true;
        separate(f, &first);
        open_container(f, '{');
        key(f, &empty, TUNA_SLICE("at"), false);
        tuna_write_string(f->out, entry->at);
        key(f, &empty, TUNA_SLICE("reason"), false);
        tuna_write_string(f->out, entry->reason);
        key(f, &empty, TUNA_SLICE("previous_blocked_reason"), false);
        tuna_write_string(f->out, entry->previous);
        key(f, &empty, TUNA_SLICE("extra_attempts"), false);
        tuna_write_int(f->out, entry->extra);
        close_container(f, '}', empty);
    }
    close_container(f, ']', first);
}

static void write_extras(format *f, bool *first, const char *source, tuna_extras extras, bool override_escalate) {
    uint32_t i;
    for (i = 0; i < extras.count && f->out->result == TUNA_OK; i++) {
        const tuna_extra *item = &extras.items[i];
        tuna_slice name = tuna_json_string(item->key);
        if (override_escalate && tuna_slice_equal(name, TUNA_SLICE("escalate"))) {
            continue;
        }
        key(f, first, name, override_escalate);
        raw_value(f, tuna_span_slice(source, item->raw));
    }
}

static void task_value(format *f, const tuna_task *task, const bool *escalate) {
    const tuna_task_data *data;
    bool first = true;
    unsigned i;
    if (f->out->result != TUNA_OK) {
        return;
    }
    if (task == NULL || task->data == NULL) {
        f->out->result = TUNA_ERROR_INPUT;
        return;
    }
    data = task->data;
    if (!data->object) {
        raw_value(f, tuna_span_slice(data->source, data->raw));
        return;
    }
    open_container(f, '{');
    for (i = 0; i <= TUNA_FIELD_REOPEN_HISTORY && f->out->result == TUNA_OK; i++) {
        const tuna_member *member = &data->fields[i];
        bool appended = i == TUNA_FIELD_REOPEN_HISTORY && data->first_entry != NULL;
        if (member->value == NULL && !appended) {
            continue;
        }
        key(f, &first, tuna_field_names[i], false);
        if (appended) {
            write_history(f, data);
        } else if (member->raw.length != 0) {
            raw_value(f, tuna_span_slice(data->source, member->raw));
        } else if (yyjson_is_str(member->value)) {
            tuna_write_string(f->out, tuna_json_string(member->value));
        } else {
            tuna_write_int(f->out, yyjson_get_sint(member->value));
        }
    }
    write_extras(f, &first, data->source, data->extras, escalate != NULL);
    if (escalate != NULL) {
        key(f, &first, TUNA_SLICE("escalate"), false);
        tuna_write_bool(f->out, *escalate);
    }
    close_container(f, '}', first);
}

void tuna_write_task(tuna_writer *writer, const tuna_task *task, const bool *escalate) {
    format f = {writer, 0, false, true};
    task_value(&f, task, escalate);
}

void tuna_write_task_pretty(tuna_writer *writer, const tuna_task *task) {
    format f = {writer, 0, true, false};
    task_value(&f, task, NULL);
    write_char(writer, '\n');
}

void tuna_write_plan(tuna_writer *writer, const tuna_plan *plan, bool pretty) {
    static const tuna_field_name order[] = {TUNA_FIELD_SPEC_ID, TUNA_FIELD_TASKS, TUNA_FIELD_MAX_ATTEMPTS};
    format f = {writer, 0, pretty, false};
    size_t i;
    bool first = true;
    if (writer->result != TUNA_OK) {
        return;
    }
    if (plan == NULL || plan->data == NULL) {
        writer->result = TUNA_ERROR_INPUT;
        return;
    }
    open_container(&f, '{');
    for (i = 0; i < sizeof(order) / sizeof(*order) && writer->result == TUNA_OK; i++) {
        const tuna_member *member = &plan->data->fields[order[i]];
        if (member->value == NULL) {
            continue;
        }
        key(&f, &first, tuna_field_names[order[i]], false);
        if (order[i] == TUNA_FIELD_TASKS && yyjson_is_arr(member->value)) {
            uint32_t j;
            bool empty = true;
            open_container(&f, '[');
            for (j = 0; j < plan->count && writer->result == TUNA_OK; j++) {
                separate(&f, &empty);
                task_value(&f, &plan->tasks[j], NULL);
            }
            close_container(&f, ']', empty);
        } else {
            raw_value(&f, tuna_span_slice(plan->data->source.ptr, member->raw));
        }
    }
    write_extras(&f, &first, plan->data->source.ptr, plan->data->extras, false);
    close_container(&f, '}', first);
    if (pretty) {
        write_char(writer, '\n');
    }
}
