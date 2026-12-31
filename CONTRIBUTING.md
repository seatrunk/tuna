# Contributing to tuna

Thanks for your interest in improving tuna. This project values small,
reviewable changes and a deterministic, self-contained codebase.

## Pull requests

- Keep one scope per pull request: a single feature, fix, or documentation
  change. Split unrelated work into separate pull requests.
- Open an issue before making contract changes (CLI flags, JSON schema,
  error codes, exit codes, lock or state semantics, or other observable
  behavior) so the design can be agreed on first.
- Keep changes focused and avoid touching unrelated files.

## Technical rules

- Write portable C17 that builds with LLVM/Clang, GCC, and MSVC.
- Do not add dependencies. yyjson is the only bundled library; do not edit the
  files in `third_party/`.
- Keep operating system calls in `src/os`, apart from program startup.
- Check every allocation, size calculation, and I/O result.
- Keep comments for constraints that the code cannot express.
- Add or update tests for every behavior change.

## Build and test

You need CMake 3.21 or newer, Ninja, a supported C compiler, and Python 3.9 or
newer:

```bash
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release
cmake --build build
ctest --test-dir build --output-on-failure --no-tests=error
python3 tests/test_repository.py --binary build/tuna
```

For changes to memory handling, parsing, or persistence, also run the tests with
sanitizers using Clang or GCC on Linux:

```bash
cmake -S . -B build-sanitizers -G Ninja -DCMAKE_BUILD_TYPE=Debug -DTUNA_SANITIZERS=ON
cmake --build build-sanitizers
ctest --test-dir build-sanitizers --output-on-failure --no-tests=error
```

To check the structure of the changelog, run:

```bash
build/releasecheck --check-changelog CHANGELOG.md
```

## Compatibility

Development targets `v2.0.0`. Keep the CMake project version, README and
[unreleased notes](CHANGELOG.md#unreleased) aligned. Keep the default binary
identity at `dev`. See [distribution](packaging/README.md) for release metadata.

Use synthetic data in tests, examples, reports and pull requests. Exercise the
[documented migration](docs/migration.md) when changing plan semantics. Check
the exit code, response and saved bytes. The [test guide](tests/README.md)
explains how to compare an existing reference executable. The regular build
and tests require no historical toolchain.

## Required checks

Every pull request must pass CI before merging. CI covers Linux, Windows, and
macOS on x64 and arm64, plus sanitizers and static analysis.

## Documentation

- Update `CHANGELOG.md` under the `Unreleased` section for user-visible
  changes.
- Update `README.md` when behavior, flags, schemas, or examples change.
- Keep the [demo files](examples/demo) in sync with the Quickstart. For
  incompatible changes, document detection, remediation and rollback.
- Preserve the [license](LICENSE.md) and [third-party notices](THIRD_PARTY_NOTICES.md).

## AI-assisted contributions

AI tools are welcome. If you use them, review the generated output carefully,
test it, and take full responsibility for every line you submit. Contributions
must meet the same quality and review standards regardless of how they were
produced.

## Credit

Contributors are credited in `README.md` and in `CHANGELOG.md` entries for the
changes they made. By submitting a pull request you agree that your
contribution is licensed under the GNU Affero General Public License, version 3
only (`AGPL-3.0-only`).
