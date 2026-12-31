package flow_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/testkit"
)

// A task that used its time limit can be retried only with a larger limit: Retry is
// offered, and the window asks for the new limit.
func TestRetryWhenTimeBudgetIsSpentNeedsALargerLimit(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	task := k.Task(p, r, k.FullSpec(), func(in *flow.NewTaskInput) { in.TimeLimitS = 100 })
	a := k.MustClaim(w)
	k.Must(k.F.Started(k.Ctx, w.ID, a.StepID, a.Attempt, "base1"))
	reason := protocol.ReasonTimeout
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", DurationS: 200, ReasonCode: &reason, Message: stringp("too slow")}))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != "timeout" {
		t.Fatalf("task %s/%s", got.Status, str(got.FailureCode))
	}
	if acts := flow.ActionsFor(got, k.Steps(task.ID), 200); len(acts) != 1 || acts[0] != dto.ActionRetry {
		t.Fatalf("budget spent, actions %v", acts)
	}
	err := k.F.Retry(k.Ctx, task.ID)
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid || fe.Fields["time_limit_s"] == "" || !strings.Contains(fe.Msg, "time limit") {
		t.Fatalf("retry must be refused with a reason on the field: %#v", err)
	}
}

func TestLostGapIsNotChargedToTheTimeBudget(t *testing.T) {
	k, w1, w2, task, a := withPolicy(t, "wait")
	expire(k, w2) // lost after about 61 s of work
	k.Clock.Advance(10 * time.Minute)
	k.Beat(w1, running(a)) // back
	used, err := k.St.Q().TaskRunSeconds(k.Ctx, task.ID, k.Clock.Now())
	k.Must(err)
	if used < 55 || used > 70 {
		t.Fatalf("run time %d s, want about 61 (the 10 minute gap must not count)", used)
	}
	k.Clock.Advance(30 * time.Second)
	k.Must(k.Result(w1, a, protocol.ResultRequest{Outcome: "passed", DurationS: 61 + 600 + 30}))
	runs, err := k.St.Q().RunsOfTask(k.Ctx, task.ID)
	k.Must(err)
	if d := runs[0].DurationS; d == nil || *d < 85 || *d > 95 {
		t.Fatalf("recorded duration %v, want about 91", d)
	}
}

func TestRemovingWorkerDoesNotBreakOpenPR(t *testing.T) {
	k, w, task := toApproval(t)
	repo, _ := k.St.Q().RepositoryByID(k.Ctx, task.RepositoryID)
	repo.Provider, repo.URL = "github", "https://github.com/acme/shop"
	k.Must(k.St.Q().UpdateRepository(k.Ctx, repo))
	k.F.OpenPR = func(context.Context, flow.PRInput) (string, error) { return "https://github.com/acme/shop/pull/1", nil }
	_, pass := approveAndClaimPR(t, k, w, task)
	pass()
	if s := k.Step(task.ID, "pr"); s.Phase == nil || *s.Phase != "open_pr" {
		t.Fatalf("pr step %+v", s)
	}
	rows, err := k.St.Q().RunningOnWorkers(k.Ctx)
	k.Must(err)
	for _, r := range rows {
		if r.Key == "pr" {
			t.Fatal("a step in open_pr holds no slot")
		}
	}
	k.Must(k.F.RemoveWorker(k.Ctx, w.ID))
	if s := k.Step(task.ID, "pr"); s.Status != "running" || k.Reload(task.ID).Status != "running" {
		t.Fatalf("removal must not break open_pr: step %s task %s", s.Status, k.Reload(task.ID).Status)
	}
	k.Must(k.F.ProcessOpenPR(k.Ctx))
	if got := k.Reload(task.ID); got.Status != "completed" || got.PRURL == nil {
		t.Fatalf("pr job: %s", got.Status)
	}
}

func TestSendBackNoteIsInTheEventText(t *testing.T) {
	k, _, task := toApproval(t)
	k.Must(k.F.SendBack(k.Ctx, task.ID, "Rename limit to monthlyLimit"))
	ev, _ := k.St.Q().EventsOfTask(k.Ctx, task.ID)
	if last := ev[len(ev)-1]; !strings.HasPrefix(last.Text, "Sent back to ") || !strings.Contains(last.Text, "Rename limit to monthlyLimit") {
		t.Fatalf("event %q", last.Text)
	}
}

func TestWorkerGoingOfflineIsPublished(t *testing.T) {
	k := testkit.New(t)
	w := k.Worker("office", 2, nil)
	ch, cancel := k.Hub.Subscribe()
	defer cancel()
	drain := func() (n int) {
		for {
			select {
			case ev := <-ch:
				if ev.Name == dto.EventWorker {
					n++
				}
			default:
				return
			}
		}
	}
	k.Must(k.F.Sweep(k.Ctx)) // first sweep only sets the window
	drain()
	k.Clock.Advance(30 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	if drain() != 0 {
		t.Fatal("a live worker must not produce an offline event")
	}
	k.Clock.Advance(40 * time.Second) // 70 s since the last contact, lease is 60 s
	k.Must(k.F.Sweep(k.Ctx))
	if drain() == 0 {
		t.Fatal("no worker event when the worker went offline")
	}
	k.Clock.Advance(10 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	if drain() != 0 {
		t.Fatal("the offline event must be sent once")
	}
	k.Beat(w, nil) // back online
	if drain() == 0 {
		t.Fatal("no worker event when the worker came back")
	}
}

func stringp(s string) *string { return &s }
