#ifndef TUNA_OS_H
#define TUNA_OS_H

#include "tuna/writer.h"

typedef struct tuna_file tuna_file;

/* A failed replacement can already be visible. Never auto-replay a mutation. */
typedef struct tuna_io_error {
    const char *operation;
    const char *path;
    const char *temporary;
    unsigned long code;
    bool timed_out;
    bool replaced;
#ifdef _WIN32
    char console_tail[3];
    size_t console_used;
#endif
} tuna_io_error;

typedef bool (*tuna_scan_fn)(void *context, tuna_slice line);

/* On success the caller owns the open transaction until tuna_os_finish().
 * Writes preflight the input, lock the sibling sentinel and read again.
 * The path, arena and error storage must outlive the transaction. */
tuna_result tuna_os_load(tuna_arena *arena, const char *path, bool writing,
                         tuna_file **file, tuna_slice *input, tuna_io_error *error);
tuna_result tuna_os_store(tuna_file *file, const tuna_plan *plan, tuna_writer *writer);
tuna_result tuna_os_finish(tuna_file *file);

/* Scanner lines are borrowed until the callback returns. False stops early. */
tuna_result tuna_os_scan(tuna_arena *arena, const char *path, tuna_scan_fn scan,
                         void *context, tuna_io_error *error);
tuna_result tuna_os_stdout(void *context, const char *bytes, size_t count);
void tuna_os_diagnose(const tuna_io_error *error);

/* RFC 3339, UTC. Fractional seconds are used only for sentinel metadata. */
#define TUNA_STAMP_SIZE 31
bool tuna_os_utc(char stamp[TUNA_STAMP_SIZE], bool fractional);

#endif
