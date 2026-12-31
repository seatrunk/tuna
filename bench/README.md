# Measuring Tuna

The [Performance workflow](../.github/workflows/performance.yml) uses Linux x86-64.
The CLI, normal tests and packaging are independent of this comparison. The only
historical input is a published v1.3.0 executable verified by SHA-256.

## Reproduce a measurement

Use Linux with a writable `/dev/shm`, Python 3, GNU time, binutils, Clang,
LLD, CMake and Ninja. Run from the repository root.

```sh
cmake -S . -B build-O2 -G Ninja -DCMAKE_C_COMPILER=clang \
  -DCMAKE_BUILD_TYPE=Release -DTUNA_OPT=O2 -DTUNA_LTO=off \
  -DTUNA_COMMIT="$(git rev-parse HEAD)"
cmake --build build-O2 --target tuna tuna_test
python3 bench/bench.py --build O2=build-O2 --only small-8013B --json sample.json
```

Omit `--only` for the whole matrix. Repeat `--build NAME=DIR` to compare builds.
The first build is the timing baseline. Supply an earlier executable using
`--reference PATH --reference-sha256 HEX`. Add `--growth` for the comparison at
256, 1,024 and 4,096 tasks. The workflow records the exact options and reference
digest. The full run and growth comparison use separate runners.

When evaluating a candidate for `v2.0.0`, keep the full revision, run URL and
package hash with each result. See the [compatibility notes](../docs/migration.md)
for intentional differences. Compare measurements only after contract checks pass.

The workflow also builds the Linux x86-64 distribution twice with the
[same script as packaging](../.github/scripts/package-linux.sh). It passes that
directory as `--candidate out`. The `package` series measures this static musl
executable. Compare its digest in `binaries.package.sha256` to the corresponding
entry in the distribution's `SHA256SUMS`. The other C builds use the host C
runtime and isolate compiler settings. Their sizes and timings can differ.

## What the results mean

- Every timed sample starts a new process. Wall time runs from spawn until exit
  and includes output and any file sync. CPU time comes from child resource
  usage. The script prepares inputs outside that window. Read tests use warm
  files and write tests start from fresh copies on disk and tmpfs.
- After one warm-up, each round interleaves binaries in seeded random order.
  Compare matching workloads on the same runner. The reported relative time is
  the median of paired ratios with a bootstrap interval. A lower ratio is faster.
  Raw samples and sample counts are included. With few samples the upper
  percentiles are close to the slowest observation.
- Comparisons check results, exit codes and, for mutations, persisted bytes.
  Generated timestamps are normalized. The small fixtures include synthetic
  plans of 8,013 and 16,955 bytes. Larger fixtures exercise wide and deep graphs,
  shared scopes, blockers and validation errors. The 100,000-task workload
  compares C builds only.
- Arena counters and [stage timings](timings.md) come from separate invocations
  of instrumented builds. The 256 KiB check covers peak reserved arena space for
  the small fixtures. It excludes stack space, executable mappings and OS
  allocations. Peak resident memory is measured separately with GNU time.
- The 500 KiB limit applies to each packaged architecture. Each Mach-O slice
  is checked separately. Timings are observations on hosted machines, with no
  universal speed threshold. A large gain on a graph query does not describe
  process startup or durable writes.
