#include "native.h"

#include <stdio.h>
#include "tuna/fault.h"

#define TUNA_LOCK_WAIT_MS 2000u
#define TUNA_LOCK_POLL_MS 10u
#define TUNA_SCAN_BYTES ((size_t)65536)

static size_t plan_limit(void) {
#ifdef TUNA_TESTING
    return tuna_test_plan_limit();
#else
    return TUNA_MAX_INPUT_BYTES;
#endif
}

static tuna_result prepare_file(tuna_file *file, tuna_arena *arena, const char *path,
                                bool writing, tuna_io_error *error) {
    memset(file, 0, sizeof(*file));
    memset(error, 0, sizeof(*error));
    file->error = error;
    file->path = path;
    file->writing = writing;
    file->dir = file->lock = file->input = file->output = TUNA_CLOSED;
    if (writing) {
        const char *name = path;
        for (const char *p = path; *p != '\0'; ++p) {
            if (*p == '/'
#ifdef _WIN32
                || *p == '\\' || (*p == ':' && p == path + 1)
#endif
            ) {
                name = p + 1;
            }
        }
        if (*name == '\0' || strcmp(name, TUNA_LOCK_NAME) == 0) {
            return tuna_io_fail(file, "invalid tasks file", path, 0);
        }
        size_t prefix = (size_t)(name - path);
        file->name = name;
        file->parent = prefix == 0 ? "." : tuna_arena_text(arena, tuna_slice_make(path, prefix));
        size_t bytes;
        if (file->parent == NULL || !tuna_size_add(prefix, sizeof(TUNA_LOCK_NAME), &bytes)) {
            return TUNA_ERROR_MEMORY;
        }
        char *lock = tuna_arena_alloc(arena, bytes);
        if (lock == NULL) {
            return TUNA_ERROR_MEMORY;
        }
        memcpy(lock, path, prefix);
        memcpy(lock + prefix, TUNA_LOCK_NAME, sizeof(TUNA_LOCK_NAME));
        /* The native lock uses the pinned directory. Keep diagnostics in
         * the spelling of a joined sibling path, including a bare basename. */
#ifdef _WIN32
        for (size_t i = 0; i < prefix; ++i) {
            if (lock[i] == '/') {
                lock[i] = '\\';
            }
        }
        while (lock[0] == '.' && lock[1] == '\\') {
            lock += 2;
        }
#else
        while (lock[0] == '.' && lock[1] == '/') {
            lock += 2;
        }
#endif
        file->lock_path = lock;
    }
    return tuna_native_init(file, arena);
}

static tuna_result open_input(tuna_file *file) {
    if (TUNA_FAULT(TUNA_FAULT_STAT)) {
        return tuna_io_fail(file, "stat", file->path, 0);
    }
    if (TUNA_FAULT(TUNA_FAULT_OPEN)) {
        return tuna_io_fail(file, "open", file->path, 0);
    }
    return tuna_native_open(file);
}

static tuna_result read_input(tuna_file *file, char *bytes, size_t count, size_t *received) {
    if (TUNA_FAULT(TUNA_FAULT_READ)) {
        return tuna_io_fail(file, "read", file->path, 0);
    }
    return tuna_native_read(file, bytes, count, received);
}

static tuna_result read_all(tuna_file *file, tuna_arena *arena, tuna_slice *input) {
    if (file->size > plan_limit()) {
        return tuna_io_fail(file, "input exceeds size limit", file->path, 0);
    }
    size_t size = (size_t)file->size;
    size_t capacity;
    if (!tuna_size_add(size, 1, &capacity)) {
        return TUNA_ERROR_MEMORY;
    }
    char *bytes = tuna_arena_alloc(arena, capacity);
    if (bytes == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    /* Reject incomplete or growing snapshots instead of accepting a valid prefix. */
    size_t total = 0;
    while (total < capacity) {
        size_t received;
        tuna_result result = read_input(file, bytes + total, capacity - total, &received);
        if (result != TUNA_OK) {
            return result;
        }
        if (received == 0) {
            break;
        }
        total += received;
    }
    if (total != size) {
        return tuna_io_fail(file, "file size changed during read", file->path, 0);
    }
    bytes[size] = '\0';
    *input = tuna_slice_make(bytes, size);
    return TUNA_OK;
}

static void lock_metadata(tuna_file *file) {
    char stamp[TUNA_STAMP_SIZE];
    if (TUNA_FAULT(TUNA_FAULT_LOCK_METADATA) || !tuna_os_utc(stamp, true)) {
        return;
    }
    char line[80];
    int length = snprintf(line, sizeof(line), "pid=%lu timestamp=%s\n", tuna_native_pid(), stamp);
    if (length > 0 && (size_t)length < sizeof(line)) {
        tuna_native_metadata(file, line, (size_t)length);
    }
}

static tuna_result acquire(tuna_file *file) {
    if (TUNA_FAULT(TUNA_FAULT_LOCK_OPEN)) {
        return tuna_io_fail(file, "open", file->lock_path, 0);
    }
    tuna_result result = tuna_native_lock_open(file);
    if (result != TUNA_OK) {
        return result;
    }
    uint64_t start;
    if (!tuna_native_millis(&start)) {
        return tuna_io_fail(file, "monotonic clock", file->lock_path, 0);
    }
    for (;;) {
        bool acquired = false;
        if (TUNA_FAULT(TUNA_FAULT_LOCK_ACQUIRE)) {
            return tuna_io_fail(file, "lock", file->lock_path, 0);
        }
        result = tuna_native_lock_once(file, &acquired);
        if (result != TUNA_OK) {
            return result;
        }
        if (acquired) {
            TUNA_END(LOCK_WAIT);
            /* Metadata is advisory. Its failure must not invalidate the lock. */
            lock_metadata(file);
            if (TUNA_FAULT(TUNA_FAULT_LOCK_HELD)) {
                return tuna_io_fail(file, "lock", file->lock_path, 0);
            }
#ifdef TUNA_TESTING
            uint32_t hold = tuna_fault_hold_ms();
            if (hold != 0) {
                tuna_native_sleep(hold);
            }
#endif
            return TUNA_OK;
        }
        uint64_t now;
        if (!tuna_native_millis(&now) || now < start) {
            return tuna_io_fail(file, "monotonic clock", file->lock_path, 0);
        }
        if (now - start < TUNA_LOCK_WAIT_MS) {
            uint32_t remaining = TUNA_LOCK_WAIT_MS - (uint32_t)(now - start);
            tuna_native_sleep(remaining < TUNA_LOCK_POLL_MS ? remaining : TUNA_LOCK_POLL_MS);
            if (!tuna_native_millis(&now) || now < start) {
                return tuna_io_fail(file, "monotonic clock", file->lock_path, 0);
            }
        }
        if (now - start >= TUNA_LOCK_WAIT_MS) {
            file->error->timed_out = true;
            return tuna_io_fail(file, "timed out acquiring lock", file->lock_path, 0);
        }
    }
}

tuna_result tuna_os_finish(tuna_file *file) {
    if (file == NULL) {
        return TUNA_OK;
    }
    tuna_result result = tuna_native_close(file, &file->input, file->path);
    if (tuna_native_close(file, &file->lock, file->lock_path) != TUNA_OK) {
        result = TUNA_ERROR_IO;
    }
    if (tuna_native_close(file, &file->dir, file->parent) != TUNA_OK) {
        result = TUNA_ERROR_IO;
    }
    return result;
}

tuna_result tuna_os_load(tuna_arena *arena, const char *path, bool writing,
                         tuna_file **file, tuna_slice *input, tuna_io_error *error) {
    *file = NULL;
    tuna_file *source = tuna_arena_alloc(arena, sizeof(*source));
    if (source == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    tuna_result result = prepare_file(source, arena, path, writing, error);
    if (result == TUNA_OK) {
        result = open_input(source);
    }
    if (result == TUNA_OK && writing) {
        result = tuna_native_close(source, &source->input, path);
        if (result == TUNA_OK) {
            TUNA_END(READ);
            TUNA_BEGIN(LOCK_WAIT);
            result = acquire(source);
            /* On success the timer already stopped before debug metadata. */
            TUNA_END(LOCK_WAIT);
            TUNA_BEGIN(READ);
        }
        if (result == TUNA_OK) {
            result = open_input(source);
        }
    }
    if (result == TUNA_OK) {
        result = read_all(source, arena, input);
    }
    if (tuna_native_close(source, &source->input, path) != TUNA_OK && result == TUNA_OK) {
        result = TUNA_ERROR_IO;
    }
    if (result == TUNA_OK) {
        *file = source;
    } else {
        (void)tuna_os_finish(source);
    }
    return result;
}

static tuna_result scan_lines(tuna_file *file, tuna_scan_fn scan, void *context) {
    char lines[TUNA_SCAN_BYTES];
    size_t used = 0;
    size_t total = 0;
    for (;;) {
        if (used == sizeof(lines)) {
            return tuna_io_fail(file, "bufio.Scanner: token too long", file->path, 0);
        }
        size_t received;
        tuna_result result = read_input(file, lines + used, sizeof(lines) - used, &received);
        if (result != TUNA_OK) {
            return result;
        }
        if (received == 0) {
            if (used > 0) {
                (void)scan(context, tuna_slice_make(lines, used));
            }
            return TUNA_OK;
        }
        char *next = lines + used;
        char *end = next + received;
        char *line = lines;
        for (;;) {
            char *lf = memchr(next, '\n', (size_t)(end - next));
            if (lf == NULL) {
                break;
            }
            size_t length = (size_t)(lf - line);
            if (length >= TUNA_MAX_INPUT_BYTES - total) {
                return tuna_io_fail(file, "header exceeds size limit", file->path, 0);
            }
            total += length + 1;
            if (!scan(context, tuna_slice_make(line, length))) {
                return TUNA_OK;
            }
            next = line = lf + 1;
        }
        used = (size_t)(end - line);
        if (used > TUNA_MAX_INPUT_BYTES - total) {
            return tuna_io_fail(file, "header exceeds size limit", file->path, 0);
        }
        if (used != 0 && line != lines) {
            memmove(lines, line, used);
        }
    }
}

tuna_result tuna_os_scan(tuna_arena *arena, const char *path, tuna_scan_fn scan,
                         void *context, tuna_io_error *error) {
    tuna_file file;
    tuna_result result = prepare_file(&file, arena, path, false, error);
    if (result == TUNA_OK) {
        result = open_input(&file);
    }
    if (result == TUNA_OK) {
        result = scan_lines(&file, scan, context);
    }
    tuna_result closed = tuna_os_finish(&file);
    return result == TUNA_OK ? closed : result;
}

static tuna_result create_temp(tuna_file *file) {
    static const char digits[] = "0123456789abcdef";
    if (TUNA_FAULT(TUNA_FAULT_TEMP_CREATE)) {
        return tuna_io_fail(file, "create temporary file", file->path, 0);
    }
    for (unsigned int attempt = 0; attempt < 16; ++attempt) {
        unsigned char nonce[TUNA_NONCE_SIZE];
        if (!tuna_native_nonce(nonce)) {
            return tuna_io_fail(file, "random temporary file name", file->path, 0);
        }
        memcpy(file->temporary, ".tuna-", 6);
        for (size_t i = 0; i < sizeof(nonce); ++i) {
            file->temporary[6 + i * 2] = digits[nonce[i] >> 4];
            file->temporary[7 + i * 2] = digits[nonce[i] & 15];
        }
        file->temporary[sizeof(file->temporary) - 1] = '\0';
        bool exists = false;
        tuna_result result = tuna_native_create(file, &exists);
        if (result != TUNA_OK || !exists) {
            return result;
        }
    }
    return tuna_io_fail(file, "temporary file name collision", file->path, 0);
}

static tuna_result write_temp(void *context, const char *bytes, size_t count) {
    tuna_file *file = context;
    /* Charge every chunk before writing it, including indentation and the
     * final newline. A remaining budget cannot wrap on a large expansion. */
    if (count > file->output_remaining) {
        return tuna_io_fail(file, "canonical plan exceeds input size limit", file->path, 0);
    }
    file->output_remaining -= count;
    if (TUNA_FAULT(TUNA_FAULT_TEMP_WRITE)) {
        return tuna_io_fail(file, "write", file->temporary, 0);
    }
    if (TUNA_FAULT(TUNA_FAULT_TEMP_SHORT_WRITE)) {
        if (count > 1) {
            (void)tuna_native_write(file, bytes, count / 2);
        }
        return tuna_io_fail(file, "short write", file->temporary, 0);
    }
    return tuna_native_write(file, bytes, count);
}

tuna_result tuna_os_store(tuna_file *file, const tuna_plan *plan, tuna_writer *writer) {
    if (!file->writing || file->lock == TUNA_CLOSED) {
        return tuna_io_fail(file, "missing lock", file->path, 0);
    }
    tuna_result result = create_temp(file);
    if (result != TUNA_OK) {
        return result;
    }
    file->output_remaining = plan_limit();
    TUNA_BEGIN(PLAN_STREAM);
    tuna_writer_init(writer, write_temp, file);
    tuna_write_plan(writer, plan, true);
    result = tuna_writer_flush(writer);
    TUNA_END(PLAN_STREAM);
    /* Keep the temporary private until the complete snapshot has been written. */
    if (result == TUNA_OK) {
        result = TUNA_FAULT(TUNA_FAULT_TEMP_MODE)
            ? tuna_io_fail(file, "set temporary mode", file->path, 0) : tuna_native_mode(file);
    }
    if (result == TUNA_OK) {
        result = TUNA_FAULT(TUNA_FAULT_TEMP_SYNC)
            ? tuna_io_fail(file, "sync", file->temporary, 0) : tuna_native_sync(file);
    }
    bool fail_close = TUNA_FAULT(TUNA_FAULT_TEMP_CLOSE);
    if (tuna_native_close(file, &file->output, file->temporary) != TUNA_OK || fail_close) {
        result = tuna_io_fail(file, "close", file->temporary, 0);
    }
    if (result == TUNA_OK) {
        result = TUNA_FAULT(TUNA_FAULT_RENAME)
            ? tuna_io_fail(file, "rename", file->path, 0) : tuna_native_rename(file);
        if (result != TUNA_OK) {
            file->error->temporary = file->temporary;
        }
    }
    if (result != TUNA_OK) {
        if (tuna_native_remove(file) != TUNA_OK) {
            fprintf(stderr, "cannot remove temporary file %s\n", file->temporary);
        }
        return result;
    }
    file->error->replaced = true;
    if (TUNA_FAULT(TUNA_FAULT_AFTER_RENAME) || TUNA_FAULT(TUNA_FAULT_DIRECTORY_SYNC)) {
        return tuna_io_fail(file, "synchronize directory", file->parent, 0);
    }
    return tuna_native_dirsync(file);
}

void tuna_os_diagnose(const tuna_io_error *error) {
    fprintf(stderr, "%s", error->operation != NULL ? error->operation : "I/O failure");
    if (error->temporary != NULL) {
        fprintf(stderr, " %s", error->temporary);
    }
    if (error->path != NULL) {
        fprintf(stderr, " %s", error->path);
    }
    if (error->code != 0) {
#ifdef _WIN32
        fprintf(stderr, ": Windows error %lu", error->code);
#else
        fprintf(stderr, ": %s", strerror((int)error->code));
#endif
    }
    if (error->replaced) {
        fputs(" (replacement already visible, check state before retrying)", stderr);
    }
    fputc('\n', stderr);
}
