package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rootFixture(t *testing.T, root, status string) string {
	t.Helper()
	dir := filepath.Join(root, "s")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tasks.json")
	if err := os.WriteFile(path, []byte(document(task("A", status))), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SPEC.md"), []byte("- **Status:** APPROVED\n- **ID:** SPEC-001\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func rootChdir(t *testing.T, dir string) {
	t.Helper()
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
}

func TestRoot(t *testing.T) {
	t.Setenv("TUNA_ROOT", "")
	for _, source := range []string{"flag_absolute", "environment", "flag_equals", "flag_over_environment", "relative"} {
		t.Run(source, func(t *testing.T) {
			for _, command := range []string{"validate", "next", "status", "start", "record"} {
				t.Run(command, func(t *testing.T) {
					root := t.TempDir()
					if !filepath.IsAbs(root) {
						t.Fatal("temporary root must be absolute")
					}
					status := "pending"
					if command == "record" {
						status = "running"
					}
					path := rootFixture(t, root, status)
					args := []string{command, "--slug", "s"}
					switch source {
					case "environment":
						t.Setenv("TUNA_ROOT", root)
					case "flag_equals":
						args = append(args, "--root="+root)
					case "flag_over_environment":
						t.Setenv("TUNA_ROOT", filepath.Join(t.TempDir(), "missing"))
						args = append(args, "--root", root)
					case "relative":
						rootChdir(t, root)
						args = append(args, "--root", ".")
					default:
						args = append(args, "--root", root)
					}
					if command == "start" || command == "record" {
						args = append(args, "A")
					}
					if command == "record" {
						args = append(args, "--success")
					}
					raw := run(t, 0, args...)
					switch command {
					case "validate":
						d := dataOf[validationData](t, raw)
						if d.SpecID != "SPEC-001" || d.TaskCount != 1 {
							t.Fatalf("unexpected validation: %+v", d)
						}
					case "next":
						d := dataOf[nextData](t, raw)
						if len(d.Ready) != 1 || string(d.Ready[0]) != task("A", status) {
							t.Fatalf("unexpected ready tasks: %+v", d)
						}
					case "status":
						d := dataOf[statusData](t, raw)
						if d.Counts.Pending != 1 || len(d.Tasks) != 1 || string(d.Tasks[0]) != task("A", status) {
							t.Fatalf("unexpected status: %+v", d)
						}
					default:
						want := "running"
						if command == "record" {
							want = "done"
						}
						if readPlan(t, path).Tasks[0].Status() != want {
							t.Fatal("resolved tasks file was not updated")
						}
					}
				})
			}
		})
	}
	t.Run("explicit_tasks_over_root", func(t *testing.T) {
		root := t.TempDir()
		rootFixture(t, root, "pending")
		path := fixture(t, "tasks.json", document(task("B", "done")))
		d := dataOf[statusData](t, run(t, 0, "status", "--root", root, "--slug", "s", "--tasks", path))
		if !d.Complete || len(d.Tasks) != 1 || string(d.Tasks[0]) != task("B", "done") {
			t.Fatalf("explicit tasks were not used: %+v", d)
		}
	})
	t.Run("explicit_spec_over_root", func(t *testing.T) {
		root := t.TempDir()
		rootFixture(t, root, "pending")
		path := fixture(t, "SPEC.md", "- **Status:** DRAFT\n- **ID:** SPEC-001\n")
		assertCode(t, run(t, 1, "validate", "--root", root, "--slug", "s", "--spec", path), "SPEC_NOT_APPROVED")
	})
	for _, tc := range []struct {
		name  string
		value string
	}{
		{"environment_empty", ""},
		{"environment_whitespace", " \t\n"},
		{"default_without_environment", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TUNA_ROOT", tc.value)
			if tc.name == "default_without_environment" {
				if err := os.Unsetenv("TUNA_ROOT"); err != nil {
					t.Fatal(err)
				}
			}
			o, err := parseOptionsWithRoot([]string{"--slug", "s"}, os.Getenv("TUNA_ROOT"))
			if err != nil || o.spec != filepath.Join(".agent-ops", "s", "SPEC.md") || o.tasks != filepath.Join(".agent-ops", "s", "tasks.json") {
				t.Fatalf("unexpected default paths: %+v, %v", o, err)
			}
			var out, errout bytes.Buffer
			code := Run([]string{"status", "--slug", "s"}, &out, &errout)
			if code != 2 || out.Len() != 0 || !strings.Contains(errout.String(), o.tasks) {
				t.Fatalf("unexpected default lookup: %d, %q, %q", code, out.String(), errout.String())
			}
		})
	}
	t.Run("environment_without_slug", func(t *testing.T) {
		t.Setenv("TUNA_ROOT", filepath.Join(t.TempDir(), "missing"))
		path := fixture(t, "tasks.json", document())
		run(t, 0, "status", "--tasks", path)
	})
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"empty_root", []string{"--root", "", "--slug", "s"}},
		{"whitespace_root", []string{"--root", " \t\n", "--slug", "s"}},
		{"empty_equals_root", []string{"--root=", "--slug", "s"}},
		{"root_without_slug", []string{"--root", "plans"}},
		{"missing_root_value", []string{"--slug", "s", "--root"}},
		{"nonexistent_root", []string{"--root", filepath.Join(t.TempDir(), "missing"), "--slug", "s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run(t, 2, append([]string{"status"}, tc.args...)...)
		})
	}
	t.Run("root_without_slug_with_explicit_tasks", func(t *testing.T) {
		path := fixture(t, "tasks.json", document())
		run(t, 2, "status", "--root", t.TempDir(), "--tasks", path)
	})
	for _, source := range []string{"flag", "environment"} {
		t.Run("preserve_spaces_"+source, func(t *testing.T) {
			rootChdir(t, t.TempDir())
			root := " plans"
			rootFixture(t, root, "pending")
			args := []string{"status", "--slug", "s"}
			if source == "flag" {
				args = append(args, "--root", root)
			} else {
				t.Setenv("TUNA_ROOT", root)
			}
			d := dataOf[statusData](t, run(t, 0, args...))
			if d.Counts.Pending != 1 {
				t.Fatalf("unexpected status: %+v", d)
			}
		})
	}
}
