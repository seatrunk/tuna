#ifdef _WIN32
#ifndef _WIN32_WINNT
#define _WIN32_WINNT 0x0A00
#endif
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

#include <stdio.h>
#include <stdlib.h>

#include "tuna/cli.h"
#include "tuna/fault.h"

static int finish(tuna_arena *arena, int status) {
#ifdef TUNA_TESTING
    tuna_fault_report(&arena->stats);
#endif
    tuna_arena_destroy(arena);
    return status;
}

#ifdef _WIN32
static char *utf8(tuna_arena *arena, const wchar_t *text) {
    int length = WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, text, -1, NULL, 0, NULL, NULL);
    if (length <= 0) {
        return NULL;
    }
    char *result = tuna_arena_alloc(arena, (size_t)length);
    if (result == NULL || WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, text, -1,
                                              result, length, NULL, NULL) != length) {
        return NULL;
    }
    return result;
}

int wmain(int argc, wchar_t **argv) {
    tuna_arena arena;
    tuna_arena_init(&arena, TUNA_MAX_MEMORY_BYTES);
    (void)_setmode(_fileno(stderr), _O_BINARY);
    int count = argc > 0 ? argc - 1 : 0;
    char **args = NULL;
    const char *root = NULL;
    if (count != 0) {
        args = tuna_arena_array(&arena, (size_t)count, sizeof(*args));
        if (args == NULL) {
            fputs("out of memory\n", stderr);
            return finish(&arena, 2);
        }
        for (int i = 0; i < count; ++i) {
            args[i] = utf8(&arena, argv[i + 1]);
            if (args[i] == NULL) {
                fputs("cannot decode argument\n", stderr);
                return finish(&arena, 2);
            }
        }
        if (strcmp(args[0], "version") != 0 && strcmp(args[0], "--version") != 0) {
            const wchar_t *value = _wgetenv(L"TUNA_ROOT");
            if (value != NULL && (root = utf8(&arena, value)) == NULL) {
                fputs("cannot decode TUNA_ROOT\n", stderr);
                return finish(&arena, 2);
            }
        }
    }
    return finish(&arena, tuna_cli(&arena, count, args, root));
}
#else
int main(int argc, char **argv) {
    tuna_arena arena;
    tuna_arena_init(&arena, TUNA_MAX_MEMORY_BYTES);
    /* Surface a closed pipe as an I/O failure, including after a replacement. */
    if (signal(SIGPIPE, SIG_IGN) == SIG_ERR) {
        fputs("cannot configure SIGPIPE\n", stderr);
        return finish(&arena, 2);
    }
    return finish(&arena, tuna_cli(&arena, argc > 0 ? argc - 1 : 0,
                                    argc > 0 ? argv + 1 : NULL, getenv("TUNA_ROOT")));
}
#endif
