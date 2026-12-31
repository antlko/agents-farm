package flow_test

import (
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

const sReviewBack1 = "  - {id: review, type: reviewer, name: Review, profile: claude, on_reject: {goto: code, max: 1}}\n"

func harnessFailed(k *testkit.Kit, w store.Worker, a protocol.Assignment, msg string) {
	k.T.Helper()
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), Message: sp(msg), DurationS: 1}))
}

func flowErr(t *testing.T, err error, code, field string) {
	t.Helper()
	fe, ok := err.(*flow.Error)
	if !ok || fe.Code != code || (field != "" && fe.Fields[field] == "") {
		t.Fatalf("want %s on %q, got %#v", code, field, err)
	}
}

func noteKinds(k *testkit.Kit, id int64) []string {
	notes, err := k.St.Q().NotesOfTask(k.Ctx, id)
	k.Must(err)
	var out []string
	for _, n := range notes {
		out = append(out, n.Kind+"/"+n.StepKey+"/"+n.Body)
	}
	return out
}

func TestRetryOfACanceledTaskBeforeItStarted(t *testing.T) {
	k, _, task := stateKit(t, sCode+sApprove)
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	got := k.Reload(task.ID)
	if acts := flow.Actions(got, k.Steps(task.ID)); len(acts) != 1 || acts[0] != dto.ActionRetry {
		t.Fatalf("actions %v", acts)
	}
	if from := flow.RetryFrom(got, k.Steps(task.ID)); len(from) != 1 || from[0] != "code" {
		t.Fatalf("from %v", from)
	}
	k.Must(k.F.Retry(k.Ctx, task.ID))
	if got := k.Reload(task.ID); got.Status != "queued" || got.FinishedAt != nil {
		t.Fatalf("task %s", got.Status)
	}
	if s := k.Step(task.ID, "code"); s.Status != "queued" || s.Attempt != 2 {
		t.Fatalf("step %+v", s)
	}
}

func TestRetryOfATaskCanceledWhileRunningKeepsTheRunAndStartsANewAttempt(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	a := k.MustClaim(w)
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Text: "  also the empty case  "}))
	if got := k.Reload(task.ID); got.Status != "queued" {
		t.Fatal(got.Status)
	}
	if ev := events(k, task.ID); !strings.Contains(ev, "Retry: Code queued again: also the empty case") {
		t.Errorf("timeline: %s", ev)
	}
	runs := runsOf(k, task.ID, "code")
	if len(runs) != 1 || runs[0].Status != "canceled" {
		t.Fatalf("the canceled run stays: %+v", runs)
	}
	b := k.MustClaim(w)
	if b.Attempt != a.Attempt+1 || !strings.Contains(b.Prompt, "also the empty case") {
		t.Fatalf("attempt %d, prompt %q", b.Attempt, b.Prompt)
	}
	// a stale result of the canceled attempt is refused
	if err := k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 1}); err == nil {
		t.Fatal("the old attempt must stay stale")
	}
}

func TestRetryOfATaskCanceledAtAnApproval(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove+sPR)
	k.Pass(w, k.MustClaim(w))
	if got := k.Reload(task.ID); got.Status != "needs_human" {
		t.Fatal(got.Status)
	}
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	got := k.Reload(task.ID)
	if from := flow.RetryFrom(got, k.Steps(task.ID)); strings.Join(from, ",") != "code,approve" {
		t.Fatalf("from %v", from)
	}
	// plain: the approval waits again, nothing runs behind it
	k.Must(k.F.Retry(k.Ctx, task.ID))
	got = k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != dto.HumanApproval || got.PatchPath == nil {
		t.Fatalf("%s %s", got.Status, str(got.HumanReason))
	}
	if s := k.Step(task.ID, "approve"); s.Status != "queued" {
		t.Fatal(statuses(k, task.ID))
	}
	// from the code: the changes stay and the approval has to be given again
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "code", Text: "smaller, please"}))
	got = k.Reload(task.ID)
	if got.Status != "queued" || got.PatchPath == nil {
		t.Fatalf("the changes stay: %s", got.Status)
	}
	if statuses(k, task.ID) != "code=queued approve=pending pr=pending" {
		t.Fatal(statuses(k, task.ID))
	}
	if c := k.MustClaim(w); !c.HasPatch || !strings.Contains(c.Prompt, "smaller, please") {
		t.Fatalf("the second run starts from the changes: %v", c.HasPatch)
	}
}

func TestRetryOfAFailedCodeStepAddsNotesForBothSteps(t *testing.T) {
	k, w, task := stateKit(t, sPlan+sCode+sApprove)
	k.Pass(w, k.MustClaim(w))
	harnessFailed(k, w, k.MustClaim(w), "boom")
	got := k.Reload(task.ID)
	if from := flow.RetryFrom(got, k.Steps(task.ID)); strings.Join(from, ",") != "plan,code" {
		t.Fatalf("from %v", from)
	}
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "plan", Text: "also cover X"}))
	want := "retry/code/The agent stopped with an error. boom|retry/plan/Code: The agent stopped with an error. boom|restart/plan/also cover X"
	if got := strings.Join(noteKinds(k, task.ID), "|"); got != want {
		t.Fatalf("notes\n%s\nwant\n%s", got, want)
	}
	if statuses(k, task.ID) != "plan=queued code=pending approve=pending" {
		t.Fatal(statuses(k, task.ID))
	}
	if ev := events(k, task.ID); !strings.Contains(ev, "Retry from Plan: also cover X") {
		t.Errorf("timeline: %s", ev)
	}
	// the plan of the first run is still the newest report of the step, the plan agent sees the text
	a := k.MustClaim(w)
	if a.Step.Key != "plan" || !strings.Contains(a.Prompt, "also cover X") || a.Attempt != 2 {
		t.Fatalf("%s %d %q", a.Step.Key, a.Attempt, a.Prompt)
	}
}

func TestRetryAfterTheRoundLimitStartsFromAChosenStepAndResetsTheRounds(t *testing.T) {
	k, w, task := stateKit(t, sCode+sReviewBack1+sApprove)
	for i := 0; i < 2; i++ {
		k.Pass(w, k.MustClaim(w))
		k.Must(k.Result(w, k.MustClaim(w), changes("Not yet.")))
	}
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailRoundLimit {
		t.Fatalf("%s %s", got.Status, str(got.FailureCode))
	}
	if acts := flow.Actions(got, k.Steps(task.ID)); strings.Join(acts, ",") != "send_back,retry" {
		t.Fatalf("actions %v", acts)
	}
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "code"}))
	if s := k.Step(task.ID, "review"); s.LoopsUsed != 0 || s.Status != "pending" {
		t.Fatalf("%+v", s)
	}
	if s := k.Step(task.ID, "code"); s.LoopsUsed != 0 || s.Status != "queued" {
		t.Fatalf("%+v", s)
	}
}

func TestRetryAfterTheTimeLimitWithAndWithoutALargerLimit(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	a := k.MustClaim(w)
	k.Must(k.F.Started(k.Ctx, w.ID, a.StepID, a.Attempt, "base1"))
	reason := protocol.ReasonTimeout
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", DurationS: 7300, ReasonCode: &reason, Message: sp("slow")}))
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", DurationS: 7300, ReasonCode: &reason, Message: sp("slow")}))
	flowErr(t, k.F.Retry(k.Ctx, task.ID), dto.ErrInvalid, "time_limit_s")
	flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{TimeLimitS: 7000}), dto.ErrInvalid, "time_limit_s")
	flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{TimeLimitS: dto.MaxTimeLimitS + 1}), dto.ErrInvalid, "time_limit_s")
	flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{TimeLimitS: -5}), dto.ErrInvalid, "time_limit_s")
	if got := k.Reload(task.ID); got.Status != "failed" || got.TimeLimitS != 7200 {
		t.Fatalf("a refused retry changes nothing: %s %d", got.Status, got.TimeLimitS)
	}
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{TimeLimitS: 4 * 3600}))
	if got := k.Reload(task.ID); got.Status != "queued" || got.TimeLimitS != 4*3600 {
		t.Fatalf("%s %d", got.Status, got.TimeLimitS)
	}
	if ev := events(k, task.ID); !strings.Contains(ev, "Time limit set to 4 h") {
		t.Errorf("timeline: %s", ev)
	}
	// the same retry for a task that has time left needs no limit
	k2, w2, task2 := stateKit(t, sCode+sApprove)
	harnessFailed(k2, w2, k2.MustClaim(w2), "boom")
	k2.Must(k2.F.Retry(k2.Ctx, task2.ID))
	if got := k2.Reload(task2.ID); got.TimeLimitS != 7200 {
		t.Fatalf("the limit stays: %d", got.TimeLimitS)
	}
}

func TestRetryOfALostStepFromAnEarlierStep(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w1 := k.Worker("windows", 2, nil)
	k.Worker("office", 2, nil)
	task := k.Task(p, r, k.Spec("name: T\nsteps:\n"+sPlan+sCode), func(in *flow.NewTaskInput) { in.OnNodeLost = "ask" })
	k.Pass(w1, k.MustClaim(w1))
	a := k.MustClaim(w1)
	k.Must(k.F.Started(k.Ctx, w1.ID, a.StepID, a.Attempt, "base1"))
	k.Clock.Advance(61 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	got := k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != dto.HumanWorkerLost {
		t.Fatalf("%s %s", got.Status, str(got.HumanReason))
	}
	if from := flow.RetryFrom(got, k.Steps(task.ID)); strings.Join(from, ",") != "plan,code" {
		t.Fatalf("from %v", from)
	}
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "plan", Text: "again"}))
	if statuses(k, task.ID) != "plan=queued code=pending" {
		t.Fatal(statuses(k, task.ID))
	}
	// a lost step with the "wait" choice is not a failure: only the worker-lost route may use it
	got = k.Reload(task.ID)
	flowErr(t, k.F.WorkerLost(k.Ctx, task.ID, dto.WorkerLostRetry), dto.ErrWrongState, "")
}

func TestRetryWithAWrongFromIsRefused(t *testing.T) {
	k, w, task := stateKit(t, sPlan+sCode+sApprove)
	harnessFailed(k, w, k.MustClaim(w), "boom") // the plan fails: the task stands at it
	for _, from := range []string{"nope", "code", "approve"} {
		flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: from}), dto.ErrInvalid, "from")
	}
	if got := k.Reload(task.ID); got.Status != "failed" {
		t.Fatal(got.Status)
	}
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "plan"}))
}

func TestRetryNeverGoesBackBeforeAPassedPullRequest(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove+sPR+sFix)
	play(k, w, task.ID, "code patch")
	play(k, w, task.ID, "approve")
	play(k, w, task.ID, "pr ok")
	harnessFailed(k, w, k.MustClaim(w), "boom") // Fix fails
	got := k.Reload(task.ID)
	if from := flow.RetryFrom(got, k.Steps(task.ID)); strings.Join(from, ",") != "fix" {
		t.Fatalf("what is pushed stays pushed: %v", from)
	}
	for _, from := range []string{"code", "approve", "pr"} {
		flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: from}), dto.ErrInvalid, "from")
	}
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "fix"}))
	if s := k.Step(task.ID, "pr"); s.Status != "passed" {
		t.Fatalf("the pull request stays passed: %s", s.Status)
	}
}

func TestRetryWithAChangedStepListOrBadSettingIsRefused(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	harnessFailed(k, w, k.MustClaim(w), "boom")
	cur := func() pipeline.Spec {
		s, err := flow.SpecOf(k.Reload(task.ID))
		k.Must(err)
		return s
	}
	cases := map[string]func(*pipeline.Spec){
		"a step added": func(s *pipeline.Spec) {
			s.Steps = append(s.Steps, pipeline.Step{ID: "x", Type: pipeline.TypeApproval, Name: "X"})
		},
		"a step removed": func(s *pipeline.Spec) { s.Steps = s.Steps[:1] },
		"reordered":      func(s *pipeline.Spec) { s.Steps[0], s.Steps[1] = s.Steps[1], s.Steps[0] },
		"another id":     func(s *pipeline.Spec) { s.Steps[0].ID = "other" },
		"another type":   func(s *pipeline.Spec) { s.Steps[0].Type = pipeline.TypeReviewer },
	}
	for name, change := range cases {
		s := cur()
		change(&s)
		if err := k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Pipeline: &s}); err == nil {
			t.Errorf("%s: must be refused", name)
		} else {
			flowErr(t, err, dto.ErrInvalid, "pipeline")
		}
	}
	// a setting the step does not allow names the step and the field
	s := cur()
	s.Steps[0].Profile = "no-such-profile"
	s.Steps[0].Worker = "no-such-worker"
	err := k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Pipeline: &s})
	flowErr(t, err, dto.ErrInvalid, "steps.code.worker")
	if got := k.Reload(task.ID); got.Status != "failed" || strings.Contains(string(got.Pipeline), "no-such-worker") {
		t.Fatal("a refused retry changes nothing")
	}
	// a valid change: another name and model reach the step rows and the next claim
	s = cur()
	s.Steps[0].Name = "Build"
	s.Steps[0].Model = "claude-sonnet-4-6"
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Pipeline: &s}))
	if st := k.Step(task.ID, "code"); st.Name != "Build" {
		t.Fatalf("the step row follows the copy: %q", st.Name)
	}
	if a := k.MustClaim(w); a.Step.Name != "Build" || a.Model != "claude-sonnet-4-6" {
		t.Fatalf("assignment %q %q", a.Step.Name, a.Model)
	}
	if ev := events(k, task.ID); !strings.Contains(ev, "Changed for this task: Build") {
		t.Errorf("timeline: %s", ev)
	}
}

func TestRetryOfAProjectFunctionRefusesAPipelineAndTakesAMessage(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	task, err := k.Action(p, r, "setup", "Set up the project")
	k.Must(err)
	harnessFailed(k, w, k.MustClaim(w), "boom")
	spec, _ := flow.SpecOf(k.Reload(task.ID))
	flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Pipeline: &spec}), dto.ErrInvalid, "pipeline")
	// a message works for a function too, and reaches its prompt
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Text: "look at the CI files too"}))
	if a := k.MustClaim(w); !strings.Contains(a.Prompt, "## Added by the user later\n\nlook at the CI files too") {
		t.Fatalf("prompt %q", a.Prompt)
	}
}

func TestRetryInAnArchivedProjectIsRefused(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	harnessFailed(k, w, k.MustClaim(w), "boom")
	k.Must(k.St.Q().ArchiveProject(k.Ctx, task.ProjectID, k.Clock.Now()))
	flowErr(t, k.F.Retry(k.Ctx, task.ID), dto.ErrWrongState, "")
	if acts := flow.ActionsIn(k.Reload(task.ID), k.Steps(task.ID), 0, flow.ActionEnv{ProjectArchived: true}); len(acts) != 0 {
		t.Fatalf("actions %v", acts)
	}
}

func TestRetryMessageIsLimitedAndTrimmed(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	harnessFailed(k, w, k.MustClaim(w), "boom")
	flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Text: strings.Repeat("я", dto.MaxRetryTextLen+1)}), dto.ErrInvalid, "text")
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Text: strings.Repeat("я", dto.MaxRetryTextLen)}))
	notes, err := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	k.Must(err)
	if len(flow.RetryMessages(notes)) != 1 {
		t.Fatalf("one message: %d", len(flow.RetryMessages(notes)))
	}
}

func TestRetryOnlyWhenItsStateAllowsIt(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	flowErr(t, k.F.Retry(k.Ctx, task.ID), dto.ErrWrongState, "") // queued
	a := k.MustClaim(w)
	flowErr(t, k.F.Retry(k.Ctx, task.ID), dto.ErrWrongState, "") // running
	k.Pass(w, a)
	flowErr(t, k.F.Retry(k.Ctx, task.ID), dto.ErrWrongState, "") // approval
	k.Approve(task.ID)
	flowErr(t, k.F.Retry(k.Ctx, task.ID), dto.ErrWrongState, "") // completed
	if got := flow.RetryFrom(k.Reload(task.ID), k.Steps(task.ID)); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestRetryClearsTheEditedPullRequestTextOnlyWhenAgentWorkWillBeRedone(t *testing.T) {
	k, w, task := stateKit(t, sPlan+sCode+sApprove+sPR)
	k.Pass(w, k.MustClaim(w))
	k.Pass(w, k.MustClaim(w))
	k.Must(k.St.Q().SetPRText(k.Ctx, task.ID, "My title", "", ""))
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "approve"}))
	if r, _ := k.St.Q().TaskByID(k.Ctx, task.ID); r.PRTitle != "My title" {
		t.Fatalf("no agent step is redone: the text stays: %q", r.PRTitle)
	}
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "code"}))
	if r, _ := k.St.Q().TaskByID(k.Ctx, task.ID); r.PRTitle != "" {
		t.Fatalf("code is redone: %q", r.PRTitle)
	}
}

// The dashboard relies on it: whenever retry or retry_elsewhere is offered, there is a step to start from.
func TestRetryFromIsNeverEmptyWhenARetryIsOffered(t *testing.T) {
	check := func(k *testkit.Kit, id int64, what string) {
		t.Helper()
		task, steps := k.Reload(id), k.Steps(id)
		acts := flow.Actions(task, steps)
		offered := hasAction(acts, dto.ActionRetry) || hasAction(acts, dto.ActionRetryElsewhere)
		if from := flow.RetryFrom(task, steps); offered && len(from) == 0 {
			t.Errorf("%s: %v offered, retry_from empty", what, acts)
		} else if !offered && len(from) > 0 && task.Status != dto.TaskNeedsHuman {
			t.Errorf("%s: retry_from %v without an action %v", what, from, acts)
		}
	}
	k, w, task := stateKit(t, sCode+sApprove+sPR+sFix)
	check(k, task.ID, "queued")
	a := k.MustClaim(w)
	k.Must(k.F.Started(k.Ctx, w.ID, a.StepID, a.Attempt, "base1"))
	check(k, task.ID, "running")
	k.Clock.Advance(61 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	check(k, task.ID, "lost / asks")
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	check(k, task.ID, "canceled")
	k.Must(k.F.Retry(k.Ctx, task.ID))
	play(k, w, task.ID, "code patch")
	check(k, task.ID, "approval")
	play(k, w, task.ID, "approve")
	play(k, w, task.ID, "pr ok")
	harnessFailed(k, w, k.MustClaim(w), "boom")
	check(k, task.ID, "failed after a pushed pull request")
}

// a step that is done and cannot run again (its worker or model may be gone since) does
// not stand in the way of changing the ones that do run; one the work can go back to does
func TestRetryChecksOnlyTheStepsThatCanRunAgain(t *testing.T) {
	k, w, task := stateKit(t, sPlan+sCode+sReviewBack1+sApprove)
	k.Must(k.Result(w, k.MustClaim(w), protocol.ResultRequest{Outcome: "passed", Report: sp("# Plan\n\nDo it."), ReportSource: sp(protocol.ReportFile), DurationS: 1}))
	k.Pass(w, k.MustClaim(w))
	harnessFailed(k, w, k.MustClaim(w), "boom")
	broken := func(key string) pipeline.Spec {
		s, err := flow.SpecOf(k.Reload(task.ID))
		k.Must(err)
		for i := range s.Steps {
			if s.Steps[i].ID == key {
				s.Steps[i].Worker = "gone"
			}
			if s.Steps[i].ID == "review" {
				s.Steps[i].Model = "claude-sonnet-4-6"
			}
		}
		return s
	}
	// the review can send the work back to the code, so the code is checked too
	s := broken("code")
	flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "review", Pipeline: &s}), dto.ErrInvalid, "steps.code.worker")
	// the plan runs again only when the retry starts there
	s = broken("plan")
	flowErr(t, k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "plan", Pipeline: &s}), dto.ErrInvalid, "steps.plan.worker")
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "review", Pipeline: &s}))
	if a := k.MustClaim(w); a.Step.Key != "review" || a.Model != "claude-sonnet-4-6" {
		t.Fatalf("assignment %s %q", a.Step.Key, a.Model)
	}
}
