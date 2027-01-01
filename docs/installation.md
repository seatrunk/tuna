# Installing Tuna

The current stable release is [v1.3.0](https://github.com/seatrunk/tuna/releases/tag/v1.3.0).
The C17 candidate targets `v2.0.0`. Keep both executables in separate
directories and select one by its full path while checking an upgrade.
The CLI needs no service, language runtime installation or network access.

## Direct install

1. **Choose the build.** For a candidate, [check the commit and workflow](#download-a-candidate)
   and open the successful **Release** run summary. Look for **Install Tuna
   candidate**. For v2.0.0 after publication, open the exact version in
   [GitHub Releases](https://github.com/seatrunk/tuna/releases). Earlier
   releases have no setup ZIP.
2. **Copy one block.** In **Direct install**, use the copy button for your
   system. Paste the entire block into a regular terminal. No administrator
   access or manual extraction is needed.
3. **Check the result.** Run the full-path version command below that block.
   Confirm the version, commit and platform. To use the short command
   `tuna version`, follow the PATH instructions for [Windows](#windows)
   or [Linux and macOS](#linux-and-macos).

| Host | Terminal | Published release download | Both channels |
| --- | --- | --- | --- |
| Windows x64 or ARM64 | PowerShell | `curl.exe` | Built-in Windows PowerShell and .NET ZIP support |
| Linux x86-64 or ARM64 | sh or Bash | `curl` | `unzip`, `sha256sum` or `shasum`, local hard links |
| macOS 13+ Intel or Apple Silicon | zsh, sh or Bash | `curl` | `unzip`, `shasum`, local hard links |

**Candidate only.** The command uses an authenticated [GitHub CLI](https://cli.github.com/manual/gh_run_download)
to fetch the exact run's artifact. Artifacts expire. A published version
uses HTTPS without a GitHub account. Each block contains a specific setup
ZIP SHA-256. The command checks it before unpacking and the bundled
installer checks the selected binary. Trust the source of the command
and digest. Stop on any mismatch. Keep OS protections in place and see
[first launch](#first-launch-and-os-prompts) for prompts.

The command cleans up the temporary download. It leaves shell settings
and other versions untouched. Set `TUNA_INSTALL_DIR` to an absolute private
directory before installing side by side. Keep the offline ZIP if you
want the example and notices locally. [Agents and CI](agents.md) can
pin the version and hash, disable prompts and capture JSON in one call.

## Install from one ZIP

The easiest option for the upcoming release is **`tuna-v2.0.0-setup.zip`**.
It will appear under [Releases](https://github.com/seatrunk/tuna/releases)
when published. Look for the setup ZIP in Assets, not the source archive.
For a [development candidate](#download-a-candidate), the equivalent is
`tuna-dev-setup.zip`. All files needed for installation are inside the ZIP.
Tuna itself uses no installer service, network or runtime downloads.

### Verify the download

Download the version's `SHA256SUMS` from the same GitHub release. Compare
the entire 64-character hash displayed by the command for your system with
the line ending in `tuna-v2.0.0-setup.zip`. If they differ, stop. The checksum
detects a damaged or mismatched download. The [distribution guide](../packaging/README.md)
explains release provenance and the platform signing limits.

| System | In the download folder |
| --- | --- |
| Windows PowerShell | `(Get-FileHash -Algorithm SHA256 -LiteralPath .\tuna-v2.0.0-setup.zip).Hash.ToLowerInvariant()` |
| macOS | `shasum -a 256 tuna-v2.0.0-setup.zip` |
| Linux | `sha256sum tuna-v2.0.0-setup.zip` |

### Windows

1. Choose **Extract All**. Open the extracted folder containing `INSTALL.txt`.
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

Open a terminal in the directory containing `INSTALL.txt`. Use a normal user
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

**Portable use.** Pick the executable under `bin/` in the extracted directory.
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

The table lists the stand-alone executables for scripted installs.
Use the [v1.3.0 instructions](#install-v130-on-linux-x86-64) for the published Linux build. Match other stable assets to the release's `SHA256SUMS`.
The [distribution guide](../packaging/README.md) lists runtime and signing details.

## Download a candidate

Choose a reviewed full commit on `development`. Open the
[workflow runs](https://github.com/seatrunk/tuna/actions?query=branch%3Adevelopment)
and confirm that CI, Release and Performance succeeded for that commit.
Use the **Release** run ID. Its assembled artifact is named `tuna-dev`.
The individual build jobs produce intermediate artifacts.

Download the assembled `tuna-dev` artifact using a signed-in GitHub account.
Extract that artifact. Compare the SHA-256 of `tuna-dev-setup.zip` to its line
in the adjacent `SHA256SUMS`, using the [commands above](#verify-the-download)
with `tuna-dev-setup.zip` as the filename. If it matches, extract that ZIP and follow
`INSTALL.txt` for your platform. The development installer uses a private
directory named after the first ten digits of the commit. Its scripts work
without the GitHub CLI or Python. The longer example below is an optional
audit of the workflow, archive and stand-alone executable.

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
