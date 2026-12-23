package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/seatrunk/tuna/internal/retry"
)

type Error struct {
	Code    string `json:"code"`
	TaskID  string `json:"task_id"`
	Message string `json:"message"`
}

type Field struct {
	Raw     json.RawMessage
	Present bool
	Valid   bool
}

type Plan struct {
	Tasks  []*Task
	fields map[string]json.RawMessage
}

type Task struct {
	fields map[string]json.RawMessage
	raw    json.RawMessage
}

type ReopenEntry struct {
	At                    string `json:"at"`
	Reason                string `json:"reason"`
	PreviousBlockedReason string `json:"previous_blocked_reason"`
	ExtraAttempts         int    `json:"extra_attempts"`
}

var rootOrder = []string{"spec_id", "tasks", "max_attempts"}
var taskOrder = []string{"id", "depends_on", "files_scope", "verification", "status", "attempts", "tier", "started_at", "last_error", "blocked_reason", "max_attempts", "reopen_history"}

func Parse(data []byte) (*Plan, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("plan root must be an object")
	}
	p := &Plan{fields: fields}
	if isArray(fields["tasks"]) {
		var entries []json.RawMessage
		if err := json.Unmarshal(fields["tasks"], &entries); err != nil {
			return nil, err
		}
		p.Tasks = make([]*Task, 0, len(entries))
		for _, entry := range entries {
			t := &Task{raw: entry}
			if len(bytes.TrimSpace(entry)) > 0 && bytes.TrimSpace(entry)[0] == '{' {
				if err := json.Unmarshal(entry, &t.fields); err != nil {
					return nil, err
				}
			}
			p.Tasks = append(p.Tasks, t)
		}
	}
	return p, nil
}

func (p *Plan) Field(name string) Field            { return inspect(p.fields, name, true) }
func (t *Task) Field(name string) Field            { return inspect(t.fields, name, false) }
func (t *Task) IsObject() bool                     { return t.fields != nil }
func (p *Plan) Extras() map[string]json.RawMessage { return extras(p.fields, rootOrder) }
func (t *Task) Extras() map[string]json.RawMessage { return extras(t.fields, taskOrder) }

func inspect(fields map[string]json.RawMessage, name string, root bool) Field {
	raw, present := fields[name]
	f := Field{Raw: bytes.Clone(raw), Present: present}
	if !present {
		return f
	}
	var s string
	var n int
	var list []string
	if root {
		switch name {
		case "spec_id":
			f.Valid = stringValue(raw, &s)
		case "tasks":
			f.Valid = isArray(raw)
		case "max_attempts":
			f.Valid = integerValue(raw, &n) && n > 0
		default:
			f.Valid = json.Valid(raw)
		}
		return f
	}
	switch name {
	case "id", "verification", "last_error", "blocked_reason":
		f.Valid = stringValue(raw, &s)
	case "status":
		f.Valid = stringValue(raw, &s) && contains([]string{"pending", "running", "in_review", "done", "blocked"}, s)
	case "tier":
		f.Valid = stringValue(raw, &s) && contains([]string{"low", "medium", "high"}, s)
	case "attempts":
		f.Valid = integerValue(raw, &n) && n >= 0
	case "depends_on":
		f.Valid = bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || stringArray(raw, &list)
	case "files_scope":
		f.Valid = stringArray(raw, &list) && len(list) > 0
	case "started_at":
		if stringValue(raw, &s) {
			stamp, err := time.Parse(time.RFC3339, s)
			_, offset := stamp.Zone()
			f.Valid = err == nil && offset == 0
		}
	case "max_attempts":
		f.Valid = integerValue(raw, &n) && n > 0
	case "reopen_history":
		f.Valid = objectArray(raw, nil)
	default:
		f.Valid = json.Valid(raw)
	}
	return f
}

func isArray(raw []byte) bool { raw = bytes.TrimSpace(raw); return len(raw) > 0 && raw[0] == '[' }
func isObject(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{' && json.Valid(raw)
}
func stringValue(raw []byte, out *string) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, out) == nil
}
func integerValue(raw []byte, out *int) bool {
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) && json.Unmarshal(raw, out) == nil
}
func stringArray(raw []byte, out *[]string) bool {
	if !isArray(raw) {
		return false
	}
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return false
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		var s string
		if !stringValue(value, &s) {
			return false
		}
		result = append(result, s)
	}
	*out = result
	return true
}
func objectArray(raw []byte, out *[]json.RawMessage) bool {
	if !isArray(raw) {
		return false
	}
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return false
	}
	for _, value := range values {
		if !isObject(value) {
			return false
		}
	}
	if out != nil {
		*out = values
	}
	return true
}
func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func extras(fields map[string]json.RawMessage, known []string) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage)
	for name, raw := range fields {
		if !contains(known, name) {
			result[name] = bytes.Clone(raw)
		}
	}
	return result
}
func encode(value any) []byte {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
func (t *Task) set(name string, value any) {
	if t.fields == nil {
		return
	}
	raw := encode(value)
	t.fields[name] = raw
}
func (t *Task) SetStartedAt(value time.Time) { t.set("started_at", value.UTC().Format(time.RFC3339)) }
func (t *Task) RemoveStartedAt()             { delete(t.fields, "started_at") }
func (t *Task) SetDependsOn(value []string) {
	if value == nil {
		value = []string{}
	}
	t.set("depends_on", value)
}
func (p *Plan) SpecID() string {
	var value string
	stringValue(p.fields["spec_id"], &value)
	return value
}
func (p *Plan) MaxAttempts() int {
	if !p.Field("max_attempts").Valid {
		return 3
	}
	var value int
	integerValue(p.fields["max_attempts"], &value)
	return value
}

func object(fields map[string]json.RawMessage, order []string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	names := append([]string(nil), order...)
	var unknown []string
	for name := range fields {
		if !contains(order, name) {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	names = append(names, unknown...)
	first := true
	for _, name := range names {
		raw, present := fields[name]
		if !present {
			continue
		}
		if !json.Valid(raw) {
			return nil, fmt.Errorf("invalid JSON in field %q", name)
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		key := encode(name)
		b.Write(key)
		b.WriteByte(':')
		b.Write(raw)
	}
	b.WriteByte('}')
	var compact bytes.Buffer
	if err := json.Compact(&compact, b.Bytes()); err != nil {
		return nil, err
	}
	return compact.Bytes(), nil
}
func (t *Task) JSON() ([]byte, error) {
	if t == nil {
		return nil, fmt.Errorf("nil task")
	}
	if t.fields == nil {
		if !json.Valid(t.raw) {
			return nil, fmt.Errorf("invalid task JSON")
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, t.raw); err != nil {
			return nil, err
		}
		return compact.Bytes(), nil
	}
	return object(t.fields, taskOrder)
}
func (p *Plan) json() ([]byte, error) {
	if p == nil {
		return nil, fmt.Errorf("nil plan")
	}
	fields := make(map[string]json.RawMessage, len(p.fields))
	for name, raw := range p.fields {
		fields[name] = raw
	}
	if isArray(fields["tasks"]) || p.Tasks != nil {
		var b bytes.Buffer
		b.WriteByte('[')
		for i, task := range p.Tasks {
			raw, err := task.JSON()
			if err != nil {
				return nil, err
			}
			if i > 0 {
				b.WriteByte(',')
			}
			b.Write(raw)
		}
		b.WriteByte(']')
		fields["tasks"] = b.Bytes()
	}
	return object(fields, rootOrder)
}
func formatted(raw []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := json.Indent(&b, raw, "", "  "); err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return b.Bytes(), nil
}
func Marshal(p *Plan) ([]byte, error)     { return formatted(p.json()) }
func MarshalTask(t *Task) ([]byte, error) { return formatted(t.JSON()) }

func WriteFileAtomic(path string, data []byte) error {
	mode := os.FileMode(0644)
	info, err := os.Stat(path)
	if err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tuna-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return retry.Do(func() error { return os.Rename(f.Name(), path) })
}

func (t *Task) ID() string { var value string; stringValue(t.fields["id"], &value); return value }

func (t *Task) Verification() string {
	var value string
	stringValue(t.fields["verification"], &value)
	return value
}

func (t *Task) Status() string {
	var value string
	stringValue(t.fields["status"], &value)
	return value
}

func (t *Task) Tier() string { var value string; stringValue(t.fields["tier"], &value); return value }

func (t *Task) StartedAt() string {
	var value string
	stringValue(t.fields["started_at"], &value)
	return value
}

func (t *Task) LastError() string {
	var value string
	stringValue(t.fields["last_error"], &value)
	return value
}

func (t *Task) BlockedReason() string {
	var value string
	stringValue(t.fields["blocked_reason"], &value)
	return value
}

func (t *Task) DependsOn() []string {
	value := []string{}
	stringArray(t.fields["depends_on"], &value)
	return value
}

func (t *Task) FilesScope() []string {
	value := []string{}
	stringArray(t.fields["files_scope"], &value)
	return value
}

func (t *Task) Attempts() int {
	var value int
	integerValue(t.fields["attempts"], &value)
	return value
}

func (t *Task) SetStatus(value string) { t.set("status", value) }

func (t *Task) SetTier(value string) { t.set("tier", value) }

func (t *Task) SetAttempts(value int) { t.set("attempts", value) }

func (t *Task) SetLastError(value string) { t.set("last_error", value) }

func (t *Task) SetBlockedReason(value string) { t.set("blocked_reason", value) }

func (t *Task) RemoveBlockedReason() { delete(t.fields, "blocked_reason") }

func (t *Task) MaxAttempts(p *Plan) int {
	if t.Field("max_attempts").Valid {
		var value int
		integerValue(t.fields["max_attempts"], &value)
		return value
	}
	if p != nil {
		return p.MaxAttempts()
	}
	return 3
}

func (t *Task) SetMaxAttempts(value int) { t.set("max_attempts", value) }

func (t *Task) AppendReopenHistory(entry ReopenEntry) error {
	if t.fields == nil {
		return fmt.Errorf("task is not an object")
	}
	entries := []json.RawMessage{}
	if raw, present := t.fields["reopen_history"]; present && !objectArray(raw, &entries) {
		return fmt.Errorf("reopen_history must be an array of objects")
	}
	entries = append(entries, encode(entry))
	t.fields["reopen_history"] = encode(entries)
	return nil
}

const (
	CodeSpecNotApproved     = "SPEC_NOT_APPROVED"
	CodeSpecIDMismatch      = "SPEC_ID_MISMATCH"
	CodeMissingField        = "MISSING_FIELD"
	CodeDuplicateTaskID     = "DUPLICATE_TASK_ID"
	CodeUnknownDependency   = "UNKNOWN_DEPENDENCY"
	CodeInvalidStatus       = "INVALID_STATUS"
	CodeInvalidAttempts     = "INVALID_ATTEMPTS"
	CodeInvalidMaxAttempts  = "INVALID_MAX_ATTEMPTS"
	CodeInvalidTier         = "INVALID_TIER"
	CodeCycleDetected       = "CYCLE_DETECTED"
	CodeEmptyFilesScope     = "EMPTY_FILES_SCOPE"
	CodeInvalidPath         = "INVALID_PATH"
	CodeScopeCollision      = "SCOPE_COLLISION"
	CodeInvalidVerification = "INVALID_VERIFICATION"
	CodeTaskNotFound        = "TASK_NOT_FOUND"
	CodeInvalidTransition   = "INVALID_TRANSITION"
	CodeUnmetDependencies   = "UNMET_DEPENDENCIES"
	CodeLockTimeout         = "LOCK_TIMEOUT"
)
