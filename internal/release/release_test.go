package release

import (
	"strings"
	"testing"
)

const validChangelog = "# Changelog\n\n## [Unreleased]\n\n- pending change\n\n## [1.2.0] - 2026-12-06\n\n### Added\n\n- Feature one.\n- Feature two.\n\n## [1.1.0] - 2026-11-30\n\n- Older change.\n\n## [1.0.0] - 2026-11-29\n\n- First release.\n\n[Unreleased]: https://github.com/seatrunk/tuna/compare/v1.2.0...HEAD\n[1.2.0]: https://github.com/seatrunk/tuna/compare/v1.1.0...v1.2.0\n[1.1.0]: https://github.com/seatrunk/tuna/compare/v1.0.0...v1.1.0\n[1.0.0]: https://github.com/seatrunk/tuna/releases/tag/v1.0.0\n"

func TestExtractSectionValid(t *testing.T) {
	body, err := ExtractSection([]byte(validChangelog), "v1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	want := "### Added\n\n- Feature one.\n- Feature two.\n"
	if body != want {
		t.Fatalf("body = %q; want %q", body, want)
	}
	if strings.Contains(body, "2026-12-06") || strings.Contains(body, "[1.2.0]") {
		t.Fatalf("body leaked heading metadata: %q", body)
	}
}

func TestExtractSectionCRLF(t *testing.T) {
	crlf := strings.ReplaceAll(validChangelog, "\n", "\r\n")
	body, err := ExtractSection([]byte(crlf), "v1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if body != "- Older change.\n" {
		t.Fatalf("body = %q", body)
	}
}

func TestExtractSectionReferenceBoundary(t *testing.T) {
	content := "## [1.2.0] - 2026-12-06\n- Note.\n[1.2.0]: https://example.invalid\n"
	body, err := ExtractSection([]byte(content), "v1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if body != "- Note.\n" {
		t.Fatalf("body = %q", body)
	}
}

func TestExtractSectionNonAnchoredProse(t *testing.T) {
	content := "See ## [1.2.0] - 2026-12-06 inline.\n\n## [1.0.0] - 2026-11-29\n- old\n"
	if _, err := ExtractSection([]byte(content), "v1.2.0"); err == nil {
		t.Fatal("expected error for non-anchored heading in prose")
	}
}

func TestExtractSectionProseMentionWithRealHeading(t *testing.T) {
	content := "See ## [1.2.0] - 2026-12-06 inline.\n\n## [1.2.0] - 2026-12-06\n- body\n"
	body, err := ExtractSection([]byte(content), "v1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if body != "- body\n" {
		t.Fatalf("body = %q", body)
	}
}

func TestExtractSectionNonAnchoredCodeBlock(t *testing.T) {
	content := "```markdown\n## [1.2.0] - 2026-12-06\n- not a section\n```\n\n## [1.0.0] - 2026-11-29\n- old\n"
	if _, err := ExtractSection([]byte(content), "v1.2.0"); err == nil {
		t.Fatal("expected error for heading inside code block")
	}
}

func TestExtractSectionCodeBlockWithRealHeading(t *testing.T) {
	content := "```markdown\n## [1.2.0] - 2026-12-06\n- not a section\n```\n\n## [1.2.0] - 2026-12-06\n- body\n"
	body, err := ExtractSection([]byte(content), "v1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if body != "- body\n" {
		t.Fatalf("body = %q", body)
	}
}

func TestExtractSectionUnclosedCodeFence(t *testing.T) {
	content := "## [1.2.0] - 2026-12-06\n- body\n```text\nopen fence\n## [1.1.0] - 2026-11-30\n- leaked\n"
	if _, err := ExtractSection([]byte(content), "v1.2.0"); err == nil {
		t.Fatal("expected error for unclosed code fence")
	}
}

func TestValidateChangelogUnclosedCodeFence(t *testing.T) {
	content := "## [Unreleased]\n- pending\n\n```text\n## [1.2.0] - 2026-12-06\n- release\n"
	if err := ValidateChangelog([]byte(content)); err == nil {
		t.Fatal("expected error for unclosed code fence")
	}
}

func TestExtractSectionMissingVersion(t *testing.T) {
	if _, err := ExtractSection([]byte(validChangelog), "v2.0.0"); err == nil {
		t.Fatal("expected error for missing version")
	}
}

func TestExtractSectionDuplicateVersion(t *testing.T) {
	content := "## [1.2.0] - 2026-12-06\n- one\n\n## [1.2.0] - 2026-12-07\n- two\n"
	if _, err := ExtractSection([]byte(content), "v1.2.0"); err == nil {
		t.Fatal("expected error for duplicate version")
	}
}

func TestExtractSectionEmpty(t *testing.T) {
	content := "## [1.2.0] - 2026-12-06\n\n   \n## [1.1.0] - 2026-11-30\n- old\n"
	if _, err := ExtractSection([]byte(content), "v1.2.0"); err == nil {
		t.Fatal("expected error for empty section")
	}
}

func TestExtractSectionInvalidTag(t *testing.T) {
	content := "## [1.2.0] - 2026-12-06\n- body\n"
	for _, tag := range []string{"", "1.2.0", "v01.2.0", "v1.02.0", "v1.2.00", "v1.2.0-rc1", "v1.2", "v1.2.0+build", "v1.2.3.4", "vv1.2.0", "v1.2.0 "} {
		t.Run(tag, func(t *testing.T) {
			if _, err := ExtractSection([]byte(content), tag); err == nil {
				t.Fatalf("expected error for tag %q", tag)
			}
		})
	}
}

func TestExtractSectionInvalidDate(t *testing.T) {
	content := "## [1.2.0] - 2026-13-45\n- body\n"
	if _, err := ExtractSection([]byte(content), "v1.2.0"); err == nil {
		t.Fatal("expected error for invalid date")
	}
}

func TestValidateChangelogValid(t *testing.T) {
	if err := ValidateChangelog([]byte(validChangelog)); err != nil {
		t.Fatal(err)
	}
	crlf := strings.ReplaceAll(validChangelog, "\n", "\r\n")
	if err := ValidateChangelog([]byte(crlf)); err != nil {
		t.Fatal(err)
	}
}

func TestValidateChangelogFencedHeadingIgnored(t *testing.T) {
	content := "# Changelog\n\n## [Unreleased]\n\n```markdown\n## Not a heading\n```\n\n## [1.0.0] - 2026-11-29\n- release\n"
	if err := ValidateChangelog([]byte(content)); err != nil {
		t.Fatal(err)
	}
}

func TestValidateChangelogInvalid(t *testing.T) {
	cases := map[string]string{
		"missing unreleased":   "# Changelog\n\n## [1.0.0] - 2026-11-29\n- release\n",
		"duplicate unreleased": "## [Unreleased]\n- a\n\n## [Unreleased]\n- b\n\n## [1.0.0] - 2026-11-29\n- release\n",
		"unknown heading":      "## [Unreleased]\n- a\n\n## Notes\n- b\n",
		"no date":              "## [Unreleased]\n- a\n\n## [1.0.0]\n- release\n",
		"tag prefix":           "## [Unreleased]\n- a\n\n## [v1.0.0] - 2026-11-29\n- release\n",
		"short version":        "## [Unreleased]\n- a\n\n## [1.0] - 2026-11-29\n- release\n",
		"leading zero":         "## [Unreleased]\n- a\n\n## [01.0.0] - 2026-11-29\n- release\n",
		"prerelease version":   "## [Unreleased]\n- a\n\n## [1.3.0-rc1] - 2026-12-22\n- release\n",
		"build version":        "## [Unreleased]\n- a\n\n## [1.2.0+build] - 2026-12-22\n- release\n",
		"invalid date":         "## [Unreleased]\n- a\n\n## [1.0.0] - 2026-13-45\n- release\n",
		"duplicate version":    "## [Unreleased]\n- a\n\n## [1.0.0] - 2026-11-29\n- release\n\n## [1.0.0] - 2026-11-30\n- again\n",
		"empty run":            "## [Unreleased]\n- a\n\n## [1.0.0] - 2026-11-29\n- release\n\n## [0.9.0] - 2026-11-01\n\n",
		"empty before link":    "## [Unreleased]\n- a\n\n## [1.0.0] - 2026-11-29\n\n[1.0.0]: https://example.invalid\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateChangelog([]byte(content)); err == nil {
				t.Fatalf("expected validation error for %s", name)
			}
		})
	}
}
