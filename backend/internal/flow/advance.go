package flow

import (
	"context"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

// What follows a passed step: the next step, a pull
// request that is skipped because there is nothing to push, or the end.

// HasChanges reports whether the task has code changes.
func HasChanges(task store.Task) bool { return task.PatchPath != nil }

// NextStep is the index of the step that really runs after steps[i] (i = -1: the
// first step), or len(steps) when the task completes. A pull request is passed
// over when the task has no code changes.
func NextStep(steps []store.Step, i int, changes bool) int {
	for i++; i < len(steps); i++ {
		if steps[i].Type != pipeline.TypePullRequest || changes {
			break
		}
	}
	return i
}

// advance goes on after steps[i], which has ended well: it skips a pull request
// without changes, then queues the next step (an approval waits for the user) or
// completes the task. i = -1 starts a new task. text is the timeline line about
// steps[i] ("" = none).
func (t *Tx) advance(ctx context.Context, task *store.Task, steps []store.Step, i int, text string) error {
	next := NextStep(steps, i, HasChanges(*task))
	if next > i+1 && text != "" {
		if err := t.event(ctx, *task, steps[i].Key, text); err != nil {
			return err
		}
		text = ""
	}
	for j := i + 1; j < next; j++ {
		if err := t.skip(ctx, &steps[j]); err != nil {
			return err
		}
		if err := t.event(ctx, *task, steps[j].Key, "Pull request skipped: there are no code changes to push"); err != nil {
			return err
		}
	}
	if next >= len(steps) {
		key := ""
		if i >= 0 {
			task.CurrentStepID, key = &steps[i].ID, steps[i].Key
		}
		return t.setTask(ctx, task, dto.TaskCompleted, "", key, firstNonEmpty(text, "Task completed"))
	}
	if text != "" {
		if err := t.event(ctx, *task, steps[i].Key, text); err != nil {
			return err
		}
	}
	queued := ""
	if i < 0 {
		queued = steps[next].Name + " queued"
	}
	return t.queueStep(ctx, task, &steps[next], queued, false)
}

// skip marks a step that will not run.
func (t *Tx) skip(ctx context.Context, step *store.Step) error {
	step.Status, step.QueuedAt = dto.StepSkipped, nil
	clearRun(step)
	return t.Q.SaveStep(ctx, *step)
}

// failStep ends the step with an error and the task with it.
func (t *Tx) failStep(ctx context.Context, task *store.Task, step *store.Step, code, msg string) error {
	step.Status = dto.StepError
	clearRun(step)
	if err := t.Q.SaveStep(ctx, *step); err != nil {
		return err
	}
	return t.fail(ctx, task, code, msg, step.Key)
}

// RunFiles is what a step may do with the files (agents.Files*). The value was
// stored in the run when the step was handed out, so a later change of the
// component does not matter. A run that started before round 3 has none: the
// usual value of the step type counts. A project function only reads.
func RunFiles(task store.Task, step store.Step, run store.StepRun) string {
	switch {
	case task.Action != "":
		return agents.FilesRead
	case run.Files != "":
		return run.Files
	}
	return agents.UsualFiles(step.Type)
}

// KeepsChanges reports whether the changes of the run are its result: only then
// may it send a patch.
func KeepsChanges(task store.Task, step store.Step, run store.StepRun) bool {
	return step.Type == pipeline.TypeAgent && RunFiles(task, step, run) == agents.FilesKeep
}

// backTarget is the step a "Send back" returns to, -1 when there is none. The
// list of buttons and SendBack both use it, so a button is never offered that the
// server refuses. from is the index of the step the task stands at, or len(steps)
// for a completed task. A step at or before a pull request that passed is never a
// target: its changes are pushed already.
//
//   - The task stands at a plan or agent step: that step.
//   - At an approval, a check or a review: the first agent step since the
//     approval before it, else the first plan step since then, else the nearest
//     agent or plan step.
//   - Completed: the last agent step, else the last plan step.
func backTarget(steps []store.Step, from int) int {
	from = min(from, len(steps))
	low := 0
	for i := 0; i < from; i++ {
		if steps[i].Type == pipeline.TypePullRequest && steps[i].Status == dto.StepPassed {
			low = i + 1
		}
	}
	if from == len(steps) {
		if i := lastOf(steps, low, pipeline.TypeAgent); i >= 0 {
			return i
		}
		return lastOf(steps, low, pipeline.TypePlan)
	}
	if works(steps[from]) {
		return from
	}
	since := low
	for i := low; i < from; i++ {
		if steps[i].Type == pipeline.TypeApproval {
			since = i + 1
		}
	}
	for _, typ := range []string{pipeline.TypeAgent, pipeline.TypePlan} {
		for i := since; i < from; i++ {
			if steps[i].Type == typ {
				return i
			}
		}
	}
	for i := from - 1; i >= low; i-- {
		if works(steps[i]) {
			return i
		}
	}
	return -1
}

// works is true for a step that can take a remark: a plan or an agent step.
func works(s store.Step) bool {
	return s.Type == pipeline.TypePlan || s.Type == pipeline.TypeAgent
}

// lastOf is the last step of a type from index low on, or -1.
func lastOf(steps []store.Step, low int, typ string) int {
	for i := len(steps) - 1; i >= low; i-- {
		if steps[i].Type == typ {
			return i
		}
	}
	return -1
}
