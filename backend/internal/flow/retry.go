package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// RetryInput is what a person may change when a task starts again.
type RetryInput struct {
	// From is the step key to start from; "" = the step the task stands at. It is never
	// a step after it, and never one that stands at or before a pull request that passed.
	From string
	// Text is a message for the agents (trimmed, at most dto.MaxRetryTextLen characters).
	Text string
	// Pipeline, when not nil, is the task's own copy with changed step settings: the same
	// steps in the same order.
	Pipeline *pipeline.Spec
	// TimeLimitS, when above 0, is a new time limit of the task.
	TimeLimitS int
}

// canRetry says whether the task is in a state a retry applies to: it failed, it was
// canceled, or its step is lost.
func canRetry(task store.Task, steps []store.Step) bool {
	switch task.Status {
	case dto.TaskFailed, dto.TaskCanceled:
		return true
	case dto.TaskNeedsHuman:
		return derefStr(task.HumanReason) == dto.HumanWorkerLost
	case dto.TaskRunning:
		return len(steps) > 0 && steps[currentIdx(task, steps)].Status == dto.StepLost
	}
	return false
}

// RetryFrom are the keys of the steps a retry may start from, in step order: every step
// from after the last pull request that passed up to and including the step the task
// stands at, never a later one (nothing may jump over an approval). Empty when the task
// cannot be retried in its state.
func RetryFrom(task store.Task, steps []store.Step) []string {
	out := []string{}
	if len(steps) == 0 || !canRetry(task, steps) {
		return out
	}
	cur := currentIdx(task, steps)
	low := 0
	for i := 0; i <= cur; i++ {
		if steps[i].Type == pipeline.TypePullRequest && steps[i].Status == dto.StepPassed {
			low = i + 1 // what was pushed is pushed
		}
	}
	for i := low; i <= cur; i++ {
		out = append(out, steps[i].Key)
	}
	return out
}

// RetryMessages are the non-empty messages of the restarts of a task, oldest first.
func RetryMessages(notes []store.Note) []store.Note {
	var out []store.Note
	for _, n := range notes {
		if n.Kind == "restart" && strings.TrimSpace(n.Body) != "" {
			out = append(out, n)
		}
	}
	return out
}

// Retry starts the step the task stands at again, with nothing changed.
func (f *Flow) Retry(ctx context.Context, taskID int64) error {
	return f.RetryWith(ctx, taskID, RetryInput{})
}

// savingWindow is how long after a cancel the changes of the stopped step are still
// waited for, and keepWindow how long they are still accepted.
const (
	savingWindow = 60 * time.Second
	keepWindow   = 15 * time.Minute
)

// RetryWith starts a failed or canceled task, or one whose step is lost, from a step
// with a message and changed step settings. What was done stays: the changes, the
// reports and the notes. Everything is one transaction.
func (f *Flow) RetryWith(ctx context.Context, taskID int64, in RetryInput) error {
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		if !canRetry(task, steps) {
			return wrongState("This task cannot be retried.")
		}
		return t.retry(ctx, task, steps, in)
	})
}

// retry is RetryWith inside a flow transaction with the task locked.
func (t *Tx) retry(ctx context.Context, task store.Task, steps []store.Step, in RetryInput) error {
	text := strings.TrimSpace(in.Text)
	if utf8.RuneCountInString(text) > dto.MaxRetryTextLen {
		return invalid("text", "Write at most %d characters.", dto.MaxRetryTextLen)
	}
	cur := currentIdx(task, steps)
	from := cur
	if in.From != "" {
		if !slices.Contains(RetryFrom(task, steps), in.From) {
			return invalid("from", "The task cannot start again from that step.")
		}
		from = slices.IndexFunc(steps, func(s store.Step) bool { return s.Key == in.From })
	}
	proj, err := t.Q.ProjectByID(ctx, task.ProjectID)
	if err != nil {
		if aerr := t.activeProject(ctx, task); aerr != nil {
			return aerr
		}
		return err
	}
	if err := t.savingWork(ctx, task, steps[cur]); err != nil {
		return err
	}
	// the time: the limit is the task's, or a larger one the person gives
	used, err := t.Q.TaskRunSeconds(ctx, task.ID, t.now)
	if err != nil {
		return err
	}
	limit := task.TimeLimitS
	switch {
	case in.TimeLimitS < 0 || in.TimeLimitS > dto.MaxTimeLimitS:
		return invalid("time_limit_s", "Use a time limit of at most 72 hours.")
	case in.TimeLimitS > 0 && in.TimeLimitS <= used:
		return invalid("time_limit_s", "The time limit must be more than the %s the task has used.", humanDuration(used))
	case in.TimeLimitS > 0:
		limit = in.TimeLimitS
	}
	if used >= limit {
		return invalid("time_limit_s", "This task has used up its time limit of %s. Give it more time.", humanDuration(limit))
	}
	if err := t.actionBusy(ctx, task); err != nil {
		return err
	}
	changed, err := t.changePipeline(ctx, proj, &task, steps, from, in.Pipeline)
	if err != nil {
		return err
	}
	if err := t.freeFromRemoved(ctx, &task); err != nil {
		return err
	}
	if limit != task.TimeLimitS {
		if err := t.Q.SetTaskTimeLimit(ctx, task.ID, limit, t.now); err != nil {
			return err
		}
		task.TimeLimitS = limit
		if err := t.event(ctx, task, "", "Time limit set to "+humanDuration(limit)); err != nil {
			return err
		}
	}
	// notes: what went wrong (for the step that failed, and for the one that starts
	// when it is another), and what the person added
	failedStep := steps[cur]
	if msg := derefStr(task.FailureMessage); msg != "" && task.Status == dto.TaskFailed {
		if err := t.Q.InsertNote(ctx, task.ID, "retry", failedStep.Key, msg, t.now); err != nil {
			return err
		}
		if from != cur {
			if err := t.Q.InsertNote(ctx, task.ID, "retry", steps[from].Key, failedStep.Name+": "+msg, t.now); err != nil {
				return err
			}
		}
	}
	if err := t.Q.InsertNote(ctx, task.ID, "restart", steps[from].Key, text, t.now); err != nil {
		return err
	}
	// the text written for changes that will be made again is gone
	if from < cur && slices.ContainsFunc(steps[from:cur], func(s store.Step) bool { return s.Type == pipeline.TypeAgent }) {
		if err := t.Q.SetPRText(ctx, task.ID, "", "", ""); err != nil {
			return err
		}
	}
	lostCase := task.Status == dto.TaskNeedsHuman || task.Status == dto.TaskRunning
	for i := range steps {
		switch {
		case i == from:
			steps[i].LoopsUsed = 0
		case i > from:
			steps[i].LoopsUsed = 0
			if steps[i].Status != dto.StepPending {
				if err := t.resetPending(ctx, &steps[i]); err != nil {
					return err
				}
			} else if err := t.Q.SaveStep(ctx, steps[i]); err != nil {
				return err
			}
		case steps[i].LoopsUsed != 0:
			steps[i].LoopsUsed = 0
			if err := t.Q.SaveStep(ctx, steps[i]); err != nil {
				return err
			}
		}
	}
	line := "Retry: " + steps[from].Name + " queued again"
	switch {
	case from != cur:
		line = "Retry from " + steps[from].Name
	case lostCase:
		line = "Retrying " + steps[from].Name + " on another worker"
	}
	if text != "" {
		line += ": " + clip(text, 1000)
	}
	if err := t.queueStep(ctx, &task, &steps[from], "", false); err != nil {
		return err
	}
	if err := t.event(ctx, task, steps[from].Key, line); err != nil {
		return err
	}
	if len(changed) > 0 {
		if err := t.event(ctx, task, steps[from].Key, "Changed for this task: "+strings.Join(changed, ", ")); err != nil {
			return err
		}
	}
	t.hint(dto.EventProject, task.ProjectID)
	return nil
}

// savingWork refuses a retry while the worker of a step that was just canceled is still
// sending the changes of that step: the retry would start without them.
func (t *Tx) savingWork(ctx context.Context, task store.Task, step store.Step) error {
	if task.Status != dto.TaskCanceled {
		return nil
	}
	run, err := t.Q.RunByStepAttempt(ctx, step.ID, step.Attempt)
	if err != nil {
		return nil // nothing ran
	}
	if run.Status != "canceled" || run.FinishedAt == nil || t.now.Sub(*run.FinishedAt) >= savingWindow ||
		run.PatchPath != nil || run.WorkerID == nil || !KeepsChanges(task, step, run) {
		return nil
	}
	w, err := t.Q.WorkerByID(ctx, *run.WorkerID)
	if err != nil || w.RevokedAt != nil || w.LastSeenAt == nil || t.now.Sub(*w.LastSeenAt) >= t.F.Set.Lease ||
		store.ParseInfo(w.Info).Revision < protocol.RevisionCancelPatch {
		return nil
	}
	for _, rs := range store.ParseHeartbeat(w.Heartbeat).Steps {
		if rs.StepID == step.ID && rs.Attempt == step.Attempt {
			return wrongState("The worker is still saving the work of the stopped step. Try again in a few seconds.")
		}
	}
	return nil
}

// changePipeline replaces the task's own pipeline copy by the one the person sent and
// returns the names of the steps whose settings changed. The steps must be the same, in
// the same order; only their settings may differ. A problem of a step that cannot run
// again from there (its model is gone, say) does not matter. nil = nothing changes.
func (t *Tx) changePipeline(ctx context.Context, proj store.Project, task *store.Task, steps []store.Step, from int, want *pipeline.Spec) ([]string, error) {
	if want == nil {
		return nil, nil
	}
	if task.Action != "" {
		return nil, invalid("pipeline", "A project function has no steps to change.")
	}
	old, err := specOf(*task)
	if err != nil {
		return nil, err
	}
	same := len(want.Steps) == len(old.Steps)
	for i := 0; same && i < len(old.Steps); i++ {
		same = want.Steps[i].ID == old.Steps[i].ID && want.Steps[i].Type == old.Steps[i].Type
	}
	if !same || len(steps) != len(old.Steps) {
		return nil, invalid("pipeline", "The steps cannot be added, removed, moved or changed to another type. Change only their settings.")
	}
	spec, errs := pipeline.ValidateSpec(*want)
	if len(errs) > 0 {
		return nil, PipelineError(errs)
	}
	spec, problems, err := CheckSpec(ctx, t.Q, proj, spec)
	if err != nil {
		return nil, err
	}
	low := reachFrom(spec, from)
	problems = slices.DeleteFunc(problems, func(p StepProblem) bool {
		return slices.IndexFunc(spec.Steps, func(s pipeline.Step) bool { return s.ID == p.StepID }) < low
	})
	if len(problems) > 0 {
		errs := make([]pipeline.Error, len(problems))
		for i, p := range problems {
			errs[i] = pipeline.Error{Step: p.StepID, Field: p.Field, Message: p.Text}
		}
		return nil, PipelineError(errs)
	}
	var names []string
	for i := range spec.Steps {
		a, _ := json.Marshal(old.Steps[i])
		b, _ := json.Marshal(spec.Steps[i])
		if !bytes.Equal(a, b) {
			names = append(names, spec.Steps[i].Name)
		}
		if steps[i].Name != spec.Steps[i].Name || steps[i].Slots != spec.Steps[i].Slots {
			steps[i].Name, steps[i].Slots = spec.Steps[i].Name, spec.Steps[i].Slots
			if err := t.Q.SetStepSettings(ctx, steps[i].ID, steps[i].Name, steps[i].Slots); err != nil {
				return nil, err
			}
		}
	}
	oldRaw, _ := json.Marshal(old)
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(oldRaw, raw) {
		if err := t.Q.SetTaskPipeline(ctx, task.ID, raw, t.now); err != nil {
			return nil, err
		}
		task.Pipeline = raw
	}
	return names, nil
}

// keepWork is the work of a step that ended in an error or was canceled: the worker sent
// the changes it had. The changes become the task's changes, but an empty or missing
// patch leaves what the task has as it is (a step that failed must not wipe earlier
// work). A patch that cannot be used is left out, not an error: the step ends the same.
func (t *Tx) keepWork(ctx context.Context, task *store.Task, run *store.StepRun, req protocol.ResultRequest) {
	if req.Patch == nil || run.PatchPath == nil || run.PatchSHA256 == nil || *run.PatchSHA256 != req.Patch.SHA256 {
		return
	}
	_, _ = t.adoptKept(ctx, task, run, req.Patch.Additions, req.Patch.Deletions)
}

// adoptKept makes the patch the run holds the task's cumulative patch, unless it is empty
// or unreadable. It reports whether it did.
func (t *Tx) adoptKept(ctx context.Context, task *store.Task, run *store.StepRun, additions, deletions int) (bool, error) {
	if run.PatchPath == nil || run.PatchSHA256 == nil || t.F.Files.Size(*run.PatchPath) == 0 {
		return false, nil
	}
	body, err := t.F.Files.ReadVerified(*run.PatchPath, *run.PatchSHA256)
	if err != nil {
		return false, nil
	}
	task.PatchPath, task.PatchSHA256 = run.PatchPath, run.PatchSHA256
	task.Additions, task.Deletions = max(additions, 0), max(deletions, 0)
	task.TestsChanged = TestsChanged(body)
	return true, nil
}

// PatchTarget checks that a worker may upload a patch for the attempt: it holds the
// attempt (running or lost), or the attempt was canceled a moment ago and its changes
// may still be kept. It returns canceled = true for the second case.
func (f *Flow) PatchTarget(ctx context.Context, q store.Q, workerID, stepID int64, attempt int) (task store.Task, step store.Step, run store.StepRun, canceled bool, err error) {
	step, err = q.StepByID(ctx, stepID)
	if err != nil {
		return task, step, run, false, mapNotFound(err)
	}
	run, err = q.RunByStepAttempt(ctx, stepID, attempt)
	if err != nil {
		return task, step, run, false, mapNotFound(err)
	}
	if run.WorkerID == nil || *run.WorkerID != workerID {
		return task, step, run, false, ErrStale()
	}
	task, err = q.TaskByID(ctx, step.TaskID)
	if err != nil {
		return task, step, run, false, err
	}
	if current(step, run, attempt) {
		return task, step, run, false, nil
	}
	if f.keepsCanceled(task, step, run, attempt, f.Now()) {
		return task, step, run, true, nil
	}
	return task, step, run, false, ErrStale()
}

// keepsCanceled says whether the changes of a canceled attempt may still be taken: the
// run is canceled, nothing started it again, the task is canceled, it ended not long ago,
// it may keep changes and no patch was taken yet.
func (f *Flow) keepsCanceled(task store.Task, step store.Step, run store.StepRun, attempt int, now time.Time) bool {
	return run.Status == "canceled" && step.Attempt == attempt && task.Status == dto.TaskCanceled &&
		run.FinishedAt != nil && now.Sub(*run.FinishedAt) < keepWindow && run.PatchPath == nil && KeepsChanges(task, step, run)
}

// keptText is the timeline line for the changes of a canceled step that were kept.
func keptText(additions, deletions int) string {
	return fmt.Sprintf("The changes made so far were kept: +%d -%d", additions, deletions)
}
