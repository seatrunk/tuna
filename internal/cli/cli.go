package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/seatrunk/tuna/internal/plan"
	"github.com/seatrunk/tuna/internal/retry"
	"github.com/seatrunk/tuna/internal/spec"
	"github.com/seatrunk/tuna/internal/validate"
	"github.com/seatrunk/tuna/internal/version"
)

type options struct {
	spec             string
	tasks            string
	positionals      []string
	kinds            []string
	reason           string
	hasReason        bool
	extraAttempts    int
	hasExtraAttempts bool
}

const maxExtraAttempts = 1_000_000

func positiveInt(value string) (int, error) {
	if value == "" {
		return 0, fmt.Errorf("empty integer")
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return 0, fmt.Errorf("not a digit: %q", value)
		}
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("not a positive integer: %q", value)
	}
	if n > maxExtraAttempts {
		return 0, fmt.Errorf("integer exceeds %d: %q", maxExtraAttempts, value)
	}
	return n, nil
}

func parseOptions(args []string) (options, error) {
	return parseOptionsWithRoot(args, "")
}

func parseOptionsWithRoot(args []string, root string) (options, error) {
	o := options{}
	values := make(map[string]string)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			o.positionals = append(o.positionals, arg)
			continue
		}
		name, value, equal := strings.Cut(arg, "=")
		switch name {
		case "--review", "--success", "--fail", "--block", "--reopen":
			if equal {
				return o, fmt.Errorf("unexpected value for %s", name)
			}
			o.kinds = append(o.kinds, name)
			continue
		case "--slug", "--root", "--spec", "--tasks", "--reason", "--extra-attempts":
		default:
			return o, fmt.Errorf("unknown flag: %s", name)
		}
		if !equal {
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "--") {
				return o, fmt.Errorf("missing value for %s", name)
			}
			i++
			value = args[i]
		}
		if name == "--extra-attempts" {
			n, err := positiveInt(value)
			if err != nil {
				return o, fmt.Errorf("invalid value for %s: %q", name, value)
			}
			o.extraAttempts, o.hasExtraAttempts = n, true
			continue
		}
		values[name] = value
	}
	if strings.TrimSpace(root) == "" {
		root = ".agent-ops"
	}
	if value, present := values["--root"]; present {
		if strings.TrimSpace(value) == "" {
			return o, fmt.Errorf("--root must not be empty")
		}
		if _, present := values["--slug"]; !present {
			return o, fmt.Errorf("--root requires --slug")
		}
		root = value
	}
	if slug, present := values["--slug"]; present {
		if !regexp.MustCompile(`^[a-z0-9-]+$`).MatchString(slug) {
			return o, fmt.Errorf("invalid slug: %q", slug)
		}
		o.spec = filepath.Join(root, slug, "SPEC.md")
		o.tasks = filepath.Join(root, slug, "tasks.json")
	}
	if value, present := values["--spec"]; present {
		o.spec = value
	}
	if value, present := values["--tasks"]; present {
		o.tasks = value
	}
	o.reason, o.hasReason = values["--reason"]
	if o.tasks == "" {
		return o, fmt.Errorf("--tasks is required")
	}
	return o, nil
}

type envelope struct {
	OK      bool         `json:"ok"`
	Command string       `json:"command"`
	Data    any          `json:"data"`
	Errors  []plan.Error `json:"errors"`
}

type validationData struct {
	SpecID      string `json:"spec_id"`
	MaxAttempts int    `json:"max_attempts"`
	TaskCount   int    `json:"task_count"`
}

type versionData struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Platform string `json:"platform"`
}

type nextData struct {
	Ready        []json.RawMessage `json:"ready"`
	BlockedTasks []string          `json:"blocked_tasks"`
}

type counts struct {
	Total    int `json:"total"`
	Pending  int `json:"pending"`
	Running  int `json:"running"`
	InReview int `json:"in_review"`
	Done     int `json:"done"`
	Blocked  int `json:"blocked"`
}

type stalledTask struct {
	TaskID    string `json:"task_id"`
	BlockedBy string `json:"blocked_by"`
}

type statusData struct {
	SpecID       string            `json:"spec_id"`
	MaxAttempts  int               `json:"max_attempts"`
	Complete     bool              `json:"complete"`
	Counts       counts            `json:"counts"`
	BlockedTasks []string          `json:"blocked_tasks"`
	StalledTasks []stalledTask     `json:"stalled_tasks"`
	Tasks        []json.RawMessage `json:"tasks"`
}

func openRegular(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	var f *os.File
	err = retry.Do(func() error {
		var openErr error
		f, openErr = os.Open(path)
		return openErr
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

func readRegular(path string) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func Run(args []string, stdout, stderr io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 2 }
	if len(args) == 0 {
		return fail(fmt.Errorf("command is required"))
	}
	if args[0] == "version" || args[0] == "--version" {
		if len(args) != 1 {
			return fail(fmt.Errorf("version takes no arguments"))
		}
		v, c, p := version.Resolve()
		result := envelope{OK: true, Command: "version", Data: versionData{Version: v, Commit: c, Platform: p}, Errors: []plan.Error{}}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(result); err != nil {
			return fail(err)
		}
		return 0
	}
	root := os.Getenv("TUNA_ROOT")
	command := args[0]
	switch command {
	case "validate", "next", "status", "start", "record":
	default:
		return fail(fmt.Errorf("unknown command: %s", command))
	}
	o, err := parseOptionsWithRoot(args[1:], root)
	if err != nil {
		return fail(err)
	}
	if command == "start" || command == "record" {
		if len(o.positionals) != 1 {
			return fail(fmt.Errorf("%s requires exactly one id", command))
		}
		if command == "record" && len(o.kinds) != 1 {
			return fail(fmt.Errorf("record requires exactly one of --review, --success, --fail, --block, --reopen"))
		}
		if command == "record" && o.hasExtraAttempts && o.kinds[0] != "--reopen" {
			return fail(fmt.Errorf("--extra-attempts requires --reopen"))
		}
		if command == "record" && (o.kinds[0] == "--block" || o.kinds[0] == "--reopen") && (!o.hasReason || strings.TrimSpace(o.reason) == "") {
			return fail(fmt.Errorf("%s requires a non-empty --reason", o.kinds[0]))
		}
		if command == "start" && (len(o.kinds) > 0 || o.hasReason || o.hasExtraAttempts) {
			return fail(fmt.Errorf("record flags require record"))
		}
		return writeCommand(command, o, stdout, stderr)
	}
	if len(o.kinds) > 0 || o.hasReason || o.hasExtraAttempts {
		return fail(fmt.Errorf("record flags require record"))
	}
	if len(o.positionals) != 0 {
		return fail(fmt.Errorf("unexpected positional argument: %s", o.positionals[0]))
	}
	if command == "validate" && o.spec == "" {
		return fail(fmt.Errorf("--spec is required"))
	}
	raw, err := readRegular(o.tasks)
	if err != nil {
		return fail(err)
	}
	p, err := plan.Parse(raw)
	if err != nil {
		return fail(err)
	}
	result := envelope{OK: true, Command: command, Errors: []plan.Error{}}
	if command == "validate" {
		f, err := openRegular(o.spec)
		if err != nil {
			return fail(err)
		}
		h, err := spec.ReadHeader(f)
		closeErr := f.Close()
		if err != nil {
			return fail(err)
		}
		if closeErr != nil {
			return fail(closeErr)
		}
		approved, matches := spec.Check(h, p.SpecID())
		if !approved {
			result.Errors = append(result.Errors, plan.Error{Code: plan.CodeSpecNotApproved, Message: "SPEC status must be APPROVED"})
		}
		if p.Field("spec_id").Valid && !matches {
			result.Errors = append(result.Errors, plan.Error{Code: plan.CodeSpecIDMismatch, Message: "SPEC ID must match spec_id"})
		}
	}
	result.Errors = append(result.Errors, validate.Structural(p)...)
	code := 0
	if len(result.Errors) > 0 {
		result.OK = false
		code = 1
	} else {
		switch command {
		case "validate":
			result.Data = validationData{p.SpecID(), p.MaxAttempts(), len(p.Tasks)}
		case "next":
			result.Data, err = next(p)
		case "status":
			result.Data, err = status(p)
		}
		if err != nil {
			return fail(err)
		}
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(result); err != nil {
		return fail(err)
	}
	return code
}

func next(p *plan.Plan) (nextData, error) {
	data := nextData{Ready: []json.RawMessage{}, BlockedTasks: []string{}}
	byID := make(map[string]*plan.Task, len(p.Tasks))
	var active []*plan.Task
	for _, task := range p.Tasks {
		byID[task.ID()] = task
		if task.Status() == "running" || task.Status() == "in_review" {
			active = append(active, task)
		}
		if task.Status() == "blocked" {
			data.BlockedTasks = append(data.BlockedTasks, task.ID())
		}
	}
	for _, task := range p.Tasks {
		if task.Status() != "pending" {
			continue
		}
		ready := true
		for _, id := range task.DependsOn() {
			if byID[id].Status() != "done" {
				ready = false
				break
			}
		}
		if !ready {
			continue
		}
		for _, other := range active {
			if _, _, collides := validate.Collides(task, other); collides {
				ready = false
				break
			}
		}
		if ready {
			raw, err := task.JSON()
			if err != nil {
				return data, err
			}
			data.Ready = append(data.Ready, raw)
		}
	}
	return data, nil
}

func status(p *plan.Plan) (statusData, error) {
	data := statusData{SpecID: p.SpecID(), MaxAttempts: p.MaxAttempts(), Counts: counts{Total: len(p.Tasks)}, BlockedTasks: []string{}, StalledTasks: []stalledTask{}, Tasks: []json.RawMessage{}}
	for i, task := range p.Tasks {
		switch task.Status() {
		case "pending":
			data.Counts.Pending++
			for _, ancestor := range validate.Ancestors(p, i) {
				if p.Tasks[ancestor].Status() == "blocked" {
					data.StalledTasks = append(data.StalledTasks, stalledTask{task.ID(), p.Tasks[ancestor].ID()})
				}
			}
		case "running":
			data.Counts.Running++
		case "in_review":
			data.Counts.InReview++
		case "done":
			data.Counts.Done++
		case "blocked":
			data.Counts.Blocked++
			data.BlockedTasks = append(data.BlockedTasks, task.ID())
		}
		raw, err := task.JSON()
		if err != nil {
			return data, err
		}
		data.Tasks = append(data.Tasks, raw)
	}
	data.Complete = data.Counts.Total > 0 && data.Counts.Done == data.Counts.Total
	return data, nil
}
