#include "options.h"

#include <stdio.h>

#include "tuna/check.h"
#include "tuna/json.h"

#define TUNA_MAX_EXTRA 1000000

typedef struct flags {
    const char *root;
    const char *slug;
    const char *kind;
    size_t actions;
    size_t positionals;
} flags;

static bool usage(const char *message) {
    fprintf(stderr, "%s\n", message);
    return false;
}

static bool flag_error(const char *message, tuna_slice flag) {
    fputs(message, stderr);
    (void)fwrite(flag.ptr, 1, flag.len, stderr);
    fputc('\n', stderr);
    return false;
}

static bool quoted_error(tuna_arena *arena, const char *message, const char *text) {
    tuna_slice quoted;
    if (tuna_quote(arena, tuna_slice_text(text), &quoted) != TUNA_OK) {
        return usage("out of memory");
    }
    return flag_error(message, quoted);
}

bool tuna_valid_utf8(tuna_slice text) {
    const unsigned char *bytes = (const unsigned char *)text.ptr;
    for (size_t i = 0; i < text.len;) {
        unsigned char first = bytes[i++];
        if (first < 0x80) {
            continue;
        }
        if (first < 0xc2 || first > 0xf4) {
            return false;
        }
        size_t extra = first < 0xe0 ? 1 : first < 0xf0 ? 2 : 3;
        if (extra > text.len - i) {
            return false;
        }
        unsigned char second = bytes[i];
        if ((first == 0xe0 && second < 0xa0) || (first == 0xed && second >= 0xa0) ||
            (first == 0xf0 && second < 0x90) || (first == 0xf4 && second >= 0x90)) {
            return false;
        }
        while (extra != 0) {
            --extra;
            if ((bytes[i++] & 0xc0) != 0x80) {
                return false;
            }
        }
    }
    return true;
}

static bool blank(const char *text) {
    return text == NULL || tuna_trim_space(tuna_slice_text(text)).len == 0;
}

static bool valid_slug(const char *slug) {
    if (*slug == '\0') {
        return false;
    }
    for (; *slug != '\0'; ++slug) {
        if ((*slug < 'a' || *slug > 'z') && (*slug < '0' || *slug > '9') && *slug != '-') {
            return false;
        }
    }
    return true;
}

static bool extra_attempts(tuna_request *request, const char *value) {
    int64_t number = 0;
    for (; *value != '\0'; ++value) {
        if (*value < '0' || *value > '9') {
            return false;
        }
        number = number * 10 + (*value - '0');
        if (number > TUNA_MAX_EXTRA) {
            return false;
        }
    }
    request->extra_attempts = number;
    request->has_extra = true;
    return number != 0;
}

#ifndef _WIN32
/* Lexical joining must also collapse a nonexistent directory followed by "..".
 * Keep leading parent components on relative paths, and never cross a root. */
static void clean_join(char *path) {
    bool rooted = path[0] == '/';
    size_t used = rooted ? 1 : 0;
    size_t floor = used;
    const char *cursor = path;
    while (*cursor != '\0') {
        if (*cursor == '/') {
            ++cursor;
            continue;
        }
        const char *part = cursor;
        while (*cursor != '\0' && *cursor != '/') {
            ++cursor;
        }
        size_t length = (size_t)(cursor - part);
        if (length == 1 && part[0] == '.') {
            continue;
        }
        bool up = length == 2 && part[0] == '.' && part[1] == '.';
        if (up && used > floor) {
            while (used > floor && path[used - 1] != '/') {
                --used;
            }
            if (used > floor) {
                --used;
            }
            continue;
        }
        if (up && rooted) {
            continue;
        }
        if (used != 0 && path[used - 1] != '/') {
            path[used++] = '/';
        }
        memmove(path + used, part, length);
        used += length;
        if (up) {
            floor = used;
        }
    }
    path[used] = '\0';
}
#endif

static const char *joined(tuna_arena *arena, const char *root, const char *slug, const char *base) {
    size_t root_size = strlen(root);
    size_t slug_size = strlen(slug);
    size_t base_size = strlen(base);
    size_t size;
    if (!tuna_size_add(root_size, slug_size, &size) || !tuna_size_add(size, base_size, &size) ||
        !tuna_size_add(size, 3, &size)) {
        return NULL;
    }
    char *path = tuna_arena_alloc(arena, size);
    if (path == NULL) {
        return NULL;
    }
    memcpy(path, root, root_size);
    size_t used = root_size;
#ifdef _WIN32
    const char separator = '\\';
    if (used != 0 && path[used - 1] != '\\' && path[used - 1] != '/' &&
        !(used == 2 && path[1] == ':')) {
        path[used++] = separator;
    }
#else
    const char separator = '/';
    path[used++] = separator;
#endif
    memcpy(path + used, slug, slug_size);
    used += slug_size;
    path[used++] = separator;
    memcpy(path + used, base, base_size + 1);
#ifndef _WIN32
    clean_join(path);
#endif
    return path;
}

static bool resolve_paths(tuna_arena *arena, const char *root, const flags *parsed, tuna_options *options) {
    if (parsed->root != NULL) {
        if (blank(parsed->root)) {
            return usage("--root must not be empty");
        }
        if (parsed->slug == NULL) {
            return usage("--root requires --slug");
        }
        root = parsed->root;
    }
    if (parsed->slug != NULL) {
        if (!valid_slug(parsed->slug)) {
            return quoted_error(arena, "invalid slug: ", parsed->slug);
        }
        if (blank(root)) {
            root = ".agent-ops";
        }
        if (!tuna_valid_utf8(tuna_slice_text(root))) {
            return usage("invalid UTF-8 in root");
        }
        if (options->tasks == NULL) {
            options->tasks = joined(arena, root, parsed->slug, "tasks.json");
        }
        if (options->spec == NULL) {
            options->spec = joined(arena, root, parsed->slug, "SPEC.md");
        }
        if (options->tasks == NULL || options->spec == NULL) {
            return usage("out of memory");
        }
    }
    if (options->tasks == NULL || *options->tasks == '\0') {
        return usage("--tasks is required");
    }
    return true;
}

static bool check_command(const flags *parsed, tuna_options *options) {
    tuna_request *request = &options->request;
    bool write = options->command == TUNA_CMD_START || options->command == TUNA_CMD_RECORD;
    if (write && parsed->positionals != 1) {
        fprintf(stderr, "%s requires exactly one id\n", options->name);
        return false;
    }
    if (options->command == TUNA_CMD_RECORD) {
        if (parsed->actions != 1) {
            return usage("record requires exactly one of --review, --success, --fail, --block, --reopen");
        }
        if (request->has_extra && request->action != TUNA_REOPEN) {
            return usage("--extra-attempts requires --reopen");
        }
        if ((request->action == TUNA_BLOCK || request->action == TUNA_REOPEN) &&
            (!request->has_reason || tuna_trim_space(request->reason).len == 0)) {
            fprintf(stderr, "%s requires a non-empty --reason\n", parsed->kind);
            return false;
        }
        return true;
    }
    if (parsed->actions != 0 || request->has_reason || request->has_extra) {
        return usage("record flags require record");
    }
    if (!write && parsed->positionals != 0) {
        return flag_error("unexpected positional argument: ", request->id);
    }
    if (options->command == TUNA_CMD_VALIDATE && (options->spec == NULL || *options->spec == '\0')) {
        return usage("--spec is required");
    }
    return true;
}

static bool action_flag(tuna_slice name, tuna_action *action) {
    static const struct {
        const char *name;
        tuna_action action;
    } kinds[] = {
        {"--review", TUNA_REVIEW}, {"--success", TUNA_SUCCESS}, {"--fail", TUNA_FAIL},
        {"--block", TUNA_BLOCK}, {"--reopen", TUNA_REOPEN}
    };
    for (size_t i = 0; i < sizeof(kinds) / sizeof(*kinds); ++i) {
        if (tuna_slice_equal(name, tuna_slice_text(kinds[i].name))) {
            *action = kinds[i].action;
            return true;
        }
    }
    return false;
}

static bool parse_flags(tuna_arena *arena, int argc, char **argv, flags *parsed, tuna_options *options) {
    tuna_request *request = &options->request;
    for (int i = 1; i < argc; ++i) {
        const char *arg = argv[i];
        if (*arg != '-') {
            if (parsed->positionals++ == 0) {
                request->id = tuna_slice_text(arg);
            }
            continue;
        }
        const char *equal = strchr(arg, '=');
        tuna_slice name = tuna_slice_make(arg, equal == NULL ? strlen(arg) : (size_t)(equal - arg));
        if (action_flag(name, &request->action)) {
            if (equal != NULL) {
                return flag_error("unexpected value for ", name);
            }
            ++parsed->actions;
            parsed->kind = arg;
            continue;
        }
        const char **slot = NULL;
        if (tuna_slice_equal(name, TUNA_SLICE("--tasks"))) {
            slot = &options->tasks;
        } else if (tuna_slice_equal(name, TUNA_SLICE("--spec"))) {
            slot = &options->spec;
        } else if (tuna_slice_equal(name, TUNA_SLICE("--slug"))) {
            slot = &parsed->slug;
        } else if (tuna_slice_equal(name, TUNA_SLICE("--root"))) {
            slot = &parsed->root;
        } else if (!tuna_slice_equal(name, TUNA_SLICE("--reason")) &&
                   !tuna_slice_equal(name, TUNA_SLICE("--extra-attempts"))) {
            return flag_error("unknown flag: ", name);
        }
        if (equal == NULL && (i + 1 == argc || strncmp(argv[i + 1], "--", 2) == 0)) {
            return flag_error("missing value for ", name);
        }
        const char *value = equal == NULL ? argv[++i] : equal + 1;
        if (slot != NULL) {
            *slot = value;
        } else if (tuna_slice_equal(name, TUNA_SLICE("--reason"))) {
            request->reason = tuna_slice_text(value);
            request->has_reason = true;
        } else if (!extra_attempts(request, value)) {
            return quoted_error(arena, "invalid value for --extra-attempts: ", value);
        }
    }
    return true;
}

bool tuna_parse_options(tuna_arena *arena, int argc, char **argv, const char *root, tuna_options *options) {
    memset(options, 0, sizeof(*options));
    if (argc < 1) {
        return usage("command is required");
    }
    for (int i = 0; i < argc; ++i) {
        if (!tuna_valid_utf8(tuna_slice_text(argv[i]))) {
            return usage("invalid UTF-8 in argument");
        }
    }
    options->name = argv[0];
    options->request.reason = TUNA_SLICE("");
    if (strcmp(argv[0], "version") == 0 || strcmp(argv[0], "--version") == 0) {
        options->name = "version";
        options->command = TUNA_CMD_VERSION;
        return argc == 1 || usage("version takes no arguments");
    }
    if (strcmp(argv[0], "validate") == 0) {
        options->command = TUNA_CMD_VALIDATE;
    } else if (strcmp(argv[0], "next") == 0) {
        options->command = TUNA_CMD_NEXT;
    } else if (strcmp(argv[0], "status") == 0) {
        options->command = TUNA_CMD_STATUS;
    } else if (strcmp(argv[0], "start") == 0) {
        options->command = TUNA_CMD_START;
        options->request.action = TUNA_START;
    } else if (strcmp(argv[0], "record") == 0) {
        options->command = TUNA_CMD_RECORD;
    } else {
        return flag_error("unknown command: ", tuna_slice_text(argv[0]));
    }
    flags parsed = {0};
    return parse_flags(arena, argc, argv, &parsed, options) &&
           resolve_paths(arena, root, &parsed, options) && check_command(&parsed, options);
}
