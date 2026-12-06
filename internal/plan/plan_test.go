package plan

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func mustParse(t *testing.T, input string) *Plan {
	t.Helper()
	p, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func mustMarshal(t *testing.T, p *Plan) []byte {
	t.Helper()
	data, err := Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func compact(t *testing.T, raw []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func equalExtras(t *testing.T, before, after map[string]json.RawMessage) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("extra count: %d != %d", len(before), len(after))
	}
	for name, raw := range before {
		if !bytes.Equal(compact(t, raw), compact(t, after[name])) {
			t.Fatalf("extra %q changed: %s != %s", name, raw, after[name])
		}
	}
}
func TestRoundTripExtras(t *testing.T) {
	p := mustParse(t, `{
 "z_root": { "b": [1e+09, {"text":"\u0061<>&", "a":true}], "a": null },
 "huge":12345678901234567890,
 "spec_id":"SPEC-001",
 "tasks":[
 {"id":"T1","files_scope":["a"],"verification":"go test ./...","status":"pending","tier":"low","thread":"abc","branch":"t1","pr":12345678901234567890,"sha":"deadbeef","covers":["R1"],"title":"one","extra":{"z": 2.00,"a": [null,false]}},
 {"id":"T2","depends_on":null,"files_scope":["b"],"verification":"check","status":"pending","attempts":0,"tier":"high","unknown":[1, {"x": 12345678901234567890}]}
 ]}`)
	originalRoot := p.Extras()
	originalTasks := []map[string]json.RawMessage{p.Tasks[0].Extras(), p.Tasks[1].Extras()}
	p.Tasks[0].SetStatus("running")
	p.Tasks[0].SetAttempts(1)
	p.Tasks[0].SetStartedAt(time.Date(2026, 11, 29, 12, 34, 56, 0, time.FixedZone("local", -3*3600)))
	data := mustMarshal(t, p)
	if !bytes.Contains(data, []byte("12345678901234567890")) {
		t.Fatal("large number changed")
	}
	after := mustParse(t, string(data))
	equalExtras(t, originalRoot, after.Extras())
	for i, task := range after.Tasks {
		equalExtras(t, originalTasks[i], task.Extras())
	}
	if after.Tasks[0].Status() != "running" || after.Tasks[0].Attempts() != 1 || after.Tasks[0].StartedAt() != "2026-11-29T15:34:56Z" {
		t.Fatal("mutations not persisted")
	}
	if !bytes.Equal(data, mustMarshal(t, after)) {
		t.Fatal("second round trip changed formatting")
	}
	single, err := MarshalTask(after.Tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(single, &fields); err != nil {
		t.Fatal(err)
	}
	for name, raw := range originalTasks[0] {
		if !bytes.Equal(compact(t, raw), compact(t, fields[name])) {
			t.Fatalf("single task lost %s", name)
		}
	}
}
func TestExactFormatting(t *testing.T) {
	p := mustParse(t, `{"z":false,"max_attempts":5,"tasks":[{"z":9,"blocked_reason":"waiting","last_error":"oops","started_at":"2026-11-29T00:00:00Z","tier":"medium","attempts":2,"status":"blocked","verification":"check","files_scope":["x"],"depends_on":["T0"],"id":"T1","a":1}],"spec_id":"S","a":true}`)
	want := `{
  "spec_id": "S",
  "tasks": [
    {
      "id": "T1",
      "depends_on": [
        "T0"
      ],
      "files_scope": [
        "x"
      ],
      "verification": "check",
      "status": "blocked",
      "attempts": 2,
      "tier": "medium",
      "started_at": "2026-11-29T00:00:00Z",
      "last_error": "oops",
      "blocked_reason": "waiting",
      "a": 1,
      "z": 9
    }
  ],
  "max_attempts": 5,
  "a": true,
  "z": false
}
`
	if got := string(mustMarshal(t, p)); got != want {
		t.Fatalf("got:\n%swant:\n%s", got, want)
	}
}
func TestOmittedAndNullFields(t *testing.T) {
	p := mustParse(t, `{"spec_id":"S","tasks":[{"id":"a"},{"id":"b","depends_on":null}]}`)
	if p.MaxAttempts() != 3 || p.Field("max_attempts").Present {
		t.Fatal("max_attempts default")
	}
	for _, task := range p.Tasks {
		if task.Attempts() != 0 || task.Field("attempts").Present || len(task.DependsOn()) != 0 {
			t.Fatal("task defaults")
		}
	}
	after := mustParse(t, string(mustMarshal(t, p)))
	if after.Tasks[0].Field("depends_on").Present || string(after.Tasks[1].Field("depends_on").Raw) != "null" {
		t.Fatal("presence changed")
	}
	if after.Tasks[0].Field("attempts").Present {
		t.Fatal("attempts appeared")
	}
	after.Tasks[0].SetAttempts(0)
	after.Tasks[0].SetDependsOn(nil)
	after.Tasks[0].SetTier("high")
	after.Tasks[0].SetLastError("error")
	after.Tasks[0].SetBlockedReason("reason")
	after.Tasks[0].SetStartedAt(time.Now())
	after.Tasks[0].RemoveStartedAt()
	result := mustParse(t, string(mustMarshal(t, after)))
	task := result.Tasks[0]
	if !task.Field("attempts").Present || !task.Field("attempts").Valid || string(task.Field("depends_on").Raw) != "[]" || task.Field("started_at").Present || task.Tier() != "high" || task.LastError() != "error" || task.BlockedReason() != "reason" {
		t.Fatal("setters failed")
	}
}
func TestTolerantFields(t *testing.T) {
	cases := []struct {
		name, raw string
		root      bool
	}{
		{"spec_id", `null`, true}, {"spec_id", `3`, true}, {"tasks", `3`, true}, {"tasks", `null`, true},
		{"max_attempts", `0`, true}, {"max_attempts", `-1`, true}, {"max_attempts", `"x"`, true}, {"max_attempts", `null`, true},
		{"id", `false`, false}, {"depends_on", `3`, false}, {"depends_on", `[null]`, false}, {"depends_on", `["a",3]`, false},
		{"files_scope", `[]`, false}, {"files_scope", `null`, false}, {"files_scope", `[null]`, false},
		{"verification", `{}`, false}, {"status", `"other"`, false}, {"status", `null`, false},
		{"attempts", `"x"`, false}, {"attempts", `-1`, false}, {"attempts", `1.5`, false}, {"attempts", `null`, false}, {"attempts", `12345678901234567890`, false},
		{"tier", `"other"`, false}, {"tier", `3`, false}, {"started_at", `"bad"`, false}, {"started_at", `"2026-11-29T01:00:00+01:00"`, false},
		{"last_error", `[]`, false}, {"blocked_reason", `null`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name+tc.raw, func(t *testing.T) {
			input := `{"` + tc.name + `":` + tc.raw + `}`
			if !tc.root {
				input = `{"tasks":[` + input + `]}`
			}
			p := mustParse(t, input)
			field := p.Field(tc.name)
			if !tc.root {
				field = p.Tasks[0].Field(tc.name)
			}
			if !field.Present || field.Valid || string(field.Raw) != tc.raw {
				t.Fatalf("wrong field: %+v", field)
			}
			if !bytes.Equal(compact(t, []byte(input)), compact(t, mustMarshal(t, p))) {
				t.Fatal("invalid input changed")
			}
		})
	}
	p := mustParse(t, `{"tasks":[{},null,3,[],"task"]}`)
	if p.Tasks[0].Field("tier").Present || p.Tasks[0].Field("tier").Valid {
		t.Fatal("missing tier")
	}
	if len(p.Tasks) != 5 || p.Tasks[1].IsObject() {
		t.Fatal("invalid task entries not preserved")
	}
	if string(compact(t, mustMarshal(t, p))) != `{"tasks":[{},null,3,[],"task"]}` {
		t.Fatal("task entries changed")
	}
}
func TestValidFields(t *testing.T) {
	p := mustParse(t, `{"spec_id":"S","tasks":[{"id":"a","depends_on":null,"files_scope":["a"],"verification":"check","status":"pending","attempts":0,"tier":"low","started_at":"2026-11-29T00:00:00Z","last_error":"","blocked_reason":"","max_attempts":1,"reopen_history":[]}],"max_attempts":3}`)
	for _, name := range rootOrder {
		if !p.Field(name).Valid {
			t.Fatal(name)
		}
	}
	task := p.Tasks[0]
	for _, name := range taskOrder {
		if !task.Field(name).Valid {
			t.Fatal(name)
		}
	}
	if p.SpecID() != "S" || p.MaxAttempts() != 3 || task.ID() != "a" || task.Verification() != "check" || len(task.FilesScope()) != 1 {
		t.Fatal("typed values")
	}
	raw := task.Field("id").Raw
	raw[1] = 'z'
	if task.ID() != "a" {
		t.Fatal("raw access aliases storage")
	}
}
func TestParseRejectsInvalidJSONAndRoot(t *testing.T) {
	for _, input := range []string{"", "{", `{"tasks":[]`, `{} {}`, `{"x":NaN}`, `[]`, `null`, `1`, `"s"`, `true`} {
		if _, err := Parse([]byte(input)); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}
func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks.json")
	for _, data := range []string{`{"tasks":[]}`, `{"spec_id":"new","tasks":[]}`} {
		if err := WriteFileAtomic(path, []byte(data)); err != nil {
			t.Fatal(err)
		}
		actual, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(actual) != data || !json.Valid(actual) {
			t.Fatal("invalid final file")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != "tasks.json" {
			t.Fatalf("temporary remains: %v %v", entries, err)
		}
	}
	if err := WriteFileAtomic(filepath.Join(dir, "missing", "tasks.json"), []byte(`{}`)); err == nil {
		t.Fatal("missing parent accepted")
	}
	target := filepath.Join(dir, "directory")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(target, []byte(`{}`)); err == nil {
		t.Fatal("rename to directory succeeded")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("failed rename leaked temporary: %v %v", entries, err)
	}
}

func TestTaskJSONEnvelope(t *testing.T) {
	p := mustParse(t, `{"tasks":[{"z": { "text": "<>&" }, "id":"a"}]}`)
	task := p.Tasks[0]
	if _, ok := any(task).(json.Marshaler); ok {
		t.Fatal("Task implements json.Marshaler")
	}
	if _, ok := any(p).(json.Marshaler); ok {
		t.Fatal("Plan implements json.Marshaler")
	}
	raw, err := task.JSON()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"a","z":{"text":"<>&"}}`
	if string(raw) != want {
		t.Fatalf("got %s want %s", raw, want)
	}
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(struct {
		Task json.RawMessage `json:"task"`
	}{raw}); err != nil {
		t.Fatal(err)
	}
	if b.String() != "{\"task\":"+want+"}\n" {
		t.Fatalf("envelope: %s", b.Bytes())
	}
}

func TestWrittenValuesWithoutHTMLEscape(t *testing.T) {
	p := mustParse(t, `{"tasks":[{}]}`)
	task := p.Tasks[0]
	task.SetStatus("<>&")
	task.SetTier("<>&")
	task.SetLastError("a < b & c")
	task.SetBlockedReason("<>&")
	task.SetStartedAt(time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC))
	want := `{"status":"<>&","tier":"<>&","started_at":"2026-11-29T00:00:00Z","last_error":"a < b & c","blocked_reason":"<>&"}`
	raw, err := task.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != want {
		t.Fatalf("got %s want %s", raw, want)
	}
	for _, data := range [][]byte{mustMarshal(t, p), raw} {
		if bytes.Contains(data, []byte("\\u003")) || bytes.Contains(data, []byte("\\u0026")) {
			t.Fatalf("HTML escaped: %s", data)
		}
	}
}

func TestExtraKeyWithoutHTMLEscape(t *testing.T) {
	p := mustParse(t, `{"a<b":1,"tasks":[{"a<b":2}]}`)
	if got := string(compact(t, mustMarshal(t, p))); got != `{"tasks":[{"a<b":2}],"a<b":1}` {
		t.Fatal(got)
	}
	raw, err := p.Tasks[0].JSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"a<b":2}` {
		t.Fatal(string(raw))
	}
}

func TestWriteFileAtomicMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits are not supported on Windows")
	}
	path := filepath.Join(t.TempDir(), "tasks.json")
	if err := WriteFileAtomic(path, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	check := func(want os.FileMode) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("mode %o, want %o", info.Mode().Perm(), want)
		}
	}
	check(0644)
	for _, mode := range []os.FileMode{0644, 0640, 0600, 0664} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := WriteFileAtomic(path, []byte("{\"tasks\":[]}")); err != nil {
			t.Fatal(err)
		}
		check(mode)
	}
}

func TestMaxAttemptsEffective(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		want  int
		valid bool
	}{
		{"5", 5, true}, {"0", 3, false}, {`"x"`, 3, false}, {"null", 3, false}, {"1.0", 3, false},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			p := mustParse(t, `{"max_attempts":`+tc.raw+`}`)
			if p.MaxAttempts() != tc.want {
				t.Fatalf("got %d want %d", p.MaxAttempts(), tc.want)
			}
			field := p.Field("max_attempts")
			if !field.Present || field.Valid != tc.valid || string(field.Raw) != tc.raw {
				t.Fatalf("%+v", field)
			}
		})
	}
}

func TestSettersPreserveNonObjects(t *testing.T) {
	input := `{"tasks":[null,3,[],["a"],"text",false]}`
	p := mustParse(t, input)
	for _, task := range p.Tasks {
		task.SetStatus("done")
		task.SetTier("high")
		task.SetAttempts(1)
		task.SetStartedAt(time.Now())
		task.RemoveStartedAt()
		task.SetLastError("error")
		task.SetBlockedReason("reason")
		task.SetDependsOn([]string{"a"})
		if task.IsObject() {
			t.Fatal("setter converted non-object")
		}
	}
	if got := string(compact(t, mustMarshal(t, p))); got != input {
		t.Fatalf("got %s", got)
	}
}

func TestErrorContract(t *testing.T) {
	raw, err := json.Marshal(Error{Code: "CODE", TaskID: "T1", Message: "message"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"code":"CODE","task_id":"T1","message":"message"}` {
		t.Fatal(string(raw))
	}
	codes := []struct{ got, want string }{
		{CodeSpecNotApproved, "SPEC_NOT_APPROVED"},
		{CodeSpecIDMismatch, "SPEC_ID_MISMATCH"},
		{CodeMissingField, "MISSING_FIELD"},
		{CodeDuplicateTaskID, "DUPLICATE_TASK_ID"},
		{CodeUnknownDependency, "UNKNOWN_DEPENDENCY"},
		{CodeInvalidStatus, "INVALID_STATUS"},
		{CodeInvalidAttempts, "INVALID_ATTEMPTS"},
		{CodeInvalidMaxAttempts, "INVALID_MAX_ATTEMPTS"},
		{CodeInvalidTier, "INVALID_TIER"},
		{CodeCycleDetected, "CYCLE_DETECTED"},
		{CodeEmptyFilesScope, "EMPTY_FILES_SCOPE"},
		{CodeInvalidPath, "INVALID_PATH"},
		{CodeScopeCollision, "SCOPE_COLLISION"},
		{CodeInvalidVerification, "INVALID_VERIFICATION"},
		{CodeTaskNotFound, "TASK_NOT_FOUND"},
		{CodeInvalidTransition, "INVALID_TRANSITION"},
		{CodeUnmetDependencies, "UNMET_DEPENDENCIES"},
		{CodeLockTimeout, "LOCK_TIMEOUT"},
	}
	for _, code := range codes {
		if code.got != code.want {
			t.Fatalf("got %q want %q", code.got, code.want)
		}
	}
}

func TestMarshalTaskExactFormattingAndOmissions(t *testing.T) {
	p := mustParse(t, `{"tasks":[{"z":"<>&","id":"a"}]}`)
	task := p.Tasks[0]
	task.SetStatus("running")
	task.SetStartedAt(time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC))
	raw, err := MarshalTask(task)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"id\": \"a\",\n  \"status\": \"running\",\n  \"started_at\": \"2026-11-29T00:00:00Z\",\n  \"z\": \"<>&\"\n}\n"
	if string(raw) != want {
		t.Fatalf("got:\n%swant:\n%s", raw, want)
	}
	after := mustParse(t, string(mustMarshal(t, p))).Tasks[0]
	if after.Field("attempts").Present || after.Field("depends_on").Present {
		t.Fatal("omitted fields materialized")
	}
}

func TestDuplicateKeysLastValueWins(t *testing.T) {
	p := mustParse(t, `{"x":1,"x":2,"tasks":[{"id":"a","id":"b","x":1,"x":2}]}`)
	if got := string(compact(t, mustMarshal(t, p))); got != `{"tasks":[{"id":"b","x":2}],"x":2}` {
		t.Fatal(got)
	}
}

func TestTaskMaxAttemptsEffective(t *testing.T) {
	for _, tc := range []struct {
		name         string
		task         string
		plan         string
		wantWithPlan int
		wantNilPlan  int
	}{
		{"task_overrides_plan", `,"max_attempts":7`, `,"max_attempts":5`, 7, 7},
		{"task_absent_uses_plan", ``, `,"max_attempts":5`, 5, 3},
		{"task_zero_uses_plan", `,"max_attempts":0`, `,"max_attempts":5`, 5, 3},
		{"task_negative_uses_plan", `,"max_attempts":-2`, `,"max_attempts":5`, 5, 3},
		{"task_float_uses_plan", `,"max_attempts":1.5`, `,"max_attempts":2`, 2, 3},
		{"task_string_uses_plan", `,"max_attempts":"9"`, `,"max_attempts":2`, 2, 3},
		{"task_boolean_defaults", `,"max_attempts":true`, ``, 3, 3},
		{"task_null_defaults", `,"max_attempts":null`, ``, 3, 3},
		{"task_only_without_plan", `,"max_attempts":4`, ``, 4, 4},
		{"nothing_set", ``, ``, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mustParse(t, `{"spec_id":"S"`+tc.plan+`,"tasks":[{"id":"a"`+tc.task+`}]}`)
			if got := p.Tasks[0].MaxAttempts(p); got != tc.wantWithPlan {
				t.Fatalf("with plan: got %d want %d", got, tc.wantWithPlan)
			}
			if got := p.Tasks[0].MaxAttempts(nil); got != tc.wantNilPlan {
				t.Fatalf("nil plan: got %d want %d", got, tc.wantNilPlan)
			}
		})
	}
}

func TestTaskMaxAttemptsField(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		value int
	}{
		{"1", 1}, {"3", 3}, {"10", 10},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			p := mustParse(t, `{"tasks":[{"id":"a","max_attempts":`+tc.raw+`}]}`)
			field := p.Tasks[0].Field("max_attempts")
			if !field.Present || !field.Valid || string(field.Raw) != tc.raw {
				t.Fatalf("%+v", field)
			}
			if got := p.Tasks[0].MaxAttempts(nil); got != tc.value {
				t.Fatalf("got %d want %d", got, tc.value)
			}
			if got := string(compact(t, mustMarshal(t, p))); got != `{"tasks":[{"id":"a","max_attempts":`+tc.raw+`}]}` {
				t.Fatalf("got %s", got)
			}
		})
	}
	for _, raw := range []string{"0", "-1", "1.5", `"1"`, "null", "true"} {
		t.Run(raw, func(t *testing.T) {
			p := mustParse(t, `{"tasks":[{"id":"a","max_attempts":`+raw+`}]}`)
			field := p.Tasks[0].Field("max_attempts")
			if !field.Present || field.Valid || string(field.Raw) != raw {
				t.Fatalf("%+v", field)
			}
			if got := p.Tasks[0].MaxAttempts(nil); got != 3 {
				t.Fatalf("nil plan: got %d want 3", got)
			}
			if got := p.Tasks[0].MaxAttempts(p); got != 3 {
				t.Fatalf("empty plan: got %d want 3", got)
			}
			if got := string(compact(t, mustMarshal(t, p))); got != `{"tasks":[{"id":"a","max_attempts":`+raw+`}]}` {
				t.Fatalf("invalid value changed: %s", got)
			}
		})
	}
}

func TestReopenHistoryField(t *testing.T) {
	for _, raw := range []string{
		"[]",
		"[{}]",
		`[{"at":"2026-11-29T00:00:00Z","reason":"r","previous_blocked_reason":"p","extra_attempts":2}]`,
		`[{"a":{}},{"b":[1,null]}]`,
	} {
		t.Run(raw, func(t *testing.T) {
			p := mustParse(t, `{"tasks":[{"id":"a","reopen_history":`+raw+`}]}`)
			field := p.Tasks[0].Field("reopen_history")
			if !field.Present || !field.Valid || string(field.Raw) != raw {
				t.Fatalf("%+v", field)
			}
			if got := string(compact(t, mustMarshal(t, p))); got != `{"tasks":[{"id":"a","reopen_history":`+raw+`}]}` {
				t.Fatalf("got %s", got)
			}
		})
	}
	for _, raw := range []string{"null", "{}", "[1]", "[null]", `["x"]`, "[[]]", "true"} {
		t.Run(raw, func(t *testing.T) {
			p := mustParse(t, `{"tasks":[{"id":"a","reopen_history":`+raw+`}]}`)
			field := p.Tasks[0].Field("reopen_history")
			if !field.Present || field.Valid || string(field.Raw) != raw {
				t.Fatalf("%+v", field)
			}
			if got := string(compact(t, mustMarshal(t, p))); got != `{"tasks":[{"id":"a","reopen_history":`+raw+`}]}` {
				t.Fatalf("invalid value changed: %s", got)
			}
		})
	}
	absent := mustParse(t, `{"tasks":[{"id":"a"}]}`).Tasks[0].Field("reopen_history")
	if absent.Present || absent.Valid {
		t.Fatalf("%+v", absent)
	}
}

func TestSetMaxAttemptsAndRemoveBlockedReason(t *testing.T) {
	p := mustParse(t, `{"tasks":[{"id":"a","blocked_reason":"old","max_attempts":2}]}`)
	task := p.Tasks[0]
	task.SetMaxAttempts(9)
	field := task.Field("max_attempts")
	if !field.Valid || string(field.Raw) != "9" || task.MaxAttempts(nil) != 9 {
		t.Fatalf("%+v", field)
	}
	task.RemoveBlockedReason()
	if task.Field("blocked_reason").Present || task.BlockedReason() != "" {
		t.Fatal("blocked_reason not removed")
	}
	task.RemoveBlockedReason()
	if task.Field("blocked_reason").Present {
		t.Fatal("second removal changed state")
	}
	want := `{"tasks":[{"id":"a","max_attempts":9}]}`
	if got := string(compact(t, mustMarshal(t, p))); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	if mustParse(t, string(mustMarshal(t, p))).Tasks[0].Field("blocked_reason").Present {
		t.Fatal("blocked_reason returned after round trip")
	}
	plain := mustParse(t, `{"tasks":[{"id":"a"}]}`).Tasks[0]
	plain.RemoveBlockedReason()
	if plain.Field("blocked_reason").Present || !plain.IsObject() {
		t.Fatal("removal of absent field changed the task")
	}
	nonObject := mustParse(t, `{"tasks":[null,3,[],"text",false]}`)
	for _, entry := range nonObject.Tasks {
		entry.SetMaxAttempts(4)
		entry.RemoveBlockedReason()
		if entry.IsObject() {
			t.Fatal("setter converted non-object")
		}
	}
	if got := string(compact(t, mustMarshal(t, nonObject))); got != `{"tasks":[null,3,[],"text",false]}` {
		t.Fatalf("non-object tasks changed: %s", got)
	}
}

func TestAppendReopenHistory(t *testing.T) {
	first := ReopenEntry{At: "2026-11-29T00:00:00Z", Reason: "retry <1> & 2 > 0", PreviousBlockedReason: "old <reason>", ExtraAttempts: 1}
	second := ReopenEntry{At: "2026-11-30T00:00:00Z", Reason: "again", PreviousBlockedReason: "retry <1> & 2 > 0", ExtraAttempts: 2}
	p := mustParse(t, `{"tasks":[{"id":"a"}]}`)
	task := p.Tasks[0]
	if err := task.AppendReopenHistory(first); err != nil {
		t.Fatal(err)
	}
	want := `[{"at":"2026-11-29T00:00:00Z","reason":"retry <1> & 2 > 0","previous_blocked_reason":"old <reason>","extra_attempts":1}]`
	if got := string(task.Field("reopen_history").Raw); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	if !task.Field("reopen_history").Valid {
		t.Fatal("created reopen_history is invalid")
	}
	if err := task.AppendReopenHistory(second); err != nil {
		t.Fatal(err)
	}
	var entries []ReopenEntry
	if err := json.Unmarshal(task.Field("reopen_history").Raw, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0] != first || entries[1] != second {
		t.Fatalf("%+v", entries)
	}
	planned := mustParse(t, `{"tasks":[{"id":"a","reopen_history":[{"at":"x","custom":{"a":1},"extra_attempts":2}]}]}`)
	if err := planned.Tasks[0].AppendReopenHistory(second); err != nil {
		t.Fatal(err)
	}
	wantPrefix := `[{"at":"x","custom":{"a":1},"extra_attempts":2},{"at":"2026-11-30T00:00:00Z"`
	got := string(planned.Tasks[0].Field("reopen_history").Raw)
	if !bytes.HasPrefix([]byte(got), []byte(wantPrefix)) {
		t.Fatalf("previous entry changed: %s", got)
	}
	if !bytes.HasSuffix([]byte(got), []byte(`"extra_attempts":2}]`)) || bytes.Count([]byte(got), []byte(`"at"`)) != 2 {
		t.Fatalf("appended entry missing: %s", got)
	}
	for _, raw := range []string{"null", "{}", "[1]", "[null]", `["x"]`, "[[]]", "true"} {
		invalid := mustParse(t, `{"tasks":[{"id":"a","reopen_history":`+raw+`}]}`)
		if err := invalid.Tasks[0].AppendReopenHistory(first); err == nil {
			t.Fatalf("%s: append accepted non array of objects", raw)
		}
		if got := string(invalid.Tasks[0].Field("reopen_history").Raw); got != raw {
			t.Fatalf("%s: failed append changed field to %s", raw, got)
		}
	}
	nonObject := mustParse(t, `{"tasks":[null,3,"text"]}`)
	for _, entry := range nonObject.Tasks {
		if err := entry.AppendReopenHistory(first); err == nil {
			t.Fatal("append accepted non-object task")
		}
	}
	if got := string(compact(t, mustMarshal(t, nonObject))); got != `{"tasks":[null,3,"text"]}` {
		t.Fatalf("non-object tasks changed: %s", got)
	}
	data := mustMarshal(t, p)
	if bytes.Contains(data, []byte("\\u003")) || bytes.Contains(data, []byte("\\u0026")) || bytes.Contains(data, []byte("\\u003e")) {
		t.Fatalf("HTML escaped: %s", data)
	}
	if !bytes.Contains(data, []byte("retry <1> & 2 > 0")) || !bytes.Contains(data, []byte("old <reason>")) {
		t.Fatalf("literal characters lost: %s", data)
	}
	reparsed := mustParse(t, string(data)).Tasks[0]
	wantFinal := string(compact(t, task.Field("reopen_history").Raw))
	if got := string(compact(t, reparsed.Field("reopen_history").Raw)); got != wantFinal {
		t.Fatalf("round trip changed reopen_history: %s", got)
	}
}

func TestReopenSchemaRoundTrip(t *testing.T) {
	p := mustParse(t, `{"spec_id":"S","max_attempts":2,"tasks":[{"z_extra":"<>&","id":"a","reopen_history":[{"at":"2026-11-29T00:00:00Z","reason":"r < 1 & x > 0","previous_blocked_reason":"old","extra_attempts":1,"custom":true}],"max_attempts":5,"status":"pending","files_scope":["x"],"verification":"check"}]}`)
	first := mustMarshal(t, p)
	want := `{"spec_id":"S","tasks":[{"id":"a","files_scope":["x"],"verification":"check","status":"pending","max_attempts":5,"reopen_history":[{"at":"2026-11-29T00:00:00Z","reason":"r < 1 & x > 0","previous_blocked_reason":"old","extra_attempts":1,"custom":true}],"z_extra":"<>&"}],"max_attempts":2}`
	if got := string(compact(t, first)); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	after := mustParse(t, string(first))
	if got := mustMarshal(t, after); !bytes.Equal(got, first) {
		t.Fatalf("round trip changed formatting:\n%s\n%s", got, first)
	}
	task := after.Tasks[0]
	if task.MaxAttempts(after) != 5 || task.MaxAttempts(nil) != 5 {
		t.Fatalf("task max_attempts: %d %d", task.MaxAttempts(after), task.MaxAttempts(nil))
	}
	var entries []ReopenEntry
	if err := json.Unmarshal(task.Field("reopen_history").Raw, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ExtraAttempts != 1 || entries[0].Reason != "r < 1 & x > 0" || entries[0].PreviousBlockedReason != "old" || entries[0].At != "2026-11-29T00:00:00Z" {
		t.Fatalf("%+v", entries)
	}
	empty := mustParse(t, `{"tasks":[{"id":"a"}]}`)
	raw, err := MarshalTask(empty.Tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{\n  \"id\": \"a\"\n}\n" {
		t.Fatalf("optional fields materialized: %s", raw)
	}
	if empty.Tasks[0].Field("max_attempts").Present || empty.Tasks[0].Field("reopen_history").Present {
		t.Fatal("absent optional task fields reported present")
	}
}
