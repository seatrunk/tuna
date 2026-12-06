package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/seatrunk/tuna/internal/check"
	"github.com/seatrunk/tuna/internal/plan"
)

func eligible(t *plan.Task) bool {
	return t != nil && t.IsObject() && t.Field("id").Valid && t.ID() != ""
}

func graph(p *plan.Plan) (map[string]int, [][]int) {
	first := make(map[string]int)
	edges := make([][]int, len(p.Tasks))
	for i, t := range p.Tasks {
		if eligible(t) {
			if _, ok := first[t.ID()]; !ok {
				first[t.ID()] = i
			}
		}
	}
	for i, t := range p.Tasks {
		if !eligible(t) {
			continue
		}
		seen := make(map[int]bool)
		for _, id := range t.DependsOn() {
			if j, ok := first[id]; ok && !seen[j] {
				edges[i] = append(edges[i], j)
				seen[j] = true
			}
		}
	}
	return first, edges
}

func array(f plan.Field) ([]json.RawMessage, bool) {
	raw := bytes.TrimSpace(f.Raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var entries []json.RawMessage
	err := json.Unmarshal(raw, &entries)
	return entries, err == nil
}

func stringEntry(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	var s string
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	err := json.Unmarshal(raw, &s)
	return s, err == nil
}

func reach(edges [][]int, start int) []bool {
	visited := make([]bool, len(edges))
	visited[start] = true
	stack := []int{start}
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, w := range edges[v] {
			if !visited[w] {
				visited[w] = true
				stack = append(stack, w)
			}
		}
	}
	visited[start] = false
	return visited
}

func Ancestors(p *plan.Plan, index int) []int {
	result := []int{}
	if p == nil || index < 0 || index >= len(p.Tasks) {
		return result
	}
	_, edges := graph(p)
	for i, yes := range reach(edges, index) {
		if yes {
			result = append(result, i)
		}
	}
	return result
}

func paths(t *plan.Task) []string {
	result := []string{}
	if t == nil {
		return result
	}
	entries, _ := array(t.Field("files_scope"))
	for _, raw := range entries {
		if s, ok := stringEntry(raw); ok {
			if normalized, valid := check.NormalizePath(s); valid {
				result = append(result, normalized)
			}
		}
	}
	return result
}

func overlap(a, b []string) (string, string, bool) {
	for _, x := range a {
		for _, y := range b {
			if check.Overlaps(x, y) {
				return x, y, true
			}
		}
	}
	return "", "", false
}

func Collides(a, b *plan.Task) (pathA, pathB string, ok bool) {
	return overlap(paths(a), paths(b))
}

type components struct {
	edges   [][]int
	index   []int
	low     []int
	onStack []bool
	stack   []int
	counter int
	found   [][]int
}

func (c *components) visit(v int) {
	c.counter++
	c.index[v] = c.counter
	c.low[v] = c.counter
	c.stack = append(c.stack, v)
	c.onStack[v] = true
	for _, w := range c.edges[v] {
		if c.index[w] == 0 {
			c.visit(w)
			if c.low[w] < c.low[v] {
				c.low[v] = c.low[w]
			}
		} else if c.onStack[w] && c.index[w] < c.low[v] {
			c.low[v] = c.index[w]
		}
	}
	if c.low[v] != c.index[v] {
		return
	}
	var members []int
	for {
		w := c.stack[len(c.stack)-1]
		c.stack = c.stack[:len(c.stack)-1]
		c.onStack[w] = false
		members = append(members, w)
		if w == v {
			break
		}
	}
	if len(members) > 1 {
		c.found = append(c.found, members)
		return
	}
	for _, w := range c.edges[v] {
		if w == v {
			c.found = append(c.found, members)
			return
		}
	}
}

func cycles(p *plan.Plan, edges [][]int) map[int]string {
	n := len(edges)
	c := &components{edges: edges, index: make([]int, n), low: make([]int, n), onStack: make([]bool, n)}
	for v := 0; v < n; v++ {
		if c.index[v] == 0 {
			c.visit(v)
		}
	}
	component := make([]int, n)
	for k, members := range c.found {
		for _, v := range members {
			component[v] = k + 1
		}
	}
	visited := make([]bool, n)
	parent := make([]int, n)
	result := make(map[int]string, len(c.found))
	for k, members := range c.found {
		start := members[0]
		for _, v := range members {
			if v < start {
				start = v
			}
		}
		visited[start] = true
		queue := []int{start}
		closing := -1
		for head := 0; head < len(queue) && closing < 0; head++ {
			v := queue[head]
			for _, w := range edges[v] {
				if w == start {
					closing = v
					break
				}
				if component[w] == k+1 && !visited[w] {
					visited[w] = true
					parent[w] = v
					queue = append(queue, w)
				}
			}
		}
		var reversed []int
		for v := closing; v != start; v = parent[v] {
			reversed = append(reversed, v)
		}
		names := []string{p.Tasks[start].ID()}
		for i := len(reversed) - 1; i >= 0; i-- {
			names = append(names, p.Tasks[reversed[i]].ID())
		}
		names = append(names, p.Tasks[start].ID())
		result[start] = strings.Join(names, " -> ")
	}
	return result
}

type entry struct {
	path string
	task int
	slot int
}

type hit struct {
	other int
	slotA int
	slotB int
}

func collisions(scopes [][]string, active []bool, related func(int, int) bool) [][]hit {
	candidates := make([]bool, len(scopes))
	for i := range scopes {
		if !active[i] || len(scopes[i]) == 0 {
			continue
		}
		for j := i + 1; j < len(scopes); j++ {
			if active[j] && len(scopes[j]) > 0 && !related(i, j) {
				candidates[i], candidates[j] = true, true
			}
		}
	}
	var entries []entry
	for i, list := range scopes {
		if !candidates[i] {
			continue
		}
		for slot, path := range list {
			entries = append(entries, entry{path, i, slot})
		}
	}
	sort.Slice(entries, func(a, b int) bool {
		x, y := entries[a], entries[b]
		if x.path != y.path {
			return x.path < y.path
		}
		if x.task != y.task {
			return x.task < y.task
		}
		return x.slot < y.slot
	})
	hits := make([][]hit, len(scopes))
	positions := make([]map[int]int, len(scopes))
	for k, e := range entries {
		dir := check.IsDir(e.path)
		for m := k + 1; m < len(entries); m++ {
			f := entries[m]
			if dir && !strings.HasPrefix(f.path, e.path) || !dir && f.path != e.path {
				break
			}
			if e.task == f.task || related(e.task, f.task) {
				continue
			}
			a, b := e, f
			if a.task > b.task {
				a, b = b, a
			}
			if positions[a.task] == nil {
				positions[a.task] = make(map[int]int)
			}
			if pos, ok := positions[a.task][b.task]; ok {
				h := &hits[a.task][pos]
				if a.slot < h.slotA || a.slot == h.slotA && b.slot < h.slotB {
					h.slotA, h.slotB = a.slot, b.slot
				}
			} else {
				positions[a.task][b.task] = len(hits[a.task])
				hits[a.task] = append(hits[a.task], hit{b.task, a.slot, b.slot})
			}
		}
	}
	for _, row := range hits {
		sort.Slice(row, func(i, j int) bool { return row[i].other < row[j].other })
	}
	return hits
}

func Structural(p *plan.Plan) []plan.Error {
	errors := []plan.Error{}
	add := func(code, id, message string) {
		errors = append(errors, plan.Error{Code: code, TaskID: id, Message: message})
	}
	if p == nil {
		add(plan.CodeMissingField, "", "tasks must be an array")
		return errors
	}
	if !p.Field("spec_id").Valid {
		add(plan.CodeMissingField, "", "spec_id must be a string")
	}
	if !p.Field("tasks").Valid {
		add(plan.CodeMissingField, "", "tasks must be an array")
		return errors
	}
	if f := p.Field("max_attempts"); f.Present && !f.Valid {
		add(plan.CodeInvalidMaxAttempts, "", "max_attempts must be an integer >= 1")
	}
	first, edges := graph(p)
	cyclePaths := cycles(p, edges)
	n := len(p.Tasks)
	scopes := make([][]string, n)
	active := make([]bool, n)
	for i, t := range p.Tasks {
		if eligible(t) {
			scopes[i] = paths(t)
			active[i] = t.Status() != "done"
		}
	}
	reached := make([][]bool, n)
	for i := range reached {
		if active[i] {
			reached[i] = reach(edges, i)
		}
	}
	related := func(i, j int) bool {
		return reached[i][j] || reached[j][i]
	}
	hits := collisions(scopes, active, related)
	for i, t := range p.Tasks {
		if !eligible(t) {
			add(plan.CodeMissingField, "", "task must be an object with a non-empty string id")
			continue
		}
		id := t.ID()
		if first[id] != i {
			add(plan.CodeDuplicateTaskID, id, "duplicate task id: "+id)
		}
		unknown := make(map[string]bool)
		for _, dep := range t.DependsOn() {
			if _, ok := first[dep]; !ok && !unknown[dep] {
				add(plan.CodeUnknownDependency, id, "unknown dependency: "+dep)
				unknown[dep] = true
			}
		}
		if !t.Field("status").Valid {
			add(plan.CodeInvalidStatus, id, "status must be pending, running, in_review, done or blocked")
		}
		if f := t.Field("attempts"); f.Present && !f.Valid {
			add(plan.CodeInvalidAttempts, id, "attempts must be a nonnegative integer")
		}
		if f := t.Field("max_attempts"); f.Present && !f.Valid {
			add(plan.CodeInvalidMaxAttempts, id, "max_attempts must be an integer >= 1")
		}
		if f := t.Field("depends_on"); f.Present && !f.Valid {
			if _, isArray := array(f); isArray {
				add(plan.CodeMissingField, id, "depends_on entries must be strings")
			} else {
				add(plan.CodeMissingField, id, "depends_on must be an array or null")
			}
		}
		if !t.Field("tier").Valid {
			add(plan.CodeInvalidTier, id, "tier must be low, medium or high")
		}
		if path, ok := cyclePaths[i]; ok {
			add(plan.CodeCycleDetected, id, "dependency cycle: "+path)
		}
		entries, ok := array(t.Field("files_scope"))
		if !ok {
			add(plan.CodeMissingField, id, "files_scope must be an array")
		} else if len(entries) == 0 {
			add(plan.CodeEmptyFilesScope, id, "files_scope must not be empty")
		} else {
			for _, raw := range entries {
				s, isString := stringEntry(raw)
				_, normalized := check.NormalizePath(s)
				if !isString || !normalized {
					add(plan.CodeInvalidPath, id, fmt.Sprintf("invalid files_scope path: %s", raw))
				}
			}
		}
		for _, h := range hits[i] {
			add(plan.CodeScopeCollision, id, fmt.Sprintf("scope collision: %s (%s) and %s (%s)", id, scopes[i][h.slotA], p.Tasks[h.other].ID(), scopes[h.other][h.slotB]))
		}
		if ok, reason := check.ValidVerification(t.Verification()); !ok {
			add(plan.CodeInvalidVerification, id, reason)
		}
	}
	return errors
}
