#include "check_private.h"

size_t tuna_space_width(tuna_slice text) {
    const unsigned char *p = (const unsigned char *)text.ptr;
    if (text.len == 0) {
        return 0;
    }
    if (p[0] < 0x80) {
        return p[0] == ' ' || (p[0] >= '\t' && p[0] <= '\r') ? 1u : 0u;
    }
    if (text.len >= 2 && p[0] == 0xc2 && (p[1] == 0x85 || p[1] == 0xa0)) {
        return 2;
    }
    if (text.len >= 3 &&
        ((p[0] == 0xe1 && p[1] == 0x9a && p[2] == 0x80) ||
         (p[0] == 0xe2 && p[1] == 0x80 && ((p[2] >= 0x80 && p[2] <= 0x8a) ||
           p[2] == 0xa8 || p[2] == 0xa9 || p[2] == 0xaf)) ||
         (p[0] == 0xe2 && p[1] == 0x81 && p[2] == 0x9f) ||
         (p[0] == 0xe3 && p[1] == 0x80 && p[2] == 0x80))) {
        return 3;
    }
    return 0;
}

static tuna_slice skip_space(tuna_slice text) {
    size_t width;
    while ((width = tuna_space_width(text)) != 0) {
        text.ptr += width;
        text.len -= width;
    }
    return text;
}

tuna_slice tuna_trim_space(tuna_slice text) {
    text = skip_space(text);
    while (text.len > 0) {
        size_t start = text.len - 1;
        size_t width;
        while (start > 0 && text.len - start < 3 &&
               ((unsigned char)text.ptr[start] & 0xc0) == 0x80) {
            start--;
        }
        width = tuna_space_width(tuna_slice_make(text.ptr + start, text.len - start));
        if (width != text.len - start) {
            break;
        }
        text.len = start;
    }
    return text;
}

bool tuna_is_dir(tuna_slice path) {
    return path.len != 0 && path.ptr[path.len - 1] == '/';
}

bool tuna_overlaps(tuna_slice a, tuna_slice b) {
    if (a.len == 0 || b.len == 0) {
        return false;
    }
    a = tuna_scope_key(a);
    b = tuna_scope_key(b);
    return a.len == 0 || b.len == 0 || tuna_slice_equal(a, b) ||
           (tuna_is_dir(a) && tuna_slice_has_prefix(b, a)) ||
           (tuna_is_dir(b) && tuna_slice_has_prefix(a, b));
}

tuna_path_kind tuna_classify_path(tuna_slice path) {
    size_t start = 0;
    tuna_path_kind kind = TUNA_PATH_CLEAN;
    if (path.len == 0 || path.ptr[0] == '/') {
        return TUNA_PATH_INVALID;
    }
    while (start < path.len) {
        size_t end = start;
        while (end < path.len && path.ptr[end] != '/') {
            char c = path.ptr[end];
            if (c == '\\' || c == ':' || c == '*' || c == '?' || c == '[') {
                return TUNA_PATH_INVALID;
            }
            end++;
        }
        if (end == start || (end - start == 1 && path.ptr[start] == '.')) {
            kind = TUNA_PATH_REWRITE;
        } else if (end - start == 2 && path.ptr[start] == '.' && path.ptr[start + 1] == '.') {
            return TUNA_PATH_INVALID;
        }
        if (end == path.len) {
            break;
        }
        start = end + 1;
    }
    return kind;
}

tuna_slice tuna_clean_path(tuna_slice path, char *buffer) {
    size_t start = 0;
    size_t used = 0;
    while (start < path.len) {
        size_t end = start;
        while (end < path.len && path.ptr[end] != '/') {
            end++;
        }
        if (end != start && (end - start != 1 || path.ptr[start] != '.')) {
            if (used != 0) {
                buffer[used++] = '/';
            }
            memcpy(buffer + used, path.ptr + start, end - start);
            used += end - start;
        }
        if (end == path.len) {
            break;
        }
        start = end + 1;
    }
    if (used == 0) {
        buffer[used++] = '.';
    }
    if (tuna_is_dir(path)) {
        buffer[used++] = '/';
    }
    return tuna_slice_make(buffer, used);
}

tuna_result tuna_normalize_path(tuna_arena *arena, tuna_slice path, tuna_slice *out) {
    tuna_path_kind kind;
    if (arena == NULL || out == NULL) {
        return TUNA_ERROR_INPUT;
    }
    kind = tuna_classify_path(path);
    *out = tuna_slice_make(NULL, 0);
    if (kind == TUNA_PATH_CLEAN) {
        *out = path;
    } else if (kind == TUNA_PATH_REWRITE) {
        char *buffer = tuna_arena_alloc(arena, path.len);
        if (buffer == NULL) {
            return TUNA_ERROR_MEMORY;
        }
        *out = tuna_clean_path(path, buffer);
    }
    return TUNA_OK;
}

static bool ascii_letter(char c) {
    return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z');
}

static bool alphanumeric(char c) {
    return ascii_letter(c) || (c >= '0' && c <= '9');
}

static bool is_assignment(tuna_slice token) {
    size_t i;
    if (token.len < 2 || (!ascii_letter(token.ptr[0]) && token.ptr[0] != '_')) {
        return false;
    }
    for (i = 1; i < token.len; i++) {
        char c = token.ptr[i];
        if (c == '=') {
            return true;
        }
        if (!alphanumeric(c) && c != '_') {
            return false;
        }
    }
    return false;
}

static bool contains(tuna_slice text, tuna_slice marker) {
    while (text.len >= marker.len) {
        if (text.ptr[0] == marker.ptr[0] && memcmp(text.ptr, marker.ptr, marker.len) == 0) {
            return true;
        }
        text.ptr++;
        text.len--;
    }
    return false;
}

const char *tuna_verification_error(tuna_slice value) {
    static const struct {
        tuna_slice command;
        const char *reason;
    } denied[] = {
        {TUNA_SLICE_INIT("true"), "verification command is not allowed: true"},
        {TUNA_SLICE_INIT(":"), "verification command is not allowed: :"},
        {TUNA_SLICE_INIT("exit"), "verification command is not allowed: exit"},
        {TUNA_SLICE_INIT("echo"), "verification command is not allowed: echo"},
        {TUNA_SLICE_INIT("printf"), "verification command is not allowed: printf"}
    };
    tuna_slice rest;
    size_t i;
    if (value.len != 0 && (memchr(value.ptr, '\n', value.len) || memchr(value.ptr, '\r', value.len))) {
        return "verification must be a single line";
    }
    rest = skip_space(value);
    if (rest.len == 0) {
        return "verification must not be empty";
    }
    if (value.ptr[value.len - 1] == '.') {
        return "verification must not end with a period";
    }
    if (contains(value, TUNA_SLICE("TODO"))) {
        return "verification contains TODO";
    }
    if (contains(value, TUNA_SLICE("TBD"))) {
        return "verification contains TBD";
    }
    if (contains(value, TUNA_SLICE("FIXME"))) {
        return "verification contains FIXME";
    }
    while (rest.len > 0) {
        tuna_slice command = tuna_slice_make(rest.ptr, 0);
        while (rest.len > 0 && tuna_space_width(rest) == 0) {
            command.len++;
            rest.ptr++;
            rest.len--;
        }
        if (is_assignment(command)) {
            rest = skip_space(rest);
            continue;
        }
        for (i = 0; i < sizeof(denied) / sizeof(denied[0]); i++) {
            if (tuna_slice_equal(command, denied[i].command)) {
                return denied[i].reason;
            }
        }
        if (tuna_slice_has_prefix(command, TUNA_SLICE("./"))) {
            return NULL;
        }
        if (!alphanumeric(command.ptr[0])) {
            return "verification command has invalid syntax";
        }
        for (i = 1; i < command.len; i++) {
            char c = command.ptr[i];
            if (!alphanumeric(c) && c != '.' && c != '-' && c != '_') {
                return "verification command has invalid syntax";
            }
        }
        return NULL;
    }
    return "verification must contain a command";
}
