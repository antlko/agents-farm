package dispatch_test

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

// The context length of a model on a model machine: the machine's list may ask for
// one, and the farm loads the model again when it is loaded with another.

const oneStep = "name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"

func ctxPtr(n int) *int { return &n }

// ctxReport is a Strata report of a machine that can apply a context, with a
// loaded (ctx is what Strata says, asked what it was asked; 0 = not said).
func ctxReport(loadedCtx, asked int) protocol.LLMReportRequest {
	r := report("a")
	r.CanContext = true
	r.Loaded[0].Context = ctxPtr(loadedCtx)
	if asked > 0 {
		r.Loaded[0].AskedContext = ctxPtr(asked)
	}
	return r
}

func saveContext(t *testing.T, k *testkit.Kit, n store.LLMNode, model string, c int) {
	t.Helper()
	k.Must(k.St.Q().SetLLMModelContext(k.Ctx, n.ID, model, c))
}

func TestAModelLoadedWithAnotherContextIsLoadedAgainWithTheSavedOne(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", ctxReport(32768, 0), "a")
	saveContext(t, k, pc, "a", 65536)
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec(oneStep), nil)

	if resp := k.Claim(w); resp.Assignment != nil {
		t.Fatalf("the model is loaded with another context: the step waits %+v", resp.Assignment)
	}
	cmd := store.ParseLLMCommand(k.MachineNode(pc.ID).Command)
	if cmd.Kind != protocol.LLMCommandLoad || cmd.Model != "a" || cmd.Keep || cmd.Context != 65536 {
		t.Fatalf("%+v", cmd)
	}
	runs, err := k.St.Q().MachineRunsOfTask(k.Ctx, task.ID)
	k.Must(err)
	if len(runs) != 1 || runs[0].Model != "a" || runs[0].CommandID != cmd.ID {
		t.Errorf("the load shows in the task's machine runs: %+v", runs)
	}
	// the command is given with its context
	give := k.MachineReport(pc, ctxReport(32768, 0))
	if give == nil || give.Context != 65536 || give.Kind != protocol.LLMCommandLoad {
		t.Fatalf("%+v", give)
	}
	// asking again while it runs does not give a second command
	k.Claim(w)
	if n := k.MachineNode(pc.ID); n.LastCommandID != 1 {
		t.Fatalf("one load only, last id %d", n.LastCommandID)
	}
	done := ctxReport(65536, 65536)
	done.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdDone}
	k.MachineReport(pc, done)
	a := k.MustClaim(w)
	if a.Local == nil || a.Local.Context != 65536 {
		t.Fatalf("the worker is told the context that is loaded: %+v", a.Local)
	}
}

// The host may load less than asked: the farm believes its finished load and never asks again.
func TestAHostThatLoadedLessIsNotAskedAgain(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", ctxReport(32768, 0), "a")
	saveContext(t, k, pc, "a", 131072)
	w := k.Worker("w", 2, nil)
	k.Task(p, r, k.Spec(oneStep), nil)
	k.Claim(w)
	give := k.MachineReport(pc, ctxReport(32768, 0))
	if give == nil || give.Context != 131072 {
		t.Fatalf("%+v", give)
	}
	// loaded 40960, nothing about what was asked
	done := ctxReport(40960, 0)
	done.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdDone}
	k.MachineReport(pc, done)
	a := k.MustClaim(w)
	if a.Local == nil || a.Local.Context != 40960 {
		t.Fatalf("%+v", a.Local)
	}
	if n := k.MachineNode(pc.ID); n.LastCommandID != 1 {
		t.Fatalf("no second load, last id %d", n.LastCommandID)
	}
}

func TestNoReloadWhenTheContextIsRightOrNotAsked(t *testing.T) {
	cases := map[string]struct {
		saved int
		rep   protocol.LLMReportRequest
	}{
		"same context":                   {65536, ctxReport(65536, 0)},
		"asked is the saved one":         {65536, ctxReport(40960, 65536)},
		"no context saved":               {0, ctxReport(8192, 0)},
		"context not said by the host":   {65536, func() protocol.LLMReportRequest { r := ctxReport(1, 0); r.Loaded[0].Context = nil; return r }()},
		"an older farm-llm cannot do it": {65536, func() protocol.LLMReportRequest { r := ctxReport(8192, 0); r.CanContext = false; return r }()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			k := testkit.New(t)
			p, r := k.Project("shop", nil)
			pc := k.Machine("pc", c.rep, "a")
			if c.saved > 0 {
				saveContext(t, k, pc, "a", c.saved)
			}
			w := k.Worker("w", 2, nil)
			k.Task(p, r, k.Spec(oneStep), nil)
			if a := k.MustClaim(w); a.Local == nil {
				t.Fatal("the step runs")
			}
			if n := k.MachineNode(pc.ID); n.LastCommandID != 0 {
				t.Fatalf("no load command expected, last id %d", n.LastCommandID)
			}
		})
	}
}

func TestAFailedReloadFailsTheStepWithTheHostsWords(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", ctxReport(32768, 0), "a")
	saveContext(t, k, pc, "a", 1048576)
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec(oneStep), nil)
	k.Claim(w)
	give := k.MachineReport(pc, ctxReport(32768, 0))
	failed := ctxReport(32768, 0) // the model is still loaded, as it was
	failed.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdFailed, Message: "Context must be at most 262144."}
	k.MachineReport(pc, failed)
	k.Claim(w)
	got := k.Reload(task.ID)
	if got.Status != dto.TaskFailed || got.FailureMessage == nil || !strings.Contains(*got.FailureMessage, "pc could not load a: Context must be at most 262144.") {
		t.Fatalf("%s %v", got.Status, got.FailureMessage)
	}
	if n := k.MachineNode(pc.ID); n.LastCommandID != 1 {
		t.Fatalf("no loop: last id %d", n.LastCommandID)
	}
}

func TestAManualLoadWithAContextAndTheContextOfAnOlderProgram(t *testing.T) {
	k := testkit.New(t)
	pc := k.Machine("pc", ctxReport(32768, 0), "a")
	old := k.Machine("old", report("a"), "a") // CanContext false: an older farm-llm
	if _, err := k.St.CreateLLMCommandCtx(k.Ctx, pc.ID, protocol.LLMCommandLoad, "a", false, 100, k.Clock.Now()); err == nil {
		t.Error("a context below 1024 is refused")
	}
	if _, err := k.St.CreateLLMCommandCtx(k.Ctx, old.ID, protocol.LLMCommandLoad, "a", false, 8192, k.Clock.Now()); err == nil {
		t.Error("a program that cannot apply a context is not given one")
	}
	c, err := k.St.CreateLLMCommandCtx(k.Ctx, pc.ID, protocol.LLMCommandLoad, "a", false, 8192, k.Clock.Now())
	k.Must(err)
	if c.Context != 8192 {
		t.Errorf("%+v", c)
	}
}
