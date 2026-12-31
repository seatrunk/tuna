#ifndef TUNA_WRITER_H
#define TUNA_WRITER_H

#include "tuna/plan.h"

typedef tuna_result (*tuna_write_fn)(void *context, const char *data, size_t size);

typedef struct tuna_writer {
    tuna_write_fn write;
    void *context;
    tuna_result result;
    size_t used;
    char buffer[8192];
} tuna_writer;

/* All write failures are sticky. Check flush once the entire stream is complete. */
void tuna_writer_init(tuna_writer *writer, tuna_write_fn write, void *context);
tuna_result tuna_writer_flush(tuna_writer *writer);
void tuna_write_raw(tuna_writer *writer, tuna_slice data);
void tuna_write_text(tuna_writer *writer, const char *text);
void tuna_write_string(tuna_writer *writer, tuna_slice value);
void tuna_write_int(tuna_writer *writer, int64_t value);
void tuna_write_bool(tuna_writer *writer, bool value);
void tuna_write_errors(tuna_writer *writer, const tuna_errors *errors);

/* Pretty output includes the terminating newline. Escalate is omitted when NULL. */
void tuna_write_plan(tuna_writer *writer, const tuna_plan *plan, bool pretty);
void tuna_write_task(tuna_writer *writer, const tuna_task *task, const bool *escalate);
void tuna_write_task_pretty(tuna_writer *writer, const tuna_task *task);

#endif
