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
    TUNA_FAULT_COUNT
} tuna_fault_point;

#ifdef TUNA_TESTING

#include "tuna/arena.h"

bool tuna_fault_triggered(tuna_fault_point point);
void tuna_fault_report(const tuna_arena_stats *stats);
#define TUNA_FAULT(point) tuna_fault_triggered(point)
#else
#define TUNA_FAULT(point) (false)
#endif

#endif
