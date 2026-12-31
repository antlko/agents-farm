// Package flow holds every state-machine transition of tasks and steps (spec
// section 5). Each public method is one database transaction that holds the
// global flow lock, writes task_events, and publishes SSE hints after commit.
package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/events"
	"agent-farm/internal/files"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/redact"
	"agent-farm/internal/store"
)

// Settings are the farm-wide numbers the state machine needs.
type Settings struct {
	Lease        time.Duration
	SlotCPUs     int
	SlotMemoryMB int
	CommitName   string
	CommitEmail  string
	// PublicURL is the farm's address. It is never put in the pull request text
	// (an address); it is one of the values redact removes.
	PublicURL string
}

// PRInput is what the pull request opener gets.
type PRInput struct {
	Repo   store.Repository
	Task   store.Task
	Branch string
	Base   string
	Title  string
	Body   string
}

// PROpener finds or opens the pull request for a pushed branch (github.go in
// internal/github, wired by cmd/server). It returns the PR URL.
type PROpener func(ctx context.Context, in PRInput) (string, error)

// Flow is the state machine.
type Flow struct {
	St    *store.Store
	Files *files.Store
	Hub   *events.Hub
	Now   func() time.Time
	Set   Settings
	// OpenPR is called by the background job for github and gitlab repositories.
	OpenPR PROpener
	// ActionPrompt looks up a project function by id: its prompt text and the
	// kinds of suggestions it may make. cmd/server sets it from the actions
	// package, so flow and prompt do not import it. nil = no functions.
	ActionPrompt func(id string) (text string, kinds []string, ok bool)

	// KnownFor collects what must not appear in the pull request text of a task:
	// its secrets, logins and addresses. cmd/server (api.New) sets it. nil = only
	// the patterns of package redact apply (tests).
	KnownFor func(ctx context.Context, q store.Q, task store.Task) (redact.Known, error)

	prNudge chan struct{}
	// lastSweep bounds the window in which workers went offline.
	sweepMu   sync.Mutex
	lastSweep time.Time
	// loadsAfter: failed loads are looked at again only from this time (after a gap in the sweeps)
	loadsAfter time.Time
	prTries    map[int64]int
}

// New builds a Flow. now may be nil (real clock).
func New(st *store.Store, fs *files.Store, hub *events.Hub, set Settings, now func() time.Time) *Flow {
	if now == nil {
		now = time.Now
	}
	return &Flow{St: st, Files: fs, Hub: hub, Now: now, Set: set, prNudge: make(chan struct{}, 1), prTries: map[int64]int{}}
}

// Error is a flow failure with the API error code it maps to.
type Error struct {
	Code   string
	Msg    string
	Fields map[string]string
}

func (e *Error) Error() string { return e.Msg }

func wrongState(format string, a ...any) error {
	return &Error{Code: dto.ErrWrongState, Msg: fmt.Sprintf(format, a...)}
}

func invalid(field, format string, a ...any) error {
	e := &Error{Code: dto.ErrInvalid, Msg: fmt.Sprintf(format, a...)}
	if field != "" {
		e.Fields = map[string]string{field: e.Msg}
	}
	return e
}

// PipelineError is the 400 for a pipeline sent as JSON: "pipeline" holds the
// first message, and "steps.<id>.<field>" the first one of every field, so that a
// form can show each problem where it can be fixed.
func PipelineError(errs []pipeline.Error) error {
	e := &Error{Code: dto.ErrInvalid, Msg: errs[0].Message, Fields: map[string]string{"pipeline": errs[0].Message}}
	for _, x := range errs {
		if x.Step == "" || x.Field == "" {
			continue
		}
		key := "steps." + x.Step + "." + x.Field
		if _, ok := e.Fields[key]; !ok {
			e.Fields[key] = x.Message
		}
	}
	return e
}

// ErrStale is returned for a call about an attempt the node no longer holds.
func ErrStale() error {
	return &Error{Code: protocol.ErrStaleAttempt, Msg: "This attempt is no longer current. Stop the step and delete its folder."}
}

// EventLLMNode is the SSE event of a model machine (data: dto.HintLLMNode).
const EventLLMNode = "llm_node"

type hint struct {
	name string
	id   int64
}

// Tx is one flow transaction. Dispatch uses it to claim steps.
type Tx struct {
	Q     store.Q
	F     *Flow
	now   time.Time
	hints []hint
}

// Now is the transaction's clock reading.
func (t *Tx) Now() time.Time { return t.now }

func (t *Tx) hint(name string, id int64) {
	for _, h := range t.hints {
		if h.name == name && h.id == id {
			return
		}
	}
	t.hints = append(t.hints, hint{name, id})
}

// Hint lets other packages queue a hint for publishing after commit.
func (t *Tx) Hint(name string, id int64) { t.hint(name, id) }

// Run executes fn in a flow transaction and publishes hints after commit.
func (f *Flow) Run(ctx context.Context, fn func(*Tx) error) error {
	var t *Tx
	err := f.St.FlowTx(ctx, func(q store.Q) error {
		t = &Tx{Q: q, F: f, now: f.Now()}
		return fn(t)
	})
	if err != nil {
		return err
	}
	for _, h := range t.hints {
		switch h.name {
		case dto.EventTask:
			f.Hub.Publish(h.name, dto.HintTask{ID: h.id})
		case dto.EventWorker:
			f.Hub.Publish(h.name, dto.HintWorker{ID: h.id})
		case dto.EventProject:
			f.Hub.Publish(h.name, dto.HintProject{ID: h.id})
		case EventLLMNode:
			f.Hub.Publish(h.name, dto.HintLLMNode{ID: h.id})
		}
	}
	return nil
}

// ---- helpers ----

func specOf(task store.Task) (pipeline.Spec, error) {
	var s pipeline.Spec
	if err := json.Unmarshal(task.Pipeline, &s); err != nil {
		return s, fmt.Errorf("task %d has a damaged pipeline copy: %w", task.ID, err)
	}
	// Tasks created before round 1 store steps without the new fields: Normalize
	// makes every slice non-nil.
	return s.Normalize(), nil
}

// SpecOf decodes the task's pipeline copy.
func SpecOf(task store.Task) (pipeline.Spec, error) { return specOf(task) }

func strp(s string) *string { return &s }

func (t *Tx) saveTask(task *store.Task) error {
	t.hint(dto.EventTask, task.ID)
	if err := t.Q.SaveTask(context.Background(), *task, t.now); err != nil {
		return err
	}
	return t.machineHints(context.Background(), *task)
}

// machineHints keeps the model machines of the task's pipeline in step with the
// task: a task that ended or waits for an approval lets go of them (they are
// taken again when its next machine step is claimed), and the dashboards that
// show those machines (in use, queue) are told.
func (t *Tx) machineHints(ctx context.Context, task store.Task) error {
	if !bytes.Contains(task.Pipeline, []byte(`"machine"`)) {
		return nil
	}
	spec, err := specOf(task)
	if err != nil {
		return nil // a damaged copy is reported where it is read
	}
	var names []string
	for _, st := range spec.Steps {
		if st.Machine != "" && !slices.Contains(names, st.Machine) {
			names = append(names, st.Machine)
		}
	}
	if len(names) == 0 {
		return nil
	}
	byName, err := t.Q.LLMNodeIDsByNames(ctx, names)
	if err != nil {
		return err
	}
	if endsHold(task) {
		ids, err := t.Q.ReleaseLLMTask(ctx, task.ID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			t.hint(EventLLMNode, id)
		}
		if err := t.Q.CloseMachineRuns(ctx, task.ID, 0, dto.MachineRunStopped, "The task no longer needed the machine.", t.now); err != nil {
			return err
		}
	} else if steps, err := t.Q.StepsOfTask(ctx, task.ID); err == nil && len(steps) > 0 {
		// a machine that only steps already passed used is let go: it is not held to
		// the end of the task (a later goto back to such a step keeps it)
		keep := []int64{}
		for _, name := range MachinesFrom(spec, currentIdx(task, steps)) {
			if id, ok := byName[name]; ok {
				keep = append(keep, id)
			}
		}
		ids, err := t.Q.ReleaseLLMTaskExcept(ctx, task.ID, keep)
		if err != nil {
			return err
		}
		for _, id := range ids {
			t.hint(EventLLMNode, id)
		}
	}
	for _, id := range byName {
		t.hint(EventLLMNode, id)
	}
	return nil
}

// reachFrom is the first step that can still run when the task stands at pos: pos
// itself, or an earlier step a check or reviewer from there on can send the work back to.
func reachFrom(spec pipeline.Spec, pos int) int {
	pos = max(0, min(pos, len(spec.Steps)))
	low := pos
	// a goto can lead back to a step that itself has a goto: repeat, scanning from
	// the lowest step reached so far, until nothing changes
	for changed := true; changed; {
		changed = false
		for j := low; j < len(spec.Steps); j++ {
			if of := spec.Steps[j].OnFail; of != nil {
				for k, st := range spec.Steps {
					if st.ID == of.Goto && k < low {
						low, changed = k, true
					}
				}
			}
		}
	}
	return low
}

// MachinesFrom are the model machines the task can still use when it stands at
// step position pos: the steps from pos on, and the steps a later check or
// reviewer can send it back to (on_fail, on_reject goto), each once, in step order.
func MachinesFrom(spec pipeline.Spec, pos int) []string {
	low := reachFrom(spec, pos)
	var out []string
	for _, st := range spec.Steps[low:] {
		if st.Machine != "" && !slices.Contains(out, st.Machine) {
			out = append(out, st.Machine)
		}
	}
	return out
}

// endsHold is true when the task no longer uses its machines: it is over, or it
// waits for a person's approval.
func endsHold(task store.Task) bool {
	switch task.Status {
	case dto.TaskCompleted, dto.TaskFailed, dto.TaskCanceled:
		return true
	case dto.TaskNeedsHuman:
		return task.HumanReason != nil && *task.HumanReason == dto.HumanApproval
	}
	return false
}

// event appends to the timeline with the task's current status.
func (t *Tx) event(ctx context.Context, task store.Task, stepKey, text string) error {
	return t.Q.InsertEvent(ctx, task.ID, t.now, task.Status, stepKey, text)
}

// Event lets the dispatcher add a timeline line (for example "The helper x no
// longer exists").
func (t *Tx) Event(ctx context.Context, task store.Task, stepKey, text string) error {
	return t.event(ctx, task, stepKey, text)
}

// setTask moves the task to a status, saves it and writes the timeline row.
func (t *Tx) setTask(ctx context.Context, task *store.Task, status, human, stepKey, text string) error {
	task.Status = status
	task.HumanReason = nil
	if human != "" {
		task.HumanReason = strp(human)
	}
	if status != dto.TaskFailed {
		task.FailureCode, task.FailureMessage = nil, nil
	}
	switch status {
	case dto.TaskCompleted, dto.TaskFailed, dto.TaskCanceled:
		task.FinishedAt = &t.now
	default:
		task.FinishedAt = nil
	}
	if err := t.saveTask(task); err != nil {
		return err
	}
	if text != "" {
		if err := t.event(ctx, *task, stepKey, text); err != nil {
			return err
		}
	}
	if status == dto.TaskCompleted {
		// the only place a task becomes completed: its summary goes into the
		// project memory (spec 5.2)
		return t.remember(ctx, *task)
	}
	return nil
}

func (t *Tx) fail(ctx context.Context, task *store.Task, code, msg, stepKey string) error {
	task.FailureCode, task.FailureMessage = strp(code), strp(msg)
	task.Status, task.HumanReason, task.FinishedAt = dto.TaskFailed, nil, &t.now
	if err := t.saveTask(task); err != nil {
		return err
	}
	return t.event(ctx, *task, stepKey, msg)
}

func clearRun(s *store.Step) {
	s.WorkerID, s.LeaseExpiresAt, s.ReservedWorkerID, s.Phase = nil, nil, nil, nil
}

// queueStep makes the step claimable again (or, for approval, waits for the
// user). The attempt counter increases every time.
func (t *Tx) queueStep(ctx context.Context, task *store.Task, step *store.Step, text string, quiet bool) error {
	step.Status = dto.StepQueued
	step.Attempt++
	step.QueuedAt = &t.now
	clearRun(step)
	if err := t.Q.SaveStep(ctx, *step); err != nil {
		return err
	}
	task.CurrentStepID = &step.ID
	if step.Type == pipeline.TypeApproval {
		return t.setTask(ctx, task, dto.TaskNeedsHuman, dto.HumanApproval, step.Key, "Waiting for your approval")
	}
	if quiet {
		text = ""
	}
	return t.setTask(ctx, task, dto.TaskQueued, "", step.Key, text)
}

func (t *Tx) resetPending(ctx context.Context, step *store.Step) error {
	step.Status = dto.StepPending
	step.QueuedAt = nil
	clearRun(step)
	return t.Q.SaveStep(ctx, *step)
}

// passAndAdvance marks steps[i] passed and goes on with what follows it.
func (t *Tx) passAndAdvance(ctx context.Context, task *store.Task, steps []store.Step, i int, text string) error {
	st := &steps[i]
	st.Status = dto.StepPassed
	st.LeaseExpiresAt, st.Phase, st.ReservedWorkerID = nil, nil, nil
	if err := t.Q.SaveStep(ctx, *st); err != nil {
		return err
	}
	return t.advance(ctx, task, steps, i, text)
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func (t *Tx) workerName(ctx context.Context, id *int64) string {
	if id == nil {
		return "the worker"
	}
	w, err := t.Q.WorkerByID(ctx, *id)
	if err != nil {
		return "the worker"
	}
	return w.Name
}

func stepIndex(steps []store.Step, id int64) int {
	for i := range steps {
		if steps[i].ID == id {
			return i
		}
	}
	return -1
}

// ---- creation ----

// NewTaskInput is a validated request to create a task.
type NewTaskInput struct {
	ProjectID    int64
	RepositoryID int64
	CreatedBy    *int64
	BaseBranch   string
	Description  string
	DoneWhen     string
	PipelineName string
	Spec         pipeline.Spec
	WorkerID     *int64
	OnNodeLost   string
	TimeLimitS   int
	// CommitAuthorID is the profile commits are made as (nil = the farm's own).
	CommitAuthorID *int64
	// Round 2. Title overrides the title taken from the description (project
	// functions use their own). Action is the project function id ("" = a
	// normal task). SuggestFacts nil = the project's default.
	Title        string
	Action       string
	SuggestFacts *bool
}

// CreateTask inserts the task with its steps (all pending) and starts the
// first one like any later one. The pipeline is copied into the task.
func (f *Flow) CreateTask(ctx context.Context, in NewTaskInput) (store.Task, error) {
	var out store.Task
	err := f.Run(ctx, func(t *Tx) error {
		proj, err := t.Q.ProjectByID(ctx, in.ProjectID)
		if err != nil {
			return invalid("project_id", "Choose a project.")
		}
		repo, err := t.Q.RepositoryByID(ctx, in.RepositoryID)
		if err != nil || repo.ProjectID != proj.ID {
			return invalid("repository_id", "Choose a repository of this project.")
		}
		if len(in.Spec.Steps) == 0 {
			return invalid("pipeline", "Choose a pipeline.")
		}
		var spec pipeline.Spec
		desc := strings.TrimSpace(in.Description)
		noDesc := invalid("description", "Describe what the agent should do.")
		if in.Action != "" {
			// a project function: the pipeline comes from code, so the rules about
			// approval and pull request do not apply (spec 5.6)
			if f.ActionPrompt == nil {
				return invalid("action", "This project function does not exist.")
			}
			if _, _, ok := f.ActionPrompt(in.Action); !ok {
				return invalid("action", "This project function does not exist.")
			}
			// checked inside the transaction: two clicks must not start two paid tasks
			if active, ok, err := t.Q.ActiveActionTask(ctx, proj.ID, in.Action); err != nil {
				return err
			} else if ok {
				return &Error{Code: dto.ErrAlreadyRunning, Msg: fmt.Sprintf("%s is already running: task #%d.", firstNonEmpty(in.Title, in.Action), active.ID)}
			}
			if desc == "" {
				return noDesc
			}
			spec = in.Spec.Normalize()
		} else {
			var errs []pipeline.Error
			if spec, errs = pipeline.ValidateSpec(in.Spec); len(errs) > 0 {
				return PipelineError(errs)
			}
			if desc == "" {
				return noDesc
			}
			var problems []StepProblem
			if spec, problems, err = CheckSpec(ctx, t.Q, proj, spec); err != nil {
				return err
			} else if len(problems) > 0 {
				errs := make([]pipeline.Error, len(problems))
				for i, p := range problems {
					errs[i] = pipeline.Error{Step: p.StepID, Field: p.Field, Message: p.Text}
				}
				return PipelineError(errs)
			}
		}
		if in.WorkerID != nil {
			w, err := t.Q.WorkerByID(ctx, *in.WorkerID)
			if err != nil || w.RevokedAt != nil {
				return invalid("worker_id", "That worker does not exist.")
			}
			if !proj.AllWorkers {
				allowed, err := t.Q.ProjectWorkerIDs(ctx, proj.ID)
				if err != nil {
					return err
				}
				if !slices.Contains(allowed, w.ID) {
					return invalid("worker_id", "This project does not use %s. Choose another worker, or allow it in the project settings.", w.Name)
				}
			}
		}
		policy := firstNonEmpty(in.OnNodeLost, spec.OnNodeLost, proj.OnNodeLost, dto.DefaultOnNodeLost)
		limit := in.TimeLimitS
		if limit > dto.MaxTimeLimitS {
			return invalid("time_limit_s", "Use a time limit of at most 72 hours.")
		}
		if limit <= 0 {
			limit = proj.TimeLimitS
		}
		raw, _ := json.Marshal(spec)
		var authorID *int64
		if in.CommitAuthorID != nil {
			if _, err := t.Q.CommitAuthorByID(ctx, *in.CommitAuthorID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return invalid("commit_author_id", "That author does not exist.")
				}
				return err
			}
			authorID = in.CommitAuthorID
		}
		suggest := proj.SuggestFacts
		if in.SuggestFacts != nil {
			suggest = *in.SuggestFacts
		}
		if in.Action != "" {
			suggest = false // a function suggests through proposals.json
		}
		task, err := t.Q.InsertTask(ctx, store.NewTask{
			ProjectID: proj.ID, RepositoryID: repo.ID, CreatedBy: in.CreatedBy,
			SuggestFacts: suggest, Action: in.Action,
			Title: firstNonEmpty(in.Title, Title(desc)), Description: desc, DoneWhen: strings.TrimSpace(in.DoneWhen),
			BaseBranch: firstNonEmpty(in.BaseBranch, repo.BaseBranch, "main"), WorkerID: in.WorkerID,
			OnNodeLost: policy, TimeLimitS: limit, PipelineName: firstNonEmpty(in.PipelineName, spec.Name),
			Pipeline: raw, CommitAuthorID: authorID,
		}, t.now)
		if err != nil {
			return err
		}
		steps := make([]store.Step, len(spec.Steps))
		for i, sp := range spec.Steps {
			steps[i], err = t.Q.InsertStep(ctx, store.Step{TaskID: task.ID, Position: i, Key: sp.ID, Type: sp.Type, Name: sp.Name, Slots: sp.Slots}, t.now)
			if err != nil {
				return err
			}
		}
		task.Status = dto.TaskQueued
		if err := t.event(ctx, task, "", "Task created"); err != nil {
			return err
		}
		if err := t.advance(ctx, &task, steps, -1, ""); err != nil {
			return err
		}
		t.hint(dto.EventProject, proj.ID)
		out = task
		return nil
	})
	return out, err
}

// Title is the first non-empty line of the description, at most 80 characters.
func Title(desc string) string {
	for _, l := range strings.Split(desc, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			r := []rune(l)
			if len(r) > dto.TitleMaxLen {
				r = r[:dto.TitleMaxLen]
			}
			return strings.TrimSpace(string(r))
		}
	}
	return "Untitled task"
}
