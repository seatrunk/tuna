#!/usr/bin/env python3
"""Exercise the instrumented binary at allocation and persistence boundaries.

Run with python3 tests/faults.py PATH_TO_TUNA_TEST.
"""

import json
import os
import signal
import subprocess
import sys
import unittest

sys.dont_write_bytecode = True
import contract
from contract import plan, spec, task


BEFORE = ("stat", "open", "read", "lock_open", "lock_acquire", "lock_held",
          "temp_create", "temp_write", "temp_short_write", "temp_mode",
          "temp_sync", "temp_close", "rename")
AFTER = ("after_rename", "directory_sync", "stdout_write")
POINTS = ("alloc", "lock_metadata") + BEFORE + AFTER
if sys.platform == "darwin":
    POINTS += ("lock_enoent",)
CRASH_EXIT = 86
VISIBLE = b"replacement already visible"


class Instrumented(contract.Case):
    def invoke(self, args, **env):
        return self.run_tuna([*args, "--tasks", self.tasks], env=env)

    def measured(self, args, **env):
        """Diagnostics precede the final instrumentation line, even on failure."""
        result = self.invoke(args, TUNA_STATS="1", **env)
        lines = result.err.splitlines(keepends=True)
        self.assertTrue(lines, "no statistics; supply the instrumented test binary")
        self.assertNotRegex(result.err, rb"AddressSanitizer|LeakSanitizer|UndefinedBehaviorSanitizer|runtime error:")
        self.assertTrue(lines[-1].startswith(b'{"requested":'), result.err[:1000])
        stats = json.loads(lines[-1])
        self.assertEqual(set(POINTS), set(stats["faults"]))
        timings = stats["timings_ns"]
        for field in ("lock_wait", "read", "parse", "structural", "state", "query",
                      "response", "plan_stream", "persistence", "processing", "serialization"):
            self.assertIs(type(timings[field]), int, field)
            self.assertGreaterEqual(timings[field], 0, field)
        self.assertEqual(timings["processing"],
                         sum(timings[k] for k in ("parse", "structural", "state", "query")))
        self.assertEqual(timings["serialization"], timings["response"] + timings["plan_stream"])
        self.assertLessEqual(timings["query"], timings["response"])
        self.assertLessEqual(timings["plan_stream"], timings["persistence"])
        self.assertGreaterEqual(stats["used"], stats["requested"])
        self.assertGreaterEqual(stats["peak_reserved"], stats["reserved"])
        self.assertGreaterEqual(stats["faults"]["alloc"], stats["allocations"])
        self.assertGreaterEqual(stats["allocations"], stats["blocks"])
        return result._replace(err=b"".join(lines[:-1])), stats

    def snapshot(self):
        info = os.stat(self.tasks)
        return self.read(), info.st_mtime_ns, info.st_ino

    def temporaries(self):
        return [os.path.join(self.dir, name) for name in os.listdir(self.dir) if name.startswith(".tuna-")]

    def assert_partial(self, prefix, complete):
        self.assertGreater(len(prefix), 0)
        self.assertLess(len(prefix), len(complete))
        self.assertTrue(complete.startswith(prefix))


class Faults(Instrumented):
    def test_expanded_plan_must_remain_readable(self):
        # A compact value grows beyond two writer buffers from indentation
        # alone. The canonical byte count includes the terminating newline.
        nested = "leaf"
        for _ in range(100):
            nested = [nested]
        initial = plan(task("A", status="running"), metadata=nested)
        compact = json.dumps(initial, separators=(",", ":")).encode("utf-8")
        committed = plan(task("A", status="done"), metadata=nested)
        canonical = contract.canonical(committed)
        self.assertLess(len(compact), 8192)
        self.assertGreater(len(canonical), 16384)
        self.write(self.tasks, compact)
        before = self.snapshot()
        args = ("record", "A", "--success")
        for limit in (8192, len(canonical) - 1):
            with self.subTest(limit=limit):
                result, stats = self.measured(args, TUNA_TEST_PLAN_LIMIT=str(limit))
                self.assertEqual((2, b""), (result.code, result.out))
                self.assertIn(b"canonical plan exceeds input size limit", result.err)
                self.assertEqual(before, self.snapshot())
                self.assertEqual([], self.temporaries())
                self.assertGreater(stats["faults"]["temp_write"], 0)
                self.assertEqual(1, stats["faults"]["temp_close"])
                for name in ("temp_sync", "rename", "after_rename", "stdout_write"):
                    self.assertEqual(0, stats["faults"][name], name)

        limit = str(len(canonical))
        result, stats = self.measured(args, TUNA_TEST_PLAN_LIMIT=limit)
        self.assertEqual((0, b""), (result.code, result.err))
        self.assertEqual(1, stats["faults"]["rename"])
        self.assertEqual(canonical, self.read())
        self.assertEqual([], self.temporaries())
        result = self.invoke(("status",), TUNA_TEST_PLAN_LIMIT=limit)
        self.assertEqual((0, b""), (result.code, result.err))
        self.assertEqual(committed["tasks"], json.loads(result.out)["data"]["tasks"])
        result = self.invoke(("status",), TUNA_TEST_PLAN_LIMIT=str(len(canonical) - 1))
        self.assertEqual((2, b""), (result.code, result.out))
        self.assertIn(b"input exceeds size limit", result.err)

    @unittest.skipUnless(os.name == "posix" and os.geteuid() == 0, "needs chown on temporary fixtures")
    def test_foreign_owner_is_not_replaced(self):
        self.write(self.tasks, plan(task("A")))
        try:
            os.chown(self.tasks, 65534, -1)
        except PermissionError:
            self.skipTest("cannot change the temporary file's owner")
        try:
            before = self.snapshot()
            self.assertEqual(0, self.invoke(("status",)).code)
            result = self.invoke(("start", "A"))
            self.assertEqual((2, b""), (result.code, result.out))
            self.assertIn(b"different user", result.err)
            self.assertEqual(before, self.snapshot())
            self.assertEqual(65534, os.stat(self.tasks).st_uid)
            self.assertFalse(os.path.exists(self.lock))
            self.assertEqual([], self.temporaries())
        finally:
            os.chown(self.tasks, os.geteuid(), -1)

    def test_timing_boundaries(self):
        self.write(self.tasks, plan(task("A", title="x" * 32768)))
        result, stats = self.measured(("status",))
        self.assertEqual((0, b""), (result.code, result.err))
        times = stats["timings_ns"]
        for name in ("lock_wait", "state", "plan_stream", "persistence"):
            self.assertEqual(0, times[name], name)
        for name in ("read", "processing", "serialization", "query"):
            self.assertGreater(times[name], 0, name)

        result, stats = self.measured(("start", "A"))
        self.assertEqual((0, b""), (result.code, result.err))
        times = stats["timings_ns"]
        for name in ("query", "structural"):
            self.assertEqual(0, times[name], name)
        for name in ("lock_wait", "processing", "plan_stream", "persistence"):
            self.assertGreater(times[name], 0, name)

        for _ in range(2):
            result, stats = self.measured(("record", "A", "--success"))
            self.assertEqual((0, b""), (result.code, result.err))
        # The second success is idempotent, so no file serialization is timed.
        self.assertEqual(0, stats["timings_ns"]["persistence"])
        self.assertEqual(0, stats["timings_ns"]["plan_stream"])

    @unittest.skipUnless(os.name == "posix", "uses flock")
    def test_lock_wait_includes_contention(self):
        import fcntl
        self.write(self.tasks, plan(task("A")))
        with open(self.lock, "wb") as holder:
            fcntl.flock(holder, fcntl.LOCK_EX | fcntl.LOCK_NB)
            result, stats = self.measured(("start", "A"))
        self.assertEqual((1, b""), (result.code, result.err))
        self.assertEqual("LOCK_TIMEOUT", json.loads(result.out)["errors"][0]["code"])
        self.assertGreaterEqual(stats["timings_ns"]["lock_wait"], 1_900_000_000)
        self.assertEqual(0, stats["timings_ns"]["processing"])
        self.assertEqual(0, stats["timings_ns"]["persistence"])

    @unittest.skipUnless(sys.platform == "darwin", "Darwin concurrent sentinel creation")
    def test_lock_enoent_reopens_only_an_existing_safe_sentinel(self):
        args = ("record", "A", "--success")
        self.write(self.tasks, plan(task("A", status="running")))
        self.write(self.lock, b"other writer")
        sentinel = os.stat(self.lock)
        result, stats = self.measured(args, TUNA_FAIL="lock_enoent")
        self.assertEqual((0, b""), (result.code, result.err))
        self.assertEqual(1, stats["faults"]["lock_enoent"])
        self.assertEqual(1, stats["faults"]["lock_held"])
        self.assertTrue(os.path.samestat(sentinel, os.stat(self.lock)))
        self.assertEqual(plan(task("A", status="done")), self.load())

        for kind in ("missing", "symlink", "hardlink"):
            with self.subTest(kind=kind):
                self.setup_plan(task("A", status="running"))
                before = self.snapshot()
                other = os.path.join(self.dir, "other")
                self.write(other, b"untouched")
                if kind == "symlink":
                    os.symlink(other, self.lock)
                elif kind == "hardlink":
                    os.link(other, self.lock)
                result, stats = self.measured(args, TUNA_FAIL="lock_enoent")
                self.assertEqual((2, b""), (result.code, result.out))
                self.assertIn(b"tasks.lock", result.err)
                self.assertEqual(1, stats["faults"]["lock_enoent"])
                self.assertEqual(0, stats["faults"]["lock_acquire"])
                self.assertEqual(before, self.snapshot())
                self.assertEqual(b"untouched", self.read(other))
                if kind == "missing":
                    self.assertFalse(os.path.lexists(self.lock))

    def test_every_allocation(self):
        # Size each sweep from the exact code path in this build. Resize
        # attempts and isolated arenas can change the number of fault hooks.
        good = plan(task("A", depends_on=["B", "C"], files_scope=["./x//a", "y/"], title="abc"),
                    task("B", status="done"), task("C", status="done"),
                    task("D", status="running", files_scope=["./z//", "d/file"]),
                    extra={"a": [1, 2]})
        bad = plan(task("A", depends_on=["B", "missing", "unknown", "missing"],
                        files_scope=["./d//", None, 2], tier="invalid", verification="true"),
                   task("B", depends_on=["A"], attempts=-1),
                   task("C", files_scope=["d/x"], verification="TODO", max_attempts=0),
                   task("C", files_scope=["d/x"], verification="TBD"))
        conflict = plan(task("A", files_scope=["./d//", "f"]),
                        task("B", status="running", files_scope=["f", "d/x"]))
        blocked = plan(task("K", status="blocked", attempts=3, blocked_reason="old",
                            reopen_history=[{"retained": [1, 2]}]))
        cases = [
            (good, ("validate", "--spec", self.spec), 0),
            (good, ("next",), 0),
            (bad, ("status",), 1),
            (good, ("start", "A"), 0),
            (conflict, ("start", "A"), 1),
            (blocked, ("record", "K", "--reopen", "--reason", "\u65e5 \U0001f41f",
                       "--extra-attempts", "2"), 0),
        ]
        self.write(self.spec, spec())
        for document, args, expected in cases:
            self.write(self.tasks, document)
            original = self.read()
            baseline, stats = self.measured(args)
            self.assertEqual((expected, b""), (baseline.code, baseline.err), args)
            self.assertIs(json.loads(baseline.out)["ok"], expected == 0)
            count = stats["faults"]["alloc"]
            self.assertGreater(count, 0)
            self.assertLess(count, 512, "unexpectedly large allocation count for a tiny document")
            self.write(self.tasks, original)
            before = self.snapshot()
            for occurrence in range(1, count + 1):
                with self.subTest(command=args[0], baseline=expected, allocation=occurrence):
                    result, failed = self.measured(args, TUNA_FAIL="alloc:%d" % occurrence)
                    self.assertGreaterEqual(failed["faults"]["alloc"], occurrence)
                    self.assertEqual(2, result.code, (result.err, result.out[:500]))
                    self.assertEqual(b"", result.out)
                    self.assertTrue(result.err.strip())
                    self.assertEqual(0, failed["faults"]["rename"])
                    self.assertEqual(before, self.snapshot())
                    self.assertEqual([], self.temporaries())
            # The next occurrence must be beyond the end of the run.
            restored, retry = self.measured(args, TUNA_FAIL="alloc:%d" % (count + 1))
            self.assertEqual((expected, b""), (restored.code, restored.err), args)
            self.assertEqual(count, retry["faults"]["alloc"])
            self.assertEqual([], self.temporaries())

    def test_read_only_failures(self):
        self.write(self.tasks, plan(task("A", note="x" * 25000)))
        self.write(self.spec, spec())
        before = self.snapshot()
        for args in (("validate", "--spec", self.spec), ("next",), ("status",)):
            baseline, stats = self.measured(args)
            self.assertEqual((0, b""), (baseline.code, baseline.err))
            if args[0] == "validate":
                self.assertEqual(2, stats["faults"]["open"])
            else:
                self.assertGreater(stats["faults"]["stdout_write"], 1)
            for point in ("stat", "open", "read", "stdout_write"):
                count = stats["faults"][point]
                self.assertGreater(count, 0)
                for n in range(1, count + 1):
                    with self.subTest(command=args[0], point=point, occurrence=n):
                        failed, got = self.measured(args, TUNA_FAIL="%s:%d" % (point, n))
                        self.assertEqual(2, failed.code, failed.err)
                        self.assertEqual(n, got["faults"][point])
                        self.assertTrue(failed.err.strip())
                        self.assertNotIn(VISIBLE, failed.err)
                        if point == "stdout_write" and n > 1:
                            self.assert_partial(failed.out, baseline.out)
                        else:
                            self.assertEqual(b"", failed.out)
                        self.assertEqual(before, self.snapshot())
                        self.assertFalse(os.path.exists(self.lock))
                        self.assertEqual([], self.temporaries())

    def test_small_arena(self):
        self.write(self.tasks, plan(*(task("T%d" % i, note={"k": [1, None]}) for i in range(9))))
        result, stats = self.measured(("status",))
        self.assertEqual((0, b""), (result.code, result.err))
        self.assertGreater(stats["requested"], 0)
        self.assertGreater(stats["blocks"], 0)
        self.assertLessEqual(stats["peak_reserved"], 256 * 1024)


class Transactions(Instrumented):
    """Use a deterministic transition so every persisted byte can be checked."""

    def setUp(self):
        super().setUp()
        name = "K \u00e7 \U0001f41f"
        reason = "retry \u65e5\u672c \U0001f41f \"quoted\"\nline two"
        payload = {"exact": 123456789012345678901234567890, "s": "\u65e5\U0001f41f" * 4000}
        self.args = ("record", name, "--fail", "--reason", reason)
        self.old = task(name, status="running", started_at=contract.OLD_STAMP, payload=payload)
        self.new = task(name, status="blocked", attempts=1, tier="medium",
                        last_error=reason, blocked_reason=reason, payload=payload)
        self.initial = plan(self.old, max_attempts=1, extra={"preserve": [None, "x"]})
        self.committed = plan(self.new, max_attempts=1, extra=self.initial["extra"])
        self.write(self.tasks, self.initial)
        self.original = self.read()
        result, stats = self.measured(self.args)
        self.assertEqual((0, b""), (result.code, result.err))
        self.assertEqual(dict(self.new, escalate=True), json.loads(result.out)["data"])
        self.assertEqual(self.committed, self.load())
        self.changed = self.read()
        self.output = result.out
        self.counts = stats["faults"]
        for point in POINTS:
            self.assertGreater(self.counts[point], 0, point)
        self.assertGreaterEqual(self.counts["temp_write"], 3)
        self.assertEqual(self.counts["temp_write"], self.counts["temp_short_write"])
        self.assertGreaterEqual(self.counts["stdout_write"], 3)
        self.assertEqual(2, self.counts["open"])
        self.assertEqual([], self.temporaries())
        self.write(self.tasks, self.original)

    def test_handled_failures_and_short_writes(self):
        for point in BEFORE + AFTER:
            for n in range(1, self.counts[point] + 1):
                with self.subTest(point=point, occurrence=n):
                    self.write(self.tasks, self.original)
                    before = self.snapshot()
                    result, stats = self.measured(self.args, TUNA_FAIL="%s:%d" % (point, n))
                    self.assertEqual(2, result.code, result.err)
                    self.assertTrue(result.err.strip())
                    self.assertEqual(n, stats["faults"][point])
                    if point == "stdout_write" and n > 1:
                        self.assert_partial(result.out, self.output)
                    else:
                        self.assertEqual(b"", result.out)
                    if point == "temp_short_write":
                        self.assertIn(b"short write", result.err)
                    if point in BEFORE:
                        self.assertNotIn(VISIBLE, result.err)
                        self.assertEqual(0, stats["faults"]["after_rename"])
                        self.assertEqual(before, self.snapshot())
                    else:
                        self.assertIn(VISIBLE, result.err)
                        self.assertEqual(self.changed, self.read())
                        self.assertEqual(self.committed, self.load())
                    self.assertEqual([], self.temporaries())

    def test_metadata_is_advisory(self):
        self.write(self.lock, b"old metadata\n")
        result, stats = self.measured(self.args, TUNA_FAIL="lock_metadata")
        self.assertEqual((0, b""), (result.code, result.err))
        self.assertEqual(1, stats["faults"]["lock_held"])
        self.assertEqual(self.output, result.out)
        self.assertEqual(self.changed, self.read())
        self.assertEqual(b"old metadata\n", self.read(self.lock))

    def test_crash_boundaries_and_recovery(self):
        injections = [(point, n, None) for point in POINTS
                      for n in range(1, (1 if point == "alloc" else self.counts[point]) + 1)]
        # Interrupt cleanup of a partially written snapshot as well.
        injections.append(("temp_close", 1, "temp_short_write:2"))
        for point, n, failure in injections:
            with self.subTest(point=point, occurrence=n, failure=failure):
                self.fresh()
                self.write(self.tasks, self.original)
                before = self.snapshot()
                env = {"TUNA_CRASH": "%s:%d" % (point, n)}
                if failure:
                    env["TUNA_FAIL"] = failure
                result = self.invoke(self.args, **env)
                self.assertEqual(CRASH_EXIT, result.code, result.err)
                self.assertEqual(b"", result.err)
                if point == "stdout_write" and n > 1:
                    self.assert_partial(result.out, self.output)
                else:
                    self.assertEqual(b"", result.out)
                committed = point in AFTER
                if committed:
                    self.assertEqual(self.changed, self.read())
                    self.assertEqual([], self.temporaries())
                else:
                    self.assertEqual(before, self.snapshot())
                # A crash can strand a private temporary. Readers and a
                # subsequent writer must ignore it, even when incomplete.
                leftovers = self.temporaries()
                self.assertLessEqual(len(leftovers), 1)
                if leftovers:
                    prefix = self.read(leftovers[0])
                    self.assertTrue(self.changed.startswith(prefix))
                    if failure:
                        self.assert_partial(prefix, self.changed)
                snapshot = self.on(0, "status")[0]
                self.assertEqual([self.new if committed else self.old], snapshot["tasks"])
                if committed:
                    errors = self.on(1, *self.args)[1]
                    self.assertEqual(["INVALID_TRANSITION"], [e["code"] for e in errors])
                else:
                    self.assertEqual(dict(self.new, escalate=True), self.on(0, *self.args)[0])
                self.assertEqual(self.changed, self.read())
                self.assertEqual(self.committed, self.load())
                self.assertTrue(set(self.temporaries()) <= set(leftovers))

    def test_closed_output_pipe_after_commit(self):
        read_fd, write_fd = os.pipe()
        os.close(read_fd)
        try:
            result = subprocess.run([contract.TUNA, *self.args, "--tasks", self.tasks],
                                    cwd=self.dir, stdin=subprocess.DEVNULL, stdout=write_fd,
                                    stderr=subprocess.PIPE, timeout=contract.TIMEOUT)
        finally:
            os.close(write_fd)
        self.assertEqual(2, result.returncode, result.stderr)
        self.assertIn(b"write stdout", result.stderr)
        self.assertIn(VISIBLE, result.stderr)
        self.assertEqual(self.changed, self.read())
        self.assertEqual([], self.temporaries())

    @unittest.skipUnless(os.name == "posix" and hasattr(signal, "SIGXFSZ"), "POSIX file size limit")
    def test_real_partial_write_at_file_limit(self):
        import resource

        def limit_file():
            signal.signal(signal.SIGXFSZ, signal.SIG_IGN)
            resource.setrlimit(resource.RLIMIT_FSIZE, (4096, 4096))

        before = self.snapshot()
        result = subprocess.run([contract.TUNA, *self.args, "--tasks", self.tasks],
                                cwd=self.dir, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, timeout=contract.TIMEOUT, preexec_fn=limit_file)
        self.assertEqual((2, b""), (result.returncode, result.stdout), result.stderr)
        self.assertIn(b"write", result.stderr)
        self.assertEqual(before, self.snapshot())
        self.assertEqual([], self.temporaries())


if __name__ == "__main__":
    if len(sys.argv) < 2:
        raise SystemExit("usage: faults.py PATH_TO_TUNA_TEST")
    contract.TUNA = os.path.abspath(sys.argv.pop(1))
    for key in ("TUNA_ROOT", "TUNA_HOLD_MS", "TUNA_FAIL", "TUNA_CRASH", "TUNA_STATS", "TUNA_TEST_PLAN_LIMIT"):
        os.environ.pop(key, None)
    unittest.main()
