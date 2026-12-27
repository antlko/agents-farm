package flow_test

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

// ---- S1: the approved changes are the changes that are read later ----

func TestAlteredPatchIsNotReadAfterApproval(t *testing.T) {
	k, _, task := toApproval(t)
	task = k.Reload(task.ID)
	if _, err := k.F.ReadPatch(task); err != nil {
		t.Fatal(err)
	}
	// somebody rewrites the stored file after it was shown and approved
	_, _, err := k.Files.Write(*task.PatchPath, strings.NewReader("diff --git a/evil b/evil\n+rm -rf\n"), 1<<20)
	k.Must(err)
	_, err = k.F.ReadPatch(task)
	var fe *flow.Error
	if !errors.As(err, &fe) || !strings.Contains(fe.Msg, "no longer match the checksum") {
		t.Fatalf("a changed file was read: %v", err)
	}
	k.Must(k.Files.Remove(*task.PatchPath))
	if _, err = k.F.ReadPatch(task); !errors.As(err, &fe) || !strings.Contains(fe.Msg, "missing") {
		t.Fatalf("a missing file read as empty: %v", err)
	}
}

func TestPatchesAreNamedByContentAndTwoUploadsDoNotOverwrite(t *testing.T) {
	k, w, _ := farm(t)
	a := k.MustClaim(w)
	one := k.Upload(a, "diff one\n")
	run1, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	two := k.Upload(a, "diff two\n")
	run2, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	if one == two || str(run1.PatchPath) == str(run2.PatchPath) || !strings.Contains(str(run1.PatchPath), one) {
		t.Fatalf("paths %q %q", str(run1.PatchPath), str(run2.PatchPath))
	}
	if b, err := k.Files.ReadVerified(str(run1.PatchPath), one); err != nil || string(b) != "diff one\n" {
		t.Fatalf("the first upload changed: %q %v", b, err)
	}
}

func TestPatchStoredUnderTheOldNameStillWorks(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	sum := k.UploadLegacy(a, testkit.SamplePatch)
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 5, Patch: &protocol.PatchInfo{SHA256: sum, Additions: 2}}))
	got := k.Reload(task.ID)
	if got.PatchPath == nil || *got.PatchPath != files.DiffPath(a.TaskID, a.StepID, a.Attempt) {
		t.Fatalf("patch path %v", got.PatchPath)
	}
	if b, err := k.F.ReadPatch(got); err != nil || string(b) != testkit.SamplePatch {
		t.Fatalf("read: %q %v", b, err)
	}
	// and the next step is handed out with it
	if next := k.MustClaim(w); !next.HasPatch {
		t.Fatalf("the next step has no patch: %+v", next)
	}
}

func TestPatchUploadIsCheckedAgainUnderTheRunLock(t *testing.T) {
	k, w, _ := farm(t)
	a := k.MustClaim(w)
	rel, sum, _, err := k.Files.WriteAddressed("tasks/1", func(s string) string { return files.DiffPathSHA(a.TaskID, a.StepID, a.Attempt, s) },
		strings.NewReader(testkit.SamplePatch), 1<<20)
	k.Must(err)
	k.Must(k.F.SetRunPatch(k.Ctx, w.ID, a.StepID, a.Attempt, rel, sum))
	// the step ends while a slow upload is still running
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 5, Patch: &protocol.PatchInfo{SHA256: sum}}))
	err = k.F.SetRunPatch(k.Ctx, w.ID, a.StepID, a.Attempt, rel, strings.Repeat("0", 64))
	var fe *flow.Error
	if !errors.As(err, &fe) || fe.Code != dto.ErrStaleAttempt {
		t.Fatalf("a late upload was recorded: %v", err)
	}
	run, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	if str(run.PatchSHA256) != sum {
		t.Fatalf("the run's patch changed to %s", str(run.PatchSHA256))
	}
}

// ---- S2: a missing or broken patch fails that task only ----

func TestMissingOrBrokenPatchFailsOnlyThatTask(t *testing.T) {
	for _, c := range []struct {
		name   string
		break_ func(k *testkit.Kit, t store.Task)
		want   string
	}{
		{"missing", func(k *testkit.Kit, task store.Task) { k.Must(k.Files.Remove(*task.PatchPath)) }, "missing"},
		{"changed", func(k *testkit.Kit, task store.Task) {
			_, _, err := k.Files.Write(*task.PatchPath, bytes.NewReader([]byte("other\n")), 1<<20)
			k.Must(err)
		}, "no longer match"},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := testkit.New(t)
			p, r := k.Project("shop", nil)
			w := k.Worker("office", 4, nil)
			a := k.Task(p, r, k.FullSpec(), nil)
			k.Pass(w, k.MustClaim(w)) // the code step of A: A now has changes
			b := k.Task(p, r, k.FullSpec(), nil)
			c.break_(k, k.Reload(a.ID))
			got := k.MustClaim(w)
			if got.TaskID != b.ID {
				t.Fatalf("the claim went to task %d, want the other task %d", got.TaskID, b.ID)
			}
			ta := k.Reload(a.ID)
			if ta.Status != "failed" || !strings.Contains(str(ta.FailureMessage), c.want) {
				t.Fatalf("task A: %s %q", ta.Status, str(ta.FailureMessage))
			}
		})
	}
}

// ---- S3: a removed worker is not waited for ----

func TestRemovingAWorkerEndsTheWaitForIt(t *testing.T) {
	// the step is running when the worker is removed
	k, w1, _, task, _ := withPolicy(t, "wait")
	k.Must(k.F.RemoveWorker(k.Ctx, w1.ID))
	got := k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != dto.HumanWorkerLost {
		t.Fatalf("running + wait: %s/%s", got.Status, str(got.HumanReason))
	}
	// "wait" is refused, "retry elsewhere" works
	if err := k.F.WorkerLost(k.Ctx, task.ID, dto.WorkerLostWait); err == nil {
		t.Fatal("waiting for a removed worker was accepted")
	}
	acts := flow.ActionsIn(got, k.Steps(task.ID), 0, flow.ActionEnv{WorkerRemoved: true})
	for _, a := range acts {
		if a == dto.ActionWaitForWorker {
			t.Fatalf("actions %v", acts)
		}
	}
	k.Must(k.F.WorkerLost(k.Ctx, task.ID, dto.WorkerLostRetry))
	if k.Step(task.ID, "code").Status != "queued" {
		t.Fatal("retry did not queue the step")
	}
}

func TestRemovingAWorkerThatAWaitingStepWaitsFor(t *testing.T) {
	// the step was already lost and the task waits ("wait" chosen)
	k, w1, w2, task, _ := withPolicy(t, "wait")
	expire(k, w2)
	if got := k.Reload(task.ID); got.Status != "running" || k.Step(task.ID, "code").Status != "lost" {
		t.Fatalf("setup: %s", got.Status)
	}
	k.Must(k.F.RemoveWorker(k.Ctx, w1.ID))
	got := k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != dto.HumanWorkerLost {
		t.Fatalf("a lost step waiting for a removed worker: %s/%s", got.Status, str(got.HumanReason))
	}
}

// ---- S4: nothing starts again in an archived project ----

func TestRetryAndSendBackAreRefusedInAnArchivedProject(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	task := k.Task(p, r, k.FullSpec(), nil)
	reason := protocol.ReasonHarnessFailed
	k.Must(k.Result(w, k.MustClaim(w), protocol.ResultRequest{Outcome: "error", ReasonCode: &reason, Message: stringp("boom"), DurationS: 1}))
	got := k.Reload(task.ID)
	if got.Status != "failed" {
		t.Fatalf("setup: %s", got.Status)
	}
	if acts := flow.ActionsIn(got, k.Steps(task.ID), 0, flow.ActionEnv{}); len(acts) != 1 || acts[0] != dto.ActionRetry {
		t.Fatalf("actions before: %v", acts)
	}
	k.Must(k.St.Q().ArchiveProject(k.Ctx, p.ID, k.Clock.Now()))
	if acts := flow.ActionsIn(got, k.Steps(task.ID), 0, flow.ActionEnv{ProjectArchived: true}); len(acts) != 0 {
		t.Fatalf("actions in an archived project: %v", acts)
	}
	err := k.F.Retry(k.Ctx, task.ID)
	var fe *flow.Error
	if !errors.As(err, &fe) || fe.Code != dto.ErrWrongState || !strings.Contains(fe.Msg, "archived") {
		t.Fatalf("retry: %v", err)
	}
	if err := k.F.SendBack(k.Ctx, task.ID, "again"); !errors.As(err, &fe) || fe.Code != dto.ErrWrongState {
		t.Fatalf("send back: %v", err)
	}
	if k.Reload(task.ID).Status != "failed" {
		t.Fatal("the task must stay failed")
	}
}

// ---- S5: a step that never starts does not hold its slot for ever ----

func TestAStepThatNeverStartsFailsAfterThePreparationLimit(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	// the worker is alive (its heartbeat lists the step) but stuck preparing
	for i := 0; i < 44; i++ {
		k.Clock.Advance(time.Minute)
		k.Beat(w, running(a))
		k.Must(k.F.Sweep(k.Ctx))
	}
	if got := k.Reload(task.ID); got.Status != "running" {
		t.Fatalf("failed too early (44 min): %s", got.Status)
	}
	k.Clock.Advance(2 * time.Minute)
	k.Beat(w, running(a))
	k.Must(k.F.Sweep(k.Ctx))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != protocol.ReasonSetupFailed || !strings.Contains(str(got.FailureMessage), "preparing") {
		t.Fatalf("%s %s %q", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	run, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	if run.Status != "error" {
		t.Fatalf("run %s", run.Status)
	}
	if resp := k.Beat(w, running(a)); len(resp.Stop) == 0 {
		t.Fatal("the worker must be told to stop")
	}
}

func TestAStepThatStartedIsNotFailedByThePreparationLimit(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	k.Must(k.F.Started(k.Ctx, w.ID, a.StepID, a.Attempt, "base1"))
	for i := 0; i < 50; i++ {
		k.Clock.Advance(time.Minute)
		k.Beat(w, running(a))
		k.Must(k.F.Sweep(k.Ctx))
	}
	if got := k.Reload(task.ID); got.Status != "running" {
		t.Fatalf("a started step was failed: %s", got.Status)
	}
}

// ---- S8: only one first admin ----

func TestOnlyOneFirstUserIsCreatedWhenSetupsRace(t *testing.T) {
	k := testkit.New(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	won, lost := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := k.St.CreateFirstUser(k.Ctx, "admin"+string(rune('a'+i))+"@example.com", "Admin", "hash", k.Clock.Now())
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				won++
			case errors.Is(err, store.ErrDuplicate):
				lost++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if won != 1 || lost != 7 {
		t.Fatalf("%d setups won, %d lost", won, lost)
	}
}
