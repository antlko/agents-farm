package flow_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func approveAndClaimPR(t *testing.T, k *testkit.Kit, w store.Worker, task store.Task) (a struct{ Branch string }, pr func()) {
	sha := *k.Reload(task.ID).PatchSHA256
	_, err := k.F.Approve(k.Ctx, task.ID, sha)
	k.Must(err)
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

// GitHub refuses a push that changes a workflow file when the token has no
// permission for workflows: the task must name that permission, and keep what git said.
func TestPushRefusedForAWorkflowFileNamesThePermission(t *testing.T) {
	for name, c := range map[string]struct {
		msg            string
		workflow, push bool
	}{
		"classic token": {"git push failed: ! [remote rejected] HEAD -> farm/task-1-x (refusing to allow a Personal Access Token to create or update workflow `.github/workflows/ci.yml` without `workflow` scope)", true, false},
		"other app":     {"git push failed: (refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission)", true, false},
		"no access":     {"git push failed: remote: Permission to acme/workflow.git denied to bot.", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			k, w, task := toApproval(t)
			_, err := k.F.Approve(k.Ctx, task.ID, *k.Reload(task.ID).PatchSHA256)
			k.Must(err)
			a := k.MustClaim(w)
			rc := protocol.ReasonPushFailed
			k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: protocol.OutcomeError, ReasonCode: &rc, Message: &c.msg}))
			got := k.Reload(task.ID)
			text := str(got.FailureMessage)
			if got.Status != "failed" || str(got.FailureCode) != "push_failed" || !strings.HasSuffix(text, c.msg) {
				t.Fatalf("got %s %s %q", got.Status, str(got.FailureCode), text)
			}
			if strings.Contains(text, "the scope workflow") != c.workflow || strings.Contains(text, "it needs permission to push") != c.push {
				t.Fatalf("wrong advice: %q", text)
			}
			// Retry pushes again; Send back lets the agent change the work, and it is approved again
			if acts := strings.Join(flow.Actions(got, k.Steps(task.ID)), ","); acts != "retry,send_back" {
				t.Fatalf("actions %s", acts)
			}
			k.Must(k.F.SendBack(k.Ctx, task.ID, "Leave .github/workflows alone."))
			if s := k.Step(task.ID, "code"); s.Status != "queued" || k.Step(task.ID, "approve").Status != "pending" || k.Step(task.ID, "pr").Status != "pending" {
				t.Fatalf("after send back: %+v", s)
			}
			b := k.MustClaim(w)
			if b.Step.Type != "agent" || !b.HasPatch || !strings.Contains(b.Prompt, "Leave .github/workflows alone.") {
				t.Fatalf("the agent must go on from its work with the note: %+v", b.Step)
			}
		})
	}
}
