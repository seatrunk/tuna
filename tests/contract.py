#!/usr/bin/env python3
"""Black-box contract tests for the tuna command line.

Usage: python3 contract.py TUNA [--reference BINARY] [-v] [-k PATTERN]

With --reference, compare commands on isolated copies of the same directory.
Exit code, stdout and the resulting files must match after normalizing new
timestamps, directory names and version metadata. Tests for root scopes,
malformed UTF-8 and overflowing counters assert the v1.3.0 differences locally.
The text on stderr is not compared because it depends on the system.
"""

import argparse
import collections
import datetime
import json
import os
import platform
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest

TUNA = None
REFERENCE = None
TIMEOUT = 60
POSIX = os.name == "posix"
STAMP = re.compile(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z")
STATUSES = ("pending", "running", "in_review", "done", "blocked")
OLD_STAMP = "2020-01-02T03:04:05Z"

Result = collections.namedtuple("Result", "code out err")


def task(id, **fields):
    value = {
        "id": id,
        "depends_on": [],
        "files_scope": ["src/%s.c" % id],
        "verification": "make test",
        "status": "pending",
        "attempts": 0,
        "tier": "low",
    }
    value.update(fields)
    return {k: v for k, v in value.items() if v is not Ellipsis}


def plan(*tasks, **fields):
    value = {"spec_id": "SPEC-001", "tasks": list(tasks), "max_attempts": 3}
    value.update(fields)
    return {k: v for k, v in value.items() if v is not Ellipsis}


def spec(status="APPROVED", id="SPEC-001"):
    return "# Title\n\n- **Status:** %s\n- **ID:** %s\n\n## Body\n" % (status, id)


def canonical(value):
    return (json.dumps(value, indent=2, ensure_ascii=False) + "\n").encode("utf-8")


def tree(root):
    """Map each relative path to its content; the lock content is not compared."""
    found = {}
    for base, dirs, files in os.walk(root):
        for name in dirs:
            found[os.path.relpath(os.path.join(base, name), root)] = None
        for name in files:
            path = os.path.join(base, name)
            key = os.path.relpath(path, root)
            if name == "tasks.lock":
                found[key] = b"<lock>"
            else:
                with open(path, "rb") as f:
                    found[key] = f.read()
    return found


def execute(binary, args, cwd, env):
    full = {k: v for k, v in os.environ.items() if k.upper() != "TUNA_ROOT"}
    full.update(env)
    done = subprocess.run(
        [binary] + args, cwd=cwd, env=full, stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=TIMEOUT)
    return Result(done.returncode, done.stdout, done.stderr)


class Case(unittest.TestCase):
    maxDiff = 4000

    def setUp(self):
        self.base = os.path.realpath(tempfile.mkdtemp(prefix="tuna-contract-"))
        self.addCleanup(shutil.rmtree, self.base, True)
        self.count = 0
        self.fresh()

    def fresh(self):
        """Switch to a new empty directory."""
        self.count += 1
        self.dir = os.path.join(self.base, "case-%d" % self.count)
        os.mkdir(self.dir)
        self.tasks = os.path.join(self.dir, "tasks.json")
        self.spec = os.path.join(self.dir, "SPEC.md")
        self.lock = os.path.join(self.dir, "tasks.lock")

    # -- files ------------------------------------------------------------

    def write(self, path, content):
        if not isinstance(content, (bytes, str)):
            content = json.dumps(content, ensure_ascii=False)
        if isinstance(content, str):
            content = content.encode("utf-8")
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(content)

    def read(self, path=None):
        with open(path or self.tasks, "rb") as f:
            return f.read()

    def load(self, path=None):
        return json.loads(self.read(path).decode("utf-8"))

    def setup_plan(self, *tasks, **fields):
        self.fresh()
        self.write(self.tasks, plan(*tasks, **fields))

    # -- commands ---------------------------------------------------------

    def legacy_on(self, *args):
        """Capture a successful v1.3.0 command for a known behavior change."""
        twin = os.path.join(self.base, "legacy")
        shutil.rmtree(twin, True)
        shutil.copytree(self.dir, twin, symlinks=True)
        argv = [arg.replace(self.dir, twin) for arg in args]
        legacy = execute(REFERENCE, [*argv, "--tasks", os.path.join(twin, "tasks.json")], twin, {})
        self.assertEqual((0, b""), (legacy.code, legacy.err), args)
        return twin, legacy

    def run_tuna(self, args, cwd=None, env=None, reference=True):
        args, cwd, env = list(args), cwd or self.dir, dict(env or {})
        compare = REFERENCE is not None and reference
        if compare:
            before = tree(self.dir)
            twin = os.path.join(self.base, "reference")
            shutil.rmtree(twin, True)
            shutil.copytree(self.dir, twin, symlinks=True)
        result = execute(TUNA, args, cwd, env)
        if compare:
            def move(text):
                return text.replace(self.dir, twin)
            expected = execute(
                REFERENCE, [move(a) for a in args], move(cwd),
                {k: move(v) for k, v in env.items()})
            self.compare(args, before, result, tree(self.dir), expected, tree(twin), twin)
        return result

    def compare(self, args, before, got, got_tree, want, want_tree, twin):
        known = set(STAMP.findall(" ".join(args)))
        for content in before.values():
            known.update(STAMP.findall((content or b"").decode("utf-8", "replace")))

        def normal(data, root):
            if data is None:
                return None
            text = data.decode("utf-8", "surrogateescape")
            for form in (json.dumps(root)[1:-1], json.dumps(root, ensure_ascii=False)[1:-1], root):
                text = text.replace(form, "<dir>")
            return STAMP.sub(lambda m: m.group() if m.group() in known else "<time>", text)

        def output(result, root):
            text = normal(result.out, root)
            if args and args[0] in ("version", "--version") and result.code == 0:
                text = re.sub(r'"(version|commit)":"[^"]*",', r'"\1":"<meta>",', text)
            return text

        label = "reference mismatch for %r" % (args,)
        self.assertEqual(want.code, got.code, label)
        self.assertEqual(output(want, twin), output(got, self.dir), label)
        self.assertEqual(bool(want.err), bool(got.err), label)
        self.assertEqual(
            {k: normal(v, twin) for k, v in want_tree.items()},
            {k: normal(v, self.dir) for k, v in got_tree.items()}, label)

    def call(self, code, *args, **options):
        """Run a command, check the envelope and return (data, errors)."""
        result = self.run_tuna(args, **options)
        label = "%r\nstdout: %r\nstderr: %r" % (args, result.out[:2000], result.err[:2000])
        self.assertEqual(code, result.code, label)
        self.raw = result.out
        if code == 2:
            self.assertEqual(b"", result.out, label)
            self.assertTrue(result.err.strip(), label)
            self.assertTrue(result.err.endswith(b"\n"), label)
            return None, None
        self.assertEqual(b"", result.err, label)
        self.assertTrue(result.out.endswith(b"\n"), label)
        self.assertEqual(1, result.out.count(b"\n"), label)
        self.assertNotIn(b"\r", result.out, label)
        envelope = json.loads(result.out.decode("utf-8", "surrogateescape"))
        self.assertEqual(["ok", "command", "data", "errors"], list(envelope), label)
        self.assertEqual("version" if args[0] == "--version" else args[0], envelope["command"], label)
        self.assertIs(envelope["ok"], code == 0, label)
        if code == 0:
            self.assertEqual([], envelope["errors"], label)
            self.assertIsInstance(envelope["data"], dict, label)
        else:
            self.assertIsNone(envelope["data"], label)
            self.assertTrue(envelope["errors"], label)
            for error in envelope["errors"]:
                self.assertEqual(["code", "task_id", "message"], list(error), label)
                self.assertTrue(error["message"], label)
        return envelope["data"], envelope["errors"]

    def data(self, *args, **options):
        return self.call(0, *args, **options)[0]

    def on(self, code, command, *args, **options):
        """Run a command on the current tasks file."""
        return self.call(code, command, *args, "--tasks", self.tasks, **options)

    def errors(self, command, *args):
        found = self.on(1, command, *args)[1]
        return [(e["code"], e["task_id"]) for e in found]

    def unchanged(self, code, *args, **options):
        """Run a command that must leave the plan file untouched, not rewritten."""
        before, info = self.read(), os.stat(self.tasks)
        result = self.on(code, *args, **options)
        after = os.stat(self.tasks)
        self.assertEqual(before, self.read(), args)
        self.assertEqual((info.st_mtime_ns, info.st_ino), (after.st_mtime_ns, after.st_ino), args)
        self.assertEqual([], [n for n in os.listdir(self.dir) if n.startswith(".tuna-")])
        return result

    def recent(self, stamp):
        self.assertRegex(stamp, r"\A%s\Z" % STAMP.pattern)
        moment = datetime.datetime.strptime(stamp, "%Y-%m-%dT%H:%M:%SZ")
        moment = moment.replace(tzinfo=datetime.timezone.utc)
        age = (datetime.datetime.now(datetime.timezone.utc) - moment).total_seconds()
        self.assertTrue(-2 <= age <= 2 * TIMEOUT, stamp)


class Identification(Case):
    def test_version(self):
        for form in ("version", "--version"):
            data = self.data(form)
            self.assertEqual(["version", "commit", "platform"], list(data))
            self.assertTrue(data["version"])
            self.assertTrue(data["commit"])
            system, _, machine = data["platform"].partition("/")
            self.assertEqual(platform.system().lower(), system)
            self.assertRegex(machine, r"\A[a-z0-9]+\Z")
            self.assertEqual([], os.listdir(self.dir))

    def test_version_ignores_plan(self):
        self.write(self.tasks, "not json")
        self.data("version", env={"TUNA_ROOT": os.path.join(self.dir, "missing")})
        self.assertEqual(["tasks.json"], os.listdir(self.dir))

    def test_version_takes_no_arguments(self):
        for extra in ("x", "--tasks", "--slug=a", "", "--version"):
            self.call(2, "version", extra)
            self.call(2, "--version", extra)


class Usage(Case):
    def setUp(self):
        super().setUp()
        self.write(self.tasks, plan(task("A")))
        self.write(self.spec, spec())

    def rejected(self, *args, **options):
        before = tree(self.dir)
        self.call(2, *args, **options)
        self.assertEqual(before, tree(self.dir), args)

    def test_commands(self):
        self.rejected()
        for name in ("", "help", "--help", "-h", "Next", "--tasks", "unblock"):
            self.rejected(name)
        self.rejected("--tasks", self.tasks, "next")

    def test_flags(self):
        for command in (["validate", "--spec", self.spec], ["next"], ["status"],
                        ["start", "A"], ["record", "A", "--fail"]):
            at = ["--tasks", self.tasks]
            self.rejected(*command)
            for bad in (["--unknown"], ["--unknown=1"], ["-x"], ["-"], ["--"], ["--Tasks", "x"],
                        ["--tasks"], ["--spec"], ["--slug"], ["--root"], ["--reason"],
                        ["--tasks", "--spec"], ["--tasks="], ["--tasks", ""],
                        ["--slug="], ["--slug", "Bad"], ["--slug", "a_b"], ["--slug", "a/b"],
                        ["--slug", ".."], ["--slug", "a\n"], ["--slug", "caf\u00e9"],
                        ["--root", self.dir], ["--root=", "--slug", "a"],
                        ["--root", " \t", "--slug", "a"], ["--extra-attempts", "1"],
                        ["extra"]):
                self.rejected(*(command + at + bad))

    def test_record_flags_need_record(self):
        for command in (["validate", "--spec", self.spec], ["next"], ["status"], ["start", "A"]):
            for flag in ("--review", "--success", "--fail", "--block", "--reopen",
                         "--reason=x", "--extra-attempts=1"):
                self.rejected(*command, flag, "--tasks", self.tasks)

    def test_record_and_start_arguments(self):
        at = ["--tasks", self.tasks]
        for args in (["start"], ["start", "A", "B"], ["record", "--fail"], ["record", "A"],
                     ["record", "A", "B", "--fail"], ["record", "A", "--fail", "--fail"],
                     ["record", "A", "--review", "--success"], ["record", "A", "--fail=1"],
                     ["record", "A", "--review="], ["record", "A", "--block"],
                     ["record", "A", "--reopen"], ["record", "A", "--fail", "--reason"],
                     ["record", "A", "--fail", "--reason", "--x"]):
            self.rejected(*(args + at))
        for kind in ("--block", "--reopen"):
            for blank in ("", " ", "\t\r\n", "\u00a0\u2003\u3000\u0085"):
                self.rejected("record", "A", kind, "--reason", blank, *at)

    def test_extra_attempts_values(self):
        at = ["--tasks", self.tasks]
        for value in ("0", "00", "-1", "+1", "1.0", "1e3", "0x1", " 1", "1 ", "", "abc",
                      "1000001", "9223372036854775808", "99999999999999999999999", "\u0661"):
            self.rejected("record", "A", "--reopen", "--reason", "r",
                          "--extra-attempts=" + value, *at)
        self.rejected("record", "A", "--reopen", "--reason", "r",
                      "--extra-attempts", "0", "--extra-attempts", "1", *at)
        for kind in ("--review", "--success", "--fail", "--block"):
            self.rejected("record", "A", kind, "--reason", "r", "--extra-attempts", "1", *at)

    def test_validate_needs_spec(self):
        self.rejected("validate", "--tasks", self.tasks)
        self.rejected("validate", "--tasks", self.tasks, "--spec=")

    def test_flag_forms(self):
        self.data("next", "--tasks=" + self.tasks)
        self.data("next", "--spec=", "--tasks", self.tasks)
        self.data("next", "--tasks", "missing.json", "--tasks", self.tasks)
        self.data("start", "--tasks", self.tasks, "A")
        for args, reason in ((["--reason=--x=y"], "--x=y"), (["--reason", "-x"], "-x"),
                             (["--reason", "a", "--reason", "b"], "b")):
            self.write(self.tasks, plan(task("A", status="running")))
            self.assertEqual(reason, self.on(0, "record", "--fail", *args, "A")[0]["last_error"])


class Paths(Case):
    def plant(self, root, slug, id):
        self.write(os.path.join(self.dir, root, slug, "tasks.json"), plan(task(id)))
        self.write(os.path.join(self.dir, root, slug, "SPEC.md"), spec())

    def found(self, *args, **options):
        return self.data("next", *args, **options)["ready"][0]["id"]

    def test_root_precedence(self):
        self.plant(".agent-ops", "s-1", "default")
        self.plant("env", "s-1", "env")
        self.plant("flag", "s-1", "flag")
        self.assertEqual("default", self.found("--slug", "s-1"))
        for blank in ("", "  ", "\t"):
            self.assertEqual("default", self.found("--slug=s-1", env={"TUNA_ROOT": blank}))
        env = {"TUNA_ROOT": os.path.join(self.dir, "env")}
        self.assertEqual("env", self.found("--slug", "s-1", env=env))
        self.assertEqual("env", self.found("--slug", "s-1", env={"TUNA_ROOT": "env"}))
        self.assertEqual("flag", self.found("--slug", "s-1", "--root", "flag", env=env))
        self.assertEqual("flag", self.found("--root=missing/../flag", "--slug", "s-1", env=env))
        self.assertEqual("flag", self.found("--root", "env", "--slug", "x", "--slug", "s-1", "--root", "flag"))
        self.call(2, "next", "--root=", "--slug", "s-1", env=env)
        self.call(2, "next", "--slug", "s-1", "--root", "missing")
        self.call(2, "next", env=env)
        self.assertEqual(1, self.data("validate", "--slug", "s-1")["task_count"])

    def test_explicit_paths_override_only_themselves(self):
        self.plant(".agent-ops", "a", "slug")
        self.write(self.tasks, plan(task("explicit"), spec_id="OTHER"))
        self.write(self.spec, spec(id="OTHER"))
        self.assertEqual("explicit", self.found("--slug", "a", "--tasks", "tasks.json"))
        self.assertEqual("explicit", self.found("--tasks", "tasks.json", env={"TUNA_ROOT": "missing"}))
        errors = self.call(1, "validate", "--slug", "a", "--tasks", "tasks.json")[1]
        self.assertEqual(["SPEC_ID_MISMATCH"], [e["code"] for e in errors])
        errors = self.call(1, "validate", "--slug", "a", "--spec", "SPEC.md")[1]
        self.assertEqual(["SPEC_ID_MISMATCH"], [e["code"] for e in errors])
        self.data("validate", "--slug", "a", "--spec", "SPEC.md", "--tasks", "tasks.json")

    def test_only_validate_reads_spec(self):
        self.setup_plan(task("A"))
        for command in (["next"], ["status"], ["start", "A"], ["record", "A", "--review"]):
            self.on(0, *command, "--spec", "missing.md")
        self.on(2, "validate", "--spec", "missing.md")
        self.on(2, "validate", "--spec", self.dir)

    def test_unicode_paths_and_ids(self):
        folder = os.path.join(self.dir, "plano a\u00e7\u00e3o \u65e5\u672c \U0001f41f")
        path = os.path.join(folder, "tarefas \u00e9.json")
        self.write(path, plan(task("tarefa \u00e7 \u65e5")))
        self.write(os.path.join(folder, "SPEC \u00e9.md"), spec())
        self.data("validate", "--tasks", path, "--spec", os.path.join(folder, "SPEC \u00e9.md"))
        data = self.data("start", "tarefa \u00e7 \u65e5", "--tasks", path)
        self.assertEqual("tarefa \u00e7 \u65e5", data["id"])
        self.assertEqual("running", self.load(path)["tasks"][0]["status"])
        self.assertEqual(["SPEC \u00e9.md", "tarefas \u00e9.json", "tasks.lock"], sorted(os.listdir(folder)))


class Files(Case):
    COMMANDS = (["next"], ["status"], ["start", "A"], ["record", "A", "--fail"])

    def test_missing_plan_creates_no_lock(self):
        for command in self.COMMANDS + (["validate", "--spec", "SPEC.md"],):
            self.on(2, *command)
            self.assertEqual([], os.listdir(self.dir))
        os.mkdir(self.tasks)
        for command in self.COMMANDS:
            self.on(2, *command)
            self.assertEqual(["tasks.json"], os.listdir(self.dir))

    def test_malformed_json(self):
        good = json.dumps(plan(task("A", status="running")))
        for text in ("", " ", "null", "[]", "1", '"x"', "{", good + "x", good + "{}", "\ufeff" + good,
                     good[:-1] + ",}", "// c\n" + good, good.replace("0", "00"), good.replace("0", "+0"),
                     good.replace("0", "0."), good.replace("0", "NaN"), good.replace("make", "\\x"),
                     good.replace("make", "a\nb"), good.replace('"low"', "'low'")):
            self.write(self.tasks, text)
            for command in self.COMMANDS:
                self.unchanged(2, *command)

    def test_excessive_nesting_is_rejected(self):
        text = json.dumps(plan(task("A")))[:-1] + ',"x":' + "[" * 100000 + "]" * 100000 + "}"
        self.write(self.tasks, text)
        self.unchanged(2, "next")
        self.unchanged(2, "start", "A")

    def test_readers_leave_no_trace(self):
        self.write(self.spec, spec())
        text = json.dumps(plan(task("A"))).replace(",", " ,\r\n")
        self.write(self.tasks, text)
        for command in (["next"], ["status"], ["validate", "--spec", self.spec]):
            self.unchanged(0, *command)
        self.write(self.tasks, plan(task("A", status="x")))
        for command in (["next"], ["status"], ["validate", "--spec", self.spec]):
            self.unchanged(1, *command)
        self.assertEqual(["SPEC.md", "tasks.json"], sorted(os.listdir(self.dir)))

    @unittest.skipUnless(POSIX, "uses flock")
    def test_readers_ignore_a_held_lock(self):
        import fcntl
        self.write(self.spec, spec())
        self.write(self.tasks, plan(task("A")))
        with open(self.lock, "wb") as holder:
            fcntl.flock(holder, fcntl.LOCK_EX | fcntl.LOCK_NB)
            for command in (["next"], ["status"], ["validate", "--spec", self.spec]):
                self.unchanged(0, *command)

    def test_existing_lock_file_is_reused(self):
        self.write(self.tasks, plan(task("A")))
        self.write(self.lock, "stale content")
        self.on(0, "start", "A")
        self.assertEqual(["tasks.json", "tasks.lock"], sorted(os.listdir(self.dir)))

    def test_unusable_lock(self):
        self.write(self.tasks, plan(task("A")))
        os.mkdir(self.lock)
        self.unchanged(2, "start", "A")

    @unittest.skipUnless(POSIX, "uses file modes")
    def test_file_mode_is_kept(self):
        for mode in (0o600, 0o640, 0o664):
            self.setup_plan(task("A"))
            os.chmod(self.tasks, mode)
            self.on(0, "start", "A")
            self.assertEqual(mode, stat.S_IMODE(os.stat(self.tasks).st_mode))

    @unittest.skipUnless(POSIX and os.geteuid() != 0, "needs an unprivileged user")
    def test_read_only_directory(self):
        self.write(self.tasks, plan(task("A")))
        self.write(self.lock, "")
        os.chmod(self.dir, 0o555)
        try:
            self.unchanged(0, "next", reference=False)
            self.unchanged(2, "start", "A", reference=False)
        finally:
            os.chmod(self.dir, 0o755)

    @unittest.skipUnless(POSIX, "uses a named pipe")
    def test_named_pipe_is_rejected(self):
        os.mkfifo(self.tasks)
        for command in self.COMMANDS:
            self.on(2, *command, reference=False)
        self.assertEqual(["tasks.json"], os.listdir(self.dir))


class Transitions(Case):
    KINDS = {"--review": {"running": "in_review", "in_review": None},
             "--success": {"running": "done", "in_review": "done", "done": None},
             "--fail": {"running": "pending", "in_review": "pending"},
             "--block": {"pending": "blocked", "running": "blocked", "in_review": "blocked", "blocked": None},
             "--reopen": {"blocked": "pending"}}

    def test_every_pair(self):
        for kind, moves in self.KINDS.items():
            for status in STATUSES:
                with self.subTest(kind=kind, status=status):
                    before = task("A", status=status, title="keep")
                    self.setup_plan(before, task("B"))
                    args = ["record", "A", kind]
                    if kind in ("--block", "--reopen"):
                        args += ["--reason", "why"]
                    if status not in moves:
                        errors = self.unchanged(1, *args)[1]
                        self.assertEqual([("INVALID_TRANSITION", "A")],
                                         [(e["code"], e["task_id"]) for e in errors])
                        continue
                    if moves[status] is None:
                        data = self.unchanged(0, *args)[0]
                    else:
                        data = self.on(0, *args)[0]
                        self.assertEqual(moves[status], self.load()["tasks"][0]["status"])
                        self.assertEqual(task("B"), self.load()["tasks"][1])
                    escalate = data.pop("escalate", None)
                    self.assertIs(escalate, {"--fail": False, "--block": True}.get(kind))
                    self.assertEqual(self.load()["tasks"][0], data)
                    self.assertEqual("keep", data["title"])
                    self.assertTrue(os.path.isfile(self.lock))

    def test_unknown_task(self):
        self.setup_plan(task("A", status="running"))
        for id in ("B", "a", "A ", ""):
            for args in (["start", id], ["record", id, "--review"], ["record", id, "--success"],
                         ["record", id, "--fail"], ["record", id, "--block", "--reason", "r"],
                         ["record", id, "--reopen", "--reason", "r"]):
                errors = self.unchanged(1, *args)[1]
                self.assertEqual([("TASK_NOT_FOUND", id)], [(e["code"], e["task_id"]) for e in errors])
        self.write(self.tasks, {"tasks": 1})
        self.unchanged(1, "start", "A")

    def test_start(self):
        self.setup_plan(task("A", started_at=OLD_STAMP, last_error="old", attempts=1))
        data = self.on(0, "start", "A")[0]
        self.recent(data["started_at"])
        self.assertNotEqual(OLD_STAMP, data["started_at"])
        expected = task("A", status="running", attempts=1, started_at=data["started_at"], last_error="old")
        self.assertEqual(expected, data)
        self.assertEqual(plan(expected), self.load())
        self.assertEqual("INVALID_TRANSITION", self.unchanged(1, "start", "A")[1][0]["code"])
        for status in STATUSES[1:]:
            self.setup_plan(task("A", status=status, depends_on=["missing"]))
            self.assertEqual("INVALID_TRANSITION", self.unchanged(1, "start", "A")[1][0]["code"])

    def test_start_dependencies(self):
        for status in STATUSES[:3] + ("blocked",):
            self.setup_plan(task("A", status=status), task("B", status="done"),
                            task("C", depends_on=["B", "A", "X"], files_scope=["src/A.c"]))
            error = self.unchanged(1, "start", "C")[1]
            self.assertEqual([("UNMET_DEPENDENCIES", "C")], [(e["code"], e["task_id"]) for e in error])
            self.assertIn('"A", "X"', error[0]["message"])
            self.assertNotIn('"B"', error[0]["message"])
        for deps in (["A"], [], None, Ellipsis):
            self.setup_plan(task("A", status="done"), task("C", depends_on=deps))
            self.on(0, "start", "C")

    def test_start_collisions(self):
        for status in STATUSES:
            self.setup_plan(task("A", status=status, files_scope=["x", "src/./lib/"]),
                            task("B", files_scope=["docs/", "src//lib/a.c"]))
            if status in ("running", "in_review"):
                error = self.unchanged(1, "start", "B")[1][0]
                self.assertEqual(("SCOPE_COLLISION", "B"), (error["code"], error["task_id"]))
                self.assertIn('"src/lib/a.c"', error["message"])
                self.assertIn('"src/lib/"', error["message"])
            else:
                self.on(0, "start", "B")
        # Ancestry does not excuse a collision with an active task.
        self.setup_plan(task("A", files_scope=["x"]),
                        task("B", status="running", depends_on=["A"], files_scope=["x"]))
        self.assertEqual("SCOPE_COLLISION", self.unchanged(1, "start", "A")[1][0]["code"])

    def test_writers_skip_structural_validation(self):
        self.setup_plan(task("A", tier="bad", verification="", files_scope=[]), task("A"), spec_id=5)
        self.on(0, "start", "A")
        data = self.on(0, "record", "A", "--fail")[0]
        self.assertEqual(("bad", 1), (data["tier"], data["attempts"]))
        self.assertEqual(task("A"), self.load()["tasks"][1])

    def test_fail(self):
        for tier, after in (("low", "medium"), ("medium", "high"), ("high", "high"), (Ellipsis, None)):
            self.setup_plan(task("A", status="running", tier=tier, started_at=OLD_STAMP, last_error="old"))
            data = self.on(0, "record", "A", "--fail")[0]
            self.assertEqual("escalate", list(data)[-1])
            self.assertEqual((after, 1, "old", "pending"),
                             (data.get("tier"), data["attempts"], data["last_error"], data["status"]))
            self.assertNotIn("started_at", data)
            self.assertNotIn("started_at", self.load()["tasks"][0])
            self.assertNotIn("escalate", self.load()["tasks"][0])

    def test_fail_reasons_and_limits(self):
        for args, blocked, last in (([], "max_attempts reached", None), (["--reason="], "", ""),
                                    (["--reason", " x "], " x ", " x ")):
            self.setup_plan(task("A", status="in_review", attempts=2))
            data = self.on(0, "record", "A", "--fail", *args)[0]
            self.assertIs(data.pop("escalate"), True)
            self.assertEqual(("blocked", 3, blocked, last), (data["status"], data["attempts"],
                             data["blocked_reason"], data.get("last_error")))
            self.assertEqual(data, self.load()["tasks"][0])
        # (root limit, task limit, attempts) -> escalates
        for root, own, attempts, escalate in (
                (1, Ellipsis, 0, True), (1, 2, 0, False), (5, 1, 0, True), (5, Ellipsis, 3, False),
                (Ellipsis, Ellipsis, 2, True), (Ellipsis, Ellipsis, 1, False), (0, Ellipsis, 2, True),
                ("9", 0, 2, True), (4, None, 2, False), (4, "1", 2, False), (4, 1.5, 3, True),
                (3, Ellipsis, 7, True), (3, Ellipsis, Ellipsis, False)):
            with self.subTest(root=root, own=own, attempts=attempts):
                self.setup_plan(task("A", status="running", attempts=attempts, max_attempts=own),
                                max_attempts=root)
                self.assertIs(self.on(0, "record", "A", "--fail")[0]["escalate"], escalate)

    def test_block(self):
        for status in STATUSES[:3]:
            self.setup_plan(task("A", status=status, attempts=2, last_error="old", started_at=OLD_STAMP))
            data = self.on(0, "record", "A", "--block", "--reason", "  why\n")[0]
            self.assertEqual("escalate", list(data)[-1])
            self.assertIs(data.pop("escalate"), True)
            expected = task("A", status="blocked", attempts=2, last_error="old", blocked_reason="  why\n")
            self.assertEqual(expected, data)
            self.assertEqual(plan(expected), self.load())
        data = self.unchanged(0, "record", "A", "--block", "--reason", "other")[0]
        self.assertEqual("  why\n", data["blocked_reason"])
        self.assertIs(data["escalate"], True)

    def test_extra_escalate_field(self):
        extra = {"escalate": {"keep": [1]}, "zeta": 1}
        self.setup_plan(task("A", status="running", **extra))
        data = self.on(0, "record", "A", "--block", "--reason", "r")[0]
        self.assertEqual(1, self.raw.count(b'"escalate"'))
        self.assertEqual(["zeta", "escalate"], list(data)[-2:])
        self.assertIs(data["escalate"], True)
        self.assertEqual({"keep": [1]}, self.load()["tasks"][0]["escalate"])
        data = self.on(0, "record", "A", "--reopen", "--reason", "r")[0]
        self.assertEqual({"keep": [1]}, data["escalate"])
        self.assertEqual({"keep": [1]}, self.on(0, "start", "A")[0]["escalate"])


class Reopen(Case):
    def reopen(self, *extra, **fields):
        root = fields.pop("root", 3)
        self.setup_plan(task("A", status="blocked", **fields), max_attempts=root)
        data = self.on(0, "record", "A", "--reopen", "--reason", " why ", *extra)[0]
        self.assertEqual(data, self.load()["tasks"][0])
        self.assertEqual("pending", data["status"])
        self.assertNotIn("escalate", data)
        self.assertEqual(None if root is Ellipsis else root, self.load().get("max_attempts"))
        return data

    def test_limits(self):
        E = Ellipsis
        # root, own, attempts, --extra-attempts -> granted, task limit afterwards
        for root, own, attempts, extra, granted, limit in (
                (3, E, 3, None, 1, 4), (3, E, 7, None, 1, 8), (3, E, 1, None, 0, E),
                (3, 5, 4, None, 0, 5), (3, 5, 5, None, 1, 6), (9, 2, 2, None, 1, 3),
                (E, E, 3, None, 1, 4), (E, E, E, None, 0, E), (0, E, 3, None, 1, 4),
                (3, "x", 1, None, 0, "x"), (3, "x", 3, None, 1, 4),
                (3, E, 1, 2, 2, 5), (3, E, 6, 2, 2, 8), (3, 5, 1, 1, 1, 6), (E, E, 0, 1, 1, 4),
                (3, E, 3, 1000000, 1000000, 1000003), (3, E, 3, "007", 7, 10)):
            with self.subTest(root=root, own=own, attempts=attempts, extra=extra):
                args = [] if extra is None else ["--extra-attempts", str(extra)]
                data = self.reopen(*args, root=root, max_attempts=own, attempts=attempts)
                self.assertEqual(granted, data["reopen_history"][-1]["extra_attempts"])
                self.assertEqual(None if limit is E else limit, data.get("max_attempts"))
                self.assertEqual(None if attempts is E else attempts, data.get("attempts"))

    def test_fields_and_history(self):
        old = {"at": OLD_STAMP, "extra": {"n": 1}, "reason": "first"}
        data = self.reopen(attempts=1, tier="high", last_error="err", blocked_reason="stuck",
                           started_at=OLD_STAMP, reopen_history=[old, {}], title="t")
        entry = data["reopen_history"][-1]
        self.assertEqual(["at", "reason", "previous_blocked_reason", "extra_attempts"], list(entry))
        self.recent(entry["at"])
        self.assertEqual((" why ", "stuck", 0),
                         (entry["reason"], entry["previous_blocked_reason"], entry["extra_attempts"]))
        self.assertEqual([old, {}], data["reopen_history"][:2])
        self.assertEqual(task("A", attempts=1, tier="high", last_error="err", title="t",
                              reopen_history=data["reopen_history"]), data)
        for missing in ({}, {"blocked_reason": 5}):
            data = self.reopen(**missing)
            self.assertEqual("", data["reopen_history"][0]["previous_blocked_reason"])

    def test_malformed_history(self):
        for bad in (None, {}, "x", 1, [1], [{}, None], [[]]):
            self.setup_plan(task("A", status="blocked", reopen_history=bad))
            self.unchanged(2, "record", "A", "--reopen", "--reason", "r")
            self.on(0, "status")

    def test_full_cycle(self):
        self.setup_plan(task("A"), max_attempts=1)
        for round in range(1, 4):
            self.on(0, "start", "A")
            data = self.on(0, "record", "A", "--fail", "--reason", "e%d" % round)[0]
            self.assertEqual((round, "blocked", True), (data["attempts"], data["status"], data["escalate"]))
            self.assertEqual(["A"], self.on(0, "next")[0]["blocked_tasks"])
            data = self.on(0, "record", "A", "--reopen", "--reason", "r%d" % round)[0]
            self.assertEqual((round, round + 1, "high" if round > 1 else "medium"),
                             (len(data["reopen_history"]), data["max_attempts"], data["tier"]))
        self.assertEqual([("r%d" % n, "e%d" % n) for n in (1, 2, 3)],
                         [(e["reason"], e["previous_blocked_reason"]) for e in data["reopen_history"]])


class Validation(Case):
    def check(self, value, *expected):
        """All three readers must report exactly the expected (code, id) list."""
        self.write(self.tasks, value)
        self.write(self.spec, spec())
        if not expected:
            for command in (["next"], ["status"], ["validate", "--spec", self.spec]):
                self.on(0, *command)
            return []
        seen = None
        for command in (["next"], ["status"], ["validate", "--spec", self.spec]):
            errors = self.on(1, *command)[1]
            self.assertEqual(list(expected), [(e["code"], e["task_id"]) for e in errors])
            self.assertEqual(errors, seen or errors)
            seen = errors
        return [e["message"] for e in seen]

    def test_success(self):
        self.write(self.spec, spec())
        for fields, limit in (({}, 3), ({"max_attempts": 7}, 7), ({"max_attempts": Ellipsis}, 3)):
            self.write(self.tasks, plan(task("A"), task("B"), **fields))
            data = self.on(0, "validate", "--spec", self.spec)[0]
            self.assertEqual([("spec_id", "SPEC-001"), ("max_attempts", limit), ("task_count", 2)],
                             list(data.items()))
        self.check(plan())

    def test_spec_header(self):
        ok, status, id = [], ["SPEC_NOT_APPROVED"], ["SPEC_ID_MISMATCH"]
        head = "- **Status:** APPROVED\n- **ID:** SPEC-001\n"
        cases = [
            (spec(), ok), (spec("`APPROVED`"), ok), (spec().replace("\n", "\r\n"), ok),
            ("  " + head.replace("\n", "  \n "), ok), (head.rstrip("\n"), ok),
            (head + "## x\n- **Status:** DRAFT\n- **ID:** other\n", ok),
            ("- **Status:** DRAFT\n" + head, ok), (head + "- **Status:** DRAFT\n", status),
            ("### x\n##\n" + head, ok), ("  ## x\n" + head, status + id),
            (spec("DRAFT"), status), (spec("approved"), status), (spec("APPROVED."), status),
            (spec("``APPROVED``"), status), (spec("`APPROVED"), status),
            (spec(id="`SPEC-001`"), id), (spec(id="spec-001"), id), (spec(id=""), id),
            (spec("DRAFT", "x"), status + id), ("", status + id),
            ("## x\n" + head, status + id), (head + "## x\n" + "y" * 200000, ok),
        ]
        self.write(self.tasks, plan(task("A")))
        for text, codes in cases:
            with self.subTest(text=text[:80]):
                self.write(self.spec, text)
                errors = self.on(1 if codes else 0, "validate", "--spec", self.spec)[1]
                self.assertEqual([(c, "") for c in codes], [(e["code"], e["task_id"]) for e in errors])
        # A header line above the 64 KiB scanner limit is a read error.
        self.write(self.spec, "y" * 70000 + "\n" + head)
        self.on(2, "validate", "--spec", self.spec)
        # An invalid spec_id is reported once, without an ID mismatch.
        self.write(self.spec, spec("DRAFT"))
        self.write(self.tasks, plan(task("A"), spec_id=None))
        self.assertEqual([("SPEC_NOT_APPROVED", ""), ("MISSING_FIELD", "")],
                         self.errors("validate", "--spec", self.spec))

    def test_root_fields(self):
        missing = ("MISSING_FIELD", "")
        self.check({}, missing, missing)
        for bad in (None, 1, "x", {}):
            self.check(plan(tasks=bad, max_attempts=0), missing)
        for bad in (None, 5, [], Ellipsis):
            self.check(plan(task("A"), spec_id=bad), missing)
        for bad in (None, 0, -1, 1.5, "3", [], True, 2 ** 63):
            self.check(plan(max_attempts=bad), ("INVALID_MAX_ATTEMPTS", ""))
        self.check(json.dumps(plan(max_attempts=5)).replace("5", "1e2"), ("INVALID_MAX_ATTEMPTS", ""))
        self.check(json.dumps(plan(max_attempts=5)).replace("5", "3.0"), ("INVALID_MAX_ATTEMPTS", ""))

    def test_task_fields(self):
        missing = [("MISSING_FIELD", "")]
        for bad in (None, 1, "x", [], {}, task(""), task(5), task(None)):
            self.check(plan(bad), *missing)
        table = {
            "status": ("INVALID_STATUS", [Ellipsis, None, 1, "", "Done", "doing"], STATUSES),
            "attempts": ("INVALID_ATTEMPTS", [None, -1, 1.5, "1", 2 ** 63, True], [Ellipsis, 0, 2 ** 63 - 1]),
            "max_attempts": ("INVALID_MAX_ATTEMPTS", [None, 0, -1, 1.5, "1", 2 ** 63], [Ellipsis, 1, 2 ** 63 - 1]),
            "tier": ("INVALID_TIER", [Ellipsis, None, 1, "", "Low"], ["low", "medium", "high"]),
            "depends_on": ("MISSING_FIELD", ["x", 1, {}, [1], [None]], [Ellipsis, None, []]),
            "files_scope": ("MISSING_FIELD", [Ellipsis, None, "x", 1, {}], [["a", "b/"]]),
        }
        for name, (code, bad, good) in table.items():
            for value in bad:
                with self.subTest(name=name, bad=value):
                    self.check(plan(task("A", **{name: value})), (code, "A"))
            for value in good:
                with self.subTest(name=name, good=value):
                    self.check(plan(task("A", **{name: value})))
        self.check(plan(task("A", files_scope=[])), ("EMPTY_FILES_SCOPE", "A"))
        self.check(plan(task("A", started_at=5, last_error=[], blocked_reason=1, reopen_history=2)))
        text = json.dumps(plan(task("A")))
        self.check(text.replace('"attempts": 0', '"attempts": -0'))
        self.check(text.replace('"attempts": 0', '"attempts": 0.0'), ("INVALID_ATTEMPTS", "A"))

    def test_keys(self):
        text = json.dumps(plan(task("A")))
        self.check(text.replace('"status"', '"Status"'), ("INVALID_STATUS", "A"))
        self.check(text.replace('"status"', '"st\\u0061tus"'))
        self.check(text.replace('"status": "pending"', '"status": "x", "status": "pending"'))
        self.check(text.replace('"status": "pending"', '"status": "pending", "status": "x"'),
                   ("INVALID_STATUS", "A"))

    def test_duplicates_and_dependencies(self):
        messages = self.check(
            plan(task("A", depends_on=["X", "B", "X", "Y<&>"]), task("B"), task("A", files_scope=["z"]),
                 task("B", files_scope=["y"], depends_on=["A"])),
            ("UNKNOWN_DEPENDENCY", "A"), ("UNKNOWN_DEPENDENCY", "A"),
            ("DUPLICATE_TASK_ID", "A"), ("DUPLICATE_TASK_ID", "B"))
        self.assertEqual("unknown dependency: X", messages[0])
        self.assertEqual("unknown dependency: Y<&>", messages[1])
        self.assertIn(b"Y<&>", self.raw)
        self.check(plan(task("A"), task("A")), ("SCOPE_COLLISION", "A"), ("DUPLICATE_TASK_ID", "A"))

    def test_cycles(self):
        def graph(**edges):
            return plan(*[task(k, depends_on=list(v)) for k, v in edges.items()])
        for value, expected in (
                (graph(A="A"), {"A": "A -> A"}),
                (graph(A="B", B="A"), {"A": "A -> B -> A"}),
                (graph(A="B", B="C", C="A"), {"A": "A -> B -> C -> A"}),
                (graph(A="BC", B="C", C="A"), {"A": "A -> C -> A"}),
                (graph(X="B", B="C", C="B", D="D"), {"B": "B -> C -> B", "D": "D -> D"}),
                (graph(A="BD", B="C", C="A", D="A"), {"A": "A -> D -> A"})):
            messages = self.check(value, *[("CYCLE_DETECTED", id) for id in expected])
            self.assertEqual(["dependency cycle: " + p for p in expected.values()], messages)
        self.check(graph(A="BC", B="D", C="D", D=""))
        self.check(plan(task("A", status="done", depends_on=["A"])), ("CYCLE_DETECTED", "A"))

    def test_long_chain(self):
        count = 1500
        chain = [task("T%d" % i, depends_on=["T%d" % (i + 1)], files_scope=["same"]) for i in range(count)]
        chain[-1]["depends_on"] = []
        self.check(plan(*chain))
        chain[-1]["depends_on"] = ["T0"]
        path = " -> ".join(["T%d" % i for i in range(count)] + ["T0"])
        self.assertEqual(["dependency cycle: " + path],
                         self.check(plan(*chain), ("CYCLE_DETECTED", "T0")))

    def test_paths(self):
        for bad in ("", "/a", "/", "..", "../a", "a/../b", "a/..", "a\\b", "c:x", "*.c", "a?", "a[b"):
            message, = self.check(plan(task("A", files_scope=["ok", bad])), ("INVALID_PATH", "A"))
            self.assertEqual("invalid files_scope path: " + json.dumps(bad), message)
        for bad in (5, None, ["a"], {}):
            self.check(plan(task("A", files_scope=[bad, "ok"])), ("INVALID_PATH", "A"))
        for good in (".", "./", "././", ".//.", "./a", "a//b", "a/./b/", "...", "..a", "a..b",
                     "a]b", "{a}", " ", "\u00e9/\u65e5"):
            self.check(plan(task("A", files_scope=[good])))

    def test_collisions(self):
        def pair(a, b, **fields):
            return plan(task("A", files_scope=a), task("B", files_scope=b, **fields))
        for a, b in ((["x"], ["x"]), (["s/"], ["s/a/b"]), (["s/a/"], ["s/"]), (["./x"], ["x"]),
                     (["a//b/"], ["a/./b/c"]), (["\u00e9/"], ["\u00e9/x"]),
                     ([".//."], ["."]), (["././"], ["./"])):
            self.check(pair(a, b), ("SCOPE_COLLISION", "A"))
        for a, b in ((["x"], ["X"]), (["s"], ["s/"]), (["s/a"], ["s/ab"]), (["s/a/"], ["s/ab"]),
                     ([".hidden"], ["x"]), ([".../"], ["!first"]), (["s"], ["s/a"])):
            self.check(pair(a, b))
        message, = self.check(pair(["q", "s/", "x"], ["x", "s/b", "s/a"]), ("SCOPE_COLLISION", "A"))
        self.assertEqual("scope collision: A (s/) and B (s/b)", message)
        for status in STATUSES:
            expected = [] if status == "done" else [("SCOPE_COLLISION", "A")]
            self.check(pair(["x"], ["x"], status=status), *expected)
        same = {"files_scope": ["x"]}
        self.check(pair(["x"], ["x"], depends_on=["A"]))
        self.check(plan(task("A", **same), task("B", status="done", depends_on=["A"]),
                        task("C", depends_on=["B"], **same)))
        messages = self.check(
            plan(task("R"), task("C", depends_on=["R"], files_scope=["d/"]), task("A", files_scope=["d/x"]),
                 task("B", depends_on=["R"], files_scope=["d/x", "d/y"])),
            ("SCOPE_COLLISION", "C"), ("SCOPE_COLLISION", "C"), ("SCOPE_COLLISION", "A"))
        self.assertEqual(["scope collision: C (d/) and A (d/x)", "scope collision: C (d/) and B (d/x)",
                          "scope collision: A (d/x) and B (d/x)"], messages)

    def test_root_scope_collisions(self):
        # v1.3.0 treated the root as a literal path. Check its complete
        # successful responses separately from the new rejection.
        for a, b, left, right in ((".", "x", ".", "x"), ("./src//", "././", "src/", "./")):
            with self.subTest(a=a, b=b):
                rows = [task("A", files_scope=[a]), task("B", files_scope=[b])]
                self.setup_plan(*rows)
                self.write(self.spec, spec())
                counts = dict(total=2, pending=2, running=0, in_review=0, done=0, blocked=0)
                status = dict(spec_id="SPEC-001", max_attempts=3, complete=False, counts=counts,
                              blocked_tasks=[], stalled_tasks=[], tasks=rows)
                validation = dict(spec_id="SPEC-001", max_attempts=3, task_count=2)
                message = "scope collision: A (%s) and B (%s)" % (left, right)
                for args, data in ((("next",), dict(ready=rows, blocked_tasks=[])),
                                   (("status",), status), (("validate", "--spec", self.spec), validation)):
                    if REFERENCE is not None:
                        twin, legacy = self.legacy_on(*args)
                        envelope = dict(ok=True, command=args[0], data=data, errors=[])
                        self.assertEqual(json.dumps(envelope, separators=(",", ":")).encode() + b"\n",
                                         legacy.out)
                        self.assertEqual(tree(self.dir), tree(twin))
                    errors = self.unchanged(1, *args, reference=False)[1]
                    self.assertEqual([dict(code="SCOPE_COLLISION", task_id="A", message=message)], errors)

                rows[1]["status"] = "running"
                self.setup_plan(*rows)
                if REFERENCE is not None:
                    twin, legacy = self.legacy_on("start", "A")
                    stamp = json.loads(legacy.out)["data"]["started_at"]
                    self.recent(stamp)
                    started = dict(rows[0], status="running", started_at=stamp)
                    envelope = dict(ok=True, command="start", data=started, errors=[])
                    self.assertEqual(json.dumps(envelope, separators=(",", ":")).encode() + b"\n", legacy.out)
                    self.assertEqual({"tasks.json": canonical(plan(started, rows[1])), "tasks.lock": b"<lock>"},
                                     tree(twin))
                errors = self.unchanged(1, "start", "A", reference=False)[1]
                message = 'task "A": scope "%s" collides with task "B" scope "%s"' % (left, right)
                self.assertEqual([dict(code="SCOPE_COLLISION", task_id="A", message=message)], errors)

    def test_verification(self):
        for good in ("make", "./x", "A=1 _b2=x go test", "truex", "a.b-c_d x", "make TODo", "make . ",
                     "  make  ", "make \"a.\"", "7z x", "make && true"):
            self.check(plan(task("A", verification=good)))
        for bad, message in (
                ("", "verification must not be empty"), (" \t", "verification must not be empty"),
                (Ellipsis, "verification must not be empty"), (5, "verification must not be empty"),
                ("a\nb", "verification must be a single line"), ("a\r", "verification must be a single line"),
                ("make.", "verification must not end with a period"),
                ("make TODO.", "verification must not end with a period"),
                ("make TODO", "verification contains TODO"), ("x TBDx", "verification contains TBD"),
                ("FIXME", "verification contains FIXME"), ("A=1 B=", "verification must contain a command"),
                ("true", "verification command is not allowed: true"),
                (": x", "verification command is not allowed: :"),
                ("A=1 exit 0", "verification command is not allowed: exit"),
                ("\techo x", "verification command is not allowed: echo"),
                ("printf x", "verification command is not allowed: printf")):
            self.assertEqual([message], self.check(plan(task("A", verification=bad)), ("INVALID_VERIFICATION", "A")))
        for bad in ("-x", "* a", "# a", "> a", "'make'", "\"make\"", ". a", "/bin/make", "../x", "a/b",
                    "(make)", "1A=2 make", "\u00e9"):
            self.assertEqual(["verification command has invalid syntax"],
                             self.check(plan(task("A", verification=bad)), ("INVALID_VERIFICATION", "A")))

    def test_verification_is_never_executed(self):
        self.check(plan(task("A", verification="./probe && touch created")))
        self.assertEqual(["SPEC.md", "tasks.json"], sorted(os.listdir(self.dir)))

    def test_order(self):
        bad = {"status": 1, "attempts": -1, "max_attempts": 0, "tier": 1, "verification": ""}
        codes = ["INVALID_STATUS", "INVALID_ATTEMPTS", "INVALID_MAX_ATTEMPTS"]
        value = plan(
            task("A", depends_on=["A", "X"], files_scope=["/x", "s", "*"], **bad), 5,
            task("A", depends_on=3, files_scope=["s"], **bad), spec_id=1, max_attempts=0)
        expected = [("MISSING_FIELD", ""), ("INVALID_MAX_ATTEMPTS", "")]
        expected += [(c, "A") for c in ["UNKNOWN_DEPENDENCY"] + codes + [
            "INVALID_TIER", "CYCLE_DETECTED", "INVALID_PATH", "INVALID_PATH", "SCOPE_COLLISION",
            "INVALID_VERIFICATION"]]
        expected += [("MISSING_FIELD", "")]
        expected += [(c, "A") for c in ["DUPLICATE_TASK_ID"] + codes + [
            "MISSING_FIELD", "INVALID_TIER", "INVALID_VERIFICATION"]]
        self.check(value, *expected)
        first = self.raw
        self.check(value, *expected)
        self.assertEqual(first, self.raw)


class Reports(Case):
    def test_next(self):
        self.setup_plan(task("Z", depends_on=["D"], title="t"), task("D", status="done"),
                        task("W", depends_on=["D", "R"]), task("R", status="running"),
                        task("V", status="in_review"), task("K2", status="blocked"), task("A", depends_on=None),
                        task("K1", status="blocked"), task("Q", depends_on=["K1"]))
        data = self.unchanged(0, "next")[0]
        self.assertEqual(["ready", "blocked_tasks"], list(data))
        self.assertEqual([task("Z", depends_on=["D"], title="t"), task("A", depends_on=None)], data["ready"])
        self.assertEqual(["K2", "K1"], data["blocked_tasks"])
        self.setup_plan()
        self.assertEqual({"ready": [], "blocked_tasks": []}, self.on(0, "next")[0])

    def test_next_hides_collisions_with_active_descendants(self):
        for status in ("running", "in_review", "blocked"):
            self.setup_plan(task("A", files_scope=["s/"]),
                            task("B", status=status, depends_on=["A"], files_scope=["s/x"]))
            ready = [t["id"] for t in self.on(0, "next")[0]["ready"]]
            self.assertEqual(["A"] if status == "blocked" else [], ready)

    def test_status(self):
        tasks = [task("P", depends_on=["M"], n={"b": 1, "a": 2}), task("K1", status="blocked"),
                 task("M", depends_on=["K2", "K1"]), task("K2", status="blocked"),
                 task("R", status="running", depends_on=["K1"]), task("V", status="in_review"),
                 task("D", status="done")]
        self.setup_plan(*tasks, max_attempts=Ellipsis)
        data = self.unchanged(0, "status")[0]
        self.assertEqual(["spec_id", "max_attempts", "complete", "counts", "blocked_tasks",
                          "stalled_tasks", "tasks"], list(data))
        self.assertEqual([("total", 7), ("pending", 2), ("running", 1), ("in_review", 1), ("done", 1),
                          ("blocked", 2)], list(data["counts"].items()))
        self.assertEqual(("SPEC-001", 3, False), (data["spec_id"], data["max_attempts"], data["complete"]))
        self.assertEqual(["K1", "K2"], data["blocked_tasks"])
        self.assertEqual([[("task_id", t), ("blocked_by", b)] for t in "PM" for b in ("K1", "K2")],
                         [list(s.items()) for s in data["stalled_tasks"]])
        self.assertEqual(tasks, data["tasks"])

    def test_complete(self):
        for tasks, complete in (([], False), ([task("A", status="done")], True),
                                ([task("A", status="done"), task("B")], False)):
            self.setup_plan(*tasks)
            self.assertIs(self.on(0, "status")[0]["complete"], complete)


class Serialization(Case):
    def test_canonical_file(self):
        self.write(self.tasks, (
            '{"z": [],\r\n "max_attempts": 9, "\u00e9": {}, "Z": {"b": [1, {"a": []}], "a": null},\r\n'
            '\t"tasks": [{"zz": 1.50, "reopen_history": [], "max_attempts": 4, "blocked_reason": "b",'
            '"last_error": "l", "started_at": "%s", "tier": "low", "attempts": 0, "_": [ ], "Id": { },'
            '"status": "running", "verification": "make", "files_scope": ["a"], "depends_on": null,'
            '"id": "A"}], "spec_id": "S"}\r\n') % OLD_STAMP)
        data = self.on(0, "record", "A", "--review")[0]
        self.assertEqual(["id", "depends_on", "files_scope", "verification", "status", "attempts", "tier",
                          "started_at", "last_error", "blocked_reason", "max_attempts", "reopen_history",
                          "Id", "_", "zz"], list(data))
        self.assertEqual("""{
  "spec_id": "S",
  "tasks": [
    {
      "id": "A",
      "depends_on": null,
      "files_scope": [
        "a"
      ],
      "verification": "make",
      "status": "in_review",
      "attempts": 0,
      "tier": "low",
      "started_at": "%s",
      "last_error": "l",
      "blocked_reason": "b",
      "max_attempts": 4,
      "reopen_history": [],
      "Id": {},
      "_": [],
      "zz": 1.50
    }
  ],
  "max_attempts": 9,
  "Z": {
    "b": [
      1,
      {
        "a": []
      }
    ],
    "a": null
  },
  "z": [],
  "\u00e9": {}
}
""" % OLD_STAMP, self.read().decode("utf-8"))
        self.unchanged(0, "record", "A", "--review")

    def test_idempotent_success_keeps_formatting(self):
        for status, args in (("in_review", ["--review"]), ("done", ["--success"]),
                             ("blocked", ["--block", "--reason", "r"])):
            text = json.dumps(plan(task("A", status=status)), indent=7).replace("\n", "\r\n")
            self.write(self.tasks, text)
            self.unchanged(0, "record", "A", *args)

    def test_metadata_is_verbatim(self):
        values = ["123456789012345678901234567890.123456789000", "1e400", "-0.0", "1E+2",
                  "18446744073709551616", '"\\u0041\\/\\ud83d\\udc1f<&>\u2028"', '"\\ud800"',
                  '"a\u2029b\u2028\u2029\\u2028\\\\u2029"',
                  '{"\u2028":["\u2029",{"b":"\\u2029\u2028\\/","n":123456789012345678901.2300}]}',
                  '{"b":1,"a":2,"b":3}', "[" * 200 + "]" * 200, "null", "true"]
        for value in values:
            with self.subTest(value=value[:40]):
                text = json.dumps(plan(task("A", x=0), x=0)).replace('"x": 0', '"x": ' + value)
                self.write(self.tasks, text)
                field = ('"x":' + value).encode("utf-8")
                # Only the stdout envelope escapes these two literal characters.
                emitted = field.replace(b"\xe2\x80\xa8", rb"\u2028").replace(b"\xe2\x80\xa9", rb"\u2029")
                for command in (("status",), ("next",), ("start", "A"), ("record", "A", "--fail")):
                    self.on(0, *command)
                    end = b',"escalate":false}' if command[0] == "record" else b"}"
                    self.assertEqual(1, self.raw.count(emitted + end), command)
                    if command[0] in ("start", "record"):
                        stored = re.sub(rb"\s+", b"", self.read())
                        self.assertEqual(2, stored.count(field + b"}"), command)

    def test_invalid_utf8_metadata_is_kept(self):
        replacement = b"\xef\xbf\xbd"
        # Include a nested key, an overlong sequence, a surrogate, valid
        # UTF-8, an existing escape and a truncated sequence after ASCII.
        prefix = b'"0123456789abcdef'
        middle = b'\\u0041\xf0\x9f\x90\x9f'
        token = prefix + b'\xc0\xaf\xed\xa0\x80' + middle + b'\xe2\x82"'
        nested = b'{"\x80":[' + token + b']}'
        pretty = b'{\n        "\x80": [\n          ' + token + b'\n        ]\n      }'
        repaired = b'{"' + replacement + b'":[' + prefix + replacement * 5 + middle + replacement * 2 + b'"]}'
        for original, stored, emitted in ((b'"\xff"', b'"\xff"', b'"' + replacement + b'"'),
                                          (nested, pretty, repaired)):
            self.fresh()
            source = json.dumps(plan(task("A", x="@"))).encode().replace(b'"@"', original)
            self.write(self.tasks, source)
            for args in (("status",), ("next",), ("start", "A"), ("record", "A", "--fail")):
                with self.subTest(value=original, args=args):
                    if REFERENCE is not None:
                        before = tree(self.dir)
                        twin, legacy = self.legacy_on(*args)
                    if args[0] in ("status", "next"):
                        self.unchanged(0, *args, reference=False)
                        self.assertEqual(source, self.read())
                    else:
                        self.on(0, *args, reference=False)
                        self.assertEqual(1, self.read().count(b'"x": ' + stored))
                    self.raw.decode("utf-8", "strict")
                    self.assertEqual(1, self.raw.count(b'"x":' + emitted))
                    if REFERENCE is not None:
                        # The legacy envelope leaked exactly the source bytes.
                        # Compare everything else, including the unmodified files.
                        self.assertEqual(1, legacy.out.count(b'"x":' + original))
                        expected = legacy.out.replace(b'"x":' + original, b'"x":' + emitted, 1)
                        self.compare([*args, "--tasks", self.tasks], before,
                                     Result(0, self.raw, b""), tree(self.dir),
                                     legacy._replace(out=expected), tree(twin), twin)

    def test_escaped_keys_and_ids(self):
        text = json.dumps(plan(task("T-1"))).replace('"T-1"', '"T\\u002d1", "caf\\u00e9<": {"\\u0061": 1}')
        self.write(self.tasks, text)
        self.on(0, "start", "T-1")
        stored = self.read().decode("utf-8")
        self.assertIn('"id": "T\\u002d1"', stored)
        self.assertIn('"caf\u00e9<": {\n        "\\u0061": 1\n', stored)

    def test_text_encoding(self):
        reason = "<a> & \"b\" \\ /\t\n\r\x01 \u00e9 \U0001f41f \u2028"
        encoded = '"<a> & \\"b\\" \\\\ /\\t\\n\\r\\u0001 \u00e9 \U0001f41f \\u2028"'
        self.setup_plan(task("A"))
        self.on(0, "record", "A", "--block", "--reason", reason)
        self.assertIn('"blocked_reason": ' + encoded, self.read().decode("utf-8"))
        self.assertIn(('"blocked_reason":' + encoded).encode("utf-8"), self.raw)
        self.on(0, "record", "A", "--reopen", "--reason", reason)
        self.assertEqual(1, self.read().count(('"reason": ' + encoded).encode("utf-8")))
        entry = self.load()["tasks"][0]["reopen_history"][0]
        self.assertEqual((reason, reason), (entry["reason"], entry["previous_blocked_reason"]))

    def test_every_write_is_canonical(self):
        self.setup_plan(task("B"), task("A", title="\u00e9"), note={"k": [1, 2]})
        for args in (["start", "A"], ["record", "A", "--review"], ["record", "A", "--fail", "--reason", "x"],
                     ["record", "A", "--block", "--reason", "y"], ["record", "A", "--reopen", "--reason", "z"],
                     ["start", "A"], ["record", "A", "--success"]):
            data = self.on(0, *args)[0]
            data.pop("escalate", None)
            self.assertEqual(canonical(plan(task("B"), data, note={"k": [1, 2]})), self.read())
            self.assertEqual(["tasks.json", "tasks.lock"], sorted(os.listdir(self.dir)))

    def test_large_integers(self):
        top = 2 ** 63 - 1
        self.setup_plan(task("A", status="running", attempts=top - 2, max_attempts=top), max_attempts=top)
        data = self.on(0, "record", "A", "--fail")[0]
        self.assertEqual((top - 1, False), (data["attempts"], data["escalate"]))
        self.assertEqual(top, self.on(0, "status")[0]["max_attempts"])
        self.on(0, "start", "A")
        data = self.on(0, "record", "A", "--fail")[0]
        self.assertEqual((top, True), (data["attempts"], data["escalate"]))
        self.setup_plan(task("A", status="blocked", attempts=2 ** 53 + 1))
        data = self.on(0, "record", "A", "--reopen", "--reason", "r")[0]
        self.assertEqual(2 ** 53 + 2, data["max_attempts"])
        self.setup_plan(task("A", status="blocked", attempts=top - 1000000))
        data = self.on(0, "record", "A", "--reopen", "--reason", "r", "--extra-attempts", "1000000")[0]
        self.assertEqual(top, data["max_attempts"])
        # An unusable task limit still falls back to the plan's limit.
        for limit in (1, 3):
            self.setup_plan(task("A", status="running", attempts=0, max_attempts=2 ** 64),
                            max_attempts=limit)
            data = self.on(0, "record", "A", "--fail")[0]
            self.assertEqual((1, limit == 1, 2 ** 64),
                             (data["attempts"], data["escalate"], data["max_attempts"]))

        # A counter outside the signed range must never be treated as zero.
        for status, flags in (("running", ("--fail",)), ("blocked", ("--reopen", "--reason", "r"))):
            with self.subTest(flags=flags):
                self.setup_plan(task("A", status=status, attempts=2 ** 63, max_attempts=2 ** 64))
                if REFERENCE is not None:
                    twin, legacy = self.legacy_on("record", "A", *flags)
                self.unchanged(2, "record", "A", *flags, reference=False)
                if REFERENCE is None:
                    continue
                # v1.3.0 reset the counter on failure and reopened without
                # granting an extra attempt when the counter was unreadable.
                if flags == ("--fail",):
                    stored = task("A", attempts=1, tier="medium", max_attempts=2 ** 64)
                    emitted = dict(stored, escalate=False)
                else:
                    stamp = json.loads(legacy.out)["data"]["reopen_history"][0]["at"]
                    self.recent(stamp)
                    history = [dict(at=stamp, reason="r", previous_blocked_reason="", extra_attempts=0)]
                    stored = task("A", attempts=2 ** 63, max_attempts=2 ** 64, reopen_history=history)
                    emitted = stored
                envelope = dict(ok=True, command="record", data=emitted, errors=[])
                self.assertEqual(json.dumps(envelope, separators=(",", ":")).encode() + b"\n", legacy.out)
                self.assertEqual({"tasks.json": canonical(plan(stored)), "tasks.lock": b"<lock>"}, tree(twin))


def main():
    global TUNA, REFERENCE
    parser = argparse.ArgumentParser(description="Black-box contract tests for tuna.")
    parser.add_argument("tuna", help="path to the tuna binary under test")
    parser.add_argument("--reference", help="path to an earlier binary to compare with")
    parser.add_argument("-k", dest="pattern", action="append", help="only run matching tests")
    parser.add_argument("-v", "--verbose", action="store_true")
    options = parser.parse_args()
    for path in filter(None, (options.tuna, options.reference)):
        if not os.path.isfile(path):
            parser.error("not a file: %s" % path)
    TUNA = os.path.abspath(options.tuna)
    REFERENCE = options.reference and os.path.abspath(options.reference)
    loader = unittest.TestLoader()
    if options.pattern:
        loader.testNamePatterns = ["*%s*" % p for p in options.pattern]
    suite = loader.loadTestsFromModule(sys.modules[__name__])
    if not suite.countTestCases():
        parser.error("no tests match")
    result = unittest.TextTestRunner(verbosity=2 if options.verbose else 1).run(suite)
    return 0 if result.wasSuccessful() else 1


if __name__ == "__main__":
    sys.exit(main())
