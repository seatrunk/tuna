package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRecordBlock(t *testing.T) {
	for _, status := range []string{"pending", "running", "in_review", "blocked", "done", "missing"} {
		t.Run(status, func(t *testing.T) {
			initial := status
			id := "A"
			if status == "missing" {
				initial, id = "pending", "absent"
			}
			doc := document(strings.Replace(task("A", initial), `"tier":`, `"attempts":2,"last_error":"original error","blocked_reason":"original reason","started_at":"2020-01-01T00:00:00Z","escalate":"original","tier":`, 1))
			path := fixture(t, "tasks.json", doc)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, before) {
				t.Fatal("could not load original file identity")
			}
			want := 0
			if status == "done" || status == "missing" {
				want = 1
			}
			reason := "  external dependency unavailable \t"
			out := run(t, want, "record", id, "--block", "--reason", reason, "--tasks", path)
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if status == "blocked" || want == 1 {
				raw, err := os.ReadFile(path)
				if err != nil || string(raw) != doc || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
					t.Fatalf("unchanged transition rewrote file: %s, %v", raw, err)
				}
			} else if os.SameFile(before, after) {
				t.Fatal("write did not replace file atomically")
			}
			if want == 1 {
				code := "INVALID_TRANSITION"
				if status == "missing" {
					code = "TASK_NOT_FOUND"
				}
				assertCode(t, out, code)
				return
			}
			data := dataOf[json.RawMessage](t, out)
			if !bytes.HasSuffix(data, []byte(`,"escalate":true}`)) || bytes.Count(data, []byte(`"escalate":`)) != 1 {
				t.Fatalf("invalid escalation: %s", data)
			}
			stored := readPlan(t, path).Tasks[0]
			if status == "blocked" {
				reason = "original reason"
			} else if stored.Field("started_at").Present {
				t.Fatal("started_at retained")
			}
			if stored.Status() != "blocked" || stored.BlockedReason() != reason || stored.Attempts() != 2 || stored.Tier() != "medium" || stored.LastError() != "original error" {
				t.Fatal("incorrect block mutation")
			}
			storedJSON, err := stored.JSON()
			if err != nil {
				t.Fatal(err)
			}
			var expected map[string]any
			if err := json.Unmarshal(storedJSON, &expected); err != nil {
				t.Fatal(err)
			}
			expected["escalate"] = true
			if !reflect.DeepEqual(dataOf[map[string]any](t, out), expected) {
				t.Fatalf("response differs from stored task: %s", out)
			}
			if string(stored.Extras()["escalate"]) != `"original"` {
				t.Fatal("escalate extra overwritten on disk")
			}
		})
	}
}

func TestRecordBlockUsage(t *testing.T) {
	for _, source := range []string{"pending", "blocked", "malformed", "missing"} {
		for _, tc := range []struct {
			name  string
			flags []string
		}{
			{"no_reason", []string{"--block"}},
			{"empty_reason", []string{"--block", "--reason", ""}},
			{"spaces_reason", []string{"--block", "--reason", "   "}},
			{"unicode_whitespace", []string{"--block", "--reason", "\t\n\u2003"}},
			{"empty_equals", []string{"--block", "--reason="}},
			{"fail", []string{"--block", "--fail", "--reason", "reason"}},
			{"review", []string{"--block", "--review", "--reason", "reason"}},
			{"success", []string{"--block", "--success", "--reason", "reason"}},
			{"no_kind", []string{"--reason", "reason"}},
		} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "tasks.json")
				doc := document(task("A", source))
				if source == "malformed" {
					doc = "{"
				}
				if source != "missing" {
					if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
						t.Fatal(err)
					}
				}
				args := append([]string{"record", "A", "--tasks", path}, tc.flags...)
				var out, errout bytes.Buffer
				if code := Run(args, &out, &errout); code != 2 || out.Len() != 0 || errout.Len() == 0 {
					t.Fatalf("invalid usage result: %d, %q, %q", code, out.String(), errout.String())
				}
				if !strings.Contains(errout.String(), "--reason") && !strings.Contains(errout.String(), "exactly one") {
					t.Fatalf("usage must precede file access: %s", errout.String())
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(path), "tasks.lock")); !os.IsNotExist(err) {
					t.Fatalf("lock exists: %v", err)
				}
				if source != "missing" {
					raw, err := os.ReadFile(path)
					if err != nil || string(raw) != doc {
						t.Fatalf("usage changed file: %s, %v", raw, err)
					}
				}
			})
		}
	}
}

func TestRecordBlockNoCascade(t *testing.T) {
	path := fixture(t, "tasks.json", document(task("A", "pending"), task("B", "pending", "A"), task("C", "pending", "B")))
	run(t, 0, "record", "A", "--block", "--reason=external dependency", "--tasks", path)
	p := readPlan(t, path)
	for _, task := range p.Tasks[1:] {
		if task.Status() != "pending" {
			t.Fatalf("dependent %s changed to %s", task.ID(), task.Status())
		}
	}
	d := dataOf[nextData](t, run(t, 0, "next", "--tasks", path))
	if len(d.Ready) != 0 || !reflect.DeepEqual(d.BlockedTasks, []string{"A"}) {
		t.Fatalf("unexpected next: %+v", d)
	}
	s := dataOf[statusData](t, run(t, 0, "status", "--tasks", path))
	if !reflect.DeepEqual(s.BlockedTasks, []string{"A"}) || !reflect.DeepEqual(s.StalledTasks, []stalledTask{{"B", "A"}, {"C", "A"}}) {
		t.Fatalf("unexpected status: %+v", s)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"B", "C"} {
		assertCode(t, run(t, 1, "start", id, "--tasks", path), "UNMET_DEPENDENCIES")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("start changed blocked DAG: %s, %v", after, err)
	}
}
