package lint

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var workflowActionRef = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_./-]+@[0-9a-f]{40}$`)

var workflowUsesKey = regexp.MustCompile(`(^\s*(-\s*)?|[{,]\s*)["']?uses["']?\s*`)

func stripWorkflowComment(line string) string {
	for i := 0; i < len(line); i++ {
		if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			return line[:i]
		}
	}
	return line
}

func stripWorkflowComments(content string) []string {
	raw := strings.Split(content, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		lines = append(lines, stripWorkflowComment(line))
	}
	return lines
}

func checkRequiredWorkflows(names []string) []string {
	present := make(map[string]bool, len(names))
	for _, name := range names {
		present[name] = true
	}
	var issues []string
	for _, required := range []string{"ci.yml", "release.yml"} {
		if !present[required] {
			issues = append(issues, "missing required workflow "+required)
		}
	}
	return issues
}

func leadingWhitespace(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func workflowStepIndent(lines []string, index int) int {
	line := lines[index]
	indent := leadingWhitespace(line)
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
		return indent
	}
	for i := index - 1; i >= 0; i-- {
		previous := lines[i]
		previousTrimmed := strings.TrimSpace(previous)
		if previousTrimmed == "" {
			continue
		}
		previousIndent := leadingWhitespace(previous)
		if previousIndent < indent {
			if strings.HasPrefix(previousTrimmed, "- ") || previousTrimmed == "-" {
				return previousIndent
			}
			return indent
		}
	}
	return indent
}

func checkReleaseCheckouts(name string, lines []string) []string {
	var issues []string
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		value := trimmed
		if strings.HasPrefix(value, "-") {
			value = strings.TrimSpace(strings.TrimPrefix(value, "-"))
		}
		if !strings.HasPrefix(value, "uses:") {
			continue
		}
		ref := strings.TrimSpace(strings.TrimPrefix(value, "uses:"))
		ref = strings.Join(strings.Fields(ref), "")
		if !strings.HasPrefix(ref, "actions/checkout@") {
			continue
		}
		indent := workflowStepIndent(lines, i)
		hasPersist := false
		for j := i + 1; j < len(lines); j++ {
			next := lines[j]
			nextTrimmed := strings.TrimSpace(next)
			if nextTrimmed == "" {
				continue
			}
			if leadingWhitespace(next) <= indent {
				break
			}
			if nextTrimmed == "persist-credentials: false" {
				hasPersist = true
				break
			}
		}
		if !hasPersist {
			issues = append(issues, name+": checkout missing persist-credentials: false")
		}
	}
	return issues
}

func checkReleaseGoVersion(name string, lines []string) []string {
	var issues []string
	hasSupported := false
	hasVersionFile := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == `go-version: "1.27"` {
			hasSupported = true
		}
		if strings.Contains(trimmed, "go-version-file") {
			hasVersionFile = true
		}
	}
	if hasVersionFile {
		issues = append(issues, name+": forbidden go-version-file")
	}
	if !hasSupported {
		issues = append(issues, name+`: missing go-version: "1.27"`)
	}
	return issues
}

func checkReleaseSmoke(name string, lines []string) []string {
	hasEquality := false
	hasEnvelope := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == `test "$output" = "$expected"` {
			hasEquality = true
		}
		if strings.Contains(trimmed, `\"ok\":true,\"command\":\"version\"`) {
			hasEnvelope = true
		}
	}
	if hasEquality && hasEnvelope {
		return nil
	}
	return []string{name + ": smoke test must compare exact envelope"}
}

func checkWorkflow(name, content string) []string {
	var issues []string
	lines := stripWorkflowComments(content)
	hasPermissions := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(line, "permissions:") {
			hasPermissions = true
		}
		if strings.Contains(trimmed, "pull_request_target") {
			issues = append(issues, name+": forbidden pull_request_target")
		}
		valueLine := trimmed
		if strings.HasPrefix(valueLine, "-") {
			valueLine = strings.TrimSpace(strings.TrimPrefix(valueLine, "-"))
		}
		if workflowUsesKey.MatchString(trimmed) {
			if !strings.HasPrefix(valueLine, "uses:") {
				issues = append(issues, name+": non-canonical uses")
				continue
			}
			ref := strings.TrimSpace(strings.TrimPrefix(valueLine, "uses:"))
			ref = strings.Join(strings.Fields(ref), "")
			if !strings.HasPrefix(ref, "./") && !workflowActionRef.MatchString(ref) {
				issues = append(issues, fmt.Sprintf("%s: unpinned uses %q", name, ref))
			}
		}
	}
	if !hasPermissions {
		issues = append(issues, name+": missing explicit permissions")
	}
	if filepath.Base(name) == "release.yml" {
		issues = append(issues, checkReleaseWorkflow(name, strings.Join(lines, "\n"))...)
	}
	return issues
}

func checkReleaseWorkflow(name, content string) []string {
	var issues []string
	required := []string{"GITHUB_REF_TYPE", "releasecheck", "go test", "go build", "SHA256SUMS", "attest-build-provenance", "gh release create", "linux-amd64", "linux-arm64", "windows-amd64.exe"}
	for _, token := range required {
		if !strings.Contains(content, token) {
			issues = append(issues, fmt.Sprintf("%s: missing %s", name, token))
		}
	}
	order := []string{"GITHUB_REF_TYPE", "releasecheck", "go test", "go build", "SHA256SUMS", "attest-build-provenance", "gh release create"}
	last := -1
	for _, token := range order {
		index := strings.Index(content, token)
		if index < 0 {
			continue
		}
		if index <= last {
			issues = append(issues, fmt.Sprintf("%s: %s appears out of order", name, token))
		}
		if index > last {
			last = index
		}
	}
	lines := strings.Split(content, "\n")
	issues = append(issues, checkReleaseCheckouts(name, lines)...)
	issues = append(issues, checkReleaseGoVersion(name, lines)...)
	issues = append(issues, checkReleaseSmoke(name, lines)...)
	return issues
}

func TestWorkflows(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("go.mod not found")
		}
		root = parent
	}
	dir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		checked++
		names = append(names, name)
		for _, issue := range checkWorkflow(name, string(data)) {
			t.Error(issue)
		}
	}
	if checked == 0 {
		t.Fatal("no workflow files found")
	}
	for _, issue := range checkRequiredWorkflows(names) {
		t.Error(issue)
	}
}

func validWorkflowContent() string {
	return `name: CI

on:
  pull_request:

permissions:
  contents: read

jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
      - uses: ./local/action
`
}

func validReleaseWorkflowContent() string {
	return `name: Release

on:
  push:
    tags: ['v[0-9]+.[0-9]+.[0-9]+']

permissions: {}

jobs:
  release:
    runs-on: ubuntu-latest
    permissions:
      contents: write
      id-token: write
      attestations: write
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version: "1.27"
          cache: false
      - name: Verify tag
        run: |
          test "$GITHUB_REF_TYPE" = "tag"
          go run ./cmd/releasecheck --tag "$GITHUB_REF_NAME" --changelog CHANGELOG.md
      - name: Test
        run: go test -count=1 ./...
      - name: Build
        run: |
          GOOS=linux GOARCH=amd64 go build -o dist/tuna-linux-amd64 ./cmd/tuna
          GOOS=linux GOARCH=arm64 go build -o dist/tuna-linux-arm64 ./cmd/tuna
          GOOS=windows GOARCH=amd64 go build -o dist/tuna-windows-amd64.exe ./cmd/tuna
      - name: Smoke test
        run: |
          output="$(./dist/tuna-linux-amd64 version)"
          expected="{\"ok\":true,\"command\":\"version\",\"data\":{\"version\":\"v1.0.0\"},\"errors\":[]}"
          test "$output" = "$expected"
      - name: Checksums
        run: sha256sum dist/tuna-linux-amd64 dist/tuna-linux-arm64 dist/tuna-windows-amd64.exe > dist/SHA256SUMS
      - name: Attest
        uses: actions/attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8 # v4.2.2
      - name: Publish
        run: gh release create "$TAG" dist/*
`
}

func requireReplacement(t *testing.T, content, old, replacement string) string {
	t.Helper()
	if !strings.Contains(content, old) {
		t.Fatalf("fixture missing %q", old)
	}
	return strings.Replace(content, old, replacement, 1)
}

func requireWorkflowIssue(t *testing.T, issues []string, want string) {
	t.Helper()
	for _, issue := range issues {
		if issue == want {
			return
		}
	}
	t.Fatalf("expected issue %q, got %v", want, issues)
}

func TestWorkflowAcceptsHardenedWorkflows(t *testing.T) {
	if issues := checkWorkflow("ci.yml", validWorkflowContent()); len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	if issues := checkWorkflow("release.yml", validReleaseWorkflowContent()); len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
}

func TestWorkflowRejectsUnsafeWorkflows(t *testing.T) {
	pinnedCheckout := "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	valid := validWorkflowContent()
	brokenRelease := requireReplacement(t, validReleaseWorkflowContent(),
		"      - name: Test\n        run: go test -count=1 ./...\n      - name: Build\n        run: |\n",
		"      - name: Build\n        run: |\n")
	brokenRelease = requireReplacement(t, brokenRelease,
		"      - name: Checksums\n",
		"      - name: Test\n        run: go test -count=1 ./...\n      - name: Checksums\n")
	withoutRootPermissions := requireReplacement(t, valid, "permissions:\n  contents: read\n", "")
	tests := []struct {
		name    string
		file    string
		content string
		want    string
	}{
		{
			name:    "mutable tag",
			file:    "ci.yml",
			content: requireReplacement(t, valid, pinnedCheckout, "actions/checkout@v7.0.1"),
			want:    `ci.yml: unpinned uses "actions/checkout@v7.0.1"`,
		},
		{
			name:    "short sha",
			file:    "ci.yml",
			content: requireReplacement(t, valid, pinnedCheckout, "actions/checkout@3d3c42e5aac5"),
			want:    `ci.yml: unpinned uses "actions/checkout@3d3c42e5aac5"`,
		},
		{
			name:    "uppercase sha",
			file:    "ci.yml",
			content: requireReplacement(t, valid, pinnedCheckout, "actions/checkout@3D3C42E5AAC5BA805825DA76410C181273BA90B1"),
			want:    `ci.yml: unpinned uses "actions/checkout@3D3C42E5AAC5BA805825DA76410C181273BA90B1"`,
		},
		{
			name:    "pull_request_target",
			file:    "ci.yml",
			content: requireReplacement(t, valid, "pull_request:", "pull_request_target:"),
			want:    "ci.yml: forbidden pull_request_target",
		},
		{
			name:    "missing permissions",
			file:    "ci.yml",
			content: requireReplacement(t, valid, "permissions:\n  contents: read\n", ""),
			want:    "ci.yml: missing explicit permissions",
		},
		{
			name: "job permissions",
			file: "ci.yml",
			content: requireReplacement(t, withoutRootPermissions,
				"    runs-on: ubuntu-latest\n",
				"    permissions:\n      contents: write\n    runs-on: ubuntu-latest\n"),
			want: "ci.yml: missing explicit permissions",
		},
		{
			name: "with permissions",
			file: "ci.yml",
			content: requireReplacement(t, withoutRootPermissions,
				"      - uses: ./local/action\n",
				"      - uses: ./local/action\n        with:\n          permissions: write\n"),
			want: "ci.yml: missing explicit permissions",
		},
		{
			name:    "release order",
			file:    "release.yml",
			content: brokenRelease,
			want:    "release.yml: go build appears out of order",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := checkWorkflow(tc.file, tc.content)
			requireWorkflowIssue(t, issues, tc.want)
		})
	}
}

func TestWorkflowRejectsMissingReleaseGuards(t *testing.T) {
	valid := validReleaseWorkflowContent()
	tests := []struct {
		name    string
		want    string
		content string
	}{
		{
			name:    "missing ref guard",
			want:    "release.yml: missing GITHUB_REF_TYPE",
			content: requireReplacement(t, valid, "test \"$GITHUB_REF_TYPE\" = \"tag\"\n", ""),
		},
		{
			name:    "missing releasecheck",
			want:    "release.yml: missing releasecheck",
			content: requireReplacement(t, valid, "go run ./cmd/releasecheck --tag \"$GITHUB_REF_NAME\" --changelog CHANGELOG.md\n", ""),
		},
		{
			name:    "missing arm64 target",
			want:    "release.yml: missing linux-arm64",
			content: strings.ReplaceAll(valid, "linux-arm64", "linux-invalid"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := checkWorkflow("release.yml", tc.content)
			requireWorkflowIssue(t, issues, tc.want)
		})
	}
}

func TestWorkflowRejectsNonCanonicalUses(t *testing.T) {
	valid := validWorkflowContent()
	oldLine := "      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1"
	tests := []struct {
		name string
		line string
	}{
		{
			name: "inline mapping",
			line: "      - {uses: actions/checkout@v7.0.1}",
		},
		{
			name: "quoted key",
			line: "      - \"uses\": actions/checkout@v7.0.1",
		},
		{
			name: "space before colon",
			line: "      uses : actions/checkout@v7.0.1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			content := requireReplacement(t, valid, oldLine, tc.line)
			issues := checkWorkflow("ci.yml", content)
			requireWorkflowIssue(t, issues, "ci.yml: non-canonical uses")
		})
	}
}

func TestWorkflowRequiresCoreWorkflowFiles(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  []string
	}{
		{
			name:  "missing ci",
			files: []string{"release.yml"},
			want:  []string{"missing required workflow ci.yml"},
		},
		{
			name:  "missing release",
			files: []string{"ci.yml"},
			want:  []string{"missing required workflow release.yml"},
		},
		{
			name:  "missing both",
			files: []string{"other.yml"},
			want:  []string{"missing required workflow ci.yml", "missing required workflow release.yml"},
		},
		{
			name:  "present",
			files: []string{"ci.yml", "release.yml"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := checkRequiredWorkflows(tc.files)
			if len(tc.want) == 0 {
				if len(issues) != 0 {
					t.Fatalf("unexpected issues: %v", issues)
				}
				return
			}
			for _, want := range tc.want {
				requireWorkflowIssue(t, issues, want)
			}
		})
	}
}

func TestStripWorkflowCommentsPreservesHashes(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "url fragment",
			line: "run: echo https://example.com/page#section",
			want: "run: echo https://example.com/page#section",
		},
		{
			name: "hash adjacent to text",
			line: "run: echo value#suffix",
			want: "run: echo value#suffix",
		},
		{
			name: "inline comment",
			line: "run: echo value # comment",
			want: "run: echo value ",
		},
		{
			name: "full line comment",
			line: "# comment",
			want: "",
		},
		{
			name: "indented comment",
			line: "  # comment",
			want: "  ",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lines := stripWorkflowComments(tc.line)
			if len(lines) != 1 || lines[0] != tc.want {
				t.Fatalf("stripWorkflowComments(%q) = %q, want %q", tc.line, lines, tc.want)
			}
		})
	}
}

func TestWorkflowRejectsUnsafeReleaseSettings(t *testing.T) {
	valid := validReleaseWorkflowContent()
	secondCheckout := "      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1\n        with:\n          persist-credentials: true\n"
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{
			name:    "missing persist credentials",
			content: requireReplacement(t, valid, "        with:\n          persist-credentials: false\n", ""),
			want:    []string{"release.yml: checkout missing persist-credentials: false"},
		},
		{
			name:    "persist credentials true",
			content: requireReplacement(t, valid, "persist-credentials: false", "persist-credentials: true"),
			want:    []string{"release.yml: checkout missing persist-credentials: false"},
		},
		{
			name: "second checkout missing persist credentials",
			content: requireReplacement(t, valid,
				"      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0\n",
				secondCheckout+"      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0\n"),
			want: []string{"release.yml: checkout missing persist-credentials: false"},
		},
		{
			name:    "wrong go version",
			content: requireReplacement(t, valid, `go-version: "1.27"`, `go-version: "1.23"`),
			want:    []string{`release.yml: missing go-version: "1.27"`},
		},
		{
			name:    "go version file",
			content: requireReplacement(t, valid, `go-version: "1.27"`, "go-version-file: go.mod"),
			want:    []string{"release.yml: forbidden go-version-file", `release.yml: missing go-version: "1.27"`},
		},
		{
			name: "loose grep smoke",
			content: requireReplacement(t, valid,
				"          test \"$output\" = \"$expected\"\n",
				"          grep -q '\"ok\":true' <<< \"$output\"\n"),
			want: []string{"release.yml: smoke test must compare exact envelope"},
		},
		{
			name: "missing exact envelope",
			content: requireReplacement(t, valid,
				`          expected="{\"ok\":true,\"command\":\"version\",\"data\":{\"version\":\"v1.0.0\"},\"errors\":[]}"`+"\n",
				""),
			want: []string{"release.yml: smoke test must compare exact envelope"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := checkWorkflow("release.yml", tc.content)
			for _, want := range tc.want {
				requireWorkflowIssue(t, issues, want)
			}
		})
	}
}
