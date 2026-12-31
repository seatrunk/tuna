# Architecture

Tuna is a single-process C17 command-line program. Each invocation reads its
input, runs one command, writes one result, and exits. It has no daemon, network
access, database, or background work.

The CMake project version records the release target. The CLI reports the
embedded `TUNA_VERSION` and `TUNA_COMMIT` instead. For a development package,
those values are `dev` and the full source revision. See
[distribution](../packaging/README.md) for how the build is identified.

## Source layout

| Path | Responsibility |
| :--- | :--- |
| `src/cli` | Program entry, option parsing, `SPEC.md` header check, command flow, and output envelope |
| `src/core` | JSON, plan model, validation, dependency graph, queries, state transitions, serialization, and memory |
| `src/os` | Files, locking, clocks, and persistence, with POSIX and Windows implementations |
| `src/testing` | Fault injection, compiled only into `tuna_test` |
| `include/tuna` | Interfaces shared by the modules |
| `third_party/yyjson` | Unmodified yyjson 0.13.0 source |
| `tests` | Contract, concurrency, and fault tests |
| `bench` | Benchmarks |
| `tools` | Changelog and release tag checker |

## Command flow

`version` and `--version` bypass the plan and lock entirely. The other
commands follow these steps.


1. Parse and validate the command line. Usage errors stop here, before any plan
   file is opened.
2. Load `tasks.json`. `start` and `record` first check the file, take the lock,
   and then read it again.
3. Parse the JSON into the plan model. `validate` also scans the `SPEC.md` header.
4. For read-only commands, check the plan and build the dependency graph. For
   `start` and `record`, check only the requested transition and apply it.
5. If the state changed, replace `tasks.json`.
6. Release the lock and write the JSON envelope to stdout.

The result is written after the state is saved, so a failed stdout write does not
undo a change.

## Scope compatibility

The path check is lexical and case-sensitive. A directory covers descendants
on component boundaries. A normalized root scope covers every path. Two
independent unfinished tasks with overlapping scopes violate the plan.
A claim also checks the candidate against active tasks under the lock.
A caller must still validate the complete plan before scheduling. See the
[migration example](migration.md#root-scopes) for the change from v1.3.0.

## Data and memory

All working memory for a command comes from an arena that is released as a whole
at exit. Allocation failures and limits are reported as exit code `2`. Unknown
fields keep their original values, including numbers too large for native types,
and are written in a fixed key order.

The limits are 256 MiB for both input and formatted `tasks.json`, 10,000 levels of JSON nesting, and 8 GiB
for the arena. A line in the `SPEC.md` header must be shorter than 64 KiB.

## Persistence

`start` and `record` hold an exclusive lock on `tasks.lock`, a permanent file next
to `tasks.json`. While holding it, Tuna:

1. creates a randomly named `.tuna-*` file in the same directory;
2. writes the complete new state, carries over the POSIX mode or Windows access
   control list, and syncs the file;
3. checks that the files involved were not replaced by another program;
4. renames the temporary file over `tasks.json`;
5. syncs the directory on Linux and macOS. Windows uses a write-through move.

These steps assume a local filesystem with working locks and atomic renames in
the same directory. The lock coordinates Tuna processes only. The identity checks
catch many outside changes, but another program can still write between the check
and the rename.

On macOS, concurrent creators of the same new lock can encounter
[`ENOENT` from `openat` with `O_CREAT`](https://github.com/Soph/macos-openat-enoent).
Tuna then attempts one open of the existing sentinel relative to the same
directory descriptor. It retains the link, owner and identity checks.
If the sentinel is missing or unsafe, the operation fails before a write.

The rename is the commit point:

| Failure | State of `tasks.json` |
| :--- | :--- |
| Before the rename | Old state |
| After the rename, reported by Tuna | New state is visible; stderr says to check before retrying |
| Process killed or machine stopped near the rename | Unknown to the caller; run `tuna status` |

Tuna never repeats a change automatically. Durability after a power loss also
depends on the filesystem and storage device honoring sync requests.

Commands that write refuse symbolic links and Windows reparse points for
`tasks.json` and `tasks.lock`. They keep the parent directory open so that
replacing it cannot redirect the write. Read-only commands take no lock and
follow links to regular files.

## Tests

`ctest` runs five Python suites.

- `contract` runs `tuna` and checks output, exit codes, and saved state;
- `transitions` checks that unsafe changes leave the input untouched.
- `stress` runs concurrent processes against shared plans;
- `faults` makes allocation, locking, writing, and renaming fail at chosen points.
- `releasecheck` validates changelog parsing and release metadata.

Linux CI also checks the documentation and repository against the executable with
`tests/test_repository.py`. See [the test guide](../tests/README.md).

`stress` and `faults` use `tuna_test`, which is the same program with test hooks.
The hooks are not compiled into `tuna`. The contract suite can also compare results
with an earlier binary through its optional `--reference` argument.
