# Changelog

All notable changes to this project are documented in this file.

This project follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Under Semantic Versioning, the versioned contract consists of the `tasks.json` schema, the JSON output envelope, the closed error code catalog, and the exit codes `0`, `1`, and `2`.

## [Unreleased]

### Added

- Parity test ensuring the `README.md` canonical task key order matches `taskOrder`, contributed by @Eljees in PR #13.
- `internal/version` package resolving version and commit from link-time variables with runtime build info fallbacks, including dirty VCS markers, and exposing the runtime platform.
- Governance documentation: `CONTRIBUTING.md`, `SECURITY.md`, pull request template, and code owners.
- `cmd/releasecheck` and `internal/release` for extracting tagged changelog sections and validating `CHANGELOG.md` structure.

## [1.2.0] - 2026-12-06

### Added

- `record --reopen --reason <reason> [--extra-attempts N]` to reopen blocked tasks with auditable `reopen_history` entries and capped extra attempts.
- Optional per-task `max_attempts` override validated with `INVALID_MAX_ATTEMPTS`.
- Schema support for `reopen_history` and per-task `max_attempts`.

## [1.1.0] - 2026-11-30

### Added

- `record --block --reason <reason>` to block a task directly with an escalation response and no cascade.
- `--root <dir>` and `TUNA_ROOT` for `--slug` path resolution.

### Fixed

- File identity checks in write tests on Windows.

## [1.0.0] - 2026-11-29

### Added

- Initial deterministic Go CLI with zero external dependencies: `validate`, `next`, `start`, `record`, and `status`.
- `tasks.json` schema, JSON output envelope, closed error code catalog, and exit codes `0`, `1`, and `2`.
- Exclusive OS file locking and atomic persistence on Linux and Windows.
- Lossless round-trip of unknown `tasks.json` fields.

[Unreleased]: https://github.com/seatrunk/tuna/compare/v1.2.0...HEAD
[1.2.0]: https://github.com/seatrunk/tuna/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/seatrunk/tuna/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/seatrunk/tuna/releases/tag/v1.0.0
