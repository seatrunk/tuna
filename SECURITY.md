# Security Policy

## Supported versions

The latest release in the `1.x` series receives security fixes.

## Reporting a vulnerability

Please report security issues privately through GitHub Private Vulnerability
Reporting:

https://github.com/seatrunk/tuna/security/advisories/new

Do not open a public issue for suspected vulnerabilities. Include a
description of the issue, steps to reproduce, affected versions, and any
relevant plan, state, or command output.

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

## Response expectations

We aim to acknowledge reports within a few business days and to provide an
initial assessment within seven days. We will keep you informed while a fix
is developed and coordinate disclosure with you.
