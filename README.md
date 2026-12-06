<p align="center">
  <img src="assets/logo.svg" alt="tuna logo" width="220" />
</p>

<h1 align="center">tuna</h1>

<p align="center">
  <strong>Deterministic compiler, scheduler, and state machine for the PM layer of multi-agent pipelines.</strong>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-%3E%3D%201.23-00ADD8?style=flat-square&logo=go" alt="Go >= 1.23" />
  <img src="https://img.shields.io/badge/dependencies-0%20(stdlib%20only)-2ea44f?style=flat-square" alt="Zero Dependencies" />
  <img src="https://img.shields.io/badge/platforms-linux%2Famd64%20%7C%20windows%2Famd64-1f2937?style=flat-square" alt="Platforms" />
  <img src="https://img.shields.io/badge/license-MIT-blue?style=flat-square" alt="License MIT" />
</p>

---

## Overview

**Tuna** is an LLM-free CLI with no external dependencies that acts as a deterministic gate between planning (`SPEC.md` / `tasks.json`) and the parallel execution of worker agents. Read-only commands produce deterministic output from the same inputs on Windows and Linux; `start` records the current UTC time.

```text
SPEC.md (Chief of Staff)
   │
   ▼
tasks.json (PM Agent) ──► tuna validate  (static linter for the DAG and scopes)
                      ──► tuna next      (ready tasks with no collisions)
                      ──► tuna start     (atomic claim with a kernel lock)
                      ──► tuna record    (transitions, tier escalation, and circuit breaker)
                      ──► tuna status    (progress, counters, and stalled tasks)
```

### Design Guarantees
- **Zero external dependencies:** Built 100% on the Go standard library (`>= 1.23`), statically compiled with `CGO_ENABLED=0`.
- **No network, no LLM, no Git automation:** Tuna calls no APIs, knows nothing about models, and never touches branches or commits. It governs only the contract and the state in `tasks.json`.
- **Safe concurrency:** Writes are guarded by an exclusive kernel lock (`syscall.Flock` on Linux and `LockFileEx` via `kernel32.dll` on Windows), combined with atomic persistence (`temp` + `Sync` + `os.Rename`).
- **Lossless round-trip:** Extra fields managed by the PM (`thread`, `branch`, `pr`, `sha`, `covers`, `title`, etc.) are preserved byte for byte via `json.RawMessage`.

---

## Install and Build

### With `go install`
```bash
go install github.com/seatrunk/tuna/cmd/tuna@latest
```

### Build from source (static binaries)

With Go 1.23 or newer, run `go build ./cmd/tuna` in the repository root.

```bash
# Linux (amd64)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/tuna ./cmd/tuna

# Windows (amd64)
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o bin/tuna.exe ./cmd/tuna
```

---

## Path Conventions

By default, each active spec lives in its own `.agent-ops/<slug>/` folder:

```text
.agent-ops/
└── <slug>/
    ├── SPEC.md
    ├── tasks.json
    └── tasks.lock   # permanent sentinel, created on demand by start/record
```

The root can be an absolute or relative path, including a directory outside the repository:

```bash
tuna status --slug my-feature --root ../plans
TUNA_ROOT=/srv/plans tuna next --slug my-feature
```

### Flag Precedence
1. **`--slug <slug>`** (validated against `^[a-z0-9-]+$`): resolves `--spec=<root>/<slug>/SPEC.md` and `--tasks=<root>/<slug>/tasks.json`. For all 5 commands, `--root <dir>` takes precedence over a non-empty, non-whitespace `TUNA_ROOT`, which takes precedence over the default `.agent-ops`.
2. **`--spec <path>` / `--tasks <path>`**: when passed together with `--slug`, they override only their own path.
3. **Without `--slug`**: `TUNA_ROOT` is ignored and `--root` is a usage error (exit `2`); there is no fallback to the root. `--tasks` is required by all 5 commands, and `--spec` is required only by `validate`.
4. Only `validate` reads `SPEC.md`; `next`, `start`, `record`, and `status` ignore `--spec`.

An empty or whitespace-only `--root` is a usage error (exit `2`). Resolving files under a nonexistent root also returns exit `2`; explicit `--spec` / `--tasks` overrides still take precedence.

---

## Command Reference

### 1. `tuna validate`
Runs the full static validation of `SPEC.md` and `tasks.json`. It never stops at the first error: it reports **every** violation found, in deterministic order.

```bash
tuna validate --slug my-feature
# or with explicit paths:
tuna validate --spec .agent-ops/my-feature/SPEC.md --tasks .agent-ops/my-feature/tasks.json
```

**Checks performed:**
- **SPEC header:** Reads only the lines before the first `## ` and requires `- **Status:** APPROVED` (backticks optional) and `- **ID:** <value>` matching the `spec_id` in `tasks.json`.
- **Structural integrity:** Required, unique IDs; `depends_on` pointing to existing IDs; a valid `status`; `attempts >= 0`; `max_attempts >= 1` at the root and, when present, in the optional per-task `max_attempts` (emitting `INVALID_MAX_ATTEMPTS` with the `task_id` for a task-level value); and `tier` in `{low, medium, high}`.
- **Cycle detection:** Rejects any cycle in `depends_on` (including self-dependency) and reports the cycle path.
- **`files_scope` normalization:** Normalizes paths with `path.Clean` (always `/`), keeps the trailing `/` for directories, and rejects absolute paths, `..`, `:`, `\`, and globs (`*`, `?`, `[`).
- **Scope collision between parallel tasks:** For every pair `(A, B)` with `status != "done"` and no transitive ancestry relation in the DAG, fails if the paths are equal or if one directory is a prefix of the other.
- **`verification` syntax:** Static validation; the command is never executed:
  - Non-empty, single-line string (no `\n` or `\r`).
  - After skipping `KEY=VAL` prefixes, the first token must start with `./` or match `^[a-zA-Z0-9][a-zA-Z0-9._-]*$` (rejects `-`, `*`, `#`, `>`, quotes, and `.` without `/`).
  - Does not end with a period (`.`).
  - The main executable cannot be a *no-op* (`true`, `:`, `exit`, `echo`, `printf`).
  - Does not contain `TODO`, `TBD`, or `FIXME`.

---

### 2. `tuna next`
Validates the structure and graph of `tasks.json` (without reading `SPEC.md`) and lists the tasks ready to run right now.

```bash
tuna next --slug my-feature
```

- `data.ready`: `pending` tasks whose `depends_on` are all `done` and whose `files_scope` does not collide with any task currently `running` or `in_review` (in file order).
- `data.blocked_tasks`: IDs currently `blocked`.

---

### 3. `tuna start <id>`
Performs the **atomic claim** of a task (`pending -> running`). It is not idempotent: if two processes race for the same task, only one wins.

```bash
tuna start T-01 --slug my-feature
```

Inside the kernel lock, it checks in this order:
1. `<id>` exists (`TASK_NOT_FOUND`).
2. `status == "pending"` (`INVALID_TRANSITION`).
3. Every task in `depends_on` is `done` (`UNMET_DEPENDENCIES`).
4. No `running` or `in_review` task collides with its `files_scope` (`SCOPE_COLLISION`).

Only the transition checks above run; structural validation is separate.

On success, it sets `status = "running"`, writes `started_at` in UTC (`RFC3339`), and persists atomically.

---

### 4. `tuna record <id>`
Records the outcome of a run under the kernel lock. Requires **exactly one** of the `--review`, `--success`, `--fail`, `--block`, or `--reopen` flags.

```bash
# Tests and static review passed; waiting for merge
tuna record T-01 --review --slug my-feature

# Merged into the main branch
tuna record T-01 --success --slug my-feature

# Verification, review, or merge failed
tuna record T-01 --fail --reason "go test ./internal/dag failed in TestCycle" --slug my-feature

# Block a task directly
tuna record T-01 --block --reason "spec contradicts the code" --slug my-feature

# Reopen a blocked task with an audit reason
tuna record T-01 --reopen --reason "upstream outage resolved" --slug my-feature

# Reopen and grant two additional attempts
tuna record T-01 --reopen --reason "needs two more attempts" --extra-attempts 2 --slug my-feature
```

The returned `data` is the updated task. For `--fail` and `--block`, Tuna appends `escalate` last, overriding any extra field of that name in the response only. For `--fail`, an omitted `--reason` preserves `last_error`; `--reason ""` writes an empty string. Repeating `--review` on `in_review` or `--success` on `done` succeeds without rewriting the file.

`--block` requires `--reason`: an absent, empty, or whitespace-only reason returns exit `2` before reading `tasks.json` or acquiring the lock. From `pending`, `running`, or `in_review`, it sets `status = "blocked"`, stores the reason unchanged in `blocked_reason`, and removes `started_at`, preserving `attempts`, `tier`, and `last_error`. The returned `data` is the task plus `"escalate": true`; repeating `--block` on `blocked` returns the same escalation without changing the task or rewriting the file. From `done`, it returns `INVALID_TRANSITION` (exit `1`). Blocking does not cascade: dependents remain `pending`, `next` and `start` keep them from running, and `status` lists them in `stalled_tasks`. There is no separate unblock command; a `blocked` task can only move forward through the auditable reopen (`--reopen`).

`--reopen` requires a non-empty `--reason` (not only whitespace). `--extra-attempts <N>` is optional and exclusive to `record --reopen`: `N` must be a positive integer written with digits only, between `1` and `1_000_000`, and both `--extra-attempts 1` and `--extra-attempts=2` are accepted. Usage or flag-validation errors return exit `2` with empty `stdout` and plain-text `stderr` before `tasks.json` is read or `tasks.lock` is acquired.

`--reopen` accepts only `blocked` tasks: `pending`, `running`, `in_review`, and `done` return `INVALID_TRANSITION` (exit `1`) without changing `tasks.json`, and an unknown ID returns `TASK_NOT_FOUND` (exit `1`). On `blocked -> pending`, it sets `status = "pending"`, removes `blocked_reason` and `started_at`, preserves `attempts`, `tier`, `last_error`, and any unknown extra fields, and appends to the end of `reopen_history` an object `{at, reason, previous_blocked_reason, extra_attempts}`: `at` is UTC `RFC3339` truncated to the second, `reason` is preserved without trimming, `previous_blocked_reason` is `""` when absent, and `extra_attempts` is the extra amount actually granted.

The effective limit is the task's valid `max_attempts` when present (an integer `>= 1`), otherwise the plan's valid global `max_attempts` (an integer `>= 1`), otherwise `3`:
- with `--extra-attempts` omitted and `attempts >= limit`, it grants `extra_attempts = 1` and sets `task.max_attempts = attempts + 1`;
- with `--extra-attempts` omitted and `attempts < limit`, it grants `extra_attempts = 0` and neither creates nor changes `task.max_attempts`;
- with `--extra-attempts N`, it grants `extra_attempts = N` and sets `task.max_attempts = max(limit, attempts) + N`.

These formulas run in `int` with no overflow check, so the results are exact whenever the sum fits in `int`.

The global `max_attempts` at the root of `tasks.json` is never changed. Success returns exit `0` with the updated task in `data` and never adds an `escalate` field; unlike `--fail` and `--block`, which overwrite `escalate` in the response, `--reopen` preserves a pre-existing unknown `escalate` field of the task as an ordinary extra field. When `record --reopen` appends to the target task's existing `reopen_history`, that value must be a JSON array of objects: a malformed value fails with exit `2` without rewriting `tasks.json`, and existing entries keep their fields, including unknown ones, across round-trips and later reopens.

---

### 5. `tuna status`
Returns a consolidated snapshot of the plan (read-only, no `--spec` needed).

```bash
tuna status --slug my-feature
```

Fields returned in `data`:
- `spec_id` and the effective `max_attempts`;
- `complete`: `true` only when `total > 0` and every task is `done`;
- `counts`: `{total, pending, running, in_review, done, blocked}`;
- `blocked_tasks`: IDs in `blocked`;
- `stalled_tasks`: computed at read time (never written to the file) as `[{"task_id", "blocked_by"}]` for every `pending` task with a transitive ancestor in `blocked` (one entry per blocked ancestor, in file order);
- `tasks`: the full task list, with extra metadata preserved.

---

## State Machine and Escalation

```mermaid
stateDiagram-v2
    [*] --> pending
    pending --> running: tuna start <id>
    running --> in_review: tuna record --review
    running --> done: tuna record --success
    in_review --> done: tuna record --success

    running --> pending: tuna record --fail (attempts < max_attempts)
    in_review --> pending: tuna record --fail (attempts < max_attempts)

    running --> blocked: tuna record --fail (attempts >= max_attempts)
    in_review --> blocked: tuna record --fail (attempts >= max_attempts)

    pending --> blocked: tuna record --block
    running --> blocked: tuna record --block
    in_review --> blocked: tuna record --block

    blocked --> pending: tuna record --reopen
```

### Circuit Breaker Rules
- **`tier` escalation on `--fail`:** On each failure, `attempts` goes up by `+1`, `started_at` is cleared, `last_error` receives `--reason` (if given), and the `tier` steps up: `low -> medium -> high` (staying at `high` once at the top).
- **Block trigger (`escalate: true`):** When `attempts` is greater than or equal to (`>=`) the task's effective `max_attempts` — evaluated after `attempts` has been incremented by `--fail` — the task moves to `blocked`, gets a `blocked_reason` (the given `--reason` or `"max_attempts reached"`), and returns `data.escalate = true`. The effective `max_attempts` is the task's valid `max_attempts` when present (an integer `>= 1`), otherwise the plan's valid global `max_attempts` (an integer `>= 1`), otherwise `3`.
- **Direct block (`--block`):** From `pending`, `running`, or `in_review`, a required non-blank `--reason` moves the task to `blocked`, stores `blocked_reason` unchanged, and clears `started_at` without changing `attempts`, `tier`, or `last_error`. It returns `data.escalate = true` even when already `blocked` (no rewrite); `done` returns `INVALID_TRANSITION` (exit `1`).
- **Passive blocking (no cascade):** Tasks that depend on a `blocked` task stay `status: "pending"` in `tasks.json`. `next` and `start` keep them from running until the root task's deadlock is resolved.
- **Auditable reopen (`--reopen`):** Moves a `blocked` task to `pending` and records the reason in `reopen_history`. It never changes `attempts` or the plan's global `max_attempts`, and it creates or updates `task.max_attempts` only when extra attempts are granted: `--extra-attempts` given, or omitted with `attempts >= limit`. With `--extra-attempts` omitted and `attempts < limit`, it grants `0` extra attempts and leaves `task.max_attempts` unchanged. The task leaves `blocked_tasks`, and `stalled_tasks` loses only the entries whose `blocked_by` is the reopened task: a `pending` dependent that still has another blocked transitive ancestor remains listed for that other ancestor. The task shows up again in `next.ready`, and `start` accepts it, only when every `depends_on` entry is `done` and its `files_scope` collides with no active task (`running` or `in_review`). Failing until the task's effective `max_attempts` is reached blocks it again with `escalate = true`, preserving the whole `reopen_history`.

---

## `tasks.json` Schema

```json
{
  "spec_id": "SPEC-001",
  "max_attempts": 3,
  "tasks": [
    {
      "id": "T-01",
      "depends_on": [],
      "files_scope": [
        "internal/dag/",
        "cmd/tuna/main.go"
      ],
      "verification": "go test -count=1 ./internal/dag",
      "status": "pending",
      "attempts": 0,
      "tier": "low",
      "title": "Implement the DAG parser and validator",
      "branch": "feat/t-01-dag",
      "thread": "thread-42"
    }
  ]
}
```

### Serialization Rules and Optional Fields
- **Read defaults:** An omitted `max_attempts` means `3`; an omitted `attempts` means `0`; an omitted or `null` `depends_on` means `[]`. Omitted optional fields stay omitted on rewrite until Tuna changes their values.
- **Per-task `max_attempts`:** Optional integer `>= 1` that overrides the global `max_attempts` for that task only; the root value is never changed by this override.
- **`reopen_history`:** Optional array of `{at, reason, previous_blocked_reason, extra_attempts}` objects appended by `record --reopen`, preserved across rewrites and later reopens.
- **Extra field preservation:** Any field outside Tuna's schema (`title`, `thread`, `branch`, `pr`, `sha`, `covers`, etc.) is kept intact as `json.RawMessage`, preserving arbitrary numeric precision and nested structure.
- **Canonical formatting:** 2-space indentation, known task keys in this schema order — `id`, `depends_on`, `files_scope`, `verification`, `status`, `attempts`, `tier`, `started_at`, `last_error`, `blocked_reason`, `max_attempts`, `reopen_history` — followed by unknown keys in alphabetical order, and a trailing `\n`.

---

## Concurrency and Kernel Lock

1. Before creating any lock file, `start` and `record` check that `tasks.json` exists and is a readable regular file (avoiding orphan `tasks.lock` files on path errors).
2. They acquire a non-blocking exclusive lock on the permanent sentinel `tasks.lock` alongside the resolved tasks file (`os.OpenFile` with `O_CREATE|O_RDWR`, never removed, which rules out TOCTOU races):
   - **Linux (`//go:build linux`):** `syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)`
   - **Windows (`//go:build windows`):** `LockFileEx` via `kernel32.dll`
3. They poll every `10 ms` for up to `2 s`; if time runs out, they return exit `1` with `LOCK_TIMEOUT`.
4. They read `tasks.json` inside the lock, apply the change, and replace the file atomically via a `.tuna-*` temporary file in the same directory + `Sync()` + `os.Rename()`.

---

## Output Envelope, Exit Codes, and Error Catalog

### Exit Codes
| Exit Code | Meaning | `stdout` | `stderr` |
| :---: | :--- | :--- | :--- |
| **`0`** | Success | JSON envelope (`"ok": true`) | Empty |
| **`1`** | Domain rule violation | JSON envelope (`"ok": false`, `errors` list) | Empty |
| **`2`** | Usage error, invalid flag, missing file, or malformed JSON | Empty | Plain-text message |

### JSON Envelope (`stdout`)
```json
{
  "ok": false,
  "command": "validate",
  "data": null,
  "errors": [
    {
      "code": "SCOPE_COLLISION",
      "task_id": "T-02",
      "message": "files_scope 'internal/dag/validator.go' collides with parallel task T-03"
    }
  ]
}
```

### Closed Error Code Catalog (v1)
| Code | Command(s) | Condition |
| :--- | :--- | :--- |
| `SPEC_NOT_APPROVED` | `validate` | `SPEC.md` header lacks `- **Status:** APPROVED` |
| `SPEC_ID_MISMATCH` | `validate` | `SPEC.md` `- **ID:**` differs from `spec_id` in `tasks.json` |
| `MISSING_FIELD` | `validate`, `next`, `status` | Required field missing (`spec_id`, `tasks`, `id`, `files_scope`, `verification`, `status`) |
| `DUPLICATE_TASK_ID` | `validate`, `next`, `status` | Two objects in `tasks` share the same `id` |
| `UNKNOWN_DEPENDENCY` | `validate`, `next`, `status` | `depends_on` references a nonexistent `id` |
| `INVALID_STATUS` | `validate`, `next`, `status` | `status` outside `{pending, running, in_review, done, blocked}` |
| `INVALID_ATTEMPTS` | `validate`, `next`, `status` | `attempts` not an integer or `< 0` |
| `INVALID_MAX_ATTEMPTS` | `validate`, `next`, `status` | `max_attempts` present at the root or on a task with a non-integer or `< 1` value |
| `INVALID_TIER` | `validate`, `next`, `status` | `tier` missing or outside `{low, medium, high}` |
| `CYCLE_DETECTED` | `validate`, `next`, `status` | Cycle found in the `depends_on` graph |
| `EMPTY_FILES_SCOPE` | `validate`, `next`, `status` | Empty `files_scope` |
| `INVALID_PATH` | `validate`, `next`, `status` | Absolute path, `..`, `:`, `\`, or glob (`*`, `?`, `[`) in `files_scope` |
| `SCOPE_COLLISION` | `validate`, `start` | File or directory-prefix overlap between concurrent tasks |
| `INVALID_VERIFICATION` | `validate`, `next`, `status` | Malformed, multi-line, *no-op*, or placeholder verification command |
| `TASK_NOT_FOUND` | `start`, `record` | The given `<id>` does not exist in `tasks` |
| `INVALID_TRANSITION` | `start`, `record` | State transition not allowed from the task's current status |
| `UNMET_DEPENDENCIES` | `start` | At least one task in `depends_on` is not `done` yet |
| `LOCK_TIMEOUT` | `start`, `record` | Could not acquire the exclusive lock on `tasks.lock` within 2 s |

---

## Out of Scope (v1)

- Network calls, LLM integration, cost calculation, or model mapping.
- Actually running the `verification` commands.
- Wildcard/glob support in `files_scope`.
- Non-auditable task recovery: `unblock` without a reason, arbitrary `reset`, and manual task editing. Auditable reopening with a reason is available through `record --reopen`.
- Automatic generation or reordering of `tasks.json`.

---

## License

MIT
