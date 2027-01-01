# Installing Tuna

The current stable release is [v1.3.0](https://github.com/seatrunk/tuna/releases/tag/v1.3.0).
The C17 candidate targets `v2.0.0`. Keep both executables in separate
directories and select one by its full path while checking an upgrade.
The CLI needs no service, language runtime installation or network access.

## Direct install

1. **Choose a v2 build.** [Check the candidate run](#download-a-candidate)
   and open **Install Tuna candidate** in the **Release** summary. After
   publication use the exact [release](https://github.com/seatrunk/tuna/releases)
   instead. Independently confirm the source, commit, digests and commands.
   Check the tag and [GitHub/Sigstore attestations](signatures.md#release-attestations) for a release.
2. **Set up proof.** Use [OpenSSL 3.5+ with ML-DSA-87](#get-openssl).
   Collect `tuna-v2.txt`, `tuna-v2.sig` and `tuna-mldsa87.pub.pem`:

   - **Candidate:** take `release-notes/tuna-v2.txt` from the approved
     assembly's `release-notes` artifact. Obtain the detached signature and public key
     from the owner only after separate approval and offline signing.
   - **Release:** look in **Assets** of that exact release for all three
     files, separate from the thirteen distribution files. They are available
     over HTTPS without an account only if specifically authorized and
     attached after offline signing. The workflow does not attach them.

   Stop if any file is absent. Match the key to an independently trusted
   [fingerprint](signatures.md), not one supplied with the download. Keep
   the three files in a private folder separate from PATH, downloads,
   temporary files, checkout and installation. Set its absolute path:

   - Unix: `export TUNA_PROOF="$HOME/Tuna proof"`
   - PowerShell: `$env:TUNA_PROOF = "$HOME\Tuna proof"`

3. **Paste one complete Direct install block** for your system in a trusted
   user terminal outside the download and proof folders. It checks the pinned
   key, signature and exact identity before download, then each ZIP digest
   before extraction. No Python, administrator access or manual extraction.
   **Stop if proof is missing or any check fails.**
4. **Check the result.** Run the full-path version command below the block.
   Confirm the version, commit and platform. For `tuna version`, follow the
   PATH instructions for [Windows](#windows) or [Linux and macOS](#linux-and-macos).

| Host | Terminal | Published release download | Both channels |
| --- | --- | --- | --- |
| Windows x64 or ARM64 | PowerShell | `curl.exe` | Built-in Windows PowerShell and .NET ZIP support |
| Linux x86-64 or ARM64 | sh or Bash | `curl` | `unzip`, `sha256sum` or `shasum`, local hard links |
| macOS 13+ Intel or Apple Silicon | zsh, sh or Bash | `curl` | `unzip`, `shasum`, local hard links |

**Candidate only.** Use an authenticated [GitHub CLI](https://cli.github.com/manual/gh_api)
with Actions read access and `gh api --allow-escape-sequences` support.
Artifacts expire. Releases use HTTPS without a GitHub account. The bundled
installer checks the selected binary. Keep OS protections in place and see
[first launch](#first-launch-and-os-prompts) for prompts.

The command cleans up the temporary download. It leaves shell settings
and other versions untouched. Set `TUNA_INSTALL_DIR` to an absolute private
directory before installing side by side. Keep the verified distribution
and proof for offline use. [Agents and CI](agents.md) can pin the build and
digests, disable prompts and capture JSON in one call.

### Get OpenSSL

- **Linux x86-64 or ARM64:** use your OS package manager or a verified
  [OpenSSL source release](https://openssl-library.org/source/).
- **macOS Intel or Apple Silicon:** with [Homebrew](https://formulae.brew.sh/formula/openssl@3),
  run `brew install openssl@3`, then `export PATH="$(brew --prefix openssl@3)/bin:$PATH"`.
- **Windows x64 or ARM64:** choose the matching [OpenSSL installer](https://github.com/openssl/installer/releases),
  verify its signature and put its trusted `bin` directory first on the session PATH.

Check `command -v openssl` on Unix or `Get-Command openssl.exe` in PowerShell.
In that same terminal run `openssl version` and `openssl list -signature-algorithms`.
Stop unless the trusted executable reports OpenSSL 3.5 or newer and lists `ML-DSA-87`.

## Install from one ZIP

One setup ZIP covers six platforms. **The ZIP alone is not proof.** The
following checks apply to offline setup, portable use and individual binaries.

### Verify the download

1. Collect the [proof files](#direct-install) separately. For a candidate,
   keep the original [Actions ZIP](#download-a-candidate) intact. For a
   release, confirm the tag and commit and collect **all thirteen distribution assets**
   in one directory, including `SHA256SUMS` and `tuna-v2.0.0-setup.zip`.
   Exclude source archives. Keep `tuna.sigstore.json` outside and verify the
   [release attestations](signatures.md#release-attestations).
2. **Before extracting or running anything**, use Python 3 and OpenSSL 3.5+
   in a trusted checkout to [verify the detached ML-DSA-87 proof and all assets](signatures.md#verify-offline)
   on the target host. Require exit 0 and `ML-DSA-87 manifest verified`.
   Never use a verifier from the download. Stop on missing proof or any failure.
3. Keep the verified files private and unchanged. For a candidate, now unpack
   the outer ZIP and use `tuna-dev-setup.zip`. Compare the setup ZIP's full
   SHA-256 with its authenticated `SHA256SUMS` entry (substitute the candidate
   filename below). Stop on mismatch. Extract the setup ZIP to a new private
   folder before following the platform instructions.

| System | In the download folder |
| --- | --- |
| Windows PowerShell | `(Get-FileHash -Algorithm SHA256 -LiteralPath .\tuna-v2.0.0-setup.zip).Hash.ToLowerInvariant()` |
| macOS | `shasum -a 256 tuna-v2.0.0-setup.zip` |
| Linux | `sha256sum tuna-v2.0.0-setup.zip` |

### Windows

1. After [verification](#verify-the-download), use **Extract All** and open the folder containing `INSTALL.txt`.
2. Double-click `install.cmd`. Windows PowerShell verifies and copies `tuna.exe`
   for your account. From a terminal, `cmd.exe /d /c .\install.cmd --no-pause` skips the prompt.
3. For the published version, run the following in PowerShell. A candidate has
   its own directory, so copy the matching lines from its `INSTALL.txt` instead.

```powershell
$env:Path = "$env:LOCALAPPDATA\Programs\Tuna\bin;$env:Path"
tuna version
```

For future sessions, open **Edit environment variables for your account**.
Select **Path → Edit → New**, paste the directory printed by the installer
and open a new terminal. Use `Get-Command tuna` to see which copy is active.

### Linux and macOS

After [verification](#verify-the-download), open a terminal in the directory containing `INSTALL.txt`. Use a normal user
account and a local disk with hard link support. On Linux the installer
needs `sha256sum` or `shasum`. macOS requires
version 13 or later. These commands are for the published version. For a
candidate, use the directory shown in its `INSTALL.txt`.

```sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
tuna version
```

Use `command -v tuna` to check the selected copy. If your usual PATH lacks
this directory, add the export line once to your shell configuration, such
as `~/.zshrc` or `~/.bashrc`, then open a new terminal.

### First launch and OS prompts

These binaries have no Windows Authenticode signature or Apple notarization.
[Windows SmartScreen](https://learn.microsoft.com/en-us/windows/security/operating-system-security/virus-and-threat-protection/microsoft-defender-smartscreen/)
may flag an unfamiliar download. Confirm the source and hash, keep protections
enabled and follow the software approval policy for your computer.

On macOS, if the only alert concerns an unverified developer, check the exact
file and the source. When you trust the verified file and your policy allows
it, review the per-app **Open Anyway** option in **System Settings → Privacy &
Security** after the first launch attempt. See [Apple's safety guidance](https://support.apple.com/en-us/102445).
Stop if there is a warning about damage or malware. Hosted CI checks the native
program and installer, without reproducing browser download warnings.

### Use Tuna

Look for `v2.0.0` in the version output after installing the stable release.
Candidates report `dev` and a commit. From the extracted folder, try these
read-only commands against the included example.

```sh
tuna validate --root . --slug demo
tuna next --root . --slug demo
```

**Portable use.** [Verify first](#verify-the-download), then pick the executable
under `bin/` in the extracted directory.
On Windows use `.\bin\windows-amd64\tuna.exe version` on x64, or substitute
`windows-arm64` on ARM64. On Unix select `linux-amd64`, `linux-arm64` or
`darwin-universal`. If needed, use `chmod +x bin/darwin-universal/tuna`
with the appropriate directory, then run `./bin/darwin-universal/tuna version`.
If the OS or your organization blocks an installer or binary, check its
source and the applicable software approval policy. Do not disable protections.

**Existing copy.** Repeating setup with the same binary is safe. If the file
already there differs, the installer stops. To try the new build alongside
another, select a fresh, private folder on a local disk. For example, run
`TUNA_INSTALL_DIR="$HOME/tuna-v2/bin" sh install.sh` on Unix. In PowerShell,
set `$env:TUNA_INSTALL_DIR = "$HOME\tuna-v2\bin"` in a new terminal, then run
`cmd.exe /d /c .\install.cmd --no-pause`. Use that directory in the PATH examples.
If another Tuna still appears first, use the full path and check your PATH
ordering before [migrating a plan](migration.md).

**Removal.** Remove only the installed `tuna` or `tuna.exe` and any PATH entry
you added for it. No registry entry, service, shell profile or plan is changed
by setup. Leave existing `tasks.json` and `tasks.lock` files alone.

## Select a binary

| Host | C17 file in the `tuna-dev` artifact | v1.3.0 asset |
| --- | --- | --- |
| Linux x86-64 | `tuna-dev-linux-amd64` | `tuna-v1.3.0-linux-amd64` |
| Linux ARM64 | `tuna-dev-linux-arm64` | `tuna-v1.3.0-linux-arm64` |
| Windows x86-64 | `tuna-dev-windows-amd64.exe` | `tuna-v1.3.0-windows-amd64.exe` |
| Windows ARM64 | `tuna-dev-windows-arm64.exe` | No native asset |
| macOS 13+ on Intel or Apple Silicon | `tuna-dev-darwin-universal` | No asset |

The table lists the stand-alone executables for scripted installs. For v2,
[verify the entire distribution](#verify-the-download) before running one.
Use the [v1.3.0 instructions](#install-v130-on-linux-x86-64) for the published Linux build. Match other stable assets to the release's `SHA256SUMS`.
The [distribution guide](../packaging/README.md) lists runtime and signing details.

## Download a candidate

Choose a reviewed full commit on `refs/heads/development` in `seatrunk/tuna`. Open the
[workflow runs](https://github.com/seatrunk/tuna/actions?query=branch%3Adevelopment)
and confirm that CI, Release and Performance succeeded for that commit.
Confirm the **Release** run ID and the successful `assemble` job that uploaded
`tuna-dev`. Match the artifact ID and full outer ZIP SHA-256 in its upload
log to the approved values, artifact metadata and manifest. Use that job's
attempt for `ATTEMPT`, the summary and `release-notes`. If only `install`
reran (for example, attempt 2 using attempt 1's assembly), require a successful
final run and evidence that it reused those exact artifacts. Never infer the
assembly attempt from the current attempt alone. Stop if the link is unclear.
Ignore intermediate artifacts, forks and rehearsals marked
`tuna-rehearsal.txt`. A successful workflow alone does not authorize installation.

For [direct install](#direct-install), use the matching summary and proof.
For offline use, download the original Actions ZIP with a signed-in GitHub
account. Do not auto-extract or repackage it. [Verify before extraction](#verify-the-download).
The development installer uses a directory named after the first ten commit digits.

**Linux x86-64 audit and portable use (development push).** Start in the root
of a trusted checkout. Use Bash, GNU coreutils, unzip, Python 3, OpenSSL 3.5+
and the authenticated GitHub CLI. Set `TUNA_PROOF` as above. From independent
approval records set `REV` (full commit), `RUN` (numeric run ID), `ATTEMPT` (assembly),
`ARTIFACT_ID` and `ARCHIVE_SHA` (outer ZIP, lowercase hex). Include the
parentheses. The example keeps the download in a new private directory.

```bash
(
set -euo pipefail
umask 077
checkout="$PWD"
[[ "$TUNA_PROOF" == /* && "$REV" =~ ^[0-9a-f]{40}$ && "$RUN" =~ ^[1-9][0-9]*$ ]]
[[ "$ATTEMPT" =~ ^[1-9][0-9]*$ && "$ARTIFACT_ID" =~ ^[1-9][0-9]*$ && "$ARCHIVE_SHA" =~ ^[0-9a-f]{64}$ ]]
work=$(mktemp -d)
[[ "$work" == /* ]]
printf 'Download directory: %s\n' "$work"
cd "$work"
api=repos/seatrunk/tuna/actions
gh api "$api/runs/$RUN" > run.json
gh api "$api/runs/$RUN/attempts/$ATTEMPT" > attempt.json
gh api "$api/runs/$RUN/attempts/$ATTEMPT/jobs?per_page=100" > jobs.json
gh api "$api/runs/$RUN/artifacts" > artifacts.json
python3 -I - "$REV" "$RUN" "$ATTEMPT" "$ARTIFACT_ID" "$ARCHIVE_SHA" <<'PY'
import json, pathlib, sys
rev, run_id, attempt, artifact_id, archive_sha = sys.argv[1:]
run = json.loads(pathlib.Path("run.json").read_text())
repo = run["repository"]
if (repo["full_name"], run["head_repository"]["id"], run["path"]) != (
    "seatrunk/tuna", repo["id"], ".github/workflows/release.yml") or int(attempt) > run["run_attempt"]:
    raise SystemExit("Unexpected workflow or attempt")
if (run["id"], run["name"], run["event"], run["head_branch"], run["head_sha"],
    run["conclusion"]) != (int(run_id), "Release", "push", "development", rev, "success"):
    raise SystemExit("Unexpected run")
producer = json.loads(pathlib.Path("attempt.json").read_text())
fields = ("id", "workflow_id", "path", "event", "head_branch", "head_sha")
if producer["run_attempt"] != int(attempt) or any(producer[k] != run[k] for k in fields):
    raise SystemExit("Unexpected assembly attempt")
jobs = json.loads(pathlib.Path("jobs.json").read_text())["jobs"]
assembly, = [j for j in jobs if j["name"] == "assemble"]
if "run_attempt" in assembly and assembly["run_attempt"] != producer["run_attempt"]:
    raise SystemExit("Assembly belongs to another attempt")
if (assembly["run_id"], assembly["head_sha"], assembly["conclusion"]) != (int(run_id), rev, "success"):
    raise SystemExit("Unexpected assembly job")
items = json.loads(pathlib.Path("artifacts.json").read_text())["artifacts"]
artifact, = [a for a in items if a["name"] == "tuna-dev" and not a["expired"]]
origin = artifact["workflow_run"]
if (origin["id"], origin["repository_id"], origin["head_repository_id"],
    origin["head_branch"], origin["head_sha"]) != (int(run_id), repo["id"], repo["id"], "development", rev):
    raise SystemExit("Unexpected artifact origin")
if not assembly["started_at"] <= artifact["created_at"] <= assembly["completed_at"]:
    raise SystemExit("Artifact not created during the approved assembly")
if artifact["id"] != int(artifact_id) or artifact["digest"] != "sha256:" + archive_sha:
    raise SystemExit("Unexpected artifact or archive digest")
pathlib.Path("archive.sha256").write_text(artifact["digest"][7:] + "  candidate.zip\n")
PY
gh api "$api/artifacts/$ARTIFACT_ID/zip" --allow-escape-sequences > candidate.zip
sha256sum --check archive.sha256
cd "$checkout"
python3 -I packaging/signatures.py verify "$work/candidate.zip" "$TUNA_PROOF" \
  "run-$RUN" "$REV" "$ATTEMPT" "$ARTIFACT_ID" "$ARCHIVE_SHA"
cd "$work"
unset UNZIP UNZIPOPT
unzip -q candidate.zip -d package
cd package
sha256sum --strict --check SHA256SUMS
python3 -I - "$REV" <<'PY'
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

On macOS and Windows, [authenticate the original ZIP](#verify-the-download)
before extraction too. On macOS check the extracted files with `shasum -a 256 -c SHA256SUMS`,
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

## Try the development branch

To try C17 from source, use CMake 3.21 or newer, Ninja, Git and a C17 compiler.
Start a separate Bash session in a fresh directory for this example.
The install commands enable `set -eu`, so a failed command can close that
session. The path change lasts for that session only.

```bash
set -eu
git clone --branch development --single-branch https://github.com/seatrunk/tuna.git
cd tuna
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DTUNA_COMMIT="$(git rev-parse HEAD)"
cmake --build build --target tuna
export PATH="$PWD/build:$PATH"
tuna version
```

Check the reported commit before trying [the demo](../README.md#quickstart-60-seconds).

## Install v1.3.0 on Linux x86-64

For the published **v1.3.0** Linux x86-64 binary, run this alternative in a
separate shell and an empty directory with GNU coreutils.

```bash
set -eu
TAG=v1.3.0
BASE="https://github.com/seatrunk/tuna/releases/download/${TAG}"
curl -fsSLO "${BASE}/tuna-${TAG}-linux-amd64"
curl -fsSLO "${BASE}/SHA256SUMS"
sha256sum --ignore-missing -c SHA256SUMS
mkdir bin
install -m 0755 "tuna-${TAG}-linux-amd64" bin/tuna
export PATH="$PWD/bin:$PATH"
tuna version
```
