#include "tuna/cli.h"

#include <stdio.h>

#include "options.h"
#include "tuna/fault.h"
#include "tuna/json.h"
#include "tuna/os.h"
#include "tuna/spec.h"
#include "tuna/validate.h"
#include "tuna/version.h"

typedef struct invocation {
    tuna_options options;
    tuna_plan plan;
    tuna_graph *graph;
    tuna_errors errors;
    tuna_change change;
    tuna_io_error io;
    const char *message;
    tuna_writer writer;
    char stamp[TUNA_STAMP_SIZE];
} invocation;

static tuna_result timeout_error(tuna_arena *arena, invocation *run) {
    tuna_slice quoted;
    tuna_result result = tuna_quote(arena, tuna_slice_text(run->io.path), &quoted);
    if (result != TUNA_OK) {
        return result;
    }
    tuna_slice parts[] = {TUNA_SLICE("lock "), quoted, TUNA_SLICE(": timed out acquiring lock")};
    tuna_slice message;
    result = tuna_join(arena, parts, sizeof(parts) / sizeof(*parts), &message);
    if (result != TUNA_OK) {
        return result;
    }
    memset(&run->io, 0, sizeof(run->io));
    return tuna_error_add(arena, &run->errors, "LOCK_TIMEOUT", TUNA_SLICE(""), message);
}

static tuna_result mutate(invocation *run, tuna_file *file) {
    tuna_request *request = &run->options.request;
    if (request->action == TUNA_START || request->action == TUNA_REOPEN) {
        if (!tuna_os_utc(run->stamp, false)) {
            run->message = "cannot read UTC clock";
            return TUNA_ERROR_INPUT;
        }
        request->now = tuna_slice_text(run->stamp);
    }
    tuna_result result = TUNA_MEASURE(STATE, tuna_state_apply(&run->plan, request, &run->change,
                                                             &run->errors, &run->message));
    if (result == TUNA_OK && run->errors.count == 0 && run->change.changed) {
        result = TUNA_MEASURE(PERSISTENCE, tuna_os_store(file, &run->plan, &run->writer));
    }
    return result;
}

static tuna_result execute(tuna_arena *arena, invocation *run) {
    tuna_command command = run->options.command;
    if (command == TUNA_CMD_VERSION) {
        return TUNA_OK;
    }
    bool writing = command == TUNA_CMD_START || command == TUNA_CMD_RECORD;
    tuna_slice input;
    tuna_file *file;
    tuna_result result = TUNA_MEASURE(READ, tuna_os_load(arena, run->options.tasks, writing,
                                                        &file, &input, &run->io));
    if (result != TUNA_OK) {
        return run->io.timed_out ? timeout_error(arena, run) : result;
    }
    result = TUNA_MEASURE(PARSE, tuna_plan_parse(arena, input, &run->plan, &run->message));
    if (result == TUNA_OK && command == TUNA_CMD_VALIDATE) {
        result = TUNA_MEASURE(READ, tuna_spec_check(arena, run->options.spec, &run->plan,
                                                    &run->errors, &run->io));
    }
    if (result == TUNA_OK) {
        /* Mutations have their own ordered domain checks. Running structural
         * validation first would change which operations are admissible. */
        result = writing ? mutate(run, file)
                         : TUNA_MEASURE(STRUCTURAL, tuna_structural(arena, &run->plan,
                                                                    &run->graph, &run->errors));
    }
    tuna_result closed = tuna_os_finish(file);
    return result == TUNA_OK ? closed : result;
}

static tuna_result write_data(invocation *run) {
    tuna_writer *out = &run->writer;
    if (run->errors.count != 0) {
        tuna_write_text(out, "null");
        return out->result;
    }
    switch (run->options.command) {
        case TUNA_CMD_VERSION:
            tuna_write_version(out);
            break;
        case TUNA_CMD_VALIDATE:
            tuna_write_text(out, "{\"spec_id\":");
            tuna_write_string(out, tuna_spec_id(&run->plan));
            tuna_write_text(out, ",\"max_attempts\":");
            tuna_write_int(out, tuna_max_attempts(&run->plan));
            tuna_write_text(out, ",\"task_count\":");
            tuna_write_int(out, run->plan.count);
            tuna_write_text(out, "}");
            break;
        case TUNA_CMD_NEXT:
            return TUNA_MEASURE(QUERY, tuna_query_next(out, run->graph));
        case TUNA_CMD_STATUS:
            return TUNA_MEASURE(QUERY, tuna_query_status(out, run->graph));
        case TUNA_CMD_RECORD:
        case TUNA_CMD_START: {
            tuna_action action = run->options.request.action;
            const bool *escalate = action == TUNA_FAIL || action == TUNA_BLOCK ? &run->change.escalate : NULL;
            tuna_write_task(out, run->change.task, escalate);
            break;
        }
    }
    return out->result;
}

static tuna_result emit(invocation *run) {
    tuna_writer *out = &run->writer;
    tuna_writer_init(out, tuna_os_stdout, &run->io);
    tuna_write_text(out, "{\"ok\":");
    tuna_write_bool(out, run->errors.count == 0);
    tuna_write_text(out, ",\"command\":");
    tuna_write_string(out, tuna_slice_text(run->options.name));
    tuna_write_text(out, ",\"data\":");
    tuna_result result = write_data(run);
    if (result != TUNA_OK) {
        return result;
    }
    tuna_write_text(out, ",\"errors\":");
    tuna_write_errors(out, &run->errors);
    tuna_write_text(out, "}\n");
    return tuna_writer_flush(out);
}

int tuna_cli(tuna_arena *arena, int argc, char **argv, const char *root) {
    invocation run = {0};
    if (!tuna_parse_options(arena, argc, argv, root, &run.options)) {
        return 2;
    }
    tuna_result result = execute(arena, &run);
    if (result == TUNA_OK) {
        result = TUNA_MEASURE(RESPONSE, emit(&run));
    }
    switch (result) {
        case TUNA_OK:
            return run.errors.count == 0 ? 0 : 1;
        case TUNA_ERROR_MEMORY:
            fputs(arena->limit_reached ? "memory limit exceeded\n" : "out of memory\n", stderr);
            break;
        case TUNA_ERROR_INPUT:
            fprintf(stderr, "%s\n", run.message != NULL ? run.message : "invalid input");
            break;
        case TUNA_ERROR_IO:
            tuna_os_diagnose(&run.io);
            break;
    }
    return 2;
}
