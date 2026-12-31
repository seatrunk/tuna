# Installing Tuna

The current stable release is [v1.3.0](https://github.com/seatrunk/tuna/releases/tag/v1.3.0).
The C17 candidate targets `v2.0.0`. Keep both executables in separate
directories and select one by its full path while checking an upgrade.
The CLI needs no service, language runtime installation or network access.

## Select a binary

| Host | C17 file in the `tuna-dev` artifact | v1.3.0 asset |
| --- | --- | --- |
| Linux x86-64 | `tuna-dev-linux-amd64` | `tuna-v1.3.0-linux-amd64` |
| Linux ARM64 | `tuna-dev-linux-arm64` | `tuna-v1.3.0-linux-arm64` |
| Windows x86-64 | `tuna-dev-windows-amd64.exe` | `tuna-v1.3.0-windows-amd64.exe` |
| Windows ARM64 | `tuna-dev-windows-arm64.exe` | No native asset |
| macOS 13+ on Intel or Apple Silicon | `tuna-dev-darwin-universal` | No asset |

Use the [Quickstart](../README.md#quickstart-60-seconds) for the published
Linux build. Match other stable assets to the release's `SHA256SUMS`.
The [distribution guide](../packaging/README.md) lists runtime and signing details.

## Download a candidate

Choose a reviewed full commit on `development`. Open the
[workflow runs](https://github.com/seatrunk/tuna/actions?query=branch%3Adevelopment)
and confirm that CI, Release and Performance succeeded for that commit.
Use the **Release** run ID. Its assembled artifact is named `tuna-dev`.
The individual build jobs produce intermediate artifacts.

The example below uses Bash, an authenticated GitHub CLI with read access to
Actions, GNU coreutils, unzip and Python 3 on Linux x86-64. Start in an empty
directory. Set `REV` to the expected 40-character commit and `RUN` to the
numeric run ID before executing the commands. Include the parentheses in
both Bash examples so each runs in a subshell.

```bash
(
set -euo pipefail
[[ "$REV" =~ ^[0-9a-f]{40}$ && "$RUN" =~ ^[0-9]+$ ]]
api=repos/seatrunk/tuna/actions
gh api "$api/runs/$RUN" > run.json
gh api "$api/runs/$RUN/artifacts" > artifacts.json
python3 - "$REV" "$RUN" <<'PY'
import json, pathlib, re, sys
rev, run_id = sys.argv[1:]
run = json.loads(pathlib.Path("run.json").read_text())
if (run["id"], run["name"], run["event"], run["head_branch"], run["head_sha"],
    run["conclusion"]) != (int(run_id), "Release", "push", "development", rev, "success"):
    raise SystemExit("Unexpected run")
items = json.loads(pathlib.Path("artifacts.json").read_text())["artifacts"]
artifact, = [a for a in items if a["name"] == "tuna-dev" and not a["expired"]]
if not re.fullmatch(r"sha256:[0-9a-f]{64}", artifact["digest"]):
    raise SystemExit("Missing archive digest")
pathlib.Path("artifact.id").write_text(str(int(artifact["id"])))
pathlib.Path("archive.sha256").write_text(artifact["digest"][7:] + "  candidate.zip\n")
PY
gh api "$api/artifacts/$(cat artifact.id)/zip" > candidate.zip
sha256sum --check archive.sha256
unzip -q candidate.zip -d package
cd package
sha256sum --strict --check SHA256SUMS
python3 - "$REV" <<'PY'
import hashlib, json, pathlib, sys
build = json.loads(pathlib.Path("PROVENANCE.json").read_text())
binary = pathlib.Path("tuna-dev-linux-amd64")
item, = [x for x in build["artifacts"] if x["filename"] == binary.name]
digest = hashlib.sha256(binary.read_bytes()).hexdigest()
if (build["revision"], build["version"], item["commit"], item["builds"]) != (
    sys.argv[1], "dev", sys.argv[1], [digest, digest]):
    raise SystemExit("Unexpected package")
print(digest, binary.name)
PY
chmod 0700 tuna-dev-linux-amd64
./tuna-dev-linux-amd64 version
)
```

Check for `dev`, the full commit and `linux/amd64` in the output. The archive
digest covers the download. The executable has its own digest in `SHA256SUMS`.
Keep the manifest, build record, SPDX inventory and license files with the
archive. A development build has no release attestation.

For macOS, verify the extracted files with `shasum -a 256 -c SHA256SUMS`,
then use `chmod 0700 tuna-dev-darwin-universal` and
`./tuna-dev-darwin-universal version`. On Windows, compare
`Get-FileHash -Algorithm SHA256` for the archive and each extracted file to
their respective digests. Run `.\tuna-dev-windows-amd64.exe version` on x86-64.
In both cases check the build record and reported revision before use.

## Build a pinned revision

With a local clone, a clean checkout of the reviewed commit and the
[build prerequisites](../README.md#building-and-testing), use a fresh build directory.

```bash
(
set -eu
test "$(git rev-parse HEAD)" = "$REV"
test -z "$(git status --porcelain)"
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release -DTUNA_COMMIT="$REV"
cmake --build build
ctest --test-dir build --output-on-failure --no-tests=error
python3 tests/test_repository.py --binary build/tuna
cmake --install build --prefix "$PWD/build/stage"
"$PWD/build/stage/bin/tuna" version
)
```

Local compilers and runtime libraries can produce different bytes from the
packaged builds. Review the [migration checks](migration.md) before a first write.
