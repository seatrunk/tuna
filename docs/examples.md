# Task examples

Use a verified executable named `tuna` in the current shell. Run the setup
from the repository root in a fresh Bash session. The setup enables
`set -eu`, so an error can close that session. Only disposable copies of the
[example SPEC](../examples/demo/SPEC.md) and [plan](../examples/demo/tasks.json)
will change.

```bash
set -eu
TUNA_ROOT=$(mktemp -d)
export TUNA_ROOT
cp -R examples/demo "$TUNA_ROOT/success"
cp -R examples/demo "$TUNA_ROOT/recovery"
```

## Complete one task

```bash
tuna validate --slug success
tuna next --slug success
tuna start T-01 --slug success
tuna record T-01 --review --slug success
tuna record T-01 --success --slug success
tuna status --slug success
```

The final result has `data.complete` set to `true` and `data.counts.done`
equal to `1`. The [Quickstart](../README.md#quickstart-60-seconds) shows the
complete responses. The example simulates a worker outcome. Tuna never runs
the text in `verification`.

## Recover after a failed attempt

```bash
tuna validate --slug recovery
tuna start T-01 --slug recovery
tuna record T-01 --fail --reason "Check failed" --slug recovery
tuna record T-01 --block --reason "Waiting for input" --slug recovery
tuna record T-01 --reopen --reason "Input received" --slug recovery
tuna start T-01 --slug recovery
tuna record T-01 --success --slug recovery
tuna status --slug recovery
```

The failed attempt returns the task to `pending` at tier `medium` with
`attempts` equal to `1`. Blocking sets `escalate` to `true`. Reopening
keeps the counter and records the reason with zero extra attempts because
the default limit is three. The second claim succeeds and the final task
is `done`. If a write loses its reply, follow the
[recovery procedure](migration.md#rollback) before proceeding.

Use a new temporary directory to repeat either example. Unset `TUNA_ROOT`
when finished.
