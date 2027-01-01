<p align="center">
  <img src="assets/logo.svg" alt="tuna logo" width="220" />
</p>

<h1 align="center">tuna</h1>

<p align="center">
  <strong>Check a task plan, claim work atomically and record the result from a single command-line tool.</strong>
</p>

<p align="center">
  <a href="https://github.com/seatrunk/tuna/actions/workflows/ci.yml?query=branch%3Adevelopment"><img src="https://github.com/seatrunk/tuna/actions/workflows/ci.yml/badge.svg?branch=development" alt="CI status" /></a>
  <img src="https://img.shields.io/badge/C-17-00599C?style=flat-square&logo=c" alt="C17" />
  <img src="https://img.shields.io/badge/platforms-Linux%20%7C%20Windows%20%7C%20macOS-1f2937?style=flat-square" alt="Platforms: Linux, Windows, macOS" />
  <img src="https://img.shields.io/badge/license-AGPL--3.0--only-blue?style=flat-square" alt="License: AGPL-3.0-only" />
</p>

<p align="center">
  <a href="#why-tuna">Why Tuna?</a> ·
  <a href="#quickstart-60-seconds">Quickstart</a> ·
  <a href="docs/installation.md">Install</a> ·
  <a href="docs/agents.md">Agents &amp; CI</a> ·
  <a href="docs/migration.md">Upgrade</a> ·
  <a href="docs/examples.md">Examples</a> ·
  <a href="#reference">Reference</a> ·
  <a href="#building-and-testing">Building</a> ·
  <a href="#versioning--releases">Releases</a> ·
  <a href="#contributing">Contributing</a>
</p>

---

**C17 candidate for `v2.0.0`** · The `development` build reports `dev` and its commit.
The [published release](https://github.com/seatrunk/tuna/releases/tag/v1.3.0) is still `v1.3.0`.
Read the [compatibility notes](docs/migration.md#compatibility) before switching writers.
In particular, `.` and `./` now claim the whole repository.

## Why Tuna?

Parallel work on a shared codebase fails in predictable ways: two workers touch the same file, a task starts before its dependencies are done, retries pile up silently, concurrent updates overwrite each other, and the plan drifts from the work. **Tuna** closes those gaps with a small deterministic CLI that guards the contract between `SPEC.md` and `tasks.json` and records every transition in an auditable state machine.

- **Frozen contract:** `tuna validate` checks the approved `SPEC.md` header, the matching `spec_id`, required task fields, unique IDs, DAG cycles, normalized file scopes, scope collisions between parallel branches, and verification command syntax — reporting every violation in deterministic order.
- **Scope checks** compare declared paths after lexical normalization. Both `validate` and `start` detect exact matches, directory prefixes and repository-wide scopes.
- **Atomic claims under a kernel lock:** `start` and `record` take an exclusive OS file lock, re-read state inside it, and replace `tasks.json` atomically. When two processes race to claim the same task, exactly one wins.
- **Tier escalation and a deterministic circuit breaker:** each `--fail` increments `attempts`, escalates `tier` (`low -> medium -> high`), and blocks the task once it reaches its effective `max_attempts`, returning `escalate: true`. No timers, randomness, or model calls are involved.
- **No LLM, no network, no services:** Tuna is a single C17 program. Its only bundled library is [yyjson](third_party/yyjson/README.md), compiled into the binary. There is no daemon, server, or deployment step. It makes no network calls, knows nothing about models or prompts, and never touches Git branches or commits. It governs only the contract and the state in `tasks.json`.
- **Value-preserving state:** unknown metadata fields (`title`, `branch`, `thread`, `pr`, `sha`, `covers`, etc.) keep their values, including large numbers and nested objects, exactly; rewrites may re-indent the JSON but do not change the data.
- **Deterministic and portable:** read-only commands (`validate`, `next`, `status`) produce identical output from the same inputs on Linux, Windows, and macOS; only `start` and `record --reopen` write the current UTC time to `tasks.json`.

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

**[Install directly from a terminal](docs/installation.md#direct-install)** ·
For v2 downloads, use OpenSSL 3.5+ and set `TUNA_PROOF` to the absolute directory
holding the [ML-DSA-87 proof](docs/signatures.md): `tuna-v2.txt`, the owner's
`tuna-v2.sig` and `tuna-mldsa87.pub.pem`. **No proof, no install.**

Check the [candidate run](docs/installation.md#download-a-candidate) or the
exact [release](https://github.com/seatrunk/tuna/releases) once published.
Paste the reviewed block for your system from the **Release** run summary or
release page. It authenticates the build before downloading and checks each
ZIP before extraction. No Python or administrator access needed.

**[Agents and CI](docs/agents.md)** · Pin the build and digests, choose a
private directory and receive the installed version as JSON.

**Offline installation** · [Verify the full distribution and proof](docs/installation.md#verify-the-download)
before extracting anything. Then extract `tuna-dev-setup.zip` from the verified
`tuna-dev` artifact or use `tuna-v2.0.0-setup.zip` from the verified release
assets. Unpack the setup ZIP and open the folder with `INSTALL.txt`.

| System | Install | Use it now |
| --- | --- | --- |
| Windows x64 or ARM64 | Double-click `install.cmd` | Paste the two PowerShell lines in `INSTALL.txt`. |
| Linux x86-64 or ARM64 | Run `sh install.sh` | Paste the PATH and version lines in `INSTALL.txt`. |
| macOS 13+ Intel or Apple Silicon | Run `sh install.sh` | Paste the same two lines as Linux. |

The installer selects your native executable and checks its SHA-256 offline.
It leaves other versions, plans and shell settings alone. Run `tuna version`
to confirm the selected copy. To check the included plan, run
`tuna validate --root . --slug demo` in the extracted folder.

See [portable use, PATH and removal](docs/installation.md#use-tuna),
[building from source](docs/installation.md#try-the-development-branch),
[the v1.3.0 Linux download](docs/installation.md#install-v130-on-linux-x86-64)
and [upgrading safely](docs/migration.md).

The example below works with both versions. Start in an empty working directory
with `TUNA_ROOT` unset. You can also copy the [example files](examples/demo)
into `.agent-ops/demo/`.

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
      "files_scope": ["src/hello/"],
      "verification": "ctest --test-dir build -R hello",
      "status": "pending",
      "attempts": 0,
      "tier": "low"
    }
  ]
}
```

With no `max_attempts` at the root or task level, the effective limit defaults to `3`.

### 3. Run the complete loop

Each successful command prints a single line of JSON on stdout. See [exit codes](#exit-codes) for failures. The JSON shown after each `#` is the real output for this example (`started_at` reflects the actual UTC time of your run, truncated to the second).

```bash
tuna validate --slug demo
# {"ok":true,"command":"validate","data":{"spec_id":"SPEC-001","max_attempts":3,"task_count":1},"errors":[]}

tuna next --slug demo
# {"ok":true,"command":"next","data":{"ready":[{"id":"T-01","depends_on":[],"files_scope":["src/hello/"],"verification":"ctest --test-dir build -R hello","status":"pending","attempts":0,"tier":"low"}],"blocked_tasks":[]},"errors":[]}

tuna start T-01 --slug demo
# {"ok":true,"command":"start","data":{"id":"T-01","depends_on":[],"files_scope":["src/hello/"],"verification":"ctest --test-dir build -R hello","status":"running","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"},"errors":[]}

tuna record T-01 --review --slug demo
# {"ok":true,"command":"record","data":{"id":"T-01","depends_on":[],"files_scope":["src/hello/"],"verification":"ctest --test-dir build -R hello","status":"in_review","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"},"errors":[]}

tuna record T-01 --success --slug demo
# {"ok":true,"command":"record","data":{"id":"T-01","depends_on":[],"files_scope":["src/hello/"],"verification":"ctest --test-dir build -R hello","status":"done","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"},"errors":[]}

tuna status --slug demo
# {"ok":true,"command":"status","data":{"spec_id":"SPEC-001","max_attempts":3,"complete":true,"counts":{"total":1,"pending":0,"running":0,"in_review":0,"done":1,"blocked":0},"blocked_tasks":[],"stalled_tasks":[],"tasks":[{"id":"T-01","depends_on":[],"files_scope":["src/hello/"],"verification":"ctest --test-dir build -R hello","status":"done","attempts":0,"tier":"low","started_at":"2026-01-01T00:00:00Z"}]},"errors":[]}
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

There is no `help` command or `--help` flag; this reference documents every command and flag. Usage errors, unknown flags, invalid slugs, malformed flag values, and wrong positional arguments return exit `2` with empty stdout and a plain-text message on stderr.

---

### Commands

All six commands use the same JSON envelope for success and domain errors. The five plan commands accept `--slug`, `--root`, `--tasks`, and `--spec` as described above; `version` accepts none.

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
- **`files_scope` normalization:** Normalizes paths lexically (always `/`), keeps the trailing `/` for directories, and rejects absolute paths, `..`, `:`, `\`, and globs (`*`, `?`, `[`).
- A scope that normalizes to `.` or `./` covers the entire repository. It overlaps every declared file and directory. This also applies to `next` and `start`. Earlier versions compared these two forms as literal paths.
- Paths are logical, case-sensitive names on every platform. Tuna does not inspect the working tree for filesystem aliases, symbolic links or case folding. Declare a consistent spelling for shared paths.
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

The command checks only the fields needed for the transition. A malformed dependency list on the candidate, or an unreadable scope list or invalid path on the candidate or an active task, stops the claim with exit `2` and leaves the plan unchanged. An explicit empty scope list has no paths to compare. Run `validate` before scheduling to enforce the full schema, including the nonempty scope rule. `next` and `status` also check the structure.

On success, it sets `status = "running"`, writes `started_at` in UTC (`RFC3339`, truncated to the second), and persists atomically. The returned `data` is the updated task.

#### 4. `tuna record <id>`

Records the outcome of a run under the kernel lock. Requires **exactly one** of the `--review`, `--success`, `--fail`, `--block`, or `--reopen` flags and exactly one `<id>`.

```bash
# Tests and static review passed; waiting for merge
tuna record T-01 --review --slug my-feature

# Merged into the main branch
tuna record T-01 --success --slug my-feature

# Verification, review, or merge failed
tuna record T-01 --fail --reason "ctest -R graph failed in the cycle test" --slug my-feature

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

  These formulas use signed 64-bit integers. If the new limit would not fit, the command exits `2` without rewriting `tasks.json`. The global `max_attempts` at the root of `tasks.json` is never changed. Success returns exit `0` with the updated task in `data` and never adds an `escalate` field; unlike `--fail` and `--block`, which overwrite `escalate` in the response, `--reopen` preserves a pre-existing unknown `escalate` field of the task as an ordinary extra field. When `record --reopen` appends to the target task's existing `reopen_history`, that value must be a JSON array of objects: a malformed value fails with exit `2` without rewriting `tasks.json`, and existing entries keep their fields, including unknown ones, across round-trips and later reopens.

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

Available since `v1.3.0`. Prints the resolved version, commit, and platform without reading any plan or `SPEC.md` file and without creating `tasks.lock`.

```bash
tuna version
tuna --version
```

Both forms exit `0` with:

```json
{"ok":true,"command":"version","data":{"version":"<v>","commit":"<c>","platform":"<system>/<architecture>"},"errors":[]}
```

The version and commit are set at configure time with `-DTUNA_VERSION=<v>` and `-DTUNA_COMMIT=<c>`. They default to `dev` and `unknown`; the build does not query Git. The platform combines `linux`, `windows`, or `darwin` with `amd64` or `arm64`. Any extra argument or flag returns exit `2` with empty stdout and a plain-text message on stderr.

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
      "files_scope": ["src/api/", "src/app/main.c"],
      "verification": "ctest --test-dir build -R api",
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
- `record --fail` and `record --reopen` return exit `2` without changing the plan if an explicit `attempts` is invalid. The value must be a nonnegative signed 64-bit integer.
- The size limit of 256 MiB applies to both the input file and its formatted replacement, including whitespace. If the replacement would exceed the limit, the original stays in place.
- A malformed UTF-8 byte in a raw metadata string is preserved in the saved value. The command response uses the Unicode replacement character so stdout stays valid UTF-8.
- Keys of the root object and each task must be valid Unicode. Malformed UTF-8 bytes and unpaired surrogate escapes there cause exit `2` before a rewrite. This prevents distinct names from collapsing to the same replacement string.
- **Extra field preservation:** Any field outside Tuna's schema (`title`, `thread`, `branch`, `pr`, `sha`, `covers`, etc.) is kept intact, preserving arbitrary numeric precision and nested structure.
- **Root formatting:** 2-space indentation, root keys in order `spec_id`, `tasks`, `max_attempts`, then unknown root keys in alphabetical order, and a trailing `\n`.
- **Canonical formatting:** 2-space indentation, known task keys in this schema order — `id`, `depends_on`, `files_scope`, `verification`, `status`, `attempts`, `tier`, `started_at`, `last_error`, `blocked_reason`, `max_attempts`, `reopen_history` — followed by unknown keys in alphabetical order, and a trailing `\n`.

---

### Concurrency and Kernel Lock

1. Before creating any lock file, `start` and `record` check that `tasks.json` exists and is a readable regular file (avoiding orphan `tasks.lock` files on path errors).
2. They open the permanent sentinel `tasks.lock` next to the resolved tasks file, creating it if needed and never removing it, and request a non-blocking exclusive lock:
   - **Linux and macOS:** `flock` with `LOCK_EX | LOCK_NB`
   - **Windows:** `LockFileEx` with `LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY`
3. They poll every `10 ms` for up to `2 s`; if time runs out, they return exit `1` with `LOCK_TIMEOUT`.
4. They read `tasks.json` again inside the lock, apply the change, write and sync a `.tuna-*` temporary file in the same directory, and rename it over `tasks.json`. Linux and macOS then sync the directory; Windows requests a write-through move.
5. On Windows, opening `tasks.json` or `SPEC.md` and the final rename are retried when the OS returns `ERROR_ACCESS_DENIED` (`5`) or `ERROR_SHARING_VIOLATION` (`32`), waiting `10 ms` between attempts up to a `1 s` deadline before returning the error. On Linux and macOS these reads and the final rename are attempted once. On macOS only, if opening `tasks.lock` with creation enabled returns `ENOENT`, Tuna tries once to open the existing lock in the same directory without creating it. A missing or unsafe lock still stops the write.

Read-only commands (`validate`, `next`, `status`) and `version` never acquire the lock and never write `tasks.json`; `tasks.lock` is only created on demand by `start` / `record`.

#### Filesystem assumptions

- Keep plans on a local filesystem with working exclusive locks and atomic same-directory renames. Network and synchronized folders are not covered by these guarantees.
- On Linux and macOS, use one OS account for writes to a plan. The account must own the plan and lock files. A new lock is private to the owner. Plan replacement preserves permission bits but does not copy an existing group assignment or POSIX ACLs.
- On Windows, writers need permission to list the parent directory so they can hold it against renames during the transaction. On volumes with persistent ACLs, Tuna supplies the original file’s discretionary access control list (DACL) when creating its replacement. The original owner and auditing rules (SACL) are outside that guarantee.
- The lock is advisory between Tuna processes. Do not edit `tasks.json` with another program while `start` or `record` is running, and do not delete `tasks.lock`.
- Readers see the complete old file or the complete new file, not a partial write.
- `start` and `record` refuse a `tasks.json` or `tasks.lock` that is a symbolic link (or a Windows reparse point), and a `tasks.lock` with extra hard links. Read-only commands follow links to regular files. A linked parent directory is accepted.

#### Interrupted writes

If a mutation fails before the rename, `tasks.json` is unchanged. After the rename, the new state is already visible even if a later step fails, such as syncing the directory or writing to stdout. Tuna then exits `2` and adds `replacement already visible, check state before retrying` to stderr. A killed process or a lost connection may leave no message at all.

**When the outcome of `start` or `record` is unknown, run `tuna status` before retrying.** Repeating `record --fail`, for example, could be rejected or count against a later run. A killed process can also leave a `.tuna-*` file, which is safe to delete once no Tuna process is using the plan.

#### Resource limits

| Resource | Limit |
| :--- | :--- |
| `tasks.json` size | 256 MiB |
| JSON nesting | 10,000 levels |
| `SPEC.md` header line | less than 64 KiB |
| Arena space per Tuna process | 8 GiB |

Exceeding a limit returns exit `2`. These are safety ceilings, not recommended plan sizes.

---

### Output Envelope, Exit Codes, and Error Catalog

On exit `0` or `1`, read a single JSON object with the keys `ok`, `command`, `data` and `errors` from stdout. On exit `2`, read stderr and discard any partial stdout. `errors` is always an array (`[]` on success). The encoding does not escape HTML characters.

```json
{
  "ok": false,
  "command": "validate",
  "data": null,
  "errors": [
    {
      "code": "SCOPE_COLLISION",
      "task_id": "T-02",
      "message": "scope collision: T-02 (src/api/) and T-03 (src/api/routes.c)"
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
| **`2`** | Usage error, invalid flag/value, missing or unreadable file, malformed JSON, malformed `reopen_history`, resource limit, or I/O failure | Empty (may be partial if writing stdout fails) | Plain-text message |

#### Closed Error Code Catalog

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
| `SCOPE_COLLISION` | `validate`, `next`, `status`, `start` | Overlapping file, directory or repository-wide scopes between concurrent tasks |
| `INVALID_VERIFICATION` | `validate`, `next`, `status` | Missing, malformed, multi-line, *no-op*, or placeholder verification command |
| `TASK_NOT_FOUND` | `start`, `record` | The given `<id>` does not exist in `tasks` |
| `INVALID_TRANSITION` | `start`, `record` | State transition not allowed from the task's current status |
| `UNMET_DEPENDENCIES` | `start` | At least one task in `depends_on` is not `done` yet |
| `LOCK_TIMEOUT` | `start`, `record` | Could not acquire the exclusive lock on `tasks.lock` within 2 s |

---

### Out of Scope

- Network calls, LLM integration, cost calculation, or model mapping.
- Actually running the `verification` commands.
- Wildcard/glob support in `files_scope`.
- Non-auditable task recovery: `unblock` without a reason, arbitrary `reset`, and manual task editing. Auditable reopening with a reason is available through `record --reopen`.
- Automatic generation or reordering of `tasks.json`.
- Git automation: Tuna never creates branches, commits, or pull requests.

---

## Building and Testing

You need CMake 3.21 or newer, Ninja, and one of these compilers: LLVM/Clang or GCC on Linux, Apple Clang on macOS, or `clang-cl` or MSVC `cl` on Windows. The tests also need Python 3.9 or newer, with no extra packages. The build downloads nothing.

```bash
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release -DCMAKE_C_COMPILER=clang
cmake --build build
ctest --test-dir build --output-on-failure --no-tests=error
```

Use `-DCMAKE_C_COMPILER=gcc` for GCC. On Windows, run the same commands from a Visual Studio developer prompt with `clang-cl` or `cl`.

| Option | Default | Purpose |
| :--- | :--- | :--- |
| `TUNA_VERSION`, `TUNA_COMMIT` | `dev`, `unknown` | Values reported by `tuna version` |
| `TUNA_OPT` | `O2` | `O2`, `O3`, `Os`, or `Oz` (`cl` accepts `O2` and `Os`) |
| `TUNA_LTO` | `off` | `off`, `thin`, or `full` (`thin` requires Clang) |
| `TUNA_STATIC` | `OFF` | Static PIE on Linux; requires a musl toolchain |
| `TUNA_SANITIZERS` | `OFF` | Address and undefined behavior sanitizers, plus implicit integer conversion checks with Clang (address only with `cl`; not available with `clang-cl`) |
| `BUILD_TESTING` | `ON` | Build and register the tests |

| Target | C runtime |
| :--- | :--- |
| Linux x64 and arm64 | musl, statically linked with `TUNA_STATIC=ON` |
| Windows x64 and arm64 | Microsoft C runtime, statically linked |
| macOS x64 and arm64 | System libraries; pass `-DCMAKE_OSX_ARCHITECTURES="x86_64;arm64"` for a Universal binary |

CTest runs five suites. `contract` checks command-line behavior, `transitions` checks state changes on malformed input, `stress` runs concurrent processes, `faults` injects allocation, locking and persistence failures, and `releasecheck` checks the release tooling. Linux CI also runs `python3 tests/test_repository.py --binary build/tuna` outside CTest. See [the test guide](tests/README.md) for details.

You can compare the contract with an earlier Tuna binary separately.

```bash
python3 tests/contract.py build/tuna --reference /path/to/earlier/tuna
```

See the [architecture](docs/architecture.md), [benchmark method](bench/README.md) and [distribution guide](packaging/README.md) for details on the native port.

---

## Versioning & Releases

Tuna follows [Semantic Versioning](https://semver.org/). The public contract
covers the plan schema, command results, JSON envelope, error codes, exit codes
and task transitions. See the [changelog](CHANGELOG.md) for user-visible changes.

| Build | Identity | Available binaries |
| --- | --- | --- |
| [Published v1.3.0](https://github.com/seatrunk/tuna/releases/tag/v1.3.0) | Tagged Go build | Linux x86-64 and ARM64, Windows x86-64 |
| [C17 candidate](packaging/README.md) | `dev` plus full commit, target `v2.0.0` | Linux and Windows x86-64 and ARM64, macOS universal |

CMake records the target version. A development push creates a `tuna-dev`
workflow artifact. Only a separate release tag can trigger publication.
The [installation guide](docs/installation.md) explains how to verify the
detached signature, binary, build record and checksums for the selected revision.

---

## Contributing

Contributions are welcome. Please read [`CONTRIBUTING.md`](CONTRIBUTING.md) before opening a pull request. In short: keep one scope per pull request, write portable C17, add no dependencies, and make sure the CTest suites pass. Contract changes (flags, schema, error codes, exit codes, state semantics, or locking) should be discussed in an issue first, and every pull request must pass CI.

---

## Security

Please report vulnerabilities privately as described in [`SECURITY.md`](SECURITY.md); do not open a public issue for suspected security problems. The latest release in the `1.x` series receives security fixes.

---

## Contributors

Thank you to everyone who has contributed to Tuna.

- [@Eljees](https://github.com/Eljees) — added the parity test that keeps this README's canonical task key order aligned with the serializer ([PR #13](https://github.com/seatrunk/tuna/pull/13)).

---

## License

Copyright (C) 2026 Ricardo Margalho

The C17 source and candidate are licensed under the [GNU Affero General Public License](LICENSE.md), version 3 only (`AGPL-3.0-only`). Tuna is distributed without any warranty. See the license for details.

Releases up to and including `v1.3.0` were published under the MIT License and remain available under it. That notice and the third-party licenses are preserved in [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md).
