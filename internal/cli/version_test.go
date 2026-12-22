package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/seatrunk/tuna/internal/version"
)

func TestVersionCommand(t *testing.T) {
	originalVersion, originalCommit := version.Version, version.Commit
	t.Cleanup(func() {
		version.Version, version.Commit = originalVersion, originalCommit
	})
	version.Version = "v1.2.3"
	version.Commit = "abc1234"
	want := `{"ok":true,"command":"version","data":{"version":"v1.2.3","commit":"abc1234","platform":"` + runtime.GOOS + "/" + runtime.GOARCH + `"},"errors":[]}` + "\n"
	for _, args := range [][]string{{"version"}, {"--version"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := Run(args, &out, &errOut); code != 0 || errOut.Len() != 0 || out.String() != want {
				t.Fatalf("Run(%v) = %d, %q, %q; want 0, %q, empty", args, code, out.String(), errOut.String(), want)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(out.Bytes(), &fields); err != nil || len(fields) != 4 {
				t.Fatalf("invalid envelope: %q, %v", out.String(), err)
			}
		})
	}
}

func TestVersionRejectsExtraArguments(t *testing.T) {
	for _, args := range [][]string{
		{"version", "extra"},
		{"version", "--tasks", "x"},
		{"version", "--tasks=x"},
		{"version", "--slug", "a"},
		{"version", "--version"},
		{"--version", "extra"},
		{"--version", "--slug", "a"},
		{"--version", "--tasks=x"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Run(args, &out, &errOut)
			if code != 2 || out.Len() != 0 {
				t.Fatalf("Run(%v) = %d, stdout %q; want exit 2 with empty stdout", args, code, out.String())
			}
			message := errOut.String()
			trimmed := strings.TrimSpace(message)
			if trimmed == "" || strings.HasPrefix(trimmed, "{") || strings.Count(message, "\n") != 1 {
				t.Fatalf("Run(%v) stderr = %q; want one plain-text line", args, message)
			}
		})
	}
}

func TestVersionDoesNotTouchWorkspace(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, ".agent-ops", "demo-1")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"tasks.json": "{", "SPEC.md": "invalid"} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TUNA_ROOT", workspace)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	for _, args := range [][]string{{"version"}, {"--version"}} {
		var out, errOut bytes.Buffer
		if code := Run(args, &out, &errOut); code != 0 || errOut.Len() != 0 {
			t.Fatalf("Run(%v) = %d, stderr %q", args, code, errOut.String())
		}
		v, c, p := version.Resolve()
		data, err := json.Marshal(versionData{Version: v, Commit: c, Platform: p})
		if err != nil {
			t.Fatal(err)
		}
		want := `{"ok":true,"command":"version","data":` + string(data) + `,"errors":[]}` + "\n"
		if out.String() != want {
			t.Fatalf("Run(%v) = %q, want %q", args, out.String(), want)
		}
	}
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() == "tasks.lock" {
			t.Fatalf("lock created: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"tasks.json": "{", "SPEC.md": "invalid"} {
		raw, err := os.ReadFile(filepath.Join(workspace, name))
		if err != nil || string(raw) != want {
			t.Fatalf("%s changed: %q, %v", name, raw, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != ".agent-ops" {
		t.Fatalf("unexpected workspace entries: %v", entries)
	}
}
