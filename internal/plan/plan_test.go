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
	p := mustParse(t, `{"spec_id":"S","tasks":[{"id":"a","depends_on":null,"files_scope":["a"],"verification":"check","status":"pending","attempts":0,"tier":"low","started_at":"2026-11-29T00:00:00Z","last_error":"","blocked_reason":""}],"max_attempts":3}`)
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
