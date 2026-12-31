/* Validate the complete changelog or extract a single tagged Markdown body. */
#ifdef _WIN32
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>
#include <fcntl.h>
#include <io.h>
#include <wchar.h>
#else
#include <signal.h>
#endif

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>

#include "tuna/base.h"
#include "unicode_print.h"

typedef struct options {
    const char *check;
    const char *tag;
    const char *changelog;
} options;

static int usage(void) {
    fputs("Usage of releasecheck:\n"
          "  -changelog string\n    \t\n"
          "  -check-changelog string\n    \t\n"
          "  -tag string\n    \t\n", stderr);
    return 2;
}

static int argument_error(const char *message) {
    fprintf(stderr, "releasecheck: %s\n", message);
    return 2;
}

/* A provided empty flag is different from an omitted one. Each flag accepts
 * a single or double dash and consumes its value even when it starts with '-'. */
static int parse_arguments(int argc, char **argv, options *args) {
    for (int i = 1; i < argc; ++i) {
        const char *arg = argv[i];
        if (strcmp(arg, "--") == 0) {
            if (i + 1 == argc) {
                break;
            }
            return argument_error("unexpected positional arguments");
        }
        if (arg[0] != '-' || arg[1] == '\0') {
            return argument_error("unexpected positional arguments");
        }
        const char *start = arg + (arg[1] == '-' ? 2 : 1);
        if (*start == '-' || *start == '=') {
            fprintf(stderr, "bad flag syntax: %s\n", arg);
            return usage();
        }
        const char *equal = strchr(start, '=');
        tuna_slice name = tuna_slice_make(start, equal != NULL ? (size_t)(equal - start) : strlen(start));
        const char **slot;
        if (tuna_slice_equal(name, TUNA_SLICE("tag"))) {
            slot = &args->tag;
        } else if (tuna_slice_equal(name, TUNA_SLICE("changelog"))) {
            slot = &args->changelog;
        } else if (tuna_slice_equal(name, TUNA_SLICE("check-changelog"))) {
            slot = &args->check;
        } else if (tuna_slice_equal(name, TUNA_SLICE("h")) || tuna_slice_equal(name, TUNA_SLICE("help"))) {
            return usage();
        } else {
            fputs("flag provided but not defined: -", stderr);
            (void)fwrite(name.ptr, 1, name.len, stderr);
            fputc('\n', stderr);
            return usage();
        }
        if (equal != NULL) {
            *slot = equal + 1;
        } else if (i + 1 < argc) {
            *slot = argv[++i];
        } else {
            fprintf(stderr, "flag needs an argument: -%s\n", start);
            return usage();
        }
    }

    if (args->check != NULL) {
        if (args->tag != NULL) {
            return argument_error("--tag and --check-changelog are mutually exclusive");
        }
        if (args->changelog != NULL) {
            return argument_error("--check-changelog does not accept --changelog");
        }
        return *args->check == '\0' ? argument_error("--check-changelog requires a path") : 0;
    }
    if (args->tag == NULL || args->changelog == NULL) {
        return argument_error("expected --tag and --changelog, or --check-changelog");
    }
    if (*args->tag == '\0') {
        return argument_error("--tag requires a value");
    }
    return *args->changelog == '\0' ? argument_error("--changelog requires a path") : 0;
}

static int failure(const char *message) {
    fprintf(stderr, "releasecheck: %s\n", message);
    return 1;
}

static FILE *open_input(const char *path) {
#ifdef _WIN32
    int length = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, path, -1, NULL, 0);
    size_t size;
    if (length <= 0 || !tuna_size_multiply((size_t)length, sizeof(wchar_t), &size)) {
        errno = EINVAL;
        return NULL;
    }
    wchar_t *wide = malloc(size);
    if (wide == NULL) {
        errno = ENOMEM;
        return NULL;
    }
    if (MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, path, -1, wide, length) != length) {
        free(wide);
        errno = EINVAL;
        return NULL;
    }
    FILE *input = _wfopen(wide, L"rb");
    int saved = errno;
    free(wide);
    errno = saved;
    return input;
#else
    return fopen(path, "rb");
#endif
}

static int file_error(const char *operation, const char *path, int code) {
    const char *message;
    switch (code) {
        case ENOENT: message = "no such file or directory"; break;
        case EACCES: message = "permission denied"; break;
        case EISDIR: message = "is a directory"; break;
        case ENOTDIR: message = "not a directory"; break;
        case 0: message = "I/O error"; break;
        default: message = strerror(code); break;
    }
    fprintf(stderr, "releasecheck: %s %s: %s\n", operation, path, message);
    return 1;
}

static int read_input(const char *path, char **storage, tuna_slice *document) {
    FILE *input = open_input(path);
    if (input == NULL) {
        return file_error("open", path, errno);
    }
    size_t capacity = 0;
    size_t size = 0;
    int status = 0;
    for (;;) {
        if (size == capacity) {
            if (capacity == TUNA_MAX_INPUT_BYTES) {
                if (fgetc(input) != EOF) {
                    status = failure("changelog exceeds size limit");
                } else if (ferror(input)) {
                    status = file_error("read", path, errno);
                }
                break;
            }
            size_t next = capacity == 0 ? 8192 :
                          capacity > TUNA_MAX_INPUT_BYTES / 2 ? TUNA_MAX_INPUT_BYTES : capacity * 2;
            if (next > TUNA_MAX_INPUT_BYTES) {
                next = TUNA_MAX_INPUT_BYTES;
            }
            char *grown = realloc(*storage, next);
            if (grown == NULL) {
                status = failure("out of memory");
                break;
            }
            *storage = grown;
            capacity = next;
        }
        size_t count = fread(*storage + size, 1, capacity - size, input);
        if (ferror(input)) {
            status = file_error("read", path, errno);
            break;
        }
        size += count;
        if (feof(input)) {
            break;
        }
        if (count == 0) {
            status = file_error("read", path, 0);
            break;
        }
    }
    if (fclose(input) != 0 && status == 0) {
        status = file_error("close", path, errno);
    }
    if (status != 0) {
        return status;
    }
    /* Normalize CRLF in place. A lone carriage return remains content. */
    char *bytes = *storage;
    size_t used = 0;
    for (size_t i = 0; i < size; ++i) {
        if (bytes[i] != '\r' || i + 1 == size || bytes[i + 1] != '\n') {
            bytes[used++] = bytes[i];
        }
    }
    *document = tuna_slice_make(bytes, used);
    return 0;
}

static bool digit(char c) {
    return c >= '0' && c <= '9';
}

/* The three decimal components have no machine-integer upper bound. */
static bool valid_version(tuna_slice text) {
    size_t cursor = 0;
    for (size_t part = 0; part < 3; ++part) {
        if (part != 0 && (cursor == text.len || text.ptr[cursor++] != '.')) {
            return false;
        }
        size_t start = cursor;
        while (cursor < text.len && digit(text.ptr[cursor])) {
            ++cursor;
        }
        if (cursor == start || (cursor - start > 1 && text.ptr[start] == '0')) {
            return false;
        }
    }
    return cursor == text.len;
}

static int pair(const char *p) {
    return (p[0] - '0') * 10 + p[1] - '0';
}

static bool valid_date(tuna_slice date) {
    static const int days[] = {31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31};
    if (date.len != 10) {
        return false;
    }
    for (size_t i = 0; i < date.len; ++i) {
        if (i == 4 || i == 7) {
            if (date.ptr[i] != '-') {
                return false;
            }
        } else if (!digit(date.ptr[i])) {
            return false;
        }
    }
    int year = pair(date.ptr) * 100 + pair(date.ptr + 2);
    int month = pair(date.ptr + 5);
    int day = pair(date.ptr + 8);
    if (month < 1 || month > 12 || day < 1) {
        return false;
    }
    bool leap = year % 4 == 0 && (year % 100 != 0 || year % 400 == 0);
    return day <= days[month - 1] + (month == 2 && leap ? 1 : 0);
}

typedef struct scanner {
    tuna_slice document;
    size_t cursor;
    size_t number;
    size_t fence_line;
    size_t width;
    char marker;
} scanner;

static bool masked(scanner *scan, tuna_slice line) {
    size_t start = 0;
    while (start < line.len && start < 3 && line.ptr[start] == ' ') {
        ++start;
    }
    if (start == line.len) {
        return scan->width != 0;
    }
    char marker = line.ptr[start];
    if (marker != '`' && marker != '~') {
        return scan->width != 0;
    }
    size_t end = start + 1;
    while (end < line.len && line.ptr[end] == marker) {
        ++end;
    }
    size_t width = end - start;
    if (scan->width == 0) {
        if (width < 3 || (marker == '`' && memchr(line.ptr + end, marker, line.len - end) != NULL)) {
            return false;
        }
        scan->marker = marker;
        scan->width = width;
        scan->fence_line = scan->number;
    } else if (marker == scan->marker && width >= scan->width) {
        while (end < line.len && (line.ptr[end] == ' ' || line.ptr[end] == '\t')) {
            ++end;
        }
        if (end == line.len) {
            scan->width = 0;
        }
    }
    return true;
}

/* Skip fenced lines for boundary detection. The body remains a contiguous
 * view of the input, including all opening, interior and closing fence lines. */
static bool next_visible(scanner *scan, tuna_slice *line) {
    while (scan->cursor < scan->document.len) {
        const char *start = scan->document.ptr + scan->cursor;
        size_t remaining = scan->document.len - scan->cursor;
        const char *lf = memchr(start, '\n', remaining);
        *line = tuna_slice_make(start, lf == NULL ? remaining : (size_t)(lf - start));
        scan->cursor += line->len + (lf == NULL ? 0u : 1u);
        ++scan->number;
        if (!masked(scan, *line)) {
            return true;
        }
    }
    return false;
}

static bool reference(tuna_slice line) {
    if (line.len < 5 || line.ptr[0] != '[') {
        return false;
    }
    const char *close = memchr(line.ptr + 1, ']', line.len - 1);
    if (close == NULL || close == line.ptr + 1 || (size_t)(close - line.ptr) > line.len - 3 ||
        close[1] != ':') {
        return false;
    }
    return close[2] == ' ' || close[2] == '\t' || close[2] == '\f' || close[2] == '\r';
}

static bool heading(tuna_slice line) {
    return tuna_slice_has_prefix(line, TUNA_SLICE("## "));
}

static tuna_slice heading_version(tuna_slice line) {
    if (tuna_slice_has_prefix(line, TUNA_SLICE("## ["))) {
        const char *start = line.ptr + 4;
        const char *end = memchr(start, ']', line.len - 4);
        if (end != NULL) {
            return tuna_slice_make(start, (size_t)(end - start));
        }
    }
    return tuna_slice_make(NULL, 0);
}

typedef struct heading_error {
    const char *kind;
    tuna_slice value;
} heading_error;

static bool parse_release(tuna_slice line, tuna_slice version, heading_error *error) {
    error->kind = "heading";
    error->value = line;
    if (version.ptr == NULL) {
        return false;
    }
    if (!valid_version(version)) {
        error->kind = "version";
        error->value = version;
        return false;
    }
    size_t offset = 5 + version.len;
    if (line.len - offset != 13 || memcmp(line.ptr + offset, " - ", 3) != 0) {
        return false;
    }
    tuna_slice date = tuna_slice_make(line.ptr + offset + 3, 10);
    if (!valid_date(date)) {
        error->kind = "date";
        error->value = date;
        return false;
    }
    error->kind = NULL;
    return true;
}

/* Invalid bytes are preserved in extracted notes and escaped in diagnostics. */
static size_t decode(tuna_slice text, uint32_t *rune) {
    if (text.len == 0) {
        return 0;
    }
    const unsigned char *p = (const unsigned char *)text.ptr;
    if (p[0] < 0x80) {
        *rune = p[0];
        return 1;
    }
    if (p[0] < 0xc2 || p[0] > 0xf4) {
        return 0;
    }
    size_t width = p[0] < 0xe0 ? 2 : p[0] < 0xf0 ? 3 : 4;
    if (text.len < width) {
        return 0;
    }
    uint32_t value = p[0] & (0x7fu >> width);
    for (size_t i = 1; i < width; ++i) {
        if ((p[i] & 0xc0) != 0x80) {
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

static size_t space_width(tuna_slice text) {
    uint32_t rune;
    size_t width = decode(text, &rune);
    if (width != 0 && (rune == ' ' || (rune >= 9 && rune <= 13) ||
        rune == 0x85 || rune == 0xa0 || rune == 0x1680 || (rune >= 0x2000 && rune <= 0x200a) ||
        rune == 0x2028 || rune == 0x2029 || rune == 0x202f || rune == 0x205f || rune == 0x3000)) {
        return width;
    }
    return 0;
}

static tuna_slice body(const char *begin, const char *end) {
    tuna_slice result = tuna_slice_make(begin, (size_t)(end - begin));
    size_t width;
    while ((width = space_width(result)) != 0) {
        result.ptr += width;
        result.len -= width;
    }
    while (result.len > 0) {
        size_t start = result.len - 1;
        while (start != 0 && result.len - start < 3 &&
               ((unsigned char)result.ptr[start] & 0xc0) == 0x80) {
            --start;
        }
        tuna_slice last = tuna_slice_make(result.ptr + start, result.len - start);
        if (space_width(last) != last.len) {
            break;
        }
        result.len = start;
    }
    return result;
}

static void print_value(tuna_slice text) {
    (void)fwrite(text.ptr, 1, text.len, stderr);
}

static bool printable(uint32_t rune) {
    bool bmp = rune < 0x10000;
    size_t left = 0;
    size_t right = bmp ? tuna_printable_bmp_count : tuna_printable_supplementary_count;
    while (left < right) {
        size_t mid = left + (right - left) / 2;
        uint32_t first = bmp ? tuna_printable_bmp[mid][0] : tuna_printable_supplementary[mid][0];
        uint32_t last = bmp ? tuna_printable_bmp[mid][1] : tuna_printable_supplementary[mid][1];
        if (rune < first) {
            right = mid;
        } else if (rune > last) {
            left = mid + 1;
        } else {
            return true;
        }
    }
    return false;
}

static void print_quoted(tuna_slice text) {
    fputc('"', stderr);
    while (text.len > 0) {
        uint32_t rune = (unsigned char)text.ptr[0];
        size_t width = decode(text, &rune);
        switch (rune) {
            case '"': fputs("\\\"", stderr); break;
            case '\\': fputs("\\\\", stderr); break;
            case '\a': fputs("\\a", stderr); break;
            case '\b': fputs("\\b", stderr); break;
            case '\f': fputs("\\f", stderr); break;
            case '\n': fputs("\\n", stderr); break;
            case '\r': fputs("\\r", stderr); break;
            case '\t': fputs("\\t", stderr); break;
            case '\v': fputs("\\v", stderr); break;
            default:
                if (width != 0 && printable(rune)) {
                    print_value(tuna_slice_make(text.ptr, width));
                } else if (width < 2) {
                    fprintf(stderr, "\\x%02x", (unsigned)rune);
                } else if (rune < 0x10000) {
                    fprintf(stderr, "\\u%04x", (unsigned)rune);
                } else {
                    fprintf(stderr, "\\U%08x", (unsigned)rune);
                }
                break;
        }
        size_t advance = width == 0 ? 1 : width;
        text.ptr += advance;
        text.len -= advance;
    }
    fputc('"', stderr);
}

static int invalid_heading(heading_error issue, size_t number) {
    fputs("releasecheck: ", stderr);
    if (number != 0) {
        fprintf(stderr, "line %zu: ", number);
    }
    fprintf(stderr, "invalid %s ", issue.kind);
    print_quoted(issue.value);
    fputc('\n', stderr);
    return 1;
}

static int extract(scanner scan, const char *version) {
    const char *begin = NULL;
    const char *end = NULL;
    tuna_slice target = tuna_slice_text(version);
    tuna_slice line;
    while (next_visible(&scan, &line)) {
        if (begin != NULL && end == NULL && (heading(line) || reference(line))) {
            end = line.ptr;
        }
        tuna_slice candidate = heading_version(line);
        if (!tuna_slice_equal(candidate, target)) {
            continue;
        }
        heading_error issue;
        if (!parse_release(line, candidate, &issue)) {
            return invalid_heading(issue, 0);
        }
        if (begin != NULL) {
            fprintf(stderr, "releasecheck: duplicate section for %s\n", version);
            return 1;
        }
        begin = scan.document.ptr + scan.cursor;
    }
    if (begin == NULL) {
        fprintf(stderr, "releasecheck: section for %s not found\n", version);
        return 1;
    }
    tuna_slice notes = body(begin, end != NULL ? end : scan.document.ptr + scan.document.len);
    if (notes.len == 0) {
        fprintf(stderr, "releasecheck: section for %s is empty\n", version);
        return 1;
    }
    if (fwrite(notes.ptr, 1, notes.len, stdout) != notes.len || fputc('\n', stdout) == EOF ||
        fflush(stdout) == EOF) {
        return file_error("write", "stdout", errno);
    }
    return 0;
}

typedef struct release {
    tuna_slice version;
    size_t number;
} release;

static int compare_release(const void *left, const void *right) {
    const release *a = left;
    const release *b = right;
    int order = tuna_slice_compare(a->version, b->version);
    if (order != 0) {
        return order;
    }
    return a->number < b->number ? -1 : a->number > b->number ? 1 : 0;
}

/* Return the earliest second occurrence, independent of the sort order.
 * Only entries preceding the first malformed heading are considered. */
static bool duplicate(release *entries, size_t count) {
    if (count < 2) {
        return false;
    }
    qsort(entries, count, sizeof(*entries), compare_release);
    size_t index = 0;
    for (size_t i = 1; i < count; ++i) {
        if (tuna_slice_equal(entries[i - 1].version, entries[i].version) &&
            (index == 0 || entries[i].number < entries[index].number)) {
            index = i;
        }
    }
    if (index == 0) {
        return false;
    }
    fprintf(stderr, "releasecheck: line %zu: duplicate version ", entries[index].number);
    print_value(entries[index].version);
    fprintf(stderr, " (first at line %zu)\n", entries[index - 1].number);
    return true;
}

static int validate(scanner scan, release *entries, size_t capacity) {
    bool unreleased = false;
    bool repeated = false;
    size_t count = 0;
    const char *begin = NULL;
    release empty = {0};
    heading_error issue = {0};
    tuna_slice line;
    while (next_visible(&scan, &line)) {
        bool is_heading = heading(line);
        if (begin != NULL && (is_heading || reference(line))) {
            if (empty.number == 0 && body(begin, line.ptr).len == 0) {
                empty = entries[count - 1];
            }
            begin = NULL;
        }
        if (!is_heading) {
            continue;
        }
        if (tuna_slice_equal(line, TUNA_SLICE("## [Unreleased]"))) {
            if (unreleased) {
                repeated = true;
                break;
            }
            unreleased = true;
            continue;
        }
        tuna_slice version = heading_version(line);
        if (!parse_release(line, version, &issue)) {
            break;
        }
        if (count == capacity) {
            return failure("too many release headings");
        }
        entries[count].version = version;
        entries[count].number = scan.number;
        ++count;
        begin = scan.document.ptr + scan.cursor;
    }
    if (begin != NULL && empty.number == 0 && body(begin, scan.document.ptr + scan.document.len).len == 0) {
        empty = entries[count - 1];
    }
    if (duplicate(entries, count)) {
        return 1;
    }
    if (repeated) {
        fprintf(stderr, "releasecheck: line %zu: duplicate [Unreleased] section\n", scan.number);
        return 1;
    }
    if (issue.kind != NULL) {
        return invalid_heading(issue, scan.number);
    }
    if (!unreleased) {
        return failure("expected exactly one [Unreleased] section, found 0");
    }
    if (empty.number != 0) {
        fprintf(stderr, "releasecheck: line %zu: section ", empty.number);
        print_value(empty.version);
        fputs(" is empty\n", stderr);
        return 1;
    }
    return 0;
}

static int inspect(tuna_slice document, const char *tag) {
    if (tag != NULL && (tag[0] != 'v' || !valid_version(tuna_slice_text(tag + 1)))) {
        fputs("releasecheck: invalid tag ", stderr);
        print_quoted(tuna_slice_text(tag));
        fputs(": expected vMAJOR.MINOR.PATCH\n", stderr);
        return 1;
    }

    /* A dangling fence anywhere in the file takes precedence over heading
     * errors. Count plausible releases in this pass to bound the index. */
    scanner start = {0};
    start.document = document;
    scanner scan = start;
    size_t capacity = 0;
    tuna_slice line;
    while (next_visible(&scan, &line)) {
        if (line.len >= sizeof("## [0.0.0] - 0000-01-01") - 1 && heading(line)) {
            ++capacity;
        }
    }
    if (scan.width != 0) {
        fprintf(stderr, "releasecheck: unclosed code fence opened at line %zu\n", scan.fence_line);
        return 1;
    }
    if (tag != NULL) {
        return extract(start, tag + 1);
    }
    release *entries = NULL;
    if (capacity != 0) {
        size_t size;
        if (!tuna_size_multiply(capacity, sizeof(*entries), &size)) {
            return failure("release index too large");
        }
        entries = malloc(size);
        if (entries == NULL) {
            return failure("out of memory");
        }
    }
    int status = validate(start, entries, capacity);
    free(entries);
    return status;
}

static int run(int argc, char **argv) {
    options args = {0};
    int status = parse_arguments(argc, argv, &args);
    if (status != 0) {
        return status;
    }
    char *storage = NULL;
    tuna_slice document;
    status = read_input(args.check != NULL ? args.check : args.changelog, &storage, &document);
    if (status == 0) {
        status = inspect(document, args.tag);
    }
    free(storage);
    return status;
}

#ifdef _WIN32
int wmain(int argc, wchar_t **argv) {
    (void)_setmode(_fileno(stdout), _O_BINARY);
    (void)_setmode(_fileno(stderr), _O_BINARY);
    char **args = calloc((size_t)argc + 1, sizeof(*args));
    if (args == NULL) {
        return failure("out of memory");
    }
    int status = 0;
    for (int i = 1; i < argc; ++i) {
        int length = WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, argv[i], -1, NULL, 0, NULL, NULL);
        if (length <= 0) {
            status = argument_error("invalid Unicode argument");
            break;
        }
        args[i] = malloc((size_t)length);
        if (args[i] == NULL) {
            status = failure("out of memory");
            break;
        }
        if (WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, argv[i], -1,
                                args[i], length, NULL, NULL) != length) {
            status = argument_error("invalid Unicode argument");
            break;
        }
    }
    if (status == 0) {
        status = run(argc, args);
    }
    for (int i = 1; i < argc; ++i) {
        free(args[i]);
    }
    free(args);
    return status;
}
#else
int main(int argc, char **argv) {
    if (signal(SIGPIPE, SIG_IGN) == SIG_ERR) {
        return failure("cannot configure SIGPIPE");
    }
    return run(argc, argv);
}
#endif
