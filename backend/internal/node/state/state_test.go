package state

import (
	"time"

	"agent-farm/internal/node/limits"
	"path/filepath"
	"testing"
)

func open(t *testing.T) *DB {
	d, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestStepsLifecycle(t *testing.T) {
	d := open(t)
	d.PutStep(Step{StepID: 1, Attempt: 1, TaskID: 127, StepName: "Code", StartedUnix: 10, Phase: "prepare"})
	d.PutStep(Step{StepID: 2, Attempt: 1, TaskID: 127, StepName: "Tests", StartedUnix: 20})
	d.SetContainer(1, 1, "cid", "net", 11)
	d.SetBaseSHA(1, 1, "abc")
	d.SetPhase(1, 1, "agent")
	r, _ := d.Running()
	if len(r) != 2 || r[0].StepID != 1 || r[0].Container != "cid" || r[0].Phase != "agent" || r[0].BaseSHA != "abc" || r[0].RunStartedUnix != 11 {
		t.Fatalf("%+v", r)
	}
	d.Finish(1, 1, "passed", 30)
	if r, _ = d.Running(); len(r) != 1 {
		t.Fatal("finished step must leave Running")
	}
	rows, _ := d.ForTask(127)
	if len(rows) != 2 || rows[0].StepID != 2 {
		t.Fatalf("newest first: %+v", rows)
	}
	if f, _ := d.Finished(); len(f) != 1 || f[0].Outcome != "passed" {
		t.Fatalf("%+v", f)
	}
	d.Forget(1, 1)
	if _, ok, _ := d.Step(1, 1); ok {
		t.Fatal("forgotten")
	}
}

func TestFlagsAndStops(t *testing.T) {
	d := open(t)
	if d.PausedByMachine() {
		t.Fatal("default not paused")
	}
	d.SetPausedByMachine(true)
	if !d.PausedByMachine() {
		t.Fatal("paused")
	}
	d.SetPausedByMachine(false)
	if d.PausedByMachine() {
		t.Fatal("resumed")
	}
	d.SetLimitUntil("claude", 99)
	d.SetSignInRequired("claude", true)
	if d.LimitUntil("claude") != 99 || !d.SignInRequired("claude") || d.LimitUntil("x") != 0 {
		t.Fatal("profile flags")
	}
	d.RequestStop(5, 1, "local")
	s, _ := d.Stops()
	if len(s) != 1 || s[0].StepID != 5 {
		t.Fatalf("%+v", s)
	}
	d.ClearStop(5, 1)
	if s, _ = d.Stops(); len(s) != 0 {
		t.Fatal("cleared")
	}
}

func TestTwoHandlesShareState(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.db")
	a, _ := Open(p)
	b, _ := Open(p)
	defer a.Close()
	defer b.Close()
	a.SaveSnapshot(Snapshot{Name: "x", SlotsTotal: 2})
	s, ok, err := b.LoadSnapshot()
	if err != nil || !ok || s.Name != "x" || s.Problems == nil || s.Running == nil {
		t.Fatalf("%v %v %+v", err, ok, s)
	}
}

func TestCleanupStatusIsActiveButNotRunning(t *testing.T) {
	db, err := Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.PutStep(Step{StepID: 1, Attempt: 1})
	db.PutStep(Step{StepID: 2, Attempt: 1})
	db.PutStep(Step{StepID: 3, Attempt: 1})
	db.SetCleanup(2, 1, "passed", 100)
	db.Finish(3, 1, "passed", 100)
	run, _ := db.Running()
	cl, _ := db.Cleaning()
	act, _ := db.Active()
	fin, _ := db.Finished()
	if len(run) != 1 || run[0].StepID != 1 || len(cl) != 1 || cl[0].StepID != 2 || cl[0].Outcome != "passed" || cl[0].FinishedUnix != 100 ||
		len(act) != 2 || len(fin) != 1 || fin[0].StepID != 3 {
		t.Fatalf("running=%+v cleaning=%+v active=%+v finished=%+v", run, cl, act, fin)
	}
	db.Finish(2, 1, "passed", 101)
	if cl, _ = db.Cleaning(); len(cl) != 0 {
		t.Fatal(cl)
	}
}

func TestLimitsMergeExpireClear(t *testing.T) {
	d := open(t)
	now := time.Unix(1_800_000_000, 0)
	p := 30.0
	obs := limits.Snapshot{Windows: []limits.Window{{Kind: "session", Percent: &p, ResetsAt: now.Unix() + 100, Seen: now.Unix()}}}
	if ch, err := d.MergeLimits("claude", obs, now); err != nil || !ch {
		t.Fatalf("first merge must change: %v %v", ch, err)
	}
	if ch, _ := d.MergeLimits("claude", obs, now); ch {
		t.Error("the same observation must not report a change")
	}
	if got := d.Limits("claude", now); len(got.Windows) != 1 {
		t.Fatalf("%+v", got)
	}
	if got := d.Limits("claude", now.Add(200*time.Second)); !got.Empty() {
		t.Errorf("a window past its reset must be gone: %+v", got)
	}
	if got := d.Limits("other", now); !got.Empty() {
		t.Error("another profile has nothing")
	}
	_ = d.ClearLimits("claude")
	if got := d.Limits("claude", now); !got.Empty() {
		t.Error("cleared")
	}
}

func TestSetNetworkIsKeptWhenTheContainerIsRecorded(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.PutStep(Step{StepID: 1, Attempt: 1, Status: StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetNetwork(1, 1, "net-1"); err != nil {
		t.Fatal(err)
	}
	row, ok, _ := db.Step(1, 1)
	if !ok || row.Network != "net-1" || row.Container != "" {
		t.Fatalf("%+v", row)
	}
	_ = db.SetContainer(1, 1, "c1", "net-1", 5)
	if row, _, _ = db.Step(1, 1); row.Network != "net-1" || row.Container != "c1" {
		t.Fatalf("%+v", row)
	}
}
