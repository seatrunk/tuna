#!/usr/bin/env python3
"""End-to-end benchmark of tuna builds, using only the Python standard library.

Usage: python3 bench/bench.py --build O2=build-O2 [--build NAME=DIR ...]
           [--reference BINARY --reference-sha256 HEX] [--json FILE] [--summary FILE]

The first --build is the baseline for ratios. Every sample is one complete
process, spawned without a shell, whose exit code and output are checked. The
binaries run interleaved, in a different order each round. Commands that write
start from a new copy of the plan each time.
"""

import argparse
import datetime
import gc
import hashlib
import json
import math
import os
import platform
import random
import re
import shutil
import signal
import statistics
import subprocess
import sys
import tempfile
import time

SEED = 20170601
CHILD_TIMEOUT = 120
STAMP = re.compile(rb"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z")
ENV = {"PATH": "/usr/bin:/bin", "LC_ALL": "C"}
SPEC = b"# Benchmark\n\n- **Status:** APPROVED\n- **ID:** SPEC-001\n\n## Body\n"
REFERENCE = "reference"

# Command name -> (arguments before the task id, status before, status after).
WRITES = {
    "start": (["start"], "pending", "running"),
    "review": (["record", "--review"], "running", "in_review"),
    "success": (["record", "--success"], "running", "done"),
    "fail": (["record", "--fail", "--reason", "benchmark"], "running", "pending"),
    "block": (["record", "--block", "--reason", "benchmark"], "running", "blocked"),
    "reopen": (["record", "--reopen", "--reason", "benchmark"], "blocked", "pending"),
}


class Failure(Exception):
    pass


def expect(condition, message):
    if not condition:
        raise Failure(message)


# ---------------------------------------------------------------------------
# Workloads
# ---------------------------------------------------------------------------

def task(index, deps=(), scope=None, status="pending"):
    return {
        "id": "T%06d" % index,
        "title": "Synthetic task %d" % index,
        "depends_on": ["T%06d" % d for d in deps],
        "files_scope": scope or ["src/m%06d/main.c" % index],
        "verification": "make test",
        "status": status,
        "attempts": 0,
        "tier": "low",
    }


def small():
    return [task(0, status="done"), task(1, [0]), task(2, [0]), task(3, [1, 2]), task(4, [3])], 1


def with_notes(count, size):
    """Match small plan byte counts without embedding any non-synthetic input."""
    tasks = [task(i) for i in range(count)]
    for row in tasks:
        row["notes"] = ""
    value = {"spec_id": "SPEC-001", "tasks": tasks, "max_attempts": 3}
    free = size - len((json.dumps(value, indent=2) + "\n").encode())
    assert free >= 0
    for i, row in enumerate(tasks):
        row["notes"] = "n" * (free // count + int(i < free % count))
    return tasks, 1


def parallel(count=256):
    return [task(i) for i in range(count)], count // 2


def chain(count=256):
    half = count // 2
    return [task(i, [i - 1] if i else [], status="done" if i < half else "pending")
            for i in range(count)], half


def scopes(count=256):
    """Groups of eight related tasks share a directory; one group in four is active."""
    tasks = []
    for i in range(count):
        group, step = divmod(i, 8)
        paths = ["src/g%03d/" % group]
        paths += ["src/g%03d/part%d/deep/file%d.c" % (group, step, k) for k in range(7)]
        status = "pending"
        if group % 4 == 0 and step < 2:
            status = "done" if step == 0 else "running"
        tasks.append(task(i, [i - 1] if step else [], paths, status))
    return tasks, 8


def blocked(count=256):
    """Layers of 16 tasks; each depends on two of the previous layer."""
    tasks = []
    for i in range(count):
        layer, slot = divmod(i, 16)
        deps = [i - 16, (layer - 1) * 16 + (slot + 1) % 16] if layer else []
        status = "done" if layer == 0 else "pending"
        if layer == 1 and slot < 8:
            status = "blocked"
        tasks.append(task(i, deps, status=status))
    return tasks, 24


def conflicts(count=256):
    """Independent tasks in pairs with the same scope: one error per pair."""
    return [task(i, scope=["src/p%03d/main.c" % (i // 2)]) for i in range(count)], 0


def scale(count=100000):
    """1000 chains of 100 tasks. One blocker keeps the status output linear."""
    tasks = []
    for i in range(count):
        step = i % 100
        status = "done" if step < 10 else "pending"
        if i == 10:
            status = "blocked"
        tasks.append(task(i, [i - 1] if step else [], status=status))
    return tasks, 110


READS = ["validate", "next", "status"]
# Name, generator, read commands, write commands, whether the reference runs.
PLANS = [
    ("small-5", small, READS, list(WRITES), True),
    ("small-8013B", lambda: with_notes(5, 8013), ["validate", "status"], ["start"], True),
    ("small-16955B", lambda: with_notes(9, 16955), ["validate", "status"], ["start"], True),
    ("parallel-256", parallel, READS, ["start", "success"], True),
    ("chain-256", chain, READS, ["start", "success"], True),
    ("scopes-256", scopes, READS, ["start", "success"], True),
    ("blocked-256", blocked, READS, ["start", "success"], True),
    ("conflicts-256", conflicts, ["validate"], [], True),
    ("scale-100k", scale, READS, ["start", "success"], False),
]


def growth_plans():
    """Keep the CLI reference in the comparison at increasing, bounded sizes."""
    for size in (256, 1024, 4096):
        for generate in (parallel, blocked):
            yield ("growth-%s-%d" % (generate.__name__, size),
                   lambda n=size, fn=generate: fn(n), ["validate", "status"], [], True)


def covers(a, b):
    return a == b or (a.endswith("/") and b.startswith(a)) or (b.endswith("/") and a.startswith(b))


def ready_ids(tasks):
    status = {t["id"]: t["status"] for t in tasks}
    active = [p for t in tasks if t["status"] in ("running", "in_review") for p in t["files_scope"]]
    return [t["id"] for t in tasks
            if t["status"] == "pending" and all(status[d] == "done" for d in t["depends_on"])
            and not any(covers(a, p) for a in active for p in t["files_scope"])]


class Workload:
    """One command on one plan, with the expected result."""

    def __init__(self, plan, command, tasks, target):
        self.plan, self.command, self.write = plan, command, command in WRITES
        self.code = 0
        self.after = None
        tasks = [dict(t) for t in tasks]
        if self.write:
            verb, before, self.after = WRITES[command]
            tasks[target]["status"] = before
            self.id = tasks[target]["id"]
            self.args = [verb[0], self.id] + verb[1:] + ["--tasks", "tasks.json"]
        else:
            self.args = [command] + (["--tasks", "tasks.json"] if command != "version" else [])
            if command == "validate":
                self.args += ["--spec", "SPEC.md"]
                if plan.startswith("conflicts"):
                    self.code = 1
        self.tasks, self.target = tasks, target
        value = {"spec_id": "SPEC-001", "tasks": tasks, "max_attempts": 3}
        self.content = (json.dumps(value, indent=2) + "\n").encode()

    def check(self, out, folder):
        """Check the meaning of the first result; later samples are compared to it."""
        envelope = json.loads(out)
        expect(envelope["ok"] is (self.code == 0), "unexpected ok value")
        data, tasks = envelope["data"], self.tasks
        if self.code:
            codes = [e["code"] for e in envelope["errors"]]
            expect(codes == ["SCOPE_COLLISION"] * (len(tasks) // 2), "unexpected errors")
        elif self.command == "version":
            expect(set(data) == {"version", "commit", "platform"}, "unexpected version data")
        elif self.command == "validate":
            expect(data["task_count"] == len(tasks), "wrong task count")
        elif self.command == "next":
            expect([t["id"] for t in data["ready"]] == ready_ids(tasks), "wrong ready tasks")
        elif self.command == "status":
            for name in ("pending", "running", "in_review", "done", "blocked"):
                wanted = sum(t["status"] == name for t in tasks)
                expect(data["counts"][name] == wanted, "wrong count of %s tasks" % name)
            expect(data["tasks"] == tasks, "wrong tasks in status")
            expect(len(out) < 4 * len(self.content), "status output is not linear")
        else:
            expect((data["id"], data["status"]) == (self.id, self.after), "wrong transition")
            with open(os.path.join(folder, "tasks.json"), "rb") as f:
                stored = json.load(f)["tasks"]
            expect(stored[self.target]["status"] == self.after, "transition was not stored")
            expect(stored[:self.target] + stored[self.target + 1:]
                   == tasks[:self.target] + tasks[self.target + 1:], "other tasks changed")


# ---------------------------------------------------------------------------
# Processes
# ---------------------------------------------------------------------------

def expired(signum, frame):
    raise TimeoutError


def spawn(binary, args, folder, output, env=ENV):
    """Run one process. Return (exit code, wall ns, CPU ns, stdout, stderr)."""
    out, err = output + ".out", output + ".err"
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC
    actions = [(os.POSIX_SPAWN_OPEN, 0, os.devnull, os.O_RDONLY, 0),
               (os.POSIX_SPAWN_OPEN, 1, out, flags, 0o600),
               (os.POSIX_SPAWN_OPEN, 2, err, flags, 0o600)]
    argv = [binary] + args
    # The outputs are removed first so truncating them is not measured.
    for path in (out, err):
        if os.path.exists(path):
            os.unlink(path)
    os.chdir(folder)
    signal.setitimer(signal.ITIMER_REAL, CHILD_TIMEOUT)
    begin = time.perf_counter_ns()
    pid = os.posix_spawn(binary, argv, env, file_actions=actions)
    try:
        _, status, usage = os.wait4(pid, 0)
        wall = time.perf_counter_ns() - begin
        signal.setitimer(signal.ITIMER_REAL, 0)
    except TimeoutError:
        os.kill(pid, signal.SIGKILL)
        os.waitpid(pid, 0)
        raise Failure("%s timed out" % " ".join(argv))
    cpu = round((usage.ru_utime + usage.ru_stime) * 1e9)
    with open(out, "rb") as f:
        stdout = f.read()
    with open(err, "rb") as f:
        stderr = f.read()
    code = -(status & 127) if status & 127 else status >> 8
    return code, wall, cpu, stdout, stderr


def store(path, content):
    with open(path, "wb") as f:
        f.write(content)
        f.flush()
        os.fsync(f.fileno())


def prepare(folder, workload):
    """Create a new directory with the plan, already flushed to the storage."""
    os.mkdir(folder)
    store(os.path.join(folder, "tasks.json"), workload.content)
    store(os.path.join(folder, "SPEC.md"), SPEC)
    handle = os.open(folder, os.O_RDONLY)
    try:
        os.fsync(handle)
    finally:
        os.close(handle)


def content(folder):
    with open(os.path.join(folder, "tasks.json"), "rb") as f:
        return f.read()


def digest(data):
    return hashlib.sha256(STAMP.sub(b"<time>", data)).hexdigest()


# ---------------------------------------------------------------------------
# Statistics
# ---------------------------------------------------------------------------

def percentile(values, p):
    """Linear interpolation between the closest ranks."""
    values = sorted(values)
    at = (len(values) - 1) * p / 100
    low = math.floor(at)
    high = min(low + 1, len(values) - 1)
    return values[low] + (values[high] - values[low]) * (at - low)


def describe(values):
    median = statistics.median(values)
    return {
        "n": len(values), "min": min(values), "p50": median, "p95": percentile(values, 95),
        "p99": percentile(values, 99), "max": max(values), "mean": statistics.fmean(values),
        "stdev": statistics.stdev(values) if len(values) > 1 else None,
        "mad": statistics.median(abs(v - median) for v in values),
    }


def paired_ratio(values, base):
    """Median of the per-round ratios with a 95% bootstrap interval."""
    ratios = [a / b for a, b in zip(values, base)]
    rng = random.Random(SEED)
    medians = [statistics.median(rng.choices(ratios, k=len(ratios))) for _ in range(500)]
    return {"median": statistics.median(ratios),
            "ci95": [percentile(medians, 2.5), percentile(medians, 97.5)]}


# ---------------------------------------------------------------------------
# Measurements
# ---------------------------------------------------------------------------

class Bench:
    def __init__(self, binaries, disk, memory):
        self.binaries = binaries
        self.places = {"disk": disk, "memory": memory}
        self.rng = random.Random(SEED)
        self.serial = 0

    def path(self, place):
        self.serial += 1
        return os.path.join(self.places[place], "run-%d" % self.serial)

    def cell(self, workload, names, place, limits):
        """Measure one command with every binary, interleaved by rounds."""
        minimum, maximum, budget = limits
        names = list(names)
        expected = {}
        samples = {name: {"wall_ns": [], "cpu_ns": []} for name in names}
        shared = None
        if not workload.write:
            shared = self.path(place)
            prepare(shared, workload)

        def once(name):
            folder = shared
            if workload.write:
                folder = self.path(place)
                prepare(folder, workload)
            code, wall, cpu, out, err = spawn(
                self.binaries[name], workload.args, folder, os.path.join(self.places[place], "output"))
            label = "%s %s with %s: " % (workload.plan, workload.command, name)
            expect(code == workload.code, label + "exit code %d, stderr %r" % (code, err[:500]))
            expect(err == b"", label + "unexpected stderr %r" % err[:500])
            result = [digest(out)]
            if workload.write:
                result.append(digest(content(folder)))
            # Version metadata differs between builds; everything else must match.
            key = name if workload.command == "version" else None
            if key not in expected:
                workload.check(out, folder)
                expected[key] = result
            expect(result == expected[key], label + "output differs from the other runs")
            if workload.write:
                shutil.rmtree(folder)
            return wall, cpu

        gc.collect()
        gc.disable()
        try:
            # One discarded round warms the caches and sets the sample count.
            begin = time.monotonic()
            for name in names:
                once(name)
            elapsed = max(time.monotonic() - begin, 1e-6)
            rounds = max(minimum, min(maximum, int(budget / elapsed)))
            for _ in range(rounds):
                order = names[:]
                self.rng.shuffle(order)
                for name in order:
                    wall, cpu = once(name)
                    samples[name]["wall_ns"].append(wall)
                    samples[name]["cpu_ns"].append(cpu)
            if shared:
                expect(content(shared) == workload.content
                       and sorted(os.listdir(shared)) == ["SPEC.md", "tasks.json"],
                       "a read command changed its directory")
        finally:
            gc.enable()
            if shared:
                shutil.rmtree(shared)

        base = samples[names[0]]
        results = {}
        for name in names:
            got = samples[name]
            results[name] = {
                "wall": describe(got["wall_ns"]), "cpu": describe(got["cpu_ns"]),
                "wall_ratio_to_baseline": paired_ratio(got["wall_ns"], base["wall_ns"]),
                "samples": got,
            }
            if REFERENCE in names:
                results[name]["wall_ratio_to_reference"] = paired_ratio(
                    got["wall_ns"], samples[REFERENCE]["wall_ns"])
        return {"plan": workload.plan, "command": workload.command, "storage": place,
                "args": workload.args, "plan_bytes": len(workload.content),
                "rounds": rounds, "results": results}

    def first_runs(self, count):
        """Compare the first run of a new copy of each binary with an immediate rerun."""
        found = {name: {"first_ns": [], "rerun_ns": []} for name in self.binaries}
        output = os.path.join(self.places["disk"], "output")
        for _ in range(count):
            order = list(self.binaries)
            self.rng.shuffle(order)
            for name in order:
                copy = self.path("disk")
                shutil.copyfile(self.binaries[name], copy)
                os.chmod(copy, 0o700)
                handle = os.open(copy, os.O_RDONLY)
                os.fsync(handle)
                os.posix_fadvise(handle, 0, 0, os.POSIX_FADV_DONTNEED)
                os.close(handle)
                for key in ("first_ns", "rerun_ns"):
                    code, wall, _, out, _ = spawn(copy, ["version"], self.places["disk"], output)
                    expect(code == 0 and json.loads(out)["ok"] is True, "version failed with " + name)
                    found[name][key].append(wall)
                os.unlink(copy)
        return {name: {"first": describe(v["first_ns"]), "rerun": describe(v["rerun_ns"]), "samples": v}
                for name, v in found.items()}

    def peak_rss(self, workload, name, timer, count):
        """Peak RSS in KiB from GNU time.

        A child inherits the peak RSS of the process that spawned it, and the
        Python interpreter is larger than tuna. GNU time is a small parent.
        """
        values = []
        report = os.path.join(self.places["disk"], "rss")
        for _ in range(count):
            folder = self.path("disk")
            prepare(folder, workload)
            code, _, _, _, err = spawn(
                timer, ["-f", "%M", "-o", report, self.binaries[name]] + workload.args,
                folder, os.path.join(self.places["disk"], "output"))
            expect(code == workload.code, "%s failed under GNU time: %r" % (name, err[:500]))
            with open(report) as f:
                values.append(int(f.read().split()[-1]))
            shutil.rmtree(folder)
        return values

    def arena(self, workload, binary):
        """Arena counters reported by the instrumented binary; it is never timed."""
        folder = self.path("disk")
        prepare(folder, workload)
        code, _, _, _, err = spawn(binary, workload.args, folder,
                                   os.path.join(self.places["disk"], "output"),
                                   dict(ENV, TUNA_STATS="1"))
        expect(code == workload.code, "tuna_test failed: %r" % err[:500])
        shutil.rmtree(folder)
        stats = json.loads(err)
        if workload.plan.startswith("small-"):
            expect(stats["peak_reserved"] <= 256 * 1024, "small-plan arena exceeded 256 KiB")
        return stats


# ---------------------------------------------------------------------------
# Environment
# ---------------------------------------------------------------------------

def run(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                          universal_newlines=True).stdout.strip()


def file_sha256(path):
    with open(path, "rb") as f:
        return hashlib.sha256(f.read()).hexdigest()


def filesystem(path):
    best = ("", "unknown")
    path = os.path.realpath(path)
    with open("/proc/mounts") as f:
        for line in f:
            _, mount, kind = line.split()[:3]
            if (path + "/").startswith(mount.rstrip("/") + "/") and len(mount) >= len(best[0]):
                best = (mount, kind)
    return best[1]


def build_info(folder):
    cache = {}
    with open(os.path.join(folder, "CMakeCache.txt")) as f:
        for line in f:
            match = re.match(r"([A-Za-z_]\w*):\w+=(.*)", line)
            if match:
                cache[match.group(1)] = match.group(2)
    with open(os.path.join(folder, "build.ninja")) as f:
        rules = f.read()
    expect("-march=native" not in rules and "-Ofast" not in rules, folder + " uses a forbidden flag")
    flags = sorted({m.strip() for m in re.findall(r"^  FLAGS = (.*)$", rules, re.M)})
    links = sorted({m.strip() for m in re.findall(r"^  LINK_FLAGS = (.*)$", rules, re.M)})
    return {"opt": cache["TUNA_OPT"], "lto": cache["TUNA_LTO"], "build_type": cache["CMAKE_BUILD_TYPE"],
            "compiler": run(cache["CMAKE_C_COMPILER"], "--version"),
            "compile_flags": flags, "link_flags": links}


def sizes(binary, folder):
    copy = os.path.join(folder, "stripped")
    shutil.copyfile(binary, copy)
    subprocess.run(["strip", "--strip-all", copy], check=True)
    result = {"bytes": os.path.getsize(binary), "stripped_bytes": os.path.getsize(copy)}
    os.unlink(copy)
    return result


def machine():
    info = {"system": platform.platform(), "python": platform.python_version(), "cpus": os.cpu_count()}
    with open("/proc/cpuinfo") as f:
        info["cpu"] = next((l.split(":", 1)[1].strip() for l in f if l.startswith("model name")), "unknown")
    with open("/proc/meminfo") as f:
        info["memory"] = f.readline().split(":", 1)[1].strip()
    return info


# ---------------------------------------------------------------------------
# Report
# ---------------------------------------------------------------------------

def table(header, rows):
    lines = ["| " + " | ".join(header) + " |", "|" + " --- |" * len(header)]
    return lines + ["| " + " | ".join(str(c) for c in row) + " |" for row in rows] + [""]


def ms(value):
    return "%.3f" % (value / 1e6)


def ratio(value):
    return "%.3f [%.3f, %.3f]" % (value["median"], value["ci95"][0], value["ci95"][1])


def render(report):
    names = list(report["binaries"])
    base = report["baseline"]
    lines = ["# tuna benchmark", ""]
    info = report["machine"]
    lines += ["%s, %s CPUs, %s, %s." % (info["cpu"], info["cpus"], info["memory"], info["system"]), ""]
    lines += ["Storage: disk is %(disk)s, memory is %(memory)s." % report["storage"], ""]
    if report["failures"]:
        lines += ["## Failures", ""] + ["- " + f for f in report["failures"]] + [""]

    lines += ["## Binaries", ""]
    rows = []
    for name in names:
        item = report["binaries"][name]
        build = item.get("build")
        rows.append([name, build["compiler"].splitlines()[0] if build else "published binary",
                     item["bytes"], item["stripped_bytes"]])
    lines += table(["Binary", "Compiler", "Bytes", "Stripped bytes"], rows)

    lines += ["## Overall latency relative to %s" % base, "",
              "Geometric mean of the per-command ratios; every command weighs the same. Lower is faster.", ""]
    groups = [("small", "small-"), ("medium", "-256"), ("scale", "scale-")]
    if report["growth"]:
        groups = [(str(n), "-" + str(n)) for n in (256, 1024, 4096)]
    rows = []
    for name in names:
        row = [name]
        for _, mark in groups:
            values = [c["results"][name]["wall_ratio_to_baseline"]["median"] for c in report["cells"]
                      if mark in c["plan"] and name in c["results"]]
            row.append("%.3f" % math.exp(statistics.fmean(map(math.log, values))) if values else "-")
        rows.append(row)
    lines += table(["Binary"] + [g[0] for g in groups], rows)

    lines += ["## Latency and CPU time", "",
              "Milliseconds per process, spawn to exit. Ratios are medians of per-round ratios with 95%",
              "bootstrap intervals. With fewer than 100 samples p99 is close to the maximum.", ""]
    rows = []
    for cell in report["cells"]:
        for name, got in cell["results"].items():
            wall, cpu = got["wall"], got["cpu"]
            against = got.get("wall_ratio_to_reference")
            rows.append([cell["plan"], cell["command"], cell["storage"], name, wall["n"],
                         ms(wall["p50"]), ms(wall["p95"]), ms(wall["p99"]), ms(wall["mean"]),
                         ms(wall["stdev"]), ms(wall["mad"]), ms(cpu["p50"]), ms(cpu["mean"]),
                         ratio(got["wall_ratio_to_baseline"]), ratio(against) if against else "-"])
    lines += table(["Plan", "Command", "Storage", "Binary", "n", "p50", "p95", "p99", "mean", "stdev",
                    "MAD", "CPU p50", "CPU mean", "vs " + base, "vs reference"], rows)

    if report["first_run"]:
        lines += ["## First run", "",
                  "`version` from a new copy of the binary, then again at once. The kernel was asked to drop",
                  "the copy from the page cache, which it may ignore; shared libraries stay cached. This is",
                  "not a clean cold start. All other sections use warm caches. Milliseconds.", ""]
        lines += table(["Binary", "n", "First p50", "First p95", "Rerun p50", "Rerun p95"],
                       [[name, v["first"]["n"], ms(v["first"]["p50"]), ms(v["first"]["p95"]),
                         ms(v["rerun"]["p50"]), ms(v["rerun"]["p95"])]
                        for name, v in report["first_run"].items()])

    if report["peak_rss"]:
        lines += ["## Peak RSS", "",
                  "KiB, median of %d separate runs under GNU time. `/bin/true` reads %s KiB the same way;"
                  % (report["rss_runs"], report["rss_floor_kib"]),
                  "values near it are at the floor of this method.", ""]
        lines += table(["Plan", "Command"] + names,
                       [[r["plan"], r["command"]] +
                        [statistics.median(r["kib"][n]) if n in r["kib"] else "-" for n in names]
                        for r in report["peak_rss"]])

    if report["arena"]:
        lines += ["## Arena", "", "Bytes and counts from the instrumented `tuna_test` binary (%s build)." % base,
                  "The JSON file has every build.", ""]
        keys = ["requested", "used", "reserved", "peak_reserved", "allocations", "blocks"]
        lines += table(["Plan", "Command"] + keys,
                       [[r["plan"], r["command"]] + [r["stats"][base][k] for k in keys]
                        for r in report["arena"] if base in r["stats"]])
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description="End-to-end benchmark of tuna builds.")
    parser.add_argument("--build", action="append", required=True, metavar="NAME=DIR",
                        help="CMake build directory; the first is the baseline")
    parser.add_argument("--reference", help="published binary used as an external control")
    parser.add_argument("--reference-sha256", help="required digest of the reference binary")
    parser.add_argument("--json", help="write every measurement to this file")
    parser.add_argument("--summary", help="append the Markdown report to this file")
    parser.add_argument("--budget", type=float, default=10, help="target seconds per command and plan")
    parser.add_argument("--max-rounds", type=int, default=200)
    parser.add_argument("--min-rounds", type=int, default=10)
    parser.add_argument("--only", help="only run plans whose name contains this text")
    parser.add_argument("--candidate", help="also measure the verified Linux amd64 package directory")
    parser.add_argument("--growth", action="store_true",
                        help="measure validate and status at 256, 1024 and 4096 tasks against the reference")
    options = parser.parse_args()
    if options.growth and not options.reference:
        parser.error("--growth requires --reference")
    if not sys.platform.startswith("linux"):
        parser.error("this benchmark only supports Linux")
    if not 2 <= options.min_rounds <= options.max_rounds:
        parser.error("need 2 <= --min-rounds <= --max-rounds")
    timer = shutil.which("time")
    if not timer:
        parser.error("GNU time is required")
    if options.reference and not options.reference_sha256:
        parser.error("--reference needs --reference-sha256")

    binaries, instrumented, details = {}, {}, {}
    for item in options.build:
        name, _, folder = item.partition("=")
        if not name or not folder or name == REFERENCE or name in binaries:
            parser.error("invalid --build: " + item)
        folder = os.path.abspath(folder)
        binaries[name] = os.path.join(folder, "tuna")
        instrumented[name] = os.path.join(folder, "tuna_test")
        details[name] = {"build": build_info(folder)}
    baseline = next(iter(binaries))
    if options.candidate:
        folder = os.path.abspath(options.candidate)
        with open(os.path.join(folder, "build.json"), encoding="utf-8") as f:
            record = json.load(f)
        filename = "tuna-dev-linux-amd64"
        binary = os.path.join(folder, filename)
        if ("package" in binaries or record["target"] != "linux-amd64" or record["filename"] != filename
                or record["builds"] != [file_sha256(binary)] * 2
                or record["commit"] != os.environ.get("GITHUB_SHA", record["commit"])):
            parser.error("invalid candidate or build record")
        binaries["package"] = binary
        details["package"] = {"package": record, "build": {"compiler": record["toolchain"]["compiler"],
                              "opt": record["optimization"], "lto": record["lto"]}}
    if options.reference:
        found = file_sha256(options.reference)
        if found != options.reference_sha256.lower():
            parser.error("the reference binary has SHA-256 " + found)
        binaries[REFERENCE] = os.path.abspath(options.reference)
        details[REFERENCE] = {}

    signal.signal(signal.SIGALRM, expired)
    home = os.getcwd()
    json_path = options.json and os.path.abspath(options.json)
    summary_path = options.summary and os.path.abspath(options.summary)
    disk = tempfile.mkdtemp(prefix="tuna-bench-")
    memory = tempfile.mkdtemp(prefix="tuna-bench-", dir="/dev/shm")
    report = {
        "started_at": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "growth": options.growth, "seed": SEED, "baseline": baseline, "machine": machine(),
        "storage": {"disk": filesystem(disk), "memory": filesystem(memory)},
        "binaries": details, "cells": [], "first_run": {}, "peak_rss": [], "rss_runs": 5,
        "rss_floor_kib": None, "arena": [], "failures": [],
    }

    def attempt(label, action):
        print(label, file=sys.stderr, flush=True)
        try:
            return action()
        except (Failure, OSError, ValueError, KeyError, TypeError) as error:
            report["failures"].append("%s: %s" % (label, error))
            print("FAILED: %s" % error, file=sys.stderr, flush=True)
            return None

    try:
        for name, path in binaries.items():
            details[name].update(sizes(path, disk), sha256=file_sha256(path))
        bench = Bench(binaries, disk, memory)
        floor_file = os.path.join(disk, "floor")
        subprocess.run([timer, "-f", "%M", "-o", floor_file, "/bin/true"], check=True)
        with open(floor_file) as f:
            report["rss_floor_kib"] = int(f.read().split()[-1])

        if not options.only and not options.growth:
            report["first_run"] = attempt("first runs", lambda: bench.first_runs(30)) or {}

        plans = growth_plans() if options.growth else PLANS
        for plan, generate, reads, writes, with_reference in plans:
            if options.only and options.only not in plan:
                continue
            names = [n for n in binaries if with_reference or n != REFERENCE]
            limits = (options.min_rounds, options.max_rounds, options.budget)
            if plan.startswith("scale"):
                limits = (options.min_rounds, min(30, options.max_rounds), 3 * options.budget)
            tasks, target = generate()
            commands = (["version"] if plan == "small-5" else []) + reads + writes
            for command in commands:
                workload = Workload(plan, command, tasks, target)
                label = "%s %s" % (plan, command)
                # Reads use the page cache either way, so only writes run on both.
                for place in ("disk", "memory") if workload.write else ("disk",):
                    cell = attempt("%s (%s)" % (label, place),
                                   lambda: bench.cell(workload, names, place, limits))
                    if cell:
                        report["cells"].append(cell)
                if options.growth:
                    # Only interleaved full CLI calls are timed in this series.
                    continue
                rss = attempt(label + " peak RSS", lambda: {
                    n: bench.peak_rss(workload, n, timer, report["rss_runs"]) for n in names})
                if rss:
                    report["peak_rss"].append({"plan": plan, "command": command, "kib": rss})
                stats = attempt(label + " arena", lambda: {
                    n: bench.arena(workload, instrumented[n]) for n in names if n in instrumented})
                if stats:
                    report["arena"].append({"plan": plan, "command": command, "stats": stats})
        if not report["cells"]:
            report["failures"].append("nothing was measured")
    finally:
        os.chdir(home)
        shutil.rmtree(disk, True)
        shutil.rmtree(memory, True)
        if json_path:
            with open(json_path, "w") as f:
                json.dump(report, f, indent=1)
                f.write("\n")
    text = render(report)
    print(text)
    if summary_path:
        with open(summary_path, "a") as f:
            f.write(text)
    return 1 if report["failures"] else 0


if __name__ == "__main__":
    sys.exit(main())
