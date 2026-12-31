"""Integrity checks for the fields consumed by individual state transitions."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


MAX_INT = 2 ** 63 - 1
START = ("start", "A")
FAIL = ("record", "A", "--fail", "--reason", "failure")
REOPEN = ("record", "A", "--reopen", "--reason", "approved")


def row(name="A", status="pending", **fields):
    task = {"id": name, "status": status, "files_scope": [name + ".c"], "tier": "low"}
    task.update(fields)
    return {key: value for key, value in task.items() if value is not Ellipsis}


def raw_plan(root_fields=b"", task_fields=b""):
    # Keep duplicate keys, escape spellings, and invalid bytes intact.
    task = json.dumps(row()).encode()
    return b'{' + root_fields + b'"tasks":[{' + task_fields + task[1:] + b']}\r\n'


class Transitions(unittest.TestCase):
    def setUp(self):
        workspace = tempfile.TemporaryDirectory()
        self.addCleanup(workspace.cleanup)
        self.root = Path(workspace.name)
        self.path = self.root / "tasks.json"

    def run_raw(self, snapshot, command, expected):
        self.path.write_bytes(snapshot)
        result = subprocess.run([TUNA, *command, "--tasks", self.path.name], cwd=self.root,
                                capture_output=True, timeout=30)
        self.assertEqual(expected, result.returncode, (command, result.stderr, result.stdout[:200]))
        if command[0] in ("start", "record"):
            self.assertEqual({"tasks.json", "tasks.lock"}, {item.name for item in self.root.iterdir()})
        stored = self.path.read_bytes()
        if expected:
            self.assertEqual(snapshot, stored)
        return result, stored

    def invoke(self, tasks, command, *, error=None, domain=None, limit=3):
        document = {"extra": [None, 2 ** 80], "tasks": tasks, "max_attempts": limit, "spec_id": "S"}
        # A rewrite of the same logical document would change these exact bytes.
        snapshot = (json.dumps(document, indent="\t").replace("\n", "\r\n") + "\r\n").encode()
        expected = 2 if error else 1 if domain else 0
        result, stored = self.run_raw(snapshot, command, expected)
        if error:
            self.assertEqual(b"", result.stdout)
            self.assertEqual([error], result.stderr.decode("utf-8").splitlines())
            return
        self.assertEqual(b"", result.stderr)
        envelope = json.loads(result.stdout)
        self.assertEqual(command[0], envelope["command"])
        if domain:
            self.assertFalse(envelope["ok"])
            self.assertEqual([domain], [e["code"] for e in envelope["errors"]])
            return
        self.assertTrue(envelope["ok"])
        self.assertEqual([], envelope["errors"])
        data = envelope["data"]
        updated = json.loads(stored)
        self.assertEqual(document["extra"], updated["extra"])
        self.assertEqual(document["max_attempts"], updated["max_attempts"])
        self.assertEqual(tasks[1:], updated["tasks"][1:])
        self.assertEqual({k: v for k, v in data.items() if k != "escalate"}, updated["tasks"][0])
        return data

    def test_invalid_member_names_never_reach_a_transition(self):
        for bad, reason in ((b'\xff', "invalid UTF-8"), (rb'\ud800', "unpaired surrogate"),
                            (rb'\uDFFF', "unpaired surrogate")):
            broken = b'"prefix' + bad + b'":1,'
            literal = b'"prefix\xef\xbf\xbd":2,'
            escaped = rb'"prefix\ufffd":3,'
            for fields in (broken, broken + literal, escaped + broken):
                for location in ("plan root", "task"):
                    source = raw_plan(fields) if location == "plan root" else raw_plan(b"", fields)
                    for command in (("status",), START, ("record", "A", "--success")):
                        with self.subTest(fields=fields, location=location, command=command):
                            result, _ = self.run_raw(source, command, 2)
                            self.assertEqual(b"", result.stdout)
                            self.assertEqual([f"{reason} in {location} key"], result.stderr.decode().splitlines())

    def test_valid_member_names_and_duplicate_precedence(self):
        fields = (b'"a\xef\xbf\xbd":1,' + rb'"a\uFFFD":2,"b\ufffd":3,"c\ud83d\udc1f":4,'
                  rb'"d\\ud800":5,"a\/b":6,"a/b":7,"quote\"slash\\":8,')
        expected = {"a\ufffd": 2, "b\ufffd": 3, "c\U0001f41f": 4,
                    r"d\ud800": 5, "a/b": 7, 'quote"slash\\': 8}
        source = raw_plan(fields, fields + b'"status":"blocked",')
        result, stored = self.run_raw(source, START, 0)
        self.assertEqual(b"", result.stderr)
        output = json.loads(result.stdout)["data"]
        saved = json.loads(stored)
        self.assertEqual("running", output["status"])
        for obj in (saved, saved["tasks"][0], output):
            self.assertEqual(expected, {key: obj[key] for key in expected})
        self.assertEqual(2, stored.count(b'"a\xef\xbf\xbd":'))
        self.assertEqual(2, stored.count(b'"a/b":'))

    def test_nested_keys_and_values_stay_opaque(self):
        fields = b'"x":{"\xff":"\x80","\\ud800":"\\udc00"},'
        source = raw_plan(fields, fields)
        result, stored = self.run_raw(source, START, 0)
        self.assertEqual(b"", result.stderr)
        self.assertEqual(2, stored.count(b'"\xff": "\x80"'))
        self.assertEqual(2, stored.count(rb'"\ud800": "\udc00"'))
        self.assertIn(b'"x":{"\xef\xbf\xbd":"\xef\xbf\xbd","\\ud800":"\\udc00"}', result.stdout)

    def test_invalid_dependencies(self):
        for value in ("B", 1, False, {}, [None], ["B", 2], ["missing", []]):
            with self.subTest(value=value):
                self.invoke([row(depends_on=value), row("B", "done")], START,
                            error='task "A": depends_on must be an array of strings or null')

    def test_invalid_candidate_and_active_scopes(self):
        cases = [
            ("must be an array", [Ellipsis, None, "file", 0, False, {}]),
            ("entries must be strings", [[None], ["valid", 0], ["valid", []], [{}, "valid"]]),
            ("contains an invalid path", [["valid", bad] for bad in
             ("", "/abs", "../a", "a/../b", "C:x", "a\\b", "*.c", "a?", "a[b")]),
        ]
        for message, values in cases:
            for value in values:
                for status in ("pending", "running", "in_review"):
                    with self.subTest(value=value, status=status):
                        name = "A" if status == "pending" else "B"
                        target = row(name, status, files_scope=value)
                        tasks = [target] if name == "A" else [row(), target]
                        self.invoke(tasks, START, error=f'task "{name}": files_scope {message}')

    def test_active_scope_is_checked_even_with_empty_candidate(self):
        self.invoke([row(files_scope=[]), row('B"\n', "running", files_scope=None)], START,
                    error=r'task "B\"\n": files_scope must be an array')

    def test_late_corruption_precedes_pairwise_collisions(self):
        rows = [row(files_scope=[f"./tree/{i}.c" for i in range(1000)])]
        rows.extend(row(f"other{i}", "running") for i in range(1000))
        rows.append(row("last", "in_review", files_scope=["good", ".."]))
        self.invoke(rows, START, error='task "last": files_scope contains an invalid path')

    def test_start_uses_only_relevant_fields(self):
        for deps in (Ellipsis, None, [], ["done"]):
            with self.subTest(deps=deps):
                data = self.invoke([row(depends_on=deps, files_scope=[]),
                                    row("done", "done", files_scope=None),
                                    row("later", "pending", files_scope=[False]),
                                    row("stuck", "blocked", files_scope=["../bad"]),
                                    row("busy", "running", files_scope=[], depends_on=False)], START)
                self.assertEqual("running", data["status"])
                self.assertEqual(deps, data.get("depends_on", Ellipsis))
        data = self.invoke([row(files_scope=["./src//main.c"]), row("B", "in_review", files_scope=[])], START)
        self.assertEqual("running", data["status"])
        self.assertEqual(["./src//main.c"], data["files_scope"])

    def test_valid_prerequisites_still_produce_domain_errors(self):
        self.invoke([row(depends_on=["B"]), row("B", "running")], START, domain="UNMET_DEPENDENCIES")
        self.invoke([row(files_scope=["./lib//a.c"]), row("B", "in_review", files_scope=["lib/"])],
                    START, domain="SCOPE_COLLISION")

    def test_corrupt_counters_never_reset(self):
        for value in (None, False, True, "1", [], {}, -1, 0.0, 1.5, 1e100, MAX_INT + 1, -2 ** 63 - 1):
            for status, command in (("running", FAIL), ("in_review", FAIL), ("blocked", REOPEN)):
                with self.subTest(value=value, status=status):
                    self.invoke([row(status=status, attempts=value, max_attempts=2 ** 64)], command,
                                error='task "A": attempts must be a nonnegative 64-bit integer')

    def test_unrelated_records_do_not_consume_counters(self):
        data = self.invoke([row(status="running", attempts="bad", files_scope=None)],
                           ("record", "A", "--success"))
        self.assertEqual(("done", "bad"), (data["status"], data["attempts"]))

    def test_omitted_counter_and_limit_fallback(self):
        data = self.invoke([row(status="running", max_attempts=2 ** 64)], FAIL, limit=1)
        self.assertEqual((1, "blocked", True), (data["attempts"], data["status"], data["escalate"]))
        data = self.invoke([row(status="blocked")], REOPEN)
        self.assertNotIn("attempts", data)
        self.assertNotIn("max_attempts", data)
        self.assertEqual(0, data["reopen_history"][0]["extra_attempts"])
        data = self.invoke([row(status="blocked", attempts=2, max_attempts="bad")], REOPEN, limit=None)
        self.assertEqual("bad", data["max_attempts"])
        self.assertEqual(0, data["reopen_history"][0]["extra_attempts"])

    def test_counter_boundaries(self):
        data = self.invoke([row(status="running", attempts=MAX_INT - 1)], FAIL, limit=MAX_INT)
        self.assertEqual((MAX_INT, True), (data["attempts"], data["escalate"]))
        data = self.invoke([row(status="blocked", attempts=MAX_INT - 1)], REOPEN)
        self.assertEqual(MAX_INT, data["max_attempts"])
        self.invoke([row(status="running", attempts=MAX_INT)], FAIL, error="attempts exceeds integer range")
        self.invoke([row(status="blocked", attempts=MAX_INT)], REOPEN, error="max_attempts exceeds integer range")


if __name__ == "__main__":
    TUNA = Path(sys.argv.pop(1)).resolve()
    unittest.main()
