/* Only linked into instrumented executables. No runtime switches in production. */
#include "tuna/fault.h"

#ifdef TUNA_TESTING

#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

#include "../os/native.h"

static const char *const names[] = {
    "alloc", "stat", "open", "read", "lock_open", "lock_acquire", "lock_metadata",
    "lock_held", "temp_create", "temp_mode", "temp_write", "temp_short_write",
    "temp_sync", "temp_close", "rename", "after_rename", "directory_sync", "stdout_write"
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
        if (number > (limit - digit) / 10) {
            return 0;
        }
        number = number * 10 + digit;
    }
    return number;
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
    const char *enabled = getenv("TUNA_STATS");
    if (enabled == NULL || strcmp(enabled, "1") != 0) {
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
    fputs("}}\n", stderr);
}

#endif
