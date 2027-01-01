"""Prepare or verify a detached Tuna v2 manifest. No signing key is needed here."""

import argparse
from dataclasses import dataclass
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import tempfile
import zipfile


PIN = "2e44cbafdafe7eff9acb1df596c5f5aa63882bf1636eb004b81bd7493ef7ed64"
PUBLIC = "tuna-mldsa87.pub.pem"
MESSAGE = "tuna-v2.txt"
SIGNATURE = "tuna-v2.sig"
SIGNATURE_SIZE = 4627
MAX_DIST = 32 * 1024 * 1024


@dataclass(frozen=True)
class Identity:
    source: str
    commit: str
    attempt: str
    artifact: str
    archive: str

    def __post_init__(self):
        if not all(isinstance(s, str) for s in
                   (self.source, self.commit, self.attempt, self.artifact, self.archive)):
            raise ValueError("Identity fields must be strings")
        if not re.fullmatch(r"[a-f0-9]{40}", self.commit):
            raise ValueError("Expected the full lowercase commit")
        if re.fullmatch(r"run-[1-9][0-9]*", self.source):
            if not all(re.fullmatch(r"[1-9][0-9]*", s) for s in (self.attempt, self.artifact)):
                raise ValueError("Expected a positive run attempt and artifact ID")
            if not re.fullmatch(r"[a-f0-9]{64}", self.archive):
                raise ValueError("Expected the lowercase Actions ZIP SHA-256")
        elif re.fullmatch(r"v(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", self.source):
            if (self.attempt, self.artifact, self.archive) != ("-", "-", "-"):
                raise ValueError("A release cannot specify an Actions artifact")
        else:
            raise ValueError("Expected run-ID or vX.Y.Z")

    @property
    def version(self):
        return "dev" if self.source.startswith("run-") else self.source

    @property
    def channel(self):
        return "candidate" if self.version == "dev" else "release"

    @property
    def context(self):
        return f"seatrunk/tuna/{self.channel}/v2"

    @property
    def header(self):
        ref = "refs/heads/development" if self.version == "dev" else "refs/tags/" + self.source
        return (
            "tuna-manifest-v2\n"
            "repository=seatrunk/tuna\n"
            f"channel={self.channel}\n"
            f"ref={ref}\n"
            f"commit={self.commit}\n"
            f"version={self.version}\n"
            f"source={self.source}\n"
            f"attempt={self.attempt}\n"
            f"artifact={self.artifact}\n"
            f"archive-sha256={self.archive}\n"
            "algorithm=ML-DSA-87\n"
        ).encode("ascii")


def _names(version):
    targets = ("darwin-universal", "linux-amd64", "linux-arm64", "windows-amd64.exe",
               "windows-arm64.exe", "setup.zip")
    return sorted(["LICENSE.md", "PROVENANCE.json", "SBOM.spdx.json", "SHA256SUMS",
                   "THIRD_PARTY_NOTICES.md", "compiler-rt-21.1.2.LICENSE", "musl-1.2.5.COPYRIGHT",
                   *(f"tuna-{version}-{target}" for target in targets)])


def _read(path, limit):
    if not stat.S_ISREG(path.lstat().st_mode):
        raise ValueError(f"Expected a regular file: {path.name}")
    with path.open("rb") as stream:
        data = stream.read(limit + 1)
    if len(data) > limit:
        raise ValueError(f"File too large: {path.name}")
    return data


def _sha(data):
    return hashlib.sha256(data).hexdigest()


def _distribution(dist, identity):
    names = _names(identity.version)
    if stat.S_ISDIR(dist.lstat().st_mode):
        if sorted(p.name for p in dist.iterdir()) != names:
            raise ValueError("Unexpected distribution file set")
        files = {}
        remaining = MAX_DIST
        for name in names:
            files[name] = _read(dist / name, remaining)
            remaining -= len(files[name])
        return files

    # Authenticate the raw download before parsing it. Never extract any member.
    if identity.channel != "candidate":
        raise ValueError("A release requires a directory of assets")
    raw = _read(dist, MAX_DIST)
    if _sha(raw) != identity.archive:
        raise ValueError("Actions ZIP SHA-256 mismatch")
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        entries = archive.infolist()
        if sorted(e.orig_filename for e in entries) != names:
            raise ValueError("Unexpected Actions ZIP file set")
        if sum(e.file_size for e in entries) > MAX_DIST:
            raise ValueError("Uncompressed distribution too large")
        for entry in entries:
            kind = stat.S_IFMT(entry.external_attr >> 16)
            if (kind not in (0, stat.S_IFREG) or entry.external_attr & 0x10 or entry.flag_bits & 1
                    or entry.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)):
                raise ValueError("Expected regular, unencrypted Actions ZIP members")
        return {e.filename: archive.read(e) for e in entries}


def _lines(files):
    return b"".join(f"{_sha(files[name])}  {name}\n".encode("ascii") for name in sorted(files))


def manifest(dist: Path, identity: Identity) -> bytes:
    """Render the unsigned build output, including the checksum file itself."""
    return identity.header + _lines(_distribution(dist, identity))


def _check_records(files, identity):
    # For offline use also check consistency with the builder's original records.
    if files["SHA256SUMS"] != _lines({k: v for k, v in files.items() if k != "SHA256SUMS"}):
        raise ValueError("SHA256SUMS mismatch")
    record = json.loads(files["PROVENANCE.json"])
    if (not isinstance(record, dict) or record.get("repository") != "https://github.com/seatrunk/tuna"
            or record.get("version") != identity.version or record.get("revision") != identity.commit):
        raise ValueError("Distribution provenance mismatch")


def _authenticate(proof, identity):
    if not stat.S_ISDIR(proof.lstat().st_mode):
        raise ValueError("Expected a proof directory")
    executable = shutil.which("openssl.exe" if os.name == "nt" else "openssl")
    if not executable:
        raise ValueError("OpenSSL 3.5 or later is required")
    openssl = Path(executable).absolute()
    with tempfile.TemporaryDirectory(prefix="tuna-proof-") as folder:
        work = Path(folder)
        for name, limit in ((PUBLIC, 16384), (MESSAGE, 16384), (SIGNATURE, SIGNATURE_SIZE)):
            (work / name).write_bytes(_read(proof / name, limit))
        if (work / SIGNATURE).stat().st_size != SIGNATURE_SIZE:
            raise ValueError("Incorrect ML-DSA-87 signature size")
        message = (work / MESSAGE).read_bytes()
        if not message.startswith(identity.header):
            raise ValueError("Manifest identity mismatch")

        def run(*args):
            return subprocess.check_output([openssl, *args], cwd=work, stdin=subprocess.DEVNULL, timeout=30)

        version = re.match(rb"OpenSSL ([0-9]+)\.([0-9]+)\.", run("version"))
        if not version or tuple(map(int, version.groups())) < (3, 5):
            raise ValueError("OpenSSL 3.5 or later is required")
        run("pkey", "-pubin", "-in", PUBLIC, "-pubout", "-outform", "DER", "-out", "spki.der")
        if _sha((work / "spki.der").read_bytes()) != PIN:
            raise ValueError("Untrusted public key")
        run("pkeyutl", "-verify", "-rawin", "-pubin", "-keyform", "DER", "-inkey", "spki.der",
            "-pkeyopt", "context-string:" + identity.context, "-in", MESSAGE, "-sigfile", SIGNATURE)
        return message


def verify(dist: Path, identity: Identity, proof: Path) -> None:
    """Authenticate first, then compare every byte of the reconstructed manifest."""
    signed = _authenticate(proof, identity)
    files = _distribution(dist, identity)
    if signed != identity.header + _lines(files):
        raise ValueError("Signed manifest does not match the distribution")
    _check_records(files, identity)


def _prepare(dist, identity, proof):
    destination = proof.resolve()
    if dist.resolve() in (destination, *destination.parents):
        raise ValueError("Keep the proof outside the distribution")
    files = _distribution(dist, identity)
    _check_records(files, identity)
    proof.mkdir(mode=0o700, exist_ok=True)
    if not stat.S_ISDIR(proof.lstat().st_mode):
        raise ValueError("Expected a proof directory")
    with (proof / MESSAGE).open("xb") as stream:
        stream.write(identity.header + _lines(files))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("prepare", "verify"))
    parser.add_argument("dist", type=Path, help="directory of 13 files or original candidate Actions ZIP")
    parser.add_argument("proof", type=Path, help="separate directory for detached proof files")
    for field in ("source", "commit", "attempt", "artifact", "archive"):
        parser.add_argument(field)
    args = parser.parse_args()
    try:
        identity = Identity(args.source, args.commit, args.attempt, args.artifact, args.archive)
        if args.command == "verify":
            verify(args.dist, identity, args.proof)
            print("ML-DSA-87 manifest verified")
        else:
            _prepare(args.dist, identity, args.proof)
            print("Prepared unsigned tuna-v2.txt; compare with the build before signing")
    except (ValueError, OSError, subprocess.SubprocessError, zipfile.BadZipFile) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    main()
