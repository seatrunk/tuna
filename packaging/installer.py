"""Build the same offline setup ZIP for every supported host."""

import hashlib
import os
from pathlib import Path
import re
import sys
import zipfile

import direct
import signatures


ROOT = Path(__file__).resolve().parents[1]
TEMPLATES = ROOT / "packaging/setup"
INPUTS = ("packaging/installer.py", "packaging/direct.py", "packaging/signatures.py", "packaging/tuna-mldsa87.pub.pem",
          "tests/signatures.py", "packaging/setup/install.cmd", "packaging/setup/install.sh",
          "packaging/setup/INSTALL.txt", "examples/demo/SPEC.md", "examples/demo/tasks.json")


def write_archive(path, prefix, files):
    # ZIP's default date is fixed. Never preserve host attributes or build paths.
    with zipfile.ZipFile(path, "x", compression=zipfile.ZIP_DEFLATED) as archive:
        for name, data in sorted(files.items()):
            item = zipfile.ZipInfo(prefix + "/" + name)
            item.create_system = 3
            executable = name == "install.sh" or name.endswith("/tuna")
            item.external_attr = (0o100755 if executable else 0o100644) << 16
            archive.writestr(item, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)


def create(out, version, commit, reports, notices):
    dev = version == "dev"
    short = commit[:10]
    fields = {
        "VERSION": version, "SHORT": short, "COMMIT": commit,
        "UNIX_DIR": f".local/share/tuna/dev-{short}/bin" if dev else ".local/bin",
        "WINDOWS_DIR": rf"Programs\Tuna\dev-{short}\bin" if dev else r"Programs\Tuna\bin",
        "NOTICE": "Development build. Use a copy of your plan." if dev else "Release build.",
    }
    files = {name: (out / name).read_bytes() for name in
             ("LICENSE.md", "THIRD_PARTY_NOTICES.md", "PROVENANCE.json", "SBOM.spdx.json", *notices)}
    for item in reports:
        target = item["target"]
        program = "tuna.exe" if target.startswith("windows-") else "tuna"
        content = (out / item["filename"]).read_bytes()
        digest = hashlib.sha256(content).hexdigest()
        if item["builds"] != [digest, digest]:
            raise ValueError(f"Package input changed for {target}")
        files[f"bin/{target}/{program}"] = content
        fields[target.upper().replace("-", "_")] = digest
    for name in ("SPEC.md", "tasks.json"):
        files["demo/" + name] = (ROOT / "examples/demo" / name).read_bytes()
    for name in ("INSTALL.txt", "install.cmd", "install.sh"):
        text = (TEMPLATES / name).read_text(encoding="ascii")
        text = re.sub(r"@([A-Z0-9_]+)@", lambda m: fields[m[1]], text)
        if name != "install.sh":
            text = text.replace("\n", "\r\n")
        files[name] = text.encode("ascii")

    files["SHA256SUMS"] = "".join(
        f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in sorted(files.items())
    ).encode("ascii")
    write_archive(out / f"tuna-{version}-setup.zip", "tuna-" + version, files)


def workflow_manifest(dist, identity, repository, ref):
    expected = "refs/heads/development" if identity.version == "dev" else "refs/tags/" + identity.source
    message = signatures.manifest(dist, identity)
    if repository == "seatrunk/tuna" and ref == expected:
        return signatures.MESSAGE, message

    # Keep the asset inventory for CI, but never export an upstream identity.
    # The native command fixtures pin these bytes, which cannot pass the
    # installer's mandatory candidate or release header check.
    header = (f"tuna-rehearsal-v2\nchannel=rehearsal\nrepository={repository}\nref={ref}\n"
              f"commit={identity.commit}\nversion={identity.version}\n")
    return "tuna-rehearsal.txt", header.encode("utf-8") + message[len(identity.header):]


def installation_notes(identity: signatures.Identity, digest, manifest_sha):
    unix, windows = direct.commands(identity, digest, manifest_sha)
    source, commit = identity.source, identity.commit
    arguments = (f"{source} {digest} {commit} {identity.attempt} {identity.artifact} "
                 f"{identity.archive} {manifest_sha}")
    repo = "https://github.com/seatrunk/tuna"
    dev = identity.channel == "candidate"
    ref = commit if dev else source
    folder = f"dev-{commit[:10]}" if dev else ""
    posix = f".local/share/tuna/{folder}/bin" if dev else ".local/bin"
    win = "Programs\\Tuna" + ("\\" + folder if dev else "") + "\\bin"
    if dev:
        title = f"Tuna candidate `{commit[:10]}`"
        download = (f"[Workflow artifact]({repo}/actions/runs/{source[4:]}/attempts/{identity.attempt}) · "
                    f"Artifact `{identity.artifact}`. Requires an authenticated GitHub CLI with Actions read "
                    "access and `gh api --allow-escape-sequences`. "
                    "Use a copy of your plan. The artifact expires.")
        proof = (f"Use the [approved assembly]({repo}/blob/{ref}/docs/installation.md#download-a-candidate) "
                 f"(attempt `{identity.attempt}`), not a later install rerun. Get `release-notes/tuna-v2.txt` "
                 "from that assembly and the detached `tuna-v2.sig` and `tuna-mldsa87.pub.pem` "
                 "from the owner after separate approval and offline signing.")
    else:
        title = "Tuna " + source
        base = f"{repo}/releases/download/{source}"
        download = f"[**Download the setup ZIP for all platforms**]({base}/tuna-{source}-setup.zip) · [SHA-256]({base}/SHA256SUMS)"
        proof = (f"Look in [Assets for {source}]({repo}/releases/tag/{source}) for `tuna-v2.txt`, "
                 "the owner's `tuna-v2.sig` and `tuna-mldsa87.pub.pem`, separate from the thirteen distribution files. "
                 "They are available over HTTPS without a GitHub account only if specifically authorized "
                 "and attached after offline signing. The workflow does not attach them. "
                 f"[Check the release attestations with `gh`]({repo}/blob/{ref}/docs/signatures.md#release-attestations).")
    return rf"""## Install {title}

{download}

**Before installing** · If the accompanying file is `tuna-rehearsal.txt`,
these commands are for tests only. Do not install. Otherwise confirm the source, commands, digests
and commit `{commit}` independently. Use a trusted terminal, PATH, private temporary
directory and [OpenSSL 3.5+ with ML-DSA-87]({repo}/blob/{ref}/docs/installation.md#get-openssl).

**Proof** · The workflow produces an unsigned manifest. {proof}
[Match the public key to the independently confirmed fingerprint]({repo}/blob/{ref}/docs/signatures.md).
Keep these three files together outside the download, checkout and installation.
Set `TUNA_PROOF` to that directory's absolute local path, for example
`export TUNA_PROOF="$HOME/Tuna proof"` or `$env:TUNA_PROOF = "$HOME\Tuna proof"`.
Keep the proof out of PATH and temporary work areas. Do not run commands in
the proof or download directory. If proof is missing or any check fails, stop.

**Direct install** · Copy one complete block into a regular user terminal. No Python required.
It checks the pinned key, signature and build identity before downloading, then checks
each ZIP before extraction and installs the native executable.
A different existing copy is kept. [Agent instructions]({repo}/blob/{ref}/docs/agents.md)

**Linux or macOS 13+** · Paste into sh, Bash or zsh with unzip installed.

```sh
{unix}
```

Run `"$HOME/{posix}/tuna" version` to check the default installation.

**Windows x64 or ARM64** · Paste into PowerShell.

```powershell
{windows}
```

Run `& "$env:LOCALAPPDATA\{win}\tuna.exe" version` to check the default installation.

**Agents** · From a trusted checkout of [this commit]({repo}/tree/{commit}), keep
`TUNA_PROOF` set and set `TUNA_INSTALL_DIR` to an absolute private directory.
Use Python 3 on the host. Require exit status zero and the exact version, commit and platform in the JSON on stdout.

```sh
python3 packaging/direct.py {arguments} --dir "$TUNA_INSTALL_DIR"
```

```powershell
python packaging/direct.py {arguments} --dir "$env:TUNA_INSTALL_DIR"
```

**Offline** · First [verify the full distribution and detached proof]({repo}/blob/{ref}/docs/signatures.md#verify-offline)
with the trusted verifier and this build's exact identity. Use the original Actions
ZIP or all thirteen distribution assets, not just the setup ZIP. Only after success,
extract the verified setup ZIP into a new private folder and open the folder containing `INSTALL.txt`.
On Windows double-click `install.cmd`. On Linux or macOS run `sh install.sh`.

For permanent PATH instructions and `tuna version`, see
[Installation and troubleshooting]({repo}/blob/{ref}/docs/installation.md) · [Upgrade from v1]({repo}/blob/{ref}/docs/migration.md)

"""


if __name__ == "__main__":
    source, digest, commit, attempt, artifact, archive = sys.argv[1:]
    identity = signatures.Identity(source, commit, attempt, artifact, archive)
    name, message = workflow_manifest(Path("dist"), identity,
                                      os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_REF"])
    notes = installation_notes(identity, digest, hashlib.sha256(message).hexdigest())
    if f"{digest}  tuna-{identity.version}-setup.zip".encode("ascii") not in message.splitlines():
        raise ValueError("Setup digest does not match the assembled distribution")
    with Path(name).open("xb") as output:
        output.write(message)
    sys.stdout.buffer.write(notes.encode("utf-8"))
