"""Build two clean copies per target, then assemble verified release assets."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

import installer


ROOT = Path(__file__).resolve().parents[1]
TARGETS = ("darwin-universal", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64")
SOURCE = "https://github.com/seatrunk/tuna"
VERSION = os.environ["TUNA_VERSION"]
COMMIT = os.environ["GITHUB_SHA"]
EPOCH = int(os.environ["SOURCE_DATE_EPOCH"])
MUSL = "1.2.5"
COMPILER_RT = "21.1.2"
YYJSON = "0.13.0"
YYJSON_COMMIT = "6447536015f3d600f3d65323b10976103b337ca7"
NOTICES = {
    # musl.libc.org/releases/musl-1.2.5.tar.gz, musl-1.2.5/COPYRIGHT
    "musl-1.2.5.COPYRIGHT": "f9bc4423732350eb0b3f7ed7e91d530298476f8fec0c6c427a1c04ade22655af",
    # llvm/llvm-project, llvmorg-21.1.2, compiler-rt/LICENSE.TXT
    "compiler-rt-21.1.2.LICENSE": "1a8f1058753f1ba890de984e48f0242a3a5c29a6a8f2ed9fd813f36985387e8d",
}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def write_json(path, value):
    path.write_bytes((json.dumps(value, indent=2, sort_keys=True) + "\n").encode("utf-8"))


def execute(*args):
    print("+", *args, flush=True)
    subprocess.run(args, check=True)


def output(*args):
    return subprocess.check_output(args, text=True, encoding="utf-8", errors="replace").strip()


def tool(name):
    path = shutil.which(name)
    require(path, f"Required build tool not found: {name}")
    return Path(path).absolute().as_posix()


def target_name(target):
    suffix = ".exe" if target.startswith("windows-") else ""
    return f"tuna-{VERSION}-{target}{suffix}"


def platform_name(target):
    return "darwin/arm64" if target == "darwin-universal" else target.replace("-", "/")


def toolchain(target):
    info = {"cmake": output("cmake", "--version").splitlines()[0], "ninja": output("ninja", "--version")}
    if target.startswith("windows-"):
        cc = tool("clang-cl")
        info.update(linker=output("lld-link", "--version"), msvc=os.environ["VCToolsVersion"],
                    sdk=os.environ["WindowsSDKVersion"].strip("\\"))
    elif target.startswith("linux-"):
        cc = tool("clang")
        loader, = Path("/lib").glob("ld-musl-*.so.1")
        banner = subprocess.run([loader], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True).stdout
        version = re.search(r"Version (\d+\.\d+\.\d+)", banner)
        require(version and version[1] == MUSL, "musl version no longer matches the bundled notice")
        info.update(linker=output("ld.lld", "--version"), musl=version[1], image=os.environ["ALPINE_IMAGE"],
                    packages=sorted(output("apk", "info", "-v").splitlines()))
    else:
        cc = "/usr/bin/clang"
        info.update(linker="Apple ld", xcode=output("xcodebuild", "-version"),
                    sdk=output("xcrun", "--sdk", "macosx", "--show-sdk-version"), deployment="13.0")
    info["compiler"] = output(cc, "--version").splitlines()[0]
    return cc, info


def lto_for(target):
    return "off" if target == "darwin-universal" else "full"


def compile_one(folder, target, cc, apple_arch=None):
    options = [
        "-DCMAKE_BUILD_TYPE=Release", "-DBUILD_TESTING=OFF", "-DTUNA_OPT=O2", f"-DTUNA_LTO={lto_for(target)}",
        f"-DTUNA_COMMIT={COMMIT}", f"-DTUNA_VERSION={VERSION}", f"-DCMAKE_C_COMPILER={cc}",
    ]
    flags = [f"-ffile-prefix-map={ROOT.as_posix()}=.", f"-ffile-prefix-map={folder.as_posix()}=./build"]
    if target.startswith("windows-"):
        triple = "aarch64" if target.endswith("-arm64") else "x86_64"
        options.extend([f"-DCMAKE_C_COMPILER_TARGET={triple}-pc-windows-msvc",
                        f"-DCMAKE_LINKER={tool('lld-link')}", "-DCMAKE_LINKER_TYPE=LLD",
                        "-DCMAKE_EXE_LINKER_FLAGS=/timestamp:0 /DEBUG:NONE"])
        flags = ["/Brepro"] + ["/clang:" + flag for flag in flags]
    elif target.startswith("linux-"):
        options.extend(["-DTUNA_STATIC=ON",
                        "-DCMAKE_EXE_LINKER_FLAGS=-fuse-ld=lld --rtlib=compiler-rt --unwindlib=none"])
    else:
        # Apple Silicon requires a local ad-hoc code directory. No developer
        # certificate, timestamping service or distribution identity is used.
        options.extend([f"-DCMAKE_OSX_ARCHITECTURES={apple_arch}", "-DCMAKE_OSX_DEPLOYMENT_TARGET=13.0",
                        "-DCMAKE_OSX_SYSROOT=" + output("xcrun", "--sdk", "macosx", "--show-sdk-path"),
                        "-DCMAKE_EXE_LINKER_FLAGS=-Wl,-adhoc_codesign,-x"])
    options.append("-DCMAKE_C_FLAGS=" + " ".join(f'"{flag}"' if " " in flag else flag for flag in flags))
    execute("cmake", "-S", ROOT, "-B", folder, "-G", "Ninja", *options)
    execute("cmake", "--build", folder, "--target", "tuna", "--parallel", "3")
    binary = folder / ("tuna.exe" if target.startswith("windows-") else "tuna")
    if target.startswith("linux-"):
        require("LLD" in output("readelf", "-p", ".comment", binary), "Expected lld")
        execute("strip", "--strip-all", binary)
    elif target.startswith("windows-"):
        commands = output("ninja", "-C", folder, "-t", "commands", "tuna")
        require(re.search(r"(?:^|\s)[/-]MT(?:\s|$)", commands), "Missing static runtime switch")
        require("lld-link" in commands.lower(), "Expected lld-link")
    return binary


def build_copy(folder, target, cc):
    if target != "darwin-universal":
        return compile_one(folder, target, cc)
    slices = [compile_one(folder / arch, target, cc, arch) for arch in ("x86_64", "arm64")]
    universal = folder / "tuna"
    execute("lipo", "-create", *slices, "-output", universal)
    execute("lipo", universal, "-verify_arch", "x86_64", "arm64")
    execute("codesign", "--verify", "--all-architectures", "--strict", universal)
    dependencies = output("otool", "-arch", "all", "-L", universal)
    libraries = [line.strip().split()[0] for line in dependencies.splitlines() if line.startswith("\t")]
    require(libraries and all(p.startswith(("/usr/lib/", "/System/Library/")) for p in libraries),
            f"Unexpected macOS runtime dependencies: {libraries}")
    return universal


def verify_vendor():
    source = ROOT / "third_party/yyjson"
    for line in (source / "SHA256SUMS").read_text(encoding="utf-8").splitlines():
        expected, file = line.split()
        require(file in {"LICENSE", "yyjson.c", "yyjson.h"} and sha(source / file) == expected,
                f"Vendored file mismatch: {file}")
    for file, digest in NOTICES.items():
        require(sha(ROOT / "packaging/licenses" / file) == digest, f"Runtime notice mismatch: {file}")


def build(out):
    target = os.environ["TUNA_TARGET"]
    require(target in TARGETS, "Unknown distribution target")
    out.mkdir(exist_ok=True)
    require(not list(out.iterdir()), "Output must be an empty directory")
    name = target_name(target)
    cc, info = toolchain(target)
    builds = []
    os.environ.update({"ZERO_AR_DATE": "1", "TZ": "UTC"})
    for prefix in ("first-", "independent-rebuild-"):
        with tempfile.TemporaryDirectory(prefix=prefix) as root:
            binary = build_copy(Path(root).resolve() / "build", target, cc)
            builds.append(sha(binary))
            if len(builds) == 1:
                shutil.copyfile(binary, out / name)
    require(builds[0] == builds[1], f"Independent builds differ: {builds}")
    report = {"filename": name, "target": target, "version": VERSION, "commit": COMMIT, "builds": builds,
              "toolchain": info, "epoch": EPOCH, "optimization": "O2", "lto": lto_for(target)}
    write_json(out / "build.json", report)
    execute(sys.executable, ROOT / "tests/distribution.py", out, platform_name(target))


def sbom(reports):
    packages = []
    relationships = []

    def package(key, name, version, license_id, location="NOASSERTION", digest=None, purpose="LIBRARY"):
        item = {"SPDXID": "SPDXRef-" + key, "name": name, "versionInfo": version,
                "licenseDeclared": license_id, "licenseConcluded": license_id, "copyrightText": "NOASSERTION",
                "filesAnalyzed": False, "downloadLocation": location, "primaryPackagePurpose": purpose}
        if digest:
            item["checksums"] = [{"algorithm": "SHA256", "checksumValue": digest}]
        packages.append(item)

    def relation(subject, kind, other):
        relationships.append({"spdxElementId": "SPDXRef-" + subject, "relationshipType": kind,
                              "relatedSpdxElement": "SPDXRef-" + other})

    package("source", "Tuna", VERSION, "AGPL-3.0-only", f"{SOURCE}/archive/{COMMIT}.tar.gz", purpose="SOURCE")
    package("yyjson", "yyjson", YYJSON, "MIT", f"https://github.com/ibireme/yyjson/archive/{YYJSON_COMMIT}.tar.gz")
    package("unicode", "Unicode character properties", "NOASSERTION", "Unicode-3.0",
            "https://www.unicode.org/ucd/", purpose="FILE")
    package("musl", "musl", MUSL, "MIT", f"https://musl.libc.org/releases/musl-{MUSL}.tar.gz")
    package("compiler-rt", "compiler-rt", COMPILER_RT, "Apache-2.0 WITH LLVM-exception",
            f"https://github.com/llvm/llvm-project/releases/tag/llvmorg-{COMPILER_RT}")
    for report in reports:
        target = report["target"]
        artifact = report["filename"]
        runtime = report["toolchain"]
        location = f"{SOURCE}/releases/download/{VERSION}/{artifact}" if VERSION != "dev" else "NOASSERTION"
        package(target, artifact, VERSION, "AGPL-3.0-only", location, report["builds"][0], "APPLICATION")
        relation("DOCUMENT", "DESCRIBES", target)
        relation(target, "GENERATED_FROM", "source")
        relation(target, "STATIC_LINK", "yyjson")
        relation(target, "CONTAINS", "unicode")
        if target.startswith("windows-"):
            package(target + "-crt", "Microsoft static C runtime", runtime["msvc"], "NOASSERTION")
            relation(target, "STATIC_LINK", target + "-crt")
        elif target.startswith("linux-"):
            require(runtime["musl"] == MUSL, "Unexpected musl release")
            relation(target, "STATIC_LINK", "musl")
            relation(target, "STATIC_LINK", "compiler-rt")
    created = datetime.fromtimestamp(EPOCH, tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    identity = hashlib.sha256(json.dumps(reports, sort_keys=True).encode()).hexdigest()
    return {"spdxVersion": "SPDX-2.3", "dataLicense": "CC0-1.0", "SPDXID": "SPDXRef-DOCUMENT",
            "name": f"Tuna {VERSION}", "documentNamespace": f"{SOURCE}/sbom/{COMMIT}/{VERSION}/{identity}",
            "creationInfo": {"creators": ["Tool: Tuna distribution builder"], "created": created},
            "packages": packages, "relationships": relationships}


def assemble(incoming, out):
    require({p.name for p in incoming.iterdir()} == {"candidate-" + target for target in TARGETS},
            "Unexpected or missing package folders")
    out.mkdir()
    reports = []
    for target in TARGETS:
        folder = incoming / ("candidate-" + target)
        binary = target_name(target)
        require(folder.is_dir() and not folder.is_symlink() and
                {p.name for p in folder.iterdir()} == {binary, "build.json"} and
                all(p.is_file() and not p.is_symlink() for p in folder.iterdir()), "Unexpected artifact layout")
        execute(sys.executable, ROOT / "tests/distribution.py", folder, platform_name(target), "--inspect-only")
        report = json.loads((folder / "build.json").read_bytes())
        require(report["epoch"] == EPOCH and report["optimization"] == "O2" and report["lto"] == lto_for(target),
                "Inconsistent build settings")
        reports.append(report)
        shutil.copyfile(folder / binary, out / binary)
        require(sha(out / binary) == report["builds"][0], "Assembly modified the executable")
    for notice in ("LICENSE.md", "THIRD_PARTY_NOTICES.md"):
        shutil.copyfile(ROOT / notice, out / notice)
    for notice in NOTICES:
        shutil.copyfile(ROOT / "packaging/licenses" / notice, out / notice)
    write_json(out / "SBOM.spdx.json", sbom(reports))
    inputs = ("CMakeLists.txt", "packaging/distribution.py", ".github/scripts/package-windows.ps1",
              ".github/scripts/package-linux.sh", ".github/workflows/release.yml",
              "tests/distribution.py", "tests/install.py", "tests/direct_install.py", "third_party/yyjson/SHA256SUMS", *installer.INPUTS)
    write_json(out / "PROVENANCE.json", {
        "repository": SOURCE, "revision": COMMIT, "version": VERSION, "sourceDateEpoch": EPOCH,
        "inputs": {name: sha(ROOT / name) for name in inputs}, "artifacts": reports,
    })
    installer.create(out, VERSION, COMMIT, reports, NOTICES)
    checksums = "".join(f"{sha(p)}  {p.name}\n" for p in sorted(out.iterdir()))
    (out / "SHA256SUMS").write_bytes(checksums.encode("ascii"))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("build").add_argument("out", type=Path)
    combine = sub.add_parser("assemble")
    combine.add_argument("incoming", type=Path)
    combine.add_argument("out", type=Path)
    args = parser.parse_args()
    require(re.fullmatch(r"dev|v[0-9]+\.[0-9]+\.[0-9]+", VERSION), "Invalid version")
    require(re.fullmatch(r"[a-f0-9]{40}", COMMIT), "Expected a full source commit")
    verify_vendor()
    if args.command == "build":
        build(args.out)
    else:
        assemble(args.incoming, args.out)
