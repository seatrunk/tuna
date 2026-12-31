"""Verify the assembled offline ZIP on a native runner, never the runner's user profile."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile

sys.dont_write_bytecode = True
from distribution import machine, require, smoke


ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / "dist"
VERSION = os.environ["TUNA_VERSION"]
COMMIT = os.environ["GITHUB_SHA"]
PLATFORM = os.environ["PLATFORM"]
WINDOWS = PLATFORM.startswith("windows/")
TARGET = "darwin-universal" if PLATFORM.startswith("darwin/") else PLATFORM.replace("/", "-")
NAME = "tuna.exe" if WINDOWS else "tuna"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verify_and_extract(work):
    manifest = DIST / "SHA256SUMS"
    require(digest(manifest) == os.environ["SUMS_SHA"], "Unexpected manifest")
    checks = {name: sha for sha, name in (line.split("  ") for line in manifest.read_text().splitlines())}
    path = DIST / f"tuna-{VERSION}-setup.zip"
    require(digest(path) == checks[path.name], "Unexpected installer ZIP")
    folder = "tuna-" + VERSION
    files = {"INSTALL.txt", "install.cmd", "install.sh", "SHA256SUMS", "demo/SPEC.md", "demo/tasks.json",
             "LICENSE.md", "THIRD_PARTY_NOTICES.md", "SBOM.spdx.json", "PROVENANCE.json",
             "compiler-rt-21.1.2.LICENSE", "musl-1.2.5.COPYRIGHT"}
    binaries = {}
    for target in ("linux-amd64", "linux-arm64", "darwin-universal", "windows-amd64", "windows-arm64"):
        ext = ".exe" if target.startswith("windows-") else ""
        binaries[f"bin/{target}/tuna{ext}"] = checks[f"tuna-{VERSION}-{target}{ext}"]
    files.update(binaries)
    with zipfile.ZipFile(path) as archive:
        require(sorted(archive.namelist()) == sorted(f"{folder}/{f}" for f in files), "Unexpected ZIP layout")
        archive.extractall(work)
    bundle = work / folder
    expected = "".join(f"{digest(bundle / f)}  {f}\n" for f in sorted(files - {"SHA256SUMS"}))
    require((bundle / "SHA256SUMS").read_bytes() == expected.encode(), "Unexpected inner manifest")
    for name, sha in binaries.items():
        require(digest(bundle / name) == sha, f"Unexpected bytes in {name}")
    for name in files & checks.keys():
        require(digest(bundle / name) == checks[name], f"Metadata differs for {name}")
    for name in ("INSTALL.txt", "install.cmd", "install.sh"):
        text = (bundle / name).read_text(encoding="ascii")
        require(VERSION in text and COMMIT[:10] in text, f"Missing revision in {name}")
    return bundle


def invoke(args, directory, env, success=True):
    run = subprocess.run(args, cwd=directory, env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
    if (run.returncode == 0) != success:
        raise RuntimeError(f"{args} exited {run.returncode}: {run.stdout!r} {run.stderr!r}")
    return run.stdout


def exercise(work):
    bundle = verify_and_extract(work / "Tuna & more [1] ! caf\u00e9")
    home = work / "fresh user [2] & files"
    home.mkdir()
    env = dict(os.environ, HOME=str(home), LOCALAPPDATA=str(home))
    env.pop("TUNA_INSTALL_DIR", None)
    if WINDOWS:
        launch = [os.environ["COMSPEC"], "/d", "/c", r".\install.cmd", "--no-pause"]
        normal = home / "Programs/Tuna"
    else:
        launch = ["sh", "install.sh"]
        normal = home / (".local/share/tuna" if VERSION == "dev" else ".local")
    if VERSION == "dev":
        normal = normal / ("dev-" + COMMIT[:10])
    normal = normal / "bin"
    src = bundle / "bin" / TARGET / NAME
    out = normal / NAME
    original = src.read_bytes()

    if PLATFORM.startswith("darwin/"):
        tools = work / "unsupported"
        tools.mkdir()
        probe = tools / "sw_vers"
        probe.write_text("#!/bin/sh\necho 12.7.6\n", encoding="ascii")
        probe.chmod(0o700)
        invoke(launch, bundle, dict(env, PATH=str(tools) + os.pathsep + env["PATH"]), False)
        require(not out.exists(), "Accepted an unsupported macOS version")

    # No installation may take place when the chosen bytes differ from the build.
    src.write_bytes(original + b"bad")
    invoke(launch, bundle, env, False)
    require(not out.exists(), "Corrupted input was installed")
    src.write_bytes(original)

    invoke(launch, bundle, env)
    require(out.read_bytes() == original and os.access(out, os.X_OK), "Incorrect installation")
    identity = out.stat()
    repeat = (["pwsh", "-NoProfile", "-NonInteractive", "-Command",
               r"& $env:COMSPEC /d /c .\install.cmd --no-pause; exit $LASTEXITCODE"] if WINDOWS else launch)
    confirmation = invoke(repeat, bundle, env)
    expected = f"Tuna {VERSION} ({COMMIT[:10]}) installed at ".encode("ascii")
    require(expected in confirmation, f"No installer confirmation on second run: {confirmation!r}")
    require(os.path.samestat(identity, out.stat()), "Reinstall replaced a working file")
    require(list(normal.iterdir()) == [out], "Unexpected installation files")
    instructions = (bundle / "INSTALL.txt").read_text(encoding="ascii")
    shown = str(normal.relative_to(home))
    require(shown in instructions, "Incorrect PATH in the instructions")
    smoke(out, PLATFORM, VERSION, COMMIT)

    # Check the documented PATH and both commands against the shipped example.
    # Match the instructions to fixed templates. Never execute text from the ZIP as a command.
    dev = f"dev-{COMMIT[:10]}" if VERSION == "dev" else None
    if WINDOWS:
        folder = r"Programs\Tuna" + ("\\" + dev if dev else "") + r"\bin"
        path_line = f'$env:Path = "$env:LOCALAPPDATA\\{folder};$env:Path"'
        check = ["pwsh", "-NoProfile", "-NonInteractive", "-Command", path_line + "; tuna version"]
    else:
        folder = f".local/share/tuna/{dev}/bin" if dev else ".local/bin"
        path_line = f'export PATH="$HOME/{folder}:$PATH"'
        check = ["sh", "-c", path_line + " && tuna version"]
    require(path_line in instructions, "Missing activation command")
    version = json.loads(invoke(check, bundle, env))
    require(version["data"] == {"commit": COMMIT, "platform": PLATFORM, "version": VERSION}, "Wrong PATH")
    for action in ("validate", "next"):
        data = json.loads(invoke([str(out), action, "--root", ".", "--slug", "demo"], bundle, env))
        require(data["ok"] and not data["errors"], "Shipped example failed")

    other = work / "side by side"
    custom = dict(env, TUNA_INSTALL_DIR=str(other))
    invoke(launch, bundle, custom)
    require((other / NAME).read_bytes() == original, "Custom directory ignored")
    (other / NAME).write_bytes(b"existing installation")
    invoke(launch, bundle, custom, False)
    require((other / NAME).read_bytes() == b"existing installation", "Clobbered another executable")
    if not WINDOWS:
        (other / NAME).unlink()
        (other / NAME).symlink_to(out)
        invoke(launch, bundle, custom, False)
        require((other / NAME).is_symlink() and out.read_bytes() == original, "Followed a destination link")
    print(f"Verified {VERSION} at {COMMIT} for {PLATFORM}: setup, version, demo, repeat, custom path and refusal")


if __name__ == "__main__":
    require(machine() == PLATFORM, "Expected a native host")
    with tempfile.TemporaryDirectory() as temp:
        exercise(Path(temp).resolve())
