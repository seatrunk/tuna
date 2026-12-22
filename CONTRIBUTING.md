# Contributing to tuna

Thanks for your interest in improving tuna. This project values small,
reviewable changes and a deterministic, dependency-free codebase.

## Pull requests

- Keep one scope per pull request: a single feature, fix, or documentation
  change. Split unrelated work into separate pull requests.
- Open an issue before making contract changes (CLI flags, JSON schema,
  error codes, exit codes, lock or state semantics, or other observable
  behavior) so the design can be agreed on first.
- Keep changes focused and avoid touching unrelated files.

## Technical rules

- Use Go 1.23 or newer.
- Use the Go standard library only. No external dependencies.
- Do not write comments in `.go` files, except `//go:build` directives.
- Format all Go code with `gofmt`.
- Run `go vet ./...` and `go test -count=1 ./...` before opening a pull
  request. Both Linux and Windows must stay green.

## Required checks

Every pull request must pass the `ci` and `windows` checks before merging.

## Documentation

- Update `CHANGELOG.md` under the `Unreleased` section for user-visible
  changes.
- Update `README.md` when behavior, flags, schemas, or examples change.

## AI-assisted contributions

AI tools are welcome. If you use them, review the generated output carefully,
test it, and take full responsibility for every line you submit. Contributions
must meet the same quality and review standards regardless of how they were
produced.

## Credit

Contributors are credited in `README.md` and in `CHANGELOG.md` entries for the
changes they made. By submitting a pull request you agree that your
contribution is licensed under the repository's license.
