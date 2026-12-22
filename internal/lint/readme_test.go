package lint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/seatrunk/tuna/internal/cli"
)

var readmeMarkdownLinkPattern = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

var readmeSrcAttributePattern = regexp.MustCompile(`\bsrc="([^"]+)"`)

var readmeArtifactPattern = regexp.MustCompile(`tuna-\$\{TAG\}-[A-Za-z0-9._-]+`)

var readmeStartedAtPattern = regexp.MustCompile(`"started_at":"[^"]*"`)

var readmeDatedPhrases = []string{"Until the next release", "after `v1.2.0`"}

type readmeBlock struct {
	lang    string
	content string
}

type readmeQuickstartStep struct {
	command  string
	expected string
}

func readmeRepoRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("go.mod not found")
		}
		root = parent
	}
}

func relativeReadmeTargets(content string) []string {
	seen := map[string]bool{}
	var targets []string
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "mailto:") {
			return
		}
		target, _, _ := strings.Cut(raw, "#")
		if target == "" || seen[target] {
			return
		}
		seen[target] = true
		targets = append(targets, target)
	}
	for _, match := range readmeMarkdownLinkPattern.FindAllStringSubmatch(content, -1) {
		add(match[1])
	}
	for _, match := range readmeSrcAttributePattern.FindAllStringSubmatch(content, -1) {
		add(match[1])
	}
	return targets
}

func checkReadmeRelativeLinks(content string, exists func(string) bool) []string {
	var issues []string
	for _, target := range relativeReadmeTargets(content) {
		if !exists(target) {
			issues = append(issues, fmt.Sprintf("README.md: missing relative link target %q", target))
		}
	}
	return issues
}

func readmeQuickstart(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	index := strings.Index(content, "## Quickstart")
	if index < 0 {
		return ""
	}
	section := content[index:]
	if next := strings.Index(section[len("## Quickstart"):], "\n## "); next >= 0 {
		section = section[:len("## Quickstart")+next]
	}
	return section
}

func readmeMarkdownBlocks(content string) []readmeBlock {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	var blocks []readmeBlock
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "```") {
			continue
		}
		lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
		var body []string
		i++
		for ; i < len(lines); i++ {
			if strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
				break
			}
			body = append(body, lines[i])
		}
		blocks = append(blocks, readmeBlock{lang: lang, content: strings.Join(body, "\n")})
	}
	return blocks
}

func readmeBlockAfterMarker(content, marker string) (string, bool) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	found := false
	for i, line := range lines {
		if !found {
			if strings.Contains(line, marker) {
				found = true
			}
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "```") {
			continue
		}
		var body []string
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(strings.TrimSpace(lines[j]), "```") {
				return strings.Join(body, "\n"), true
			}
			body = append(body, lines[j])
		}
		return "", false
	}
	return "", false
}

func readmeDownloadBlock(quickstart string) (string, bool) {
	for _, block := range readmeMarkdownBlocks(quickstart) {
		if block.lang == "bash" && strings.Contains(block.content, "SHA256SUMS") && strings.Contains(block.content, "tuna-${TAG}-") {
			return block.content, true
		}
	}
	return "", false
}

func readmeTranscriptBlock(quickstart string) (string, bool) {
	for _, block := range readmeMarkdownBlocks(quickstart) {
		if block.lang == "bash" && strings.Contains(block.content, "tuna validate --slug demo") && strings.Contains(block.content, "# {") {
			return block.content, true
		}
	}
	return "", false
}

func readmeArtifacts(content string) []string {
	seen := map[string]bool{}
	var artifacts []string
	for _, match := range readmeArtifactPattern.FindAllString(content, -1) {
		if seen[match] {
			continue
		}
		seen[match] = true
		artifacts = append(artifacts, match)
	}
	if strings.Contains(content, "SHA256SUMS") && !seen["SHA256SUMS"] {
		artifacts = append(artifacts, "SHA256SUMS")
	}
	return artifacts
}

func checkReadmeQuickstartArtifacts(readme, release string) []string {
	var issues []string
	quickstart := readmeQuickstart(readme)
	if quickstart == "" {
		return []string{"README.md: missing Quickstart section"}
	}
	block, ok := readmeDownloadBlock(quickstart)
	if !ok {
		return []string{"README.md: missing Quickstart download block"}
	}
	referenced := readmeArtifacts(block)
	if len(referenced) == 0 {
		issues = append(issues, "README.md: Quickstart download block references no release artifacts")
	}
	produced := map[string]bool{}
	for _, artifact := range readmeArtifacts(release) {
		produced[artifact] = true
	}
	for _, artifact := range referenced {
		if !produced[artifact] {
			issues = append(issues, fmt.Sprintf("README.md: Quickstart artifact %q is not produced by release.yml", artifact))
		}
	}
	return issues
}

func checkReadmeDatedPhrases(readme string) []string {
	var issues []string
	for _, phrase := range readmeDatedPhrases {
		if strings.Contains(readme, phrase) {
			issues = append(issues, fmt.Sprintf("README.md: dated phrase %q must not reappear", phrase))
		}
	}
	return issues
}

func parseReadmeQuickstartTranscript(block string) ([]readmeQuickstartStep, []string) {
	lines := strings.Split(strings.ReplaceAll(block, "\r\n", "\n"), "\n")
	var steps []readmeQuickstartStep
	var issues []string
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "tuna ") {
			continue
		}
		expected := ""
		found := false
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimSpace(lines[j])
			if next == "" {
				continue
			}
			if strings.HasPrefix(next, "# ") {
				expected = strings.TrimSpace(strings.TrimPrefix(next, "# "))
				found = true
				i = j
			}
			break
		}
		if !found || !strings.HasPrefix(expected, "{") || !json.Valid([]byte(expected)) {
			issues = append(issues, fmt.Sprintf("README.md: missing valid expected envelope for %q", line))
			continue
		}
		steps = append(steps, readmeQuickstartStep{command: line, expected: expected})
	}
	if len(steps) == 0 {
		issues = append(issues, "README.md: no Quickstart commands found")
	}
	return steps, issues
}

func normalizeReadmeStartedAt(envelope string) string {
	return readmeStartedAtPattern.ReplaceAllString(envelope, `"started_at":"2026-01-01T00:00:00Z"`)
}

func TestReadmeRelativeLinks(t *testing.T) {
	root := readmeRepoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	exists := func(target string) bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(target)))
		return err == nil
	}
	for _, issue := range checkReadmeRelativeLinks(string(data), exists) {
		t.Error(issue)
	}
}

func TestReadmeRelativeLinksControls(t *testing.T) {
	files := map[string]bool{
		"docs/guide.md":   true,
		"assets/logo.svg": true,
	}
	exists := func(target string) bool {
		return files[target]
	}
	valid := "[Guide](docs/guide.md#section)\n<img src=\"assets/logo.svg\">\n[Web](https://example.com)\n[Mail](mailto:dev@example.com)\n[Top](#top)\n"
	if issues := checkReadmeRelativeLinks(valid, exists); len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	broken := valid + "[Missing](docs/missing.md#fragment)\n<img src=\"assets/missing.svg\">\n"
	issues := checkReadmeRelativeLinks(broken, exists)
	want := []string{
		`README.md: missing relative link target "docs/missing.md"`,
		`README.md: missing relative link target "assets/missing.svg"`,
	}
	if len(issues) != len(want) {
		t.Fatalf("issues = %v, want %v", issues, want)
	}
	for i := range want {
		if issues[i] != want[i] {
			t.Fatalf("issues = %v, want %v", issues, want)
		}
	}
}

func TestReadmeQuickstartArtifactsMatchRelease(t *testing.T) {
	root := readmeRepoRoot(t)
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range checkReadmeQuickstartArtifacts(string(readme), string(release)) {
		t.Error(issue)
	}
	for _, issue := range checkReadmeDatedPhrases(string(readme)) {
		t.Error(issue)
	}
}

func TestReadmeArtifactGuardControls(t *testing.T) {
	validReadme := "## Quickstart\n\n```bash\ncurl -fsSLO \"${BASE}/tuna-${TAG}-linux-amd64\"\ncurl -fsSLO \"${BASE}/SHA256SUMS\"\n```\n\n## Reference\n"
	validRelease := "go build -o \"dist/tuna-${TAG}-linux-amd64\" ./cmd/tuna\nsha256sum dist/tuna-${TAG}-linux-amd64 > SHA256SUMS\n"
	if issues := checkReadmeQuickstartArtifacts(validReadme, validRelease); len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	brokenReadme := strings.Replace(validReadme, "linux-amd64", "linux-mips", 1)
	issues := checkReadmeQuickstartArtifacts(brokenReadme, validRelease)
	want := `README.md: Quickstart artifact "tuna-${TAG}-linux-mips" is not produced by release.yml`
	if len(issues) != 1 || issues[0] != want {
		t.Fatalf("issues = %v, want %q", issues, want)
	}
	brokenRelease := strings.Replace(validRelease, "linux-amd64", "linux-mips", 1)
	issues = checkReadmeQuickstartArtifacts(validReadme, brokenRelease)
	want = `README.md: Quickstart artifact "tuna-${TAG}-linux-amd64" is not produced by release.yml`
	if len(issues) != 1 || issues[0] != want {
		t.Fatalf("issues = %v, want %q", issues, want)
	}
	if issues := checkReadmeDatedPhrases(validReadme); len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	for _, phrase := range readmeDatedPhrases {
		issues := checkReadmeDatedPhrases(validReadme + "\n" + phrase + "\n")
		want := fmt.Sprintf("README.md: dated phrase %q must not reappear", phrase)
		if len(issues) != 1 || issues[0] != want {
			t.Fatalf("issues = %v, want %q", issues, want)
		}
	}
}

func TestReadmeQuickstartTranscript(t *testing.T) {
	root := readmeRepoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	quickstart := readmeQuickstart(string(data))
	if quickstart == "" {
		t.Fatal("README.md: missing Quickstart section")
	}
	specBlock, ok := readmeBlockAfterMarker(quickstart, ".agent-ops/demo/SPEC.md")
	if !ok {
		t.Fatal("README.md: missing SPEC.md block")
	}
	tasksBlock, ok := readmeBlockAfterMarker(quickstart, ".agent-ops/demo/tasks.json")
	if !ok {
		t.Fatal("README.md: missing tasks.json block")
	}
	transcriptBlock, ok := readmeTranscriptBlock(quickstart)
	if !ok {
		t.Fatal("README.md: missing Quickstart transcript block")
	}
	steps, issues := parseReadmeQuickstartTranscript(transcriptBlock)
	for _, issue := range issues {
		t.Error(issue)
	}
	if len(steps) == 0 {
		t.FailNow()
	}
	tempRoot := filepath.Join(t.TempDir(), ".agent-ops")
	demoDir := filepath.Join(tempRoot, "demo")
	if err := os.MkdirAll(demoDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "SPEC.md"), []byte(specBlock), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "tasks.json"), []byte(tasksBlock), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TUNA_ROOT", "")
	for _, step := range steps {
		step := step
		t.Run(step.command, func(t *testing.T) {
			fields := strings.Fields(step.command)
			if len(fields) < 2 || fields[0] != "tuna" {
				t.Fatalf("unexpected Quickstart command %q", step.command)
			}
			args := append([]string{}, fields[1:]...)
			args = append(args, "--root", tempRoot)
			var stdout, stderr bytes.Buffer
			code := cli.Run(args, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("%s: exit %d; stdout=%q stderr=%q", step.command, code, stdout.String(), stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("%s: stderr = %q", step.command, stderr.String())
			}
			if !strings.HasSuffix(stdout.String(), "\n") {
				t.Fatalf("%s: stdout missing trailing newline: %q", step.command, stdout.String())
			}
			actual := normalizeReadmeStartedAt(strings.TrimSuffix(stdout.String(), "\n"))
			expected := normalizeReadmeStartedAt(step.expected)
			if actual != expected {
				t.Errorf("%s: envelope mismatch\n got: %s\nwant: %s", step.command, actual, expected)
			}
		})
	}
}
