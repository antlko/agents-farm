package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/questions"
	"agent-farm/internal/store"
)

// Actions is the list the dashboard shows for a task (spec 6.2). steps must
// be the task's steps in order.
func Actions(task store.Task, steps []store.Step) []string { return ActionsFor(task, steps, 0) }

// ActionsFor is Actions with the run time used so far, so that Retry is not
// offered when the time budget is already spent.
func ActionsFor(task store.Task, steps []store.Step, usedS int) []string {
	return ActionsIn(task, steps, usedS, ActionEnv{})
}

// ActionEnv is what the task's surroundings change about its actions.
type ActionEnv struct {
	// ProjectArchived: nothing can start again in an archived project, so Retry
	// and Send back are left out.
	ProjectArchived bool
	// WorkerRemoved: the worker of the lost step was removed, it will not come
	// back, so "wait" is left out.
	WorkerRemoved bool
}

// ActionsIn is ActionsFor in the given surroundings.
func ActionsIn(task store.Task, steps []store.Step, usedS int, env ActionEnv) []string {
	out := []string{}
	for _, a := range actionsFor(task, steps, usedS) {
		if env.ProjectArchived && (a == dto.ActionRetry || a == dto.ActionSendBack) {
			continue
		}
		if env.WorkerRemoved && a == dto.ActionWaitForWorker {
			continue
		}
		out = append(out, a)
	}
	return out
}

func actionsFor(task store.Task, steps []store.Step, usedS int) []string {
	out := []string{}
	sendBack := func() {
		if sendBackTarget(task, steps) >= 0 {
			out = append(out, dto.ActionSendBack)
		}
	}
	switch task.Status {
	case dto.TaskQueued:
		out = append(out, dto.ActionCancel)
	case dto.TaskRunning:
		for _, s := range steps {
			if s.Status == dto.StepLost {
				out = append(out, dto.ActionRetryElsewhere)
			}
		}
		out = append(out, dto.ActionCancel)
	case dto.TaskNeedsHuman:
		reason := ""
		if task.HumanReason != nil {
			reason = *task.HumanReason
		}
		switch reason {
		case dto.HumanApproval:
			out = append(out, dto.ActionApprove)
			sendBack()
		case dto.HumanQuestion:
			out = append(out, dto.ActionAnswer)
		case dto.HumanWorkerLost:
			out = append(out, dto.ActionWaitForWorker, dto.ActionRetryElsewhere)
		}
		out = append(out, dto.ActionCancel)
	case dto.TaskFailed:
		canRetry := usedS < task.TimeLimitS
		switch derefStr(task.FailureCode) {
		case dto.FailRoundLimit:
			sendBack()
		case dto.FailTimeLimit:
		case dto.FailNoChanges, protocol.ReasonPushFailed:
			// a refused push can also be solved by changing the work (a file the token
			// may not push)
			if canRetry {
				out = append(out, dto.ActionRetry)
			}
			sendBack()
		case dto.FailBlocked:
			sendBack()
			if canRetry {
				out = append(out, dto.ActionRetry)
			}
		default:
			if canRetry {
				out = append(out, dto.ActionRetry)
			}
		}
	case dto.TaskCompleted:
		// a task whose work was not pushed can go on
		sendBack()
	}
	return out
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// load locks the task and returns it with its steps and spec.
func (t *Tx) load(ctx context.Context, taskID int64) (store.Task, []store.Step, error) {
	task, err := t.Q.TaskForUpdate(ctx, taskID)
	if err != nil {
		return task, nil, err
	}
	steps, err := t.Q.StepsOfTask(ctx, taskID)
	return task, steps, err
}

func currentIdx(task store.Task, steps []store.Step) int {
	if task.CurrentStepID != nil {
		if i := stepIndex(steps, *task.CurrentStepID); i >= 0 {
			return i
		}
	}
	return 0
}

// Approve is ApproveStep for the approval the task waits at, whichever it is.
func (f *Flow) Approve(ctx context.Context, taskID int64, patchSHA string) (store.Task, error) {
	return f.ApproveStep(ctx, taskID, patchSHA, "")
}

// ApproveStep passes the approval step; the next step starts at once.
// patchSHA is the checksum of the changes the user saw, "" when there are none.
// stepKey is the approval the user saw: with two approvals in a row a double click
// must not pass both ("" = not checked).
func (f *Flow) ApproveStep(ctx context.Context, taskID int64, patchSHA, stepKey string) (store.Task, error) {
	var out store.Task
	err := f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		if task.Status != dto.TaskNeedsHuman || derefStr(task.HumanReason) != dto.HumanApproval {
			return wrongState("This task is not waiting for approval.")
		}
		if derefStr(task.PatchSHA256) != patchSHA {
			return &Error{Code: dto.ErrDiffChanged, Msg: "The changes were updated since you opened them. Reload the page and review them again."}
		}
		at := currentIdx(task, steps)
		if stepKey != "" && steps[at].Key != stepKey {
			return wrongState("This approval was given already. Reload the page to see the next one.")
		}
		what := "the task completes"
		if n := NextStep(steps, at, HasChanges(task)); n < len(steps) {
			what = steps[n].Name + " starts"
			if steps[n].Type == pipeline.TypePullRequest {
				what = "the pull request starts"
			}
		}
		if err := t.passAndAdvance(ctx, &task, steps, at, "Approved, "+what); err != nil {
			return err
		}
		out = task
		return nil
	})
	return out, err
}

// sendBackTarget is the step a "Send back" of the task returns to, or -1 when the
// task cannot be sent back in its state.
func sendBackTarget(task store.Task, steps []store.Step) int {
	switch task.Status {
	case dto.TaskNeedsHuman:
		if derefStr(task.HumanReason) != dto.HumanApproval {
			return -1
		}
	case dto.TaskFailed:
		switch derefStr(task.FailureCode) {
		case dto.FailRoundLimit, dto.FailBlocked, dto.FailNoChanges, protocol.ReasonPushFailed:
		default:
			return -1
		}
	case dto.TaskCompleted:
		return backTarget(steps, len(steps))
	default:
		return -1
	}
	if len(steps) == 0 {
		return -1
	}
	return backTarget(steps, currentIdx(task, steps))
}

// activeProject refuses to start work again in an archived project: the
// dispatcher skips its tasks, so they would stay queued for ever.
func (t *Tx) activeProject(ctx context.Context, task store.Task) error {
	if _, err := t.Q.ProjectByID(ctx, task.ProjectID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return wrongState("This project is archived, so its tasks cannot start again. Start a new task in an active project.")
		}
		return err
	}
	return nil
}

// workerRemoved says whether the worker was removed (its key revoked).
func (t *Tx) workerRemoved(ctx context.Context, id *int64) bool {
	if id == nil {
		return false
	}
	w, err := t.Q.WorkerByID(ctx, *id)
	return err == nil && w.RevokedAt != nil
}

// actionBusy refuses to start a project function again (Send back, Retry) while
// another task of the same function is active in the project, like starting it.
func (t *Tx) actionBusy(ctx context.Context, task store.Task) error {
	if task.Action == "" {
		return nil
	}
	active, ok, err := t.Q.ActiveActionTask(ctx, task.ProjectID, task.Action)
	if err != nil {
		return err
	}
	if ok && active.ID != task.ID {
		return &Error{Code: dto.ErrAlreadyRunning, Msg: fmt.Sprintf("%s is already running: task #%d.", firstNonEmpty(task.Title, task.Action), active.ID)}
	}
	return nil
}

// freeFromRemoved lets any worker run a finished task that starts again, when the
// worker it was started for is removed: removing frees unfinished tasks only.
func (t *Tx) freeFromRemoved(ctx context.Context, task *store.Task) error {
	if task.WorkerID == nil {
		return nil
	}
	w, err := t.Q.WorkerByID(ctx, *task.WorkerID)
	if err != nil {
		return err
	}
	if w.RevokedAt == nil {
		return nil
	}
	task.WorkerID = nil
	name := strings.TrimSuffix(w.Name, fmt.Sprintf(" (removed #%d)", w.ID)) // what RevokeWorker adds
	return t.event(ctx, *task, "", name+" was removed, any worker may run this task now")
}

// SendBack returns the work to a plan or agent step with a note: from an
// approval, after the round limit, after "blocked", "no changes" or a refused push, and from a
// completed task whose work was not pushed. backTarget says which step it is.
func (f *Flow) SendBack(ctx context.Context, taskID int64, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return invalid("text", "Tell the agent what to change.")
	}
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		target := sendBackTarget(task, steps)
		if target < 0 {
			return wrongState("This task cannot be sent back now.")
		}
		if err := t.activeProject(ctx, task); err != nil {
			return err
		}
		if err := t.actionBusy(ctx, task); err != nil {
			return err
		}
		if err := t.freeFromRemoved(ctx, &task); err != nil {
			return err
		}
		if err := t.Q.InsertNote(ctx, task.ID, "send_back", steps[target].Key, text, t.now); err != nil {
			return err
		}
		// the changes will be made again, so the text written for the old ones is gone;
		// the choice of the commit author stays
		if err := t.Q.SetPRText(ctx, task.ID, "", "", ""); err != nil {
			return err
		}
		for i := range steps {
			switch {
			case i > target:
				steps[i].LoopsUsed = 0
				if err := t.resetPending(ctx, &steps[i]); err != nil {
					return err
				}
			case steps[i].LoopsUsed != 0:
				steps[i].LoopsUsed = 0
				if err := t.Q.SaveStep(ctx, steps[i]); err != nil {
					return err
				}
			}
		}
		return t.queueStep(ctx, &task, &steps[target], "Sent back to "+steps[target].Name+": "+clip(text, 1000), false)
	})
}

// Answer gives the agent its answer and queues the same step again.
func (f *Flow) Answer(ctx context.Context, taskID int64, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return invalid("text", "Write your answer.")
	}
	return f.answer(ctx, taskID, text, nil)
}

// AnswerQuestions answers a question card: one non-empty answer per question
// (spec 5.2).
func (f *Flow) AnswerQuestions(ctx context.Context, taskID int64, answers []string) error {
	if len(answers) == 0 {
		return invalid("answers", "Answer every question.")
	}
	return f.answer(ctx, taskID, "", answers)
}

func (f *Flow) answer(ctx context.Context, taskID int64, text string, answers []string) error {
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		if task.Status != dto.TaskNeedsHuman || derefStr(task.HumanReason) != dto.HumanQuestion {
			return wrongState("This task has no open question.")
		}
		st := &steps[currentIdx(task, steps)]
		run, err := t.Q.RunByStepAttempt(ctx, st.ID, st.Attempt)
		if err != nil {
			return err
		}
		q := derefStr(run.Question)
		var body string
		if answers != nil {
			qs := questions.Parse(q)
			if len(answers) != len(qs) {
				return invalid("answers", "Answer every question: there are %d and %d answers.", len(qs), len(answers))
			}
			parts := make([]string, len(qs))
			for i, a := range answers {
				a = strings.TrimSpace(a)
				if a == "" {
					return invalid("answers", "Answer question %d: %s", i+1, qs[i].Title)
				}
				answers[i] = a
				parts[i] = "Question: " + qs[i].Title + "\nAnswer: " + a
			}
			body = strings.Join(parts, "\n\n")
			text = strings.Join(answers, "\n\n")
		} else {
			body = "Question: " + q + "\nAnswer: " + text
		}
		run.Answer = &text
		if err := t.Q.SaveRun(ctx, run); err != nil {
			return err
		}
		if err := t.Q.InsertNote(ctx, task.ID, "answer", st.Key, body, t.now); err != nil {
			return err
		}
		return t.queueStep(ctx, &task, st, "Answer sent, "+st.Name+" continues", false)
	})
}

// Retry queues the failed step again (not for round_limit or time_limit).
func (f *Flow) Retry(ctx context.Context, taskID int64) error { return f.RetryWith(ctx, taskID, nil) }

// RetryWith is Retry with the choice of the browser for the step that is queued again
// (nil = leave it as it is). See setBrowser.
func (f *Flow) RetryWith(ctx context.Context, taskID int64, browser *bool) error {
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		if task.Status != dto.TaskFailed || derefStr(task.FailureCode) == dto.FailRoundLimit || derefStr(task.FailureCode) == dto.FailTimeLimit {
			return wrongState("This task cannot be retried.")
		}
		if err := t.activeProject(ctx, task); err != nil {
			return err
		}
		if used, err := t.Q.TaskRunSeconds(ctx, task.ID, t.now); err != nil {
			return err
		} else if used >= task.TimeLimitS {
			return wrongState("This task has used up its time limit, so it cannot be retried. Start a new task instead.")
		}
		if err := t.actionBusy(ctx, task); err != nil {
			return err
		}
		if err := t.freeFromRemoved(ctx, &task); err != nil {
			return err
		}
		st := &steps[currentIdx(task, steps)]
		if msg := derefStr(task.FailureMessage); msg != "" {
			if err := t.Q.InsertNote(ctx, task.ID, "retry", st.Key, msg, t.now); err != nil {
				return err
			}
		}
		note, err := t.setBrowser(ctx, &task, *st, browser)
		if err != nil {
			return err
		}
		return t.queueStep(ctx, &task, st, "Retry: "+st.Name+" queued again"+note, false)
	})
}

// WorkerLost applies the user's choice for a lost step.
func (f *Flow) WorkerLost(ctx context.Context, taskID int64, action string) error {
	return f.WorkerLostWith(ctx, taskID, action, nil)
}

// WorkerLostWith is WorkerLost with the choice of the browser for a retry.
func (f *Flow) WorkerLostWith(ctx context.Context, taskID int64, action string, browser *bool) error {
	if action != dto.WorkerLostWait && action != dto.WorkerLostRetry {
		return invalid("action", "action must be wait or retry.")
	}
	if browser != nil && action != dto.WorkerLostRetry {
		return invalid("browser", "The browser can be chosen only when the step is retried.")
	}
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		st := &steps[currentIdx(task, steps)]
		lostAsk := task.Status == dto.TaskNeedsHuman && derefStr(task.HumanReason) == dto.HumanWorkerLost
		lostWait := task.Status == dto.TaskRunning && st.Status == dto.StepLost
		if !lostAsk && !(lostWait && action == dto.WorkerLostRetry) {
			return wrongState("No worker has been lost on this task.")
		}
		if action == dto.WorkerLostWait {
			if t.workerRemoved(ctx, st.WorkerID) {
				return wrongState("%s was removed and will not come back. Retry on another worker instead.", t.workerName(ctx, st.WorkerID))
			}
			return t.setTask(ctx, &task, dto.TaskRunning, "", st.Key, "Waiting for "+t.workerName(ctx, st.WorkerID)+" to come back")
		}
		note, err := t.setBrowser(ctx, &task, *st, browser)
		if err != nil {
			return err
		}
		return t.queueStep(ctx, &task, st, "Retrying "+st.Name+" on another worker"+note, false)
	})
}

// Cancel ends a task that is not finished. A running step is stopped through
// the node's next heartbeat.
func (f *Flow) Cancel(ctx context.Context, taskID int64) error {
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		switch task.Status {
		case dto.TaskQueued, dto.TaskRunning, dto.TaskNeedsHuman:
		default:
			return wrongState("This task is already finished.")
		}
		return t.cancel(ctx, &task, steps, "Canceled")
	})
}

func (t *Tx) cancel(ctx context.Context, task *store.Task, steps []store.Step, text string) error {
	for i := range steps {
		st := &steps[i]
		switch st.Status {
		case dto.StepRunning, dto.StepLost:
			if run, err := t.Q.RunByStepAttempt(ctx, st.ID, st.Attempt); err == nil && (run.Status == "running" || run.Status == "lost") {
				d := 0
				if run.StartedAt != nil {
					d = max(int(t.now.Sub(*run.StartedAt).Seconds()), 0)
				}
				run.Status, run.FinishedAt, run.DurationS = "canceled", &t.now, &d
				if err := t.Q.SaveRun(ctx, run); err != nil {
					return err
				}
			}
			t.hint(dto.EventWorker, derefInt(st.WorkerID))
			st.Status = dto.StepError
			st.LeaseExpiresAt, st.Phase = nil, nil
		case dto.StepQueued:
			st.Status = dto.StepPending
			st.ReservedWorkerID = nil
		default:
			continue
		}
		if err := t.Q.SaveStep(ctx, *st); err != nil {
			return err
		}
	}
	t.hint(dto.EventProject, task.ProjectID)
	// what the agent suggested is dropped with the task; rejected ones stay
	if _, err := t.Q.DeleteOpenProposals(ctx, task.ID); err != nil {
		return err
	}
	return t.setTask(ctx, task, dto.TaskCanceled, "", "", text)
}

// RemoveWorker revokes a worker's key; its running steps become lost at once
// and follow each task's policy.
func (f *Flow) RemoveWorker(ctx context.Context, workerID int64) error {
	return f.Run(ctx, func(t *Tx) error {
		w, err := t.Q.WorkerByID(ctx, workerID)
		if err != nil {
			return err
		}
		if w.RevokedAt != nil {
			return nil
		}
		steps, err := t.Q.WorkerSteps(ctx, workerID)
		if err != nil {
			return err
		}
		if err := t.Q.RevokeWorker(ctx, workerID, t.now); err != nil {
			return err
		}
		t.hint(dto.EventWorker, workerID)
		for _, st := range steps {
			task, err := t.Q.TaskForUpdate(ctx, st.TaskID)
			if err != nil {
				return err
			}
			switch st.Status {
			case dto.StepRunning:
				if err := t.markLost(ctx, &task, st, w.Name, "was removed"); err != nil {
					return err
				}
			case dto.StepLost:
				// a task that waits for this worker never gets it back: the person decides
				// (a task that already asks has "wait" taken away by the actions)
				if task.Status == dto.TaskRunning && task.CurrentStepID != nil && *task.CurrentStepID == st.ID {
					msg := fmt.Sprintf("%s was removed while %s was waiting for it", w.Name, st.Name)
					if err := t.setTask(ctx, &task, dto.TaskNeedsHuman, dto.HumanWorkerLost, st.Key, msg); err != nil {
						return err
					}
					t.hint(dto.EventTask, task.ID)
				}
			}
		}
		// the revoked worker no longer holds anything or reserves anything
		if _, err = t.Q.ClearReservations(ctx, workerID); err != nil {
			return err
		}
		pinned, err := t.Q.UnpinTasks(ctx, workerID, t.now)
		if err != nil {
			return err
		}
		for _, id := range pinned {
			task, err := t.Q.TaskByID(ctx, id)
			if err != nil {
				return err
			}
			if err := t.event(ctx, task, "", w.Name+" was removed, any worker may run this task now"); err != nil {
				return err
			}
			t.hint(dto.EventTask, id)
		}
		return nil
	})
}

// ---- sweeper ----

// markLost applies the lost-worker rules to a running step (spec 5.1).
func (t *Tx) markLost(ctx context.Context, task *store.Task, step store.Step, workerName, why string) error {
	run, err := t.Q.RunForUpdate(ctx, step.ID, step.Attempt)
	if err != nil {
		return err
	}
	steps, err := t.Q.StepsOfTask(ctx, task.ID)
	if err != nil {
		return err
	}
	idx := stepIndex(steps, step.ID)
	st := &steps[idx]
	d := 0
	if run.StartedAt != nil {
		d = max(int(t.now.Sub(*run.StartedAt).Seconds())-run.LostS, 0)
	}
	run.Status, run.FinishedAt, run.DurationS = "lost", &t.now, &d
	if err := t.Q.SaveRun(ctx, run); err != nil {
		return err
	}
	t.hint(dto.EventWorker, derefInt(st.WorkerID))
	if run.StartedAt == nil {
		// the node never began: requeue silently
		return t.queueStep(ctx, task, st, "", true)
	}
	st.Status = dto.StepLost
	st.LeaseExpiresAt = nil
	if err := t.Q.SaveStep(ctx, *st); err != nil {
		return err
	}
	policy := task.OnNodeLost
	if policy == pipeline.NodeLostWait && t.workerRemoved(ctx, st.WorkerID) {
		policy = "" // nobody to wait for: the person decides
	}
	switch policy {
	case pipeline.NodeLostWait:
		return t.setTask(ctx, task, dto.TaskRunning, "", st.Key, "Waiting for "+workerName+" to come back")
	case pipeline.NodeLostRetry:
		return t.queueStep(ctx, task, st, fmt.Sprintf("%s %s, %s queued again", workerName, why, st.Name), false)
	default:
		return t.setTask(ctx, task, dto.TaskNeedsHuman, dto.HumanWorkerLost, st.Key, fmt.Sprintf("%s %s while running %s", workerName, why, st.Name))
	}
}

// LLMHoldIdle is how long a task keeps a model machine with no step of it running.
const LLMHoldIdle = 30 * time.Minute

// ReleaseMachine is the Release button: the machine is free again. The task that
// held it is told in its timeline. A machine nobody holds is not an error.
func (f *Flow) ReleaseMachine(ctx context.Context, nodeID int64) error {
	return f.Run(ctx, func(t *Tx) error {
		task, err := t.Q.ReleaseLLMNode(ctx, nodeID)
		if err != nil {
			return err
		}
		t.hint(EventLLMNode, nodeID)
		if task == 0 {
			return nil
		}
		t.hint(dto.EventTask, task)
		if tk, err := t.Q.TaskForUpdate(ctx, task); err == nil {
			return t.event(ctx, tk, "", "A model machine was released by you")
		}
		return nil
	})
}

// Sweep runs the periodic work once: expired leases, time limits and old
// sessions.
func (f *Flow) Sweep(ctx context.Context) error {
	f.sweepMu.Lock()
	prev := f.lastSweep
	f.sweepMu.Unlock()
	if err := f.Run(ctx, func(t *Tx) error {
		// a worker whose last contact is older than the lease is offline now:
		// tell open dashboards, which cannot see a silence on their own
		if !prev.IsZero() {
			gone, err := t.Q.WorkersWentOffline(ctx, prev.Add(-f.Set.Lease), t.now.Add(-f.Set.Lease))
			if err != nil {
				return err
			}
			for _, id := range gone {
				t.hint(dto.EventWorker, id)
			}
		}
		f.sweepMu.Lock()
		f.lastSweep = t.now
		f.sweepMu.Unlock()
		expired, err := t.Q.ExpiredLeases(ctx, t.now)
		if err != nil {
			return err
		}
		for _, st := range expired {
			task, err := t.Q.TaskForUpdate(ctx, st.TaskID)
			if err != nil {
				return err
			}
			fresh, err := t.Q.StepForUpdate(ctx, st.ID)
			if err != nil {
				return err
			}
			if fresh.Status != dto.StepRunning || fresh.LeaseExpiresAt == nil || !fresh.LeaseExpiresAt.Before(t.now) {
				continue
			}
			if err := t.markLost(ctx, &task, fresh, t.workerName(ctx, fresh.WorkerID), "stopped responding"); err != nil {
				return err
			}
		}
		stuck, err := t.Q.UnstartedSteps(ctx, t.now.Add(-PrepareLimit))
		if err != nil {
			return err
		}
		for _, st := range stuck {
			if err := t.prepareTimeout(ctx, st); err != nil {
				return err
			}
		}
		over, err := t.Q.OverTimeTasks(ctx, t.now)
		if err != nil {
			return err
		}
		for _, id := range over {
			task, steps, err := t.load(ctx, id)
			if err != nil {
				return err
			}
			if task.Status != dto.TaskRunning {
				continue
			}
			if err := t.timeLimit(ctx, &task, steps); err != nil {
				return err
			}
		}
		// a task that has used no machine step for LLMHoldIdle lets go of its machines
		idle, err := t.Q.ReleaseIdleLLM(ctx, t.now.Add(-LLMHoldIdle))
		if err != nil {
			return err
		}
		for _, id := range idle {
			t.hint(EventLLMNode, id)
		}
		// a sweep that follows a gap (the farm was down or asleep) finds every machine
		// silent for as long as the gap: wait until they have reported
		f.sweepMu.Lock()
		if prev.IsZero() || t.now.Sub(prev) > 60*time.Second {
			f.loadsAfter = t.now.Add(30 * time.Second)
		}
		checkLoads := !t.now.Before(f.loadsAfter)
		f.sweepMu.Unlock()
		// after a gap in the sweeps the machines have not had their say yet
		if checkLoads {
			if err := t.failMachineLoads(ctx); err != nil {
				return err
			}
			stale, err := t.Q.CloseStaleMachineRuns(ctx, t.now.Add(-(protocol.LLMCommandMaxRunS+60)*time.Second), "The machine never said how the load ended.", t.now)
			if err != nil {
				return err
			}
			for _, id := range stale {
				t.hint(dto.EventTask, id)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return f.St.Q().DeleteExpiredSessions(ctx, f.Now())
}

// PrepareLimit is how long a worker may take to prepare a step (fetch the
// repository, build the OpenCode image on first use, start the container)
// before it says "started". The first build of an image can take several
// minutes, so the limit is generous; it only catches a worker that is stuck.
const PrepareLimit = 45 * time.Minute

// prepareTimeoutText starts the message of a run the server ended because its
// worker never said "started" (the worker must be told to stop, see acceptedOutcome).
const prepareTimeoutText = "The worker did not finish preparing the step in"

// prepareTimeout fails a step whose worker never started it within PrepareLimit.
func (t *Tx) prepareTimeout(ctx context.Context, listed store.Step) error {
	task, err := t.Q.TaskForUpdate(ctx, listed.TaskID)
	if err != nil {
		return err
	}
	step, err := t.Q.StepForUpdate(ctx, listed.ID)
	if err != nil {
		return err
	}
	run, err := t.Q.RunForUpdate(ctx, step.ID, step.Attempt)
	if err != nil {
		return err
	}
	if step.Status != dto.StepRunning || run.Status != "running" || run.StartedAt != nil {
		return nil // it started or ended while we looked
	}
	msg := fmt.Sprintf("%s %d min (fetching the repository or building an image). Check that worker, then retry.", prepareTimeoutText, int(PrepareLimit.Minutes()))
	d := 0
	run.Status, run.FinishedAt, run.DurationS = "error", &t.now, &d
	run.ReasonCode, run.Message = strp(protocol.ReasonSetupFailed), strp(msg)
	if err := t.Q.SaveRun(ctx, run); err != nil {
		return err
	}
	t.hint(dto.EventWorker, derefInt(step.WorkerID))
	steps, err := t.Q.StepsOfTask(ctx, task.ID)
	if err != nil {
		return err
	}
	st := &steps[stepIndex(steps, step.ID)]
	st.LeaseExpiresAt, st.Phase = nil, nil
	return t.failStep(ctx, &task, st, protocol.ReasonSetupFailed, msg)
}

func (t *Tx) timeLimit(ctx context.Context, task *store.Task, steps []store.Step) error {
	for i := range steps {
		st := &steps[i]
		if st.Status == dto.StepRunning || st.Status == dto.StepLost {
			if run, err := t.Q.RunByStepAttempt(ctx, st.ID, st.Attempt); err == nil && (run.Status == "running" || run.Status == "lost") {
				d := 0
				if run.StartedAt != nil {
					d = max(int(t.now.Sub(*run.StartedAt).Seconds()), 0)
				}
				run.Status, run.FinishedAt, run.DurationS = "error", &t.now, &d
				run.ReasonCode, run.Message = strp(protocol.ReasonTimeout), strp(serverTimeoutMessage)
				if err := t.Q.SaveRun(ctx, run); err != nil {
					return err
				}
			}
			t.hint(dto.EventWorker, derefInt(st.WorkerID))
			st.Status = dto.StepError
			st.LeaseExpiresAt, st.Phase = nil, nil
			if err := t.Q.SaveStep(ctx, *st); err != nil {
				return err
			}
		}
	}
	return t.fail(ctx, task, dto.FailTimeLimit, fmt.Sprintf("The task used its time limit of %s", humanDuration(task.TimeLimitS)), "")
}

func humanDuration(s int) string {
	d := time.Duration(s) * time.Second
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%d h", int(d.Hours()))
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
}

// FailTimeLimit is used by the dispatcher when a queued task has no time left.
func (t *Tx) FailTimeLimit(ctx context.Context, task *store.Task) error {
	steps, err := t.Q.StepsOfTask(ctx, task.ID)
	if err != nil {
		return err
	}
	return t.timeLimit(ctx, task, steps)
}

// ExtendLeases gives every running step one full lease period (server start,
// so a restart does not mark everything lost).
func (f *Flow) ExtendLeases(ctx context.Context) error {
	return f.Run(ctx, func(t *Tx) error {
		_, err := t.Q.ExtendLeases(ctx, t.now.Add(f.Set.Lease))
		return err
	})
}

// ---- pull request job ----

func (f *Flow) nudgePR() {
	select {
	case f.prNudge <- struct{}{}:
	default:
	}
}

// PRNudge is signalled when a pull_request step enters the open_pr phase.
func (f *Flow) PRNudge() <-chan struct{} { return f.prNudge }

// ProcessOpenPR finishes every pull_request step in the open_pr phase. It is
// safe to call repeatedly (and resumes after a restart).
func (f *Flow) ProcessOpenPR(ctx context.Context) error {
	steps, err := f.St.Q().OpenPRSteps(ctx)
	if err != nil {
		return err
	}
	for _, st := range steps {
		task, err := f.St.Q().TaskByID(ctx, st.TaskID)
		if err != nil {
			return err
		}
		repo, err := f.St.Q().RepositoryByID(ctx, task.RepositoryID)
		if err != nil {
			return err
		}
		url := ""
		var openErr error
		if f.OpenPR != nil {
			branch := derefStr(task.Branch)
			text, terr := f.PRTextFor(ctx, f.St.Q(), task)
			if terr != nil {
				// the text could not be made (for example a secret cannot be read): this step
				// retries and then fails alone; the error may name a secret, so it is not shown
				slog.Error("pull request text failed", "task", task.ID, "err", terr)
				openErr = errors.New("the text of the pull request could not be made. Check the server log")
			} else {
				url, openErr = f.OpenPR(ctx, PRInput{
					Repo: repo, Task: task, Branch: branch, Base: task.BaseBranch, Title: text.Title,
					Body: text.Body,
				})
			}
		}
		if openErr != nil {
			f.prTries[st.ID]++
			if f.prTries[st.ID] < 3 {
				continue // try again on the next round
			}
			delete(f.prTries, st.ID)
			msg := fmt.Sprintf("The branch %s was pushed, but the pull request could not be opened: %v", derefStr(task.Branch), openErr)
			if err := f.Run(ctx, func(t *Tx) error { return t.finishPR(ctx, st.ID, "", msg) }); err != nil {
				return err
			}
			continue
		}
		delete(f.prTries, st.ID)
		if err := f.Run(ctx, func(t *Tx) error { return t.finishPR(ctx, st.ID, url, "") }); err != nil {
			return err
		}
	}
	return nil
}

// finishPR completes the pull_request step (url may be empty when the repo
// has no token) or fails the task when failMsg is set.
func (t *Tx) finishPR(ctx context.Context, stepID int64, url, failMsg string) error {
	step, err := t.Q.StepByID(ctx, stepID)
	if err != nil {
		return err
	}
	task, steps, err := t.load(ctx, step.TaskID)
	if err != nil {
		return err
	}
	idx := stepIndex(steps, stepID)
	st := &steps[idx]
	if st.Status != dto.StepRunning || derefStr(st.Phase) != "open_pr" || task.Status != dto.TaskRunning {
		return nil
	}
	if failMsg != "" {
		st.Status = dto.StepError
		st.Phase = nil
		if err := t.Q.SaveStep(ctx, *st); err != nil {
			return err
		}
		return t.fail(ctx, &task, "pr_failed", failMsg, st.Key)
	}
	text := "Branch pushed"
	if url != "" {
		task.PRURL = &url
		text = "Pull request opened"
	}
	return t.passAndAdvance(ctx, &task, steps, idx, text)
}

// clip shortens s to at most n runes for an event line.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// LLMSilentFail is how long a machine may be silent while a task waits for its
// load before the step fails.
const LLMSilentFail = 900 * time.Second

// failMachineLoads ends the step of a task that waits for a load that failed, or
// for a machine that went silent: the claim notices it only when a worker asks, so
// without this the step would wait forever when no worker is eligible.
func (t *Tx) failMachineLoads(ctx context.Context) error {
	nodes, err := t.Q.HeldLoads(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.HeldByTask == nil || n.HeldCommandID == nil {
			continue
		}
		cmd := store.ParseLLMCommand(n.Command).AtNode(n, t.now)
		var text string
		switch {
		case cmd.ID == *n.HeldCommandID && cmd.State == protocol.LLMCmdFailed && cmd.Message != store.LLMSilentText && cmd.Message != store.LLMNotPickedText:
			if modelReady(store.ParseLLMReport(n.Report), cmd.Model) {
				continue // the model is there: the claim goes on with the step
			}
			msg := strings.TrimSpace(cmd.Message)
			if msg == "" {
				msg = "No reason was given."
			}
			text = fmt.Sprintf("%s could not load %s: %s", n.Name, cmd.Model, msg)
		case n.LastSeenAt != nil && !store.LLMOnline(n, t.now) && t.now.Sub(*n.LastSeenAt) > LLMSilentFail:
			text = fmt.Sprintf("%s stopped reporting while loading %s", n.Name, cmd.Model)
		default:
			continue
		}
		task, steps, err := t.load(ctx, *n.HeldByTask)
		if err != nil {
			return err
		}
		if endsHold(task) || len(steps) == 0 {
			continue
		}
		spec, err := specOf(task)
		idx := currentIdx(task, steps)
		if err != nil || idx >= len(spec.Steps) || spec.Steps[idx].Machine != n.Name || steps[idx].Status != dto.StepQueued {
			continue
		}
		if err := t.Q.CloseMachineRuns(ctx, task.ID, 0, dto.MachineRunFailed, text, t.now); err != nil {
			return err
		}
		if err := t.failStep(ctx, &task, &steps[idx], dto.FailBlocked, text); err != nil {
			return err
		}
	}
	return nil
}

// modelReady reports whether the report lists the model as loaded and ready.
func modelReady(rep protocol.LLMReportRequest, model string) bool {
	for _, m := range rep.Loaded {
		if (m.Model == model || m.APIModelID == model) && strings.EqualFold(m.Status, "ready") {
			return true
		}
	}
	return false
}

// setBrowser applies the browser choice of a retry to the step that is queued again, in
// the task's own pipeline copy only: false = browser: false and no needs: [browser]; true =
// the field removed, needs unchanged. It returns the words for the timeline line when
// the value differs from what the step had ("" when it does not).
func (t *Tx) setBrowser(ctx context.Context, task *store.Task, step store.Step, browser *bool) (string, error) {
	if browser == nil {
		return "", nil
	}
	spec, err := specOf(*task)
	if err != nil {
		return "", err
	}
	if step.Position < 0 || step.Position >= len(spec.Steps) {
		return "", nil
	}
	sp := &spec.Steps[step.Position]
	if !sp.RunsAgent() {
		return "", invalid("browser", "%s does not run an agent, so it has no browser.", step.Name)
	}
	had := sp.UsesBrowser()
	needs := sp.Needs
	if *browser {
		sp.Browser = nil
	} else {
		f := false
		sp.Browser = &f
		sp.Needs = slices.DeleteFunc(slices.Clone(sp.Needs), func(n string) bool { return n == protocol.NeedBrowser })
	}
	if had == *browser && len(needs) == len(sp.Needs) {
		return "", nil
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	if err := t.Q.SetTaskPipeline(ctx, task.ID, b, t.now); err != nil {
		return "", err
	}
	task.Pipeline = b
	switch {
	case had == *browser:
		return "", nil
	case *browser:
		return ", with the browser", nil
	}
	return ", without the browser", nil
}
