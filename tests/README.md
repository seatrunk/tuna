# Testing Tuna

The test drivers use Python 3.9 or later and its standard library. The product and its build, test and distribution paths are independent of the previous implementation. Run these commands from the repository root.

```sh
python3 tests/test_repository.py
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release
cmake --build build
ctest --test-dir build --output-on-failure --no-tests=error
python3 tests/test_repository.py --binary build/tuna
```

On Windows use a Visual Studio developer shell, `python` and paths ending in `.exe`. CTest supplies the executable paths automatically. Keep `BUILD_TESTING=ON` for this configuration.

## Suites

| Driver | Input and coverage |
| --- | --- |
| `tests/contract.py build/tuna` | Public CLI, options, spec header, field validation, error order, queries, every state transition, canonical files, opaque metadata, exit codes and version output. |
| `tests/transitions.py build/tuna` | Malformed claim inputs and attempt counters, with byte-for-byte checks of the original file on refusal. |
| `tests/stress.py build/tuna_test` | Real process contention, serial snapshots, lock timeout and recovery, Windows file sharing, large graphs and small randomized graphs checked against an independent exhaustive implementation. |
| `tests/faults.py build/tuna_test` | Every allocation observed on representative paths, file and output failures, interrupted writes, crashes before and after replacement, subsequent readers and writers, and a real closed pipe. POSIX also exercises a file size limit. |
| `tests/releasecheck.py build/releasecheck` | CLI errors, tags, dates, changelog structure and exact release notes, including fenced content and output failures. |
| `tests/test_repository.py [--binary build/tuna]` | Source, vendor integrity, workflow policy and README contracts. Passing the binary replays the six documented commands in a temporary directory and compares complete envelopes after normalizing `started_at`. |
| `tests/distribution.py DIRECTORY TARGET` | Release workflow checks the packaged executable against the two build digests and native file format. On a matching host the driver checks exact version output and a full task lifecycle. It needs the package's `build.json`, `TUNA_VERSION` and `GITHUB_SHA`. The `--inspect-only` option skips execution. |

CTest registers the first five suites. Repository and distribution checks are standalone. The distribution targets are `linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`, `darwin/amd64` and `darwin/arm64`. Both macOS targets use the same universal executable.

On macOS, the stress suite races first-time writers in fresh directories.
Fault tests independently exercise the case where the first open of
`tasks.lock` reports a missing file during concurrent creation.

The instrumented executable is test-only. `TUNA_STATS=1` reports arena and fault counts and [timings](../bench/timings.md). `TUNA_FAIL=point:N` and `TUNA_CRASH=point:N` inject an error or immediate exit at the Nth call. `TUNA_HOLD_MS` delays a lock owner. Run fault experiments in disposable directories. `TUNA_STRESS_ROUNDS` controls start races with 20 contenders per round, defaulting to 20 rounds. The portable reader test uses 144 processes in bounded batches to keep sanitizer memory predictable.

Linux x86-64 CI additionally runs `python3 tests/readers.py build/tuna` against the production binary. A pipe barrier releases 256 readers and a writer together. Each reader starts emitting a snapshot larger than its output pipe. While all 256 processes are still live, another write must succeed. Each in-flight response must contain exactly the state before or after the first write, and a fresh reader must see the second write. This checks concurrent process behavior independently of how the scheduler distributes CPU time.

For address, undefined behavior and implicit integer conversion checks on Linux with Clang, configure a separate Debug build with `-DTUNA_SANITIZERS=ON`. Repeat with `-DTUNA_ARENA_ISOLATED=ON` to isolate individual allocations in `tuna_test`. Run CTest in both configurations and also point `contract.py` at each instrumented binary.

## Candidate checks

The [Quickstart](../README.md#quickstart-60-seconds) and [demo](../examples/demo)
share the same SPEC and task. Repository tests check the source version against
the documented target and check local documentation links. With `--binary`,
the tests also replay the six commands and verify the
[recovery example](../docs/examples.md) on a separate temporary copy.

## Migration coverage

| Historical checks | Current coverage |
| --- | --- |
| `internal/cli`, `internal/state`, `internal/spec`, `internal/plan` and `internal/version` | CLI and persistence contracts against native executables. In-memory APIs are different, so former package-private helpers are covered through observable behavior. |
| `internal/check` and `internal/validate` | Contract cases plus graph stress, direct comparison of cycle and collision diagnostics, the 64-blocker boundary, and a 100,000-task chain. |
| `internal/lock` and `internal/retry` | Process contention, crash recovery, injected errors and native Windows sharing tests. |
| `internal/release` and `cmd/releasecheck` | Release helper tests and packaged binary checks. |
| README lint and canonical key checks | Local links, install artifacts, task and root field order compared with the C tables and writer, and the optional executable replay. |
| Workflow lint and compiler checks | Full action commit pins, checkout credentials, explicit permissions, CI reuse, tag-only publication, provenance and native C17 build configuration. The former language-specific comment restriction was retired. |
| Performance fixtures | `bench/bench.py` records Linux measurements separately. Runtime comparisons use controlled builds and an optional external reference. No speedup is inferred from contract tests. |

For a differential run, pass an existing earlier executable to `python3 tests/contract.py build/tuna --reference /path/to/tuna`. The driver uses separate temporary workspaces. It normalizes generated timestamps, paths and version metadata. It compares stderr presence instead of platform-specific diagnostic wording. The suite checks intentional compatibility differences explicitly. The native CLI treats a root scope as covering all paths, refuses to overwrite an out-of-range attempt counter and emits valid UTF-8 for malformed bytes in metadata. The historical comparator is v1.3.0. The normal contract suite needs no reference binary.

## Limits

The repository checks read the project's block-style workflow conventions. They are static policy checks. They do not interpret arbitrary YAML, shell scripts or GitHub expressions. Vendor verification is offline against reviewed pins. An upstream change requires updating the provenance table, the local hashes and the independent pins together.

The fault sweep covers calls reached by its fixtures. Process termination and short writes cannot prove power-loss durability or filesystem behavior on every mount. The recovery tests check the visible snapshot even when the process lost its reply after committing. Platform-specific cases run only on matching hosts. Release signing, remote publication and attestation verification require separate release evidence.

## Offline installer

The release workflow runs `tests/install.py` against the assembled artifact
on Linux, macOS and Windows for both processor architectures. It checks the
manifest, program identity, example, second install, custom directory and
refusal to overwrite existing files or install damaged bytes. It runs in a
temporary user directory. The installed files never enter the runner's
normal PATH or profile.
