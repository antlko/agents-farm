package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/files"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/questions"
	"agent-farm/internal/store"
)

// held checks that this worker holds the current attempt of the step and
// returns the locked rows. lostOK allows a `lost` step (revived by the caller).
func (t *Tx) held(ctx context.Context, workerID, stepID int64, attempt int) (store.Task, store.Step, store.StepRun, error) {
	var z1 store.Task
	var z2 store.Step
	var z3 store.StepRun
	step, err := t.Q.StepByID(ctx, stepID)
	if err != nil {
		return z1, z2, z3, mapNotFound(err)
	}
	task, err := t.Q.TaskForUpdate(ctx, step.TaskID)
	if err != nil {
		return z1, z2, z3, err
	}
	step, err = t.Q.StepForUpdate(ctx, stepID)
	if err != nil {
		return z1, z2, z3, err
	}
	run, err := t.Q.RunForUpdate(ctx, stepID, attempt)
	if err != nil {
		return z1, z2, z3, mapNotFound(err)
	}
	if run.WorkerID == nil || *run.WorkerID != workerID {
		return z1, z2, z3, ErrStale()
	}
	return task, step, run, nil
}

func mapNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrStale()
	}
	return err
}

func current(step store.Step, run store.StepRun, attempt int) bool {
	return step.Attempt == attempt && (step.Status == dto.StepRunning || step.Status == dto.StepLost) &&
		(run.Status == "running" || run.Status == "lost")
}

// revive brings a lost step back: its worker is alive and still has it.
func (t *Tx) revive(ctx context.Context, task *store.Task, step *store.Step, run *store.StepRun) error {
	step.Status = dto.StepRunning
	lease := t.now.Add(t.F.Set.Lease)
	step.LeaseExpiresAt = &lease
	if run.FinishedAt != nil && run.Status == "lost" {
		run.LostS += max(int(t.now.Sub(*run.FinishedAt).Seconds()), 0) // the gap is not charged to the time budget
	}
	run.Status, run.FinishedAt, run.DurationS = "running", nil, nil
	if err := t.Q.SaveStep(ctx, *step); err != nil {
		return err
	}
	if err := t.Q.SaveRun(ctx, *run); err != nil {
		return err
	}
	if task.Status == dto.TaskNeedsHuman || task.Status == dto.TaskRunning {
		if err := t.setTask(ctx, task, dto.TaskRunning, "", step.Key, t.workerName(ctx, step.WorkerID)+" is back, the step continues"); err != nil {
			return err
		}
	}
	t.hint(dto.EventWorker, derefInt(step.WorkerID))
	return nil
}

func derefInt(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// StartStep leases a queued step to a worker (the Claimed row of the table).
// rights (agents.Files*) and mayAsk are what the step may do; they are stored in
// the run and count for its result, whatever happens to the component meanwhile.
func (t *Tx) StartStep(ctx context.Context, task *store.Task, step *store.Step, w store.Worker, rights string, mayAsk bool) error {
	lease := t.now.Add(t.F.Set.Lease)
	step.Status = dto.StepRunning
	step.WorkerID, step.LeaseExpiresAt, step.ReservedWorkerID = &w.ID, &lease, nil
	step.Phase = nil
	if err := t.Q.SaveStep(ctx, *step); err != nil {
		return err
	}
	if _, err := t.Q.InsertRun(ctx, step.ID, step.Attempt, w.ID, files.LogPath(task.ID, step.ID, step.Attempt), rights, &mayAsk, t.now); err != nil {
		return err
	}
	if task.StartedAt == nil {
		task.StartedAt = &t.now
	}
	task.CurrentStepID = &step.ID
	t.hint(dto.EventWorker, w.ID)
	t.hint(dto.EventProject, task.ProjectID)
	return t.setTask(ctx, task, dto.TaskRunning, "", step.Key, fmt.Sprintf("%s started on %s", step.Name, w.Name))
}

// Started records that the node began the step (spec 6.6 `started`).
func (f *Flow) Started(ctx context.Context, workerID, stepID int64, attempt int, baseSHA string) error {
	return f.Run(ctx, func(t *Tx) error {
		task, step, run, err := t.held(ctx, workerID, stepID, attempt)
		if err != nil {
			return err
		}
		if !current(step, run, attempt) {
			return ErrStale()
		}
		if run.StartedAt == nil {
			run.StartedAt = &t.now
			if err := t.Q.SaveRun(ctx, run); err != nil {
				return err
			}
		}
		if task.BaseSHA == nil && strings.TrimSpace(baseSHA) != "" {
			task.BaseSHA = strp(strings.TrimSpace(baseSHA))
			return t.saveTask(&task)
		}
		return nil
	})
}

// CheckRunning verifies the node holds a running (not lost) attempt, for the
// secrets call. It returns the task, the step and the run.
func (f *Flow) CheckRunning(ctx context.Context, workerID, stepID int64, attempt int) (store.Task, store.Step, store.StepRun, error) {
	step, err := f.St.Q().StepByID(ctx, stepID)
	if err != nil {
		return store.Task{}, store.Step{}, store.StepRun{}, mapNotFound(err)
	}
	run, err := f.St.Q().RunByStepAttempt(ctx, stepID, attempt)
	if err != nil {
		return store.Task{}, store.Step{}, store.StepRun{}, mapNotFound(err)
	}
	if run.WorkerID == nil || *run.WorkerID != workerID || step.Attempt != attempt || step.Status != dto.StepRunning || run.Status != "running" {
		return store.Task{}, store.Step{}, store.StepRun{}, ErrStale()
	}
	task, err := f.St.Q().TaskByID(ctx, step.TaskID)
	return task, step, run, err
}

// CheckHeld verifies the node holds the attempt (running or lost); used by
// the patch and log calls.
func (f *Flow) CheckHeld(ctx context.Context, q store.Q, workerID, stepID int64, attempt int) (store.Task, store.Step, store.StepRun, error) {
	step, err := q.StepByID(ctx, stepID)
	if err != nil {
		return store.Task{}, store.Step{}, store.StepRun{}, mapNotFound(err)
	}
	run, err := q.RunByStepAttempt(ctx, stepID, attempt)
	if err != nil {
		return store.Task{}, store.Step{}, store.StepRun{}, mapNotFound(err)
	}
	if run.WorkerID == nil || *run.WorkerID != workerID || !current(step, run, attempt) {
		return store.Task{}, store.Step{}, store.StepRun{}, ErrStale()
	}
	task, err := q.TaskByID(ctx, step.TaskID)
	return task, step, run, err
}

// SetRunPatch records an uploaded patch for the attempt. The attempt is checked
// again under the run lock: the body may have taken long, and the step may have
// ended, been taken over or been given to another attempt in the meantime. The
// changes of an attempt that was canceled a moment ago are taken into the task at
// once (nobody sends a result for it); see PatchTarget.
func (f *Flow) SetRunPatch(ctx context.Context, workerID, stepID int64, attempt int, rel, sum string) error {
	return f.Run(ctx, func(t *Tx) error {
		task, step, run, err := t.held(ctx, workerID, stepID, attempt)
		if err != nil {
			return err
		}
		if !current(step, run, attempt) {
			if !f.keepsCanceled(task, step, run, attempt, t.now) {
				return ErrStale()
			}
			if t.F.Files.Size(rel) == 0 {
				return ErrStale() // nothing to keep
			}
			if err := t.Q.SetRunPatch(ctx, run.ID, rel, sum); err != nil {
				return err
			}
			run.PatchPath, run.PatchSHA256 = &rel, &sum
			body, err := t.F.Files.ReadVerified(rel, sum)
			if err != nil {
				if msg := PatchProblem(err); msg != "" {
					return invalid("patch", "%s Upload it again.", msg)
				}
				return err
			}
			var add, del int
			for _, file := range ParseDiff(body) {
				add, del = add+file.Additions, del+file.Deletions
			}
			if ok, err := t.adoptKept(ctx, &task, &run, add, del); err != nil || !ok {
				return err
			}
			if err := t.saveTask(&task); err != nil {
				return err
			}
			return t.event(ctx, task, step.Key, keptText(add, del))
		}
		if !KeepsChanges(task, step, run) {
			return invalid("", "This step may not change files, so it has no patch.")
		}
		return t.Q.SetRunPatch(ctx, run.ID, rel, sum)
	})
}

// Result applies a step result (spec 5 table). A repeat of an accepted result
// is a no-op.
func (f *Flow) Result(ctx context.Context, workerID, stepID int64, attempt int, req protocol.ResultRequest) error {
	if !contains(protocol.Outcomes, req.Outcome) {
		return invalid("outcome", "outcome must be one of: %s.", strings.Join(protocol.Outcomes, ", "))
	}
	if req.ReasonCode != nil && *req.ReasonCode != "" && !contains(protocol.ReasonCodes, *req.ReasonCode) {
		return invalid("reason_code", "Unknown reason_code %q.", *req.ReasonCode)
	}
	req = cleanResult(req)
	if req.Report != nil && (req.ReportSource == nil || (*req.ReportSource != protocol.ReportFile && *req.ReportSource != protocol.ReportFinalMessage)) {
		return invalid("report_source", "report_source must be %q or %q when a report is sent.", protocol.ReportFile, protocol.ReportFinalMessage)
	}
	return f.Run(ctx, func(t *Tx) error {
		task, step, run, err := t.held(ctx, workerID, stepID, attempt)
		if err != nil {
			return err
		}
		switch run.Status {
		case "passed", "rejected", "error", "question", "released":
			// compared with the run's status, not the step's: a test that only reports
			// leaves its step passed while its run says what really happened
			if run.Status == req.Outcome ||
				(run.Status == protocol.OutcomeRejected && req.Outcome == protocol.OutcomePassed && req.Review != nil && req.Review.Verdict == protocol.VerdictChanges) ||
				(run.Status == protocol.OutcomeError && req.Outcome == protocol.OutcomePassed && !validVerdict(req.Review) &&
					run.ReasonCode != nil && *run.ReasonCode == protocol.ReasonNoVerdict) {
				return nil // repeat of an accepted result
			}
			return ErrStale()
		case "canceled":
			return ErrStale()
		}
		if !current(step, run, attempt) {
			return ErrStale()
		}
		// a result is use of the machines the task holds: their idle clock restarts
		if err := t.Q.TouchLLMHold(ctx, task.ID, t.now); err != nil {
			return err
		}
		if step.Status == dto.StepLost {
			if err := t.revive(ctx, &task, &step, &run); err != nil {
				return err
			}
		}
		spec, err := specOf(task)
		if err != nil {
			return err
		}
		if step.Position >= len(spec.Steps) {
			return fmt.Errorf("task %d: step %d is outside its pipeline copy", task.ID, step.ID)
		}
		sp := spec.Steps[step.Position]
		steps, err := t.Q.StepsOfTask(ctx, task.ID)
		if err != nil {
			return err
		}
		idx := stepIndex(steps, step.ID)
		steps[idx] = step
		if !KeepsChanges(task, step, run) {
			req.Patch = nil // whatever a worker sends, this step has no changes
		}

		// the run row
		run.Status, run.FinishedAt = req.Outcome, &t.now
		d := max(req.DurationS-run.LostS, 0)
		run.DurationS, run.ExitCode = &d, req.ExitCode
		run.ReasonCode, run.Message = req.ReasonCode, req.Message
		if req.PeakRAMMB > 0 {
			v := req.PeakRAMMB
			run.PeakRAMMB = &v
		}
		if req.Usage != nil {
			run.Usage, _ = json.Marshal(CleanUsage(*req.Usage))
		}
		if req.Review != nil {
			run.Review, _ = json.Marshal(req.Review)
		}
		if req.Question != nil {
			run.Question = req.Question
		}
		if req.Report != nil {
			run.Report, run.ReportSource = req.Report, req.ReportSource
		}
		if req.Model != nil {
			run.Model = req.Model
		}

		// a passed run is saved before the transitions run: the task summary that a
		// completion writes reads the newest report from the database. (Not for the
		// other outcomes: a question is counted from the saved runs.)
		if req.Outcome == protocol.OutcomePassed {
			if err := t.Q.SaveRun(ctx, run); err != nil {
				return err
			}
		}
		var next error
		switch req.Outcome {
		case protocol.OutcomePassed:
			accepted, perr := t.takeProposals(ctx, task, spec, step, req)
			if perr != nil {
				return perr
			}
			next = t.onPassed(ctx, &task, steps, idx, sp, &run, req, accepted)
		case protocol.OutcomeRejected:
			next = t.onRejected(ctx, &task, steps, idx, spec, sp, &run, req)
		case protocol.OutcomeError:
			// the changes made before the error are the task's: a retry goes on from them
			t.keepWork(ctx, &task, &run, req)
			next = t.onError(ctx, &task, steps, idx, sp, req)
		case protocol.OutcomeQuestion:
			next = t.onQuestion(ctx, &task, &steps[idx], spec, &run, req)
		case protocol.OutcomeReleased:
			next = t.onReleased(ctx, &task, &steps[idx], sp, &run, req)
		}
		if next != nil {
			return next
		}
		if err := t.Q.SaveRun(ctx, run); err != nil {
			return err
		}
		t.hint(dto.EventWorker, workerID)
		t.hint(dto.EventProject, task.ProjectID)
		return nil
	})
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// adoptPatch makes the uploaded patch the task's cumulative patch. It reports
// whether the cumulative patch is empty afterwards.
func (t *Tx) adoptPatch(ctx context.Context, task *store.Task, run *store.StepRun, req protocol.ResultRequest) (bool, error) {
	if req.Patch == nil {
		if task.PatchPath != nil && t.F.Files.Size(*task.PatchPath) > 0 {
			return false, nil
		}
		return true, nil
	}
	if run.PatchSHA256 == nil || run.PatchPath == nil || *run.PatchSHA256 != req.Patch.SHA256 {
		return false, invalid("patch", "The patch %s was not uploaded for this attempt. Upload it with PUT /api/steps/%d/patch first.", req.Patch.SHA256, run.StepID)
	}
	if err := t.F.Files.Verify(*run.PatchPath, *run.PatchSHA256); err != nil {
		if msg := PatchProblem(err); msg != "" {
			return false, invalid("patch", "%s Upload it again.", msg)
		}
		return false, err
	}
	size := t.F.Files.Size(*run.PatchPath)
	if size == 0 {
		task.PatchPath, task.PatchSHA256 = nil, nil
		task.Additions, task.Deletions, task.TestsChanged = 0, 0, false
		return true, nil
	}
	body, err := t.F.Files.ReadVerified(*run.PatchPath, *run.PatchSHA256)
	if err != nil {
		if msg := PatchProblem(err); msg != "" {
			return false, invalid("patch", "%s Upload it again.", msg)
		}
		return false, err
	}
	task.PatchPath, task.PatchSHA256 = run.PatchPath, run.PatchSHA256
	task.Additions, task.Deletions = max(req.Patch.Additions, 0), max(req.Patch.Deletions, 0)
	task.TestsChanged = TestsChanged(body)
	return false, nil
}

// accepted is how many suggestions the result brought (a project function with
// no report completes on them alone).
func (t *Tx) onPassed(ctx context.Context, task *store.Task, steps []store.Step, idx int, sp pipeline.Step, run *store.StepRun, req protocol.ResultRequest, accepted int) error {
	step := &steps[idx]
	switch step.Type {
	case pipeline.TypePlan:
		// the plan is the run's report; with none, there is nothing to code from
		if run.Report == nil || strings.TrimSpace(*run.Report) == "" {
			return t.failStep(ctx, task, step, dto.FailNoPlan, "The agent finished without writing a plan.")
		}
		return t.passAndAdvance(ctx, task, steps, idx, step.Name+" finished")
	case pipeline.TypeAgent:
		hadPatch := task.PatchPath != nil && t.F.Files.Size(*task.PatchPath) > 0
		if task.Action != "" {
			// a project function never has a patch: it completes when it wrote any
			// report or sent at least one accepted suggestion (amendment 2)
			if !hasReport(run) && accepted == 0 {
				return t.failStep(ctx, task, step, dto.FailNoChanges, "The agent finished without a report or suggestions.")
			}
			return t.passAndAdvance(ctx, task, steps, idx, step.Name+" finished")
		}
		if !KeepsChanges(*task, *step, *run) {
			// the result is a text; the steps after it run as after any other step
			if !hasReport(run) {
				return t.failStep(ctx, task, step, dto.FailNoReport, "The agent finished without a report.")
			}
			return t.passAndAdvance(ctx, task, steps, idx, step.Name+" finished")
		}
		empty, err := t.adoptPatch(ctx, task, run, req)
		if err != nil {
			return err
		}
		if empty {
			return t.onNoChanges(ctx, task, steps, idx, run, hadPatch)
		}
		return t.passAndAdvance(ctx, task, steps, idx, step.Name+" finished")
	case pipeline.TypeCheck:
		if !sp.RunsAgent() {
			return t.passAndAdvance(ctx, task, steps, idx, step.Name+" passed")
		}
		// a test with a prompt answers like a reviewer: ok, changes, or no verdict
		if !validVerdict(req.Review) {
			run.Status, run.ReasonCode = protocol.OutcomeError, strp(protocol.ReasonNoVerdict)
			return t.onError(ctx, task, steps, idx, sp, protocol.ResultRequest{
				Outcome: protocol.OutcomeError, ReasonCode: strp(protocol.ReasonNoVerdict)})
		}
		if req.Review.Verdict == protocol.VerdictChanges {
			spec, err := specOf(*task)
			if err != nil {
				return err
			}
			run.Status = protocol.OutcomeRejected
			return t.onRejected(ctx, task, steps, idx, spec, sp, run, req)
		}
		return t.passAndAdvance(ctx, task, steps, idx, step.Name+" passed")
	case pipeline.TypeReviewer:
		if !validVerdict(req.Review) {
			// the run says what really happened, not "passed"
			run.Status, run.ReasonCode = protocol.OutcomeError, strp(protocol.ReasonNoVerdict)
			return t.onError(ctx, task, steps, idx, sp, protocol.ResultRequest{
				Outcome: protocol.OutcomeError, ReasonCode: strp(protocol.ReasonNoVerdict)})
		}
		if req.Review.Verdict == protocol.VerdictChanges {
			spec, err := specOf(*task)
			if err != nil {
				return err
			}
			run.Status = protocol.OutcomeRejected
			return t.onRejected(ctx, task, steps, idx, spec, sp, run, req)
		}
		return t.passAndAdvance(ctx, task, steps, idx, "Review approved the changes")
	case pipeline.TypePullRequest:
		if req.Push == nil || req.Push.Branch == "" {
			return t.onError(ctx, task, steps, idx, sp, protocol.ResultRequest{
				Outcome: protocol.OutcomeError, ReasonCode: strp(protocol.ReasonPushFailed),
				Message: strp("The worker reported success without saying which branch it pushed.")})
		}
		task.Branch, task.HeadSHA = strp(req.Push.Branch), strp(req.Push.HeadSHA)
		repo, err := t.Q.RepositoryByID(ctx, task.RepositoryID)
		if err != nil {
			return err
		}
		if repo.Provider == dto.ProviderGitHub || repo.Provider == dto.ProviderGitLab {
			// the background job opens the PR or merge request; no lease, no slot
			step.Phase, step.LeaseExpiresAt = strp(protocol.PhaseOpenPR), nil
			if err := t.Q.SaveStep(ctx, *step); err != nil {
				return err
			}
			if err := t.saveTask(task); err != nil {
				return err
			}
			if err := t.event(ctx, *task, step.Key, "Branch "+req.Push.Branch+" pushed, opening the pull request"); err != nil {
				return err
			}
			t.F.nudgePR()
			return nil
		}
		return t.passAndAdvance(ctx, task, steps, idx, "Branch pushed")
	}
	return invalid("outcome", "A %s step cannot report a result.", step.Type)
}

func (t *Tx) onRejected(ctx context.Context, task *store.Task, steps []store.Step, idx int, spec pipeline.Spec, sp pipeline.Step, run *store.StepRun, req protocol.ResultRequest) error {
	step := &steps[idx]
	if step.Type != pipeline.TypeCheck && step.Type != pipeline.TypeReviewer {
		return invalid("outcome", "A %s step cannot be rejected.", step.Type)
	}
	if step.Type == pipeline.TypeCheck && !sp.IsBlocking() {
		// a test that only reports: the true outcome stays on the run, the step
		// passes and the task goes on (spec 5.5)
		return t.recordProblems(ctx, task, steps, idx)
	}
	// feedback for the next prompt
	if step.Type == pipeline.TypeCheck {
		if err := t.Q.InsertNote(ctx, task.ID, "check_failed", step.Key, t.checkFailureNote(task, step, sp, run, req), t.now); err != nil {
			return err
		}
	} else if req.Review != nil {
		if err := t.Q.InsertNote(ctx, task.ID, "review", step.Key, req.Review.Remarks, t.now); err != nil {
			return err
		}
	}
	of := sp.OnFail
	if of == nil || step.LoopsUsed >= of.Max {
		n := step.LoopsUsed + 1
		step.Status = dto.StepRejected
		clearRun(step)
		if err := t.Q.SaveStep(ctx, *step); err != nil {
			return err
		}
		what := step.Name + " failed"
		if step.Type == pipeline.TypeReviewer {
			what = step.Name + " asked for changes"
		}
		times := fmt.Sprintf("%d times", n)
		if n == 1 {
			times = "once"
		}
		return t.fail(ctx, task, dto.FailRoundLimit, fmt.Sprintf("%s %s, agent stopped", what, times), step.Key)
	}
	target := spec.Index(of.Goto)
	if target < 0 || target >= idx {
		return fmt.Errorf("task %d: step %q loops to %q which is not an earlier step", task.ID, sp.ID, of.Goto)
	}
	step.LoopsUsed++
	for i := idx; i > target; i-- {
		if err := t.resetPending(ctx, &steps[i]); err != nil {
			return err
		}
	}
	text := fmt.Sprintf("%s failed, back to %s (round %d of %d)", step.Name, steps[target].Name, step.LoopsUsed+1, of.Max+1)
	if step.Type == pipeline.TypeReviewer {
		text = fmt.Sprintf("%s asked for changes, back to %s (round %d of %d)", step.Name, steps[target].Name, step.LoopsUsed+1, of.Max+1)
	}
	return t.queueStep(ctx, task, &steps[target], text, false)
}

// FoundProblems is true for a step that passed although its newest run did not:
// a check that only reports (blocking: false) and found problems. The API uses
// it for StepDetail.found_problems and for the approval line; newest is the
// step's newest run, nil when there is none.
func FoundProblems(step store.Step, newest *store.StepRun) bool {
	if step.Type != pipeline.TypeCheck || step.Status != dto.StepPassed || newest == nil {
		return false
	}
	switch newest.Status {
	case protocol.OutcomeRejected, protocol.OutcomeError:
		return true
	}
	return false
}

// validVerdict is true for a review with the verdict ok or changes.
func validVerdict(r *protocol.Review) bool {
	return r != nil && (r.Verdict == protocol.VerdictOK || r.Verdict == protocol.VerdictChanges)
}

// checkFailureNote is the text the next Code prompt gets for a failed check:
// for a tester's verdict the remarks, otherwise the head of the failure and
// the last lines of the log. The log of a check with a prompt is in record
// format, so its marks are parsed away and only the script's text (kinds x and
// f) is kept.
func (t *Tx) checkFailureNote(task *store.Task, step *store.Step, sp pipeline.Step, run *store.StepRun, req protocol.ResultRequest) string {
	if sp.RunsAgent() && req.Review != nil && req.Review.Verdict == protocol.VerdictChanges {
		return fmt.Sprintf("The test %q found problems:\n\n%s", step.Name, req.Review.Remarks)
	}
	raw := t.F.Files.Tail(files.LogPath(task.ID, step.ID, run.Attempt), 200)
	if strings.Contains(raw, protocol.LogMark) {
		_, recs := protocol.ParseLog(raw)
		var lines []string
		for _, r := range recs {
			if r.Kind == protocol.LogPlain || r.Kind == protocol.LogFarm {
				lines = append(lines, r.Text)
			}
		}
		raw = strings.Join(lines, "\n")
	}
	body := strings.TrimSpace(protocol.StripLogMark(protocol.CleanText(raw)))
	head := fmt.Sprintf("The check %q failed", step.Name)
	if req.ExitCode != nil {
		head += fmt.Sprintf(" (exit code %d)", *req.ExitCode)
	}
	if req.Message != nil && *req.Message != "" {
		head += ": " + *req.Message
	}
	if body != "" {
		head += "\n\nLast lines of its output:\n" + body
	}
	return head
}

// recordProblems is the end of a check that only reports and found problems:
// the step passes and the task goes on.
func (t *Tx) recordProblems(ctx context.Context, task *store.Task, steps []store.Step, idx int) error {
	step := steps[idx]
	if err := t.event(ctx, *task, step.Key, step.Name+" found problems (it only reports)"); err != nil {
		return err
	}
	return t.passAndAdvance(ctx, task, steps, idx, "")
}

func (t *Tx) onError(ctx context.Context, task *store.Task, steps []store.Step, idx int, sp pipeline.Step, req protocol.ResultRequest) error {
	step := &steps[idx]
	code := protocol.ReasonHarnessFailed
	if req.ReasonCode != nil && *req.ReasonCode != "" {
		code = *req.ReasonCode
	}
	if step.Type == pipeline.TypeCheck && !sp.IsBlocking() && (code == protocol.ReasonHarnessFailed || code == protocol.ReasonNoVerdict) {
		return t.recordProblems(ctx, task, steps, idx)
	}
	workerMessage := ""
	if req.Message != nil {
		workerMessage = strings.TrimSpace(*req.Message)
	}
	msg := errorText(code, workerMessage)
	if code == protocol.ReasonNoVerdict && step.Type == pipeline.TypeCheck {
		msg = "The tester did not write a valid /farm/out/review.json."
	}
	if workerMessage != "" {
		if msg != "" {
			msg += " "
		}
		msg += workerMessage
	}
	return t.failStep(ctx, task, step, code, msg)
}

func (t *Tx) onQuestion(ctx context.Context, task *store.Task, step *store.Step, spec pipeline.Spec, run *store.StepRun, req protocol.ResultRequest) error {
	if req.Question == nil || strings.TrimSpace(*req.Question) == "" {
		return invalid("question", "A question result needs the question text.")
	}
	if _, err := t.adoptPatchIfAny(ctx, task, run, req); err != nil {
		return err
	}
	may := false
	if run.MayAsk != nil {
		may = *run.MayAsk
	} else { // the step started before round 3
		var err error
		if may, err = t.MayAsk(ctx, *task, spec, *step); err != nil {
			return err
		}
	}
	if !may {
		// not allowed to ask: the question is kept, the task is blocked
		title := ""
		if qs := questions.Parse(*req.Question); len(qs) > 0 {
			title = qs[0].Title
		}
		return t.failStep(ctx, task, step, dto.FailBlocked, "The agent could not continue: "+title)
	}
	clearRun(step)
	step.Status = dto.StepQueued
	if err := t.Q.SaveStep(ctx, *step); err != nil {
		return err
	}
	task.CurrentStepID = &step.ID
	return t.setTask(ctx, task, dto.TaskNeedsHuman, dto.HumanQuestion, step.Key, "The agent has a question")
}

// MayAsk is the rule of round 2 for a step that started before round 3 (its run
// has no may_ask): it may end with a question if it is the plan step, or an agent
// step in a pipeline without a plan step, and it has not asked before. A project
// function never asks. Every later run stores the answer when it starts
// (Tx.AskAllowed).
func (t *Tx) MayAsk(ctx context.Context, task store.Task, spec pipeline.Spec, step store.Step) (bool, error) {
	if task.Action != "" {
		return false, nil
	}
	if !(step.Type == pipeline.TypePlan || (step.Type == pipeline.TypeAgent && !HasPlanStep(spec))) {
		return false, nil
	}
	n, err := t.Q.CountQuestionRuns(ctx, step.ID)
	return n == 0, err
}

// AskAllowed reports whether the step at its position may end with a question,
// by what its component may do (agents.Asks*): once per step, and with
// unless_planned not when a plan step stands before it. Only plan and agent steps
// can ask, and a project function never does.
func (t *Tx) AskAllowed(ctx context.Context, task store.Task, spec pipeline.Spec, step store.Step, asks string) (bool, error) {
	if task.Action != "" || !agents.CanAsk(step.Type) {
		return false, nil
	}
	switch {
	case asks == agents.AsksOnce:
	case asks == agents.AsksUnlessPlanned && !PlannedBefore(spec, step.Position):
	default:
		return false, nil
	}
	n, err := t.Q.CountQuestionRuns(ctx, step.ID)
	return n == 0, err
}

// loopOpen reports a check or review that failed and has not passed since:
// the agent is working on its feedback.
func loopOpen(steps []store.Step) bool {
	for _, s := range steps {
		if (s.Type == pipeline.TypeCheck || s.Type == pipeline.TypeReviewer) && s.LoopsUsed > 0 && s.Status != dto.StepPassed {
			return true
		}
	}
	return false
}

func hasReport(run *store.StepRun) bool {
	return run.Report != nil && strings.TrimSpace(*run.Report) != ""
}

// textEnds reports whether nothing after steps[idx] works on changes: no pull
// request comes later, and no check or review before the next agent or plan step.
func textEnds(steps []store.Step, idx int) bool {
	next := idx + 1
	for ; next < len(steps) && !works(steps[next]); next++ {
		if steps[next].Type == pipeline.TypeCheck || steps[next].Type == pipeline.TypeReviewer {
			return false
		}
	}
	return !slices.ContainsFunc(steps[idx+1:], func(s store.Step) bool { return s.Type == pipeline.TypePullRequest })
}

// guards reports whether steps[i] is an approval with an agent or plan step after
// it. Without one, everything after the approval works on changes and is skipped
// too when there are none, checks and reviews included.
func guards(steps []store.Step, i int) bool {
	return steps[i].Type == pipeline.TypeApproval && slices.ContainsFunc(steps[i+1:], works)
}

// onNoChanges handles an agent step that may change files and passed with an
// empty cumulative patch. With a report, and no earlier
// changes or feedback still open, the work is the report: the steps up to the
// next agent or plan step are skipped, and the task completes if there is none.
// The skipping also stops at an approval that guards such a step: an approval is
// passed over only together with everything after it, so no agent and no script
// ever runs behind one that nobody gave.
// The report is a file; the agent's last message counts only when nothing after
// the step works on changes, so an agent that did nothing never turns "code, then
// a check" green. Anything else fails with no_changes.
func (t *Tx) onNoChanges(ctx context.Context, task *store.Task, steps []store.Step, idx int, run *store.StepRun, hadPatch bool) error {
	step := &steps[idx]
	fileReport := hasReport(run) && run.ReportSource != nil && *run.ReportSource == protocol.ReportFile
	fresh := !hadPatch && !loopOpen(steps)
	if !fresh || !(fileReport || (hasReport(run) && textEnds(steps, idx))) {
		msg := "The agent finished without changing any files"
		if fresh && !hasReport(run) && textEnds(steps, idx) {
			msg += " and without a report"
		}
		return t.failStep(ctx, task, step, dto.FailNoChanges, msg)
	}
	step.Status = dto.StepPassed
	step.LeaseExpiresAt, step.Phase, step.ReservedWorkerID = nil, nil, nil
	if err := t.Q.SaveStep(ctx, *step); err != nil {
		return err
	}
	text := step.Name + " finished with a report and no code changes"
	j := idx + 1
	for ; j < len(steps) && !works(steps[j]) && !guards(steps, j); j++ {
		if err := t.skip(ctx, &steps[j]); err != nil {
			return err
		}
	}
	if j >= len(steps) {
		task.CurrentStepID = &step.ID
		return t.setTask(ctx, task, dto.TaskCompleted, "", step.Key, text)
	}
	if err := t.event(ctx, *task, step.Key, text); err != nil {
		return err
	}
	return t.queueStep(ctx, task, &steps[j], "", false)
}

// adoptPatchIfAny keeps the work done so far; a missing or unknown patch is
// not an error here.
func (t *Tx) adoptPatchIfAny(ctx context.Context, task *store.Task, run *store.StepRun, req protocol.ResultRequest) (bool, error) {
	if req.Patch == nil {
		return false, nil
	}
	return t.adoptPatch(ctx, task, run, req)
}

func (t *Tx) onReleased(ctx context.Context, task *store.Task, step *store.Step, sp pipeline.Step, run *store.StepRun, req protocol.ResultRequest) error {
	if _, err := t.adoptPatchIfAny(ctx, task, run, req); err != nil {
		return err
	}
	reason := ""
	if req.ReasonCode != nil {
		reason = *req.ReasonCode
	}
	// do not hand the step straight back to a worker whose agent cannot run it
	if (reason == protocol.ReasonUsageLimit || reason == protocol.ReasonSignInRequired || reason == protocol.ReasonModelMissing) && step.WorkerID != nil && sp.Profile != "" {
		if err := t.markProfile(ctx, *step.WorkerID, sp.Profile, reason, req.LimitResetsInS); err != nil {
			return err
		}
	}
	text := step.Name + " put back in the queue"
	if r := ReasonText[reason]; r != "" {
		text += ": " + r
	}
	return t.queueStep(ctx, task, step, text, false)
}

// FallbackLimitReset is how long a profile that reached its usage limit is kept out
// when the worker says nothing about the reset; MaxLimitReset is the longest reset
// the server believes (a limit window is at most a week or so).
const (
	FallbackLimitReset = 60 * time.Minute
	MaxLimitReset      = 31 * 24 * time.Hour
)

// markProfile flags a worker's profile until its next hello. resetIn is when the
// worker expects a usage limit to reset (nil: it said nothing): a reset that is
// days away is kept, and the 60 minute fallback never shortens a later time the
// worker already reported.
func (t *Tx) markProfile(ctx context.Context, workerID int64, profile, reason string, resetIn *int) error {
	w, err := t.Q.WorkerByID(ctx, workerID)
	if err != nil {
		return err
	}
	info := store.ParseInfo(w.Info)
	for i := range info.Profiles {
		if info.Profiles[i].Name == profile {
			switch reason {
			case protocol.ReasonUsageLimit:
				info.Profiles[i].Status = protocol.ProfileLimitReached
				until := t.now.Add(FallbackLimitReset)
				if resetIn != nil && *resetIn > 0 {
					until = t.now.Add(min(time.Duration(*resetIn)*time.Second, MaxLimitReset))
				} else if cur, ok := info.AvailableAt[profile]; ok && cur.After(until) {
					until = cur // the worker said it in a hello that came first
				}
				info.AvailableAt[profile] = until
			case protocol.ReasonModelMissing:
				info.Profiles[i].Status = protocol.ProfileModelMissing
			default:
				info.Profiles[i].Status = protocol.ProfileSignInRequired
			}
		}
	}
	t.hint(dto.EventWorker, workerID)
	return t.Q.SaveHello(ctx, workerID, info.Marshal(), t.now)
}

// Heartbeat renews the leases of the steps the node lists, revives lost ones,
// stores the node's report and tells it what to stop.
func (f *Flow) Heartbeat(ctx context.Context, workerID int64, req protocol.HeartbeatRequest) (protocol.HeartbeatResponse, error) {
	resp := protocol.HeartbeatResponse{Stop: []protocol.Stop{}, Instructions: []protocol.Instruction{}, CacheClears: []protocol.CacheClear{}}
	err := f.Run(ctx, func(t *Tx) error {
		w, err := t.Q.WorkerByID(ctx, workerID)
		if err != nil {
			return err
		}
		// what the worker finished, then what is still to do (only a worker that
		// says it understands instructions is given any)
		if info := store.ParseInfo(w.Info); info.Revision >= protocol.RevisionInstall {
			for _, r := range req.InstructionResults {
				if r.ID < 1 {
					continue
				}
				if err := t.Q.FinishInstruction(ctx, workerID, r.ID, r.State, r.Message, t.now); err != nil {
					return err
				}
			}
			todo, err := t.Q.TakeInstructions(ctx, workerID, t.now)
			if err != nil {
				return err
			}
			for _, r := range todo {
				resp.Instructions = append(resp.Instructions, r.Protocol())
			}
			if len(req.InstructionResults) > 0 || len(todo) > 0 {
				t.hint(dto.EventWorker, workerID)
			}
		}
		if info := store.ParseInfo(w.Info); info.Revision >= protocol.RevisionCache {
			// the report first (it names the clears the worker finished), then what is still to do
			if req.Cache != nil {
				if err := t.Q.SaveCacheReport(ctx, workerID, CleanCacheReport(*req.Cache), t.now); err != nil {
					return err
				}
				if err := t.Q.AckCacheClears(ctx, workerID, req.Cache.Cleared); err != nil {
					return err
				}
				t.hint(dto.EventWorker, workerID)
			}
			open, err := t.Q.OpenCacheClears(ctx, workerID)
			if err != nil {
				return err
			}
			for _, c := range open {
				if c.Kind != "" && info.Revision < protocol.RevisionStorage {
					continue // an older worker would take it for an empty clear and call it done
				}
				resp.CacheClears = append(resp.CacheClears, c.Protocol())
			}
		}
		req.Cache = nil // kept in its own table, not in the raw heartbeat
		resp.Paused = w.Paused
		resp.Slots = w.EffectiveSlots()
		// problems keep their `since` while they persist
		// (one problem is its code and its message without the changing numbers)
		old := map[string]time.Time{}
		for _, p := range store.ParseProblems(w.Problems) {
			old[store.ProblemIdentity(p.Code, p.Message)] = p.Since
		}
		probs := make([]store.ProblemRec, 0, len(req.Problems))
		for _, p := range req.Problems {
			since, ok := old[store.ProblemIdentity(p.Code, p.Message)]
			if !ok {
				since = t.now
			}
			probs = append(probs, store.ProblemRec{Problem: p, Since: since})
		}
		if req.Steps == nil {
			req.Steps = []protocol.RunningStep{}
		}
		if req.Problems == nil {
			req.Problems = []protocol.Problem{}
		}
		if req.RAMCacheMB != nil { // not trusted: a size between 0 and the free memory
			c := min(max(*req.RAMCacheMB, 0), max(req.RAMFreeMB, 0))
			req.RAMCacheMB = &c
		}
		req.InstructionResults = nil // handled above; the raw heartbeat kept in the database has no free text from a worker
		hb, _ := json.Marshal(req)
		pb, _ := json.Marshal(probs)
		state := req.State
		if state != protocol.StateReady && state != protocol.StatePaused && state != protocol.StateDraining {
			state = protocol.StateReady
		}
		if err := t.Q.SaveHeartbeat(ctx, workerID, state, hb, pb, t.now); err != nil {
			return err
		}
		t.hint(dto.EventWorker, workerID)
		for _, rs := range req.Steps {
			stop, err := t.renew(ctx, workerID, rs)
			if err != nil {
				return err
			}
			if stop != "" {
				resp.Stop = append(resp.Stop, protocol.Stop{StepID: rs.StepID, Attempt: rs.Attempt, Reason: stop})
			}
		}
		return nil
	})
	return resp, err
}

// renew handles one listed step; it returns a stop reason or "".
func (t *Tx) renew(ctx context.Context, workerID int64, rs protocol.RunningStep) (string, error) {
	step, err := t.Q.StepByID(ctx, rs.StepID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return protocol.StopStale, nil
		}
		return "", err
	}
	task, err := t.Q.TaskForUpdate(ctx, step.TaskID)
	if err != nil {
		return "", err
	}
	step, err = t.Q.StepForUpdate(ctx, rs.StepID)
	if err != nil {
		return "", err
	}
	run, err := t.Q.RunForUpdate(ctx, rs.StepID, rs.Attempt)
	stale := protocol.StopStale
	if task.Status == dto.TaskCanceled || task.Status == dto.TaskFailed {
		stale = protocol.StopCanceled
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return stale, nil
		}
		return "", err
	}
	if run.WorkerID == nil || *run.WorkerID != workerID {
		return stale, nil
	}
	if !current(step, run, rs.Attempt) {
		// the worker has just sent the result and the server took it: the
		// worker is only cleaning up, there is nothing to stop
		if acceptedOutcome(run) {
			return "", nil
		}
		return stale, nil
	}
	if step.Status == dto.StepLost {
		if err := t.revive(ctx, &task, &step, &run); err != nil {
			return "", err
		}
	}
	lease := t.now.Add(t.F.Set.Lease)
	step.LeaseExpiresAt = &lease
	if rs.Phase != "" {
		step.Phase = strp(rs.Phase)
	}
	return "", t.Q.SaveStep(ctx, step)
}

// serverTimeoutMessage marks a run that the server ended because the task's
// time limit ran out (the worker did not report it).
const serverTimeoutMessage = "The task used its time limit."

// acceptedOutcome is true for a run that ended with an outcome its worker
// reported (not one the server ended: cancel, time limit).
func acceptedOutcome(run store.StepRun) bool {
	switch run.Status {
	case protocol.OutcomePassed, protocol.OutcomeRejected, protocol.OutcomeQuestion, protocol.OutcomeReleased:
		return true
	case protocol.OutcomeError:
		if run.ReasonCode != nil && *run.ReasonCode == protocol.ReasonSetupFailed && run.Message != nil && strings.HasPrefix(*run.Message, prepareTimeoutText) {
			return false
		}
		return !(run.ReasonCode != nil && *run.ReasonCode == protocol.ReasonTimeout && run.Message != nil && *run.Message == serverTimeoutMessage)
	}
	return false
}

// cutUTF8 cuts s to at most n bytes without splitting a character.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// cleanResult strips NUL bytes and invalid UTF-8 from the worker's texts, which
// Postgres text and jsonb columns would refuse.
func cleanResult(req protocol.ResultRequest) protocol.ResultRequest {
	clean := func(p *string) *string {
		if p == nil {
			return nil
		}
		s := protocol.CleanText(*p)
		return &s
	}
	req.Message, req.Question, req.ReasonCode = clean(req.Message), clean(req.Question), clean(req.ReasonCode)
	if req.Report != nil {
		r := strings.TrimSpace(cutUTF8(protocol.CleanText(*req.Report), protocol.MaxReportBytes))
		if r == "" {
			req.Report, req.ReportSource = nil, nil
		} else {
			req.Report = &r
		}
	}
	if req.Model != nil {
		m := strings.TrimSpace(cutUTF8(protocol.CleanText(*req.Model), 100))
		if m == "" {
			req.Model = nil
		} else {
			req.Model = &m
		}
	}
	if req.Review != nil {
		r := *req.Review
		r.Verdict, r.Remarks = protocol.CleanText(r.Verdict), protocol.CleanText(r.Remarks)
		req.Review = &r
	}
	return req
}

// CleanCacheReport makes a worker's cache report fit to store: the lists are cut at the
// protocol limits, a name that is not a mirror name, a repeated one, a step id below 1 and
// a negative size are dropped. Nothing in it is trusted.
func CleanCacheReport(in protocol.CacheReport) protocol.CacheReport {
	out := protocol.CacheReport{Mirrors: []protocol.CacheMirror{}, Steps: []protocol.CacheStep{}, Cleared: []int64{}}
	seen := map[string]bool{}
	for _, m := range in.Mirrors {
		if len(out.Mirrors) >= protocol.MaxCacheMirrors {
			break
		}
		if !protocol.ValidMirrorName(m.Name) || seen[m.Name] {
			continue
		}
		seen[m.Name] = true
		out.Mirrors = append(out.Mirrors, protocol.CacheMirror{Name: m.Name, Bytes: cacheBytes(m.Bytes)})
	}
	ids := map[int64]bool{}
	for _, st := range in.Steps {
		if len(out.Steps) >= protocol.MaxCacheSteps {
			break
		}
		if st.StepID < 1 || ids[st.StepID] {
			continue
		}
		ids[st.StepID] = true
		out.Steps = append(out.Steps, protocol.CacheStep{StepID: st.StepID, Bytes: cacheBytes(st.Bytes)})
	}
	kinds := map[string]bool{}
	for _, it := range in.Storage {
		if !protocol.ValidStorageKind(it.Kind) || kinds[it.Kind] {
			continue
		}
		kinds[it.Kind] = true
		out.Storage = append(out.Storage, protocol.StorageItem{Kind: it.Kind, Bytes: cacheBytes(it.Bytes), Count: cacheBytes(it.Count)})
	}
	return out
}

// CleanUsage makes a worker's usage report fit to store. Nothing in it is trusted: no
// negative number and none too big to add up, no cost that is not a number, at most
// protocol.MaxUsageModels models (the first ones), their names cleaned and cut, and a model
// named twice counted once. Usage.InputTokens, OutputTokens and CostUSD keep their meaning.
func CleanUsage(in protocol.Usage) protocol.Usage {
	out := protocol.Usage{InputTokens: cacheBytes(in.InputTokens), OutputTokens: cacheBytes(in.OutputTokens), CostUSD: cleanCost(in.CostUSD)}
	at := map[string]int{}
	for _, m := range in.Models {
		name := protocol.CleanText(protocol.StripLogMark(m.Model))
		name = strings.TrimSpace(name)
		if len(name) > protocol.MaxUsageModelName {
			name = strings.ToValidUTF8(name[:protocol.MaxUsageModelName], "")
		}
		c := protocol.ModelUsage{Model: name, InputTokens: cacheBytes(m.InputTokens), CacheReadTokens: cacheBytes(m.CacheReadTokens), CacheWriteTokens: cacheBytes(m.CacheWriteTokens),
			OutputTokens: cacheBytes(m.OutputTokens), ReasoningTokens: min(cacheBytes(m.ReasoningTokens), cacheBytes(m.OutputTokens)), CostUSD: cleanCost(m.CostUSD)}
		if i, ok := at[name]; ok {
			o := &out.Models[i]
			o.InputTokens, o.CacheReadTokens, o.CacheWriteTokens = min(o.InputTokens+c.InputTokens, 1<<50), min(o.CacheReadTokens+c.CacheReadTokens, 1<<50), min(o.CacheWriteTokens+c.CacheWriteTokens, 1<<50)
			o.OutputTokens, o.ReasoningTokens, o.CostUSD = min(o.OutputTokens+c.OutputTokens, 1<<50), min(o.ReasoningTokens+c.ReasoningTokens, 1<<50), o.CostUSD+c.CostUSD
			continue
		}
		if len(out.Models) >= protocol.MaxUsageModels {
			continue
		}
		at[name] = len(out.Models)
		out.Models = append(out.Models, c)
	}
	return out
}

// cleanCost keeps a reported cost in dollars between 0 and a million; NaN and infinity become 0.
func cleanCost(c float64) float64 {
	if math.IsNaN(c) || math.IsInf(c, 0) || c < 0 {
		return 0
	}
	return min(c, 1e6)
}

// cacheBytes keeps a size a worker reports in a range whose sums cannot overflow (1 PiB).
func cacheBytes(n int64) int64 { return min(max(n, 0), 1<<50) }
