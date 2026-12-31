# Security Policy

## Supported versions

The latest release in the `1.x` series receives security fixes. The published
version is `v1.3.0`. Please also report issues in development builds targeting
`v2.0.0`. Identify a candidate by the commit in `tuna version` and the SHA-256
of the executable. See [artifact verification](docs/installation.md).

## Reporting a vulnerability

Please report security issues privately through GitHub Private Vulnerability
Reporting:

https://github.com/seatrunk/tuna/security/advisories/new

Do not open a public issue for suspected vulnerabilities. Include a
description, the affected version, platform and steps to reproduce with a
minimal synthetic plan. Remove credentials, private paths, identifiers and
sensitive metadata from any output. Tuna can return entire task objects.

## Security scope

tuna is a local CLI with no network access. Security-relevant areas include:

- **State integrity and locking:** atomic persistence of `tasks.json`,
  exclusive locking of `tasks.lock`, safe concurrent `start` and `record`
  operations, and protection against lost updates or corrupt state.
- **Safe parsing:** robust handling of untrusted `SPEC.md` and `tasks.json`
  input, including path validation, scope checks, memory safety, and resource
  limits.
- **Release integrity:** the vendored yyjson source, the build and release
  workflows, and the published artifacts and checksums.

The locking and persistence guarantees assume a local filesystem and cooperating
Tuna processes. Tuna does not run `verification` commands and does not isolate
workers from each other. A process that can write to the plan directory can
change the plan. See the
[filesystem assumptions](README.md#filesystem-assumptions) for details.

Keep the plan directory private to trusted writers. Never execute commands
copied from `verification` or other plan fields without independent review.
If a writer loses its reply, [inspect the saved state](docs/migration.md#rollback)
before deciding whether another operation is necessary.

## Response expectations

We aim to acknowledge reports within a few business days and to provide an
initial assessment within seven days. We will keep you informed while a fix
is developed and coordinate disclosure with you.
