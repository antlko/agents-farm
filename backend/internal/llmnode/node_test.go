package llmnode

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

type rig struct {
	t      *testing.T
	strata *fakeStrata
	farm   *fakeFarm
	home   string
	node   *Node
	now    time.Time
	logs   []string
	logMu  sync.Mutex
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, strata: newFakeStrata(t), farm: newFakeFarm(t), home: t.TempDir(), now: time.Unix(1_800_000_000, 0)}
	r.node = r.newNode()
	return r
}

// newNode is a fresh program on the same data folder (a restart).
func (r *rig) newNode() *Node {
	n := NewNode(Paths{Home: r.home}, NewStrata(r.strata.port()), NewFarm(r.farm.srv.URL, r.farm.key, "test"),
		NewSharer(r.farm.srv.URL, DefaultSharePort, r.strata.srv.URL)) // the fake Strata answers 401 on /v1/models: sharing is on
	n.Now = func() time.Time { return r.now }
	n.Log = func(f string, a ...any) { r.logMu.Lock(); r.logs = append(r.logs, f); r.logMu.Unlock() }
	return n
}

func (r *rig) tick() {
	r.t.Helper()
	if err := r.node.Tick(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) loaded(models ...string) {
	var ins []string
	for _, m := range models {
		ins = append(ins, `{"id":"i-`+m+`","model":"`+m+`","status":"ready"}`)
	}
	r.strata.set(func() {
		r.strata.native = nativeDoc(ins, []string{`{"model":"qwen3-coder","ready":true}`, `{"model":"llama3","ready":true}`, `{"model":"half","ready":false}`})
	})
}

func TestTickReportsWhatStrataSays(t *testing.T) {
	r := newRig(t)
	r.tick()
	rep := r.farm.last()
	if rep.Host != protocol.HostOK || rep.VRAMUsedGB == nil || *rep.VRAMTotalGB != 12 || len(rep.Loaded) != 1 || len(rep.Installed) != 3 {
		t.Errorf("%+v", rep)
	}
	if rep.Share.State != protocol.ShareOn || rep.Share.URL != r.strata.srv.URL || rep.Command != nil {
		t.Errorf("share %+v command %+v", rep.Share, rep.Command)
	}
	for _, bad := range []string{"secretuser", "sk-leaked", "configPath"} {
		if strings.Contains(r.farm.rawBody[0], bad) {
			t.Errorf("%q in the report", bad)
		}
	}
}

func TestStrataDownIsReportedWithNullsNotZeros(t *testing.T) {
	r := newRig(t)
	r.strata.srv.Close()
	r.tick()
	rep := r.farm.last()
	if rep.Host != protocol.HostNotRunning || rep.VRAMUsedGB != nil || rep.VRAMTotalGB != nil || rep.RAMUsedGB != nil || rep.RAMTotalGB != nil {
		t.Errorf("%+v", rep)
	}
	raw := r.farm.rawBody[0]
	if !strings.Contains(raw, `"loaded":[]`) || !strings.Contains(raw, `"installed":[]`) || !strings.Contains(raw, `"vram_used_gb":null`) {
		t.Errorf("lists are empty (not null) and numbers null: %s", raw)
	}
}

func TestUnexpectedStrataIsReportedAsSuch(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() { r.strata.native = `{"something":"else"}` })
	r.tick()
	if rep := r.farm.last(); rep.Host != protocol.HostUnexpected || rep.VRAMTotalGB != nil || len(rep.Loaded) != 0 {
		t.Errorf("%+v", rep)
	}
}

func TestLoadCommandFlow(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick() // the answer carries the command; the node starts it
	if got := r.strata.ops; len(got) != 1 || got[0] != `{"kind":"load","args":{"model":"llama3"}}` {
		t.Fatalf("operations %q", got)
	}
	r.tick() // not loaded yet: still running
	rep := r.farm.last()
	if rep.Command == nil || rep.Command.ID != 5 || rep.Command.State != protocol.LLMCmdRunning {
		t.Fatalf("%+v", rep.Command)
	}
	for _, q := range r.strata.queries {
		if q != "" {
			t.Errorf("the host is never asked for a slow refresh, got %q", q)
		}
	}
	r.loaded("llama3") // the host finished
	r.tick()
	if rep = r.farm.last(); rep.Command == nil || rep.Command.State != protocol.LLMCmdDone || len(rep.Loaded) != 1 || rep.Loaded[0].Model != "llama3" {
		t.Fatalf("%+v", rep)
	}
	r.tick() // the final state keeps being reported until the next command
	if rep = r.farm.last(); rep.Command == nil || rep.Command.State != protocol.LLMCmdDone {
		t.Errorf("%+v", rep.Command)
	}
	if len(r.strata.ops) != 1 {
		t.Errorf("one load only, got %d", len(r.strata.ops))
	}
	if st := (Paths{Home: r.home}).LoadState(); st.ID != 5 || st.State != protocol.LLMCmdDone {
		t.Errorf("saved %+v", st)
	}
}

func TestLoadRefusedShowsTheHostsWords(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() {
		r.strata.opStatus, r.strata.opBody = 409, `{"error":"The model has active requests, try again later."}`
	})
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.tick()
	c := r.farm.last().Command
	if c == nil || c.State != protocol.LLMCmdFailed || c.Message != "The model has active requests, try again later." {
		t.Errorf("%+v", c)
	}
}

func TestLoadRefusedWhenTheModelIsNotInstalledOrReady(t *testing.T) {
	for _, model := range []string{"unknown", "half"} {
		r := newRig(t)
		r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: model})
		r.tick()
		r.tick()
		c := r.farm.last().Command
		if c == nil || c.State != protocol.LLMCmdFailed || !strings.Contains(c.Message, "not installed") {
			t.Errorf("%s: %+v", model, c)
		}
		if len(r.strata.ops) != 0 {
			t.Errorf("%s: Strata must not be asked for a model that is not ready", model)
		}
	}
}

func TestLoadWhenStrataIsGoneOrUnknown(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.strata.set(func() { r.strata.native = `[]` }) // changes after the first answer; the next load finds an unknown shape
	r.farm.give(protocol.LLMCommand{ID: 2, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c == nil || c.ID != 2 || c.State != protocol.LLMCmdFailed || !strings.Contains(c.Message, "not in a form") {
		t.Errorf("%+v", c)
	}
	r.strata.srv.Close()
	r.farm.give(protocol.LLMCommand{ID: 3, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c == nil || c.ID != 3 || c.State != protocol.LLMCmdFailed || !strings.Contains(c.Message, "not running") {
		t.Errorf("%+v", c)
	}
}

func TestAlreadyLoadedIsDoneWithoutAsking(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "qwen3-coder"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdDone || len(r.strata.ops) != 0 {
		t.Errorf("%+v ops %d", c, len(r.strata.ops))
	}
}

func TestUnknownCommandKindFails(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: "reboot", Model: "llama3"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdFailed || len(r.strata.ops) != 0 {
		t.Errorf("%+v", c)
	}
}

func TestACommandIdIsNeverRunTwice(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 9, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	if len(r.strata.ops) != 1 {
		t.Fatal("first run")
	}
	r.node = r.newNode() // restart
	r.farm.give(protocol.LLMCommand{ID: 9, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.farm.give(protocol.LLMCommand{ID: 4, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	if len(r.strata.ops) != 1 {
		t.Errorf("the id came again and must not run: %d operations", len(r.strata.ops))
	}
	if c := r.farm.last().Command; c == nil || c.ID != 9 {
		t.Errorf("still reports its own command: %+v", c)
	}
}

func TestARestartFollowsARunningLoadToItsEnd(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 2, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.node = r.newNode() // restart while the host is still loading
	r.tick()
	if c := r.farm.last().Command; c == nil || c.ID != 2 || c.State != protocol.LLMCmdRunning {
		t.Fatalf("after the restart it is still running: %+v", c)
	}
	r.loaded("llama3")
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdDone || len(r.strata.ops) != 1 {
		t.Errorf("%+v ops %d", c, len(r.strata.ops))
	}
}

func TestALoadThatNeverEndsFails(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 2, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.now = r.now.Add(loadWait + time.Second)
	r.tick()
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdFailed || !strings.Contains(c.Message, "in time") {
		t.Errorf("%+v", c)
	}
}

func TestRevokedKeyStopsTheNode(t *testing.T) {
	r := newRig(t)
	r.farm.mu.Lock()
	r.farm.key = "flk_other"
	r.farm.mu.Unlock()
	if err := r.node.Tick(context.Background()); !errors.Is(err, ErrRevoked) {
		t.Errorf("%v", err)
	}
}

func TestFarmDownIsRetriedNotFatal(t *testing.T) {
	r := newRig(t)
	r.farm.srv.Close()
	if err := r.node.Tick(context.Background()); err == nil || errors.Is(err, ErrRevoked) {
		t.Errorf("a network error is an error but not a revoke: %v", err)
	}
	r.farm.mu.Lock()
	r.farm.mu.Unlock()
	// Run keeps going and ends cleanly when asked
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.node.Run(ctx) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	if _, err := os.Stat(r.node.Paths.Lock()); !os.IsNotExist(err) {
		t.Error("the lock must be released")
	}
}

func TestOnlyOneRunAtATime(t *testing.T) {
	r := newRig(t)
	if err := r.node.Paths.AcquireLock(r.now); err != nil {
		t.Fatal(err)
	}
	defer r.node.Paths.ReleaseLock()
	other := r.newNode()
	other.Now = time.Now
	os.Chtimes(r.node.Paths.Lock(), time.Now(), time.Now())
	if err := other.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("%v", err)
	}
	// a lock left by a program that died is taken over
	old := time.Now().Add(-time.Minute)
	os.Chtimes(r.node.Paths.Lock(), old, old)
	if err := other.Paths.AcquireLock(time.Now()); err != nil {
		t.Errorf("stale lock: %v", err)
	}
}

func TestLoadAlongsideSendsMultipleAndReplaceDoesNot(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3", Keep: true})
	r.tick()
	if got := r.strata.ops; len(got) != 1 || got[0] != `{"kind":"load","args":{"model":"llama3","multiple":true}}` {
		t.Fatalf("alongside: %q", got)
	}
	r.loaded("qwen3-coder", "llama3") // both stay loaded
	r.tick()
	if rep := r.farm.last(); rep.Command == nil || rep.Command.State != protocol.LLMCmdDone || len(rep.Loaded) != 2 {
		t.Fatalf("%+v", rep)
	}
	r2 := newRig(t)
	r2.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3", Keep: false})
	r2.tick()
	if got := r2.strata.ops; len(got) != 1 || got[0] != `{"kind":"load","args":{"model":"llama3"}}` {
		t.Fatalf("replace: %q", got)
	}
}

func TestUnloadIsDoneWhenTheInstanceIsGone(t *testing.T) {
	r := newRig(t)
	r.loaded("qwen3-coder", "llama3")
	r.farm.give(protocol.LLMCommand{ID: 3, Kind: protocol.LLMCommandUnload, Model: "llama3"})
	r.tick()
	if got := r.strata.unloads; len(got) != 1 || got[0] != "/api/native/instances/i-llama3/unload" {
		t.Fatalf("unload route %q", got)
	}
	if len(r.strata.ops) != 0 {
		t.Errorf("an unload is not an operation: %q", r.strata.ops)
	}
	r.tick() // accepted by the host but the instance is still there: running
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdRunning {
		t.Fatalf("not done while the instance is there: %+v", c)
	}
	r.loaded("qwen3-coder") // gone
	r.tick()
	rep := r.farm.last()
	if rep.Command == nil || rep.Command.State != protocol.LLMCmdDone || len(rep.Loaded) != 1 || rep.Loaded[0].Model != "qwen3-coder" {
		t.Fatalf("%+v", rep)
	}
	r.tick()
	if len(r.strata.unloads) != 1 {
		t.Errorf("one unload only, got %d", len(r.strata.unloads))
	}
	if st := (Paths{Home: r.home}).LoadState(); st.ID != 3 || st.Kind != protocol.LLMCommandUnload || st.State != protocol.LLMCmdDone {
		t.Errorf("saved %+v", st)
	}
}

func TestUnloadRefusalIsShownAsIsAndNeverForced(t *testing.T) {
	r := newRig(t)
	r.loaded("llama3")
	r.strata.set(func() {
		r.strata.unloadStatus, r.strata.unloadBody = 409, `{"error":"Finish or cancel this model's requests first."}`
	})
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandUnload, Model: "llama3"})
	r.tick()
	r.tick()
	c := r.farm.last().Command
	if c == nil || c.State != protocol.LLMCmdFailed || c.Message != "Finish or cancel this model's requests first." {
		t.Fatalf("%+v", c)
	}
	if len(r.strata.unloads) != 1 || len(r.strata.ops) != 0 {
		t.Errorf("asked once, no retry or force: %v %v", r.strata.unloads, r.strata.ops)
	}
}

func TestUnloadOfAModelThatIsNotLoadedAndOfAnUnsafeInstanceId(t *testing.T) {
	r := newRig(t)
	r.loaded("llama3")
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandUnload, Model: "qwen3-coder"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdDone || len(r.strata.unloads) != 0 {
		t.Errorf("already gone is done, nothing sent: %+v", c)
	}
	r.strata.set(func() {
		r.strata.native = nativeDoc([]string{`{"id":"../../x","model":"evil","status":"ready"}`}, []string{`{"model":"evil","ready":true}`})
	})
	r.farm.give(protocol.LLMCommand{ID: 2, Kind: protocol.LLMCommandUnload, Model: "evil"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdFailed || len(r.strata.unloads) != 0 {
		t.Errorf("an id outside [a-z0-9-] is never put in a path: %+v %v", c, r.strata.unloads)
	}
}

func TestUnloadRunningIsFollowedAcrossARestart(t *testing.T) {
	r := newRig(t)
	r.loaded("llama3")
	r.farm.give(protocol.LLMCommand{ID: 4, Kind: protocol.LLMCommandUnload, Model: "llama3"})
	r.tick()
	r.node = r.newNode() // restart while the instance is still there
	r.tick()
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdRunning {
		t.Fatalf("%+v", c)
	}
	r.loaded()
	r.tick()
	if c := r.farm.last().Command; c == nil || c.State != protocol.LLMCmdDone {
		t.Fatalf("%+v", c)
	}
	if len(r.strata.unloads) != 1 {
		t.Errorf("not asked again after the restart: %v", r.strata.unloads)
	}
}

// loadedStatus sets one instance of a model with the given status (and words).
func (r *rig) loadedStatus(model, status, detail string) {
	extra := ""
	if detail != "" {
		extra = `,"error":"` + detail + `"`
	}
	r.strata.set(func() {
		r.strata.native = nativeDoc([]string{`{"id":"i-` + model + `","model":"` + model + `","status":"` + status + `"` + extra + `}`},
			[]string{`{"model":"llama3","ready":true}`, `{"model":"qwen3-coder","ready":true}`})
	})
}

func TestALoadIsDoneOnlyWhenTheInstanceIsReady(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.loadedStatus("llama3", "loading", "")
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("loading keeps waiting: %+v", c)
	}
	r.loadedStatus("llama3", "ready", "")
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdDone {
		t.Fatalf("ready is done: %+v", c)
	}
}

func TestALoadFailsWithTheHostsWordsOnError(t *testing.T) {
	r := newRig(t)
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.loadedStatus("llama3", "error", "out of memory")
	r.tick()
	c := r.farm.last().Command
	if c.State != protocol.LLMCmdFailed || c.Message != "out of memory" {
		t.Fatalf("%+v", c)
	}
}

func TestAStuckErrorInstanceDoesNotMakeANewLoadDoneOrFailAtOnce(t *testing.T) {
	r := newRig(t)
	r.loadedStatus("llama3", "error", "old failure")
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	if len(r.strata.ops) != 1 {
		t.Fatalf("Strata must be asked again, ops %q", r.strata.ops)
	}
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("the old error is old news: %+v", c)
	}
	r.now = r.now.Add(staleErrGrace + time.Second)
	r.tick() // still the same error after the grace: that is the answer
	if c := r.farm.last().Command; c.State != protocol.LLMCmdFailed || c.Message != "old failure" {
		t.Fatalf("%+v", c)
	}
}

func TestALoadingInstanceIsNotAskedAgainAndAnUnloadingOneIsStillThere(t *testing.T) {
	r := newRig(t)
	r.loadedStatus("llama3", "loading", "")
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	if len(r.strata.ops) != 0 {
		t.Errorf("already loading: no second load, ops %q", r.strata.ops)
	}
	r2 := newRig(t)
	r2.loadedStatus("llama3", "unloading", "")
	r2.farm.give(protocol.LLMCommand{ID: 6, Kind: protocol.LLMCommandUnload, Model: "llama3"})
	r2.tick()
	r2.tick()
	if c := r2.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("unloading is still present: %+v", c)
	}
}

func TestUnloadTakesEveryInstanceOfTheModel(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() {
		r.strata.native = nativeDoc([]string{`{"id":"a1","model":"llama3","status":"ready"}`, `{"id":"a2","model":"llama3","status":"ready"}`},
			[]string{`{"model":"llama3","ready":true}`})
	})
	r.farm.give(protocol.LLMCommand{ID: 3, Kind: protocol.LLMCommandUnload, Model: "llama3"})
	r.tick()
	if got := r.strata.unloads; len(got) != 2 || got[0] != "/api/native/instances/a1/unload" || got[1] != "/api/native/instances/a2/unload" {
		t.Fatalf("%q", got)
	}
	r.strata.set(func() {
		r.strata.native = nativeDoc([]string{`{"id":"a2","model":"llama3","status":"ready"}`}, []string{`{"model":"llama3","ready":true}`})
	})
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("one instance is left: %+v", c)
	}
	r.strata.set(func() { r.strata.native = nativeDoc(nil, []string{`{"model":"llama3","ready":true}`}) })
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdDone {
		t.Fatalf("%+v", c)
	}
}

func TestALockOfADeadProgramIsFreeAtOnce(t *testing.T) {
	r := newRig(t)
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	p := r.node.Paths
	// fresh file, dead owner: what Stop-Process -Force leaves behind
	os.WriteFile(p.Lock(), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	if p.Running(time.Now()) {
		t.Error("a dead owner does not run")
	}
	if err := p.AcquireLock(time.Now()); err != nil {
		t.Errorf("%v", err)
	}
	// fresh file, live owner (this test)
	if !p.Running(time.Now()) {
		t.Error("a live owner runs")
	}
}

func TestTheLockStaysFreshDuringASlowTick(t *testing.T) {
	old := lockTouchEvery
	lockTouchEvery = 20 * time.Millisecond
	defer func() { lockTouchEvery = old }()
	r := newRig(t)
	r.strata.set(func() {
		r.strata.extra = func(w http.ResponseWriter, req *http.Request) bool { time.Sleep(300 * time.Millisecond); return false }
	})
	r.node.Now = time.Now
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.node.Run(ctx); close(done) }()
	time.Sleep(100 * time.Millisecond)
	first, _ := os.Stat(r.node.Paths.Lock())
	time.Sleep(150 * time.Millisecond)
	second, _ := os.Stat(r.node.Paths.Lock())
	cancel()
	<-done
	if first == nil || second == nil || !second.ModTime().After(first.ModTime()) {
		t.Errorf("the lock was not touched while the first tick was busy: %v %v", first, second)
	}
}

// Strata answers an unload only when the model has stopped. The reports go on
// meanwhile and the command ends well.
func TestSlowUnloadDoesNotStopTheReports(t *testing.T) {
	old := inlineWait
	inlineWait = 50 * time.Millisecond
	t.Cleanup(func() { inlineWait = old })
	r := newRig(t)
	release := make(chan struct{})
	r.strata.extra = func(w http.ResponseWriter, req *http.Request) bool {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/unload") {
			// the fake holds its lock here: let the reads go on while the unload waits
			r.strata.mu.Unlock()
			<-release
			r.strata.mu.Lock()
		}
		return false
	}
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandUnload, Model: "qwen3-coder"})
	start := time.Now()
	r.tick()
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("the tick waited %v for the unload", d)
	}
	r.tick()
	if rep := r.farm.last(); rep.Command == nil || rep.Command.State != protocol.LLMCmdRunning {
		t.Fatalf("%+v", rep.Command)
	}
	r.strata.mu.Lock()
	r.strata.native = nativeDoc(nil, []string{`{"model":"qwen3-coder","model_name":"Qwen3 Coder 30B","ready":true}`})
	r.strata.mu.Unlock()
	close(release)
	r.tick()
	if rep := r.farm.last(); rep.Command == nil || rep.Command.State != protocol.LLMCmdDone {
		t.Fatalf("%+v", rep.Command)
	}
}
