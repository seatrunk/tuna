package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/seatrunk/tuna/internal/lock"
	"github.com/seatrunk/tuna/internal/plan"
)

type reopenEntry struct {
	At                    string `json:"at"`
	Reason                string `json:"reason"`
	PreviousBlockedReason string `json:"previous_blocked_reason"`
	ExtraAttempts         int    `json:"extra_attempts"`
}

func reopenEntries(t *testing.T, task *plan.Task) []reopenEntry {
	t.Helper()
	field := task.Field("reopen_history")
	if !field.Present {
		return nil
	}
	var entries []reopenEntry
	if err := json.Unmarshal(field.Raw, &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

func blockedByMaxAttempts() string {
	blocked := strings.Replace(task("A", "blocked"), `"tier":`, `"attempts":2,"last_error":"original error","blocked_reason":"max_attempts reached","started_at":"2020-01-01T00:00:00Z","tier":`, 1)
	return strings.Replace(document(blocked), `"spec_id":`, `"max_attempts":2,"spec_id":`, 1)
}

func reopenUsageFixture(t *testing.T, source string) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tasks.json")
	doc := document(task("A", "pending"))
	switch source {
	case "blocked":
		blocked := strings.Replace(task("A", "blocked"), `"tier":`, `"attempts":2,"blocked_reason":"original reason","tier":`, 1)
		doc = document(blocked)
	case "malformed":
		doc = "{"
	}
	if source != "missing" {
		if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return path, doc
}

func assertReopenUsage(t *testing.T, source, path, doc string, args []string) {
	t.Helper()
	var out, errout bytes.Buffer
	if code := Run(args, &out, &errout); code != 2 || out.Len() != 0 || errout.Len() == 0 {
		t.Fatalf("%v: invalid usage result: %d, %q, %q", args, code, out.String(), errout.String())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "tasks.lock")); !os.IsNotExist(err) {
		t.Fatalf("%v: lock exists: %v", args, err)
	}
	if source != "missing" {
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != doc {
			t.Fatalf("%v: usage changed file: %s, %v", args, raw, err)
		}
	}
}

func TestRecordReopen(t *testing.T) {
	t.Run("max_attempts", func(t *testing.T) {
		initial := blockedByMaxAttempts()
		path := fixture(t, "tasks.json", initial)
		link := filepath.Join(filepath.Dir(path), "previous.json")
		if err := os.Link(path, link); err != nil {
			t.Fatal(err)
		}
		reason := "  external dependency resolved \t"
		started := time.Now().UTC().Truncate(time.Second)
		out := run(t, 0, "record", "A", "--reopen", "--reason", reason, "--tasks", path)
		var envelope struct {
			OK      bool
			Command string
		}
		if err := json.Unmarshal(out, &envelope); err != nil {
			t.Fatal(err)
		}
		if !envelope.OK || envelope.Command != "record" {
			t.Fatalf("unexpected envelope: %s", out)
		}
		data := dataOf[map[string]json.RawMessage](t, out)
		for _, key := range []string{"escalate", "blocked_reason", "started_at"} {
			if _, present := data[key]; present {
				t.Fatalf("%s must be absent: %s", key, out)
			}
		}
		if string(data["status"]) != `"pending"` || string(data["attempts"]) != "2" || string(data["max_attempts"]) != "3" ||
			string(data["tier"]) != `"medium"` || string(data["last_error"]) != `"original error"` || !bytes.Contains(out, []byte(`"html":"<>&"`)) {
			t.Fatalf("unexpected data: %s", out)
		}
		after, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		previous, err := os.Stat(link)
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(previous, after) {
			t.Fatalf("write did not replace file atomically")
		}
		stale, err := os.ReadFile(link)
		if err != nil || string(stale) != initial {
			t.Fatalf("replacement rewrote the previous file: %s, %v", stale, err)
		}
		leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".tuna-*"))
		if err != nil || len(leftovers) != 0 {
			t.Fatalf("temporary files: %v %v", leftovers, err)
		}
		p := readPlan(t, path)
		if p.MaxAttempts() != 2 || string(p.Field("max_attempts").Raw) != "2" {
			t.Fatalf("global max_attempts changed: %s", p.Field("max_attempts").Raw)
		}
		stored := p.Tasks[0]
		storedJSON, err := stored.JSON()
		if err != nil {
			t.Fatal(err)
		}
		var expected map[string]any
		if err := json.Unmarshal(storedJSON, &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(dataOf[map[string]any](t, out), expected) {
			t.Fatalf("response differs from stored task: %s", out)
		}
		entries := reopenEntries(t, stored)
		if len(entries) != 1 {
			t.Fatalf("unexpected reopen_history: %+v", entries)
		}
		at, err := time.Parse(time.RFC3339, entries[0].At)
		if err != nil || !strings.HasSuffix(entries[0].At, "Z") || strings.Contains(entries[0].At, ".") || at.Before(started) || at.After(time.Now()) {
			t.Fatalf("invalid at: %+v %v", entries[0], err)
		}
		if entries[0].Reason != reason || entries[0].PreviousBlockedReason != "max_attempts reached" || entries[0].ExtraAttempts != 1 {
			t.Fatalf("unexpected entry: %+v", entries[0])
		}
	})

	t.Run("block_transition", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			flags     []string
			wantMax   bool
			wantValue int
			extra     int
		}{
			{"default", nil, false, 0, 0},
			{"extra", []string{"--extra-attempts", "2"}, true, 4, 2},
			{"extra_equals", []string{"--extra-attempts=2"}, true, 4, 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				initial := strings.Replace(task("A", "pending"), `"tier":`, `"attempts":0,"tier":`, 1)
				path := fixture(t, "tasks.json", strings.Replace(document(initial), `"spec_id":`, `"max_attempts":2,"spec_id":`, 1))
				run(t, 0, "record", "A", "--block", "--reason", "waiting on upstream", "--tasks", path)
				args := append([]string{"record", "A", "--reopen", "--reason", "resolved", "--tasks", path}, tc.flags...)
				run(t, 0, args...)
				p := readPlan(t, path)
				stored := p.Tasks[0]
				raw, err := stored.JSON()
				if err != nil {
					t.Fatal(err)
				}
				if stored.Status() != "pending" || stored.Field("blocked_reason").Present {
					t.Fatalf("unexpected task: %s", raw)
				}
				if stored.Field("max_attempts").Present != tc.wantMax || (tc.wantMax && stored.MaxAttempts(p) != tc.wantValue) {
					t.Fatalf("unexpected max_attempts: %s", raw)
				}
				entries := reopenEntries(t, stored)
				if len(entries) != 1 || entries[0].ExtraAttempts != tc.extra || entries[0].PreviousBlockedReason != "waiting on upstream" {
					t.Fatalf("unexpected history: %+v", entries)
				}
				if p.MaxAttempts() != 2 {
					t.Fatalf("global max_attempts changed: %d", p.MaxAttempts())
				}
			})
		}
	})

	t.Run("twice", func(t *testing.T) {
		path := fixture(t, "tasks.json", blockedByMaxAttempts())
		run(t, 0, "record", "A", "--reopen", "--reason", "first", "--tasks", path)
		first := reopenEntries(t, readPlan(t, path).Tasks[0])
		if len(first) != 1 {
			t.Fatalf("unexpected first history: %+v", first)
		}
		run(t, 0, "record", "A", "--block", "--reason", "again", "--tasks", path)
		run(t, 0, "record", "A", "--reopen", "--reason", "second", "--tasks", path)
		entries := reopenEntries(t, readPlan(t, path).Tasks[0])
		if len(entries) != 2 || !reflect.DeepEqual(entries[0], first[0]) || entries[1].Reason != "second" || entries[1].PreviousBlockedReason != "again" || entries[1].ExtraAttempts != 0 {
			t.Fatalf("unexpected history: %+v", entries)
		}
	})

	t.Run("repeated_extra_attempts", func(t *testing.T) {
		path := fixture(t, "tasks.json", blockedByMaxAttempts())
		run(t, 0, "record", "A", "--reopen", "--reason", "resolved", "--extra-attempts", "1", "--extra-attempts", "2", "--tasks", path)
		p := readPlan(t, path)
		entries := reopenEntries(t, p.Tasks[0])
		if len(entries) != 1 || entries[0].ExtraAttempts != 2 || p.Tasks[0].Status() != "pending" || p.Tasks[0].MaxAttempts(p) != 4 {
			t.Fatalf("unexpected repeated extra attempts: %+v", entries)
		}
	})

	t.Run("extra_attempts_cap", func(t *testing.T) {
		path := fixture(t, "tasks.json", blockedByMaxAttempts())
		run(t, 0, "record", "A", "--reopen", "--reason", "resolved", "--extra-attempts", "1000000", "--tasks", path)
		p := readPlan(t, path)
		if p.Tasks[0].Status() != "pending" || p.Tasks[0].MaxAttempts(p) != 1000002 {
			t.Fatalf("unexpected capped task: %s", p.Tasks[0].Field("max_attempts").Raw)
		}
	})

	t.Run("root_slug", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "demo")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "tasks.json")
		if err := os.WriteFile(path, []byte(blockedByMaxAttempts()), 0600); err != nil {
			t.Fatal(err)
		}
		run(t, 0, "record", "A", "--reopen", "--reason", "resolved", "--root", root, "--slug", "demo")
		p := readPlan(t, path)
		if p.Tasks[0].Status() != "pending" || p.Tasks[0].MaxAttempts(p) != 3 {
			t.Fatalf("unexpected root/slug task: %s", p.Tasks[0].Field("max_attempts").Raw)
		}
	})

	t.Run("env_root_slug", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "demo")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "tasks.json")
		if err := os.WriteFile(path, []byte(blockedByMaxAttempts()), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TUNA_ROOT", root)
		run(t, 0, "record", "A", "--reopen", "--reason", "resolved", "--slug", "demo")
		p := readPlan(t, path)
		if p.Tasks[0].Status() != "pending" || p.Tasks[0].MaxAttempts(p) != 3 {
			t.Fatalf("unexpected env root task: %s", p.Tasks[0].Field("max_attempts").Raw)
		}
	})

	for _, status := range []string{"pending", "running", "in_review", "done"} {
		t.Run("invalid_transition/"+status, func(t *testing.T) {
			doc := document(task("A", status))
			path := fixture(t, "tasks.json", doc)
			link := filepath.Join(filepath.Dir(path), "previous.json")
			if err := os.Link(path, link); err != nil {
				t.Fatal(err)
			}
			assertCode(t, run(t, 1, "record", "A", "--reopen", "--reason", "resolved", "--tasks", path), "INVALID_TRANSITION")
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			pinned, err := os.Stat(link)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || string(raw) != doc || !os.SameFile(pinned, after) {
				t.Fatalf("failed transition rewrote file: %s, %v", raw, err)
			}
		})
	}

	t.Run("not_found", func(t *testing.T) {
		doc := document(task("A", "blocked"))
		path := fixture(t, "tasks.json", doc)
		link := filepath.Join(filepath.Dir(path), "previous.json")
		if err := os.Link(path, link); err != nil {
			t.Fatal(err)
		}
		assertCode(t, run(t, 1, "record", "absent", "--reopen", "--reason", "resolved", "--tasks", path), "TASK_NOT_FOUND")
		after, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		pinned, err := os.Stat(link)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != doc || !os.SameFile(pinned, after) {
			t.Fatalf("missing task rewrote file: %s, %v", raw, err)
		}
	})

	t.Run("malformed_history", func(t *testing.T) {
		doc := strings.Replace(blockedByMaxAttempts(), `"tier":`, `"reopen_history":[1,2],"tier":`, 1)
		path := fixture(t, "tasks.json", doc)
		var out, errout bytes.Buffer
		if code := Run([]string{"record", "A", "--reopen", "--reason", "resolved", "--tasks", path}, &out, &errout); code != 2 || out.Len() != 0 || errout.Len() == 0 {
			t.Fatalf("invalid history result: %d, %q, %q", code, out.String(), errout.String())
		}
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != doc {
			t.Fatalf("invalid history rewrote file: %s, %v", raw, err)
		}
		lockPath := filepath.Join(filepath.Dir(path), "tasks.lock")
		if _, err := os.Stat(lockPath); err != nil {
			t.Fatalf("expected lock file: %v", err)
		}
		guard, err := lock.Acquire(lockPath)
		if err != nil {
			t.Fatalf("expected lock release: %v", err)
		}
		if err := guard.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRecordReopenUsage(t *testing.T) {
	for _, source := range []string{"pending", "blocked", "malformed", "missing"} {
		for _, tc := range []struct {
			name  string
			flags []string
		}{
			{"no_reason", []string{"--reopen"}},
			{"empty_reason", []string{"--reopen", "--reason", ""}},
			{"spaces_reason", []string{"--reopen", "--reason", "   "}},
			{"unicode_whitespace", []string{"--reopen", "--reason", "\t\n\u2003"}},
			{"empty_equals", []string{"--reopen", "--reason="}},
			{"reopen_value", []string{"--reopen=true", "--reason", "reason"}},
			{"reopen_fail", []string{"--reopen", "--fail", "--reason", "reason"}},
			{"reopen_block", []string{"--reopen", "--block", "--reason", "reason"}},
			{"reopen_review", []string{"--reopen", "--review", "--reason", "reason"}},
			{"reopen_success", []string{"--reopen", "--success", "--reason", "reason"}},
			{"extra_zero", []string{"--reopen", "--reason", "reason", "--extra-attempts", "0"}},
			{"extra_negative", []string{"--reopen", "--reason", "reason", "--extra-attempts", "-1"}},
			{"extra_zero_equals", []string{"--reopen", "--reason", "reason", "--extra-attempts=0"}},
			{"extra_negative_equals", []string{"--reopen", "--reason", "reason", "--extra-attempts=-1"}},
			{"extra_text", []string{"--reopen", "--reason", "reason", "--extra-attempts", "abc"}},
			{"extra_text_equals", []string{"--reopen", "--reason", "reason", "--extra-attempts=abc"}},
			{"extra_empty_equals", []string{"--reopen", "--reason", "reason", "--extra-attempts="}},
			{"extra_fraction", []string{"--reopen", "--reason", "reason", "--extra-attempts", "1.5"}},
			{"extra_plus", []string{"--reopen", "--reason", "reason", "--extra-attempts", "+1"}},
			{"extra_plus_equals", []string{"--reopen", "--reason", "reason", "--extra-attempts=+1"}},
			{"extra_above_cap", []string{"--reopen", "--reason", "reason", "--extra-attempts", "1000001"}},
			{"extra_max_int64", []string{"--reopen", "--reason", "reason", "--extra-attempts", "9223372036854775807"}},
			{"extra_overflow", []string{"--reopen", "--reason", "reason", "--extra-attempts", "99999999999999999999"}},
			{"extra_repeat_invalid", []string{"--reopen", "--reason", "reason", "--extra-attempts", "1", "--extra-attempts", "x"}},
			{"extra_missing", []string{"--reopen", "--reason", "reason", "--extra-attempts"}},
			{"extra_before_tasks", []string{"--reopen", "--reason", "reason", "--extra-attempts"}},
			{"extra_fail", []string{"--fail", "--extra-attempts", "1"}},
			{"extra_block", []string{"--block", "--reason", "reason", "--extra-attempts", "1"}},
			{"extra_review", []string{"--review", "--extra-attempts", "1"}},
			{"extra_success", []string{"--success", "--extra-attempts", "1"}},
		} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				path, doc := reopenUsageFixture(t, source)
				args := []string{"record", "A", "--tasks", path}
				if tc.name == "extra_before_tasks" {
					args = []string{"record", "A"}
				}
				args = append(args, tc.flags...)
				if tc.name == "extra_before_tasks" {
					args = append(args, "--tasks", path)
				}
				assertReopenUsage(t, source, path, doc, args)
			})
		}
	}
	spec := fixture(t, "SPEC.md", "- **Status:** APPROVED\n- **ID:** SPEC-001\n")
	for _, command := range []string{"start", "status", "next", "validate"} {
		t.Run("outside_record/"+command, func(t *testing.T) {
			for _, source := range []string{"pending", "blocked", "malformed", "missing"} {
				path, doc := reopenUsageFixture(t, source)
				base := []string{command}
				if command == "start" {
					base = append(base, "A")
				}
				base = append(base, "--tasks", path, "--spec", spec)
				for _, flags := range [][]string{
					{"--reopen", "--extra-attempts", "1", "--reason", "reason"},
					{"--reopen", "--reason", "reason"},
					{"--extra-attempts", "1"},
				} {
					assertReopenUsage(t, source, path, doc, append(append([]string{}, base...), flags...))
				}
			}
		})
	}
}

func TestTaskMaxAttemptsCLI(t *testing.T) {
	spec := fixture(t, "SPEC.md", "- **Status:** APPROVED\n- **ID:** SPEC-001\n")
	for _, tc := range []struct {
		name  string
		value string
	}{
		{"zero", "0"},
		{"negative", "-1"},
		{"text", `"x"`},
		{"null", "null"},
	} {
		t.Run("validate/"+tc.name, func(t *testing.T) {
			initial := strings.Replace(task("A", "pending"), `"tier":`, `"max_attempts":`+tc.value+`,"tier":`, 1)
			path := fixture(t, "tasks.json", strings.Replace(document(initial), `"spec_id":`, `"max_attempts":5,"spec_id":`, 1))
			raw := run(t, 1, "validate", "--tasks", path, "--spec", spec)
			var e struct{ Errors []plan.Error }
			if err := json.Unmarshal(raw, &e); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, item := range e.Errors {
				if item.Code != "INVALID_MAX_ATTEMPTS" {
					continue
				}
				if item.TaskID != "A" {
					t.Fatalf("unexpected task id: %+v", item)
				}
				found = true
			}
			if !found {
				t.Fatalf("missing INVALID_MAX_ATTEMPTS: %s", raw)
			}
		})
	}

	t.Run("fail_and_reopen", func(t *testing.T) {
		other := task("B", "pending")
		initial := strings.Replace(task("A", "pending"), `"tier":`, `"max_attempts":2,"tier":`, 1)
		path := fixture(t, "tasks.json", strings.Replace(document(initial, other), `"spec_id":`, `"max_attempts":3,"spec_id":`, 1))
		run(t, 0, "start", "A", "--tasks", path)
		out := run(t, 0, "record", "A", "--fail", "--reason", "boom", "--tasks", path)
		if bytes.HasSuffix(dataOf[json.RawMessage](t, out), []byte(`,"escalate":true}`)) {
			t.Fatalf("premature escalation: %s", out)
		}
		p := readPlan(t, path)
		first, err := p.Tasks[0].JSON()
		if err != nil {
			t.Fatal(err)
		}
		if p.Tasks[0].Status() != "pending" || p.Tasks[0].Attempts() != 1 {
			t.Fatalf("unexpected task: %s", first)
		}
		run(t, 0, "start", "A", "--tasks", path)
		out = run(t, 0, "record", "A", "--fail", "--reason", "boom", "--tasks", path)
		if !bytes.HasSuffix(dataOf[json.RawMessage](t, out), []byte(`,"escalate":true}`)) {
			t.Fatalf("expected escalation: %s", out)
		}
		p = readPlan(t, path)
		raw, err := p.Tasks[0].JSON()
		if err != nil {
			t.Fatal(err)
		}
		if p.Tasks[0].Status() != "blocked" || p.Tasks[0].Attempts() != 2 || p.Tasks[0].MaxAttempts(p) != 2 {
			t.Fatalf("unexpected blocked task: %s", raw)
		}
		if p.MaxAttempts() != 3 {
			t.Fatalf("global max_attempts changed: %d", p.MaxAttempts())
		}
		second, err := p.Tasks[1].JSON()
		if err != nil || string(second) != other {
			t.Fatalf("unrelated task changed: %s, %v", second, err)
		}
		run(t, 0, "record", "A", "--reopen", "--reason", "resolved upstream", "--tasks", path)
		p = readPlan(t, path)
		history := reopenEntries(t, p.Tasks[0])
		if len(history) != 1 || p.Tasks[0].MaxAttempts(p) != 3 || p.Tasks[0].Attempts() != 2 || p.Tasks[0].Status() != "pending" {
			t.Fatalf("unexpected reopened task: %+v", history)
		}
		blocked := false
		for i := 0; i < 5 && !blocked; i++ {
			run(t, 0, "start", "A", "--tasks", path)
			out = run(t, 0, "record", "A", "--fail", "--reason", "boom again", "--tasks", path)
			blocked = bytes.HasSuffix(dataOf[json.RawMessage](t, out), []byte(`,"escalate":true}`))
		}
		if !blocked {
			t.Fatal("task never reached the new limit")
		}
		p = readPlan(t, path)
		raw, err = p.Tasks[0].JSON()
		if err != nil {
			t.Fatal(err)
		}
		if p.Tasks[0].Status() != "blocked" || p.Tasks[0].Attempts() != 3 || p.Tasks[0].MaxAttempts(p) != 3 {
			t.Fatalf("unexpected re-blocked task: %s", raw)
		}
		if !reflect.DeepEqual(reopenEntries(t, p.Tasks[0]), history) {
			t.Fatalf("reopen_history lost: %+v", reopenEntries(t, p.Tasks[0]))
		}
		if p.MaxAttempts() != 3 {
			t.Fatalf("global max_attempts changed: %d", p.MaxAttempts())
		}
		second, err = p.Tasks[1].JSON()
		if err != nil || string(second) != other {
			t.Fatalf("unrelated task changed: %s, %v", second, err)
		}
	})
}

func TestRecordReopenDAG(t *testing.T) {
	path := fixture(t, "tasks.json", document(task("A", "pending"), task("B", "pending", "A"), task("C", "pending", "B")))
	run(t, 0, "record", "A", "--block", "--reason", "upstream outage", "--tasks", path)
	before := dataOf[statusData](t, run(t, 0, "status", "--tasks", path))
	if !reflect.DeepEqual(before.BlockedTasks, []string{"A"}) || !reflect.DeepEqual(before.StalledTasks, []stalledTask{{"B", "A"}, {"C", "A"}}) {
		t.Fatalf("unexpected status before reopen: %+v", before)
	}
	if ready := dataOf[nextData](t, run(t, 0, "next", "--tasks", path)); len(ready.Ready) != 0 || !reflect.DeepEqual(ready.BlockedTasks, []string{"A"}) {
		t.Fatalf("unexpected next before reopen: %+v", ready)
	}
	run(t, 0, "record", "A", "--reopen", "--reason", "resolved", "--tasks", path)
	after := dataOf[statusData](t, run(t, 0, "status", "--tasks", path))
	if len(after.BlockedTasks) != 0 || len(after.StalledTasks) != 0 || after.Counts.Blocked != 0 || after.Counts.Pending != 3 {
		t.Fatalf("unexpected status after reopen: %+v", after)
	}
	ready := dataOf[nextData](t, run(t, 0, "next", "--tasks", path))
	if len(ready.Ready) != 1 {
		t.Fatalf("unexpected ready set: %+v", ready)
	}
	var only struct{ ID string }
	if err := json.Unmarshal(ready.Ready[0], &only); err != nil || only.ID != "A" {
		t.Fatalf("unexpected ready task: %s", ready.Ready[0])
	}
	run(t, 0, "start", "A", "--tasks", path)
	assertCode(t, run(t, 1, "start", "B", "--tasks", path), "UNMET_DEPENDENCIES")
}
