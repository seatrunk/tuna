package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/seatrunk/tuna/internal/lock"
	"github.com/seatrunk/tuna/internal/plan"
)

func assertCode(t *testing.T, raw []byte, code string) {
	t.Helper()
	var e struct{ Errors []plan.Error }
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	for _, e := range e.Errors {
		if e.Code == code {
			return
		}
	}
	t.Fatalf("missing %s: %s", code, raw)
}

func TestErrorCodes(t *testing.T) {
	base := task("A", "pending")
	replace := func(old, new string) string { return document(strings.Replace(base, old, new, 1)) }
	for _, tc := range []struct{ code, doc, command, header string }{
		{"SPEC_NOT_APPROVED", document(base), "validate", "DRAFT"},
		{"SPEC_ID_MISMATCH", strings.Replace(document(base), "SPEC-001", "OTHER", 1), "validate", "APPROVED"},
		{"MISSING_FIELD", "{}", "next", ""},
		{"DUPLICATE_TASK_ID", document(base, base), "next", ""},
		{"UNKNOWN_DEPENDENCY", document(task("A", "pending", "absent")), "next", ""},
		{"INVALID_STATUS", replace(`"pending"`, `"bad"`), "next", ""},
		{"INVALID_ATTEMPTS", replace(`"tier"`, `"attempts":-1,"tier"`), "next", ""},
		{"INVALID_MAX_ATTEMPTS", `{"max_attempts":0,"spec_id":"SPEC-001","tasks":[]}`, "next", ""},
		{"INVALID_TIER", replace(`"medium"`, `"bad"`), "next", ""},
		{"CYCLE_DETECTED", document(task("A", "pending", "A")), "next", ""},
		{"EMPTY_FILES_SCOPE", replace(`"files_scope":["A"]`, `"files_scope":[]`), "next", ""},
		{"INVALID_PATH", replace(`"files_scope":["A"]`, `"files_scope":["../A"]`), "next", ""},
		{"SCOPE_COLLISION", document(base, strings.Replace(task("B", "running"), `"files_scope":["B"]`, `"files_scope":["A"]`, 1)), "start", ""},
		{"INVALID_VERIFICATION", replace("go test", "echo"), "next", ""},
		{"TASK_NOT_FOUND", document(), "start", ""},
		{"INVALID_TRANSITION", document(task("A", "done")), "start", ""},
		{"UNMET_DEPENDENCIES", document(task("A", "pending", "B"), task("B", "pending")), "start", ""},
		{"LOCK_TIMEOUT", document(base), "start", ""},
	} {
		t.Run(tc.code, func(t *testing.T) {
			path := fixture(t, "tasks.json", tc.doc)
			args := []string{tc.command, "--tasks", path}
			if tc.command == "start" {
				args = append(args, "A")
			}
			if tc.command == "validate" {
				args = append(args, "--spec", fixture(t, "SPEC.md", "- **Status:** "+tc.header+"\n- **ID:** SPEC-001\n"))
			}
			if tc.code == "LOCK_TIMEOUT" {
				guard, err := lock.Acquire(filepath.Join(filepath.Dir(path), "tasks.lock"))
				if err != nil {
					t.Fatal(err)
				}
				defer guard.Close()
			}
			assertCode(t, run(t, 1, args...), tc.code)
			after, err := os.ReadFile(path)
			if err != nil || string(after) != tc.doc {
				t.Fatalf("error changed tasks: %s %v", after, err)
			}
		})
	}
}

func TestEnvelope(t *testing.T) {
	for _, command := range []string{"validate", "next", "status", "start", "record"} {
		for _, want := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/%d", command, want), func(t *testing.T) {
				doc := document(task("A", "running"))
				if command == "start" {
					doc = document(task("A", "pending"))
				}
				if want == 1 {
					doc = "{}"
				}
				args := []string{command, "--tasks", fixture(t, "tasks.json", doc)}
				if command == "validate" {
					args = append(args, "--spec", fixture(t, "SPEC.md", "- **Status:** APPROVED\n- **ID:** SPEC-001\n"))
				}
				if command == "start" || command == "record" {
					args = append(args, "A")
				}
				if command == "record" {
					args = append(args, "--success")
				}
				raw := run(t, want, args...)
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(raw, &fields); err != nil {
					t.Fatal(err)
				}
				if len(fields) != 4 || string(fields["command"]) != fmt.Sprintf("%q", command) {
					t.Fatalf("%s", raw)
				}
				for _, key := range []string{"ok", "command", "data", "errors"} {
					if _, ok := fields[key]; !ok {
						t.Fatal(key)
					}
				}
			})
		}
		for _, path := range []string{filepath.Join(t.TempDir(), "absent"), fixture(t, "bad.json", "{")} {
			args := []string{command, "--tasks", path}
			if command == "validate" {
				args = append(args, "--spec", path)
			}
			if command == "start" || command == "record" {
				args = append(args, "A")
			}
			if command == "record" {
				args = append(args, "--success")
			}
			run(t, 2, args...)
		}
	}
	run(t, 2, "record", "A", "--tasks", fixture(t, "tasks.json", document()), "--review", "--fail")
}

func TestNoLockWithoutTasks(t *testing.T) {
	for _, command := range []string{"start", "record"} {
		for _, directory := range []bool{false, true} {
			dir := t.TempDir()
			path := filepath.Join(dir, "tasks.json")
			if directory {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{command, "A", "--tasks", path}
			if command == "record" {
				args = append(args, "--success")
			}
			run(t, 2, args...)
			if _, err := os.Stat(filepath.Join(dir, "tasks.lock")); !os.IsNotExist(err) {
				t.Fatalf("lock exists: %v", err)
			}
		}
	}
}

func TestConcurrentStart(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tuna")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "../../cmd/tuna")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	path := fixture(t, "tasks.json", document(task("A", "pending")))
	type result struct {
		raw    []byte
		stderr string
		err    error
	}
	results := make([]result, 20)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := exec.Command(bin, "start", "A", "--tasks", path)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			<-start
			results[i].raw, results[i].err = cmd.Output()
			results[i].stderr = stderr.String()
		}(i)
	}
	close(start)
	wg.Wait()
	wins := 0
	for _, r := range results {
		if r.stderr != "" {
			t.Fatal(r.stderr)
		}
		if r.err == nil {
			wins++
			continue
		}
		e, ok := r.err.(*exec.ExitError)
		if !ok || e.ExitCode() != 1 {
			t.Fatalf("%v: %s", r.err, r.raw)
		}
		var envelope struct{ Errors []plan.Error }
		if err := json.Unmarshal(r.raw, &envelope); err != nil {
			t.Fatal(err)
		}
		if len(envelope.Errors) != 1 || (envelope.Errors[0].Code != "INVALID_TRANSITION" && envelope.Errors[0].Code != "LOCK_TIMEOUT") {
			t.Fatalf("%s", r.raw)
		}
	}
	if wins != 1 {
		t.Fatalf("%d winners", wins)
	}
	p := readPlan(t, path)
	if len(p.Tasks) != 1 || p.Tasks[0].Status() != "running" {
		t.Fatal("invalid final task")
	}
}

func readPlan(t *testing.T, path string) *plan.Plan {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRoundTripExtras(t *testing.T) {
	raw := strings.Replace(document(strings.Replace(task("A", "pending"), `"extra":`, `"number":12345678901234567890,"extra":`, 1)), `"spec_id":`, `"number":12345678901234567890,"nested":{"a":[true,{"b":"<>&"}]},"spec_id":`, 1)
	p, err := plan.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := plan.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	path := fixture(t, "tasks.json", string(canonical))
	before := readPlan(t, path)
	for _, args := range [][]string{{"start", "A"}, {"record", "A", "--review"}} {
		run(t, 0, append(args, "--tasks", path)...)
		after := readPlan(t, path)
		for key, value := range before.Extras() {
			if !bytes.Equal(value, after.Extras()[key]) {
				t.Fatalf("root extra %s changed", key)
			}
		}
		for key, value := range before.Tasks[0].Extras() {
			if !bytes.Equal(value, after.Tasks[0].Extras()[key]) {
				t.Fatalf("task extra %s changed", key)
			}
		}
	}
}

func TestWriteTransitions(t *testing.T) {
	for _, status := range []string{"pending", "running", "in_review", "done", "blocked"} {
		for _, flag := range []string{"--review", "--success", "--fail"} {
			t.Run(status+"/"+flag, func(t *testing.T) {
				path := fixture(t, "tasks.json", document(task("A", status)))
				want, next := 1, status
				if flag == "--review" && (status == "running" || status == "in_review") {
					want, next = 0, "in_review"
				}
				if flag == "--success" && (status == "running" || status == "in_review" || status == "done") {
					want, next = 0, "done"
				}
				if flag == "--fail" && (status == "running" || status == "in_review") {
					want, next = 0, "pending"
				}
				before, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if !os.SameFile(before, before) {
					t.Fatal("could not load original file identity")
				}
				original, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				out := run(t, want, "record", "A", flag, "--tasks", path, "--spec", "does-not-exist")
				after, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if readPlan(t, path).Tasks[0].Status() != next {
					t.Fatal(string(out))
				}
				if status == next {
					raw, err := os.ReadFile(path)
					if err != nil || !bytes.Equal(raw, original) || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
						t.Fatal("unchanged transition rewrote file")
					}
				} else if os.SameFile(before, after) {
					t.Fatal("write did not replace file atomically")
				}
				leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".tuna-*"))
				if err != nil || len(leftovers) != 0 {
					t.Fatalf("temporary files: %v %v", leftovers, err)
				}
			})
		}
	}
	path := fixture(t, "tasks.json", document(task("A", "pending")))
	before := time.Now().UTC().Truncate(time.Second)
	raw := run(t, 0, "start", "A", "--tasks", path, "--spec", "absent")
	data := dataOf[map[string]json.RawMessage](t, raw)
	var stamp string
	if err := json.Unmarshal(data["started_at"], &stamp); err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339, stamp)
	if err != nil || now.Before(before) || now.After(time.Now()) || !strings.HasSuffix(stamp, "Z") || strings.Contains(stamp, ".") {
		t.Fatalf("timestamp %s %v", stamp, err)
	}
	assertCode(t, run(t, 1, "start", "A", "--tasks", path), "INVALID_TRANSITION")
	assertCode(t, run(t, 1, "record", "absent", "--success", "--tasks", path), "TASK_NOT_FOUND")
}

func TestRecordReasonAndEscalate(t *testing.T) {
	for _, reason := range [][]string{nil, {"--reason", ""}, {"--reason", "failed"}} {
		for _, attempts := range []int{0, 2} {
			doc := document(strings.Replace(task("A", "running"), `"tier":`, fmt.Sprintf(`"escalate":"original","last_error":"old","attempts":%d,"started_at":"2020-01-01T00:00:00Z","tier":`, attempts), 1))
			path := fixture(t, "tasks.json", doc)
			args := append([]string{"record", "A", "--fail", "--tasks", path}, reason...)
			out := run(t, 0, args...)
			data := dataOf[json.RawMessage](t, out)
			if !bytes.HasSuffix(data, []byte(fmt.Sprintf(`,"escalate":%t}`, attempts == 2))) || bytes.Count(data, []byte(`"escalate":`)) != 1 {
				t.Fatalf("%s", data)
			}
			p := readPlan(t, path)
			task := p.Tasks[0]
			want := "old"
			if reason != nil {
				want = reason[1]
			}
			if task.LastError() != want || task.Attempts() != attempts+1 || task.Tier() != "high" || task.Field("started_at").Present {
				t.Fatal("incorrect failure mutation")
			}
			if attempts == 2 {
				blocked := "max_attempts reached"
				if reason != nil {
					blocked = reason[1]
				}
				if task.Status() != "blocked" || task.BlockedReason() != blocked {
					t.Fatal("incorrect block")
				}
			}
			if string(task.Extras()["escalate"]) != `"original"` {
				t.Fatal("extra overwritten on disk")
			}
		}
	}
}

func TestWriteUsage(t *testing.T) {
	path := fixture(t, "tasks.json", document(task("A", "pending")))
	for _, args := range [][]string{
		{"start"}, {"record", "--success"}, {"start", "A", "B"}, {"record", "A"},
		{"record", "A", "--review", "--success"}, {"record", "A", "--fail", "--success"},
		{"record", "A", "--review", "--fail"}, {"record", "A", "--review", "--fail", "--success"},
		{"record", "A", "--success=false"}, {"start", "A", "--fail"}, {"status", "--reason", "x"},
	} {
		run(t, 2, append(args, "--tasks", path)...)
	}
	path = fixture(t, "tasks.json", `{"tasks":[{"id":"A","status":"pending"}]}`)
	run(t, 0, "start", "A", "--tasks", path)
	run(t, 0, "record", "A", "--success", "--tasks", path)
}
