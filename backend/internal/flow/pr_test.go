package flow_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func approveAndClaimPR(t *testing.T, k *testkit.Kit, w store.Worker, task store.Task) (a struct{ Branch string }, pr func()) {
	sha := *k.Reload(task.ID).PatchSHA256
	_, err := k.F.Approve(k.Ctx, task.ID, sha)
	k.Must(err)
	k.Clock.Advance(11 * time.Second)
	k.Beat(w, nil)
	k.Must(k.F.Sweep(k.Ctx))
	asg := k.MustClaim(w)
	return struct{ Branch string }{asg.Push.Branch}, func() { k.Pass(w, asg) }
}

func TestPullRequestOnPlainGitCompletesWithoutGitHub(t *testing.T) {
	k, w, task := toApproval(t)
	called := false
	k.F.OpenPR = func(context.Context, flow.PRInput) (string, error) { called = true; return "x", nil }
	_, pass := approveAndClaimPR(t, k, w, task)
	pass()
	got := k.Reload(task.ID)
	if got.Status != "completed" || got.PRURL != nil || str(got.Branch) == "" || called {
		t.Fatalf("plain git: %s pr=%v called=%v", got.Status, got.PRURL, called)
	}
	ev, _ := k.St.Q().EventsOfTask(k.Ctx, task.ID)
	if last := ev[len(ev)-1]; last.Text != "Branch pushed" || last.Status != "completed" {
		t.Fatalf("last event %+v", last)
	}
}

func TestGitHubPullRequestFailureThenRetry(t *testing.T) {
	k, w, task := toApproval(t)
	repo, _ := k.St.Q().RepositoryByID(k.Ctx, task.RepositoryID)
	repo.Provider, repo.URL = "github", "https://github.com/acme/shop"
	k.Must(k.St.Q().UpdateRepository(k.Ctx, repo))
	attempts := 0
	k.F.OpenPR = func(_ context.Context, in flow.PRInput) (string, error) {
		attempts++
		if in.Base != "main" || in.Branch == "" || in.Title != "Add a card limit" {
			t.Errorf("PR input %+v", in)
		}
		return "", errors.New("GitHub refused the request")
	}
	branch, pass := approveAndClaimPR(t, k, w, task)
	pass()
	if got := k.Reload(task.ID); got.Status != "running" || str(got.Branch) != branch.Branch {
		t.Fatalf("open_pr phase: %s", got.Status)
	}
	if s := k.Step(task.ID, "pr"); s.Phase == nil || *s.Phase != "open_pr" || s.LeaseExpiresAt != nil {
		t.Fatalf("pr step %+v", s)
	}
	// the lease sweeper must not touch it even long after
	k.Clock.Advance(time.Hour)
	k.Must(k.F.Sweep(k.Ctx))
	if k.Reload(task.ID).Status != "running" {
		t.Fatal("sweeper touched a step in the open_pr phase")
	}
	for i := 0; i < 3; i++ {
		k.Must(k.F.ProcessOpenPR(k.Ctx))
	}
	got := k.Reload(task.ID)
	if attempts != 3 || got.Status != "failed" || str(got.FailureCode) != "pr_failed" || got.Branch == nil {
		t.Fatalf("after failures: attempts=%d %s %s", attempts, got.Status, str(got.FailureCode))
	}
	if acts := flow.Actions(got, k.Steps(task.ID)); len(acts) != 1 || acts[0] != dto.ActionRetry {
		t.Fatalf("actions %v", acts)
	}
	// retry pushes again (attempt 2) and now GitHub answers
	k.F.OpenPR = func(context.Context, flow.PRInput) (string, error) { return "https://github.com/acme/shop/pull/9", nil }
	k.Must(k.F.Retry(k.Ctx, task.ID))
	asg := k.MustClaim(w)
	if asg.Step.Type != "pull_request" || asg.Attempt != 2 {
		t.Fatalf("retry assignment %+v", asg)
	}
	k.Pass(w, asg)
	k.Must(k.F.ProcessOpenPR(k.Ctx))
	got = k.Reload(task.ID)
	if got.Status != "completed" || str(got.PRURL) != "https://github.com/acme/shop/pull/9" {
		t.Fatalf("completed: %s %s", got.Status, str(got.PRURL))
	}
}

func TestOpenPRResumesAfterRestart(t *testing.T) {
	k, w, task := toApproval(t)
	repo, _ := k.St.Q().RepositoryByID(k.Ctx, task.RepositoryID)
	repo.Provider = "github"
	k.Must(k.St.Q().UpdateRepository(k.Ctx, repo))
	_, pass := approveAndClaimPR(t, k, w, task)
	pass()
	// "restart": a brand-new Flow on the same database picks the step up
	f2 := flow.New(k.St, k.Files, k.Hub, k.Set, k.Clock.Now)
	f2.OpenPR = func(context.Context, flow.PRInput) (string, error) { return "https://github.com/a/b/pull/1", nil }
	k.Must(f2.ExtendLeases(k.Ctx))
	k.Must(f2.ProcessOpenPR(k.Ctx))
	if got := k.Reload(task.ID); got.Status != "completed" || str(got.PRURL) == "" {
		t.Fatalf("not resumed: %s", got.Status)
	}
}
