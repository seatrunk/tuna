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

func stripWorkflowComments(content string) []string {
	raw := strings.Split(content, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		lines = append(lines, line)
	}
	return lines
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
		if strings.HasPrefix(trimmed, "permissions:") {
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
		for _, issue := range checkWorkflow(name, string(data)) {
			t.Error(issue)
		}
	}
	if checked == 0 {
		t.Fatal("no workflow files found")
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
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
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
	tests := []struct {
		name    string
		file    string
		content string
	}{
		{
			name:    "mutable tag",
			file:    "ci.yml",
			content: requireReplacement(t, valid, pinnedCheckout, "actions/checkout@v7.0.1"),
		},
		{
			name:    "short sha",
			file:    "ci.yml",
			content: requireReplacement(t, valid, pinnedCheckout, "actions/checkout@3d3c42e5aac5"),
		},
		{
			name:    "uppercase sha",
			file:    "ci.yml",
			content: requireReplacement(t, valid, pinnedCheckout, "actions/checkout@3D3C42E5AAC5BA805825DA76410C181273BA90B1"),
		},
		{
			name:    "pull_request_target",
			file:    "ci.yml",
			content: requireReplacement(t, valid, "pull_request:", "pull_request_target:"),
		},
		{
			name:    "missing permissions",
			file:    "ci.yml",
			content: requireReplacement(t, valid, "permissions:\n  contents: read\n", ""),
		},
		{
			name:    "release order",
			file:    "release.yml",
			content: brokenRelease,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := checkWorkflow(tc.file, tc.content)
			if len(issues) == 0 {
				t.Fatal("expected workflow to be rejected")
			}
		})
	}
}

func TestWorkflowRejectsMissingReleaseGuards(t *testing.T) {
	valid := validReleaseWorkflowContent()
	tests := []struct {
		name    string
		old     string
		content string
	}{
		{
			name:    "missing ref guard",
			old:     "GITHUB_REF_TYPE",
			content: requireReplacement(t, valid, "test \"$GITHUB_REF_TYPE\" = \"tag\"\n", ""),
		},
		{
			name:    "missing releasecheck",
			old:     "releasecheck",
			content: requireReplacement(t, valid, "go run ./cmd/releasecheck --tag \"$GITHUB_REF_NAME\" --changelog CHANGELOG.md\n", ""),
		},
		{
			name:    "missing arm64 target",
			old:     "linux-arm64",
			content: strings.ReplaceAll(valid, "linux-arm64", "linux-invalid"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := checkWorkflow("release.yml", tc.content)
			if len(issues) == 0 {
				t.Fatal("expected release workflow to be rejected")
			}
			found := false
			for _, issue := range issues {
				if strings.Contains(issue, tc.old) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected issue mentioning %q, got %v", tc.old, issues)
			}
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
			found := false
			for _, issue := range issues {
				if strings.Contains(issue, "non-canonical uses") {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected non-canonical uses issue, got %v", issues)
			}
		})
	}
}
