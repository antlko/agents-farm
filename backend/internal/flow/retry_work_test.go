package flow_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func codeResult(k *testkit.Kit, a protocol.Assignment, report string) protocol.ResultRequest {
	src := protocol.ReportFile
	return protocol.ResultRequest{Outcome: "passed", DurationS: 5, Report: &report, ReportSource: &src,
		Patch: &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}}
}

// What the agents of a restarted task are told: the message of the user (every step type),
// and for plan and agent steps the work that is already there.
func TestRestartTextAndWorkAlreadyDoneReachThePromptsOfEveryStepType(t *testing.T) {
	k, w, task := stateKit(t, sPlan+sCode+sReview+sApprove)
	k.Pass(w, k.MustClaim(w))
	code := k.MustClaim(w)
	k.Must(k.Result(w, code, codeResult(k, code, "# What I built\n## Summary\nThe limit check.")))
	review := k.MustClaim(w)
	if strings.Contains(review.Prompt, "Added by the user later") || strings.Contains(review.Prompt, "Work already done") {
		t.Fatalf("nothing restarted yet: %q", review.Prompt)
	}
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: "plan", Text: "also cover X"}))

	plan := k.MustClaim(w)
	for _, want := range []string{
		"## Added by the user later\n\nalso cover X\n",
		"# Work already done in this task\n\nThe workspace already holds the changes made so far",
		"Files changed so far:\n- a.go\n- a_test.go\n",
		"Reports of steps that ran before:\n\n## Code\n\n# What I built\n## Summary\nThe limit check.",
	} {
		if !strings.Contains(plan.Prompt, want) {
			t.Errorf("the plan prompt lacks %q:\n%s", want, plan.Prompt)
		}
	}
	if strings.Index(plan.Prompt, "Added by the user later") < strings.Index(plan.Prompt, "# Task") {
		t.Error("the message stands in the task part")
	}
	k.Pass(w, plan)
	code2 := k.MustClaim(w)
	if !strings.Contains(code2.Prompt, "also cover X") || !strings.Contains(code2.Prompt, "# Work already done in this task") ||
		!strings.Contains(code2.Prompt, "- a_test.go") || strings.Contains(code2.Prompt, "Reports of steps that ran before") {
		t.Errorf("the code prompt:\n%s", code2.Prompt)
	}
	if !strings.Contains(code2.Prompt, "The limit check.") { // its own previous report
		t.Errorf("the previous report of the step: %s", code2.Prompt)
	}
	k.Pass(w, code2)
	rv := k.MustClaim(w)
	if !strings.Contains(rv.Prompt, "## Added by the user later\n\nalso cover X") || strings.Contains(rv.Prompt, "Work already done") {
		t.Errorf("the reviewer sees the message and no work part:\n%s", rv.Prompt)
	}
}

func TestMessagesAreKeptInOrderAndAnEmptyRestartAddsNoHeading(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	harnessFailed(k, w, k.MustClaim(w), "boom")
	k.Must(k.F.Retry(k.Ctx, task.ID))
	a := k.MustClaim(w)
	if strings.Contains(a.Prompt, "Added by the user later") {
		t.Errorf("an empty message adds no heading: %s", a.Prompt)
	}
	if strings.Contains(a.Prompt, "Work already done") {
		t.Errorf("neither changes nor reports: left out: %s", a.Prompt)
	}
	harnessFailed(k, w, a, "again")
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Text: "first"}))
	harnessFailed(k, w, k.MustClaim(w), "again")
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Text: "second"}))
	b := k.MustClaim(w)
	if !strings.Contains(b.Prompt, "## Added by the user later\n\nfirst\n\nsecond\n") || strings.Count(b.Prompt, "Added by the user later") != 1 {
		t.Errorf("one heading, all messages in order:\n%s", b.Prompt)
	}
	notes, err := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	k.Must(err)
	if m := flow.RetryMessages(notes); len(m) != 2 || m[0].Body != "first" || m[1].Body != "second" {
		t.Errorf("messages %+v", m)
	}
}

// ---- the work of a step that failed or was canceled ----

func TestTheChangesOfAFailedStepAreKeptButNeverWipedByAnEmptyOrMissingPatch(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	a := k.MustClaim(w)
	sum := k.Upload(a, testkit.SamplePatch)
	reason := protocol.ReasonTimeout
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", DurationS: 5, ReasonCode: &reason, Message: sp("slow"),
		Patch: &protocol.PatchInfo{SHA256: sum, Additions: 2}}))
	got := k.Reload(task.ID)
	if got.Status != "failed" || got.PatchPath == nil || got.PatchSHA256 == nil || *got.PatchSHA256 != sum || got.Additions != 2 || !got.TestsChanged {
		t.Fatalf("the changes of the failed step are the task's: %+v", got)
	}
	// second attempt: an empty patch, a missing one, an unknown one: the changes stay
	for name, mk := range map[string]func(b protocol.Assignment) *protocol.PatchInfo{
		"empty":   func(b protocol.Assignment) *protocol.PatchInfo { return &protocol.PatchInfo{SHA256: k.Upload(b, "")} },
		"missing": func(protocol.Assignment) *protocol.PatchInfo { return nil },
		"unknown": func(protocol.Assignment) *protocol.PatchInfo {
			return &protocol.PatchInfo{SHA256: strings.Repeat("a", 64)}
		},
	} {
		k.Must(k.F.Retry(k.Ctx, task.ID))
		b := k.MustClaim(w)
		k.Must(k.Result(w, b, protocol.ResultRequest{Outcome: "error", DurationS: 5, ReasonCode: &reason, Message: sp("slow"), Patch: mk(b)}))
		after := k.Reload(task.ID)
		if after.Status != "failed" || after.PatchSHA256 == nil || *after.PatchSHA256 != sum || after.Additions != 2 {
			t.Fatalf("%s: the earlier work must stay: %+v", name, after)
		}
	}
	// a newer patch replaces it: it is the cumulative one
	k.Must(k.F.Retry(k.Ctx, task.ID))
	c := k.MustClaim(w)
	newer := testkit.SamplePatch + "diff --git a/b.go b/b.go\nnew file mode 100644\n--- /dev/null\n+++ b/b.go\n@@ -0,0 +1 @@\n+q\n"
	sum2 := k.Upload(c, newer)
	k.Must(k.Result(w, c, protocol.ResultRequest{Outcome: "error", DurationS: 5, ReasonCode: &reason, Patch: &protocol.PatchInfo{SHA256: sum2, Additions: 3}}))
	if after := k.Reload(task.ID); *after.PatchSHA256 != sum2 || after.Additions != 3 {
		t.Fatalf("%+v", after)
	}
}

func TestAStepThatKeepsNoChangesAdoptsNoPatchOnError(t *testing.T) {
	k, w, task := stateKit(t, sPlan+sCode)
	a := k.MustClaim(w) // the plan
	sum := k.Upload(a, testkit.SamplePatch)
	reason := protocol.ReasonHarnessFailed
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", DurationS: 5, ReasonCode: &reason, Patch: &protocol.PatchInfo{SHA256: sum, Additions: 2}}))
	if got := k.Reload(task.ID); got.PatchPath != nil {
		t.Fatalf("a plan has no changes to keep: %v", *got.PatchPath)
	}
}

// uploadAfterCancel is what the server does for a PUT patch of a canceled run.
func uploadAfterCancel(k *testkit.Kit, w store.Worker, a protocol.Assignment, patch string) error {
	rel, sum, _, err := k.Files.WriteAddressed(fmt.Sprintf("tasks/%d", a.TaskID),
		func(sum string) string { return files.DiffPathSHA(a.TaskID, a.StepID, a.Attempt, sum) }, bytes.NewReader([]byte(patch)), protocol.MaxPatchBytes)
	k.Must(err)
	return k.F.SetRunPatch(k.Ctx, w.ID, a.StepID, a.Attempt, rel, sum)
}

func TestTheChangesOfACanceledStepAreAdoptedOnceForItsWorkerOnly(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	other := k.Worker("other", 2, nil)
	a := k.MustClaim(w)
	k.Must(k.F.Cancel(k.Ctx, task.ID))

	flowErr(t, uploadAfterCancel(k, other, a, testkit.SamplePatch), "stale_attempt", "") // another worker's step
	if got := k.Reload(task.ID); got.PatchPath != nil {
		t.Fatal("nothing was kept")
	}
	flowErr(t, uploadAfterCancel(k, w, a, ""), "stale_attempt", "") // an empty patch keeps nothing
	k.Must(uploadAfterCancel(k, w, a, testkit.SamplePatch))
	got := k.Reload(task.ID)
	if got.Status != "canceled" || got.PatchPath == nil || got.Additions != 2 || got.Deletions != 0 || !got.TestsChanged {
		t.Fatalf("adopted: %+v", got)
	}
	if ev := events(k, task.ID); !strings.Contains(ev, "The changes made so far were kept: +2 -0") {
		t.Errorf("timeline: %s", ev)
	}
	flowErr(t, uploadAfterCancel(k, w, a, testkit.SamplePatch+"\n"), "stale_attempt", "") // only once
	if r := runsOf(k, task.ID, "code")[0]; r.PatchPath == nil || r.Status != "canceled" {
		t.Errorf("the run holds the patch: %+v", r)
	}

	// the changes are in the diff and the next run starts from them
	k.Must(k.F.Retry(k.Ctx, task.ID))
	if b := k.MustClaim(w); !b.HasPatch || b.Attempt != 2 {
		t.Fatalf("has patch %v attempt %d", b.HasPatch, b.Attempt)
	}
	flowErr(t, uploadAfterCancel(k, w, a, testkit.SamplePatch+"\n\n"), "stale_attempt", "") // after the retry
}

func TestACanceledStepsPatchIsRefusedAfterARetryAfterTheTimeAndForOtherSteps(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	a := k.MustClaim(w)
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	k.Must(k.F.Retry(k.Ctx, task.ID))
	flowErr(t, uploadAfterCancel(k, w, a, testkit.SamplePatch), "stale_attempt", "") // the task is not canceled any more
	if got := k.Reload(task.ID); got.PatchPath != nil {
		t.Fatal("refused")
	}

	k2, w2, task2 := stateKit(t, sCode+sApprove)
	b := k2.MustClaim(w2)
	k2.Must(k2.F.Cancel(k2.Ctx, task2.ID))
	k2.Clock.Advance(16 * time.Minute)
	flowErr(t, uploadAfterCancel(k2, w2, b, testkit.SamplePatch), "stale_attempt", "") // too late
	if got := k2.Reload(task2.ID); got.PatchPath != nil {
		t.Fatal("refused")
	}

	k3, w3, task3 := stateKit(t, sReview)
	c := k3.MustClaim(w3)
	k3.Must(k3.F.Cancel(k3.Ctx, task3.ID))
	flowErr(t, uploadAfterCancel(k3, w3, c, testkit.SamplePatch), "stale_attempt", "") // a reviewer keeps no changes
}

func TestRetryWaitsWhileTheWorkerStillSavesTheCanceledWork(t *testing.T) {
	k, w, task := stateKit(t, sCode+sApprove)
	a := k.MustClaim(w)
	k.Must(k.F.Started(k.Ctx, w.ID, a.StepID, a.Attempt, "base1"))
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	// the worker's heartbeat still lists the step: it collects the changes
	if resp := k.Beat(w, running(a)); len(resp.Stop) != 1 || resp.Stop[0].Reason != protocol.StopCanceled {
		t.Fatalf("stop %+v", resp.Stop)
	}
	err := k.F.Retry(k.Ctx, task.ID)
	flowErr(t, err, "wrong_state", "")
	if !strings.Contains(err.Error(), "still saving the work") {
		t.Fatalf("%v", err)
	}
	// the patch arrives: nothing to wait for
	k.Must(uploadAfterCancel(k, w, a, testkit.SamplePatch))
	k.Must(k.F.Retry(k.Ctx, task.ID))

	// the worker does not list the step any more
	k2, w2, task2 := stateKit(t, sCode+sApprove)
	b := k2.MustClaim(w2)
	k2.Must(k2.F.Cancel(k2.Ctx, task2.ID))
	k2.Beat(w2, nil)
	k2.Must(k2.F.Retry(k2.Ctx, task2.ID))
	_ = b

	// 60 seconds passed: the worker is not waited for any longer
	k3, w3, task3 := stateKit(t, sCode+sApprove)
	c := k3.MustClaim(w3)
	k3.Must(k3.F.Cancel(k3.Ctx, task3.ID))
	k3.Clock.Advance(61 * time.Second)
	k3.Beat(w3, running(c))
	k3.Must(k3.F.Retry(k3.Ctx, task3.ID))
}

func TestRetryDoesNotWaitForAnOldWorkerOrAnOfflineOne(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	old := k.Worker("old", 2, func(i *store.WorkerInfo) { i.Revision = protocol.RevisionCancelPatch - 1 })
	task := k.Task(p, r, k.Spec("name: T\nsteps:\n"+sCode+sApprove), nil)
	a := k.MustClaim(old)
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	k.Beat(old, running(a))
	k.Must(k.F.Retry(k.Ctx, task.ID)) // a revision 11 worker sends no patch

	k2, w2, task2 := stateKit(t, sCode+sApprove)
	b := k2.MustClaim(w2)
	k2.Must(k2.F.Cancel(k2.Ctx, task2.ID))
	k2.Beat(w2, running(b))
	k2.Clock.Advance(k2.Set.Lease + time.Second) // offline: it will not come back with a patch soon
	k2.Must(k2.F.Retry(k2.Ctx, task2.ID))
}
