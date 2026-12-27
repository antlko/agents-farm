package store_test

import (
	"errors"
	"testing"
	"time"

	"agent-farm/internal/crypt"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func llmNode(t *testing.T, k *testkit.Kit, name string) store.LLMNode {
	t.Helper()
	q := k.St.Q()
	row, err := q.CreateLLMToken(k.Ctx, crypt.Hash("lreg_"+name), k.Clock.Now(), k.Clock.Now().Add(time.Hour))
	k.Must(err)
	n, err := q.RegisterLLMNode(k.Ctx, row.ID, name, crypt.Hash("flk_"+name), []byte(`{"os":"windows","arch":"amd64","version":"0.1.0"}`), k.Clock.Now())
	k.Must(err)
	return n
}

func report(models ...string) protocol.LLMReportRequest {
	r := protocol.LLMReportRequest{Host: protocol.HostOK, HostKind: protocol.HostStrata, Share: protocol.LLMShare{State: protocol.ShareOff}}
	for _, m := range models {
		r.Installed = append(r.Installed, protocol.LLMInstalled{Model: m, Name: m, Ready: m != "broken"})
	}
	return protocol.EnsureLLMReport(r)
}

func TestLLMNodeRegistration(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	now := k.Clock.Now()
	pending, err := q.CreateLLMToken(k.Ctx, crypt.Hash("lreg_a"), now, now.Add(time.Hour))
	k.Must(err)
	if list, _ := q.ListLLMNodes(k.Ctx); len(list) != 0 {
		t.Fatalf("a pending token is not a node: %+v", list)
	}
	if _, err := q.LLMNodeByKeyHash(k.Ctx, crypt.Hash("flk_a")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no key before registration: %v", err)
	}
	got, err := q.LLMNodeByTokenHash(k.Ctx, crypt.Hash("lreg_a"))
	k.Must(err)
	if got.ID != pending.ID || got.UsedAt != nil {
		t.Fatalf("%+v", got)
	}
	// an expired token cannot register
	if _, err := q.RegisterLLMNode(k.Ctx, pending.ID, "pc", crypt.Hash("flk_a"), []byte(`{}`), now.Add(2*time.Hour)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}
	n, err := q.RegisterLLMNode(k.Ctx, pending.ID, "pc", crypt.Hash("flk_a"), []byte(`{"os":"windows","arch":"amd64","version":"0.1.0"}`), now)
	k.Must(err)
	if n.Name != "pc" || n.UsedAt == nil || store.ParseLLMInfo(n.Info).OS != "windows" {
		t.Fatalf("%+v", n)
	}
	// a token works once
	if _, err := q.RegisterLLMNode(k.Ctx, pending.ID, "pc2", crypt.Hash("flk_b"), []byte(`{}`), now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second use: %v", err)
	}
	if got, err := q.LLMNodeByTokenHash(k.Ctx, crypt.Hash("lreg_a")); err != nil || got.UsedAt == nil {
		t.Fatalf("a used token is still found, as used: %+v %v", got, err)
	}
	if got, err := q.LLMNodeByKeyHash(k.Ctx, crypt.Hash("flk_a")); err != nil || got.ID != n.ID {
		t.Fatalf("by key: %+v %v", got, err)
	}
	// a worker key never opens a node
	k.Worker("w1", 1, nil)
	if _, err := q.LLMNodeByKeyHash(k.Ctx, crypt.Hash("fnk_w1")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("worker key: %v", err)
	}
	// names are unique among live nodes
	other := llmNode(t, k, "laptop")
	if err := q.RenameLLMNode(k.Ctx, other.ID, "pc"); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("duplicate rename: %v", err)
	}
	k.Must(q.RenameLLMNode(k.Ctx, other.ID, "garage"))
	p2, _ := q.CreateLLMToken(k.Ctx, crypt.Hash("lreg_c"), now, now.Add(time.Hour))
	if free, err := q.FreeLLMName(k.Ctx, "pc"); err != nil || free != "pc-2" {
		t.Fatalf("free name: %q %v", free, err)
	}
	if _, err := q.RegisterLLMNode(k.Ctx, p2.ID, "pc", crypt.Hash("flk_c"), []byte(`{}`), now); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("duplicate register: %v", err)
	}
	if err := q.RenameLLMNode(k.Ctx, p2.ID, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a pending row cannot be renamed: %v", err)
	}
	list, _ := q.ListLLMNodes(k.Ctx)
	if len(list) != 2 || list[0].Name != "garage" || list[1].Name != "pc" {
		t.Fatalf("list %+v", list)
	}
	// remove: a registered node is revoked and its name is free; a pending row is deleted
	k.Must(q.RemoveLLMNode(k.Ctx, n.ID, now))
	if _, err := q.LLMNodeByKeyHash(k.Ctx, crypt.Hash("flk_a")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("removed key: %v", err)
	}
	if _, err := q.LLMNodeByID(k.Ctx, n.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("removed by id: %v", err)
	}
	if err := q.RemoveLLMNode(k.Ctx, n.ID, now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	k.Must(q.RemoveLLMNode(k.Ctx, p2.ID, now))
	if _, err := q.LLMNodeByTokenHash(k.Ctx, crypt.Hash("lreg_c")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("removed pending token: %v", err)
	}
	p3, _ := q.CreateLLMToken(k.Ctx, crypt.Hash("lreg_d"), now, now.Add(time.Hour))
	if _, err := q.RegisterLLMNode(k.Ctx, p3.ID, "pc", crypt.Hash("flk_d"), []byte(`{}`), now); err != nil {
		t.Fatalf("the name of a removed node is free: %v", err)
	}
}

func TestLLMReportAndOnline(t *testing.T) {
	k := testkit.New(t)
	n := llmNode(t, k, "pc")
	q := k.St.Q()
	if n.LastSeenAt != nil || store.LLMOnline(n, k.Clock.Now()) {
		t.Fatal("a new node has not reported")
	}
	if rep := store.ParseLLMReport(n.Report); rep.Host != "" || rep.HostKind != "" || rep.Loaded == nil || rep.Installed == nil || rep.VRAMUsedGB != nil {
		t.Fatalf("no report yet must read as nothing, not zeros: %+v", rep)
	}
	r := report("qwen")
	r.VRAMUsedGB = ptrF(9.5)
	cmd, err := k.St.LLMReport(k.Ctx, n.ID, r, k.Clock.Now())
	k.Must(err)
	if cmd != nil {
		t.Fatalf("no command: %+v", cmd)
	}
	n, _ = q.LLMNodeByID(k.Ctx, n.ID)
	got := store.ParseLLMReport(n.Report)
	if !store.LLMOnline(n, k.Clock.Now()) || got.VRAMTotalGB != nil || got.VRAMUsedGB == nil || *got.VRAMUsedGB != 9.5 || len(got.Installed) != 1 {
		t.Fatalf("%+v", got)
	}
	k.Clock.Advance(protocol.LLMOfflineAfterS*time.Second + time.Second)
	if store.LLMOnline(n, k.Clock.Now()) {
		t.Fatal("offline after 20 s")
	}
	if _, err := k.St.LLMReport(k.Ctx, 9999, r, k.Clock.Now()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown node: %v", err)
	}
}

func ptrF(f float64) *float64 { return &f }

func TestLLMCommandLifecycle(t *testing.T) {
	k := testkit.New(t)
	n := llmNode(t, k, "pc")
	q := k.St.Q()
	now := func() time.Time { return k.Clock.Now() }
	rep := func(c *protocol.LLMCommandReport, models ...string) *protocol.LLMCommand {
		r := report(models...)
		r.Command = c
		cmd, err := k.St.LLMReport(k.Ctx, n.ID, r, now())
		k.Must(err)
		return cmd
	}
	state := func() store.LLMCommandRec {
		x, _ := q.LLMNodeByID(k.Ctx, n.ID)
		return store.ParseLLMCommand(x.Command)
	}

	// offline: no report yet
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, now()); !errors.Is(err, store.ErrLLMOffline) {
		t.Fatalf("before the first report: %v", err)
	}
	rep(nil, "qwen", "gemma", "broken")
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "nothing", false, now()); !errors.Is(err, store.ErrLLMModel) {
		t.Fatalf("unknown model: %v", err)
	}
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "broken", false, now()); !errors.Is(err, store.ErrLLMModel) {
		t.Fatalf("not ready model: %v", err)
	}
	if _, err := k.St.CreateLLMCommand(k.Ctx, 9999, protocol.LLMCommandLoad, "qwen", false, now()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown node: %v", err)
	}
	c, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, now())
	k.Must(err)
	if c.ID != 1 || c.State != protocol.LLMCmdPending {
		t.Fatalf("%+v", c)
	}
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "gemma", false, now()); !errors.Is(err, store.ErrLLMBusy) {
		t.Fatalf("second command while pending: %v", err)
	}
	// given at most once
	if got := rep(nil, "qwen", "gemma"); got == nil || got.ID != 1 || got.Kind != "load" || got.Model != "qwen" {
		t.Fatalf("delivered: %+v", got)
	}
	if s := state(); s.State != protocol.LLMCmdRunning || s.DeliveredAt == nil {
		t.Fatalf("%+v", s)
	}
	if got := rep(&protocol.LLMCommandReport{ID: 1, State: protocol.LLMCmdRunning}, "qwen", "gemma"); got != nil {
		t.Fatalf("given twice: %+v", got)
	}
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "gemma", false, now()); !errors.Is(err, store.ErrLLMBusy) {
		t.Fatalf("second command while running: %v", err)
	}
	rep(&protocol.LLMCommandReport{ID: 1, State: protocol.LLMCmdDone, Message: ""}, "qwen", "gemma")
	if s := state(); s.State != protocol.LLMCmdDone || s.FinishedAt == nil {
		t.Fatalf("%+v", s)
	}
	// the host's refusal is kept as is
	c, err = k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "gemma", false, now())
	k.Must(err)
	if c.ID != 2 {
		t.Fatalf("ids go up: %+v", c)
	}
	rep(nil, "qwen", "gemma")
	rep(&protocol.LLMCommandReport{ID: 2, State: protocol.LLMCmdFailed, Message: "Finish or cancel native requests before switching models."}, "qwen", "gemma")
	if s := state(); s.State != protocol.LLMCmdFailed || s.Message != "Finish or cancel native requests before switching models." {
		t.Fatalf("%+v", s)
	}
	// a delivered command that the next report does not mention is lost
	mustCmd(t)(k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, now()))
	rep(nil, "qwen", "gemma")
	rep(nil, "qwen", "gemma")
	if s := state(); s.ID != 3 || s.State != protocol.LLMCmdFailed || s.Message != "The machine did not confirm the command." {
		t.Fatalf("%+v", s)
	}
	// a report that names another command does not confirm it either
	mustCmd(t)(k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, now()))
	rep(nil, "qwen")
	rep(&protocol.LLMCommandReport{ID: 99, State: protocol.LLMCmdDone}, "qwen")
	if s := state(); s.ID != 4 || s.State != protocol.LLMCmdFailed {
		t.Fatalf("%+v", s)
	}
	// not delivered in 60 s: failed, and a new command is possible (the node must be online)
	mustCmd(t)(k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, now()))
	k.Clock.Advance(protocol.LLMCommandExpireS*time.Second + time.Second)
	if at := state().At(now()); at.State != protocol.LLMCmdFailed || at.Message != "The machine did not pick it up in time." {
		t.Fatalf("read side: %+v", at)
	}
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, now()); !errors.Is(err, store.ErrLLMOffline) {
		t.Fatalf("offline after a minute: %v", err)
	}
	if got := rep(nil, "qwen"); got != nil {
		t.Fatalf("an expired command is never given: %+v", got)
	}
	if s := state(); s.ID != 5 || s.State != protocol.LLMCmdFailed || s.Message != "The machine did not pick it up in time." {
		t.Fatalf("%+v", s)
	}
	mustCmd(t)(k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, now()))
	// a command that runs too long fails
	rep(nil, "qwen")
	k.Clock.Advance(protocol.LLMCommandMaxRunS*time.Second + time.Second)
	rep(&protocol.LLMCommandReport{ID: 6, State: protocol.LLMCmdRunning}, "qwen")
	if s := state(); s.ID != 6 || s.State != protocol.LLMCmdFailed || s.Message != "The machine did not finish in time." {
		t.Fatalf("%+v", s)
	}
}

func mustCmd(t *testing.T) func(store.LLMCommandRec, error) {
	return func(_ store.LLMCommandRec, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestLLMKeepAndUnloadCommands(t *testing.T) {
	k := testkit.New(t)
	n := llmNode(t, k, "pc")
	now := func() time.Time { return k.Clock.Now() }
	r := report("qwen", "gemma")
	r.Loaded = []protocol.LLMLoaded{{Model: "qwen", APIModelID: "qwen", Status: "ready"}}
	send := func(c *protocol.LLMCommandReport) *protocol.LLMCommand {
		r.Command = c
		cmd, err := k.St.LLMReport(k.Ctx, n.ID, r, now())
		k.Must(err)
		return cmd
	}
	send(nil)
	// keep travels with a load
	mustCmd(t)(k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "gemma", true, now()))
	if got := send(nil); got == nil || got.Kind != "load" || got.Model != "gemma" || !got.Keep {
		t.Fatalf("keep not delivered: %+v", got)
	}
	send(&protocol.LLMCommandReport{ID: 1, State: protocol.LLMCmdDone})
	// an unload needs a loaded model, never "keep"
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandUnload, "gemma", false, now()); !errors.Is(err, store.ErrLLMNotLoaded) {
		t.Fatalf("not loaded: %v", err)
	}
	c, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandUnload, "qwen", true, now())
	k.Must(err)
	if c.Keep || c.Kind != protocol.LLMCommandUnload {
		t.Fatalf("%+v", c)
	}
	if got := send(nil); got == nil || got.Kind != "unload" || got.Model != "qwen" || got.Keep {
		t.Fatalf("unload delivered: %+v", got)
	}
	if _, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandUnload, "qwen", false, now()); !errors.Is(err, store.ErrLLMBusy) {
		t.Fatalf("busy: %v", err)
	}
	send(&protocol.LLMCommandReport{ID: 2, State: protocol.LLMCmdFailed, Message: "Finish or cancel this model's requests first."})
	if s := store.ParseLLMCommand(mustNode(t, k, n.ID).Command); s.State != protocol.LLMCmdFailed || s.Message != "Finish or cancel this model's requests first." {
		t.Fatalf("%+v", s)
	}
}

func mustNode(t *testing.T, k *testkit.Kit, id int64) store.LLMNode {
	t.Helper()
	n, err := k.St.Q().LLMNodeByID(k.Ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A machine that goes silent while a command runs shows it as failed at once,
// and a machine that reports "done" afterwards turns it into done: its own word
// wins over the silence and over the time limit.
func TestLLMSilentMachineCommandIsFailedForNowAndRecovers(t *testing.T) {
	k := testkit.New(t)
	n := llmNode(t, k, "pc")
	q := k.St.Q()
	rep := func(c *protocol.LLMCommandReport) {
		r := report("qwen")
		r.Command = c
		_, err := k.St.LLMReport(k.Ctx, n.ID, r, k.Clock.Now())
		k.Must(err)
	}
	node := func() store.LLMNode {
		x, err := q.LLMNodeByID(k.Ctx, n.ID)
		k.Must(err)
		return x
	}
	for _, wait := range []time.Duration{time.Minute, protocol.LLMCommandMaxRunS*time.Second + time.Minute} {
		rep(nil)
		cmd, err := k.St.CreateLLMCommand(k.Ctx, n.ID, protocol.LLMCommandLoad, "qwen", false, k.Clock.Now())
		k.Must(err)
		rep(nil) // delivered
		rep(&protocol.LLMCommandReport{ID: cmd.ID, State: protocol.LLMCmdRunning})
		if c := store.ParseLLMCommand(node().Command).AtNode(node(), k.Clock.Now()); c.State != protocol.LLMCmdRunning {
			t.Fatalf("online: %+v", c)
		}
		k.Clock.Advance(protocol.LLMOfflineAfterS*time.Second + time.Second)
		if c := store.ParseLLMCommand(node().Command).AtNode(node(), k.Clock.Now()); c.State != protocol.LLMCmdFailed || c.Message != store.LLMSilentText {
			t.Fatalf("silent: %+v", c)
		}
		k.Clock.Advance(wait)
		rep(&protocol.LLMCommandReport{ID: cmd.ID, State: protocol.LLMCmdDone})
		if c := store.ParseLLMCommand(node().Command); c.State != protocol.LLMCmdDone || c.ID != cmd.ID {
			t.Fatalf("recovered after %v: %+v", wait, c)
		}
	}
}
