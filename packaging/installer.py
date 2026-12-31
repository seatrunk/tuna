"""Build the same offline setup ZIP for every supported host."""

import hashlib
from pathlib import Path
import re
import sys
import zipfile


ROOT = Path(__file__).resolve().parents[1]
TEMPLATES = ROOT / "packaging/setup"
INPUTS = ("packaging/installer.py", "packaging/setup/install.cmd", "packaging/setup/install.sh",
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


def installation_notes(tag):
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag):
        raise ValueError("Expected a release version")
    base = "https://github.com/seatrunk/tuna/releases/download/" + tag
    return f"""## Install Tuna {tag}

[**Download the setup ZIP for all platforms**]({base}/tuna-{tag}-setup.zip) · [SHA-256]({base}/SHA256SUMS)

Verify the ZIP, extract it, then open the folder containing `INSTALL.txt`.
The installer works offline, selects the native program and keeps existing files.

- **Windows x64 or ARM64** — double-click `install.cmd`.
- **Linux or macOS** — run `sh install.sh` in that folder.

Follow the PATH instructions in `INSTALL.txt` and run `tuna version`.
[Installation and troubleshooting](https://github.com/seatrunk/tuna/blob/{tag}/docs/installation.md) · [Upgrade from v1](https://github.com/seatrunk/tuna/blob/{tag}/docs/migration.md)

"""


if __name__ == "__main__":
    sys.stdout.buffer.write(installation_notes(sys.argv[1]).encode("utf-8"))
