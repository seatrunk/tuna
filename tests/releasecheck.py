"""Black-box checks for both releasecheck modes and diagnostic precedence."""

import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


REPOSITORY = Path(__file__).resolve().parents[1]
HEADER = "## [1.2.0] - 2026-12-06"
OLD = "## [1.1.0] - 2026-11-30"
UNRELEASED = "## [Unreleased]"
TICK = "\x60"
NOTES = "### Added\n\n- Feature one.\n- Feature two.\n"
DOCUMENT = (
    "# Changelog\n\n"
    + UNRELEASED + "\n\n- pending change\n\n"
    + HEADER + "\n\n" + NOTES + "\n"
    + OLD + "\n\n- Older change.\n\n"
    "## [1.0.0] - 2026-11-29\n\n- First release.\n\n"
    "[Unreleased]: https://example.invalid/compare\n"
    "[1.2.0]: https://example.invalid/release\n"
)
USAGE = (
    "Usage of releasecheck:\n"
    "  -changelog string\n    \t\n"
    "  -check-changelog string\n    \t\n"
    "  -tag string\n    \t\n"
)


def data(value):
    return value.encode("utf-8") if isinstance(value, str) else value


class ReleaseCheck(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.directory = Path(directory.name)
        self.path = self.directory / "changes ü 雪 = 1.md"
        self.write(DOCUMENT)

    def write(self, text):
        self.path.write_bytes(data(text))

    def call(self, *args, code=0, out=b"", err=b""):
        result = subprocess.run(
            [BINARY, *args], cwd=self.directory, stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, timeout=15, check=False,
        )
        self.assertEqual((code, data(out), data(err)),
                         (result.returncode, result.stdout, result.stderr), args)

    def check(self, message=None):
        self.call("--check-changelog", self.path, code=int(message is not None),
                  err="" if message is None else "releasecheck: " + message + "\n")

    def extract(self, out="", *, tag="v1.2.0", message=None):
        self.call("--tag", tag, "--changelog", self.path,
                  code=int(message is not None), out=out,
                  err="" if message is None else "releasecheck: " + message + "\n")

    def test_repository_changelog(self):
        self.call("--check-changelog", REPOSITORY / "CHANGELOG.md")

    def test_cli_modes_and_empty_values(self):
        expected = "expected --tag and --changelog, or --check-changelog"
        for args, why in [
            ([], expected), (["--"], expected), (["--tag", "v1.2.0"], expected),
            (["--changelog", self.path], expected),
            (["--tag=", "--changelog", self.path], "--tag requires a value"),
            (["--tag", "v1.2.0", "--changelog="], "--changelog requires a path"),
            (["--check-changelog="], "--check-changelog requires a path"),
            (["--check-changelog", self.path, "--changelog="],
             "--check-changelog does not accept --changelog"),
            (["--tag=", "--check-changelog="],
             "--tag and --check-changelog are mutually exclusive"),
            (["--check-changelog", self.path, "--changelog", self.path, "--tag", "v1.2.0"],
             "--tag and --check-changelog are mutually exclusive"),
            (["-"], "unexpected positional arguments"),
            (["before", "--bad"], "unexpected positional arguments"),
            (["--tag=v1.2.0", "--changelog", self.path, "after"], "unexpected positional arguments"),
            (["--check-changelog", self.path, "--", "after"], "unexpected positional arguments"),
        ]:
            with self.subTest(args=args):
                self.call(*args, code=2, err="releasecheck: " + why + "\n")

    def test_flag_errors_and_help(self):
        for arg, prefix in [
            ("-h", ""), ("--help", ""), ("-help=x", ""),
            ("--tag", "flag needs an argument: -tag\n"),
            ("--check-changelog", "flag needs an argument: -check-changelog\n"),
            ("-changelog", "flag needs an argument: -changelog\n"),
            ("--unknown=abc", "flag provided but not defined: -unknown\n"),
            ("---tag", "bad flag syntax: ---tag\n"),
            ("--=value", "bad flag syntax: --=value\n"),
        ]:
            with self.subTest(arg=arg):
                self.call(arg, code=2, err=prefix + USAGE)

    def test_flag_syntax_and_last_value(self):
        self.call("-tag", "bad", "--tag=v1.2.0", "--changelog=missing",
                  "-changelog=" + str(self.path), "--", out=NOTES)
        self.call("-check-changelog", "missing", "--check-changelog=" + str(self.path))
        (self.directory / "--tag").write_text(DOCUMENT, encoding="utf-8")
        self.call("--check-changelog", "--tag")

    def test_file_errors_precede_tag_parsing(self):
        missing = self.directory / "missing.md"
        for args in (["--check-changelog", missing], ["--tag", "bad", "--changelog", missing]):
            with self.subTest(args=args):
                result = subprocess.run([BINARY, *args], capture_output=True, timeout=15, check=False)
                self.assertEqual((1, b""), (result.returncode, result.stdout))
                self.assertTrue(result.stderr.startswith(data("releasecheck: open " + str(missing) + ": ")))
                self.assertTrue(result.stderr.endswith(b"\n"))

    def test_extract_exact_body_and_line_endings(self):
        for separator in ("\n", "\r\n"):
            with self.subTest(separator=separator):
                self.write(DOCUMENT.replace("\n", separator))
                self.check()
                self.extract(NOTES)
                self.extract("- Older change.\n", tag="v1.1.0")
                self.extract("- First release.\n", tag="v1.0.0")
                self.extract(message="section for 2.0.0 not found", tag="v2.0.0")
        self.write(HEADER + "\n\n\u00a0\u2009- café  \n\n\t  line 2\u3000")
        self.extract("- café  \n\n\t  line 2\n")
        self.write(data(HEADER) + b"\n\nraw\x00\xff\rtext\r\n\n")
        self.extract(b"raw\x00\xff\rtext\n")

    def test_invalid_tags(self):
        for tag in ("1.2.0", "v01.2.0", "v1.02.0", "v1.2.00", "v1.2.0-rc1", "v1.2",
                    "v1.2.0+build", "v1.2.3.4", "vv1.2.0", "v1.2.0 ", "V1.2.0",
                    "v1..0", "v", "v1.2.٠"):
            with self.subTest(tag=tag):
                self.extract(tag=tag, message=f'invalid tag "{tag}": expected vMAJOR.MINOR.PATCH')
        self.extract(tag='v1.2.0\t"\\\u00a0',
                     message=r'invalid tag "v1.2.0\t\"\\\u00a0": expected vMAJOR.MINOR.PATCH')

    def test_heading_must_be_anchored_and_exact(self):
        prose = "See " + HEADER + " inline.\n"
        self.write(prose + " " + HEADER + "\n- indented\n## [1.2.00] - 2026-01-01\n- old\n")
        self.extract(message="section for 1.2.0 not found")
        self.write(prose + "## [1.2.0-rc1] - bad\n" + HEADER + "\n- body\n## Notes\nnot included")
        self.extract("- body\n")
        self.write("## [1.2.0]\n- missing date\n")
        self.extract(message='invalid heading "## [1.2.0]"')
        self.write("## [1.2.0] - 2026-13-45\n- invalid date\n")
        self.extract(message='invalid date "2026-13-45"')
        self.write(HEADER + "\n- a\n\n" + HEADER + "\n- b\n")
        self.extract(message="duplicate section for 1.2.0")
        self.write(HEADER + "\n\n" + HEADER + " extra\n- b\n")
        self.extract(message='invalid heading "' + HEADER + ' extra"')

    def test_references_and_empty_boundaries(self):
        for boundary in ("", OLD + "\n- old\n", "[1.2.0]: https://example.invalid\n",
                         "[some label]:\tnote\nmore text"):
            with self.subTest(boundary=boundary):
                self.write(UNRELEASED + "\n" + HEADER + "\n \u202f \n" + boundary)
                self.extract(message="section for 1.2.0 is empty")
                self.check("line 2: section 1.2.0 is empty")
                self.write(UNRELEASED + "\n" + HEADER + "\n- Note.\n" + boundary)
                self.check()
                self.extract("- Note.\n")
        text = "[]: empty label\n[x]:no whitespace\n [x]: indented\n[x]:\vvertical tab\n"
        self.write(HEADER + "\n" + text + "[x]:\fvalid reference\n")
        self.extract(text)

    def test_fenced_sections_and_references(self):
        for marker in (TICK, "~"):
            with self.subTest(marker=marker):
                block = ("   " + marker * 4 + "markdown\n" + HEADER + "\n- fake\n"
                         + marker * 3 + "\n" + marker * 4 + " trailing text\n"
                         + "## Not a heading\n[ref]: inside\n " + marker * 5 + " \t\n")
                self.write(block + OLD + "\n- unrelated\n")
                self.extract(message="section for 1.2.0 not found")
                self.write(UNRELEASED + "\n" + block + "\n" + HEADER + "\n- real\n"
                           + block + "- after\n" + OLD + "\n- old\n")
                self.check()
                self.extract("- real\n" + block + "- after\n")
        for opener in ("    ~~~", TICK * 3 + "a" + TICK, "\t~~~", "~~"):
            with self.subTest(opener=opener):
                self.write(UNRELEASED + "\n" + opener + "\n" + HEADER + "\n- body\n")
                self.check()
                self.extract("- body\n")

    def test_unclosed_fence_takes_precedence(self):
        self.write("## Invalid\n" + HEADER + "\n- body\n" + TICK * 3 + "text\n"
                   + OLD + "\n- leaked\n~~~\n")
        error = "unclosed code fence opened at line 4"
        self.check(error)
        self.extract(message=error)
        self.extract(tag="bad", message='invalid tag "bad": expected vMAJOR.MINOR.PATCH')
        self.write(UNRELEASED + "\n- pending\n\n~~~\n" + HEADER + "\n- hidden\n")
        self.check("unclosed code fence opened at line 4")
        self.extract(message="unclosed code fence opened at line 4")

    def test_changelog_structure_and_first_error(self):
        self.write(UNRELEASED)
        self.check()
        for content, message in [
            ("", "expected exactly one [Unreleased] section, found 0"),
            (HEADER + "\n- release\n", "expected exactly one [Unreleased] section, found 0"),
            (HEADER + "\n", "expected exactly one [Unreleased] section, found 0"),
            (UNRELEASED + "\n- pending\n" + UNRELEASED, "line 3: duplicate [Unreleased] section"),
            (UNRELEASED + "\n## Overview", 'line 2: invalid heading "## Overview"'),
            (UNRELEASED + "\n## [Broken", 'line 2: invalid heading "## [Broken"'),
            (UNRELEASED + "\n## [unreleased]", 'line 2: invalid version "unreleased"'),
            (UNRELEASED + "\n## [1.2.0]", 'line 2: invalid heading "## [1.2.0]"'),
            (UNRELEASED + "\n## [1.2.0] - 2026-1-02",
             'line 2: invalid heading "## [1.2.0] - 2026-1-02"'),
            (UNRELEASED + "\n" + HEADER + "\n" + OLD, "line 2: section 1.2.0 is empty"),
            (UNRELEASED + "\n" + HEADER + "\n## Notes", 'line 3: invalid heading "## Notes"'),
            (UNRELEASED + "\n" + HEADER + "\n- a\n\n" + HEADER + "\n- b",
             "line 5: duplicate version 1.2.0 (first at line 2)"),
            (HEADER + "\n" + OLD + "\n" + HEADER + "\n" + OLD + "\n## Notes",
             "line 3: duplicate version 1.2.0 (first at line 1)"),
            (UNRELEASED + "\n" + OLD + "\n" + UNRELEASED + "\n" + OLD,
             "line 3: duplicate [Unreleased] section"),
        ]:
            with self.subTest(content=content):
                self.write(content)
                self.check(message)
        # Ordering by version or date is not a validity condition.
        self.write(OLD + "\n- old\n" + UNRELEASED + "\n" + HEADER + "\n- new\n")
        self.check()

    def test_version_components(self):
        for version in ("", "v1.0.0", "1.2", "01.2.0", "1.03.0", "1.2.00", "1.2.0-rc1",
                        "1.2.0+build", "1.0.0.0", "1.2.-1", "1.2.3 "):
            with self.subTest(version=version):
                self.write(UNRELEASED + "\n## [" + version + "] - 2026-12-06\n- feature\n")
                self.check(f'line 2: invalid version "{version}"')
        for version in ("0.0.0", "8" * 100 + ".0.1"):
            with self.subTest(version=version):
                self.write(UNRELEASED + "\n## [" + version + "] - 0000-02-29\n- feature\n")
                self.check()
                self.extract("- feature\n", tag="v" + version)

    def test_calendar_dates(self):
        for date in ("2026-13-45", "2026-00-01", "2026-12-00", "2026-04-31", "2026-01-32",
                     "2026-02-29", "1900-02-29", "2100-02-29", "20a6-12-06", "2026/12/06"):
            with self.subTest(date=date):
                self.write(UNRELEASED + "\n## [1.2.0] - " + date + "\n- body\n")
                self.check(f'line 2: invalid date "{date}"')
                self.extract(message=f'invalid date "{date}"')
        for date in ("2000-02-29", "2024-02-29", "9999-12-31"):
            with self.subTest(date=date):
                self.write(UNRELEASED + "\n## [1.2.0] - " + date + "\n- body\n")
                self.check()
                self.extract("- body\n")

    def test_long_lines_and_many_sections(self):
        long_note = "x" * 100000 + "\n"
        text = UNRELEASED + "\n" + HEADER + "\n" + long_note
        text += "".join(f"## [0.0.{i}] - 2026-12-06\n- {i}\n" for i in range(500))
        self.write(text)
        self.check()
        self.extract(long_note)
        self.extract("- 499\n", tag="v0.0.499")

    @unittest.skipUnless(os.path.exists("/dev/full"), "requires a full output device")
    def test_output_failure(self):
        with open("/dev/full", "wb") as stream:
            result = subprocess.run([BINARY, "--tag=v1.2.0", "--changelog", self.path],
                                    stdout=stream, stderr=subprocess.PIPE, timeout=15, check=False)
        self.assertEqual(1, result.returncode)
        self.assertIn(b"releasecheck: write stdout", result.stderr)


if __name__ == "__main__":
    BINARY = Path(sys.argv.pop(1)).resolve()
    unittest.main()
