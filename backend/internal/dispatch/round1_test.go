package dispatch_test

import (
	"testing"

	"agent-farm/internal/dispatch"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func TestEffectiveSlotsAndUpdateRequired(t *testing.T) {
	k := testkit.New(t)
	two := k.Worker("two", 2, nil)
	old := k.Worker("old", 2, func(i *store.WorkerInfo) { i.Revision = 0 })
	unset, err := k.St.Q().CreateWorker(k.Ctx, "unset", []byte("h"), k.Clock.Now())
	k.Must(err)
	views, err := dispatch.Views(k.Ctx, k.St.Q(), k.Clock.Now(), k.Set.Lease)
	k.Must(err)
	by := map[int64]dispatch.WorkerView{}
	for _, v := range views {
		by[v.W.ID] = v
	}
	if by[two.ID].Total() != 2 || by[two.ID].UpdateRequired() {
		t.Errorf("revision 2 worker with 2 slots: %d %v", by[two.ID].Total(), by[two.ID].UpdateRequired())
	}
	if !by[old.ID].UpdateRequired() {
		t.Error("a worker with revision 0 that said hello needs an update")
	}
	if by[unset.ID].Total() != 1 || by[unset.ID].UpdateRequired() {
		t.Errorf("a worker that never said hello has 1 slot and is not flagged: %d %v", by[unset.ID].Total(), by[unset.ID].UpdateRequired())
	}
}

func TestOldWorkerClaimIsNeedsAttention(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	k.Task(p, r, k.DefaultSpec(), nil)
	old := k.Worker("old", 2, func(i *store.WorkerInfo) { i.Revision = 0 })
	if got := idleReason(k.Claim(old)); got != protocol.IdleNeedsAttention {
		t.Fatalf("idle reason %q", got)
	}
	// the same worker after the update
	cur := k.Worker("old2", 2, nil)
	if k.Claim(cur).Assignment == nil {
		t.Fatal("a current worker must get the step")
	}
}

func TestDefaultPipelineNeedsOneSlot(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	k.Task(p, r, k.DefaultSpec(), nil)
	one := k.Worker("one", 1, nil) // a new worker has 1 slot
	a := k.MustClaim(one)
	if a.Slots != 1 || a.Step.Key != "code" {
		t.Fatalf("assignment %+v", a)
	}
}
