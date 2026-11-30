package state

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/seatrunk/tuna/internal/plan"
)

func TestStateBlockTransitions(t *testing.T) {
	for _, status := range []string{"pending", "running", "in_review"} {
		for _, fields := range []string{"", `,"attempts":2,"tier":"medium","last_error":"previous error","started_at":"2026-01-01T00:00:00Z","blocked_reason":"old reason"`} {
			t.Run(fmt.Sprintf("%s/fields=%t", status, fields != ""), func(t *testing.T) {
				p := parse(t, fmt.Sprintf(`{"id":"a","status":%q,"extra":{"n":12345678901234567890,"items":[null,true]}%s},{"id":"b","status":"pending","depends_on":["a"]}`, status, fields), `,"max_attempts":1`)
				task := p.Tasks[0]
				extras := task.Extras()
				preserved := map[string]plan.Field{}
				for _, name := range []string{"attempts", "tier", "last_error"} {
					preserved[name] = task.Field(name)
				}
				dependent, err := p.Tasks[1].JSON()
				if err != nil {
					t.Fatal(err)
				}
				reason := "  waiting for input \t"
				result, recordErr := Record(p, "a", Block, reason, true)
				if recordErr != nil || result.Task != task || !result.Changed || !result.Escalate {
					t.Fatalf("result=%+v error=%+v", result, recordErr)
				}
				if task.Status() != "blocked" || task.BlockedReason() != reason || task.Field("started_at").Present {
					t.Fatalf("unexpected task: %s", snapshot(t, p))
				}
				for name, before := range preserved {
					if !reflect.DeepEqual(before, task.Field(name)) {
						t.Errorf("field %s changed", name)
					}
				}
				assertExtras(t, task, extras)
				after, err := p.Tasks[1].JSON()
				if err != nil || string(after) != string(dependent) || p.Tasks[1].Status() != "pending" {
					t.Fatalf("dependent changed: %s error=%v", after, err)
				}
			})
		}
	}
}

func TestStateBlockAlreadyBlocked(t *testing.T) {
	p := parse(t, `{"id":"a","status":"blocked","blocked_reason":" original reason ","started_at":"2026-01-01T00:00:00Z","attempts":2,"tier":"low","last_error":"previous error","extra":[1,null]}`, "")
	before := snapshot(t, p)
	result, err := Record(p, "a", Block, "replacement reason", true)
	if err != nil || result.Task != p.Tasks[0] || result.Changed || !result.Escalate {
		t.Fatalf("result=%+v error=%+v", result, err)
	}
	if snapshot(t, p) != before {
		t.Fatal("already blocked plan changed")
	}
}

func TestStateBlockErrors(t *testing.T) {
	for _, tc := range []struct {
		name, id, code, message string
	}{
		{"done", "a", plan.CodeInvalidTransition, "done"},
		{"missing", "missing", plan.CodeTaskNotFound, "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parse(t, `{"id":"a","status":"done","blocked_reason":"old","started_at":"2026-01-01T00:00:00Z","attempts":2,"tier":"high","last_error":"previous error","extra":{"v":true}},{"id":"b","status":"pending","depends_on":["a"]}`, "")
			before := snapshot(t, p)
			result, err := Record(p, tc.id, Block, "new reason", true)
			if err == nil || err.Code != tc.code || err.TaskID != tc.id || !strings.Contains(err.Message, tc.id) || !strings.Contains(err.Message, tc.message) || result != (Result{}) {
				t.Fatalf("result=%+v error=%+v", result, err)
			}
			if snapshot(t, p) != before {
				t.Fatal("plan changed on error")
			}
		})
	}
}

func TestStateBlockReasonValidationIsExternal(t *testing.T) {
	for _, hasReason := range []bool{false, true} {
		for _, reason := range []string{"", " \t ", " supplied reason "} {
			t.Run(fmt.Sprintf("%t/%q", hasReason, reason), func(t *testing.T) {
				p := parse(t, `{"id":"a","status":"pending"}`, "")
				result, err := Record(p, "a", Block, reason, hasReason)
				if err != nil || result.Task != p.Tasks[0] || !result.Changed || !result.Escalate || p.Tasks[0].Status() != "blocked" || !p.Tasks[0].Field("blocked_reason").Present || p.Tasks[0].BlockedReason() != reason {
					t.Fatalf("result=%+v error=%+v plan=%s", result, err, snapshot(t, p))
				}
			})
		}
	}
}
