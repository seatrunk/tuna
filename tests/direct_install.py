"""Run the pinned installation commands on native hosts. Only the download is simulated."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import zipfile

sys.dont_write_bytecode = True
from distribution import machine, require
from install import COMMIT, DIST, NAME, PLATFORM, ROOT, VERSION, WINDOWS, digest, invoke

sys.path.insert(0, str(ROOT / "packaging"))
import direct
import installer


RUN = os.environ["GITHUB_RUN_ID"]
SOURCE = "run-" + RUN if VERSION == "dev" else VERSION
ZIP = DIST / f"tuna-{VERSION}-setup.zip"
AGENT = ROOT / "packaging/direct.py"


def identity(binary, output):
    expected = {"commit": COMMIT, "platform": PLATFORM, "version": VERSION}
    require(json.loads(output) == {"ok": True, "command": "version", "data": expected, "errors": []},
            f"Wrong installed identity: {output!r}")
    require(subprocess.check_output([binary, "version"], timeout=30) == output, "Unexpected helper output")


def check_notes():
    raw = (ROOT / "notes/release-notes.md").read_bytes()
    require(hashlib.sha256(raw).hexdigest() == os.environ["NOTES_SHA"], "Wrong notes")
    prefix = installer.installation_notes(SOURCE, digest(ZIP), COMMIT)
    require(raw.startswith(prefix.encode()), "Installation notes are stale")
    if VERSION == "dev":
        require(raw == prefix.encode(), "Unexpected text in candidate notes")
    require("\t" not in prefix and "\r" not in prefix, "Escaping changed a Windows path")
    blocks = re.findall(r"^```(?:sh|powershell)\n(.*?)\n```$", prefix, re.S | re.M)
    require(len(blocks) == 4 and tuple(blocks[:2]) == direct.commands(SOURCE, digest(ZIP)), "Wrong commands")
    require(all(f"packaging/direct.py {SOURCE} {digest(ZIP)} --dir" in b for b in blocks[2:]), "Wrong agent pin")
    for src, sha in (("latest", digest(ZIP)), ("v2.0.0;echo", digest(ZIP)), ("run-0", digest(ZIP)),
                     ("run-42", "a" * 63), ("v2.0.0", "b" * 64 + "\n")):
        try:
            direct.commands(src, sha)
        except ValueError:
            continue
        raise AssertionError("Unsafe install arguments")


def fake_gh(folder):
    # Exercise the helper as a real subprocess. No credentials or network are needed.
    if WINDOWS:
        path = folder / "gh.cmd"
        source = r'''@echo off
if not "%~1 %~2 %~3 %~4 %~5 %~6 %~7 %~8"=="run download %GITHUB_RUN_ID% -R seatrunk/tuna -n tuna-dev -D" exit /b 9
mkdir "%~9" || exit /b 8
copy /b "%TEST_ZIP%" "%~9\tuna-dev-setup.zip" > nul || exit /b 7
exit /b 0
'''
    else:
        path = folder / "gh"
        source = '''#!/bin/sh
set -eu
[ "$1 $2 $3 $4 $5 $6 $7 $8" = "run download $GITHUB_RUN_ID -R seatrunk/tuna -n tuna-dev -D" ]
mkdir "$9"
cp "$TEST_ZIP" "$9/tuna-dev-setup.zip"
'''
    path.write_text(source, encoding="ascii")
    path.chmod(0o700)


def release_launch(tag, pin):
    # Keep the generated command intact. Stand in for curl with a local copy of the runner artifact.
    unix, windows = direct.commands(tag, pin)
    if WINDOWS:
        fake = r'''function curl.exe {
    if ($args[-3] -cne $env:TEST_URL -or $args[-2] -ne '-o') { throw 'Incorrect release URL' }
    [IO.File]::Copy($env:TEST_ZIP, $args[-1])
    $global:LASTEXITCODE = [int]$env:TEST_FAIL
}
'''
        return ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", fake + windows]
    fake = '''curl() {
    while [ "$#" -gt 3 ]; do shift; done
    [ "$1" = "$TEST_URL" ] && [ "$2" = "-o" ] || return 9
    cp "$TEST_ZIP" "$3" || return 8
    return "$TEST_FAIL"
}
'''
    return ["/bin/sh", "-c", fake + unix]


def release_path(work, env):
    tag = VERSION
    path = ZIP
    if VERSION == "dev":
        # Rehearse the public URL and directory layout. The program still identifies as dev.
        tag = "v2.0.0"
        path = work / f"tuna-{tag}-setup.zip"
        with zipfile.ZipFile(ZIP) as original, zipfile.ZipFile(path, "x", zipfile.ZIP_DEFLATED) as fixture:
            for name in original.namelist():
                fixture.writestr(name.replace("tuna-dev/", f"tuna-{tag}/", 1), original.read(name))
    url = f"https://github.com/seatrunk/tuna/releases/download/{tag}/{path.name}"
    directory = work / "fresh [1] & local"
    current = dict(env, TEST_ZIP=str(path), TEST_URL=url, TEST_FAIL="0", TUNA_INSTALL_DIR=str(directory))
    command = release_launch(tag, digest(path))
    invoke(command, work, dict(current, TEST_FAIL="23"), False)
    require(not directory.exists(), "A failed download installed an executable")
    invoke(release_launch(tag, "0" * 64), work, current, False)
    require(not directory.exists(), "A mismatched ZIP installed an executable")
    invoke(command, work, current)
    binary = directory / NAME
    identity(binary, invoke([binary, "version"], work, current))
    before = binary.stat()
    invoke(command, work, current)
    require(os.path.samestat(before, binary.stat()), "Repeat installation replaced an executable")
    binary.write_bytes(b"existing file")
    invoke(command, work, current, False)
    require(binary.read_bytes() == b"existing file", "Overwrote an existing installation")


def candidate(work, env):
    fake_gh(work)
    directory = work / "side by side [1] & more"
    current = dict(env, TEST_ZIP=str(ZIP), PATH=str(work) + os.pathsep + os.environ["PATH"])
    def launch(pin, dest):
        return [sys.executable, AGENT, SOURCE, pin, "--dir", dest]

    invoke(launch(digest(ZIP), "relative"), work, current, False)
    invoke(launch("0" * 64, directory), work, current, False)
    require(not directory.exists(), "Agent accepted an invalid digest")
    result = invoke(launch(digest(ZIP), directory), work, current)
    binary = directory / NAME
    identity(binary, result)
    again = invoke(launch(digest(ZIP), directory), work, current)
    require(result == again, "Reinstall changed agent stdout")
    # Also run the chosen shell block with the default destination.
    unix, windows = direct.commands(SOURCE, digest(ZIP))
    if WINDOWS:
        cmd = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", windows]
        parent = work / "Programs/Tuna"
    else:
        cmd = ["/bin/sh", "-c", unix]
        parent = work / ".local/share/tuna"
    invoke(cmd, work, current)
    identity(parent / ("dev-" + COMMIT[:10]) / "bin" / NAME, result)


if __name__ == "__main__":
    require(machine() == PLATFORM, "Expected a native host")
    check_notes()
    with tempfile.TemporaryDirectory() as temp:
        work = Path(temp).resolve()
        staging = work / "tmp files"
        staging.mkdir()
        env = dict(os.environ, HOME=str(work), LOCALAPPDATA=str(work), TEMP=str(staging),
                   TMP=str(staging), TMPDIR=str(staging))
        for key in ("TUNA_INSTALL_DIR", "GH_TOKEN", "GITHUB_TOKEN"):
            env.pop(key, None)
        release_path(work, env)
        if VERSION == "dev":
            candidate(work, env)
        require(not [p for p in staging.iterdir() if p.is_dir() and
                     ((p / "setup").exists() or (p / "incoming").exists() or list(p.glob("*.zip")))],
                "Temporary installation data left behind")
        print(f"Verified {SOURCE} direct install on {PLATFORM}, local transport, pinned digest, CLI and refusals")
