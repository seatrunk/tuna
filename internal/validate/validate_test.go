package validate

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/seatrunk/tuna/internal/plan"
)

func task(id string) map[string]any {
	return map[string]any{"id": id, "status": "pending", "tier": "low", "files_scope": []string{id}, "verification": "go test -count=1"}
}

func parsed(t *testing.T, root any) *plan.Plan {
	t.Helper()
	raw, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func tasks(t *testing.T, values ...any) *plan.Plan {
	t.Helper()
	return parsed(t, map[string]any{"spec_id": "SPEC-001", "tasks": values})
}

func expect(t *testing.T, p *plan.Plan, code, id, fragment string) {
	t.Helper()
	got := Structural(p)
	if len(got) != 1 || got[0].Code != code || got[0].TaskID != id || !strings.Contains(got[0].Message, fragment) {
		t.Fatalf("got %+v, want one (%s, %q, containing %q)", got, code, id, fragment)
	}
}

func TestMissingField(t *testing.T) {
	for _, value := range []any{7, nil, true} {
		expect(t, parsed(t, map[string]any{"spec_id": value, "tasks": []any{}}), plan.CodeMissingField, "", "spec_id must be a string")
	}
	expect(t, parsed(t, map[string]any{"tasks": []any{}}), plan.CodeMissingField, "", "spec_id")
}
func TestDuplicateTaskID(t *testing.T) {
	a, b := task("A"), task("A")
	b["files_scope"] = []string{"B"}
	expect(t, tasks(t, a, b), plan.CodeDuplicateTaskID, "A", "duplicate task id: A")
}
func TestUnknownDependency(t *testing.T) {
	a := task("A")
	a["depends_on"] = []string{"missing", "missing"}
	expect(t, tasks(t, a), plan.CodeUnknownDependency, "A", "missing")
}
func TestInvalidStatus(t *testing.T) {
	a := task("A")
	a["status"] = "bad"
	expect(t, tasks(t, a), plan.CodeInvalidStatus, "A", "status")
}
func TestInvalidAttempts(t *testing.T) {
	for _, value := range []any{0, 5} {
		a := task("A")
		a["attempts"] = value
		if got := Structural(tasks(t, a)); len(got) != 0 {
			t.Fatalf("%v: %+v", value, got)
		}
	}
	for _, value := range []any{-1, 1.5, "1", nil} {
		a := task("A")
		a["attempts"] = value
		expect(t, tasks(t, a), plan.CodeInvalidAttempts, "A", "nonnegative integer")
	}
}
func TestInvalidMaxAttempts(t *testing.T) {
	for _, value := range []any{1, 3} {
		if got := Structural(parsed(t, map[string]any{"spec_id": "S", "tasks": []any{}, "max_attempts": value})); len(got) != 0 {
			t.Fatalf("%v: %+v", value, got)
		}
	}
	for _, value := range []any{0, -1, 1.5, "1", nil} {
		expect(t, parsed(t, map[string]any{"spec_id": "S", "tasks": []any{}, "max_attempts": value}), plan.CodeInvalidMaxAttempts, "", "max_attempts")
	}
}
func TestTaskMaxAttempts(t *testing.T) {
	for _, value := range []any{1, 3, 10} {
		a := task("A")
		a["max_attempts"] = value
		if got := Structural(tasks(t, a)); len(got) != 0 {
			t.Fatalf("%v: %+v", value, got)
		}
	}
	if got := Structural(tasks(t, task("A"))); len(got) != 0 {
		t.Fatalf("omitted: %+v", got)
	}
	for _, value := range []any{0, -1, 1.5, "x", "1", nil, true} {
		a := task("A")
		a["max_attempts"] = value
		expect(t, tasks(t, a), plan.CodeInvalidMaxAttempts, "A", "max_attempts must be an integer >= 1")
	}
	a, b, c := task("A"), task("B"), task("C")
	b["max_attempts"] = 0
	if got := Structural(tasks(t, a, b, c)); !reflect.DeepEqual(codes(got), []string{plan.CodeInvalidMaxAttempts + ":B"}) {
		t.Fatalf("%+v", got)
	}
	a = task("A")
	a["max_attempts"] = 0
	got := Structural(parsed(t, map[string]any{"spec_id": "S", "tasks": []any{a}, "max_attempts": 0}))
	if want := []string{plan.CodeInvalidMaxAttempts + ":", plan.CodeInvalidMaxAttempts + ":A"}; !reflect.DeepEqual(codes(got), want) {
		t.Fatalf("%+v", got)
	}
}
func TestInvalidTier(t *testing.T) {
	a := task("A")
	delete(a, "tier")
	expect(t, tasks(t, a), plan.CodeInvalidTier, "A", "tier")
}
func TestCycleDetected(t *testing.T) {
	a, b := task("A"), task("B")
	a["depends_on"] = []string{"B"}
	b["depends_on"] = []string{"A"}
	expect(t, tasks(t, a, b), plan.CodeCycleDetected, "A", "A -> B -> A")
}
func TestEmptyFilesScope(t *testing.T) {
	a := task("A")
	a["files_scope"] = []string{}
	expect(t, tasks(t, a), plan.CodeEmptyFilesScope, "A", "files_scope")
}
func TestInvalidPath(t *testing.T) {
	for _, value := range []any{"/absolute", "../escape", 7, nil} {
		a := task("A")
		a["files_scope"] = []any{value}
		expect(t, tasks(t, a), plan.CodeInvalidPath, "A", "invalid files_scope path")
	}
}
func TestScopeCollision(t *testing.T) {
	a, b := task("A"), task("B")
	a["files_scope"] = []string{"src/"}
	b["files_scope"] = []string{"src/a"}
	expect(t, tasks(t, a, b), plan.CodeScopeCollision, "A", "A (src/) and B (src/a)")
}
func TestInvalidVerification(t *testing.T) {
	a := task("A")
	delete(a, "verification")
	expect(t, tasks(t, a), plan.CodeInvalidVerification, "A", "must not be empty")
}
func TestDeterministicAllErrors(t *testing.T) {
	a, b := task("A"), task("B")
	a["depends_on"] = []string{"missing", "other"}
	a["status"] = "bad"
	a["attempts"] = -1
	a["tier"] = "bad"
	a["files_scope"] = []any{"/bad", 7, "shared"}
	a["verification"] = "TODO"
	b["files_scope"] = []string{"shared"}
	b["tier"] = "bad"
	b["verification"] = "echo ok"
	p := parsed(t, map[string]any{"tasks": []any{a, b, 7}, "max_attempts": 0})
	codes := []string{plan.CodeMissingField, plan.CodeInvalidMaxAttempts, plan.CodeUnknownDependency, plan.CodeUnknownDependency, plan.CodeInvalidStatus, plan.CodeInvalidAttempts, plan.CodeInvalidTier, plan.CodeInvalidPath, plan.CodeInvalidPath, plan.CodeScopeCollision, plan.CodeInvalidVerification, plan.CodeInvalidTier, plan.CodeInvalidVerification, plan.CodeMissingField}
	ids := []string{"", "", "A", "A", "A", "A", "A", "A", "A", "A", "A", "B", "B", ""}
	baseline := Structural(p)
	if len(baseline) != len(codes) {
		t.Fatalf("%+v", baseline)
	}
	for i, e := range baseline {
		if e.Code != codes[i] || e.TaskID != ids[i] {
			t.Fatalf("error %d: %+v", i, e)
		}
	}
	for i := 0; i < 10; i++ {
		if !reflect.DeepEqual(baseline, Structural(p)) {
			t.Fatal("unstable order")
		}
	}
}
func TestFieldShapes(t *testing.T) {
	for _, value := range []any{nil, 7, "bad"} {
		a := task("A")
		a["files_scope"] = value
		expect(t, tasks(t, a), plan.CodeMissingField, "A", "files_scope")
	}
	for _, value := range []any{7, "bad", map[string]any{}} {
		a := task("A")
		a["depends_on"] = value
		expect(t, tasks(t, a), plan.CodeMissingField, "A", "depends_on")
	}
	for _, value := range []any{nil, 7, map[string]any{"id": nil}} {
		expect(t, tasks(t, value), plan.CodeMissingField, "", "string id")
	}
	p := parsed(t, map[string]any{"spec_id": "S", "tasks": nil, "max_attempts": 0})
	expect(t, p, plan.CodeMissingField, "", "tasks")
	a := task("A")
	a["depends_on"] = nil
	if got := Structural(tasks(t, a)); got == nil || len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
func TestCycles(t *testing.T) {
	for _, tc := range []struct {
		deps  [][]string
		paths []string
	}{
		{[][]string{{"A"}}, []string{"A -> A"}},
		{[][]string{{"B"}, {"C"}, {"A"}}, []string{"A -> B -> C -> A"}},
		{[][]string{{"B"}, {"A"}, {"D"}, {"C"}}, []string{"A -> B -> A", "C -> D -> C"}},
		{[][]string{{"B", "C"}, {"A", "C"}, {"A"}}, []string{"A -> B -> A"}},
	} {
		values := []any{}
		for i, deps := range tc.deps {
			a := task(string(rune('A' + i)))
			a["depends_on"] = deps
			values = append(values, a)
		}
		got := Structural(tasks(t, values...))
		if len(got) != len(tc.paths) {
			t.Fatalf("%+v", got)
		}
		for i, path := range tc.paths {
			if got[i].Code != plan.CodeCycleDetected || !strings.Contains(got[i].Message, path) {
				t.Fatalf("%+v", got)
			}
		}
	}
}
func TestAncestors(t *testing.T) {
	a, b, c, d := task("A"), task("B"), task("C"), task("D")
	a["depends_on"] = []string{"C", "B"}
	b["depends_on"] = []string{"C", "missing"}
	c["depends_on"] = []string{"A"}
	p := tasks(t, a, b, c, d)
	if got := Ancestors(p, 0); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatal(got)
	}
	if got := Ancestors(p, 3); got == nil || len(got) != 0 {
		t.Fatal(got)
	}
	for _, i := range []int{-1, 4} {
		if len(Ancestors(p, i)) != 0 {
			t.Fatal(i)
		}
	}
	got := Structural(p)
	if len(got) != 2 || got[0].Code != plan.CodeCycleDetected || got[1].Code != plan.CodeUnknownDependency {
		t.Fatalf("%+v", got)
	}
}
func TestCollisionRelations(t *testing.T) {
	for _, mode := range []string{"siblings", "ancestor", "done", "invalid status"} {
		a, b, c := task("A"), task("B"), task("C")
		a["files_scope"] = []string{"shared/"}
		b["files_scope"] = []string{"shared/file"}
		a["depends_on"] = []string{"C"}
		b["depends_on"] = []string{"C"}
		switch mode {
		case "ancestor":
			c["depends_on"] = []string{"B"}
			delete(b, "depends_on")
		case "done":
			b["status"] = "done"
		case "invalid status":
			b["status"] = "bad"
		}
		got := Structural(tasks(t, a, b, c))
		count := 0
		for _, e := range got {
			if e.Code == plan.CodeScopeCollision {
				count++
			}
		}
		want := 0
		if mode == "siblings" || mode == "invalid status" {
			want = 1
		}
		if count != want {
			t.Fatalf("%s: %+v", mode, got)
		}
	}
}
func TestCollides(t *testing.T) {
	a, b := task("A"), task("B")
	a["files_scope"] = []any{"/bad", nil, "x//./", "y/"}
	b["files_scope"] = []string{"y/a", "x/b", "x/c"}
	p := tasks(t, a, b)
	x, y, ok := Collides(p.Tasks[0], p.Tasks[1])
	if !ok || x != "x/" || y != "x/b" {
		t.Fatalf("%q %q %v", x, y, ok)
	}
	if _, _, ok := Collides(p.Tasks[0], nil); ok {
		t.Fatal("nil collision")
	}
}
func TestDuplicateReferences(t *testing.T) {
	a, b, c := task("A"), task("A"), task("C")
	b["files_scope"] = []string{"B"}
	c["depends_on"] = []string{"A"}
	if got := Ancestors(tasks(t, a, b, c), 2); !reflect.DeepEqual(got, []int{0}) {
		t.Fatal(got)
	}
}
func TestLargePlan(t *testing.T) {
	values := make([]any, 1000)
	edges := 0
	for i := range values {
		a := task(fmt.Sprintf("T%d", i))
		deps := []string{}
		for j := i - 1; j >= 0 && len(deps) < 2; j-- {
			deps = append(deps, fmt.Sprintf("T%d", j))
			edges++
		}
		if i >= 3 && i < 6 {
			deps = append(deps, "T0")
			edges++
		}
		a["depends_on"] = deps
		values[i] = a
	}
	if edges != 2000 {
		t.Fatal(edges)
	}
	p := tasks(t, values...)
	start := time.Now()
	got := Structural(p)
	elapsed := time.Since(start)
	t.Logf("1000 tasks, %d edges: %s", edges, elapsed)
	if elapsed >= time.Second || len(got) != 0 {
		t.Fatalf("%s: %+v", elapsed, got)
	}
}
func TestCycleTerminates(t *testing.T) {
	a, b, c, d := task("A"), task("B"), task("C"), task("D")
	a["depends_on"] = []string{"B"}
	b["depends_on"] = []string{"A"}
	c["files_scope"] = []string{"shared/"}
	d["files_scope"] = []string{"shared/file"}
	p := tasks(t, a, b, c, d)
	start := time.Now()
	got := Structural(p)
	elapsed := time.Since(start)
	t.Logf("cyclic plan: %s", elapsed)
	if elapsed >= time.Second || len(got) != 2 || got[0].Code != plan.CodeCycleDetected || !strings.Contains(got[0].Message, "A -> B -> A") || got[1].Code != plan.CodeScopeCollision {
		t.Fatalf("%s: %+v", elapsed, got)
	}
}

func codes(errs []plan.Error) []string {
	result := []string{}
	for _, e := range errs {
		result = append(result, e.Code+":"+e.TaskID)
	}
	return result
}

func TestDependsOnEntries(t *testing.T) {
	for _, value := range []any{[]any{"B", 1}, []any{nil}, []any{[]any{}}} {
		a, b := task("A"), task("B")
		a["depends_on"] = value
		b["depends_on"] = []string{"A"}
		b["files_scope"] = []string{"A"}
		expect(t, tasks(t, a, b), plan.CodeMissingField, "A", "depends_on entries must be strings")
	}
	a, b := task("A"), task("B")
	a["depends_on"] = []any{"B", 1}
	a["files_scope"] = []string{"shared"}
	b["files_scope"] = []string{"shared"}
	got := Structural(tasks(t, a, b))
	if want := []string{plan.CodeMissingField + ":A", plan.CodeScopeCollision + ":A"}; !reflect.DeepEqual(codes(got), want) {
		t.Fatalf("%+v", got)
	}
	p := tasks(t, a, b)
	if got := Ancestors(p, 0); len(got) != 0 {
		t.Fatal(got)
	}
	if len(p.Tasks[0].DependsOn()) != 0 {
		t.Fatal("plan sees dependencies")
	}
}

func TestEmptyID(t *testing.T) {
	a := task("")
	b := task("")
	expect(t, tasks(t, a), plan.CodeMissingField, "", "non-empty string id")
	got := Structural(tasks(t, a, b))
	if want := []string{plan.CodeMissingField + ":", plan.CodeMissingField + ":"}; !reflect.DeepEqual(codes(got), want) {
		t.Fatalf("%+v", got)
	}
}

func TestStatusShapes(t *testing.T) {
	missing := task("A")
	delete(missing, "status")
	expect(t, tasks(t, missing), plan.CodeInvalidStatus, "A", "status")
	for _, value := range []any{7, nil, []string{"done"}, "DONE"} {
		a := task("A")
		a["status"] = value
		expect(t, tasks(t, a), plan.CodeInvalidStatus, "A", "status")
	}
}

func TestCycleComponents(t *testing.T) {
	x, b, a := task("X"), task("B"), task("A")
	b["depends_on"] = []string{"A"}
	a["depends_on"] = []string{"B"}
	got := Structural(tasks(t, x, b, a))
	if len(got) != 1 || got[0].Code != plan.CodeCycleDetected || got[0].TaskID != "B" || !strings.HasSuffix(got[0].Message, "B -> A -> B") {
		t.Fatalf("%+v", got)
	}
	values := []any{}
	for i := 0; i < 12; i++ {
		c := task(fmt.Sprintf("T%d", i))
		deps := []string{}
		for j := 0; j < 12; j++ {
			deps = append(deps, fmt.Sprintf("T%d", j))
		}
		c["depends_on"] = deps
		values = append(values, c)
	}
	start := time.Now()
	got = Structural(tasks(t, values...))
	elapsed := time.Since(start)
	count := 0
	for _, e := range got {
		if e.Code == plan.CodeCycleDetected {
			count++
			if e.TaskID != "T0" || e.Message != "dependency cycle: T0 -> T0" {
				t.Fatalf("%+v", e)
			}
		}
	}
	if count != 1 || elapsed >= time.Second {
		t.Fatalf("%d cycles in %s", count, elapsed)
	}
	p, q, r := task("P"), task("Q"), task("R")
	p["depends_on"] = []string{"Q"}
	q["depends_on"] = []string{"R"}
	r["depends_on"] = []string{"P", "Q"}
	got = Structural(tasks(t, p, q, r))
	if len(got) != 1 || got[0].TaskID != "P" || !strings.HasSuffix(got[0].Message, "P -> Q -> R -> P") {
		t.Fatalf("%+v", got)
	}
}

func TestOrderFullRules(t *testing.T) {
	a, dup, b, c, d := task("A"), task("A"), task("B"), task("C"), task("D")
	a["files_scope"] = []string{"s/"}
	dup["files_scope"] = []string{}
	dup["depends_on"] = 7
	dup["tier"] = "bad"
	b["depends_on"] = []string{"B"}
	b["tier"] = "bad"
	b["files_scope"] = []string{}
	c["files_scope"] = []string{"s/x"}
	d["files_scope"] = []string{"s/y"}
	d["verification"] = "TODO"
	got := Structural(tasks(t, a, dup, b, c, d))
	want := []string{
		plan.CodeScopeCollision + ":A",
		plan.CodeScopeCollision + ":A",
		plan.CodeDuplicateTaskID + ":A",
		plan.CodeMissingField + ":A",
		plan.CodeInvalidTier + ":A",
		plan.CodeEmptyFilesScope + ":A",
		plan.CodeInvalidTier + ":B",
		plan.CodeCycleDetected + ":B",
		plan.CodeEmptyFilesScope + ":B",
		plan.CodeInvalidVerification + ":D",
	}
	if !reflect.DeepEqual(codes(got), want) {
		t.Fatalf("%v", codes(got))
	}
	if !strings.Contains(got[0].Message, "(s/x)") || !strings.Contains(got[1].Message, "(s/y)") {
		t.Fatalf("%+v", got[:2])
	}
}

func TestCollisionOrderingAndRelations(t *testing.T) {
	a, b := task("A"), task("B")
	a["files_scope"] = []string{"shared/"}
	b["files_scope"] = []string{"shared/x"}
	b["depends_on"] = []string{"A"}
	if got := Structural(tasks(t, a, b)); len(got) != 0 {
		t.Fatalf("ancestor with smaller index: %+v", got)
	}
	a, b = task("A"), task("B")
	a["files_scope"] = []string{"shared/"}
	b["files_scope"] = []string{"shared/x"}
	a["status"] = "done"
	if got := Structural(tasks(t, a, b)); len(got) != 0 {
		t.Fatalf("done first: %+v", got)
	}
	a["status"] = "pending"
	b["status"] = "done"
	if got := Structural(tasks(t, a, b)); len(got) != 0 {
		t.Fatalf("done second: %+v", got)
	}
	a, b = task("A"), task("B")
	a["files_scope"] = []string{"/bad"}
	b["files_scope"] = []string{"/bad"}
	got := Structural(tasks(t, a, b))
	if want := []string{plan.CodeInvalidPath + ":A", plan.CodeInvalidPath + ":B"}; !reflect.DeepEqual(codes(got), want) {
		t.Fatalf("%+v", got)
	}
	a, b = task("A"), task("B")
	a["files_scope"] = []string{"p/", "q", "q/z/"}
	b["files_scope"] = []string{"z", "q/z/w", "q"}
	got = Structural(tasks(t, a, b))
	if len(got) != 1 || !strings.HasSuffix(got[0].Message, "A (q) and B (q)") {
		t.Fatalf("%+v", got)
	}
}

func randomPlan(t *testing.T, rng *rand.Rand, n, pathsPer, edgesPer, spread int, acyclic bool) *plan.Plan {
	values := make([]any, n)
	for i := range values {
		a := task(fmt.Sprintf("T%d", i))
		list := []string{}
		for k := 0; k < pathsPer; k++ {
			switch rng.Intn(5) {
			case 0:
				list = append(list, fmt.Sprintf("d%d/", rng.Intn(spread)))
			case 4:
				list = append(list, fmt.Sprintf("d%d/f%d/nested/", rng.Intn(spread), rng.Intn(5)))
			case 1:
				list = append(list, fmt.Sprintf("d%d/f%d", rng.Intn(spread), rng.Intn(5)))
			default:
				list = append(list, fmt.Sprintf("d%d/f%d.go", rng.Intn(400), rng.Intn(1000)))
			}
		}
		a["files_scope"] = list
		deps := []string{}
		for k := 0; k < edgesPer; k++ {
			j := rng.Intn(n)
			if acyclic {
				if i == 0 {
					break
				}
				j = rng.Intn(i)
			}
			deps = append(deps, fmt.Sprintf("T%d", j))
		}
		a["depends_on"] = deps
		if rng.Intn(5) == 0 {
			a["status"] = "done"
		}
		values[i] = a
	}
	return tasks(t, values...)
}

func TestCollisionsMatchBruteForce(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 20; round++ {
		p := randomPlan(t, rng, 40, 4, 1, 20, round%2 == 0)
		want := []string{}
		ancestors := make([]map[int]bool, len(p.Tasks))
		for i := range p.Tasks {
			ancestors[i] = map[int]bool{}
			for _, k := range Ancestors(p, i) {
				ancestors[i][k] = true
			}
		}
		for i, a := range p.Tasks {
			for j := i + 1; j < len(p.Tasks); j++ {
				b := p.Tasks[j]
				if a.Status() == "done" || b.Status() == "done" {
					continue
				}
				if x, y, ok := Collides(a, b); ok && !ancestors[i][j] && !ancestors[j][i] {
					want = append(want, fmt.Sprintf("%s (%s) and %s (%s)", a.ID(), x, b.ID(), y))
				}
			}
		}
		got := []string{}
		for _, e := range Structural(p) {
			if e.Code == plan.CodeScopeCollision {
				got = append(got, strings.TrimPrefix(e.Message, "scope collision: "))
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d:\n got %v\nwant %v", round, got, want)
		}
	}
}

func assertEdges(t *testing.T, p *plan.Plan, want int) {
	t.Helper()
	seen := make(map[[2]string]bool)
	count := 0
	for _, a := range p.Tasks {
		for _, dep := range a.DependsOn() {
			count++
			seen[[2]string{a.ID(), dep}] = true
		}
	}
	if count != want || len(seen) != want {
		t.Fatalf("edges: raw=%d distinct=%d want=%d", count, len(seen), want)
	}
}

func TestLargePlanManyPaths(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	base := randomPlan(t, rng, 1000, 10, 0, 3000, true)
	values := make([]any, 1000)
	for i := range values {
		a := task(fmt.Sprintf("T%d", i))
		a["files_scope"] = paths(base.Tasks[i])
		deps := []string{}
		seen := make(map[int]bool)
		want := 2
		if i < 2 {
			want = i
		} else if i >= 3 && i < 6 {
			want = 3
		}
		for len(deps) < want {
			j := rng.Intn(i)
			if !seen[j] {
				seen[j] = true
				deps = append(deps, fmt.Sprintf("T%d", j))
			}
		}
		a["depends_on"] = deps
		values[i] = a
	}
	p := tasks(t, values...)
	assertEdges(t, p, 2000)
	for _, a := range p.Tasks {
		if a.Status() != "pending" {
			t.Fatal("expected all tasks pending")
		}
	}
	start := time.Now()
	got := Structural(p)
	elapsed := time.Since(start)
	t.Logf("1000 pending tasks x 10 paths, 2000 distinct edges: %s, %d errors", elapsed, len(got))
	for _, e := range got {
		if e.Code != plan.CodeScopeCollision {
			t.Fatalf("%+v", e)
		}
	}
	if elapsed >= time.Second {
		t.Fatal(elapsed)
	}
}

func TestLargePlanNestedRelated(t *testing.T) {
	values := make([]any, 1000)
	for i := range values {
		a := task(fmt.Sprintf("T%d", i))
		deps := []string{}
		for j := i - 1; j >= 0 && len(deps) < 2; j-- {
			deps = append(deps, fmt.Sprintf("T%d", j))
		}
		if i >= 3 && i < 6 {
			deps = append(deps, "T0")
		}
		a["depends_on"] = deps
		list := make([]string, 10)
		for k := range list {
			list[k] = strings.Repeat("nested/", k+1)
		}
		a["files_scope"] = list
		values[i] = a
	}
	p := tasks(t, values...)
	assertEdges(t, p, 2000)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	got := Structural(p)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("1000 pending related tasks x 10 nested directories, 2000 distinct edges: %s, %d errors, %d bytes (%.2f MiB) allocated", elapsed, len(got), allocated, float64(allocated)/(1<<20))
	if len(got) != 0 || elapsed >= time.Second || allocated >= 200<<20 {
		t.Fatalf("%s, %d bytes: %+v", elapsed, allocated, got)
	}
}
