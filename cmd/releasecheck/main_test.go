package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunTagExtraction(t *testing.T) {
	content := "# Changelog\n\n## [Unreleased]\n- pending\n\n## [1.2.0] - 2026-12-06\n\n### Added\n\n- Feature.\n\n## [1.1.0] - 2026-11-30\n- old\n\n[1.2.0]: https://example.invalid\n"
	path := writeTemp(t, "CHANGELOG.md", content)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--tag", "v1.2.0", "--changelog", path}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d; stderr = %q", code, stderr.String())
	}
	if stdout.String() != "### Added\n\n- Feature.\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "2026-12-06") {
		t.Fatalf("stdout leaked date: %q", stdout.String())
	}
}

func TestRunTagExtractionCRLF(t *testing.T) {
	content := strings.ReplaceAll("## [1.2.0] - 2026-12-06\n\n- Feature.\n", "\n", "\r\n")
	path := writeTemp(t, "CHANGELOG.md", content)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--tag=v1.2.0", "--changelog=" + path}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d; stderr = %q", code, stderr.String())
	}
	if stdout.String() != "- Feature.\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunTagExtractionUnclosedCodeFence(t *testing.T) {
	content := "## [1.2.0] - 2026-12-06\n- body\n```text\nopen fence\n## [1.1.0] - 2026-11-30\n- leaked\n"
	path := writeTemp(t, "CHANGELOG.md", content)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--tag", "v1.2.0", "--changelog", path}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("expected nonzero exit")
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout must be empty, got %q", stdout.String())
	}
	if stderr.Len() == 0 {
		t.Fatal("expected error message on stderr")
	}
}

func TestRunTagExtractionErrors(t *testing.T) {
	validPath := writeTemp(t, "CHANGELOG.md", "## [1.2.0] - 2026-12-06\n- body\n")
	emptyPath := writeTemp(t, "empty.md", "## [1.2.0] - 2026-12-06\n\n## [1.1.0] - 2026-11-30\n- old\n")
	duplicatePath := writeTemp(t, "duplicate.md", "## [1.2.0] - 2026-12-06\n- a\n\n## [1.2.0] - 2026-12-07\n- b\n")
	badDatePath := writeTemp(t, "date.md", "## [1.2.0] - 2026-13-45\n- body\n")
	prosePath := writeTemp(t, "prose.md", "See ## [1.2.0] - 2026-12-06 inline.\n")
	codePath := writeTemp(t, "code.md", "```\n## [1.2.0] - 2026-12-06\n- body\n```\n")
	cases := []struct {
		name string
		args []string
	}{
		{"invalid tag", []string{"--tag", "1.2.0", "--changelog", validPath}},
		{"leading zero tag", []string{"--tag", "v01.2.0", "--changelog", validPath}},
		{"prerelease tag", []string{"--tag", "v1.2.0-rc1", "--changelog", validPath}},
		{"short tag", []string{"--tag", "v1.2", "--changelog", validPath}},
		{"missing version", []string{"--tag", "v2.0.0", "--changelog", validPath}},
		{"empty section", []string{"--tag", "v1.2.0", "--changelog", emptyPath}},
		{"duplicate version", []string{"--tag", "v1.2.0", "--changelog", duplicatePath}},
		{"invalid date", []string{"--tag", "v1.2.0", "--changelog", badDatePath}},
		{"prose occurrence", []string{"--tag", "v1.2.0", "--changelog", prosePath}},
		{"code block occurrence", []string{"--tag", "v1.2.0", "--changelog", codePath}},
		{"missing changelog flag", []string{"--tag", "v1.2.0"}},
		{"missing tag flag", []string{"--changelog", validPath}},
		{"missing file", []string{"--tag", "v1.2.0", "--changelog", filepath.Join(t.TempDir(), "missing.md")}},
		{"both modes", []string{"--tag", "v1.2.0", "--changelog", validPath, "--check-changelog", validPath}},
		{"check with changelog", []string{"--check-changelog", validPath, "--changelog", validPath}},
		{"unknown flag", []string{"--unknown", "x"}},
		{"positional argument", []string{"--tag", "v1.2.0", "--changelog", validPath, "extra"}},
		{"no arguments", nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(testCase.args, &stdout, &stderr)
			if code == 0 {
				t.Fatalf("expected nonzero exit")
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout must be empty, got %q", stdout.String())
			}
			if stderr.Len() == 0 {
				t.Fatalf("expected error message on stderr")
			}
		})
	}
}

func TestRunCheckChangelogValid(t *testing.T) {
	content := "# Changelog\n\n## [Unreleased]\n\n- pending\n\n## [1.2.0] - 2026-12-06\n\n- release\n\n[Unreleased]: https://example.invalid/compare\n[1.2.0]: https://example.invalid/release\n"
	path := writeTemp(t, "CHANGELOG.md", content)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--check-changelog", path}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d; stderr = %q", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout must be empty, got %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunCheckChangelogUnclosedCodeFence(t *testing.T) {
	content := "## [Unreleased]\n- pending\n\n```text\n## [1.2.0] - 2026-12-06\n- release\n"
	path := writeTemp(t, "CHANGELOG.md", content)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--check-changelog", path}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("expected nonzero exit")
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout must be empty, got %q", stdout.String())
	}
	if stderr.Len() == 0 {
		t.Fatal("expected error message on stderr")
	}
}

func TestRunCheckChangelogInvalid(t *testing.T) {
	cases := map[string]string{
		"missing unreleased":   "## [1.2.0] - 2026-12-06\n- release\n",
		"duplicate unreleased": "## [Unreleased]\n- a\n\n## [Unreleased]\n- b\n\n## [1.2.0] - 2026-12-06\n- release\n",
		"bad heading":          "## [Unreleased]\n- a\n\n## Overview\n- b\n",
		"bad version":          "## [Unreleased]\n- a\n\n## [1.2] - 2026-12-06\n- release\n",
		"prerelease version":   "## [Unreleased]\n- a\n\n## [1.3.0-rc1] - 2026-12-22\n- release\n",
		"build version":        "## [Unreleased]\n- a\n\n## [1.2.0+build] - 2026-12-22\n- release\n",
		"bad date":             "## [Unreleased]\n- a\n\n## [1.2.0] - 2026-13-45\n- release\n",
		"duplicate version":    "## [Unreleased]\n- a\n\n## [1.2.0] - 2026-12-06\n- release\n\n## [1.2.0] - 2026-12-07\n- again\n",
		"empty section":        "## [Unreleased]\n- a\n\n## [1.2.0] - 2026-12-06\n\n## [1.1.0] - 2026-11-30\n- old\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeTemp(t, "CHANGELOG.md", content)
			var stdout, stderr bytes.Buffer
			code := run([]string{"--check-changelog", path}, &stdout, &stderr)
			if code == 0 {
				t.Fatalf("expected nonzero exit")
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout must be empty, got %q", stdout.String())
			}
			if stderr.Len() == 0 {
				t.Fatalf("expected error message on stderr")
			}
		})
	}
}

func TestRunCheckChangelogMissingFile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--check-changelog", filepath.Join(t.TempDir(), "missing.md")}, &stdout, &stderr)
	if code == 0 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRepositoryChangelogCheck(t *testing.T) {
	path := filepath.Join("..", "..", "CHANGELOG.md")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--check-changelog", path}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d; stderr = %q", code, stderr.String())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
