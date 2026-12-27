package flow_test

import (
	"strconv"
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

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func fail(code string, msg string) protocol.ResultRequest {
	return protocol.ResultRequest{Outcome: "rejected", ExitCode: new(int), Message: &msg, DurationS: 3, ReasonCode: nil}
}

// farm builds a kit with one project, one 4-slot worker and a Default task.
func farm(t *testing.T) (*testkit.Kit, store.Worker, store.Task) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 4, nil)
	task := k.Task(p, r, k.FullSpec(), nil)
	return k, w, task
}

func TestTaskCreated(t *testing.T) {
	k, _, task := farm(t)
	steps := k.Steps(task.ID)
	if len(steps) != 5 || task.Status != "queued" || task.Title != "Add a card limit" {
		t.Fatalf("task: %+v", task)
	}
	if steps[0].Status != "queued" || steps[0].Attempt != 1 || steps[0].QueuedAt == nil {
		t.Fatalf("first step: %+v", steps[0])
	}
	for _, s := range steps[1:] {
		if s.Status != "pending" || s.Attempt != 0 {
			t.Fatalf("later step %s: %+v", s.Key, s)
		}
	}
	if steps[1].Slots != 2 || steps[0].Slots != 1 {
		t.Fatalf("slots %d %d", steps[0].Slots, steps[1].Slots)
	}
	if task.CurrentStepID == nil || *task.CurrentStepID != steps[0].ID {
		t.Fatal("current step")
	}
}

func TestCreateTaskValidation(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.TestCommand = "" })
	_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: k.FullSpec()})
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid || !strings.Contains(fe.Msg, "The step Tests needs a script or a prompt.") {
		t.Fatalf("want a no-script error, got %v", err)
	}
	spec := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, secrets: [NOPE]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	_, err = k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: spec})
	if fe, ok := err.(*flow.Error); !ok || !strings.Contains(fe.Msg, "NOPE") {
		t.Fatalf("want missing secret error, got %v", err)
	}
	_, err = k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "  ", Spec: spec})
	if err == nil {
		t.Fatal("blank description accepted")
	}
}

func TestClaimedAndPassedAdvances(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	if a.Step.Key != "code" || a.Attempt != 1 || a.TaskID != task.ID || a.Profile != "claude" || a.Slots != 1 {
		t.Fatalf("assignment %+v", a)
	}
	if a.TimeoutS != 7200 || a.Repo.BaseBranch != "main" || a.SetupCommand != "make deps" || !strings.Contains(a.Prompt, "Add a card limit") {
		t.Fatalf("assignment fields %+v", a)
	}
	s := k.Step(task.ID, "code")
	if s.Status != "running" || s.WorkerID == nil || *s.WorkerID != w.ID || s.LeaseExpiresAt == nil || !s.LeaseExpiresAt.Equal(k.Clock.Now().Add(60*time.Second)) {
		t.Fatalf("running step %+v", s)
	}
	run, err := k.St.Q().RunByStepAttempt(k.Ctx, s.ID, 1)
	if err != nil || run.StartedAt != nil || run.Status != "running" {
		t.Fatalf("run %+v %v", run, err)
	}
	if got := k.Reload(task.ID); got.Status != "running" || got.StartedAt == nil {
		t.Fatalf("task %+v", got)
	}
	k.Pass(w, a)
	got := k.Reload(task.ID)
	if got.Status != "queued" || got.Additions != 2 || !got.TestsChanged || got.PatchPath == nil {
		t.Fatalf("after code: %+v", got)
	}
	if s := k.Step(task.ID, "test"); s.Status != "queued" || s.Attempt != 1 {
		t.Fatalf("check not queued: %+v", s)
	}
	// the check asks for 2 slots and the reviewer prompt gets the diff
	c := k.MustClaim(w)
	if c.Step.Key != "test" || c.Slots != 2 || c.Run != "make test" || c.Limits.CPUs != 4 || c.Limits.MemoryMB != 8192 || !c.HasPatch {
		t.Fatalf("check assignment %+v", c)
	}
	k.Pass(w, c)
	rv := k.MustClaim(w)
	if rv.Step.Key != "review" || !strings.Contains(rv.Prompt, "+y") || !strings.Contains(rv.Prompt, "Tests: passed") {
		t.Fatalf("review assignment: %+v", rv)
	}
	k.Pass(w, rv)
	got = k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != "approval" {
		t.Fatalf("want approval wait, got %s/%s", got.Status, str(got.HumanReason))
	}
	if ap := k.Step(task.ID, "approve"); ap.Status != "queued" || ap.WorkerID != nil {
		t.Fatalf("approval holds a slot: %+v", ap)
	}
	if r := k.Claim(w); r.Assignment != nil {
		t.Fatal("an approval step must never be claimed")
	}
}

func TestAgentWithoutChangesFails(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	sum := k.Upload(a, "")
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", Patch: &protocol.PatchInfo{SHA256: sum}}))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailNoChanges || str(got.FailureMessage) != "The agent finished without changing any files" {
		t.Fatalf("got %s %s %s", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	if k.Step(task.ID, "code").Status != "error" {
		t.Fatal("step must be error")
	}
	// no patch at all counts as empty too
	p2, r2 := k.Project("b", nil)
	t2 := k.Task(p2, r2, k.FullSpec(), nil)
	a2 := k.MustClaim(w)
	if a2.TaskID != t2.ID {
		t.Fatalf("claimed %d", a2.TaskID)
	}
	k.Must(k.Result(w, a2, protocol.ResultRequest{Outcome: "passed"}))
	if g := k.Reload(t2.ID); str(g.FailureCode) != dto.FailNoChanges {
		t.Fatalf("no patch: %s", str(g.FailureCode))
	}
}

func TestPatchMustBeUploaded(t *testing.T) {
	k, w, _ := farm(t)
	a := k.MustClaim(w)
	err := k.Result(w, a, protocol.ResultRequest{Outcome: "passed", Patch: &protocol.PatchInfo{SHA256: "deadbeef"}})
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid {
		t.Fatalf("want invalid, got %v", err)
	}
}

// toCheck advances a fresh Default task to a claimed check step.
func toCheck(t *testing.T) (*testkit.Kit, store.Worker, store.Task, protocol.Assignment) {
	k, w, task := farm(t)
	k.Pass(w, k.MustClaim(w))
	return k, w, task, k.MustClaim(w)
}

func TestRejectedCheckLoopsBackThenRoundLimit(t *testing.T) {
	k, w, task, c := toCheck(t)
	if c.Step.Key != "test" {
		t.Fatal(c.Step.Key)
	}
	// write a log so the note has a tail
	k.Must(k.Files.Append("tasks/"+itoa(task.ID)+"/"+itoa(c.StepID)+"-1.log", []byte("FAIL TestLimit\nexpected 3 got 4\n")))
	k.Must(k.Result(w, c, fail("", "tests failed")))
	st := k.Step(task.ID, "test")
	code := k.Step(task.ID, "code")
	if st.LoopsUsed != 1 || st.Status != "pending" || code.Status != "queued" || code.Attempt != 2 {
		t.Fatalf("loop: test=%+v code=%+v", st, code)
	}
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	if len(notes) != 1 || notes[0].Kind != "check_failed" || !strings.Contains(notes[0].Body, "expected 3 got 4") {
		t.Fatalf("notes %+v", notes)
	}
	a := k.MustClaim(w)
	if !strings.Contains(a.Prompt, "expected 3 got 4") || !a.HasPatch {
		t.Fatalf("retry prompt lacks the failure or patch: %+v", a)
	}
	// the cumulative patch is replaced by the new upload
	k.Pass(w, a)
	// fail the check 3 more times: rounds 2,3 loop, the 4th run hits the limit
	for round := 2; round <= 4; round++ {
		c = k.MustClaim(w)
		k.Must(k.Result(w, c, fail("", "again")))
		if round < 4 {
			k.Pass(w, k.MustClaim(w))
		}
	}
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailRoundLimit || str(got.FailureMessage) != "Tests failed 4 times, agent stopped" {
		t.Fatalf("want round limit, got %s %s %q", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	if k.Step(task.ID, "test").Status != "rejected" {
		t.Fatal("the rejecting step must stay rejected")
	}
}

func TestRejectedCheckWithBinaryLogAndNulRemarks(t *testing.T) {
	k, w, task, c := toCheck(t)
	k.Must(k.Files.Append("tasks/"+itoa(task.ID)+"/"+itoa(c.StepID)+"-1.log", []byte("ok line\x00nul\xff latin \xe9 end\n")))
	msg := "bad\x00msg\xff"
	k.Must(k.Result(w, c, protocol.ResultRequest{Outcome: "rejected", Message: &msg}))
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	if len(notes) != 1 || !strings.Contains(notes[0].Body, "ok linenul latin  end") {
		t.Fatalf("notes %+v", notes)
	}
	k.Pass(w, k.MustClaim(w))
	k.Pass(w, k.MustClaim(w))
	rv := k.MustClaim(w)
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "rejected", Review: &protocol.Review{Verdict: "changes", Remarks: "fix\x00it\xff"}}))
	notes, _ = k.St.Q().NotesOfTask(k.Ctx, task.ID)
	if len(notes) != 2 || notes[1].Body != "fixit" {
		t.Fatalf("notes %+v", notes)
	}
}

func TestRejectedReviewLoopsToCode(t *testing.T) {
	k, w, task, c := toCheck(t)
	k.Pass(w, c)
	rv := k.MustClaim(w)
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "rejected", Review: &protocol.Review{Verdict: "changes", Remarks: "rename the helper"}}))
	if s := k.Step(task.ID, "review"); s.LoopsUsed != 1 || s.Status != "pending" {
		t.Fatalf("review %+v", s)
	}
	if s := k.Step(task.ID, "test"); s.Status != "pending" {
		t.Fatalf("test must be reset too: %+v", s)
	}
	a := k.MustClaim(w)
	if a.Step.Key != "code" || !strings.Contains(a.Prompt, "rename the helper") {
		t.Fatalf("code retry: %+v", a)
	}
	// a reviewer that answers passed with verdict changes is a rejection as well
	k.Pass(w, a)
	k.Pass(w, k.MustClaim(w))
	rv = k.MustClaim(w)
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "passed", Review: &protocol.Review{Verdict: "changes", Remarks: "more"}}))
	if s := k.Step(task.ID, "review"); s.LoopsUsed != 2 {
		t.Fatalf("loops %d", s.LoopsUsed)
	}
	// the third rejection exceeds max 2
	k.Pass(w, k.MustClaim(w))
	k.Pass(w, k.MustClaim(w))
	rv = k.MustClaim(w)
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "rejected", Review: &protocol.Review{Verdict: "changes", Remarks: "no"}}))
	got := k.Reload(task.ID)
	if str(got.FailureCode) != dto.FailRoundLimit || !strings.Contains(str(got.FailureMessage), "Review asked for changes 3 times") {
		t.Fatalf("got %s %q", str(got.FailureCode), str(got.FailureMessage))
	}
}

func TestReviewerWithoutVerdictErrors(t *testing.T) {
	k, w, task, c := toCheck(t)
	k.Pass(w, c)
	rv := k.MustClaim(w)
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "passed"}))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != protocol.ReasonNoVerdict {
		t.Fatalf("got %s %s", got.Status, str(got.FailureCode))
	}
}

func TestErrorResultFailsWithReason(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	rc, msg := protocol.ReasonSetupFailed, "make deps exited 2"
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", ReasonCode: &rc, Message: &msg}))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != "setup_failed" || !strings.Contains(str(got.FailureMessage), "make deps exited 2") {
		t.Fatalf("got %s %s %q", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	// retry (other failures) queues the same step again
	k.Must(k.F.Retry(k.Ctx, task.ID))
	got = k.Reload(task.ID)
	s := k.Step(task.ID, "code")
	if got.Status != "queued" || got.FailureCode != nil || s.Status != "queued" || s.Attempt != 2 {
		t.Fatalf("retry: %+v %+v", got, s)
	}
	if err := k.F.Retry(k.Ctx, task.ID); err == nil {
		t.Fatal("retrying a queued task must fail")
	}
}

func TestQuestionAnswerContinuesWithWork(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 4, nil)
	// no built-in component asks: the step says it may
	task := k.Task(p, r, k.Spec(strings.Replace(pipeline.OldDefaultYAML, "type: agent, profile: claude}", "type: agent, profile: claude, asks: once}", 1)), nil)
	a := k.MustClaim(w)
	sum := k.Upload(a, testkit.SamplePatch)
	q := "Which database?"
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "question", Question: &q, Patch: &protocol.PatchInfo{SHA256: sum, Additions: 2}}))
	got := k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != "question" || got.PatchPath == nil {
		t.Fatalf("got %+v", got)
	}
	if k.Claim(w).Assignment != nil {
		t.Fatal("a step waiting for an answer must not be claimed")
	}
	if err := k.F.Answer(k.Ctx, task.ID, " "); err == nil {
		t.Fatal("blank answer accepted")
	}
	k.Must(k.F.Answer(k.Ctx, task.ID, "Postgres"))
	b := k.MustClaim(w)
	if b.Step.Key != "code" || b.Attempt != 2 || !b.HasPatch || !strings.Contains(b.Prompt, "Question: Which database?") || !strings.Contains(b.Prompt, "Answer: Postgres") {
		t.Fatalf("resume: %+v", b)
	}
	run, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, 1)
	if str(run.Answer) != "Postgres" || str(run.Question) != q {
		t.Fatalf("run %+v", run)
	}
	if err := k.F.Answer(k.Ctx, task.ID, "again"); err == nil {
		t.Fatal("a second answer must be refused (wrong state)")
	}
}

func TestReleasedRequeuesWithoutRound(t *testing.T) {
	k, w, task, c := toCheck(t)
	_ = c
	k.Pass(w, c)
	rv := k.MustClaim(w)
	rc := protocol.ReasonUsageLimit
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "released", ReasonCode: &rc}))
	s := k.Step(task.ID, "review")
	if s.Status != "queued" || s.Attempt != 2 || s.LoopsUsed != 0 {
		t.Fatalf("released: %+v", s)
	}
	// the profile is marked so the same worker is not handed the step again
	if r := k.Claim(w); r.Assignment != nil {
		t.Fatal("a limit-reached profile must not receive the step")
	}
	// a fresh hello (the node says the profile is ready) clears it
	info := store.ParseInfo(mustWorker(k, w).Info)
	info.Profiles[0].Status = "ready"
	k.Must(k.St.Q().SaveHello(k.Ctx, w.ID, info.Marshal(), k.Clock.Now()))
	if a := k.MustClaim(w); a.Step.Key != "review" || a.Attempt != 2 {
		t.Fatalf("after hello: %+v", a)
	}
}

// A usage limit that resets days from now is kept as the worker reports it: the 60
// minute fallback is only for a worker that says nothing, and never shortens a time
// the worker said before.
func TestUsageLimitResetKeepsTheWorkersLongerTime(t *testing.T) {
	for _, tc := range []struct {
		name  string
		resIn *int
		hello time.Duration // an AvailableAt that came first (0 = none)
		want  time.Duration
	}{
		{"weekly, days away", ip(3 * 24 * 3600), 0, 3 * 24 * time.Hour},
		{"nothing said", nil, 0, FallbackLimitResetForTest},
		{"nothing said, a longer time came in a hello first", nil, 5 * 24 * time.Hour, 5 * 24 * time.Hour},
		{"far too long is cut", ip(400 * 24 * 3600), 0, flow.MaxLimitReset},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k, w, task, c := toCheck(t)
			_ = c
			k.Pass(w, c)
			rv := k.MustClaim(w)
			if tc.hello > 0 {
				info := store.ParseInfo(mustWorker(k, w).Info)
				info.AvailableAt[info.Profiles[0].Name] = k.Clock.Now().Add(tc.hello)
				k.Must(k.St.Q().SaveHello(k.Ctx, w.ID, info.Marshal(), k.Clock.Now()))
			}
			rc := protocol.ReasonUsageLimit
			k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "released", ReasonCode: &rc, LimitResetsInS: tc.resIn}))
			_ = task
			info := store.ParseInfo(mustWorker(k, w).Info)
			got := info.AvailableAt[info.Profiles[0].Name].Sub(k.Clock.Now())
			if got < tc.want-time.Minute || got > tc.want+time.Minute {
				t.Fatalf("available in %v, want about %v", got, tc.want)
			}
		})
	}
}

const FallbackLimitResetForTest = flow.FallbackLimitReset

func ip(n int) *int { return &n }

func mustWorker(k *testkit.Kit, w store.Worker) store.Worker {
	got, err := k.St.Q().WorkerByID(k.Ctx, w.ID)
	k.Must(err)
	return got
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// toApproval drives a Default task to the approval wait.
func toApproval(t *testing.T) (*testkit.Kit, store.Worker, store.Task) {
	k, w, task := farm(t)
	for i := 0; i < 3; i++ {
		k.Pass(w, k.MustClaim(w))
	}
	if got := k.Reload(task.ID); str(got.HumanReason) != "approval" {
		t.Fatalf("not at approval: %+v", got)
	}
	return k, w, task
}

func TestApproveUndoAndTicker(t *testing.T) {
	k, w, task := toApproval(t)
	if _, err := k.F.Approve(k.Ctx, task.ID, "wrong"); err == nil {
		t.Fatal("approve with a different diff hash must fail")
	} else if fe := err.(*flow.Error); fe.Code != dto.ErrDiffChanged {
		t.Fatalf("code %s", fe.Code)
	}
	sha := *k.Reload(task.ID).PatchSHA256
	got, err := k.F.Approve(k.Ctx, task.ID, sha)
	k.Must(err)
	if got.ApproveAt == nil || !got.ApproveAt.Equal(k.Clock.Now().Add(10*time.Second)) {
		t.Fatalf("approve_at %v", got.ApproveAt)
	}
	if acts := flow.Actions(k.Reload(task.ID), k.Steps(task.ID)); len(acts) != 2 || acts[0] != dto.ActionUndoApprove {
		t.Fatalf("actions %v", acts)
	}
	k.Clock.Advance(5 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	if k.Reload(task.ID).Status != "needs_human" {
		t.Fatal("approved too early")
	}
	k.Must(k.F.UndoApprove(k.Ctx, task.ID))
	if k.Reload(task.ID).ApproveAt != nil {
		t.Fatal("undo did not clear")
	}
	k.Clock.Advance(20 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	if k.Reload(task.ID).Status != "needs_human" {
		t.Fatal("undone approval still proceeded")
	}
	if err := k.F.UndoApprove(k.Ctx, task.ID); err == nil {
		t.Fatal("undo without approval must fail")
	}
	_, err = k.F.Approve(k.Ctx, task.ID, sha)
	k.Must(err)
	k.Clock.Advance(11 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	if g := k.Reload(task.ID); g.Status != "queued" || g.ApproveAt != nil {
		t.Fatalf("after ticker: %+v", g)
	}
	if s := k.Step(task.ID, "approve"); s.Status != "passed" {
		t.Fatalf("approve step %s", s.Status)
	}
	pr := k.MustClaim(w)
	if pr.Step.Type != "pull_request" || pr.Push == nil || pr.Push.Branch != "farm/task-"+itoa(task.ID)+"-add-a-card-limit" ||
		pr.Push.AuthorName != "Agent Farm" || pr.Slots != 1 {
		t.Fatalf("pr assignment %+v", pr)
	}
	k.Pass(w, pr)
	got = k.Reload(task.ID)
	if got.Status != "completed" || got.FinishedAt == nil || str(got.Branch) != pr.Push.Branch || str(got.HeadSHA) != "abc123" {
		t.Fatalf("completed: %+v", got)
	}
}

func TestSendBackFromApprovalAndRoundLimit(t *testing.T) {
	k, w, task := toApproval(t)
	if err := k.F.SendBack(k.Ctx, task.ID, ""); err == nil {
		t.Fatal("blank text accepted")
	}
	k.Must(k.F.SendBack(k.Ctx, task.ID, "use a constant"))
	s := k.Step(task.ID, "code")
	if s.Status != "queued" || s.Attempt != 2 || k.Step(task.ID, "approve").Status != "pending" || k.Step(task.ID, "review").Status != "pending" {
		t.Fatalf("send back: %+v", s)
	}
	a := k.MustClaim(w)
	if !strings.Contains(a.Prompt, "use a constant") || !a.HasPatch {
		t.Fatalf("prompt %q", a.Prompt)
	}
	// round_limit then send back resets loops
	k.Pass(w, a)
	for i := 0; i < 4; i++ {
		c := k.MustClaim(w)
		k.Must(k.Result(w, c, fail("", "x")))
		if i < 3 {
			k.Pass(w, k.MustClaim(w))
		}
	}
	if g := k.Reload(task.ID); str(g.FailureCode) != dto.FailRoundLimit {
		t.Fatalf("not at round limit: %s", str(g.FailureCode))
	}
	if acts := flow.Actions(k.Reload(task.ID), k.Steps(task.ID)); len(acts) != 1 || acts[0] != dto.ActionSendBack {
		t.Fatalf("actions %v", acts)
	}
	if err := k.F.Retry(k.Ctx, task.ID); err == nil {
		t.Fatal("round_limit is not retryable, only sendable")
	}
	k.Must(k.F.SendBack(k.Ctx, task.ID, "try a different way"))
	if s := k.Step(task.ID, "test"); s.LoopsUsed != 0 || s.Status != "pending" {
		t.Fatalf("loops not reset: %+v", s)
	}
	if g := k.Reload(task.ID); g.Status != "queued" || g.FailureCode != nil {
		t.Fatalf("task %+v", g)
	}
}

func TestCancelStopsRunningStepViaHeartbeat(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	got := k.Reload(task.ID)
	if got.Status != "canceled" || got.FinishedAt == nil {
		t.Fatalf("task %+v", got)
	}
	resp := k.Beat(w, []protocol.RunningStep{{StepID: a.StepID, Attempt: 1, Phase: "agent", Slots: 1}})
	if len(resp.Stop) != 1 || resp.Stop[0].Reason != "canceled" || resp.Stop[0].StepID != a.StepID {
		t.Fatalf("stop %+v", resp.Stop)
	}
	// the node's late result is refused
	if err := k.Result(w, a, protocol.ResultRequest{Outcome: "passed"}); err == nil {
		t.Fatal("result after cancel accepted")
	}
	// the slot is free again
	p2, r2 := k.Project("other", nil)
	k.Task(p2, r2, k.FullSpec(), nil)
	k.MustClaim(w)
	if err := k.F.Cancel(k.Ctx, task.ID); err == nil {
		t.Fatal("cancel of a finished task must fail")
	}
}

func TestTimeLimit(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 4, nil)
	task := k.Task(p, r, k.FullSpec(), func(in *flow.NewTaskInput) { in.TimeLimitS = 100 })
	a := k.MustClaim(w)
	if a.TimeoutS != 100 {
		t.Fatalf("timeout %d", a.TimeoutS)
	}
	k.Must(k.F.Started(k.Ctx, w.ID, a.StepID, 1, "abc"))
	k.Clock.Advance(50 * time.Second)
	k.Beat(w, []protocol.RunningStep{{StepID: a.StepID, Attempt: 1}})
	k.Must(k.F.Sweep(k.Ctx))
	if k.Reload(task.ID).Status != "running" {
		t.Fatal("limit not reached yet")
	}
	k.Clock.Advance(55 * time.Second)
	k.Beat(w, []protocol.RunningStep{{StepID: a.StepID, Attempt: 1}})
	k.Must(k.F.Sweep(k.Ctx))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailTimeLimit {
		t.Fatalf("got %s %s", got.Status, str(got.FailureCode))
	}
	if resp := k.Beat(w, []protocol.RunningStep{{StepID: a.StepID, Attempt: 1}}); len(resp.Stop) != 1 {
		t.Fatal("the node must be told to stop")
	}
	// waiting time does not count: a queued task with used time left still starts
	task2 := k.Task(p, r, k.FullSpec(), func(in *flow.NewTaskInput) { in.TimeLimitS = 100 })
	k.Clock.Advance(3 * time.Hour)
	k.Beat(w, nil)
	if a := k.MustClaim(w); a.TaskID != task2.ID || a.TimeoutS != 100 {
		t.Fatalf("waiting counted as run time: %+v", a)
	}
}

// A step released because the local server does not list the model waits, and the
// profile says why, not that a sign-in is missing.
func TestReleasedForAMissingModelMarksTheProfile(t *testing.T) {
	k, w, task, c := toCheck(t)
	k.Pass(w, c)
	rv := k.MustClaim(w)
	rc := protocol.ReasonModelMissing
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "released", ReasonCode: &rc}))
	if s := k.Step(task.ID, "review"); s.Status != "queued" || s.LoopsUsed != 0 {
		t.Fatalf("released: %+v", s)
	}
	if r := k.Claim(w); r.Assignment != nil {
		t.Fatal("a profile without its model must not receive the step")
	}
	if got := store.ParseInfo(mustWorker(k, w).Info).Profiles[0].Status; got != protocol.ProfileModelMissing {
		t.Fatalf("profile status %q", got)
	}
}

// A run that ended on a usage limit did not get to work: it counts nothing against the time limit,
// and a normal run does (TasksRunSeconds, and the OverTimeTasks sweep that uses the same sum).
func TestAUsageLimitRunCountsNothingAgainstTheTimeLimit(t *testing.T) {
	k, w, task, c := toCheck(t)
	k.Pass(w, c) // the first step ran: 1 s at least
	base, err := k.St.Q().TaskRunSeconds(k.Ctx, task.ID, k.Clock.Now())
	k.Must(err)
	rv := k.MustClaim(w)
	rc := protocol.ReasonUsageLimit
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "released", ReasonCode: &rc, DurationS: 90000}))
	got, err := k.St.Q().TaskRunSeconds(k.Ctx, task.ID, k.Clock.Now())
	k.Must(err)
	if got != base {
		t.Fatalf("a run released for a usage limit counted %d s", got-base)
	}
	over, err := k.St.Q().OverTimeTasks(k.Ctx, k.Clock.Now())
	k.Must(err)
	for _, id := range over {
		if id == task.ID {
			t.Fatal("the task went over its time limit through a limit wait")
		}
	}
}
