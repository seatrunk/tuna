"""Run the generated commands and agent natively. Only the download is simulated."""

from dataclasses import replace
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import zipfile

sys.dont_write_bytecode = True
from distribution import machine, require
from install import COMMIT, DIST, NAME, PLATFORM, ROOT, TARGET, VERSION, WINDOWS, digest, invoke

sys.path.insert(0, str(ROOT / "packaging"))
import direct
import installer
import signatures as sig

# Reuse the disposable-key and signing fixtures, not a second implementation.
spec = importlib.util.spec_from_file_location("proof_checks", ROOT / "tests/signatures.py")
checks = importlib.util.module_from_spec(spec)
spec.loader.exec_module(checks)

ZIP = DIST / f"tuna-{VERSION}-setup.zip"
AGENT = ROOT / "packaging/direct.py"
if WINDOWS:
    PS = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
    POWERSHELL = [PS, "-NoProfile", "-NonInteractive", "-Command"]


def arguments(build, setup_sha, message_sha):
    return [build.source, setup_sha, build.commit, build.attempt, build.artifact, build.archive, message_sha]


def agent_blocks(args):
    pins = " ".join(args)
    return [f'python3 packaging/direct.py {pins} --dir "$TUNA_INSTALL_DIR"',
            f'python packaging/direct.py {pins} --dir "$env:TUNA_INSTALL_DIR"']


def check_notes():
    build, message, eligible = checks.workflow_manifest()
    setup_sha = digest(ZIP)
    message_sha = hashlib.sha256(message).hexdigest()
    raw = (ROOT / "notes/release-notes.md").read_bytes()
    require(hashlib.sha256(raw).hexdigest() == os.environ["NOTES_SHA"], "Wrong notes")
    prefix = installer.installation_notes(build, setup_sha, message_sha).encode()
    require(raw.startswith(prefix), "Installation notes are stale")
    if VERSION == "dev":
        require(raw == prefix, "Unexpected text in candidate notes")
    received = raw[:len(prefix)].decode("utf-8")
    require("\t" not in received and "\r" not in received, "Escaping changed a Windows path")
    blocks = re.findall(r"^```(?:sh|powershell)\n(.*?)\n```$", received, re.S | re.M)
    require(len(blocks) == 4 and tuple(blocks[:2]) == direct.commands(build, setup_sha, message_sha),
            "Wrong direct commands")
    require(blocks[2:] == agent_blocks(arguments(build, setup_sha, message_sha)), "Wrong agent pin")
    for bad in ("a" * 63, "b" * 64 + "\n", "A" * 64):
        checks.reject(direct.commands, build, bad, message_sha)
        checks.reject(direct.commands, build, setup_sha, bad)
    for source in ("latest", "v2.0.0;echo", "run-0"):
        checks.reject(replace, build, source=source)
    # Never authorize the rehearsal inventory or run the blocks pinned to it.
    return build, ((message, blocks) if eligible else None)


# Windows PowerShell starts gh.exe with Process and reads the binary stream.
# A function or .cmd shim cannot test that path. Use only Windows' built-in
# .NET Framework compiler, and the same local-only program for curl.exe.
WINDOWS_TRANSPORT = r"""
$ErrorActionPreference = 'Stop'
Add-Type -OutputAssembly "$env:TEST_TOOLS\gh.exe" -OutputType ConsoleApplication -TypeDefinition @'
using System;
using System.IO;
using System.Reflection;
public class LocalTransport {
    static string Var(string name) { return Environment.GetEnvironmentVariable(name); }
    public static int Main(string[] args) {
        string exe = Assembly.GetExecutingAssembly().Location;
        if (!String.Equals(Path.GetDirectoryName(exe), Var("TEST_TOOLS"), StringComparison.OrdinalIgnoreCase))
            return 9;
        string tool = Path.GetFileNameWithoutExtension(exe).ToLowerInvariant();
        File.AppendAllText(Var("TEST_LOG"), tool);
        string file = Var("TEST_PAYLOAD");
        if (tool == "gh") {
            if (args.Length != 3 || args[0] != "api" || args[1] != Var("TEST_ENDPOINT")
                || args[2] != "--allow-escape-sequences") return 9;
            using (Stream input = File.OpenRead(file))
            using (Stream output = Console.OpenStandardOutput()) input.CopyTo(output);
        } else {
            if (tool != "curl" || args.Length != 10 ||
                String.Join(" ", args, 0, 7) != "-qfsSL --proto =https --max-time 120 --max-filesize 4194304"
                || args[7] != Var("TEST_ENDPOINT") || args[8] != "-o") return 9;
            File.Copy(file, args[9]);
        }
        return Int32.Parse(Var("TEST_STATUS"));
    }
}
'@
"""

UNIX_TRANSPORT = r"""#!/bin/sh
set -eu
case "$0" in
  gh|*/gh)
    printf gh >> "$TEST_LOG"
    [ "$#" = 3 ] && [ "$*" = "api $TEST_ENDPOINT --allow-escape-sequences" ] || exit 9
    cat "$TEST_PAYLOAD" ;;
  curl|*/curl)
    printf curl >> "$TEST_LOG"
    [ "$#" = 10 ] && [ "$1 $2 $3 $4 $5 $6 $7" = "-qfsSL --proto =https --max-time 120 --max-filesize 4194304" ] &&
      [ "$8" = "$TEST_ENDPOINT" ] && [ "$9" = "-o" ] || exit 9
    cp "$TEST_PAYLOAD" "${10}" ;;
  *) exit 9 ;;
esac
exit "$TEST_STATUS"
"""


def local_environment(work, proof):
    staging = work / "tmp files"
    staging.mkdir()
    tools = work / "local tools"
    tools.mkdir()
    env = dict(os.environ, HOME=str(work), LOCALAPPDATA=str(work), TEMP=str(staging),
               TMP=str(staging), TMPDIR=str(staging), TUNA_PROOF=str(proof),
               TEST_TOOLS=str(tools), TEST_LOG=str(work / "downloads"), TEST_STATUS="0")
    for key in ("TUNA_INSTALL_DIR", "GH_TOKEN", "GITHUB_TOKEN", "PYTHONPATH"):
        env.pop(key, None)
    if WINDOWS:
        invoke([*POWERSHELL, WINDOWS_TRANSPORT], work, env)
        shutil.copyfile(tools / "gh.exe", tools / "curl.exe")
        # Guarantee multiple matches even with just one OpenSSL and no GitHub CLI.
        # Copies outside TEST_TOOLS always fail, without contacting the network.
        decoys = work / "other tools"
        decoys.mkdir()
        for name in ("openssl.exe", "gh.exe"):
            shutil.copyfile(tools / "gh.exe", decoys / name)
        env["PATH"] += os.pathsep + str(decoys)
    else:
        for name in ("gh", "curl"):
            tool = tools / name
            tool.write_text(UNIX_TRANSPORT, encoding="ascii")
            tool.chmod(0o700)
    env["PATH"] = str(tools) + os.pathsep + env["PATH"]
    for name in ("gh", "curl"):
        path = tools / (name + ".exe" if WINDOWS else name)
        require(Path(shutil.which(path.name, path=env["PATH"])).samefile(path), "Expected local transport")
    return env


def without_verifier(work, env):
    if WINDOWS:
        return os.pathsep.join([env["TEST_TOOLS"], str(PS.parent)])
    # Keep every tool used before the OpenSSL probe. Do not mask an unrelated failure.
    folder = work / "no verifier"
    folder.mkdir(exist_ok=True)
    for name in ("mktemp", "head", "wc", "rm", "sha256sum", "shasum", "perl"):
        executable = shutil.which(name)
        if executable and not (folder / name).exists():
            (folder / name).symlink_to(executable)
    return os.pathsep.join([env["TEST_TOOLS"], str(folder)])


def dist_for(work, version):
    if version == VERSION:
        return DIST
    # Rehearse the other channel's transport/layout only. Do not manufacture
    # a release identity for the program or change any bytes in the installer.
    folder = work / version
    folder.mkdir()
    for path in DIST.iterdir():
        name = path.name.replace(f"tuna-{VERSION}-", f"tuna-{version}-", 1)
        if path == ZIP:
            with zipfile.ZipFile(path) as src, zipfile.ZipFile(folder / name, "x", zipfile.ZIP_DEFLATED) as out:
                for member in src.namelist():
                    out.writestr(member.replace(f"tuna-{VERSION}/", f"tuna-{version}/", 1), src.read(member))
        else:
            shutil.copyfile(path, folder / name)
    return folder


def actions_zip(folder, path, corrupt_setup=False):
    with zipfile.ZipFile(path, "x", zipfile.ZIP_DEFLATED) as archive:
        for item in sorted(folder.iterdir()):
            data = item.read_bytes()
            if corrupt_setup and item.name == "tuna-dev-setup.zip":
                data += b"extra"
            archive.writestr(item.name, data)
    return digest(path)


def check_binary(binary, output=None):
    original = DIST / f"tuna-{VERSION}-{TARGET}{'.exe' if WINDOWS else ''}"
    require(digest(binary) == digest(original) and os.access(binary, os.X_OK), "Wrong installed executable")
    if not WINDOWS:
        require(stat.S_IMODE(binary.stat().st_mode) == 0o755, "Wrong executable mode")
    raw = subprocess.check_output([binary, "version"], timeout=30)
    expected = {"commit": COMMIT, "platform": PLATFORM, "version": VERSION}
    require(json.loads(raw) == {"ok": True, "command": "version", "data": expected, "errors": []},
            f"Wrong installed identity: {raw!r}")
    if output is not None:
        require(output == raw, "Agent must print only the installed executable's version JSON")


def snapshot(binary):
    if not binary.exists():
        return None
    info = binary.stat()
    return digest(binary), info.st_ino, info.st_mode, info.st_mtime_ns


def command(copy, build, setup_sha, message_sha, destination, agent, production, published=None):
    args = arguments(build, setup_sha, message_sha)
    if agent:
        if published is not None:
            require(agent_blocks(args) == published[2:], "Agent arguments differ from received notes")
        return [sys.executable, "-B", AGENT if production else copy / "direct.py", *args, "--dir", destination]
    blocks = published[:2] if published is not None else direct.commands(build, setup_sha, message_sha)
    if not production:
        # Import the two copied modules in their own interpreter; never patch
        # the production module or add a runtime pin override to the installer.
        render = """import direct, signatures, sys, json
source, setup, commit, attempt, artifact, archive, message = sys.argv[1:]
build = signatures.Identity(source, commit, attempt, artifact, archive)
print(json.dumps(direct.commands(build, setup, message)))
"""
        raw = subprocess.check_output([sys.executable, "-B", "-c", render, *args], cwd=copy, timeout=30)
        disposable = json.loads(raw)
        pin = digest(copy / "test.der")
        require(all(block.count(sig.PIN) == 1 for block in blocks) and
                disposable == [block.replace(sig.PIN, pin) for block in blocks], "Unexpected test command changes")
        blocks = disposable
    return [*POWERSHELL, blocks[1]] if WINDOWS else ["/bin/sh", "-c", blocks[0]]


def exercise(work, copy, proof, env, build, folder, payload, notes=None):
    setup = folder / f"tuna-{build.version}-setup.zip"
    candidate = build.channel == "candidate"
    tool = "gh" if candidate else "curl"
    endpoint = (f"repos/seatrunk/tuna/actions/artifacts/{build.artifact}/zip" if candidate else
                f"https://github.com/seatrunk/tuna/releases/download/{build.version}/{setup.name}")
    destination = work / f"{build.channel} [1] & local"
    current = dict(env, TEST_PAYLOAD=str(payload), TEST_ENDPOINT=endpoint)
    message = proof / sig.MESSAGE
    signature = proof / sig.SIGNATURE
    log = Path(env["TEST_LOG"])
    exported, blocks = notes if notes is not None else (None, None)

    def approve(identity):
        if exported is not None and identity == build:
            message.write_bytes(exported)
        else:
            # Only negative cases, rehearsals and the simulated opposite channel.
            message.write_bytes(sig.manifest(folder, identity))
        checks.sign(copy, proof, identity.context)
        return digest(message)

    message_sha = approve(build)
    setup_sha = digest(setup)

    def run(error=None, *, download=False, agent=False, production=False, identity=build,
            pin=setup_sha, approved=message_sha, dest=destination, default=False, **changes):
        published = blocks if (identity, pin, approved) == (build, setup_sha, message_sha) else None
        launch = command(copy, identity, pin, approved, dest, agent, production, published)
        local = dict(current, **changes)
        if not default and not agent:
            local["TUNA_INSTALL_DIR"] = str(dest)
        binary = (dest if dest.is_absolute() else work / dest) / NAME
        before = snapshot(binary)
        log.unlink(missing_ok=True)
        result = subprocess.run(launch, cwd=work, env=local, stdin=subprocess.DEVNULL,
                                capture_output=True, timeout=60)
        trace = log.read_text(encoding="ascii") if log.exists() else ""
        details = f"{identity.source} agent={agent} downloads={trace!r}: {result.stdout!r} {result.stderr!r}"
        require(trace == (tool if download else ""), f"Unexpected download: {details}")
        if error is None:
            require(result.returncode == 0, f"Installation failed: {details}")
            check_binary(binary, result.stdout if agent else None)
        else:
            require(result.returncode != 0 and error in result.stderr, f"Expected refusal {error!r}: {details}")
            if agent:
                require(not result.stdout, "Failed agent printed a success response")
        if error is not None or before is not None:
            require(before == snapshot(binary), f"Previous executable changed: {details}")
        require(not any(p.is_dir() and (p / sig.MESSAGE).exists() for p in Path(env["TEMP"]).iterdir()),
                "Detached proof left in staging")

    # A perfectly valid test signature must never authorize the published blocks or agent.
    for agent in (False, True):
        run(b"SHA-256 mismatch", production=True, agent=agent)
    require(not destination.exists(), "Production accepted a test key")
    failure = b"download failed" if candidate or WINDOWS else b""
    run(failure, download=True, TEST_STATUS="23")
    run(b"Wrong setup record", pin="0" * 64, agent=True)
    require(not destination.exists(), "Invalid download or pin created an installation")

    # First exercise the shell with a fresh target and then with a working
    # installation. Check the actual binary, inode, mode and timestamp on repeats.
    run(download=True)
    run(download=True)
    if build.version == VERSION:
        side = work / "agent path [2] & more"
        run(b"absolute installation directory", agent=True, dest=Path("relative"))
        run(download=True, agent=True, dest=side)
        run(download=True, agent=True, dest=side)
        normal = work / ("Programs/Tuna" if WINDOWS else ".local")
        if candidate:
            if not WINDOWS:
                normal /= "share/tuna"
            normal /= "dev-" + COMMIT[:10]
        run(download=True, default=True, dest=normal / "bin")
    else:
        # A dev executable transported under a release URL (or vice versa)
        # is NOT an agent success, even with a valid test signature.
        run(b"Unexpected Tuna identity", download=True, agent=True)

    # Every proof/identity rejection must happen before any transport runs.
    valid = signature.read_bytes()
    signature.unlink()
    run(b"GetAttributes" if WINDOWS else b"Missing or unsafe tuna-v2.sig")
    signature.write_bytes(bytes([valid[0] ^ 1]) + valid[1:])
    for agent in (False, True):
        run(b"Invalid signature", agent=agent)
    signature.write_bytes(valid)
    original = message.read_bytes()
    message.write_bytes(original + b"\n")
    run(b"SHA-256 mismatch")
    run(b"Invalid signature", approved=digest(message), agent=True)
    message.write_bytes(original)
    run(b"openssl.exe" if WINDOWS else b"OpenSSL 3.5", PATH=without_verifier(work, env))
    if WINDOWS:
        # A broken first verifier must not be skipped in favor of a later one.
        run(b"OpenSSL 3.5+ required", PATH=str(work / "other tools") + os.pathsep + env["PATH"])
    run(b"TUNA_PROOF", TUNA_PROOF="relative")
    run(b"Wrong setup record", pin="0" * 64, agent=True)
    different = ("a" if COMMIT[0] != "a" else "b") + COMMIT[1:]
    wrong_commit = replace(build, commit=different)
    run(b"Wrong manifest identity", identity=wrong_commit, agent=True)
    if candidate:
        run(b"Wrong manifest identity", identity=replace(build, source=build.source + "0"))
        run(b"Wrong manifest identity", identity=replace(build, attempt=build.attempt + "0"))
        run(b"Wrong manifest identity", identity=replace(build, artifact=build.artifact + "0"))
        run(b"Wrong manifest identity", identity=replace(build, archive="0" * 64))
        other = sig.Identity("v2.0.0", COMMIT, "-", "-", "-")
    else:
        wrong_tag = "v9.9.9" if build.source != "v9.9.9" else "v9.9.8"
        run(b"Wrong manifest identity", identity=replace(build, source=wrong_tag))
        other = sig.Identity("run-1", COMMIT, "1", "1", "a" * 64)
    run(b"Invalid signature", identity=other)

    if build.version == VERSION:
        # Also check the agent's independent post-install commit comparison.
        run(b"Unexpected Tuna identity", identity=wrong_commit, approved=approve(wrong_commit),
            download=True, agent=True)
        approve(build)

    # Fail even if the transport delivered every byte before reporting an error.
    # Appending bytes keeps a readable ZIP: rejection must come from the digest.
    changed = work / f"changed-{tool}.zip"
    changed.write_bytes(payload.read_bytes() + b"extra")
    for agent in (False, True):
        run(failure, agent=agent, download=True, TEST_STATUS="23")
        run(b"SHA-256 mismatch", agent=agent, download=True, TEST_PAYLOAD=str(changed))
    if candidate:
        # A correctly authenticated wrapper can still contain the wrong setup.
        # Sign the new outer hash but retain the original approved setup record.
        bad = work / "wrong setup.zip"
        outer = replace(build, archive=actions_zip(folder, bad, corrupt_setup=True))
        approved = approve(outer)
        run(b"SHA-256 mismatch", identity=outer, approved=approved, download=True, TEST_PAYLOAD=str(bad))
        approve(build)

    check_binary(destination / NAME)
    (destination / NAME).write_bytes(b"existing installation")
    run(b"Keeping existing", download=True)
    print(f"Checked {build.channel} local transport, proof, identity, ZIP digests and preservation on {PLATFORM}")


def main():
    require(machine() == PLATFORM, "Expected a native host")
    build, notes = check_notes()
    with tempfile.TemporaryDirectory() as temp:
        work = Path(temp).resolve()
        proof = work / "detached proof"
        proof.mkdir()
        copy = work / "trusted copy"
        copy.mkdir()
        checks.fixture(copy, proof)
        shutil.copyfile(AGENT, copy / "direct.py")
        env = local_environment(work, proof)

        # Keep the received identity and transport bytes together. Only the
        # opposite channel needs a synthetic layout and transport identity.
        payload = checks.original_archive() if VERSION == "dev" else ZIP
        exercise(work, copy, proof, env, build, DIST, payload, notes)
        if VERSION == "dev":
            release = sig.Identity("v2.0.0", COMMIT, "-", "-", "-")
            folder = dist_for(work, release.version)
            exercise(work, copy, proof, env, release, folder, folder / f"tuna-{release.version}-setup.zip")
        else:
            folder = dist_for(work, "dev")
            payload = work / "actions.zip"
            candidate = checks.candidate_identity(os.environ, actions_zip(folder, payload))
            exercise(work, copy, proof, env, candidate, folder, payload)
        require(not [p for p in Path(env["TEMP"]).iterdir() if p.is_dir() and
                     ((p / "setup").exists() or (p / "incoming").exists() or list(p.glob("*.zip")))],
                "Temporary installation data left behind")
        print(f"Verified {build.source} direct install on {PLATFORM}, local transport, disposable ML-DSA-87, "
              "native CLI, agent JSON and refusals")


if __name__ == "__main__":
    main()
