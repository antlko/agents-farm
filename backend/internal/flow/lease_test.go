package flow_test

import (
	"slices"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func running(a protocol.Assignment) []protocol.RunningStep {
	return []protocol.RunningStep{{StepID: a.StepID, Attempt: a.Attempt, Phase: "agent", Slots: a.Slots}}
}

func withPolicy(t *testing.T, policy string) (*testkit.Kit, store.Worker, store.Worker, store.Task, protocol.Assignment) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w1 := k.Worker("windows", 2, nil)
	w2 := k.Worker("office", 2, nil)
	task := k.Task(p, r, k.FullSpec(), func(in *flow.NewTaskInput) { in.OnNodeLost = policy })
	a := k.MustClaim(w1)
	k.Must(k.F.Started(k.Ctx, w1.ID, a.StepID, a.Attempt, "base1"))
	return k, w1, w2, task, a
}

func expire(k *testkit.Kit, keepAlive ...store.Worker) {
	k.Clock.Advance(61 * time.Second)
	for _, w := range keepAlive {
		k.Beat(w, nil)
	}
	k.Must(k.F.Sweep(k.Ctx))
}

func TestHeartbeatRenewsLease(t *testing.T) {
	k, w1, _, task, a := withPolicy(t, "ask")
	k.Clock.Advance(50 * time.Second)
	k.Beat(w1, running(a))
	k.Clock.Advance(50 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	if k.Step(task.ID, "code").Status != "running" {
		t.Fatal("a renewed lease must keep the step running")
	}
	if got, _ := k.St.Q().TaskByID(k.Ctx, task.ID); got.BaseSHA == nil || *got.BaseSHA != "base1" {
		t.Fatal("started must store base_sha")
	}
}

func TestLeaseExpiryNeverStartedRequeuesSilently(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w1, w2 := k.Worker("windows", 2, nil), k.Worker("office", 2, nil)
	task := k.Task(p, r, k.FullSpec(), nil)
	a := k.MustClaim(w1)
	before, _ := k.St.Q().EventsOfTask(k.Ctx, task.ID)
	expire(k, w2)
	s := k.Step(task.ID, "code")
	if s.Status != "queued" || s.Attempt != 2 || s.WorkerID != nil {
		t.Fatalf("step %+v", s)
	}
	if got := k.Reload(task.ID); got.Status != "queued" {
		t.Fatalf("task %s", got.Status)
	}
	after, _ := k.St.Q().EventsOfTask(k.Ctx, task.ID)
	if len(after) != len(before) {
		t.Fatalf("a silent requeue wrote events: %+v", after[len(before):])
	}
	b := k.MustClaim(w2)
	if b.Attempt != 2 {
		t.Fatalf("attempt %d", b.Attempt)
	}
	// the old worker comes back: its attempt 1 is stale everywhere
	if resp := k.Beat(w1, running(a)); len(resp.Stop) != 1 || resp.Stop[0].Reason != "stale" {
		t.Fatalf("stop %+v", resp.Stop)
	}
	err := k.Result(w1, a, protocol.ResultRequest{Outcome: "passed"})
	if fe, ok := err.(*flow.Error); !ok || fe.Code != protocol.ErrStaleAttempt {
		t.Fatalf("want stale_attempt, got %v", err)
	}
	if err := k.F.Started(k.Ctx, w1.ID, a.StepID, 1, "x"); err == nil {
		t.Fatal("started for a stale attempt accepted")
	}
}

func TestLostAskThenWaitThenRevive(t *testing.T) {
	k, w1, w2, task, a := withPolicy(t, "ask")
	expire(k, w2)
	got := k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != "worker_lost" || k.Step(task.ID, "code").Status != "lost" {
		t.Fatalf("lost/ask: %s/%s", got.Status, str(got.HumanReason))
	}
	if acts := flow.Actions(got, k.Steps(task.ID)); len(acts) != 3 || acts[0] != dto.ActionWaitForWorker || acts[1] != dto.ActionRetryElsewhere {
		t.Fatalf("actions %v", acts)
	}
	k.Must(k.F.WorkerLost(k.Ctx, task.ID, "wait"))
	got = k.Reload(task.ID)
	if got.Status != "running" || k.Step(task.ID, "code").Status != "lost" {
		t.Fatalf("wait: %s", got.Status)
	}
	ev, _ := k.St.Q().EventsOfTask(k.Ctx, task.ID)
	if last := ev[len(ev)-1]; last.Text != "Waiting for windows to come back" {
		t.Fatalf("event %q", last.Text)
	}
	// the worker's heartbeat revives the same attempt
	if resp := k.Beat(w1, running(a)); len(resp.Stop) != 0 {
		t.Fatalf("revived attempt must not be stopped: %+v", resp.Stop)
	}
	if s := k.Step(task.ID, "code"); s.Status != "running" || s.Attempt != 1 || s.LeaseExpiresAt == nil {
		t.Fatalf("not revived: %+v", s)
	}
	k.Pass(w1, a)
	if k.Step(task.ID, "code").Status != "passed" {
		t.Fatal("result after revive not accepted")
	}
}

func TestLostWaitPolicyAndResultRevives(t *testing.T) {
	k, w1, w2, task, a := withPolicy(t, "wait")
	expire(k, w2)
	got := k.Reload(task.ID)
	if got.Status != "running" || k.Step(task.ID, "code").Status != "lost" {
		t.Fatalf("wait policy: %s", got.Status)
	}
	if acts := flow.Actions(got, k.Steps(task.ID)); len(acts) != 2 || acts[0] != dto.ActionRetryElsewhere {
		t.Fatalf("actions %v", acts)
	}
	// slots stay held while lost, the other worker is not blocked
	if r := k.Claim(w2); r.Assignment != nil {
		t.Fatal("nothing else queued")
	}
	k.Pass(w1, a) // a result alone revives the lost step
	if k.Step(task.ID, "code").Status != "passed" || k.Reload(task.ID).Status != "queued" {
		t.Fatal("result did not revive and advance")
	}
}

func TestLostRetryPolicyRequeues(t *testing.T) {
	k, w1, w2, task, a := withPolicy(t, "retry")
	expire(k, w2)
	s := k.Step(task.ID, "code")
	if s.Status != "queued" || s.Attempt != 2 || k.Reload(task.ID).Status != "queued" {
		t.Fatalf("retry: %+v", s)
	}
	b := k.MustClaim(w2)
	if b.Attempt != 2 {
		t.Fatalf("attempt %d", b.Attempt)
	}
	// worker 1 revives and reports attempt 1: stale, and the first run is lost
	err := k.Result(w1, a, protocol.ResultRequest{Outcome: "passed"})
	if fe, ok := err.(*flow.Error); !ok || fe.Code != protocol.ErrStaleAttempt {
		t.Fatalf("want stale_attempt, got %v", err)
	}
	run, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, 1)
	if run.Status != "lost" {
		t.Fatalf("run 1 %s", run.Status)
	}
	if run.DurationS == nil {
		t.Fatal("a lost run needs a duration so the time limit counts it")
	}
}

func TestAskThenRetryElsewhere(t *testing.T) {
	k, w1, w2, task, a := withPolicy(t, "ask")
	expire(k, w2)
	k.Must(k.F.WorkerLost(k.Ctx, task.ID, "retry"))
	if s := k.Step(task.ID, "code"); s.Status != "queued" || s.Attempt != 2 {
		t.Fatalf("step %+v", s)
	}
	if err := k.F.WorkerLost(k.Ctx, task.ID, "retry"); err == nil {
		t.Fatal("no worker is lost any more")
	}
	if err := k.Result(w1, a, protocol.ResultRequest{Outcome: "passed"}); err == nil {
		t.Fatal("old attempt accepted")
	}
	k.MustClaim(w2)
}

func TestRepeatedResultIsIdempotent(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	k.Pass(w, a)
	// the same result again (lost response): 200, nothing changes
	sum := *k.Reload(task.ID).PatchSHA256
	req := protocol.ResultRequest{Outcome: "passed", DurationS: 5, Patch: &protocol.PatchInfo{SHA256: sum, Additions: 2}}
	k.Must(k.Result(w, a, req))
	if k.Step(task.ID, "test").Attempt != 1 {
		t.Fatal("a repeated result must not advance twice")
	}
	// a different outcome for the same attempt is a conflict
	if err := k.Result(w, a, protocol.ResultRequest{Outcome: "error"}); err == nil {
		t.Fatal("conflicting repeat accepted")
	}
}

func TestResultOfAnotherWorkerIsStale(t *testing.T) {
	k, w1, w2, _, a := withPolicy(t, "ask")
	_ = w1
	if err := k.Result(w2, a, protocol.ResultRequest{Outcome: "passed"}); err == nil {
		t.Fatal("a worker that does not hold the attempt must be refused")
	}
}

func TestExtendLeasesAfterRestart(t *testing.T) {
	k, _, _, task, _ := withPolicy(t, "ask")
	k.Clock.Advance(59 * time.Second)
	k.Must(k.F.ExtendLeases(k.Ctx)) // server restart
	k.Clock.Advance(59 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	if k.Step(task.ID, "code").Status != "running" {
		t.Fatal("a restart must not mark running steps lost")
	}
}

func TestRemoveWorkerFollowsPolicyAtOnce(t *testing.T) {
	k, w1, _, task, a := withPolicy(t, "retry")
	k.Must(k.F.RemoveWorker(k.Ctx, w1.ID))
	if s := k.Step(task.ID, "code"); s.Status != "queued" || s.Attempt != 2 {
		t.Fatalf("step %+v", s)
	}
	if _, err := k.St.Q().WorkerByKeyHash(k.Ctx, []byte("x")); err == nil {
		t.Fatal("unexpected")
	}
	got, _ := k.St.Q().WorkerByID(k.Ctx, w1.ID)
	if got.RevokedAt == nil || got.KeyHash != nil {
		t.Fatalf("worker %+v", got)
	}
	if err := k.Result(w1, a, protocol.ResultRequest{Outcome: "passed"}); err == nil {
		t.Fatal("removed worker's result accepted")
	}
}

// A finished task keeps the worker it was started for. When it starts again and that
// worker is removed, any other may take it; a worker that is still there keeps it.
func TestATaskOfARemovedWorkerStartsAgainElsewhere(t *testing.T) {
	const research = "  - {id: research, type: agent, name: Research, component: analyst, profile: claude}\n"
	for _, c := range []struct {
		name    string
		removed bool
		result  protocol.ResultRequest
		again   func(k *testkit.Kit, id int64) error
	}{
		{"send back", true, withReport("file", "# Title\n## Summary\nText."), func(k *testkit.Kit, id int64) error { return k.F.SendBack(k.Ctx, id, "Once more.") }},
		{"retry", true, protocol.ResultRequest{Outcome: "passed", DurationS: 5}, func(k *testkit.Kit, id int64) error { return k.F.Retry(k.Ctx, id) }},
		{"send back, worker still there", false, withReport("file", "# Title\n## Summary\nText."), func(k *testkit.Kit, id int64) error { return k.F.SendBack(k.Ctx, id, "Once more.") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := testkit.New(t)
			p, r := k.Project("shop", nil)
			w1, w2 := k.Worker("pve", 2, nil), k.Worker("office", 2, nil)
			task := k.Task(p, r, k.Spec("name: T\nsteps:\n"+research), func(in *flow.NewTaskInput) { in.WorkerID = &w1.ID })
			k.Must(k.Result(w1, k.MustClaim(w1), c.result))
			if c.removed {
				k.Must(k.F.RemoveWorker(k.Ctx, w1.ID))
			}
			k.Must(c.again(k, task.ID))
			if got := k.Claim(w2).Assignment != nil; got != c.removed {
				t.Fatalf("the other worker got it: %v; task %+v", got, k.Reload(task.ID))
			}
			events, err := k.St.Q().EventsOfTask(k.Ctx, task.ID)
			k.Must(err)
			said := slices.ContainsFunc(events, func(e store.TaskEvent) bool { return e.Text == "pve was removed, any worker may run this task now" })
			if said != c.removed {
				t.Errorf("the timeline says so: %v", said)
			}
		})
	}
}

func TestRemoveWorkerUnpinsTasks(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w1, w2 := k.Worker("a", 2, nil), k.Worker("b", 2, nil)
	k.Must(k.St.Q().SetProjectWorkers(k.Ctx, p.ID, []int64{w1.ID, w2.ID}))
	task := k.Task(p, r, k.FullSpec(), func(in *flow.NewTaskInput) { in.WorkerID = &w1.ID })
	if r := k.Claim(w2); r.Assignment != nil {
		t.Fatal("a pinned task must not run elsewhere")
	}
	k.Must(k.F.RemoveWorker(k.Ctx, w1.ID))
	if got := k.Reload(task.ID); got.WorkerID != nil {
		t.Fatal("pin must be cleared")
	}
	ids, _ := k.St.Q().ProjectWorkerIDs(k.Ctx, p.ID)
	if len(ids) != 1 || ids[0] != w2.ID {
		t.Fatalf("removed worker still listed for the project: %v", ids)
	}
	if a := k.MustClaim(w2); a.TaskID != task.ID {
		t.Fatal("the other worker should now run it")
	}
}
