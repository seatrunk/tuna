# Changelog

All notable changes to this project are documented in this file.

This project follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Under Semantic Versioning, the versioned contract consists of the `tasks.json` schema, the JSON output envelope, the closed error code catalog, and the exit codes `0`, `1`, and `2`.

See [installation](docs/installation.md), [migration](docs/migration.md)
and [examples](docs/examples.md) for the C17 candidate.

## [Unreleased]

**Target `v2.0.0`** · C17 candidates identify themselves as `dev` with a full commit.
The latest published version is `v1.3.0`.

### Breaking changes

- A plan with a repository-wide scope and an independent file claim can now fail validation with `SCOPE_COLLISION`. Narrow the scope or declare a genuine dependency before switching.
- Writes enforce file identity, ownership and input limits. Some existing workspaces need permission or layout changes.
- The migration guide in `docs/migration.md` covers the compatibility checks and recovery procedure. Existing valid plans use the same JSON structure.

### Added

- Mandatory detached ML-DSA-87 proof for v2 downloads. OpenSSL 3.5+ verifies the owner's signature against a pinned public key. An unsigned build manifest is not proof.
- Direct terminal installation on Linux, macOS and Windows. Commands authenticate the exact build before download and check each ZIP before extraction. Agents can select a private directory and capture the installed version as JSON.
- Offline verification of all thirteen assets with Python 3 before extraction. One setup ZIP selects and verifies the native binary, preserves existing installations and includes an example plan.
- Native macOS and Windows arm64 support.
- Five candidate binaries with a checksum manifest, build records, an SPDX 2.3 inventory and repeat builds on each runner.
- Installation instructions in `docs/installation.md` and runnable examples in `docs/examples.md`.
- Resource limits for input size, JSON nesting, and memory, reported with exit code `2`.
- `THIRD_PARTY_NOTICES.md` and `docs/architecture.md`.

### Changed

- Rewrote the CLI, release checker, and tests from Go to C17 and Python, built with CMake and Ninja. Building and testing no longer require Go.
- Changed the license from MIT to the GNU Affero General Public License, version 3 only (`AGPL-3.0-only`). Releases up to and including `v1.3.0` remain available under the MIT License.
- `tuna version` now reports `dev` and `unknown` unless the version and commit are set at configure time.
- `start` and `record` now refuse a `tasks.json` or `tasks.lock` that is a symbolic link or Windows reparse point.
- `record` now exits with code `2` when `attempts` or `max_attempts` would exceed a signed 64-bit integer.
- Malformed dependencies, scopes or attempt counters needed for a transition now stop that write with exit code `2`. Formatted replacements also have to fit the 256 MiB input limit.
- POSIX writers require ownership of the plan and lock. Windows writers need directory listing access.
- Responses replace invalid UTF-8 bytes in raw strings while preserving the original values on disk. Invalid Unicode in root and task member names now stops parsing before names can be merged.
- I/O errors after `tasks.json` has been replaced now say that the new state is already visible.

### Fixed

- Handle a first-use race between two macOS writers when one creates `tasks.lock` and the other sees `ENOENT`. The second writer can open the same lock without repeating a state transition.
- Retry transient Windows file contention (`ERROR_ACCESS_DENIED` and `ERROR_SHARING_VIOLATION`) when opening `tasks.json` or `SPEC.md` and when renaming the atomic write, every 10 ms for up to 1 s; on Linux and macOS each operation is attempted once.

## [1.3.0] - 2026-12-22

### Added

- Parity test ensuring the `README.md` canonical task key order matches `taskOrder`, contributed by @Eljees in PR #13.
- `internal/version` package resolving version and commit from link-time variables with runtime build info fallbacks, including dirty VCS markers, and exposing the runtime platform.
- `tuna version` and `tuna --version` commands emitting the resolved version, commit, and platform in the standard JSON envelope.
- `CHANGELOG.md`, `cmd/releasecheck`, and `internal/release` for extracting tagged changelog sections and validating `CHANGELOG.md` structure.
- Tag-driven `.github/workflows/release.yml` publishing `linux/amd64`, `linux/arm64`, and `windows/amd64` binaries with `SHA256SUMS`, build provenance attestations, Go 1.27, `persist-credentials: false`, and an exact smoke test of the built binary's `version` output.
- Governance documentation: `CODEOWNERS`, `CONTRIBUTING.md`, `SECURITY.md`, and a pull request template.
- Mechanical guards in `internal/lint` rejecting comments in Go files, unpinned workflow actions, `pull_request_target`, missing workflow permissions, and unsafe release workflow ordering.

### Changed

- Hardened `.github/workflows/ci.yml` by pinning actions to full commit SHAs, cancelling superseded pull request runs, cross-compiling `linux/arm64`, and validating `CHANGELOG.md`.
- Restructured `README.md` with a Quickstart and a Contributors section.

## [1.2.0] - 2026-12-06

### Added

- `record --reopen --reason <reason> [--extra-attempts N]` to reopen blocked tasks with auditable `reopen_history` entries and capped extra attempts.
- Optional per-task `max_attempts` override validated with `INVALID_MAX_ATTEMPTS`.
- Schema support for `reopen_history` and per-task `max_attempts`.

## [1.1.0] - 2026-11-30

### Added

- `record --block --reason <reason>` to block a task directly with an escalation response and no cascade.
- `--root <dir>` and `TUNA_ROOT` for `--slug` path resolution.

## [1.0.0] - 2026-11-29

### Added

- Initial deterministic Go CLI with zero external dependencies: `validate`, `next`, `start`, `record`, and `status`.
- `tasks.json` schema, JSON output envelope, closed error code catalog, and exit codes `0`, `1`, and `2`.
- Exclusive OS file locking and atomic persistence on Linux and Windows.
- Lossless round-trip of unknown `tasks.json` fields.

[Unreleased]: https://github.com/seatrunk/tuna/compare/v1.3.0...development
[1.3.0]: https://github.com/seatrunk/tuna/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/seatrunk/tuna/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/seatrunk/tuna/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/seatrunk/tuna/releases/tag/v1.0.0
