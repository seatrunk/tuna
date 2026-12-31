/* Only linked into instrumented executables. No runtime switches in production. */
#if defined(TUNA_TESTING) && !defined(_WIN32) && !defined(_POSIX_C_SOURCE) && \
    !defined(_GNU_SOURCE) && !defined(_DARWIN_C_SOURCE)
#define _POSIX_C_SOURCE 200809L
#endif

#include "tuna/fault.h"

#ifdef TUNA_TESTING

#ifdef _WIN32
#include <windows.h>
#else
#include <time.h>
#endif

#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

#include "../os/native.h"

static const char *const names[] = {
    "alloc", "stat", "open", "read", "lock_open", "lock_acquire", "lock_metadata",
    "lock_held", "temp_create", "temp_mode", "temp_write", "temp_short_write",
    "temp_sync", "temp_close", "rename", "after_rename", "directory_sync", "stdout_write",
#ifdef __APPLE__
    "lock_enoent",
#endif
};

_Static_assert(sizeof(names) / sizeof(*names) == TUNA_FAULT_COUNT, "update fault names");

typedef struct injection {
    tuna_fault_point point;
    uint64_t occurrence;
} injection;

static uint64_t calls[TUNA_FAULT_COUNT];
static bool initialized;
static injection failure;
static injection crash;
static uint32_t hold_ms;

typedef struct interval_record {
    uint64_t start;
    uint64_t total;
    bool active;
} interval_record;

/* The instrumented executable runs exactly one command on one thread. */
static interval_record intervals[TUNA_TIME_COUNT];
static const char *const interval_names[] = {
    "lock_wait", "read", "parse", "structural", "state", "query",
    "response", "plan_stream", "persistence"
};
_Static_assert(sizeof(interval_names) / sizeof(*interval_names) == TUNA_TIME_COUNT,
               "update timing names");

static bool stats_enabled(void) {
    static int enabled;
    if (enabled == 0) {
        const char *value = getenv("TUNA_STATS");
        enabled = value != NULL && strcmp(value, "1") == 0 ? 1 : -1;
    }
    return enabled == 1;
}

/* UINT64_MAX marks an unavailable measurement, serialized as null. */
static uint64_t monotonic_ns(void) {
    const uint64_t scale = UINT64_C(1000000000);
#ifdef _WIN32
    static uint64_t rate;
    LARGE_INTEGER ticks;
    if (rate == 0) {
        LARGE_INTEGER frequency;
        if (!QueryPerformanceFrequency(&frequency) || frequency.QuadPart <= 0 ||
            (uint64_t)frequency.QuadPart > UINT64_MAX / scale) {
            return UINT64_MAX;
        }
        rate = (uint64_t)frequency.QuadPart;
    }
    if (!QueryPerformanceCounter(&ticks) || ticks.QuadPart < 0) {
        return UINT64_MAX;
    }
    uint64_t count = (uint64_t)ticks.QuadPart;
    if (count / rate >= UINT64_MAX / scale) {
        return UINT64_MAX;
    }
    return count / rate * scale + (count % rate) * scale / rate;
#else
    struct timespec value;
    if (clock_gettime(CLOCK_MONOTONIC, &value) != 0 || value.tv_sec < 0 ||
        (uint64_t)value.tv_sec >= UINT64_MAX / scale) {
        return UINT64_MAX;
    }
    return (uint64_t)value.tv_sec * scale + (uint64_t)value.tv_nsec;
#endif
}

static uint64_t sum_ns(uint64_t a, uint64_t b) {
    return a > UINT64_MAX - b ? UINT64_MAX : a + b;
}

void tuna_time_begin(tuna_interval interval) {
    if (stats_enabled()) {
        interval_record *record = &intervals[interval];
        record->start = monotonic_ns();
        record->active = true;
    }
}

void tuna_time_end(tuna_interval interval) {
    interval_record *record = &intervals[interval];
    if (record->active) {
        uint64_t now = monotonic_ns();
        record->active = false;
        if (now == UINT64_MAX || now < record->start) {
            record->total = UINT64_MAX;
        } else {
            record->total = sum_ns(record->total, now - record->start);
        }
    }
}

tuna_result tuna_time_done(tuna_interval interval, tuna_result result) {
    tuna_time_end(interval);
    return result;
}

static void write_ns(const char *name, uint64_t ns) {
    fprintf(stderr, "\"%s\":", name);
    if (ns == UINT64_MAX) {
        fputs("null", stderr);
    } else {
        fprintf(stderr, "%" PRIu64, ns);
    }
}

static void write_timings(void) {
    uint64_t processing = sum_ns(intervals[TUNA_TIME_PARSE].total, intervals[TUNA_TIME_STRUCTURAL].total);
    processing = sum_ns(processing, intervals[TUNA_TIME_STATE].total);
    processing = sum_ns(processing, intervals[TUNA_TIME_QUERY].total);
    uint64_t serialization = sum_ns(intervals[TUNA_TIME_PLAN_STREAM].total, intervals[TUNA_TIME_RESPONSE].total);
    fputs("},\"timings_ns\":{", stderr);
    for (size_t i = 0; i < TUNA_TIME_COUNT; ++i) {
        write_ns(interval_names[i], intervals[i].total);
        fputc(',', stderr);
    }
    write_ns("processing", processing);
    fputc(',', stderr);
    write_ns("serialization", serialization);
    fputs("}}\n", stderr);
}

static uint64_t decimal(const char *text, uint64_t limit) {
    uint64_t number = 0;
    if (text == NULL) {
        return 0;
    }
    for (; *text != '\0'; ++text) {
        if (*text < '0' || *text > '9') {
            return 0;
        }
        uint64_t digit = (uint64_t)(*text - '0');
        if (digit > limit || number > (limit - digit) / 10) {
            return 0;
        }
        number = number * 10 + digit;
    }
    return number;
}

/* A reduced limit exercises input/output boundaries without a large fixture.
 * The instrumented executable cannot raise the compiled-in limit. */
size_t tuna_test_plan_limit(void) {
    uint64_t limit = decimal(getenv("TUNA_TEST_PLAN_LIMIT"), TUNA_MAX_INPUT_BYTES);
    return limit == 0 ? TUNA_MAX_INPUT_BYTES : (size_t)limit;
}

static injection setting(const char *text) {
    injection result = {TUNA_FAULT_COUNT, 0};
    if (text == NULL) {
        return result;
    }
    const char *colon = strchr(text, ':');
    size_t length = colon == NULL ? strlen(text) : (size_t)(colon - text);
    for (size_t i = 0; i < TUNA_FAULT_COUNT; ++i) {
        if (strlen(names[i]) == length && memcmp(text, names[i], length) == 0) {
            result.point = (tuna_fault_point)i;
            result.occurrence = colon == NULL ? 1 : decimal(colon + 1, UINT64_MAX);
            break;
        }
    }
    return result;
}

bool tuna_fault_triggered(tuna_fault_point point) {
    if (!initialized) {
        failure = setting(getenv("TUNA_FAIL"));
        crash = setting(getenv("TUNA_CRASH"));
        hold_ms = (uint32_t)decimal(getenv("TUNA_HOLD_MS"), 60000);
        initialized = true;
    }
    uint64_t current = ++calls[point];
    if (point == crash.point && current == crash.occurrence) {
        _Exit(86);
    }
    return point == failure.point && current == failure.occurrence;
}

uint32_t tuna_fault_hold_ms(void) {
    return hold_ms;
}

void tuna_fault_report(const tuna_arena_stats *stats) {
    if (!stats_enabled()) {
        return;
    }
    fprintf(stderr,
            "{\"requested\":%" PRIu64 ",\"used\":%" PRIu64 ",\"reserved\":%" PRIu64
            ",\"peak_reserved\":%" PRIu64 ",\"allocations\":%" PRIu64
            ",\"blocks\":%" PRIu64 ",\"faults\":{",
            stats->requested, stats->used, stats->reserved, stats->peak_reserved,
            stats->allocations, stats->blocks);
    for (size_t i = 0; i < TUNA_FAULT_COUNT; ++i) {
        fprintf(stderr, "%s\"%s\":%" PRIu64, i == 0 ? "" : ",", names[i], calls[i]);
    }
    write_timings();
}

#endif
