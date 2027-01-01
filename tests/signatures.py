"""Check the workflow manifest and exercise both trust boundaries with a disposable key."""

from dataclasses import astuple, replace
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile

sys.dont_write_bytecode = True
from distribution import machine, require


ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / "dist"
PACKAGING = ROOT / "packaging"
SCRIPT = PACKAGING / "signatures.py"
sys.path.insert(0, str(PACKAGING))
import installer
import signatures as sig


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def reject(function, *args, **kwargs):
    try:
        function(*args, **kwargs)
    except ValueError:
        return
    raise AssertionError(f"Unexpected acceptance by {function.__name__}")


def candidate_identity(env, archive):
    # A rerun of install can reuse a successful assembly from an earlier attempt.
    attempt, current = env["ASSEMBLY_ATTEMPT"], env["GITHUB_RUN_ATTEMPT"]
    if not all(re.fullmatch(r"[1-9][0-9]*", value) for value in (attempt, current)) or int(attempt) > int(current):
        raise ValueError("Invalid assembly or run attempt")
    return sig.Identity("run-" + env["GITHUB_RUN_ID"], env["GITHUB_SHA"], attempt, env["ARTIFACT_ID"], archive)


def check_identity():
    commit = "a" * 40
    candidate = sig.Identity("run-42", commit, "3", "17", "b" * 64)
    rerun = dict(GITHUB_RUN_ID="42", GITHUB_SHA=commit, ARTIFACT_ID="17",
                 ASSEMBLY_ATTEMPT="1", GITHUB_RUN_ATTEMPT="2")
    require(candidate_identity(rerun, candidate.archive) == replace(candidate, attempt="1"),
            "Install rerun changed the assembly identity")
    reject(candidate_identity, dict(rerun, ASSEMBLY_ATTEMPT="3"), candidate.archive)
    for field in ("ASSEMBLY_ATTEMPT", "GITHUB_RUN_ATTEMPT"):
        for bad in ("", "0", "01", "+1", "1\n", "\u0661"):
            reject(candidate_identity, dict(rerun, **{field: bad}), candidate.archive)
    release = sig.Identity("v2.0.0", commit, "-", "-", "-")
    for identity, channel, version, ref in (
        (candidate, "candidate", "dev", "refs/heads/development"),
        (release, "release", "v2.0.0", "refs/tags/v2.0.0"),
    ):
        expected = ("tuna-manifest-v2\nrepository=seatrunk/tuna\n"
                    f"channel={channel}\nref={ref}\ncommit={commit}\nversion={version}\n"
                    f"source={identity.source}\nattempt={identity.attempt}\nartifact={identity.artifact}\n"
                    f"archive-sha256={identity.archive}\nalgorithm=ML-DSA-87\n")
        require(identity.header == expected.encode("ascii"), "Noncanonical header")
        require(identity.context == f"seatrunk/tuna/{channel}/v2", "Incorrect signing context")
        reject(replace, identity, commit="A" * 40)
        reject(replace, identity, commit=commit + "\n")
        reject(replace, identity, commit=commit[:-1])
    for name in ("run-0", "run-042", "run-1\n", "run-\u0661", "run-+1", "v2.0.0"):
        reject(replace, candidate, source=name)
    for name in ("latest", "run-1", "v02.0.0", "v2.0.0-beta", "v2.0.0\n", "v2.0.0;echo"):
        reject(replace, release, source=name)
    for field in ("attempt", "artifact"):
        for bad in (1, "0", "01", "-1", "1\n", "-", "\u0661"):
            reject(replace, candidate, **{field: bad})
        reject(replace, release, **{field: "1"})
    for bad in ("-", "B" * 64, "b" * 63, "b" * 64 + "\n"):
        reject(replace, candidate, archive=bad)
    reject(replace, release, archive="b" * 64)


def workflow_manifest():
    version, commit = os.environ["TUNA_VERSION"], os.environ["GITHUB_SHA"]
    if version == "dev":
        identity = candidate_identity(os.environ, os.environ["ARCHIVE_SHA"])
    else:
        identity = sig.Identity(version, commit, "-", "-", "-")
    lines = sorted(DIST.iterdir(), key=lambda p: p.name)
    body = "".join(f"{sha(p)}  {p.name}\n" for p in lines).encode("ascii")
    require(len(lines) == 13 and sig.manifest(DIST, identity) == identity.header + body,
            "Manifest cannot be reproduced")
    ref = "refs/heads/development" if version == "dev" else "refs/tags/" + version
    require(installer.workflow_manifest(DIST, identity, "seatrunk/tuna", ref) ==
            (sig.MESSAGE, identity.header + body), "Unexpected upstream manifest")
    for repo, other in (("fork/tuna", ref), ("seatrunk/tuna", "refs/heads/Development"),
                        ("seatrunk/tuna", "refs/tags/development")):
        name, data = installer.workflow_manifest(DIST, identity, repo, other)
        require(name == "tuna-rehearsal.txt" and data.startswith(b"tuna-rehearsal-v2\nchannel=rehearsal\n")
                and data.endswith(body), "Rehearsal received an installable manifest")

    repo, actual = os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_REF"]
    name, message = installer.workflow_manifest(DIST, identity, repo, actual)
    eligible = repo == "seatrunk/tuna" and actual == ref
    require(name == (sig.MESSAGE if eligible else "tuna-rehearsal.txt"), "Wrong workflow channel")
    notes = ROOT / "notes"
    require({p.name for p in notes.iterdir()} == {"release-notes.md", name}, "Unexpected notes files")
    exported = (notes / name).read_bytes()
    require(exported == message, "Unexpected workflow manifest")
    return identity, exported, eligible


def original_archive():
    # The action may nest the download. Neither its basename nor its extension
    # identifies it: pin the only file to the digest from the assembly attempt.
    paths = [p for p in (ROOT / "original-archive").rglob("*") if not p.is_dir()]
    require(len(paths) == 1 and paths[0].is_file() and not paths[0].is_symlink(),
            "Expected one original Actions archive")
    path = paths[0]
    require(sha(path) == os.environ["ARCHIVE_SHA"], "Original Actions ZIP SHA-256 mismatch")
    return path


def check_members(path):
    files = sorted(DIST.iterdir(), key=lambda p: p.name)
    with zipfile.ZipFile(path) as archive:
        entries = sorted(archive.infolist(), key=lambda e: e.orig_filename)
        require(len(files) == 13 and [e.orig_filename for e in entries] == [p.name for p in files],
                "Original Actions ZIP file set differs from dist")
        for entry, member in zip(entries, files):
            require(entry.file_size == member.stat().st_size and archive.read(entry) == member.read_bytes(),
                    f"Original Actions ZIP differs from dist: {member.name}")


def cli(script, command, dist, proof, identity, failure=None, env=None):
    result = subprocess.run([sys.executable, "-I", script, command, dist, proof, *astuple(identity)],
                            cwd=script.parent, env=env, capture_output=True, timeout=60)
    if failure is None:
        require(result.returncode == 0, f"{command} failed: {result.stderr!r}")
    else:
        require(result.returncode != 0 and failure in result.stderr, f"Expected {failure!r}: {result.stderr!r}")


def openssl(work, *args):
    return subprocess.check_output(["openssl", *args], cwd=work, stdin=subprocess.DEVNULL, timeout=30)


def fixture(work, proof):
    openssl(work, "pkey", "-pubin", "-in", PACKAGING / sig.PUBLIC, "-pubout", "-outform", "DER", "-out", "ref.der")
    require(sha(work / "ref.der") == sig.PIN, "Reference SPKI does not match the production pin")

    openssl(work, "genpkey", "-algorithm", "ML-DSA-87", "-out", "disposable.pem")
    openssl(work, "pkey", "-in", "disposable.pem", "-pubout", "-out", proof / sig.PUBLIC)
    openssl(work, "pkey", "-pubin", "-in", proof / sig.PUBLIC, "-pubout", "-outform", "DER", "-out", "test.der")
    pin = sha(work / "test.der")
    source = SCRIPT.read_bytes()
    original = sig.PIN.encode("ascii")
    require(source.count(original) == 1 and pin != sig.PIN, "Unexpected pin replacement")
    script = work / "signatures.py"
    script.write_bytes(source.replace(original, pin.encode("ascii")))
    return script


def sign(work, proof, context):
    openssl(work, "pkeyutl", "-sign", "-rawin", "-inkey", "disposable.pem",
            "-pkeyopt", "context-string:" + context, "-in", proof / sig.MESSAGE, "-out", proof / sig.SIGNATURE)
    require((proof / sig.SIGNATURE).stat().st_size == 4627, "Wrong signature size")


def check_proof(work, script, proof, identity):
    def verify(expected=None, **changes):
        cli(script, "verify", DIST, proof, replace(identity, **changes), expected)

    sign(work, proof, identity.context)
    verify()
    # The unmodified production verifier must reject this otherwise valid proof.
    cli(SCRIPT, "verify", DIST, proof, identity, b"Untrusted public key")
    cli(script, "verify", DIST, proof, identity, b"OpenSSL 3.5", env=dict(os.environ, PATH=""))
    wrong_commit = ("a" if identity.commit[0] != "a" else "b") + identity.commit[1:]
    verify(b"identity mismatch", commit=wrong_commit)
    if identity.channel == "candidate":
        verify(b"identity mismatch", source=identity.source + "0")
        verify(b"identity mismatch", attempt=identity.attempt + "0")
        verify(b"identity mismatch", artifact=identity.artifact + "0")
        verify(b"identity mismatch", archive="f" * 64 if identity.archive != "f" * 64 else "e" * 64)
        verify(b"identity mismatch", source="v2.0.0", attempt="-", artifact="-", archive="-")
        other = "release"
    else:
        verify(b"identity mismatch", source="v9.9.9" if identity.source != "v9.9.9" else "v9.9.8")
        verify(b"identity mismatch", source="run-1", attempt="1", artifact="1", archive="a" * 64)
        other = "candidate"

    for name in (sig.PUBLIC, sig.MESSAGE, sig.SIGNATURE):
        path = proof / name
        data = path.read_bytes()
        path.unlink()
        verify(name.encode("ascii"))
        path.write_bytes(data)
    signature = proof / sig.SIGNATURE
    valid = signature.read_bytes()
    signature.write_bytes(valid[:-1])
    verify(b"signature size")
    signature.write_bytes(bytes([valid[0] ^ 1]) + valid[1:])
    verify(b"pkeyutl")
    signature.write_bytes(valid)
    message = proof / sig.MESSAGE
    original = message.read_bytes()
    message.write_bytes(original + b"\n")
    verify(b"pkeyutl")
    # Even a valid signature cannot authorize an extra line or the wrong context.
    sign(work, proof, identity.context)
    verify(b"does not match")
    message.write_bytes(original)
    sign(work, proof, f"seatrunk/tuna/{other}/v2")
    verify(b"pkeyutl")
    signature.write_bytes(valid)


def check_contents(work, script, proof, identity):
    dist = work / "altered"
    shutil.copytree(DIST, dist)
    extra = dist / "extra"
    extra.write_bytes(b"")
    reject(sig.manifest, dist, identity)
    extra.unlink()
    setup = dist / f"tuna-{identity.version}-setup.zip"
    setup.unlink()
    reject(sig.manifest, dist, identity)
    setup.write_bytes(b"substitute")
    cli(SCRIPT, "prepare", dist, work / "bad sums", identity, b"SHA256SUMS mismatch")
    cli(script, "verify", dist, proof, identity, b"does not match")
    sums = dist / "SHA256SUMS"
    sums.write_bytes(sums.read_bytes().replace(sha(DIST / setup.name).encode(), sha(setup).encode()))
    cli(script, "verify", dist, proof, identity, b"does not match")
    wrong = replace(identity, commit="0" * 40 if identity.commit != "0" * 40 else "1" * 40)
    cli(SCRIPT, "prepare", DIST, work / "different", wrong, b"provenance mismatch")


def check_archive(work, script, proof, identity, path):
    prepared = work / "prepared from ZIP"
    cli(SCRIPT, "prepare", path, prepared, identity)
    require((prepared / sig.MESSAGE).read_bytes() == (proof / sig.MESSAGE).read_bytes(),
            "Original Actions ZIP and signed manifest differ")
    cli(script, "verify", path, proof, identity)
    cli(SCRIPT, "verify", path, proof, identity, b"Untrusted public key")

    changed = work / "changed.zip"
    shutil.copyfile(path, changed)
    with zipfile.ZipFile(changed, "a") as archive:
        archive.writestr("../outside", b"unexpected")
    cli(script, "verify", changed, proof, identity, b"ZIP SHA-256 mismatch")
    cli(SCRIPT, "prepare", changed, work / "unexpected", replace(identity, archive=sha(changed)), b"ZIP file set")
    require(not (work.parent / "outside").exists(), "Unexpected ZIP extraction")


def main():
    platform = os.environ["PLATFORM"]
    require(machine() == platform, "Expected a native host")
    check_identity()
    identity, exported, eligible = workflow_manifest()
    archive = original_archive()
    check_members(archive)
    # Rehearsals exercise the real verifier with a local disposable fixture,
    # never by treating the exported rehearsal inventory as an official proof.
    message = exported if eligible else sig.manifest(DIST, identity)
    with tempfile.TemporaryDirectory() as temp:
        work = Path(temp).resolve() / "signature checks"
        work.mkdir()
        prepared = work / "prepared from dist"
        cli(SCRIPT, "prepare", DIST, prepared, identity)
        require((prepared / sig.MESSAGE).read_bytes() == message, "Offline and workflow manifests differ")
        proof = work / "detached proof"
        proof.mkdir()
        (proof / sig.MESSAGE).write_bytes(message)
        script = fixture(work, proof)
        check_proof(work, script, proof, identity)
        check_contents(work, script, proof, identity)
        if identity.channel == "candidate":
            check_archive(work, script, proof, identity, archive)
        print(f"Verified original Actions ZIP id={os.environ['ARTIFACT_ID']} "
              f"sha256={os.environ['ARCHIVE_SHA']} platform={platform}")
        version = openssl(work, "version").decode("ascii").strip()
        print(f"ML-DSA-87 manifest verified on {platform} with {version} (disposable key only)")


if __name__ == "__main__":
    main()
