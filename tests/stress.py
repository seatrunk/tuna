#!/usr/bin/env python3
"""Real-process contention, snapshot visibility and graph regressions.

Run with python3 tests/stress.py PATH_TO_TUNA_TEST.
"""

import collections
import concurrent.futures
import contextlib
import json
import os
import posixpath
import random
import subprocess
import sys
import threading
import time
import unittest

sys.dont_write_bytecode = True
import contract
from contract import plan, task


def parallel(items, worker):
    """Start independent commands together and propagate every worker error."""
    gate = threading.Barrier(len(items), timeout=30)

    def synchronized(item):
        gate.wait()
        return worker(item)

    with concurrent.futures.ThreadPoolExecutor(max_workers=len(items)) as pool:
        return list(pool.map(synchronized, items))


@contextlib.contextmanager
def windows_handle(path, sharing, access=0x80000000, flags=0x80):
    """Hold a Windows file or directory handle with explicit sharing rights."""
    import ctypes
    from ctypes import wintypes
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    create = kernel.CreateFileW
    create.argtypes = [wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD,
                       wintypes.LPVOID, wintypes.DWORD, wintypes.DWORD, wintypes.HANDLE]
    create.restype = wintypes.HANDLE
    close = kernel.CloseHandle
    close.argtypes = [wintypes.HANDLE]
    close.restype = wintypes.BOOL
    handle = create(path, access, sharing, None, 3, flags, None)
    if handle == ctypes.c_void_p(-1).value:
        raise ctypes.WinError(ctypes.get_last_error())
    try:
        yield
    finally:
        if not close(handle):
            raise ctypes.WinError(ctypes.get_last_error())


class Processes(contract.Case):
    def setUp(self):
        super().setUp()
        self.dir = os.path.join(self.dir, "state \u00e7 \u65e5\u672c \U0001f41f")
        os.mkdir(self.dir)
        self.tasks = os.path.join(self.dir, "tasks.json")
        self.lock = os.path.join(self.dir, "tasks.lock")
        self.name = "task \u00e7 \u65e5 \U0001f41f"

    def invoke(self, *args, **env):
        return contract.execute(contract.TUNA, [*args, "--tasks", self.tasks], self.dir, env)

    def spawn(self, *args, cwd=None, **env):
        proc = subprocess.Popen(
            [contract.TUNA, *args, "--tasks", self.tasks], cwd=cwd or self.dir,
            env=dict(os.environ, **env), stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        self.addCleanup(self.reap, proc)
        return proc

    @staticmethod
    def reap(proc):
        if proc.poll() is None:
            proc.kill()
        if not proc.stdout.closed or not proc.stderr.closed:
            proc.communicate(timeout=10)

    @staticmethod
    def finish(proc):
        out, err = proc.communicate(timeout=contract.TIMEOUT)
        return contract.Result(proc.returncode, out, err)

    def wait_for(self, proc, condition, description):
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            if condition():
                return
            if proc.poll() is not None:
                self.fail("Process exited before %s: %r" % (description, self.finish(proc)))
            time.sleep(0.005)
        self.fail("Process did not reach %s" % description)

    def wait_locked(self, proc):
        prefix = ("pid=%d timestamp=" % proc.pid).encode("ascii")

        def acquired():
            try:
                line = self.read(self.lock)
            except (FileNotFoundError, PermissionError):
                return False
            return line.startswith(prefix) and line.endswith(b"Z\n")

        self.wait_for(proc, acquired, "lock metadata")

    def envelope(self, result, command, allowed=(0,)):
        label = "exit %d, stdout %r, stderr %r" % (result.code, result.out[:500], result.err[:500])
        self.assertIn(result.code, allowed, label)
        self.assertEqual(b"", result.err, label)
        response = json.loads(result.out.decode("utf-8"))
        self.assertEqual(command, response["command"])
        self.assertIs(response["ok"], result.code == 0)
        if result.code == 0:
            self.assertEqual([], response["errors"])
        else:
            self.assertIsNone(response["data"])
            self.assertEqual(1, len(response["errors"]))
        return response

    def clean_directory(self):
        self.assertEqual(["tasks.json", "tasks.lock"], sorted(os.listdir(self.dir)))

    def test_one_start_and_one_failure(self):
        original = task(self.name, metadata={"number": 123456789012345678901234567890})
        rounds = int(os.environ.get("TUNA_STRESS_ROUNDS", "20"))
        self.assertGreater(rounds, 0)
        for iteration in range(rounds + 1):
            command = "start" if iteration < rounds else "record"
            if command == "start":
                self.write(self.tasks, plan(original))

            def contender(i):
                args = [command, self.name]
                if command == "record":
                    args += ["--fail", "--reason", "failure %d" % i]
                return self.invoke(*args, TUNA_HOLD_MS="15" if iteration == 0 else "0")

            results = parallel(range(20), contender)
            winners = []
            for i, result in enumerate(results):
                response = self.envelope(result, command, (0, 1))
                if response["ok"]:
                    winners.append((i, response["data"]))
                else:
                    error = response["errors"][0]
                    self.assertIn(error["code"], ("INVALID_TRANSITION", "LOCK_TIMEOUT"))
                    if error["code"] == "INVALID_TRANSITION":
                        self.assertEqual(self.name, error["task_id"])
            self.assertEqual(1, len(winners), (command, iteration))
            winner, data = winners[0]
            if command == "start":
                self.recent(data["started_at"])
                expected = dict(original, status="running", started_at=data["started_at"])
            else:
                self.assertIs(data.pop("escalate"), False)
                expected = dict(original, status="pending", attempts=1, tier="medium",
                                last_error="failure %d" % winner)
            self.assertEqual(expected, data)
            self.assertEqual(plan(expected), self.load())
            self.clean_directory()

    def test_root_and_file_cannot_both_start(self):
        for root in (".", "./", "././", ".//."):
            with self.subTest(root=root):
                self.assert_root_race(root)

    @unittest.skipUnless(sys.platform == "darwin", "Darwin concurrent sentinel creation")
    def test_macos_concurrent_first_lock_open(self):
        for iteration in range(30):
            with self.subTest(iteration=iteration):
                self.fresh()
                self.assertFalse(os.path.lexists(self.lock))
                self.assert_root_race(".")

    def assert_root_race(self, root):
        rows = [task("root", files_scope=[root]), task("file", files_scope=["!first/a.c"])]
        self.write(self.tasks, plan(*rows))
        results = parallel(rows, lambda row: self.invoke("start", row["id"], TUNA_HOLD_MS="15"))
        responses = [self.envelope(result, "start", (0, 1)) for result in results]
        self.assertEqual(1, sum(response["ok"] for response in responses))
        winner = 0 if responses[0]["ok"] else 1
        loser = 1 - winner
        error = responses[loser]["errors"][0]
        self.assertEqual(("SCOPE_COLLISION", rows[loser]["id"]), (error["code"], error["task_id"]))
        data = responses[winner]["data"]
        self.recent(data["started_at"])
        rows[winner].update(status="running", started_at=data["started_at"])
        self.assertEqual(rows[winner], data)
        self.assertEqual(plan(*rows), self.load())
        self.clean_directory()

    def test_readers_see_a_serial_history(self):
        # Keep concurrency bounded on small native and sanitizer runners.
        # Each read starts a new process and consumes a multi-buffer response.
        writers, readers, rounds = 6, 12, 12
        before = [task("T%d" % i, status="running", started_at=contract.OLD_STAMP,
                       note=("\u65e5\U0001f41f" * 512) + str(i)) for i in range(writers)]
        reasons = ["retry \u00e9 %d" % i for i in range(writers)]
        after = [dict(t, status="pending", attempts=1, tier="medium", last_error=reasons[i])
                 for i, t in enumerate(before)]
        for t in after:
            del t["started_at"]
        self.write(self.tasks, plan(*before, tag={"opaque": [None, 42]}))

        def worker(index):
            if index < writers:
                result = self.invoke("record", before[index]["id"], "--fail",
                                     "--reason", reasons[index], TUNA_HOLD_MS="25")
                response = self.envelope(result, "record")
                self.assertEqual(dict(after[index], escalate=False), response["data"])
                return []
            snapshots = []
            for _ in range(rounds):
                state = self.envelope(self.invoke("status"), "status")["data"]
                changed = frozenset(i for i, row in enumerate(state["tasks"]) if row["status"] == "pending")
                expected = [after[i] if i in changed else before[i] for i in range(writers)]
                self.assertEqual(expected, state["tasks"])
                self.assertEqual(dict(total=writers, pending=len(changed), running=writers - len(changed),
                                      in_review=0, done=0, blocked=0), state["counts"])
                self.assertEqual([], state["blocked_tasks"])
                self.assertEqual([], state["stalled_tasks"])
                self.assertIs(state["complete"], False)
                if snapshots:
                    self.assertTrue(snapshots[-1] <= changed, "a committed update disappeared")
                snapshots.append(changed)
            return snapshots

        runs = parallel(range(writers + readers), worker)
        observed = [snapshot for run in runs for snapshot in run]
        self.assertEqual(readers * rounds, len(observed))
        # No two snapshots can disagree on which update happened first.
        observed.sort(key=len)
        for earlier, later in zip(observed, observed[1:]):
            self.assertTrue(earlier <= later, (earlier, later))
        self.assertEqual(plan(*after, tag={"opaque": [None, 42]}), self.load())
        self.clean_directory()

    def test_timeout_unlocked_reads_and_process_death(self):
        row = task(self.name)
        self.write(self.tasks, plan(row))
        initial = self.read()
        holder = self.spawn("start", self.name, TUNA_HOLD_MS="60000")
        self.wait_locked(holder)
        sentinel = self.read(self.lock)
        self.assertEqual([row], self.on(0, "next")[0]["ready"])
        self.assertEqual([row], self.on(0, "status")[0]["tasks"])
        start = time.monotonic()
        errors = self.on(1, "start", self.name)[1]
        self.assertGreaterEqual(time.monotonic() - start, 1.8)
        self.assertEqual([("LOCK_TIMEOUT", "")], [(e["code"], e["task_id"]) for e in errors])
        self.assertIn("tasks.lock", errors[0]["message"])
        self.assertEqual(sentinel, self.read(self.lock))
        self.assertEqual(initial, self.read())
        holder.kill()
        killed = self.finish(holder)
        self.assertNotEqual(0, killed.code)
        self.assertEqual(b"", killed.out)
        self.assertEqual(initial, self.read())
        self.assertEqual(sentinel, self.read(self.lock))
        winner = self.on(0, "start", self.name)[0]
        self.assertEqual("running", winner["status"])
        self.assertEqual(plan(winner), self.load())
        self.assertNotEqual(sentinel, self.read(self.lock))
        self.clean_directory()

    def test_writer_reads_again_under_lock(self):
        self.write(self.tasks, plan(task("A")))
        incoming = os.path.join(self.dir, "incoming.json")
        self.write(incoming, plan(task("A", status="done"), source="replacement"))
        expected = self.read(incoming)
        writer = self.spawn("start", "A", TUNA_HOLD_MS="750")
        self.wait_locked(writer)
        os.replace(incoming, self.tasks)
        response = self.envelope(self.finish(writer), "start", (1,))
        self.assertEqual("INVALID_TRANSITION", response["errors"][0]["code"])
        self.assertEqual(expected, self.read())
        self.clean_directory()

    @unittest.skipUnless(os.name == "nt", "Win32 directory share modes")
    def test_windows_parent_is_pinned(self):
        self.write(self.tasks, plan(task("A")))
        moved = self.dir + "-moved"
        # Prove the directory is normally movable. Keep the child's working
        # directory elsewhere so its current-directory handle cannot mask a bug.
        os.rename(self.dir, moved)
        os.rename(moved, self.dir)
        delete = 0x00010000
        backup_semantics = 0x02000000
        with windows_handle(self.dir, 7, access=delete, flags=backup_semantics):
            pass
        writer = self.spawn("start", "A", cwd=self.base, TUNA_HOLD_MS="1500")
        self.wait_locked(writer)
        with self.assertRaises(OSError) as denied:
            with windows_handle(self.dir, 7, access=delete, flags=backup_semantics):
                pass
        self.assertIn(denied.exception.winerror, (5, 32))
        with self.assertRaises(OSError) as denied:
            os.rename(self.dir, moved)
        self.assertIn(denied.exception.winerror, (5, 32))
        self.assertFalse(os.path.exists(moved))
        response = self.envelope(self.finish(writer), "start")
        self.assertEqual(plan(response["data"]), self.load())
        with windows_handle(self.dir, 7, access=delete, flags=backup_semantics):
            pass
        self.clean_directory()

    @unittest.skipUnless(os.name == "posix", "uses directory descriptors")
    def test_posix_parent_swap_does_not_redirect_writer(self):
        self.write(self.tasks, plan(task("A")))
        writer = self.spawn("start", "A", cwd=self.base, TUNA_HOLD_MS="1000")
        self.wait_locked(writer)
        moved = self.dir + "-moved"
        os.rename(self.dir, moved)
        os.mkdir(self.dir)
        self.write(self.tasks, plan(task("A"), marker="different directory"))
        untouched = self.read()
        response = self.envelope(self.finish(writer), "start")
        self.assertEqual(untouched, self.read())
        self.assertEqual(["tasks.json"], os.listdir(self.dir))
        self.assertEqual(plan(response["data"]), self.load(os.path.join(moved, "tasks.json")))
        self.assertEqual(["tasks.json", "tasks.lock"], sorted(os.listdir(moved)))

    @unittest.skipUnless(os.name == "nt", "Win32 share modes")
    def test_windows_open_retry_and_deadline(self):
        self.write(self.tasks, plan(task("A")))
        original = self.read()
        with windows_handle(self.tasks, 0):
            start = time.monotonic()
            failed = self.invoke("start", "A")
            self.assertGreaterEqual(time.monotonic() - start, 0.85)
        self.assertEqual((2, b""), (failed.code, failed.out), failed.err)
        self.assertIn(b"open", failed.err)
        self.assertEqual(original, self.read())
        self.assertFalse(os.path.exists(self.lock))
        # Deny the second open after the initial preflight completed.
        writer = self.spawn("start", "A", TUNA_HOLD_MS="500")
        self.wait_locked(writer)
        with windows_handle(self.tasks, 0):
            time.sleep(0.65)
            self.assertIsNone(writer.poll())
        response = self.envelope(self.finish(writer), "start")
        self.assertEqual(plan(response["data"]), self.load())
        self.clean_directory()

    @unittest.skipUnless(os.name == "nt", "Win32 share modes")
    def test_windows_rename_retry_and_deadline(self):
        self.write(self.tasks, plan(task("A")))
        original = self.read()
        # Read/write sharing is permitted, delete sharing is denied.
        with windows_handle(self.tasks, 3):
            start = time.monotonic()
            failed = self.invoke("start", "A")
            self.assertGreaterEqual(time.monotonic() - start, 0.85)
        self.assertEqual((2, b""), (failed.code, failed.out), failed.err)
        for text in (b"rename", b".tuna-", b"tasks.json"):
            self.assertIn(text, failed.err)
        self.assertEqual(original, self.read())
        self.clean_directory()
        with windows_handle(self.tasks, 3):
            writer = self.spawn("start", "A")
            self.wait_for(writer, lambda: any(n.startswith(".tuna-") for n in os.listdir(self.dir)),
                          "temporary file creation")
            time.sleep(0.1)
            self.assertIsNone(writer.poll())
        response = self.envelope(self.finish(writer), "start")
        self.assertEqual(plan(response["data"]), self.load())
        self.clean_directory()


def reachable(rows):
    """Exhaustive oracle for small fixtures, independent of the C indexes."""
    edges = {row["id"]: row["depends_on"] for row in rows}
    visits = {}
    for start in edges:
        seen = set()
        stack = list(edges[start])
        while stack:
            name = stack.pop()
            if name not in seen:
                seen.add(name)
                stack.extend(edges[name])
        visits[start] = seen
    return visits


def expected_errors(rows):
    visits = reachable(rows)
    edges = {row["id"]: row["depends_on"] for row in rows}

    def shortest_cycle(start):
        queue = collections.deque([(start, [start])])
        seen = {start}
        while queue:
            node, path = queue.popleft()
            for dep in edges[node]:
                if dep == start:
                    return " -> ".join(path + [start])
                if dep not in seen and start in visits[dep]:
                    seen.add(dep)
                    queue.append((dep, path + [dep]))
        raise AssertionError("cycle not found")

    def paths(row):
        return [posixpath.normpath(p) + ("/" if p.endswith("/") else "") for p in row["files_scope"]]

    def collision(a, b):
        for x in paths(a):
            for y in paths(b):
                if (x in (".", "./") or y in (".", "./") or x == y or
                        (x.endswith("/") and y.startswith(x)) or (y.endswith("/") and x.startswith(y))):
                    return x, y
        return None

    emitted = set()
    errors = []
    for i, row in enumerate(rows):
        name = row["id"]
        if name in visits[name] and name not in emitted:
            emitted.update(n for n in visits[name] if name in visits[n])
            errors.append(("CYCLE_DETECTED", name, "dependency cycle: " + shortest_cycle(name)))
        if row["status"] == "done":
            continue
        for other in rows[i + 1:]:
            target = other["id"]
            if other["status"] == "done" or target in visits[name] or name in visits[target]:
                continue
            pair = collision(row, other)
            if pair:
                message = "scope collision: %s (%s) and %s (%s)" % (name, pair[0], target, pair[1])
                errors.append(("SCOPE_COLLISION", name, message))
    return errors


class Graphs(contract.Case):
    def test_blocker_boundaries_and_transitive_done(self):
        for size in (1, 63, 64, 65, 137):
            with self.subTest(blockers=size):
                rng = random.Random(147 + size)
                ids = ["K%d" % i for i in range(size)]
                rows = [task(k, status="blocked", depends_on=[ids[i - 1]] if i and i % 4 else [])
                        for i, k in enumerate(ids)]
                rows += [task("all", status="done", depends_on=ids[::-1] + ids[:3]),
                         task("half", status="done", depends_on=ids[::2]),
                         task("one", status="in_review", depends_on=[ids[-1]]),
                         task("P", depends_on=["all", "half", "one"]),
                         task("Q", depends_on=["all"]),
                         task("R", depends_on=["Q", "all"]),
                         task("S", depends_on=["P", "R", "one"]),
                         task("T", depends_on=["one", "one"]), task("independent")]
                for i in range(25):
                    deps = [rng.choice(rows)["id"] for _ in range(3)]
                    rows.append(task("X%d" % i, status=rng.choice(("pending", "done", "running")),
                                     depends_on=deps))
                rng.shuffle(rows)
                self.write(self.tasks, plan(*rows))
                visits = reachable(rows)
                statuses = {row["id"]: row["status"] for row in rows}
                blocked = [name for name, status in statuses.items() if status == "blocked"]
                expected = [{"task_id": name, "blocked_by": blocker}
                            for name, status in statuses.items() if status == "pending"
                            for blocker in blocked if blocker in visits[name]]
                state = self.unchanged(0, "status")[0]
                self.assertEqual(blocked, state["blocked_tasks"])
                self.assertEqual(expected, state["stalled_tasks"])
                self.assertEqual(rows, state["tasks"])
                expected_ready = [r for r in rows if r["status"] == "pending" and
                                  all(statuses[dep] == "done" for dep in r["depends_on"])]
                ready = self.unchanged(0, "next")[0]
                self.assertEqual(dict(ready=expected_ready, blocked_tasks=blocked), ready)
                self.assertIn("Q", [r["id"] for r in ready["ready"]])

    def test_mixed_cycles_and_directory_scopes(self):
        rng = random.Random(311)
        scopes = ["a/", "a//./f", "a/f", "a/f/", "./a/f/k", "a/b/", "a/b",
                  "a//b/z", "aa/", "aa/x", "a", "x\u0000y", "x", "\u65e5/", "\u65e5/u"]
        names = ["T%d" % i for i in range(32)]
        for trial in range(18):
            if trial == 12:
                scopes.extend([".", "./", ".//.", "././", "!first", ".hidden", ".../"])
            with self.subTest(trial=trial):
                rows = []
                for i, name in enumerate(names):
                    domain = names if trial % 2 else names[:i]
                    deps = [rng.choice(domain) for _ in range(rng.randrange(4))] if domain else []
                    rows.append(task(name, depends_on=deps, status=rng.choice(contract.STATUSES),
                                     files_scope=[rng.choice(scopes) for _ in range(3)]))
                rng.shuffle(rows)
                self.write(self.tasks, plan(*rows))
                expected = expected_errors(rows)
                errors = self.unchanged(int(bool(expected)), "next")[1]
                self.assertEqual(expected, [(e["code"], e["task_id"], e["message"]) for e in errors])

    def test_unknown_slots_survive_deduplication(self):
        self.write(self.tasks, plan(
            task("A", depends_on=["z", "B", "a", "z", "", "a", "B", "x", "z"],
                 files_scope=[False, "./src//", "src/"]),
            task("B", files_scope=["src/b"]),
            task("C", depends_on=["A", None], files_scope=["src/c"])))
        messages = [e["message"] for e in self.unchanged(1, "next")[1]]
        self.assertEqual(["unknown dependency: " + name for name in ("z", "a", "", "x")] + [
            "invalid files_scope path: false",
            "scope collision: A (src/) and C (src/c)",
            "depends_on entries must be strings"], messages)

    def test_busy_prefix_in_both_directions(self):
        rows = [task("child", files_scope=["tree/file"]), task("parent", files_scope=["other/"]),
                task("middle", status="done", depends_on=["child"]),
                task("active", status="running", depends_on=["middle"], files_scope=["tree/"]),
                task("review", status="in_review", depends_on=["parent"], files_scope=["other//x"]),
                task("unrelated", files_scope=["treehouse/file"])]
        self.write(self.tasks, plan(*rows))
        self.assertEqual([rows[-1]], self.unchanged(0, "next")[0]["ready"])

    def test_root_scope_diagnostics_in_input_order(self):
        rows = [task("A", files_scope=["./z//x", "././", ".//."]),
                task("Z", files_scope=["!first", "z/"]),
                task("B", files_scope=["b", "a", "a"]),
                task("C", files_scope=["../bad", "././/.", "./"]),
                task("D", files_scope=["."], status="done")]
        self.write(self.tasks, plan(*rows))
        expected = [
            ("SCOPE_COLLISION", "A", "scope collision: A (z/x) and Z (z/)"),
            ("SCOPE_COLLISION", "A", "scope collision: A (./) and B (b)"),
            ("SCOPE_COLLISION", "A", "scope collision: A (z/x) and C (.)"),
            ("SCOPE_COLLISION", "Z", "scope collision: Z (!first) and C (.)"),
            ("SCOPE_COLLISION", "B", "scope collision: B (b) and C (.)"),
            ("INVALID_PATH", "C", 'invalid files_scope path: "../bad"'),
        ]
        errors = self.unchanged(1, "next")[1]
        self.assertEqual(expected, [(e["code"], e["task_id"], e["message"]) for e in errors])

    def test_root_busy_in_both_directions(self):
        for a, b, left, right in (
                (["././", "."], ["!first", "z/"], "./", "!first"),
                (["./a//b", "z"], ["x", ".//.", "./"], "a/b", "."),
                (["./d//x", "."], ["!first", "d/"], "d/x", "d/"),
                (["."], ["./"], ".", "./")):
            for status in ("running", "in_review", "blocked", "done"):
                with self.subTest(a=a, b=b, status=status):
                    # The done intermediary makes the pair related during
                    # validation. Busy checks must still reject a reservation.
                    pending = task("P", files_scope=a)
                    middle = task("M", status="done", depends_on=["P"])
                    active = task("R", status=status, depends_on=["M"], files_scope=b)
                    self.write(self.tasks, plan(active, middle, pending))
                    self.write(self.spec, contract.spec())
                    self.unchanged(0, "validate", "--spec", self.spec)
                    data = self.unchanged(0, "next")[0]
                    if status in ("running", "in_review"):
                        self.assertEqual([], data["ready"])
                        errors = self.unchanged(1, "start", "P")[1]
                        message = 'task "P": scope "%s" collides with task "R" scope "%s"' % (left, right)
                        self.assertEqual([dict(code="SCOPE_COLLISION", task_id="P", message=message)], errors)
                    else:
                        self.assertEqual([pending], data["ready"])
                        self.on(0, "start", "P")

    def test_dense_graph_with_shared_directory(self):
        names = ["T%d" % i for i in range(384)]
        rows = [task(name, depends_on=names[:i], files_scope=["shared/", "shared/file"])
                for i, name in enumerate(names)]
        random.Random(98).shuffle(rows)
        self.write(self.tasks, plan(*rows))
        self.assertEqual(["T0"], [row["id"] for row in self.unchanged(0, "next")[0]["ready"]])

    def test_deep_graph_uses_linear_storage(self):
        count = 100000
        # Stream the fixture as well. A transitive bit matrix alone would
        # exceed one GiB, and all tasks deliberately share a directory.
        with open(self.tasks, "w", encoding="ascii", newline="\n") as out:
            out.write('{"spec_id":"S","tasks":[')
            for i in range(count):
                deps = ",".join('"T%d"' % j for j in range(i + 1, min(i + 3, count)))
                if i:
                    out.write(",")
                out.write('{"id":"T%d","depends_on":[%s],"files_scope":["s/","./s//x/"],'
                          '"verification":"make","status":"pending","tier":"low"}' % (i, deps))
            out.write("]}")
        result = self.run_tuna(["next", "--tasks", self.tasks], env={"TUNA_STATS": "1"})
        self.assertEqual(0, result.code, result.err[:500])
        stats = json.loads(result.err)
        self.assertLess(stats["peak_reserved"], 1 << 30)
        self.assertLess(stats["allocations"], count // 100)
        self.assertEqual(["T99999"], [t["id"] for t in json.loads(result.out)["data"]["ready"]])


if __name__ == "__main__":
    if len(sys.argv) < 2:
        raise SystemExit("usage: stress.py PATH_TO_TUNA_TEST")
    contract.TUNA = os.path.abspath(sys.argv.pop(1))
    for key in ("TUNA_ROOT", "TUNA_HOLD_MS", "TUNA_FAIL", "TUNA_CRASH", "TUNA_STATS", "TUNA_TEST_PLAN_LIMIT"):
        os.environ.pop(key, None)
    unittest.main()
