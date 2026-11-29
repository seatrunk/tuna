package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/seatrunk/tuna/internal/plan"
)

func task(id, status string, deps ...string) string {
	if deps == nil {
		deps = []string{}
	}
	raw, _ := json.Marshal(deps)
	return fmt.Sprintf(`{"id":%q,"depends_on":%s,"files_scope":[%q],"verification":"go test","status":%q,"tier":"medium","extra":{"html":"<>&","number":1e3,"nested":[true,null]}}`, id, raw, id, status)
}

func document(tasks ...string) string {
	return `{"spec_id":"SPEC-001","tasks":[` + strings.Join(tasks, ",") + `]}`
}

func fixture(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func run(t *testing.T, want int, args ...string) []byte {
	t.Helper()
	var out, errout bytes.Buffer
	code := Run(args, &out, &errout)
	if code != want {
		t.Fatalf("%v: exit %d, want %d; stdout=%s stderr=%s", args, code, want, out.Bytes(), errout.Bytes())
	}
	if want == 2 {
		if out.Len() != 0 || errout.Len() == 0 {
			t.Fatalf("invalid usage output: %q %q", out.String(), errout.String())
		}
	} else {
		if errout.Len() != 0 || !json.Valid(out.Bytes()) || !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
			t.Fatalf("invalid result: %q %q", out.String(), errout.String())
		}
		var e struct {
			OK     bool
			Data   json.RawMessage
			Errors []plan.Error
		}
		if err := json.Unmarshal(out.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		if e.OK != (want == 0) || e.Errors == nil || (want == 0 && len(e.Errors) != 0) || (want == 1 && (string(e.Data) != "null" || len(e.Errors) == 0)) {
			t.Fatalf("invalid envelope: %s", out.Bytes())
		}
	}
	return out.Bytes()
}

func dataOf[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var e struct{ Data T }
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	return e.Data
}

func TestStalled(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tasks []string
		want  []stalledTask
	}{
		{"chain", []string{task("A", "blocked"), task("B", "pending", "A"), task("C", "pending", "B")}, []stalledTask{{"B", "A"}, {"C", "A"}}},
		{"multiple", []string{task("A", "blocked"), task("X", "blocked"), task("D", "pending", "X", "A")}, []stalledTask{{"D", "A"}, {"D", "X"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := document(tc.tasks...)
			path := fixture(t, "tasks.json", original)
			data := dataOf[statusData](t, run(t, 0, "status", "--tasks", path))
			if !reflect.DeepEqual(data.StalledTasks, tc.want) {
				t.Fatalf("%+v", data.StalledTasks)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != original {
				t.Fatalf("file changed: %s, %v", after, err)
			}
		})
	}
}

func TestPathsAndUsage(t *testing.T) {
	tasks := fixture(t, "tasks.json", document())
	spec := fixture(t, "SPEC.md", "- **Status:** APPROVED\n- **ID:** SPEC-001\n")
	missing := filepath.Join(t.TempDir(), "missing")
	malformed := fixture(t, "bad.json", "{")
	long := fixture(t, "SPEC.md", strings.Repeat("a", 100000))
	for _, args := range [][]string{
		{}, {"unknown"}, {"start"}, {"record"}, {"--tasks", tasks, "status"},
		{"next"}, {"status"}, {"validate", "--spec", spec}, {"validate", "--tasks", tasks},
		{"next", "--tasks", tasks, "--unknown", "x"}, {"next", "--tasks"}, {"next", "--tasks", "--slug", "ok"},
		{"next", "--tasks=" + tasks, "--slug=Invalid"}, {"next", "--tasks=" + tasks, "--slug="},
		{"next", "--tasks=" + tasks, "--slug=../bad"}, {"next", "--tasks=" + tasks, "extra"},
		{"next", "extra", "--tasks=" + tasks}, {"next", "--tasks=" + missing},
		{"status", "--tasks=" + malformed}, {"status", "--tasks=" + t.TempDir()},
		{"validate", "--tasks=" + tasks, "--spec=" + missing},
		{"validate", "--tasks=" + tasks, "--spec=" + t.TempDir()},
		{"validate", "--tasks=" + tasks, "--spec=" + long},
		{"status", "--tasks="},
	} {
		run(t, 2, args...)
	}
	for _, cmd := range []string{"next", "status"} {
		run(t, 0, cmd, "--tasks", tasks)
		run(t, 0, cmd, "--tasks="+tasks, "--spec="+missing)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".agent-ops", "demo-1"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{"SPEC.md": spec, "tasks.json": tasks} {
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".agent-ops", "demo-1", name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	for _, cmd := range []string{"validate", "next", "status"} {
		run(t, 0, cmd, "--slug", "demo-1")
	}
	run(t, 0, "validate", "--spec", spec, "--slug", "absent", "--tasks="+tasks)
	run(t, 2, "validate", "--slug", "demo-1", "--spec="+missing)
	run(t, 2, "status", "--slug", "demo-1", "--tasks="+missing)
	o, err := parseOptions([]string{"--slug=demo-1", "A", "--tasks=" + tasks})
	if err != nil || !reflect.DeepEqual(o.positionals, []string{"A"}) || o.tasks != tasks {
		t.Fatalf("%+v %v", o, err)
	}
}

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name, header, doc string
		codes             []string
	}{
		{"approved", "APPROVED", document(), nil},
		{"draft", "DRAFT", document(), []string{plan.CodeSpecNotApproved}},
		{"mismatch", "APPROVED", strings.Replace(document(), "SPEC-001", "OTHER", 1), []string{plan.CodeSpecIDMismatch}},
		{"mixed", "DRAFT", `{"spec_id":"OTHER","tasks":[{"id":"A"}]}`, []string{plan.CodeSpecNotApproved, plan.CodeSpecIDMismatch, plan.CodeInvalidStatus, plan.CodeInvalidTier, plan.CodeMissingField, plan.CodeInvalidVerification}},
		{"absent", "APPROVED", `{"tasks":[]}`, []string{plan.CodeMissingField}},
		{"nonstring", "APPROVED", `{"spec_id":4,"tasks":[]}`, []string{plan.CodeMissingField}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := fixture(t, "tasks.json", tc.doc)
			spec := fixture(t, "SPEC.md", "- **Status:** "+tc.header+"\n- **ID:** SPEC-001\n")
			code := 0
			if len(tc.codes) > 0 {
				code = 1
			}
			raw := run(t, code, "validate", "--tasks", path, "--spec", spec)
			var e struct{ Errors []plan.Error }
			if err := json.Unmarshal(raw, &e); err != nil {
				t.Fatal(err)
			}
			var codes []string
			for _, e := range e.Errors {
				codes = append(codes, e.Code)
				if strings.HasPrefix(e.Code, "SPEC_") && e.TaskID != "" {
					t.Fatal(e)
				}
			}
			if !reflect.DeepEqual(codes, tc.codes) {
				t.Fatalf("%v != %v", codes, tc.codes)
			}
			if code == 0 && string(raw) != `{"ok":true,"command":"validate","data":{"spec_id":"SPEC-001","max_attempts":3,"task_count":0},"errors":[]}`+"\n" {
				t.Fatalf("%s", raw)
			}
		})
	}
}

func TestNext(t *testing.T) {
	for _, active := range []string{"running", "in_review"} {
		t.Run(active+"_disjoint", func(t *testing.T) {
			pending := task("A", "pending")
			busy := task("B", active)
			done := strings.Replace(task("C", "done"), `"files_scope":["C"]`, `"files_scope":["A"]`, 1)
			blocked := strings.Replace(task("D", "blocked", "A"), `"files_scope":["D"]`, `"files_scope":["A"]`, 1)
			path := fixture(t, "tasks.json", document(pending, busy, done, blocked))
			d := dataOf[nextData](t, run(t, 0, "next", "--tasks", path))
			if len(d.Ready) != 1 || string(d.Ready[0]) != pending || !reflect.DeepEqual(d.BlockedTasks, []string{"D"}) {
				t.Fatalf("disjoint active and colliding inactive tasks must leave A ready: %+v", d)
			}
		})
	}

	for _, active := range []string{"running", "in_review"} {
		pending := task("A", "pending")
		busy := strings.Replace(task("B", active, "A"), `"files_scope":["B"]`, `"files_scope":["A"]`, 1)
		path := fixture(t, "tasks.json", document(pending, busy))
		d := dataOf[nextData](t, run(t, 0, "next", "--tasks", path))
		if len(d.Ready) != 0 {
			t.Fatalf("collision: %s", d.Ready)
		}
	}
	path := fixture(t, "tasks.json", document(task("A", "done"), task("B", "pending", "A"), task("C", "pending", "B"), task("D", "blocked"), task("E", "pending")))
	d := dataOf[nextData](t, run(t, 0, "next", "--tasks", path))
	if len(d.Ready) != 2 || !reflect.DeepEqual(d.BlockedTasks, []string{"D"}) {
		t.Fatalf("%+v", d)
	}
	readyFixtures := []string{task("B", "pending", "A"), task("E", "pending")}
	p, err := plan.Parse([]byte(document(readyFixtures...)))
	if err != nil {
		t.Fatal(err)
	}
	for i, task := range p.Tasks {
		expected, err := task.JSON()
		if err != nil || !bytes.Equal(expected, d.Ready[i]) || string(d.Ready[i]) != readyFixtures[i] {
			t.Fatalf("task changed: %s", d.Ready[i])
		}
	}
	for _, cmd := range []string{"next", "status"} {
		run(t, 1, cmd, "--tasks", fixture(t, "tasks.json", `{"tasks":[]}`))
	}
	empty := dataOf[nextData](t, run(t, 0, "next", "--tasks", fixture(t, "tasks.json", document())))
	if empty.Ready == nil || empty.BlockedTasks == nil {
		t.Fatal(empty)
	}
}

func TestStatusAndDeterminism(t *testing.T) {
	for _, tc := range []struct {
		tasks    []string
		want     counts
		complete bool
	}{
		{nil, counts{}, false},
		{[]string{task("A", "done")}, counts{Total: 1, Done: 1}, true},
		{[]string{task("A", "pending"), task("B", "running"), task("C", "in_review"), task("D", "done"), task("E", "blocked")}, counts{Total: 5, Pending: 1, Running: 1, InReview: 1, Done: 1, Blocked: 1}, false},
	} {
		doc := strings.Replace(document(tc.tasks...), `"spec_id"`, `"max_attempts":7,"spec_id"`, 1)
		path := fixture(t, "tasks.json", doc)
		raw := run(t, 0, "status", "--tasks", path)
		if !bytes.Equal(raw, run(t, 0, "status", "--tasks", path)) {
			t.Fatal("nondeterministic")
		}
		d := dataOf[statusData](t, raw)
		if d.SpecID != "SPEC-001" || d.MaxAttempts != 7 || d.Complete != tc.complete || d.Counts != tc.want || d.Tasks == nil || d.StalledTasks == nil || d.BlockedTasks == nil {
			t.Fatalf("%+v", d)
		}
		p, err := plan.Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		for i, task := range p.Tasks {
			expected, err := task.JSON()
			if err != nil || !bytes.Equal(expected, d.Tasks[i]) || string(d.Tasks[i]) != tc.tasks[i] {
				t.Fatalf("task changed: %s", d.Tasks[i])
			}
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != doc {
			t.Fatal("file changed")
		}
	}
	path := fixture(t, "tasks.json", document(task("A", "pending")))
	spec := fixture(t, "SPEC.md", "- **Status:** APPROVED\n- **ID:** SPEC-001\n")
	for _, cmd := range []string{"validate", "next", "status"} {
		args := []string{cmd, "--tasks", path, "--spec", spec}
		if !bytes.Equal(run(t, 0, args...), run(t, 0, args...)) {
			t.Fatal("nondeterministic", cmd)
		}
	}
}
