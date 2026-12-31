#ifndef TUNA_FAULT_H
#define TUNA_FAULT_H

#include <stdbool.h>

typedef enum tuna_fault_point {
    TUNA_FAULT_ALLOC = 0,
    TUNA_FAULT_STAT,
    TUNA_FAULT_OPEN,
    TUNA_FAULT_READ,
    TUNA_FAULT_LOCK_OPEN,
    TUNA_FAULT_LOCK_ACQUIRE,
    TUNA_FAULT_LOCK_METADATA,
    TUNA_FAULT_LOCK_HELD,
    TUNA_FAULT_TEMP_CREATE,
    TUNA_FAULT_TEMP_MODE,
    TUNA_FAULT_TEMP_WRITE,
    TUNA_FAULT_TEMP_SHORT_WRITE,
    TUNA_FAULT_TEMP_SYNC,
    TUNA_FAULT_TEMP_CLOSE,
    TUNA_FAULT_RENAME,
    TUNA_FAULT_AFTER_RENAME,
    TUNA_FAULT_DIRECTORY_SYNC,
    TUNA_FAULT_STDOUT_WRITE,
#ifdef __APPLE__
    TUNA_FAULT_LOCK_ENOENT,
#endif
    TUNA_FAULT_COUNT
} tuna_fault_point;

#ifdef TUNA_TESTING

#include "tuna/arena.h"

bool tuna_fault_triggered(tuna_fault_point point);
size_t tuna_test_plan_limit(void);
void tuna_fault_report(const tuna_arena_stats *stats);
#define TUNA_FAULT(point) tuna_fault_triggered(point)

typedef enum tuna_interval {
    TUNA_TIME_LOCK_WAIT, TUNA_TIME_READ, TUNA_TIME_PARSE, TUNA_TIME_STRUCTURAL,
    TUNA_TIME_STATE, TUNA_TIME_QUERY, TUNA_TIME_RESPONSE, TUNA_TIME_PLAN_STREAM,
    TUNA_TIME_PERSISTENCE, TUNA_TIME_COUNT
} tuna_interval;

void tuna_time_begin(tuna_interval interval);
void tuna_time_end(tuna_interval interval);
tuna_result tuna_time_done(tuna_interval interval, tuna_result result);

#define TUNA_BEGIN(id) tuna_time_begin(TUNA_TIME_##id)
#define TUNA_END(id) tuna_time_end(TUNA_TIME_##id)
#define TUNA_MEASURE(id, expression) \
    (tuna_time_begin(TUNA_TIME_##id), tuna_time_done(TUNA_TIME_##id, (expression)))
#else
#define TUNA_FAULT(point) (false)
#define TUNA_BEGIN(id) ((void)0)
#define TUNA_END(id) ((void)0)
#define TUNA_MEASURE(id, expression) (expression)
#endif

#endif
