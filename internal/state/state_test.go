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

func parse(t *testing.T, tasks, root string) *plan.Plan {
	t.Helper()
	p, err := plan.Parse([]byte(`{"tasks":[` + tasks + `]` + root + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func snapshot(t *testing.T, p *plan.Plan) string {
	t.Helper()
	b, err := plan.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertExtras(t *testing.T, task *plan.Task, before map[string]json.RawMessage) {
	t.Helper()
	if !reflect.DeepEqual(before, task.Extras()) {
		t.Fatalf("extras changed: %s", task.Extras())
	}
}

func TestEscalation(t *testing.T) {
	for _, tc := range []struct {
		name, tier, root string
		limit            int
	}{
		{"default_low", "low", "", 3},
		{"default_high", "high", "", 3},
		{"explicit_two", "low", `,"max_attempts":2`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parse(t, fmt.Sprintf(`{"id":"a","status":"pending","tier":%q,"attempts":0,"extra":{"n":1}}`, tc.tier), tc.root)
			task := p.Tasks[0]
			extras := task.Extras()
			for attempt := 1; attempt <= tc.limit; attempt++ {
				if _, err := Start(p, "a", time.Now()); err != nil {
					t.Fatal(err)
				}
				assertExtras(t, task, extras)
				result, err := Record(p, "a", Fail, "", false)
				wantTier := "high"
				if tc.tier == "low" && attempt == 1 {
					wantTier = "medium"
				}
				wantStatus := "pending"
				if attempt == tc.limit {
					wantStatus = "blocked"
				}
				if err != nil || result.Task != task || !result.Changed || result.Escalate != (attempt == tc.limit) || task.Attempts() != attempt || task.Tier() != wantTier || task.Status() != wantStatus || task.Field("started_at").Present {
					t.Fatalf("attempt %d: result=%+v error=%+v task=%s", attempt, result, err, snapshot(t, p))
				}
				assertExtras(t, task, extras)
			}
		})
	}
}

func TestRecordTransitions(t *testing.T) {
	for _, status := range []string{"pending", "running", "in_review", "done", "blocked", "invalid", ""} {
		for _, kind := range []Kind{Review, Success, Fail, Kind(99)} {
			t.Run(fmt.Sprintf("%s/%d", status, kind), func(t *testing.T) {
				p := parse(t, fmt.Sprintf(`{"id":"a","status":%q,"tier":"low","attempts":0,"started_at":"2026-01-01T00:00:00Z","extra":[1,{"x":true}]}`, status), "")
				task := p.Tasks[0]
				extras := task.Extras()
				before := snapshot(t, p)
				want := ""
				changed := true
				switch kind {
				case Review:
					if status == "running" || status == "in_review" {
						want = "in_review"
						changed = status == "running"
					}
				case Success:
					if status == "running" || status == "in_review" || status == "done" {
						want = "done"
						changed = status != "done"
					}
				case Fail:
					if status == "running" || status == "in_review" {
						want = "pending"
					}
				}
				result, err := Record(p, "a", kind, "failure", true)
				if want == "" {
					if err == nil || err.Code != plan.CodeInvalidTransition || err.TaskID != "a" || !strings.Contains(err.Message, fmt.Sprintf("%q", status)) || result != (Result{}) || snapshot(t, p) != before {
						t.Fatalf("invalid transition: result=%+v error=%+v", result, err)
					}
				} else {
					if err != nil || result.Task != task || result.Changed != changed || result.Escalate || task.Status() != want {
						t.Fatalf("result=%+v error=%+v task=%s", result, err, snapshot(t, p))
					}
					if !changed && snapshot(t, p) != before {
						t.Fatal("no-op modified plan")
					}
					if kind != Fail && task.StartedAt() != "2026-01-01T00:00:00Z" {
						t.Fatal("timestamp changed")
					}
				}
				assertExtras(t, task, extras)
			})
		}
	}
	for _, kind := range []Kind{Review, Success, Fail, Kind(99)} {
		p := parse(t, `{"id":"a","status":"running"}`, "")
		before := snapshot(t, p)
		result, err := Record(p, "missing", kind, "", false)
		if err == nil || err.Code != plan.CodeTaskNotFound || err.TaskID != "missing" || !strings.Contains(err.Message, "missing") || result != (Result{}) || before != snapshot(t, p) {
			t.Fatalf("missing task: %+v %+v", result, err)
		}
	}
}

func TestFailDetails(t *testing.T) {
	for _, tier := range []string{`"low"`, `"medium"`, `"high"`, `"invalid"`, `null`, `17`, ""} {
		for _, hasReason := range []bool{false, true} {
			for _, reason := range []string{"", "test failed"} {
				for _, limit := range []int{1, 2} {
					t.Run(fmt.Sprintf("%s/%t/%s/%d", tier, hasReason, reason, limit), func(t *testing.T) {
						tierField := ""
						if tier != "" {
							tierField = `,"tier":` + tier
						}
						p := parse(t, `{"id":"a","status":"running","attempts":0,"started_at":"2026-01-01T00:00:00Z","last_error":"old","extra":{"a":null}`+tierField+`},{"id":"b","status":"pending","depends_on":["a"]}`, fmt.Sprintf(`,"max_attempts":%d`, limit))
						task := p.Tasks[0]
						extras := task.Extras()
						oldTier := task.Field("tier")
						dependent, _ := p.Tasks[1].JSON()
						result, err := Record(p, "a", Fail, reason, hasReason)
						if err != nil || !result.Changed || result.Escalate != (limit == 1) || task.Field("started_at").Present || task.Attempts() != 1 {
							t.Fatalf("%+v %+v", result, err)
						}
						wantError := "old"
						if hasReason {
							wantError = reason
						}
						if task.LastError() != wantError {
							t.Fatal("last_error mismatch")
						}
						if limit == 1 {
							want := "max_attempts reached"
							if hasReason {
								want = reason
							}
							if task.Status() != "blocked" || task.BlockedReason() != want || !task.Field("blocked_reason").Present {
								t.Fatal("blocked result mismatch")
							}
						} else if task.Status() != "pending" || task.Field("blocked_reason").Present {
							t.Fatal("retry result mismatch")
						}
						if !oldTier.Valid && !reflect.DeepEqual(oldTier, task.Field("tier")) {
							t.Fatal("invalid or missing tier modified")
						}
						after, _ := p.Tasks[1].JSON()
						if string(after) != string(dependent) {
							t.Fatal("dependent modified")
						}
						assertExtras(t, task, extras)
					})
				}
			}
		}
	}
}

func TestStart(t *testing.T) {
	for _, tc := range []struct {
		name, id, tasks, code, message string
	}{
		{"missing", "missing", `{"id":"a","status":"running"}`, plan.CodeTaskNotFound, "missing"},
		{"status_before_dependencies", "a", `{"id":"a","status":"done","depends_on":["missing"],"files_scope":["src/"]},{"id":"b","status":"running","files_scope":["src/a"]}`, plan.CodeInvalidTransition, "done"},
		{"dependencies_before_collision", "a", `{"id":"a","status":"pending","depends_on":["missing","b"],"files_scope":["src/"]},{"id":"b","status":"running","files_scope":["src/a"]}`, plan.CodeUnmetDependencies, `"missing", "b"`},
		{"running_collision", "a", `{"id":"a","status":"pending","files_scope":["./src//"]},{"id":"b","status":"running","files_scope":["src/a"]}`, plan.CodeScopeCollision, `task "b" scope "src/a"`},
		{"review_collision", "a", `{"id":"a","status":"pending","files_scope":["src/a"]},{"id":"b","status":"in_review","files_scope":["src/"]}`, plan.CodeScopeCollision, `task "b" scope "src/"`},
		{"duplicate_dependency_first_pending", "a", `{"id":"a","status":"pending","depends_on":["b"]},{"id":"b","status":"pending"},{"id":"b","status":"done"}`, plan.CodeUnmetDependencies, "b"},
		{"duplicate_dependency_first_done", "a", `{"id":"a","status":"pending","depends_on":["b"]},{"id":"b","status":"done"},{"id":"b","status":"pending"}`, "", ""},
		{"duplicate_target", "a", `{"id":"a","status":"pending"},{"id":"a","status":"blocked"}`, "", ""},
		{"invalid_paths_ignored", "a", `{"id":"a","status":"pending","files_scope":["../x","/x","src/a"]},{"id":"b","status":"running","files_scope":["../x","/x","src/b"]}`, "", ""},
		{"inactive_scopes", "a", `{"id":"a","status":"pending","files_scope":["src/"]},{"id":"b","status":"pending","files_scope":["src/"]},{"id":"c","status":"done","files_scope":["src/"]},{"id":"d","status":"blocked","files_scope":["src/"]}`, "", ""},
		{"prefix_boundary", "a", `{"id":"a","status":"pending","files_scope":["src/"]},{"id":"b","status":"running","files_scope":["src2/a"]}`, "", ""},
		{"exact_file", "a", `{"id":"a","status":"pending","files_scope":["a"]},{"id":"b","status":"running","files_scope":["a"]}`, plan.CodeScopeCollision, `scope "a"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parse(t, tc.tasks, "")
			before := snapshot(t, p)
			extras := p.Tasks[0].Extras()
			now := time.Date(2026, 11, 29, 14, 15, 16, 123, time.FixedZone("offset", -3*3600))
			task, err := Start(p, tc.id, now)
			if tc.code != "" {
				if err == nil || err.Code != tc.code || err.TaskID != tc.id || !strings.Contains(err.Message, tc.id) || !strings.Contains(err.Message, tc.message) || task != nil || before != snapshot(t, p) {
					t.Fatalf("task=%v error=%+v", task, err)
				}
			} else {
				if err != nil || task != p.Tasks[0] || task.Status() != "running" || task.StartedAt() != "2026-11-29T17:15:16Z" {
					t.Fatalf("task=%v error=%+v", task, err)
				}
			}
			assertExtras(t, p.Tasks[0], extras)
		})
	}
	for _, status := range []string{"running", "in_review", "done", "blocked", "invalid", ""} {
		p := parse(t, fmt.Sprintf(`{"id":"a","status":%q,"extra":42}`, status), "")
		before := snapshot(t, p)
		_, err := Start(p, "a", time.Time{})
		if err == nil || err.Code != plan.CodeInvalidTransition || before != snapshot(t, p) {
			t.Fatalf("status %q: %+v", status, err)
		}
	}
}

func TestDuplicateRecord(t *testing.T) {
	p := parse(t, `{"id":"a","status":"running"},{"id":"a","status":"pending"}`, "")
	result, err := Record(p, "a", Success, "", false)
	if err != nil || result.Task != p.Tasks[0] || p.Tasks[0].Status() != "done" || p.Tasks[1].Status() != "pending" {
		t.Fatalf("%+v %+v", result, err)
	}
}

func TestStartNotIdempotent(t *testing.T) {
	p := parse(t, `{"id":"a","status":"pending","files_scope":["a"],"extra":{"v":1}}`, "")
	extras := p.Tasks[0].Extras()
	if _, err := Start(p, "a", time.Time{}); err != nil {
		t.Fatal(err)
	}
	assertExtras(t, p.Tasks[0], extras)
	before := snapshot(t, p)
	if _, err := Start(p, "a", time.Now()); err == nil || err.Code != plan.CodeInvalidTransition || before != snapshot(t, p) {
		t.Fatalf("second start: %+v", err)
	}
}

func TestFailAttemptBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, attempts, status string
		wantAttempts           int
		escalate               bool
	}{
		{"one_below_limit", `,"attempts":2`, "blocked", 3, true},
		{"above_limit", `,"attempts":5`, "blocked", 6, true},
		{"missing_attempts", "", "pending", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parse(t, `{"id":"a","status":"running","tier":"low"`+tc.attempts+`}`, `,"max_attempts":3`)
			task := p.Tasks[0]
			result, err := Record(p, "a", Fail, "", false)
			if err != nil || result.Task != task || !result.Changed || result.Escalate != tc.escalate || task.Attempts() != tc.wantAttempts || task.Status() != tc.status {
				t.Fatalf("result=%+v error=%+v task=%s", result, err, snapshot(t, p))
			}
		})
	}
}
