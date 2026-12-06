package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/seatrunk/tuna/internal/lock"
	"github.com/seatrunk/tuna/internal/plan"
	"github.com/seatrunk/tuna/internal/state"
)

func writeCommand(command string, o options, stdout, stderr io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 2 }
	result := envelope{OK: true, Command: command, Errors: []plan.Error{}}
	emit := func(domain *plan.Error) int {
		code := 0
		if domain != nil {
			result.OK = false
			result.Data = nil
			result.Errors = append(result.Errors, *domain)
			code = 1
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(result); err != nil {
			return fail(err)
		}
		return code
	}
	f, err := openRegular(o.tasks)
	if err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		return fail(err)
	}
	guard, err := lock.Acquire(filepath.Join(filepath.Dir(o.tasks), "tasks.lock"))
	if errors.Is(err, lock.ErrTimeout) {
		return emit(&plan.Error{Code: plan.CodeLockTimeout, Message: err.Error()})
	}
	if err != nil {
		return fail(err)
	}
	defer guard.Close()
	raw, err := readRegular(o.tasks)
	if err != nil {
		return fail(err)
	}
	p, err := plan.Parse(raw)
	if err != nil {
		return fail(err)
	}
	var task *plan.Task
	var domain *plan.Error
	changed, escalate := true, false
	if command == "start" {
		task, domain = state.Start(p, o.positionals[0], time.Now().UTC().Truncate(time.Second))
	} else if o.kinds[0] == "--reopen" {
		var reopened state.Result
		var reopenErr error
		reopened, domain, reopenErr = state.Reopen(p, o.positionals[0], o.reason, o.extraAttempts, o.hasExtraAttempts, time.Now().UTC().Truncate(time.Second))
		if reopenErr != nil {
			return fail(reopenErr)
		}
		task, changed, escalate = reopened.Task, reopened.Changed, reopened.Escalate
	} else {
		kind := map[string]state.Kind{"--review": state.Review, "--success": state.Success, "--fail": state.Fail, "--block": state.Block}[o.kinds[0]]
		var r state.Result
		r, domain = state.Record(p, o.positionals[0], kind, o.reason, o.hasReason)
		task, changed, escalate = r.Task, r.Changed, r.Escalate
	}
	if domain != nil {
		return emit(domain)
	}
	data, err := task.JSON()
	if err != nil {
		return fail(err)
	}
	if command == "record" && (o.kinds[0] == "--fail" || o.kinds[0] == "--block") {
		data, err = withEscalate(data, escalate)
		if err != nil {
			return fail(err)
		}
	}
	if changed {
		raw, err := plan.Marshal(p)
		if err != nil {
			return fail(err)
		}
		if err := plan.WriteFileAtomic(o.tasks, raw); err != nil {
			return fail(err)
		}
	}
	result.Data = json.RawMessage(data)
	return emit(nil)
}

func withEscalate(raw []byte, escalate bool) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	result := []byte{'{'}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if key == "escalate" {
			continue
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		result = append(result, name...)
		result = append(result, ':')
		result = append(result, value...)
		result = append(result, ',')
	}
	return append(result, []byte(fmt.Sprintf("\"escalate\":%t}", escalate))...), nil
}
