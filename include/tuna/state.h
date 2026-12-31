#ifndef TUNA_STATE_H
#define TUNA_STATE_H

#include "tuna/plan.h"

typedef enum tuna_action {
    TUNA_REVIEW,
    TUNA_SUCCESS,
    TUNA_FAIL,
    TUNA_BLOCK,
    TUNA_REOPEN,
    TUNA_START
} tuna_action;

typedef struct tuna_request {
    tuna_action action;
    tuna_slice id;
    tuna_slice reason;
    tuna_slice now;
    int64_t extra_attempts;
    bool has_reason;
    bool has_extra;
} tuna_request;

typedef struct tuna_change {
    tuna_task *task;
    bool changed;
    bool escalate;
} tuna_change;

/* Supply now in UTC RFC 3339 to the second for start/reopen. Domain failures
 * append one error and return TUNA_OK. The plan retains reason and now. */
tuna_result tuna_state_apply(tuna_plan *plan, const tuna_request *request, tuna_change *change,
                             tuna_errors *errors, const char **error);

#endif
