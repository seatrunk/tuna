"""Check the exact packaged executable on a matching native host."""

import argparse
import ctypes
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import struct
import subprocess
import sys
import tempfile


def require(condition, message):
    if not condition:
        raise ValueError(message)


def machine():
    if sys.platform == "win32":
        # The installed Python interpreter can itself run under emulation.
        process = ctypes.c_ushort()
        native = ctypes.c_ushort()
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        query = kernel.IsWow64Process2
        query.argtypes = [ctypes.c_void_p, ctypes.POINTER(ctypes.c_ushort), ctypes.POINTER(ctypes.c_ushort)]
        if not query(ctypes.c_void_p(-1), ctypes.byref(process), ctypes.byref(native)):
            raise ctypes.WinError(ctypes.get_last_error())
        return "windows/" + {0x8664: "amd64", 0xAA64: "arm64"}[native.value]
    if sys.platform == "darwin":
        arm = subprocess.run(["sysctl", "-n", "hw.optional.arm64"], capture_output=True, check=False)
        return "darwin/" + ("arm64" if arm.stdout.strip() == b"1" else "amd64")
    require(sys.platform == "linux", "Unexpected native operating system")
    return "linux/" + {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]


def inspect_elf(data, cpu):
    require(data[:6] == b"\x7fELF\x02\x01", "Expected a little-endian 64-bit ELF")
    kind, arch = struct.unpack_from("<HH", data, 16)
    require(kind == 3 and arch == {"amd64": 62, "arm64": 183}[cpu], "Unexpected ELF type or machine")
    table = struct.unpack_from("<Q", data, 32)[0]
    size, count = struct.unpack_from("<HH", data, 54)
    require(size == 56 and count and table + size * count <= len(data), "Invalid program headers")
    stack = dynamic = False
    for i in range(count):
        kind, flags, offset, _, _, length = struct.unpack_from("<IIQQQQ", data, table + i * size)
        require(kind != 3, "Static PIE must not have a program interpreter")
        if kind == 0x6474E551:
            require(not flags & 1, "Executable stack")
            stack = True
        if kind == 2:
            dynamic = True
            require(offset + length <= len(data) and length % 16 == 0, "Invalid dynamic segment")
            for pos in range(offset, offset + length, 16):
                tag = struct.unpack_from("<Q", data, pos)[0]
                if not tag:
                    break
                require(tag != 1, "Static PIE must not have DT_NEEDED libraries")
    require(dynamic and stack, "Missing PIE metadata or GNU_STACK")


def inspect_pe(data, cpu):
    require(data[:2] == b"MZ", "Missing DOS header")
    pe = struct.unpack_from("<I", data, 60)[0]
    require(data[pe:pe + 4] == b"PE\0\0", "Missing PE header")
    arch = struct.unpack_from("<H", data, pe + 4)[0]
    require(arch == {"amd64": 0x8664, "arm64": 0xAA64}[cpu], "Incorrect PE machine")
    require(struct.unpack_from("<H", data, pe + 24)[0] == 0x20B, "Expected PE32+")
    features = struct.unpack_from("<H", data, pe + 24 + 70)[0]
    require(features & 0x140 == 0x140, "Expected ASLR and DEP")
    # Read the import directory. A string search would also match DLL names
    # embedded in diagnostics or in the static runtime itself.
    sections = struct.unpack_from("<H", data, pe + 6)[0]
    table = pe + 24 + struct.unpack_from("<H", data, pe + 20)[0]

    def file_offset(rva):
        for section in range(sections):
            virtual, length, offset = struct.unpack_from("<III", data, table + section * 40 + 12)
            if virtual <= rva < virtual + length:
                return offset + rva - virtual
        raise ValueError("Invalid PE import address")

    imports, length = struct.unpack_from("<II", data, pe + 24 + 120)
    start = file_offset(imports)
    require(start + length <= len(data), "Invalid import table size")
    for pos in range(start, start + length, 20):
        entry = struct.unpack_from("<IIIII", data, pos)
        if not any(entry):
            return
        name = file_offset(entry[3])
        dll = data[name:data.index(b"\0", name)].decode("ascii").lower()
        require(not re.match(r"(?:vcruntime|msvcp|msvcr|ucrtbase|api-ms-win-crt-)", dll),
                f"Unexpected shared C runtime dependency: {dll}")
    raise ValueError("Unterminated PE import table")


def inspect_universal(data):
    magic, count = struct.unpack_from(">II", data)
    require(magic in (0xCAFEBABE, 0xCAFEBABF) and count == 2, "Expected two Mach-O slices")
    record = ">IIQQII" if magic == 0xCAFEBABF else ">IIIII"
    machines = set()
    for i in range(count):
        cpu, _, offset, size, *_ = struct.unpack_from(record, data, 8 + struct.calcsize(record) * i)
        require(size >= 32 and offset + size <= len(data), "Invalid Mach-O slice size")
        magic, actual, _, kind = struct.unpack_from("<IIII", data, offset)
        require(magic == 0xFEEDFACF and actual == cpu and kind == 2, "Invalid Mach-O executable slice")
        require(size <= 500 * 1024, f"Mach-O slice exceeds 500 KiB: {size} bytes")
        machines.add(cpu)
    require(machines == {0x01000007, 0x0100000C}, "Expected Intel and Apple Silicon")


def smoke(executable, target, version, commit):
    with tempfile.TemporaryDirectory() as work:
        def run(*args):
            result = subprocess.run([executable, *args], cwd=work, capture_output=True, timeout=30)
            require(result.returncode == 0 and not result.stderr, f"Failed {args}: {result.stderr!r} {result.stdout!r}")
            return result.stdout

        expected = {
            "ok": True, "command": "version",
            "data": {"version": version, "commit": commit, "platform": target}, "errors": [],
        }
        encoded = (json.dumps(expected, separators=(",", ":")) + "\n").encode()
        for arg in ("version", "--version"):
            require(run(arg) == encoded, f"Incorrect {arg} envelope")
        root = Path(work)
        require(not list(root.iterdir()), "Version check created files")
        task = {"id": "T", "files_scope": ["a.c"], "verification": "ctest", "status": "pending", "tier": "low"}
        (root / "tasks.json").write_text(json.dumps({"spec_id": "S", "tasks": [task]}), encoding="utf-8")
        (root / "SPEC.md").write_text("- **ID:** S\n- **Status:** APPROVED\n", encoding="utf-8")

        def command(*args):
            response = json.loads(run(*args, "--tasks", "tasks.json"))
            require(response["ok"] and not response["errors"], f"Command failed: {args}")
            return response["data"]

        require(command("validate", "--spec", "SPEC.md")["task_count"] == 1, "Validation failed")
        require(command("next")["ready"] == [task], "Unexpected ready set")
        require(command("start", "T")["status"] == "running", "Start failed")
        require(command("record", "T", "--success")["status"] == "done", "Record failed")
        require(command("status")["complete"] is True, "Completion was not persisted")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("target", choices=("linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64",
                                           "darwin/amd64", "darwin/arm64"))
    parser.add_argument("--inspect-only", action="store_true")
    args = parser.parse_args()
    system, cpu = args.target.split("/")
    package = "darwin-universal" if system == "darwin" else f"{system}-{cpu}"
    report = json.loads((args.directory / "build.json").read_bytes())
    version, commit = os.environ["TUNA_VERSION"], os.environ["GITHUB_SHA"]
    suffix = ".exe" if system == "windows" else ""
    file = f"tuna-{version}-{package}{suffix}"
    path = args.directory / file
    require(not path.is_symlink() and path.is_file(), f"Missing regular file {file}")
    data = path.read_bytes()
    digest = hashlib.sha256(data).hexdigest()
    require(report["target"] == package and report["filename"] == file, "Incorrect target")
    require(report["commit"] == commit and report["version"] == version, "Unexpected source revision")
    require(report["builds"] == [digest, digest], "Packaged bytes differ from the two builds")
    if system != "darwin":
        require(len(data) <= 500 * 1024, f"Binary exceeds 500 KiB: {len(data)} bytes")
    if system == "linux":
        inspect_elf(data, cpu)
    elif system == "windows":
        inspect_pe(data, cpu)
    else:
        inspect_universal(data)
    if not args.inspect_only:
        require(machine() == args.target, f"Expected a native {args.target} host")
        if system != "windows" and not os.access(path, os.X_OK):
            path.chmod(0o755)
        smoke(path.resolve(), args.target, version, commit)
    print(f"{args.target}  {digest}  {file}")


if __name__ == "__main__":
    main()
