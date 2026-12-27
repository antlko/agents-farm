package dispatch_test

import (
	"context"
	"sync/atomic"
	"testing"

	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// queryCount counts the statements of a pool.
type queryCount struct{ n atomic.Int64 }

func (c *queryCount) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (c *queryCount) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// A claim looks at the whole queue: steps this worker cannot run cost no query each
// and never hide a step behind them, however many they are.
func TestClaimOnALongQueue(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("a", nil)
	p2, r2 := k.Project("b", nil)
	old := k.Worker("old", 4, func(i *store.WorkerInfo) { i.Revision = 3 })
	cfg, err := pgxpool.ParseConfig(k.DSN)
	k.Must(err)
	c := &queryCount{}
	cfg.ConnConfig.Tracer = c
	pool, err := pgxpool.NewWithConfig(k.Ctx, cfg)
	k.Must(err)
	defer pool.Close()
	d := dispatch.New(flow.New(store.New(pool), k.Files, k.Hub, k.Set, k.Clock.Now))
	claim := func() (protocol.ClaimResponse, int) {
		k.Beat(old, nil)
		c.n.Store(0)
		resp, err := d.Claim(k.Ctx, old.ID)
		k.Must(err)
		return resp, int(c.n.Load())
	}

	// a worker of revision 3 cannot run an agent step that only reads
	unfit := k.Spec("name: T\nsteps:\n  - {id: research, type: agent, name: Research, component: analyst, profile: claude}\n")
	made := 0
	fill := func(n int) {
		for ; made < n; made++ {
			k.Task(p, r, unfit, nil)
		}
	}
	const perPage = 3 // the steps, their tasks, the used time
	fill(1)
	_, base := claim()
	for _, n := range []int{50, 500, 600} {
		fill(n)
		resp, got := claim()
		if resp.Assignment != nil || resp.IdleReason == nil || *resp.IdleReason != protocol.IdleNoMatch {
			t.Fatalf("%d waiting steps: %+v", n, resp)
		}
		// a queue that ends exactly at a page may need one more look
		if limit := base + perPage*(n/store.QueuePage) + 1; got > limit {
			t.Errorf("%d waiting steps: %d queries, want at most %d (1 step: %d)", n, got, limit, base)
		}
	}
	code := k.Task(p2, r2, k.Spec("name: T\nsteps:\n  - {id: code, type: agent, name: Code, profile: claude}\n"), nil)
	resp, _ := claim()
	if resp.Assignment == nil || resp.Assignment.TaskID != code.ID {
		t.Fatalf("the Code step behind %d others was not found: %+v", made, resp)
	}
	if resp, _ := claim(); resp.Assignment != nil {
		t.Fatalf("handed out twice: %+v", resp.Assignment.Step)
	}
}

// The oldest step that fits wins, on whatever page, and tasks created at the same
// moment are neither skipped nor offered twice at the edge of a page.
func TestClaimKeepsTheOrderOfTheQueue(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("a", func(p *store.Project) { p.MaxTasks = 50 })
	w := k.Worker("office", 64, nil)
	spec := k.Spec("name: T\nsteps:\n  - {id: code, type: agent, name: Code, profile: claude}\n")
	var want []int64
	for range 5 { // the clock of the kit stands still: one created_at for all
		want = append(want, k.Task(p, r, spec, nil).ID)
	}
	var got []int64
	for page := (store.QueueCursor{}); ; {
		l, err := k.St.Q().QueuedSteps(k.Ctx, page, 2)
		k.Must(err)
		for _, s := range l {
			got = append(got, s.TaskID)
		}
		if len(l) < 2 {
			break
		}
		page = l[len(l)-1].Cursor()
	}
	if testkit.JSON(got) != testkit.JSON(want) {
		t.Fatalf("pages give %v, want %v", got, want)
	}
	for _, id := range want {
		if a := k.MustClaim(w); a.TaskID != id {
			t.Fatalf("got task %d, want %d", a.TaskID, id)
		}
	}
}

// The time limit still ends a waiting task that has used its time, and the next one
// is handed out in the same claim.
func TestClaimEndsAWaitingTaskOverItsTime(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("a", nil)
	w := k.Worker("office", 4, nil)
	spec := k.Spec("name: T\nsteps:\n  - {id: code, type: agent, name: Code, profile: claude}\n  - {id: fix, type: agent, name: Fix, profile: claude}\n")
	first := k.Task(p, r, spec, func(in *flow.NewTaskInput) { in.TimeLimitS = 60 })
	a := k.MustClaim(w)
	sum := k.Upload(a, testkit.SamplePatch)
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 61, Patch: &protocol.PatchInfo{SHA256: sum, Additions: 2}}))
	second := k.Task(p, r, spec, nil)
	if a := k.MustClaim(w); a.TaskID != second.ID {
		t.Fatalf("got task %d", a.TaskID)
	}
	if got := k.Reload(first.ID); got.Status != "failed" || got.FailureCode == nil || *got.FailureCode != "time_limit" {
		t.Fatalf("%s %v", got.Status, got.FailureCode)
	}
}
