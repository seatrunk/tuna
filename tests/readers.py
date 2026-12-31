#!/usr/bin/env python3
"""Exercise 256 live readers against the production binary on Linux x86-64."""

import fcntl
import json
import os
import select
import subprocess
import sys
import unittest

sys.dont_write_bytecode = True
import contract


COUNT = 256
# Each process signals readiness and waits for EOF on a shared pipe. exec keeps
# the PID and passes the exact argv of the production command, without eval.
GATE = 'printf "!"; if read -r unused; then exit 70; fi; exec "$@"'


class Readers(contract.Case):
    def command(self, *args):
        return [contract.TUNA, *args, "--tasks", self.tasks]

    @staticmethod
    def reap(proc):
        if proc.poll() is None:
            proc.kill()
        proc.wait(timeout=10)
        proc.stdout.close()

    def available(self, proc):
        self.assertTrue(select.select([proc.stdout], [], [], 30)[0], proc.pid)

    def queue(self, gate, *args):
        proc = subprocess.Popen(
            ["/bin/sh", "-ec", GATE, "gate", *self.command(*args)], cwd=self.dir,
            stdin=gate, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0)
        self.addCleanup(self.reap, proc)
        self.available(proc)
        self.assertEqual(proc.stdout.read(1), b"!", proc.pid)
        return proc

    def snapshot(self, status):
        result = self.run_tuna(["status", "--tasks", self.tasks])
        self.assertEqual((0, b""), (result.code, result.err))
        tasks = json.loads(result.out)["data"]["tasks"]
        self.assertEqual([status], [row["status"] for row in tasks])
        self.assertEqual(self.load()["tasks"], tasks)
        return result.out

    def test_readers_and_atomic_replacement(self):
        self.write(self.tasks, contract.plan(contract.task("one", note="x" * 131072)))
        before = self.snapshot("pending")
        read_end, write_end = os.pipe()
        with os.fdopen(read_end, "rb") as gate, os.fdopen(write_end, "wb"):
            readers = [self.queue(gate, "status") for _ in range(COUNT)]
            starter = self.queue(gate, "start", "one")
            # Leave every reader alive even after it starts emitting its snapshot.
            for proc in readers:
                capacity = fcntl.fcntl(proc.stdout, fcntl.F_SETPIPE_SZ, 4096)
                self.assertGreater(len(before), capacity)

        # Closing the sole write end releases the starter and every reader.
        response, _ = starter.communicate(timeout=30)
        self.assertEqual(0, starter.returncode, response[:200])
        self.assertEqual("running", json.loads(response)["data"]["status"])
        running = self.snapshot("running")
        for proc in readers:
            self.available(proc)
            self.assertIsNone(proc.poll(), proc.pid)

        # Each reader has emitted some bytes. A second commit must succeed while
        # their stdout pipes are still full, without changing any in-flight reply.
        done = self.run_tuna(["record", "--success", "one", "--tasks", self.tasks])
        self.assertEqual((0, b""), (done.code, done.err))
        self.snapshot("done")
        old = 0
        for proc in readers:
            self.assertIsNone(proc.poll(), proc.pid)
            output, _ = proc.communicate(timeout=30)
            self.assertEqual(0, proc.returncode, output[:200])
            self.assertTrue(output in (before, running), (proc.pid, output[:200]))
            old += int(output == before)
        self.snapshot("done")
        print(f"{COUNT} concurrent readers: {old} pending, {COUNT - old} running")


if __name__ == "__main__":
    contract.TUNA = os.path.abspath(sys.argv.pop(1))
    unittest.main()
