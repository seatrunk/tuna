#!/usr/bin/env python3
"""Check repository contracts offline, optionally replaying the README demo."""

import argparse
import ast
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile
import textwrap
import unittest
from urllib.parse import unquote, urlsplit


ROOT = Path(__file__).resolve().parents[1]
WORKFLOWS = ROOT / ".github" / "workflows"
BINARY = None
TASK_KEYS = ("id depends_on files_scope verification status attempts tier started_at "
             "last_error blocked_reason max_attempts reopen_history").split()
ROOT_KEYS = ["spec_id", "tasks", "max_attempts"]
ARTIFACTS = {"linux-amd64", "linux-arm64", "windows-amd64.exe", "windows-arm64.exe", "darwin-universal"}
# Trust anchors are outside the vendored directory. An intentional upgrade
# must update the sources, provenance table, license and these pins together.
YYJSON = {
    "Upstream": "https://github.com/ibireme/yyjson",
    "Version": "0.13.0",
    "Tag object": "138b4a7e757426bbbaa11ca37f257ce8d8489007",
    "Commit": "6447536015f3d600f3d65323b10976103b337ca7",
}
DIGESTS = {
    "LICENSE": "45e384d3d52c73cba3a64d6e6c25d47cd738cd8a55c30629e3201046eda62947",
    "yyjson.c": "d2d58ef0a3b2267862dc363832c4f3185fd375aea933d5d3419d1a940d6ece2e",
    "yyjson.h": "ef803cda5c06b8962face6dfa39c3284b3bcf3e73f4d7317664690cc779679ca",
}


def read(path):
    return (ROOT / path).read_text(encoding="utf-8")


def match(expression, text):
    found = re.search(expression, text, re.MULTILINE)
    if not found:
        raise AssertionError("Missing pattern %r" % expression)
    return found.group(1)


def workflow_text(text):
    """Keep indented block keys and discard full-line and trailing comments."""
    lines = (re.sub(r"(^|\s)#.*", "", line).rstrip() for line in text.splitlines())
    return "\n".join(line for line in lines if line)


def mapping(block):
    """Split one level of the repository's block-style workflow mappings."""
    fields = {}
    key = None
    for line in block.splitlines():
        if line.startswith(" ") and key is not None:
            fields[key].append(line)
            continue
        found = re.fullmatch(r"([a-zA-Z0-9_-]+):(?:\s+(.*))?", line)
        if not found or found[1] in fields:
            raise AssertionError("Expected a unique block key, got %r" % line)
        key = found[1]
        fields[key] = [found[2]] if found[2] else []
    return {key: textwrap.dedent("\n".join(body)).strip() for key, body in fields.items()}


def simple_mapping(value):
    if value.startswith("{") and value.endswith("}"):
        value = "\n".join(entry.strip() for entry in value[1:-1].split(","))
    return mapping(value)


def permissions(value):
    if value == "{}":
        return {}
    result = simple_mapping(value)
    if not result or not set(result.values()) <= {"read", "none", "write"}:
        raise AssertionError("Expected explicit permission scopes, got %r" % value)
    return result


def dependencies(job):
    needs = job.get("needs", "")
    return set(re.findall(r"[a-zA-Z_][a-zA-Z0-9_-]*", needs))


def check_actions(text):
    lines = text.splitlines()
    for i, line in enumerate(lines):
        value = line.lstrip()
        if not re.search(r"""(?:^|^-\s*|[{,]\s*)["']?uses["']?\s*:""", value):
            continue
        ref = match(r"^(?:- )?uses: (\S+)$", value)
        if ref.startswith("./"):
            target = (ROOT / ref).resolve()
            if ROOT not in target.parents or not target.exists():
                raise AssertionError("Invalid local action or workflow: " + ref)
        elif not re.fullmatch(r"[a-zA-Z0-9_.-]+/[a-zA-Z0-9_./-]+@[0-9a-f]{40}", ref):
            raise AssertionError("Action must be pinned by full lowercase commit SHA: " + ref)
        if ref.lower().startswith("actions/checkout@"):
            indent = len(line) - len(value) - (0 if value.startswith("- ") else 2)
            step = []
            for option in lines[i + 1:]:
                if len(option) - len(option.lstrip()) <= indent:
                    break
                step.append(option)
            options = mapping(textwrap.dedent("\n".join(step)))
            inputs = simple_mapping(options.get("with", ""))
            if inputs.get("persist-credentials") != "false":
                raise AssertionError("Each checkout must disable persisted credentials")


def workflow(name, text):
    text = workflow_text(text)
    if "pull_request_target" in text:
        raise AssertionError("pull_request_target is forbidden")
    check_actions(text)
    root = mapping(text)
    rights = permissions(root["permissions"])
    if "write" in rights.values():
        raise AssertionError("Write permissions must be job-local")
    events = mapping(root["on"])
    jobs = {}
    for job_id, block in mapping(root["jobs"]).items():
        job = mapping(block)
        scopes = permissions(job["permissions"]) if "permissions" in job else rights
        writes = {scope for scope, access in scopes.items() if access == "write"}
        if name == "release.yml" and job_id == "publish":
            if writes != {"contents", "attestations", "id-token"}:
                raise AssertionError("Unexpected publish write scopes: %r" % writes)
        elif writes or "gh release create" in block:
            raise AssertionError("Only the guarded release publish job may publish: " + job_id)
        jobs[job_id] = job
    return events, jobs


class Workflows(unittest.TestCase):
    def test_all_workflows(self):
        names = {path.name for path in WORKFLOWS.iterdir() if path.suffix in (".yml", ".yaml")}
        self.assertTrue({"ci.yml", "release.yml"} <= names, names)
        for name in sorted(names):
            with self.subTest(workflow=name):
                workflow(name, read(WORKFLOWS / name))

    def test_ci(self):
        source = read(WORKFLOWS / "ci.yml")
        events, jobs = workflow("ci.yml", source)
        self.assertTrue({"push", "pull_request", "workflow_call"} <= events.keys())
        for job in ("unix", "windows-native", "sanitizers"):
            steps = jobs[job]["steps"]
            self.assertIn("cmake --build", steps)
            self.assertRegex(steps, r"ctest --test-dir build .*--no-tests=error")
        self.assertIn("tests/test_repository.py --binary build/tuna", jobs["unix"]["steps"])
        self.assertIn("TUNA_SANITIZERS=ON", jobs["sanitizers"]["steps"])
        self.assertIn("TUNA_ARENA_ISOLATED", jobs["sanitizers"]["steps"])
        for platform in ("linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"):
            self.assertIn(platform, jobs["unix"]["strategy"])
        for arch in ("amd64", "arm64"):
            for compiler in ("clang-cl", "cl"):
                self.assertIn("cc: %s, arch: %s" % (compiler, arch), jobs["windows-native"]["strategy"])

    def test_release(self):
        source = read(WORKFLOWS / "release.yml")
        events, jobs = workflow("release.yml", source)
        self.assertIn("push", events)
        self.assertLessEqual(events.keys(), {"push", "workflow_dispatch"})
        tags = ast.literal_eval(mapping(events["push"])["tags"])
        self.assertEqual(["v[0-9]+.[0-9]+.[0-9]+"], tags)
        self.assertEqual("./.github/workflows/ci.yml", jobs["suite"]["uses"])
        self.assertTrue({"prepare", "suite", "assemble", "install"} <= dependencies(jobs["publish"]))
        self.assertIn("prepare", dependencies(jobs["build"]))
        self.assertIn("build", dependencies(jobs["macos-smoke"]))
        self.assertTrue({"build", "macos-smoke"} <= dependencies(jobs["assemble"]))
        for job in jobs.values():
            self.assertEqual("false", job.get("continue-on-error", "false"))
        prepare = jobs["prepare"]["steps"]
        self.assertRegex(prepare, r"GITHUB_REF_TYPE|github\.ref_type")
        self.assertRegex(prepare, r"releasecheck(?:\.exe)?\s+--tag\s+.*GITHUB_REF_NAME")
        self.assertIn("--changelog CHANGELOG.md", prepare)
        for artifact in ARTIFACTS:
            self.assertIn(artifact.removesuffix(".exe"), jobs["build"]["strategy"])
        self.assertIn("packaging/distribution.py build", jobs["build"]["steps"])
        self.assertIn("tests/distribution.py", jobs["macos-smoke"]["steps"])
        self.assertIn("packaging/distribution.py assemble", jobs["assemble"]["steps"])
        self.assertIn("packaging/installer.py", jobs["assemble"]["steps"])
        self.assertIn("needs.prepare.outputs.changes", jobs["assemble"]["steps"])
        self.assertIn("tests/direct_install.py", jobs["install"]["steps"])
        self.assertIn("needs.assemble.outputs.notes", jobs["install"]["steps"])
        self.assertIn("assemble", dependencies(jobs["install"]))
        self.assertIn("tests/install.py", jobs["install"]["steps"])
        self.assertIn("needs.assemble.outputs.checksums", jobs["install"]["steps"])
        for os_name in ("windows", "linux", "darwin"):
            for cpu in ("amd64", "arm64"):
                self.assertIn(f"platform: {os_name}/{cpu}", jobs["install"]["strategy"])
        publish = jobs["publish"]
        condition = " ".join(publish["if"].split()).removeprefix(">- ")
        guards = {"github.event_name == 'push'", "github.ref_type == 'tag'",
                  "github.repository == 'seatrunk/tuna'", "github.event.created == true",
                  "github.event.deleted == false", "github.event.forced == false",
                  "needs.prepare.outputs.version == github.ref_name",
                  "needs.suite.result == 'success'", "needs.assemble.result == 'success'",
                  "needs.install.result == 'success'"}
        self.assertLessEqual(guards, {term.strip() for term in condition.split("&&")})
        self.assertNotRegex(condition, r"\|\||\balways\s*\(")
        steps = publish["steps"]
        self.assertNotIn("actions/checkout@", steps)
        self.assertIn("subject-path: dist/*", steps)
        self.assertIn("needs.assemble.outputs.checksums", steps)
        self.assertIn("needs.assemble.outputs.notes", steps)
        self.assertIn("tuna.sigstore.json", steps)
        self.assertIn("tuna-$GITHUB_REF_NAME-setup.zip", steps)
        self.assertIn("--verify-tag", steps)
        order = ["sha256sum --strict --check SHA256SUMS", "uses: actions/attest-build-provenance@",
                 "gh release create"]
        positions = [steps.index(token) for token in order]
        self.assertEqual(sorted(positions), positions)

    def test_workflow_guard_controls(self):
        pinned = "actions/checkout@" + "a" * 40
        sample = ("on:\n  push:\npermissions:\n  contents: read\njobs:\n  build:\n"
                  "    steps:\n      - uses: " + pinned + " # pinned\n"
                  "        with:\n          persist-credentials: false\n")
        workflow("ci.yml", sample)
        for original, replacement in (
                (pinned, "actions/checkout@v7"), (pinned, pinned[:-1]), (pinned, pinned.upper()),
                ("uses: " + pinned, "{uses: " + pinned + "}"), ("uses:", '"uses":'),
                ("push:", "pull_request_target:"), ("contents: read", "contents: write"),
                ("permissions:\n  contents: read", "permissions: write-all"),
                ("persist-credentials: false", "persist-credentials: true"),
                ("    steps:", "    permissions:\n      contents: write\n    steps:")):
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                workflow("ci.yml", sample.replace(original, replacement))
        self.assertEqual("url#section", workflow_text("url#section # explanation"))


class SourceTree(unittest.TestCase):
    def test_native_build(self):
        cmake = read("CMakeLists.txt")
        version = match(r"^project\(tuna VERSION (\d+\.\d+\.\d+) LANGUAGES C\)$", cmake)
        target = "`v" + version + "`"
        self.assertIn('set(TUNA_VERSION "dev" CACHE STRING', cmake)
        self.assertIn(target, read("README.md"))
        self.assertIn(target, read("packaging/README.md"))
        self.assertIn(target, read("docs/migration.md"))
        changelog = read("CHANGELOG.md")
        self.assertTrue(target in changelog.split("## [Unreleased]", 1)[1].split("\n## ", 1)[0]
                        or re.search(r"^## \[" + re.escape(version) + r"\] - ", changelog, re.M))
        self.assertIn("set(CMAKE_C_STANDARD 17)", cmake)
        self.assertIn("set(CMAKE_C_STANDARD_REQUIRED ON)", cmake)
        self.assertIn("set(CMAKE_C_EXTENSIONS OFF)", cmake)
        self.assertIn("third_party/yyjson/yyjson.c", cmake)
        forbidden = re.compile(
            r"\b(?:setup-go|go-version(?:-file)?|gofmt|golang|go\.(?:mod|sum|work)|go(?:\.exe)?\s+"
            r"(?:build|install|run|test|vet|env|list|generate|tool|mod|version)|"
            r"(?:GOARCH|GOOS|CGO_ENABLED|GOTOOLCHAIN)\s*[:=])\b", re.I)
        sources = [ROOT / "CMakeLists.txt", ROOT / "tests/CMakeLists.txt"]
        sources += list(WORKFLOWS.glob("*.y*ml")) + list((ROOT / "cmake").rglob("*.cmake"))
        sources += list((ROOT / ".github/scripts").glob("*.ps1"))
        sources += list((ROOT / ".github/scripts").glob("*.sh"))
        for path in sources:
            self.assertNotRegex(workflow_text(read(path)), forbidden, str(path))
        for folder in (ROOT, ROOT / "cmd", ROOT / "internal", ROOT / "include", ROOT / "src", ROOT / "tests",
                       ROOT / "tools", ROOT / "packaging", ROOT / "bench", ROOT / "third_party"):
            files = folder.glob("*") if folder == ROOT else folder.rglob("*")
            for path in files:
                self.assertNotIn(path.name, {"go.mod", "go.sum", "go.work", "go.work.sum"}, str(path))
                self.assertNotEqual(".go", path.suffix, str(path))
                if path.suffix == ".py" and path != Path(__file__).resolve():
                    # Inspect command arguments, leaving inert verification examples alone.
                    tree = ast.parse(read(path), filename=str(path))
                    for node in ast.walk(tree):
                        if isinstance(node, ast.Call) and node.args:
                            name = getattr(node.func, "attr", getattr(node.func, "id", ""))
                            if name not in ("run", "Popen", "check_call", "check_output", "call",
                                            "system", "execv", "execute", "output", "tool", "which"):
                                continue
                            arg = node.args[0]
                            if isinstance(arg, (ast.List, ast.Tuple)) and arg.elts:
                                arg = arg.elts[0]
                            if isinstance(arg, ast.Constant) and isinstance(arg.value, str):
                                if arg.value.lower() in ("go", "go.exe", "gofmt"):
                                    self.fail("Go tool in %s:%d" % (path, node.lineno))

    def test_vendor(self):
        directory = ROOT / "third_party" / "yyjson"
        metadata = read(directory / "README.md")
        for key, value in YYJSON.items():
            entry = match(r"^\| " + re.escape(key) + r" \| ([^|]+) \|$", metadata)
            self.assertEqual(value, entry.strip("`"), key)
        header = read(directory / "yyjson.h")
        self.assertEqual(YYJSON["Version"], match(r'^#define YYJSON_VERSION_STRING\s+"([^"]+)"', header))
        lines = read(directory / "SHA256SUMS").splitlines()
        self.assertEqual(len(DIGESTS), len(lines))
        self.assertEqual(set(lines), {"%s  %s" % (digest, name) for name, digest in DIGESTS.items()})
        for name, digest in DIGESTS.items():
            path = directory / name
            self.assertFalse(path.is_symlink())
            self.assertEqual(digest, hashlib.sha256(path.read_bytes()).hexdigest(), name)
        notices = read("THIRD_PARTY_NOTICES.md")
        self.assertIn("yyjson " + YYJSON["Version"], notices)
        self.assertIn(read(directory / "LICENSE").strip(), notices)
        self.assertIn("GNU AFFERO GENERAL PUBLIC LICENSE", read("LICENSE.md"))

    def test_setup_release_links(self):
        # Render the proposed release header without making a tag or publishing assets.
        tag = "v" + match(r"^project\(tuna VERSION (\d+\.\d+\.\d+) LANGUAGES C\)$",
                          read("CMakeLists.txt"))
        render = textwrap.dedent("""\
            import sys
            sys.path.insert(0, "packaging")
            import installer
            import signatures
            identity = signatures.Identity(sys.argv[1], "b" * 40, "-", "-", "-")
            notes = installer.installation_notes(identity, "a" * 64, "c" * 64)
            sys.stdout.buffer.write(notes.encode("utf-8"))
        """)
        output = subprocess.check_output(
            [sys.executable, "-B", "-c", render, tag], encoding="utf-8", cwd=ROOT,
            env=dict(os.environ, PYTHONIOENCODING="ascii"))
        base = f"https://github.com/seatrunk/tuna/releases/download/{tag}"
        self.assertIn(f"({base}/tuna-{tag}-setup.zip)", output)
        self.assertIn(f"({base}/SHA256SUMS)", output)
        self.assertEqual(output.count("a" * 64), 4)
        self.assertEqual(output.count("c" * 64), 4)
        self.assertEqual(output.count("context-string:seatrunk/tuna/release/v2"), 2)
        self.assertEqual(output.count(f'packaging/direct.py {tag} {"a" * 64} {"b" * 40} - - - {"c" * 64} --dir'), 2)
        self.assertEqual(output.count(f"{base}/tuna-{tag}-setup.zip"), 3)
        self.assertNotIn("gh run download", output)
        self.assertNotIn("gh api", output)
        self.assertIn('sh "$d/setup/tuna-' + tag + '/install.sh"', output)
        self.assertIn("--no-pause", output)
        for doc in ("installation", "migration", "agents"):
            self.assertIn(f"/blob/{tag}/docs/{doc}.md)", output)
        for entry in ("install.cmd", "sh install.sh", "INSTALL.txt", "tuna version"):
            self.assertIn(entry, output)

    def test_distribution_inputs(self):
        source = read("packaging/distribution.py")
        # Read literal declarations without importing code that builds packages.
        constants = {}
        for node in ast.parse(source).body:
            if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name):
                name = node.targets[0].id
                if name in ("YYJSON", "YYJSON_COMMIT", "TARGETS", "NOTICES"):
                    constants[name] = ast.literal_eval(node.value)
        self.assertEqual(YYJSON["Version"], constants["YYJSON"])
        self.assertEqual(YYJSON["Commit"], constants["YYJSON_COMMIT"])
        targets = {name + (".exe" if name.startswith("windows-") else "") for name in constants["TARGETS"]}
        self.assertEqual(ARTIFACTS, targets)
        directory = ROOT / "packaging/licenses"
        self.assertEqual({p.name for p in directory.iterdir() if p.is_file()}, set(constants["NOTICES"]))
        for name, digest in constants["NOTICES"].items():
            self.assertEqual(digest, hashlib.sha256((directory / name).read_bytes()).hexdigest(), name)
        for item in ("LICENSE.md", "THIRD_PARTY_NOTICES.md", "SHA256SUMS", "PROVENANCE.json",
                     "SBOM.spdx.json", "tests/distribution.py"):
            self.assertIn(item, source)
        smoke = read("tests/distribution.py")
        self.assertIn('("version", "--version")', smoke)
        self.assertIn("run(arg) == encoded", smoke)


def relative_links(markdown):
    urls = re.findall(r'\[[^]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)', markdown)
    urls.extend(re.findall(r'\b(?:src|href)="([^"]+)"', markdown))
    for link in urls:
        target = urlsplit(link)
        if not target.scheme and not target.netloc:
            yield unquote(target.path), unquote(target.fragment)


def relative_targets(markdown):
    return (path for path, _ in relative_links(markdown) if path)


def heading_ids(markdown):
    # The linked headings use ASCII, spaces and punctuation with unique slugs.
    for title in re.findall(r"^#{1,6} +(.+)$", markdown, re.MULTILINE):
        yield re.sub(r"[^\w -]", "", title.lower()).replace(" ", "-")


def quickstart():
    content = read("README.md")
    body = match(r"^## Quickstart[^\n]*\n([\s\S]*?)(?=^## |\Z)", content)
    return dict(re.findall(r"^```(\w+)\n([\s\S]*?)\n```[ \t]*$", body, re.MULTILINE))


def demo():
    blocks = quickstart()
    spec = blocks["markdown"]
    tasks = json.loads(blocks["json"])
    row, = tasks["tasks"]
    name = row["id"]
    commands = [
        ["validate"], ["next"], ["start", name],
        ["record", name, "--review"], ["record", name, "--success"], ["status"],
    ]
    lines = [line.strip() for line in blocks["bash"].splitlines() if line.strip()]
    if len(lines) != 2 * len(commands):
        raise AssertionError("Expected six Quickstart command and envelope pairs")
    for args, command, comment in zip(commands, lines[::2], lines[1::2]):
        args.extend(["--slug", "demo"])
        if command != "tuna " + " ".join(args) or not comment.startswith("# {"):
            raise AssertionError("Unexpected demo command or missing envelope: " + command)
    return spec, tasks, [(args, comment[2:]) for args, comment in zip(commands, lines[1::2])]


def normalized_stamp(text):
    return re.sub(r'"started_at":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"', '"started_at":"<utc>"', text)


class Documentation(unittest.TestCase):
    def test_guide_links(self):
        for directory in ("", "docs", "bench", "tests", "packaging", "examples/demo"):
            for source in (ROOT / directory).glob("*.md"):
                for path, fragment in relative_links(read(source)):
                    with self.subTest(document=source.name, path=path, fragment=fragment):
                        dest = (source.parent / path).resolve() if path else source
                        self.assertTrue(dest.exists() and (dest == ROOT or ROOT in dest.parents))
                        if fragment:
                            self.assertIn(fragment, set(heading_ids(read(dest))))

    def test_example_files(self):
        spec, tasks, commands = demo()
        self.assertEqual(spec + "\n", read("examples/demo/SPEC.md"))
        self.assertEqual(tasks, json.loads(read("examples/demo/tasks.json")))
        blocks = re.findall(r"^```bash\n([\s\S]*?)\n```$", read("docs/examples.md"), re.M)
        self.assertEqual(3, len(blocks))
        self.assertEqual([["tuna", *args[:-1], "success"] for args, _ in commands],
                         [shlex.split(line) for line in blocks[1].splitlines()])
        self.assertEqual([["tuna", *args, "--slug", "recovery"] for args in self.recovery()],
                         [shlex.split(line) for line in blocks[2].splitlines()])

    @staticmethod
    def recovery():
        return [
            ["validate"], ["start", "T-01"],
            ["record", "T-01", "--fail", "--reason", "Check failed"],
            ["record", "T-01", "--block", "--reason", "Waiting for input"],
            ["record", "T-01", "--reopen", "--reason", "Input received"],
            ["start", "T-01"], ["record", "T-01", "--success"], ["status"],
        ]

    def test_example_recovery(self):
        if BINARY is None:
            self.skipTest("pass --binary to replay recovery after building")
        env = {k: v for k, v in os.environ.items() if not k.startswith("TUNA_")}
        with tempfile.TemporaryDirectory(prefix="tuna-example-") as root:
            directory = Path(root) / "recovery"
            directory.mkdir()
            env["TUNA_ROOT"] = root
            for name in ("SPEC.md", "tasks.json"):
                (directory / name).write_bytes((ROOT / "examples/demo" / name).read_bytes())
            results = []
            for args in self.recovery():
                done = subprocess.run([BINARY, *args, "--slug", "recovery"], cwd=root, env=env,
                                      stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
                self.assertEqual((0, b""), (done.returncode, done.stderr), args)
                envelope = json.loads(done.stdout)
                self.assertEqual((True, args[0], []), (envelope["ok"], envelope["command"], envelope["errors"]))
                results.append(envelope["data"])
            self.assertEqual(["running", "pending", "blocked", "pending", "running", "done"],
                             [row["status"] for row in results[1:-1]])
            self.assertEqual(("medium", 1), (results[2]["tier"], results[2]["attempts"]))
            self.assertIs(True, results[3]["escalate"])
            self.assertIs(True, results[-1]["complete"])
            task, = results[-1]["tasks"]
            self.assertEqual(task, json.loads((directory / "tasks.json").read_bytes())["tasks"][0])
            entry, = task["reopen_history"]
            self.assertEqual(("done", 1, "Input received", "Waiting for input", 0),
                             (task["status"], task["attempts"], entry["reason"],
                              entry["previous_blocked_reason"], entry["extra_attempts"]))

    def test_links_and_installation(self):
        readme = read("README.md")
        for target in relative_targets(readme):
            path = (ROOT / target).resolve()
            self.assertTrue(path.exists() and (path == ROOT or ROOT in path.parents), target)
        sample = '[doc](doc.md#intro) [web](https://example.com) <img src="logo.svg">'
        self.assertEqual(["doc.md", "logo.svg"], list(relative_targets(sample)))
        for phrase in ("Until the next release", "after `v1.2.0`"):
            self.assertNotIn(phrase, readme)
        install = match(r"^## Quickstart[^\n]*\n([\s\S]*?)(?=^### 2\.)", readme)
        guide = read("docs/installation.md")
        version = match(r"^project\(tuna VERSION (\d+\.\d+\.\d+) LANGUAGES C\)$", read("CMakeLists.txt"))
        for item in (f"tuna-v{version}-setup.zip", "tuna-dev-setup.zip", "sh install.sh",
                     "install.cmd", "INSTALL.txt", "tuna version", "tuna validate --root . --slug demo"):
            self.assertIn(item, install)
            self.assertIn(item, guide)
        for filename in ("packaging/setup/INSTALL.txt", "docs/installation.md"):
            for term in ("Open Anyway", "SmartScreen", "hard link", "support.apple.com/en-us/102445"):
                self.assertIn(term, read(filename))
        legacy = guide.split("## Install v1.3.0 on Linux x86-64", 1)[1]
        downloads = set(re.findall(r"tuna-\$\{TAG\}-([a-zA-Z0-9._-]+)", legacy))
        self.assertIn("linux-amd64", downloads)
        self.assertLessEqual(downloads, ARTIFACTS)
        self.assertIn("sha256sum --ignore-missing -c SHA256SUMS", legacy)
        self.assertIn("git clone --branch development --single-branch", guide)
        self.assertIn('-DTUNA_COMMIT="$(git rev-parse HEAD)"', guide)
        self.assertEqual(ARTIFACTS | {"setup.zip"}, set(re.findall(r"`tuna-dev-([a-z0-9.-]+)`", guide)))
        self.assertIn("sha256sum --strict --check SHA256SUMS", guide)

    def test_canonical_schema(self):
        readme = read("README.md")
        for label, expected in (("Canonical", TASK_KEYS), ("Root", ROOT_KEYS)):
            line = match(r"^\- \*\*" + label + r" formatting:\*\* (.+)$", readme)
            self.assertEqual(expected + [r"\n"], re.findall(r"`([^`]+)`", line))
        fields = match(r"typedef enum tuna_field_name\s*\{([^}]+)\}", read("include/tuna/plan.h"))
        keys = re.findall(r"TUNA_FIELD_([A-Z_]+)", fields)
        self.assertEqual(TASK_KEYS + ["spec_id", "tasks"], [key.lower() for key in keys])
        schema = match(r"tuna_field_names\[[^]]+\]\s*=\s*\{([^}]+)\}", read("src/core/plan.c"))
        self.assertEqual(keys, [s.upper() for s in re.findall(r'TUNA_SLICE_INIT\("([a-z_]+)"\)', schema)])
        writer = read("src/core/writer.c")
        root_order = match(r"tuna_field_name\s+order\[\]\s*=\s*\{([^}]+)\}", writer)
        self.assertEqual(ROOT_KEYS, [s.lower() for s in re.findall(r"TUNA_FIELD_([A-Z_]+)", root_order)])
        self.assertIn("i <= TUNA_FIELD_REOPEN_HISTORY", writer)

    def test_quickstart_envelopes(self):
        spec, tasks, commands = demo()
        self.assertIn("- **Status:** APPROVED", spec)
        self.assertIn("- **ID:** " + tasks["spec_id"], spec)
        self.assertEqual("pending", tasks["tasks"][0]["status"])
        for args, text in commands:
            envelope = json.loads(text)
            self.assertEqual(["ok", "command", "data", "errors"], list(envelope))
            self.assertEqual((True, args[0], []), (envelope["ok"], envelope["command"], envelope["errors"]))
            self.assertEqual(text, json.dumps(envelope, ensure_ascii=False, separators=(",", ":")))
        self.assertEqual(tasks["tasks"], json.loads(commands[1][1])["data"]["ready"])
        for index, status in enumerate(("running", "in_review", "done"), 2):
            self.assertEqual(status, json.loads(commands[index][1])["data"]["status"])
        self.assertIs(True, json.loads(commands[-1][1])["data"]["complete"])

    def test_quickstart_binary(self):
        if BINARY is None:
            self.skipTest("pass --binary to replay the demo after building")
        spec, tasks, commands = demo()
        env = {k: v for k, v in os.environ.items() if not k.startswith("TUNA_")}
        with tempfile.TemporaryDirectory(prefix="tuna-readme-") as root:
            directory = Path(root) / "demo"
            directory.mkdir()
            (directory / "SPEC.md").write_bytes(spec.encode("utf-8"))
            (directory / "tasks.json").write_bytes(json.dumps(tasks, ensure_ascii=False).encode("utf-8"))
            # Run only the fixed demo operations. Never execute Markdown as shell input.
            for args, expected in commands:
                done = subprocess.run([BINARY, *args, "--root", root], cwd=root, env=env,
                                      stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
                self.assertEqual((0, b""), (done.returncode, done.stderr), args)
                self.assertEqual(normalized_stamp(expected + "\n"), normalized_stamp(done.stdout.decode("utf-8")), args)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, help="replay the README demo with this native executable")
    options, extra = parser.parse_known_args()
    if options.binary is not None:
        BINARY = str(options.binary.resolve(strict=True))
    unittest.main(argv=[sys.argv[0], *extra])
