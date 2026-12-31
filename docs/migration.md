# Migrating from v1.3.0 to the C17 candidate

The target is `v2.0.0`. A previously accepted plan can now fail validation
or refuse a write. That change in observable behavior warrants a major
version. No conversion or new field is required for a compatible plan.

## Compatibility

| Area | What to check before switching |
| --- | --- |
| Commands and results | The five plan commands, `version` and `--version` retain the JSON envelope and [exit codes](../README.md#exit-codes). Branch on the exit code before parsing stdout. Diagnostic text can differ. |
| Plan data | Keep the existing schema, metadata and dependencies. A rewrite can change formatting. Compare values without rounding large numbers. |
| Scopes | A normalized `.` or `./` covers the repository. Check overlapping unfinished tasks and review [root scopes](#root-scopes). |
| Writes | Use a local filesystem, regular plan and lock files and one trusted writer account. Check the [filesystem assumptions](../README.md#filesystem-assumptions) for ownership, link and access restrictions. |
| Limits | Both the input and the formatted replacement must fit 256 MiB. Check the [other limits](../README.md#resource-limits) as well. |
| Invalid data | Invalid Unicode member names at the root or task level stop parsing. Raw metadata values can retain malformed bytes on disk while responses use replacement characters. Check malformed dependencies, scopes, counters and signed 64-bit overflow before attempting writes. |
| Windows | Transient sharing and access errors when opening input or renaming the replacement can add up to one second per affected operation. Writers need directory listing access. |
| Build and license | C17, CMake and Ninja replace the old build. The candidate uses [AGPL-3.0-only](../LICENSE.md). The [historical and third-party notices](../THIRD_PARTY_NOTICES.md) cover earlier MIT releases and bundled components. |

## Root scopes

Suppose two pending tasks have no dependency between them. Task A declares
`["./"]` and task B declares `["src/main.c"]`. The old literal comparison
could admit both. The candidate reports `SCOPE_COLLISION` on validation.
With A running, B cannot be claimed. Limit A to the files it actually
changes, or order the tasks if one really depends on the other. Validate
the revised plan before scheduling.

## Compare isolated snapshots

1. [Verify both binaries](installation.md). Keep the original application
   configuration and binary available. Stop writers and preserve a private,
   consistent copy of the SPEC, plan and file permissions.
2. In Bash, point `PLAN` at that snapshot directory and set `OLD` and `NEW`
   to absolute executable paths. The following example makes two independent
   copies. It stops on the first failure or difference and leaves the copies
   available for inspection. Run the entire block including the parentheses
   to keep the error handling inside a subshell.

```bash
(
set -euo pipefail
umask 077
work=$(mktemp -d)
printf 'Comparison directory %s\n' "$work"
for side in old new; do
  mkdir -p "$work/$side/check"
  cp "$PLAN/SPEC.md" "$PLAN/tasks.json" "$work/$side/check/"
done
for op in validate next status; do
  "$OLD" "$op" --root "$work/old" --slug check > "$work/old/$op.json"
  "$NEW" "$op" --root "$work/new" --slug check > "$work/new/$op.json"
  diff -u "$work/old/$op.json" "$work/new/$op.json"
done
)
```

3. Inspect any differences in error codes, task order, scopes, counters,
   readiness and completion. A byte difference warrants review even if the
   parsed JSON appears equivalent. Keep output private. A clean comparison
   on a closed plan cannot establish write compatibility.
4. Exercise [success and recovery](examples.md) on disposable fixtures.
   Check permissions at the intended destination separately. Copies may
   have a different owner, mode or ACL.
5. Switch a single caller to the verified path with writers stopped. Use
   one version for all mutations of that plan. Confirm the next saved
   transition before continuing.

## Rollback

Stop writers. If a command failed or lost its response, check the current
`tasks.json` and run `status` against the same path. Compare the saved state
with the last known task ID, status, attempts and timestamps. A replacement
may have committed before the failure. Never repeat a write on the basis
of a missing response.

Once the state is reconciled, check it on a copy with the previous executable.
If it is compatible, restore the caller's previous executable path and verify
`version`, `validate` and `status`. Switching binaries leaves committed work
in place. Preserve both snapshots and resolve any discrepancy before resuming.
Avoid restoring a stale snapshot over later work or deleting `tasks.lock`.
