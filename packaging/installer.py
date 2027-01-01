"""Build the same offline setup ZIP for every supported host."""

import hashlib
from pathlib import Path
import re
import sys
import zipfile

import direct


ROOT = Path(__file__).resolve().parents[1]
TEMPLATES = ROOT / "packaging/setup"
INPUTS = ("packaging/installer.py", "packaging/direct.py", "packaging/setup/install.cmd", "packaging/setup/install.sh",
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


def installation_notes(source, digest, commit):
    unix, windows = direct.commands(source, digest)
    if not re.fullmatch(r"[a-f0-9]{40}", commit):
        raise ValueError("Expected a full revision")
    repo = "https://github.com/seatrunk/tuna"
    dev = source.startswith("run-")
    ref = commit if dev else source
    folder = f"dev-{commit[:10]}" if dev else ""
    posix = f".local/share/tuna/{folder}/bin" if dev else ".local/bin"
    win = "Programs\\Tuna" + ("\\" + folder if dev else "") + "\\bin"
    if dev:
        title = f"Tuna candidate `{commit[:10]}`"
        download = (f"[Workflow artifact]({repo}/actions/runs/{source[4:]}) · "
                    "Requires an authenticated GitHub CLI with Actions read access. "
                    "Use a copy of your plan. The artifact expires.")
    else:
        title = "Tuna " + source
        base = f"{repo}/releases/download/{source}"
        download = f"[**Download the setup ZIP for all platforms**]({base}/tuna-{source}-setup.zip) · [SHA-256]({base}/SHA256SUMS)"
    return rf"""## Install {title}

{download}

**Direct install** · Copy one complete block into a regular user terminal.
It downloads the package, checks the ZIP before extraction and installs the native executable.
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

**Agents** · From a trusted checkout of [this commit]({repo}/tree/{commit}), set
`TUNA_INSTALL_DIR` to an absolute private directory. Use Python 3 on the host.

```sh
python3 packaging/direct.py {source} {digest} --dir "$TUNA_INSTALL_DIR"
```

```powershell
python packaging/direct.py {source} {digest} --dir "$env:TUNA_INSTALL_DIR"
```

**Offline** · Verify the ZIP, extract it, then open the folder containing `INSTALL.txt`.
On Windows double-click `install.cmd`. On Linux or macOS run `sh install.sh`.

For permanent PATH instructions and `tuna version`, see
[Installation and troubleshooting]({repo}/blob/{ref}/docs/installation.md) · [Upgrade from v1]({repo}/blob/{ref}/docs/migration.md)

"""


if __name__ == "__main__":
    source, digest, commit = sys.argv[1:]
    sys.stdout.buffer.write(installation_notes(source, digest, commit).encode("utf-8"))
