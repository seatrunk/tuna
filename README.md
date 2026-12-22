<p align="center">
  <img src="assets/logo.svg" alt="tuna logo" width="220" />
</p>

<h1 align="center">tuna</h1>

<p align="center">
  <strong>Deterministic contract gate for multi-agent workflows: frozen specs, collision-free scopes, atomic claims, and a no-LLM circuit breaker in one zero-dependency binary.</strong>
</p>

<p align="center">
  <a href="https://github.com/seatrunk/tuna/actions/workflows/ci.yml"><img src="https://github.com/seatrunk/tuna/actions/workflows/ci.yml/badge.svg" alt="CI status" /></a>
  <img src="https://img.shields.io/badge/Go-%3E%3D%201.23-00ADD8?style=flat-square&logo=go" alt="Go >= 1.23" />
  <img src="https://img.shields.io/badge/dependencies-0%20(stdlib%20only)-2ea44f?style=flat-square" alt="Zero dependencies" />
  <img src="https://img.shields.io/badge/platforms-linux%2Famd64%20%7C%20linux%2Farm64%20%7C%20windows%2Famd64-1f2937?style=flat-square" alt="Platforms: linux/amd64, linux/arm64, windows/amd64" />
  <img src="https://img.shields.io/badge/license-MIT-blue?style=flat-square" alt="License: MIT" />
</p>

<p align="center">
  <a href="#why-tuna">Why Tuna?</a> ·
  <a href="#quickstart-60-seconds">Quickstart</a> ·
  <a href="#reference">Reference</a> ·
  <a href="#versioning--releases">Releases</a> ·
  <a href="#contributing">Contributing</a>
</p>

---

## Why Tuna?

Parallel work on a shared codebase fails in predictable ways: two workers touch the same file, a task starts before its dependencies are done, retries pile up silently, concurrent updates overwrite each other, and the plan drifts from the work. **Tuna** closes those gaps with a small deterministic CLI that guards the contract between `SPEC.md` and `tasks.json` and records every transition in an auditable state machine.

- **Frozen contract:** `tuna validate` checks the approved `SPEC.md` header, the matching `spec_id`, required task fields, unique IDs, DAG cycles, normalized file scopes, scope collisions between parallel branches, and verification command syntax — reporting every violation in deterministic order.
- **Zero file collisions:** `files_scope` paths are normalized (always `/`) and compared for exact or directory-prefix overlap. Both `validate` and `start` refuse scope collisions.
- **Atomic claims under a kernel lock:** `start` and `record` take an exclusive OS file lock, re-read state inside it, and replace `tasks.json` atomically. When two processes race to claim the same task, exactly one wins.
- **Tier escalation and a deterministic circuit breaker:** each `--fail` increments `attempts`, escalates `tier` (`low -> medium -> high`), and blocks the task once it reaches its effective `max_attempts`, returning `escalate: true`. No timers, randomness, or model calls are involved.
- **No LLM, no network, no dependencies:** Tuna is built only on the Go standard library. It makes no network calls, knows nothing about models or prompts, and never touches Git branches or commits. It governs only the contract and the state in `tasks.json`.
- **Value-preserving state:** unknown metadata fields (`title`, `branch`, `thread`, `pr`, `sha`, `covers`, etc.) keep their values, including large numbers and nested objects, as `json.RawMessage`; rewrites may re-indent the JSON but do not change the data.
- **Deterministic and portable:** read-only commands (`validate`, `next`, `status`) produce identical output from the same inputs on Linux and Windows; only `start` records the current UTC timestamp.

### How it fits together

```text
SPEC.md + tasks.json
        │
        ▼
 tuna validate ──── static contract check (SPEC header, DAG, scopes, verification)
        │
        ▼
  tuna next ─────── ready tasks: dependencies done, no active scope collision
        │
        ▼
 tuna start <id> ── atomic claim under the kernel lock
        │
        ▼
  worker runs
        │
        ▼
 tuna record <id> ─ review / success / fail / block / reopen
        │
        ├───────────► back to tuna next for the next ready task
        ▼
  tuna status ───── progress, counters, blocked and stalled tasks
```

---

## Quickstart (60 seconds)

### 1. Install

The current `v1.2.0` release ships `linux/amd64` and `windows/amd64` binaries plus `SHA256SUMS`. Download the Linux binary, verify it against `SHA256SUMS`, and put it on your `PATH`:

```bash
TAG=v1.2.0   # use the latest release tag
BASE="https://github.com/seatrunk/tuna/releases/download/${TAG}"
curl -fsSLO "${BASE}/tuna-${TAG}-linux-amd64"
curl -fsSLO "${BASE}/SHA256SUMS"
sha256sum --ignore-missing -c SHA256SUMS
install -D -m 0755 "tuna-${TAG}-linux-amd64" "$HOME/.local/bin/tuna"
```

On Windows use `tuna-${TAG}-windows-amd64.exe` and compare `Get-FileHash -Algorithm SHA256` with the matching line in `SHA256SUMS`. Make sure `$HOME/.local/bin` is on your `PATH`.

Pre-built `linux/arm64` binaries and the `tuna version` command arrive in the first release **after** `v1.2.0`. Until then, install on Linux arm64 with Go 1.23 or newer:

```bash
go install github.com/seatrunk/tuna/cmd/tuna@latest
```

Until the next release, `@latest` resolves to `v1.2.0`, which does not include `tuna version`. To use `version` now, install from `main`:

```bash
go install github.com/seatrunk/tuna/cmd/tuna@main
```

### 2. Create a minimal workspace

```bash
mkdir -p .agent-ops/demo
```

`.agent-ops/demo/SPEC.md` — the header before the first `## ` must declare `APPROVED` and the spec ID:

```markdown
# SPEC-001

- **Status:** APPROVED
- **ID:** SPEC-001
```

`.agent-ops/demo/tasks.json` — one pending task with its dependencies, file scope, verification command, status, and concurrency tier:

```json
{
  "spec_id": "SPEC-001",
  "tasks": [
    {
      "id": "T-01",
      "depends_on": [],
      "files_scope": ["internal/hello/"],
      "verification": "go test ./internal/hello",
      "status": "pending",
      "attempts": 0,
      "tier": "low"
    }
  ]
}
```

With no `max_attempts` at the root or task level, the effective limit defaults to `3`.

### 3. Run the complete loop

Every command prints a single-line JSON envelope on stdout, except exit-`2` usage errors (empty stdout and a plain-text message on stderr). The JSON shown after each `#` is the real output for this example (`started_at` reflects the actual UTC time of your run, truncated to the second).

```bash
tuna validate --slug demo
# {"ok":true,"command":"validate","data":{"spec_id":"SPEC-001","max_attempts":3,"task_count":1},"errors":[]}

tuna next --slug demo
# {"ok":true,"command":"next","data":{"ready":[{"id":"T-01","depends_on":[],"files_scope":["internal/hello/"],"verification":"go test ./internal/hello","status":"pending","attempts":0,"tier":"low"}],"blocked_tasks":[]},"errors":[]}

tuna start T-01 --slug demo
# {"ok":true,"command":"start","data":{"id":"T-01","depends_on":[],"files_scope":["internal/hello/"],"verification":"go test ./internal/hello","status":"running","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"},"errors":[]}

tuna record T-01 --review --slug demo
# {"ok":true,"command":"record","data":{"id":"T-01","depends_on":[],"files_scope":["internal/hello/"],"verification":"go test ./internal/hello","status":"in_review","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"},"errors":[]}

tuna record T-01 --success --slug demo
# {"ok":true,"command":"record","data":{"id":"T-01","depends_on":[],"files_scope":["internal/hello/"],"verification":"go test ./internal/hello","status":"done","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"},"errors":[]}

tuna status --slug demo
# {"ok":true,"command":"status","data":{"spec_id":"SPEC-001","max_attempts":3,"complete":true,"counts":{"total":1,"pending":0,"running":0,"in_review":0,"done":1,"blocked":0},"blocked_tasks":[],"stalled_tasks":[],"tasks":[{"id":"T-01","depends_on":[],"files_scope":["internal/hello/"],"verification":"go test ./internal/hello","status":"done","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"}]},"errors":[]}
```

That is the full task lifecycle: validate the plan, discover ready work, claim it atomically, record review and completion, and read the consolidated status.

---

## Reference

### Path Conventions and Flag Precedence

By default, each active plan lives in its own `.agent-ops/<slug>/` directory:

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
tuna validate --spec ./SPEC.md --tasks ./tasks.json
```

`--slug <slug>` is validated against `^[a-z0-9-]+$` and resolves `<root>/<slug>/SPEC.md` and `<root>/<slug>/tasks.json`. Value flags accept both `--flag value` and `--flag=value`.

Precedence rules, in order:

1. **Root selection for the five plan commands (`validate`, `next`, `start`, `record`, `status`):** `--root <dir>` takes precedence over a non-empty, non-whitespace `TUNA_ROOT`, which takes precedence over the default `.agent-ops`.
2. **Explicit paths:** `--spec <path>` and `--tasks <path>` override only their own resolved path, even when combined with `--slug`.
3. **Without `--slug`:** `TUNA_ROOT` is ignored and `--root` is a usage error (exit `2`), even if `--tasks` is supplied. There is no fallback to the root. `--tasks` is required by all five plan commands, and `--spec` is required only by `validate`.
4. **`SPEC.md` readers:** only `validate` reads `SPEC.md`; `next`, `start`, `record`, and `status` ignore `--spec`.
5. **`version` / `--version`:** takes no arguments or flags, touches no workspace files, and does not create `tasks.lock`.

An empty or whitespace-only `--root` is a usage error (exit `2`), and a non-existent root fails with exit `2` when files are resolved. A non-empty `TUNA_ROOT` that is only whitespace is ignored, falling back to `.agent-ops`. Explicit `--spec` / `--tasks` overrides still take precedence over the resolved root.

Usage errors, unknown flags, invalid slugs, malformed flag values, and wrong positional arguments return exit `2` with empty stdout and a plain-text message on stderr.

---

### Commands

All six commands emit a JSON envelope on stdout (except exit-`2` usage errors). The five plan commands accept `--slug`, `--root`, `--tasks`, and `--spec` as described above; `version` accepts none.

#### 1. `tuna validate`

Runs the full static validation of `SPEC.md` and `tasks.json`. It never stops at the first error: it reports **every** violation found, in deterministic order.

```bash
tuna validate --slug my-feature
# or with explicit paths:
tuna validate --spec .agent-ops/my-feature/SPEC.md --tasks .agent-ops/my-feature/tasks.json
```

**Checks performed:**

- **SPEC header:** Reads only the lines before the first `## ` and requires `- **Status:** APPROVED` (backticks optional) and `- **ID:** <value>` matching the `spec_id` in `tasks.json`.
- **Structural integrity:** Required, unique IDs; each task must be an object with a non-empty string `id`; `depends_on` must be an array of strings (or `null`); `depends_on` must point to existing IDs; a valid `status`; `attempts >= 0`; `max_attempts >= 1` at the root and, when present, in the optional per-task `max_attempts` (emitting `INVALID_MAX_ATTEMPTS` with the `task_id` for a task-level value); and `tier` in `{low, medium, high}`.
- **Cycle detection:** Rejects any cycle in `depends_on` (including self-dependency) and reports the cycle path.
- **`files_scope` normalization:** Normalizes paths with `path.Clean` (always `/`), keeps the trailing `/` for directories, and rejects absolute paths, `..`, `:`, `\`, and globs (`*`, `?`, `[`).
- **Scope collision between parallel tasks:** For every pair `(A, B)` with `status != "done"` and no transitive ancestry relation in the DAG, fails if the paths are equal or if one directory is a prefix of the other.
- **`verification` syntax:** Static validation; the command is never executed:
  - Non-empty, single-line string (no `\n` or `\r`).
  - After skipping `KEY=VAL` prefixes, the first token must start with `./` or match `^[a-zA-Z0-9][a-zA-Z0-9._-]*$` (rejects `-`, `*`, `#`, `>`, quotes, and `.` without `/`).
  - Does not end with a period (`.`).
  - The main executable cannot be a *no-op* (`true`, `:`, `exit`, `echo`, `printf`).
  - Does not contain `TODO`, `TBD`, or `FIXME`.

On success, `data` contains `spec_id`, effective `max_attempts`, and `task_count`. On domain errors, exit `1` with the error list and `data: null`.

#### 2. `tuna next`

Validates the structure and graph of `tasks.json` (without reading `SPEC.md`) and lists the tasks ready to run right now.

```bash
tuna next --slug my-feature
```

- `data.ready`: full task objects for `pending` tasks whose `depends_on` are all `done` and whose `files_scope` does not collide with any task currently `running` or `in_review`, in file order.
- `data.blocked_tasks`: IDs currently `blocked`, in file order.

`next` is read-only: it does not create `tasks.lock` and never rewrites `tasks.json`.

#### 3. `tuna start <id>`

Performs the **atomic claim** of a task (`pending -> running`). It is not idempotent: if two processes race for the same task, only one wins.

```bash
tuna start T-01 --slug my-feature
```

Inside the kernel lock, it checks in this order:

1. `<id>` exists (`TASK_NOT_FOUND`).
2. `status == "pending"` (`INVALID_TRANSITION`).
3. Every task in `depends_on` is `done` (`UNMET_DEPENDENCIES`).
4. No `running` or `in_review` task collides with its `files_scope` (`SCOPE_COLLISION`).

Only the transition checks above run; structural validation is separate (`validate`, `next`, and `status` perform it).

On success, it sets `status = "running"`, writes `started_at` in UTC (`RFC3339`, truncated to the second), and persists atomically. The returned `data` is the updated task.

#### 4. `tuna record <id>`

Records the outcome of a run under the kernel lock. Requires **exactly one** of the `--review`, `--success`, `--fail`, `--block`, or `--reopen` flags and exactly one `<id>`.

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

The returned `data` is always the updated task.

- **`--review`:** Moves `running` to `in_review`. Repeating `--review` on `in_review` succeeds without rewriting the file. Other statuses return `INVALID_TRANSITION`.
- **`--success`:** Moves `running` or `in_review` to `done`. Repeating `--success` on `done` succeeds without rewriting the file. Other statuses return `INVALID_TRANSITION`.
- **`--fail [--reason <text>]`:** Allowed from `running` or `in_review`. Increments `attempts` by one, clears `started_at`, and steps `tier` up (`low -> medium -> high`, staying at `high`). If `--reason` is given, `last_error` is set to it (an empty `--reason ""` writes an empty string); an omitted `--reason` preserves `last_error`. If the new `attempts` value is still below the task's effective `max_attempts`, the task returns to `pending`. Once `attempts >= max_attempts`, the task moves to `blocked` with `blocked_reason` set to the given `--reason` (if any) or `"max_attempts reached"`. For `--fail` and `--block`, Tuna appends `escalate` last in the returned `data`, overriding any extra field of that name in the response only; the file keeps the original extra field unchanged.
- **`--block --reason <text>`:** Requires `--reason`: an absent, empty, or whitespace-only reason returns exit `2` before reading `tasks.json` or acquiring the lock. From `pending`, `running`, or `in_review`, it sets `status = "blocked"`, stores the reason unchanged in `blocked_reason`, and removes `started_at`, preserving `attempts`, `tier`, and `last_error`. The returned `data` is the task plus `"escalate": true`; repeating `--block` on `blocked` returns the same escalation without changing the task or rewriting the file. From `done`, it returns `INVALID_TRANSITION` (exit `1`). Blocking does not cascade: dependents remain `pending`, `next` and `start` keep them from running, and `status` lists them in `stalled_tasks`. There is no separate unblock command; a `blocked` task can only move forward through the auditable reopen (`--reopen`).
- **`--reopen --reason <text> [--extra-attempts <N>]`:** Requires a non-empty `--reason` (not only whitespace). `--extra-attempts <N>` is optional and exclusive to `record --reopen`: `N` must be a positive integer written with digits only, between `1` and `1_000_000`, and both `--extra-attempts 1` and `--extra-attempts=2` are accepted. Usage or flag-validation errors return exit `2` with empty `stdout` and plain-text `stderr` before `tasks.json` is read or `tasks.lock` is acquired.
  `--reopen` accepts only `blocked` tasks: `pending`, `running`, `in_review`, and `done` return `INVALID_TRANSITION` (exit `1`) without changing `tasks.json`, and an unknown ID returns `TASK_NOT_FOUND` (exit `1`). On `blocked -> pending`, it sets `status = "pending"`, removes `blocked_reason` and `started_at`, preserves `attempts`, `tier`, `last_error`, and any unknown extra fields, and appends to the end of `reopen_history` an object `{at, reason, previous_blocked_reason, extra_attempts}`: `at` is UTC `RFC3339` truncated to the second, `reason` is preserved without trimming, `previous_blocked_reason` is `""` when absent, and `extra_attempts` is the extra amount actually granted.

  The effective limit is the task's valid `max_attempts` when present (an integer `>= 1`), otherwise the plan's valid global `max_attempts` (an integer `>= 1`), otherwise `3`:
  - with `--extra-attempts` omitted and `attempts >= limit`, it grants `extra_attempts = 1` and sets `task.max_attempts = attempts + 1`;
  - with `--extra-attempts` omitted and `attempts < limit`, it grants `extra_attempts = 0` and neither creates nor changes `task.max_attempts`;
  - with `--extra-attempts N`, it grants `extra_attempts = N` and sets `task.max_attempts = max(limit, attempts) + N`.

  These formulas run in Go `int` with no overflow check, so the results are exact whenever the sum fits in `int`. The global `max_attempts` at the root of `tasks.json` is never changed. Success returns exit `0` with the updated task in `data` and never adds an `escalate` field; unlike `--fail` and `--block`, which overwrite `escalate` in the response, `--reopen` preserves a pre-existing unknown `escalate` field of the task as an ordinary extra field. When `record --reopen` appends to the target task's existing `reopen_history`, that value must be a JSON array of objects: a malformed value fails with exit `2` without rewriting `tasks.json`, and existing entries keep their fields, including unknown ones, across round-trips and later reopens.

#### 5. `tuna status`

Returns a consolidated snapshot of the plan (read-only, no `--spec` needed).

```bash
tuna status --slug my-feature
```

Fields returned in `data`:

- `spec_id` and the effective `max_attempts`;
- `complete`: `true` only when `total > 0` and every task is `done`;
- `counts`: `{total, pending, running, in_review, done, blocked}`;
- `blocked_tasks`: IDs in `blocked`, in file order;
- `stalled_tasks`: computed at read time (never written to the file) as `[{"task_id", "blocked_by"}]` for every `pending` task with a transitive ancestor in `blocked` (one entry per blocked ancestor, in file order);
- `tasks`: the full task list, with extra metadata preserved.

`status` is read-only: it does not create `tasks.lock` and never rewrites `tasks.json`.

#### 6. `tuna version` / `tuna --version`

> **Availability:** `tuna version` ships in the first release **after** `v1.2.0`. The `v1.2.0` binary (also installed by `go install ...@latest` today) does not implement it and exits `2` with `unknown command: version`. Until the next release, use `go install github.com/seatrunk/tuna/cmd/tuna@main`.

Prints the resolved version, commit, and platform without reading any plan or `SPEC.md` file and without creating `tasks.lock`.

```bash
tuna version
tuna --version
```

Both forms exit `0` with:

```json
{"ok":true,"command":"version","data":{"version":"<v>","commit":"<c>","platform":"<goos>/<goarch>"},"errors":[]}
```

Release builds inject the version and commit at link time (`-ldflags "-X ..."`). Otherwise the values fall back to Go build information: the module version for `go install` builds (or `"dev"`), the VCS revision (with `-dirty` appended when the worktree was modified, or `"unknown"`), and the runtime platform such as `linux/amd64`, `linux/arm64`, or `windows/amd64`. Any extra argument or flag returns exit `2` with empty stdout and a plain-text message on stderr.

---

### State Machine and Escalation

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

Idempotent successes that do not rewrite the file: `record --review` on `in_review`, `record --success` on `done`, and `record --block` on `blocked` (which still returns `escalate: true`). `done` is terminal except for the idempotent `--success`.

#### Circuit Breaker Rules

- **`tier` escalation on `--fail`:** On each failure, `attempts` goes up by `+1`, `started_at` is cleared, `last_error` receives `--reason` (if given), and the `tier` steps up: `low -> medium -> high` (staying at `high` once at the top).
- **Block trigger (`escalate: true`):** When `attempts` is greater than or equal to (`>=`) the task's effective `max_attempts` — evaluated after `attempts` has been incremented by `--fail` — the task moves to `blocked`, gets a `blocked_reason` (the given `--reason` or `"max_attempts reached"`), and returns `data.escalate = true`. The effective `max_attempts` is the task's valid `max_attempts` when present (an integer `>= 1`), otherwise the plan's valid global `max_attempts` (an integer `>= 1`), otherwise `3`.
- **Direct block (`--block`):** From `pending`, `running`, or `in_review`, a required non-blank `--reason` moves the task to `blocked`, stores `blocked_reason` unchanged, and clears `started_at` without changing `attempts`, `tier`, or `last_error`. It returns `data.escalate = true` even when already `blocked` (no rewrite); `done` returns `INVALID_TRANSITION` (exit `1`).
- **Passive blocking (no cascade):** Tasks that depend on a `blocked` task stay `status: "pending"` in `tasks.json`. `next` and `start` keep them from running until the root task's deadlock is resolved.
- **Auditable reopen (`--reopen`):** Moves a `blocked` task to `pending` and records the reason in `reopen_history`. It never changes `attempts` or the plan's global `max_attempts`, and it creates or updates `task.max_attempts` only when extra attempts are granted: `--extra-attempts` given, or omitted with `attempts >= limit`. With `--extra-attempts` omitted and `attempts < limit`, it grants `0` extra attempts and leaves `task.max_attempts` unchanged. The task leaves `blocked_tasks`, and `stalled_tasks` loses only the entries whose `blocked_by` is the reopened task: a `pending` dependent that still has another blocked transitive ancestor remains listed for that other ancestor. The task shows up again in `next.ready`, and `start` accepts it, only when every `depends_on` entry is `done` and its `files_scope` collides with no active task (`running` or `in_review`). Failing until the task's effective `max_attempts` is reached blocks it again with `escalate = true`, preserving the whole `reopen_history`.

---

### `tasks.json` Schema

```json
{
  "spec_id": "SPEC-001",
  "max_attempts": 3,
  "tasks": [
    {
      "id": "T-01",
      "depends_on": [],
      "files_scope": ["internal/api/", "cmd/app/main.go"],
      "verification": "go test ./internal/api",
      "status": "pending",
      "attempts": 0,
      "tier": "low",
      "title": "Add a health check endpoint",
      "branch": "feat/t-01-healthcheck",
      "thread": "thread-42"
    }
  ]
}
```

**Serialization Rules and Optional Fields**

- **Read defaults:** An omitted root `max_attempts` means `3`; an omitted `attempts` means `0`; an omitted or `null` `depends_on` means `[]`. Omitted optional fields stay omitted on rewrite until Tuna changes their values.
- **Per-task `max_attempts`:** Optional integer `>= 1` that overrides the global `max_attempts` for that task only; the root value is never changed by this override.
- **`reopen_history`:** Optional array of `{at, reason, previous_blocked_reason, extra_attempts}` objects appended by `record --reopen`, preserved across rewrites and later reopens.
- **Extra field preservation:** Any field outside Tuna's schema (`title`, `thread`, `branch`, `pr`, `sha`, `covers`, etc.) is kept intact as `json.RawMessage`, preserving arbitrary numeric precision and nested structure.
- **Root formatting:** 2-space indentation, root keys in order `spec_id`, `tasks`, `max_attempts`, then unknown root keys in alphabetical order, and a trailing `\n`.
- **Canonical formatting:** 2-space indentation, known task keys in this schema order — `id`, `depends_on`, `files_scope`, `verification`, `status`, `attempts`, `tier`, `started_at`, `last_error`, `blocked_reason`, `max_attempts`, `reopen_history` — followed by unknown keys in alphabetical order, and a trailing `\n`.

---

### Concurrency and Kernel Lock

1. Before creating any lock file, `start` and `record` check that `tasks.json` exists and is a readable regular file (avoiding orphan `tasks.lock` files on path errors).
2. They acquire a non-blocking exclusive lock on the permanent sentinel `tasks.lock` alongside the resolved tasks file (`os.OpenFile` with `O_CREATE|O_RDWR`, never removed, which rules out TOCTOU races):
   - **Linux (`//go:build linux`):** `syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)`
   - **Windows (`//go:build windows`):** `LockFileEx` via `kernel32.dll`
3. They poll every `10 ms` for up to `2 s`; if time runs out, they return exit `1` with `LOCK_TIMEOUT`.
4. They read `tasks.json` inside the lock, apply the change, and replace the file atomically via a `.tuna-*` temporary file in the same directory + `Sync()` + `os.Rename()`.

Read-only commands (`validate`, `next`, `status`) and `version` never acquire the lock and never write `tasks.json`; `tasks.lock` is only created on demand by `start` / `record`.

---

### Output Envelope, Exit Codes, and Error Catalog

Every command writes a single-line JSON object to stdout with four top-level keys: `ok`, `command`, `data`, and `errors`, except exit-`2` usage errors, which leave stdout empty. `errors` is always an array (`[]` on success). The encoding does not escape HTML characters.

```json
{
  "ok": false,
  "command": "validate",
  "data": null,
  "errors": [
    {
      "code": "SCOPE_COLLISION",
      "task_id": "T-02",
      "message": "scope collision: T-02 (internal/api/) and T-03 (internal/api/routes.go)"
    }
  ]
}
```

The example above is pretty-printed for readability; real output is compact on one line. Each error object has `code`, `task_id` (empty for plan-level errors), and `message`.

#### Exit Codes

| Exit Code | Meaning | `stdout` | `stderr` |
| :---: | :--- | :--- | :--- |
| **`0`** | Success | JSON envelope (`"ok": true`) | Empty |
| **`1`** | Domain rule violation | JSON envelope (`"ok": false`, `errors` list) | Empty |
| **`2`** | Usage error, invalid flag/value, missing or unreadable file, malformed JSON, or malformed `reopen_history` | Empty | Plain-text message |

#### Closed Error Code Catalog (v1)

| Code | Command(s) | Condition |
| :--- | :--- | :--- |
| `SPEC_NOT_APPROVED` | `validate` | `SPEC.md` header lacks `- **Status:** APPROVED` |
| `SPEC_ID_MISMATCH` | `validate` | `SPEC.md` `- **ID:**` differs from `spec_id` in `tasks.json` |
| `MISSING_FIELD` | `validate`, `next`, `status` | Required field missing or malformed (`spec_id`, `tasks`, task `id`, `depends_on`, `files_scope`) |
| `DUPLICATE_TASK_ID` | `validate`, `next`, `status` | Two objects in `tasks` share the same `id` |
| `UNKNOWN_DEPENDENCY` | `validate`, `next`, `status` | `depends_on` references a nonexistent `id` |
| `INVALID_STATUS` | `validate`, `next`, `status` | `status` missing or outside `{pending, running, in_review, done, blocked}` |
| `INVALID_ATTEMPTS` | `validate`, `next`, `status` | `attempts` not an integer or `< 0` |
| `INVALID_MAX_ATTEMPTS` | `validate`, `next`, `status` | `max_attempts` present at the root or on a task with a non-integer or `< 1` value |
| `INVALID_TIER` | `validate`, `next`, `status` | `tier` missing or outside `{low, medium, high}` |
| `CYCLE_DETECTED` | `validate`, `next`, `status` | Cycle found in the `depends_on` graph |
| `EMPTY_FILES_SCOPE` | `validate`, `next`, `status` | Empty `files_scope` |
| `INVALID_PATH` | `validate`, `next`, `status` | Absolute path, `..`, `:`, `\`, or glob (`*`, `?`, `[`) in `files_scope` |
| `SCOPE_COLLISION` | `validate`, `start` | File or directory-prefix overlap between concurrent tasks |
| `INVALID_VERIFICATION` | `validate`, `next`, `status` | Missing, malformed, multi-line, *no-op*, or placeholder verification command |
| `TASK_NOT_FOUND` | `start`, `record` | The given `<id>` does not exist in `tasks` |
| `INVALID_TRANSITION` | `start`, `record` | State transition not allowed from the task's current status |
| `UNMET_DEPENDENCIES` | `start` | At least one task in `depends_on` is not `done` yet |
| `LOCK_TIMEOUT` | `start`, `record` | Could not acquire the exclusive lock on `tasks.lock` within 2 s |

---

### Out of Scope (v1)

- Network calls, LLM integration, cost calculation, or model mapping.
- Actually running the `verification` commands.
- Wildcard/glob support in `files_scope`.
- Non-auditable task recovery: `unblock` without a reason, arbitrary `reset`, and manual task editing. Auditable reopening with a reason is available through `record --reopen`.
- Automatic generation or reordering of `tasks.json`.
- Git automation: Tuna never creates branches, commits, or pull requests.

---

## Versioning & Releases

Tuna follows [Semantic Versioning](https://semver.org/). In the `1.x` series, the versioned contract consists of the `tasks.json` schema, the JSON output envelope, the closed error code catalog, and the exit codes `0`, `1`, and `2`. User-visible changes are recorded in [`CHANGELOG.md`](CHANGELOG.md) in Keep a Changelog format, and each tag `vX.Y.Z` publishes release notes extracted from that file.

Releases published after `v1.2.0` ship statically linked binaries built from the tagged source with `CGO_ENABLED=0`, `-trimpath`, and link-time version and commit metadata for the three official platforms:

| Platform | Artifact |
| :--- | :--- |
| `linux/amd64` | `tuna-<tag>-linux-amd64` |
| `linux/arm64` | `tuna-<tag>-linux-arm64` |
| `windows/amd64` | `tuna-<tag>-windows-amd64.exe` |

Those releases also include a `SHA256SUMS` file covering all binaries, and the artifacts carry GitHub build provenance attestations generated from the tagged build. The current `v1.2.0` release ships `linux/amd64` and `windows/amd64` binaries with `SHA256SUMS`, without the `linux/arm64` artifact or attestations. See [`CHANGELOG.md`](CHANGELOG.md) for the version history.

---

## Contributing

Contributions are welcome. Please read [`CONTRIBUTING.md`](CONTRIBUTING.md) before opening a pull request. In short: keep one scope per pull request, use Go 1.23 or newer and the standard library only, format with `gofmt`, and make sure `go vet ./...` and `go test -count=1 ./...` pass on Linux and Windows. Contract changes (flags, schema, error codes, exit codes, state semantics, or locking) should be discussed in an issue first, and every pull request must pass the `ci` and `windows` checks.

---

## Security

Please report vulnerabilities privately as described in [`SECURITY.md`](SECURITY.md); do not open a public issue for suspected security problems. The latest release in the `1.x` series receives security fixes.

---

## Contributors

Thank you to everyone who has contributed to Tuna.

- [@Eljees](https://github.com/Eljees) — added the parity test that keeps this README's canonical task key order aligned with the serializer ([PR #13](https://github.com/seatrunk/tuna/pull/13)).

---

## License

Tuna is released under the [MIT License](LICENSE.md).
