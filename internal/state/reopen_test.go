package state

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/seatrunk/tuna/internal/plan"
)

func readHistory(t *testing.T, task *plan.Task) []plan.ReopenEntry {
	t.Helper()
	field := task.Field("reopen_history")
	if !field.Present {
		t.Fatal("reopen_history missing")
	}
	var entries []plan.ReopenEntry
	if err := json.Unmarshal(field.Raw, &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestRecordReopenState(t *testing.T) {
	now := time.Date(2026, 11, 29, 14, 15, 16, 123, time.FixedZone("offset", -3*3600))

	t.Run("blocked_at_limit_without_extra", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked","attempts":2,"tier":"medium","last_error":"boom","blocked_reason":"max_attempts reached","started_at":"2026-01-01T00:00:00Z","extra":{"k":"v"}}`, `,"max_attempts":2`)
		task := p.Tasks[0]
		extras := task.Extras()
		result, planErr, err := Reopen(p, "a", "  retry please  ", 0, false, now)
		if err != nil || planErr != nil || result.Task != task || !result.Changed || result.Escalate {
			t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
		}
		if task.Status() != "pending" || task.Field("blocked_reason").Present || task.Field("started_at").Present {
			t.Fatalf("unexpected task: %s", snapshot(t, p))
		}
		if task.Attempts() != 2 || task.MaxAttempts(p) != 3 || p.MaxAttempts() != 2 {
			t.Fatalf("attempts=%d task_max=%d plan_max=%d", task.Attempts(), task.MaxAttempts(p), p.MaxAttempts())
		}
		if task.Tier() != "medium" || task.LastError() != "boom" {
			t.Fatalf("tier=%q last_error=%q", task.Tier(), task.LastError())
		}
		assertExtras(t, task, extras)
		entries := readHistory(t, task)
		want := plan.ReopenEntry{At: "2026-11-29T17:15:16Z", Reason: "  retry please  ", PreviousBlockedReason: "max_attempts reached", ExtraAttempts: 1}
		if len(entries) != 1 || entries[0] != want {
			t.Fatalf("history=%+v want=%+v", entries, want)
		}
	})

	t.Run("blocked_with_attempts_available", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked","attempts":0}`, `,"max_attempts":2`)
		task := p.Tasks[0]
		result, planErr, err := Reopen(p, "a", "manual", 0, false, now)
		if err != nil || planErr != nil || result.Task != task || !result.Changed || result.Escalate {
			t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
		}
		if task.Status() != "pending" || task.Field("max_attempts").Present || task.MaxAttempts(p) != 2 {
			t.Fatalf("unexpected task: %s", snapshot(t, p))
		}
		entries := readHistory(t, task)
		want := plan.ReopenEntry{At: "2026-11-29T17:15:16Z", Reason: "manual", PreviousBlockedReason: "", ExtraAttempts: 0}
		if len(entries) != 1 || entries[0] != want {
			t.Fatalf("history=%+v want=%+v", entries, want)
		}
	})

	t.Run("blocked_with_explicit_extra", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked","attempts":0}`, `,"max_attempts":2`)
		task := p.Tasks[0]
		result, planErr, err := Reopen(p, "a", "manual", 2, true, now)
		if err != nil || planErr != nil || result.Task != task || !result.Changed || result.Escalate {
			t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
		}
		if task.Status() != "pending" || task.MaxAttempts(p) != 4 || p.MaxAttempts() != 2 {
			t.Fatalf("attempts=%d task_max=%d plan_max=%d", task.Attempts(), task.MaxAttempts(p), p.MaxAttempts())
		}
		entries := readHistory(t, task)
		if len(entries) != 1 || entries[0].ExtraAttempts != 2 || entries[0].Reason != "manual" {
			t.Fatalf("history=%+v", entries)
		}
	})

	t.Run("attempts_above_limit_with_explicit_extra", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked","attempts":4}`, `,"max_attempts":2`)
		task := p.Tasks[0]
		result, planErr, err := Reopen(p, "a", "manual", 2, true, now)
		if err != nil || planErr != nil || result.Task != task || !result.Changed || result.Escalate {
			t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
		}
		if task.Status() != "pending" || task.MaxAttempts(p) != 6 || p.MaxAttempts() != 2 {
			t.Fatalf("attempts=%d task_max=%d plan_max=%d", task.Attempts(), task.MaxAttempts(p), p.MaxAttempts())
		}
		entries := readHistory(t, task)
		if len(entries) != 1 || entries[0].ExtraAttempts != 2 {
			t.Fatalf("history=%+v", entries)
		}
	})

	t.Run("second_reopen_appends_history", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked","attempts":1,"tier":"low"}`, `,"max_attempts":3`)
		task := p.Tasks[0]
		first := now
		if _, planErr, err := Reopen(p, "a", "first", 0, false, first); err != nil || planErr != nil {
			t.Fatalf("first reopen: error=%+v planError=%+v", err, planErr)
		}
		task.SetStatus("blocked")
		second := now.Add(time.Hour)
		result, planErr, err := Reopen(p, "a", "second", 0, false, second)
		if err != nil || planErr != nil || result.Task != task || !result.Changed || result.Escalate {
			t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
		}
		if task.Status() != "pending" || task.Field("blocked_reason").Present {
			t.Fatalf("unexpected task: %s", snapshot(t, p))
		}
		entries := readHistory(t, task)
		if len(entries) != 2 {
			t.Fatalf("history=%+v", entries)
		}
		if entries[0].At != "2026-11-29T17:15:16Z" || entries[0].Reason != "first" || entries[0].PreviousBlockedReason != "" || entries[0].ExtraAttempts != 0 {
			t.Fatalf("first entry changed: %+v", entries[0])
		}
		if entries[1].At != "2026-11-29T18:15:16Z" || entries[1].Reason != "second" || entries[1].PreviousBlockedReason != "" || entries[1].ExtraAttempts != 0 {
			t.Fatalf("second entry mismatch: %+v", entries[1])
		}
	})

	for _, status := range []string{"pending", "running", "in_review", "done"} {
		t.Run("invalid_status_"+status, func(t *testing.T) {
			p := parse(t, fmt.Sprintf(`{"id":"a","status":%q,"attempts":2,"tier":"high","blocked_reason":"old","extra":{"x":1}}`, status), `,"max_attempts":2`)
			before := snapshot(t, p)
			result, planErr, err := Reopen(p, "a", "reason", 1, true, now)
			if err != nil || planErr == nil || planErr.Code != plan.CodeInvalidTransition || planErr.TaskID != "a" || !strings.Contains(planErr.Message, fmt.Sprintf("%q", status)) || result != (Result{}) {
				t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
			}
			if snapshot(t, p) != before {
				t.Fatal("plan changed on invalid transition")
			}
		})
	}

	t.Run("missing_task", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked"}`, "")
		before := snapshot(t, p)
		result, planErr, err := Reopen(p, "missing", "reason", 0, false, now)
		if err != nil || planErr == nil || planErr.Code != plan.CodeTaskNotFound || planErr.TaskID != "missing" || !strings.Contains(planErr.Message, "missing") || result != (Result{}) {
			t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
		}
		if snapshot(t, p) != before {
			t.Fatal("plan changed on missing task")
		}
	})

	t.Run("invalid_history", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked","attempts":2,"tier":"high","last_error":"boom","blocked_reason":"old","reopen_history":[1,2],"extra":{"x":1}}`, `,"max_attempts":2`)
		before := snapshot(t, p)
		task := p.Tasks[0]
		result, planErr, err := Reopen(p, "a", "reason", 1, true, now)
		if err == nil || planErr != nil || result != (Result{}) {
			t.Fatalf("result=%+v error=%+v planError=%+v", result, err, planErr)
		}
		if task.Status() != "blocked" || task.BlockedReason() != "old" || task.Field("reopen_history").Present == false || snapshot(t, p) != before {
			t.Fatalf("task changed: %s", snapshot(t, p))
		}
	})
}

func TestTaskMaxAttemptsState(t *testing.T) {
	t.Run("task_limit_overrides_plan", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"running","attempts":0,"max_attempts":1,"tier":"low"},{"id":"b","status":"running","attempts":0,"tier":"low"}`, `,"max_attempts":2`)
		a := p.Tasks[0]
		b := p.Tasks[1]
		result, planErr := Record(p, "a", Fail, "", false)
		if planErr != nil || !result.Changed || !result.Escalate || a.Status() != "blocked" || a.Attempts() != 1 {
			t.Fatalf("a result=%+v error=%+v task=%s", result, planErr, snapshot(t, p))
		}
		result, planErr = Record(p, "b", Fail, "", false)
		if planErr != nil || !result.Changed || result.Escalate || b.Status() != "pending" || b.Attempts() != 1 {
			t.Fatalf("b result=%+v error=%+v task=%s", result, planErr, snapshot(t, p))
		}
		if p.MaxAttempts() != 2 {
			t.Fatalf("plan max=%d", p.MaxAttempts())
		}
	})

	t.Run("reopened_task_fails_until_new_limit", func(t *testing.T) {
		p := parse(t, `{"id":"a","status":"blocked","attempts":2,"tier":"high","last_error":"boom","blocked_reason":"max_attempts reached"}`, `,"max_attempts":2`)
		task := p.Tasks[0]
		now := time.Date(2026, 11, 29, 14, 15, 16, 0, time.UTC)
		result, planErr, err := Reopen(p, "a", "retry", 0, false, now)
		if err != nil || planErr != nil || !result.Changed || result.Escalate || task.Status() != "pending" || task.MaxAttempts(p) != 3 || p.MaxAttempts() != 2 {
			t.Fatalf("reopen result=%+v error=%+v planError=%+v task=%s", result, err, planErr, snapshot(t, p))
		}
		if _, err := Start(p, "a", now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		preserved := task.Field("reopen_history")
		result, planErr = Record(p, "a", Fail, "still failing", true)
		if planErr != nil || !result.Changed || !result.Escalate || task.Status() != "blocked" || task.Attempts() != 3 || task.MaxAttempts(p) != 3 {
			t.Fatalf("fail result=%+v error=%+v task=%s", result, planErr, snapshot(t, p))
		}
		if !reflect.DeepEqual(preserved, task.Field("reopen_history")) {
			t.Fatalf("history changed: %s", snapshot(t, p))
		}
		entries := readHistory(t, task)
		if len(entries) != 1 || entries[0].Reason != "retry" || entries[0].ExtraAttempts != 1 {
			t.Fatalf("history=%+v", entries)
		}
	})
}
