package state

import (
	"fmt"
	"strings"
	"time"

	"github.com/seatrunk/tuna/internal/check"
	"github.com/seatrunk/tuna/internal/plan"
)

type Kind int

const (
	Review Kind = iota
	Success
	Fail
	Block
)

type Result struct {
	Task     *plan.Task
	Escalate bool
	Changed  bool
}

func find(p *plan.Plan, id string) *plan.Task {
	for _, task := range p.Tasks {
		if task.ID() == id {
			return task
		}
	}
	return nil
}

func failure(code, id, message string) *plan.Error {
	return &plan.Error{Code: code, TaskID: id, Message: fmt.Sprintf("task %q: %s", id, message)}
}

func Start(p *plan.Plan, id string, now time.Time) (*plan.Task, *plan.Error) {
	task := find(p, id)
	if task == nil {
		return nil, failure(plan.CodeTaskNotFound, id, "not found")
	}
	if task.Status() != "pending" {
		return nil, failure(plan.CodeInvalidTransition, id, fmt.Sprintf("cannot start from status %q", task.Status()))
	}
	var unmet []string
	for _, depID := range task.DependsOn() {
		dep := find(p, depID)
		if dep == nil || dep.Status() != "done" {
			unmet = append(unmet, fmt.Sprintf("%q", depID))
		}
	}
	if len(unmet) > 0 {
		return nil, failure(plan.CodeUnmetDependencies, id, "dependencies not done: "+strings.Join(unmet, ", "))
	}
	for _, other := range p.Tasks {
		if other == task || (other.Status() != "running" && other.Status() != "in_review") {
			continue
		}
		for _, rawA := range task.FilesScope() {
			a, valid := check.NormalizePath(rawA)
			if !valid {
				continue
			}
			for _, rawB := range other.FilesScope() {
				b, valid := check.NormalizePath(rawB)
				if valid && check.Overlaps(a, b) {
					return nil, failure(plan.CodeScopeCollision, id, fmt.Sprintf("scope %q collides with task %q scope %q", a, other.ID(), b))
				}
			}
		}
	}
	task.SetStatus("running")
	task.SetStartedAt(now)
	return task, nil
}

func Record(p *plan.Plan, id string, kind Kind, reason string, hasReason bool) (Result, *plan.Error) {
	task := find(p, id)
	if task == nil {
		return Result{}, failure(plan.CodeTaskNotFound, id, "not found")
	}
	status := task.Status()
	result := Result{Task: task}
	switch kind {
	case Review:
		if status == "in_review" {
			return result, nil
		}
		if status == "running" {
			task.SetStatus("in_review")
			result.Changed = true
			return result, nil
		}
	case Success:
		if status == "done" {
			return result, nil
		}
		if status == "running" || status == "in_review" {
			task.SetStatus("done")
			result.Changed = true
			return result, nil
		}
	case Block:
		if status == "blocked" {
			result.Escalate = true
			return result, nil
		}
		if status == "pending" || status == "running" || status == "in_review" {
			task.SetStatus("blocked")
			task.SetBlockedReason(reason)
			task.RemoveStartedAt()
			result.Escalate = true
			result.Changed = true
			return result, nil
		}
	case Fail:
		if status == "running" || status == "in_review" {
			attempts := task.Attempts() + 1
			task.SetAttempts(attempts)
			switch task.Tier() {
			case "low":
				task.SetTier("medium")
			case "medium":
				task.SetTier("high")
			}
			task.RemoveStartedAt()
			if hasReason {
				task.SetLastError(reason)
			}
			result.Escalate = attempts >= task.MaxAttempts(p)
			if result.Escalate {
				task.SetStatus("blocked")
				blockedReason := "max_attempts reached"
				if hasReason {
					blockedReason = reason
				}
				task.SetBlockedReason(blockedReason)
			} else {
				task.SetStatus("pending")
			}
			result.Changed = true
			return result, nil
		}
	}
	return Result{}, failure(plan.CodeInvalidTransition, id, fmt.Sprintf("cannot record kind %d from status %q", kind, status))
}

func Reopen(p *plan.Plan, id, reason string, extraAttempts int, hasExtra bool, now time.Time) (Result, *plan.Error, error) {
	task := find(p, id)
	if task == nil {
		return Result{}, failure(plan.CodeTaskNotFound, id, "not found"), nil
	}
	status := task.Status()
	if status != "blocked" {
		return Result{}, failure(plan.CodeInvalidTransition, id, fmt.Sprintf("cannot reopen from status %q", status)), nil
	}
	limit := task.MaxAttempts(p)
	attempts := task.Attempts()
	extra := 0
	newMax := 0
	updateMax := false
	if !hasExtra {
		if attempts >= limit {
			extra = 1
			newMax = attempts + 1
			updateMax = true
		}
	} else {
		extra = extraAttempts
		base := limit
		if attempts > base {
			base = attempts
		}
		newMax = base + extra
		updateMax = true
	}
	prevBlocked := task.BlockedReason()
	entry := plan.ReopenEntry{
		At:                    now.UTC().Truncate(time.Second).Format(time.RFC3339),
		Reason:                reason,
		PreviousBlockedReason: prevBlocked,
		ExtraAttempts:         extra,
	}
	if err := task.AppendReopenHistory(entry); err != nil {
		return Result{}, nil, err
	}
	task.SetStatus("pending")
	task.RemoveBlockedReason()
	task.RemoveStartedAt()
	if updateMax {
		task.SetMaxAttempts(newMax)
	}
	return Result{Task: task, Changed: true, Escalate: false}, nil, nil
}
