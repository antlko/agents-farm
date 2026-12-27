package dispatch_test

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

// Model machines per step.

const shareURL = "http://192.168.1.5:8080"

var both = []string{"a", "b"}

func report(loaded ...string) protocol.LLMReportRequest {
	return testkit.StrataReport(shareURL, both, loaded...)
}

// load is what the machine does with the farm's load command: it takes it in a
// report, then says done with the model loaded.
func load(t *testing.T, k *testkit.Kit, n store.LLMNode, model string) {
	t.Helper()
	give := k.MachineReport(n, report(loadedOf(k, n)...))
	if give == nil || give.Kind != protocol.LLMCommandLoad || give.Model != model || give.Keep {
		t.Fatalf("the farm should have asked to load %s (keep=false): %+v", model, give)
	}
	done := report(model)
	done.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdDone}
	k.MachineReport(n, done)
}

func loadedOf(k *testkit.Kit, n store.LLMNode) []string {
	var out []string
	for _, m := range store.ParseLLMReport(k.MachineNode(n.ID).Report).Loaded {
		out = append(out, m.Model)
	}
	return out
}

func holder(k *testkit.Kit, n store.LLMNode) int64 {
	if h := k.MachineNode(n.ID).HeldByTask; h != nil {
		return *h
	}
	return 0
}

const twoModels = "name: Two\nsteps:\n" +
	"  - {id: research, type: plan, worker: w1, machine: pc, model: a}\n" +
	"  - {id: code, type: agent, worker: w2, machine: pc, model: b}\n"

func TestStepsOnAMachineLoadTheirModelsAndNeedNoCommandOnTheWorker(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a", "b")
	w1, w2 := k.Worker("w1", 2, nil), k.Worker("w2", 2, nil)
	task := k.Task(p, r, k.Spec(twoModels), nil)

	// the first claim takes the machine and asks for model a; the step waits
	if resp := k.Claim(w1); resp.Assignment != nil {
		t.Fatalf("model a is not loaded yet: %+v", resp.Assignment)
	}
	if holder(k, pc) != task.ID {
		t.Fatal("the task should hold the machine")
	}
	cmd := store.ParseLLMCommand(k.MachineNode(pc.ID).Command)
	if cmd.Kind != protocol.LLMCommandLoad || cmd.Model != "a" || cmd.Keep || *k.MachineNode(pc.ID).HeldCommandID != cmd.ID {
		t.Fatalf("%+v", cmd)
	}
	// asking again does not give a second command
	k.Claim(w1)
	if n := k.MachineNode(pc.ID); n.LastCommandID != 1 {
		t.Fatalf("one load only, last id %d", n.LastCommandID)
	}
	// another worker cannot take the step: it is pinned to w1
	if resp := k.Claim(w2); resp.Assignment != nil {
		t.Fatal("w2 must not take a step that runs on w1")
	}
	load(t, k, pc, "a")
	a := k.MustClaim(w1)
	if a.Local == nil || *a.Local != (protocol.AssignmentLocal{Endpoint: shareURL, Model: "api-a", Context: 32768, Harness: "opencode"}) {
		t.Fatalf("local: %+v", a.Local)
	}
	if a.Model != "" || a.Effort != "" || a.Profile != "opencode" {
		t.Errorf("model %q effort %q profile %q", a.Model, a.Effort, a.Profile)
	}
	k.Pass(w1, a)
	// the second step: model b is loaded in place of a, and the hold stays
	if resp := k.Claim(w2); resp.Assignment != nil {
		t.Fatal("model b is not loaded yet")
	}
	if holder(k, pc) != task.ID {
		t.Fatal("the hold stays between the steps")
	}
	load(t, k, pc, "b")
	b := k.MustClaim(w2)
	if b.Local == nil || b.Local.Model != "api-b" {
		t.Fatalf("%+v", b.Local)
	}
	k.Pass(w2, b)
}

func TestSecondTaskWaitsAndTheMachineIsFreeAfterTheTask(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report("a"), "a", "b")
	w := k.Worker("w", 4, nil)
	yaml := "name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"
	first := k.Task(p, r, k.Spec(yaml), nil)
	second := k.Task(p, r, k.Spec(yaml), nil)
	a := k.MustClaim(w)
	if a.TaskID != first.ID || holder(k, pc) != first.ID {
		t.Fatalf("task %d, holder %d", a.TaskID, holder(k, pc))
	}
	if resp := k.Claim(w); resp.Assignment != nil {
		t.Fatal("the machine is in use")
	}
	k.Pass(w, a)
	if got := k.Reload(first.ID).Status; got != dto.TaskCompleted {
		t.Fatalf("status %s", got)
	}
	if h := holder(k, pc); h != 0 {
		t.Fatalf("the finished task still holds the machine: %d", h)
	}
	if got := k.MustClaim(w); got.TaskID != second.ID {
		t.Fatalf("the second task goes now: %d", got.TaskID)
	}
}

func TestMachineCodeWords(t *testing.T) {
	k := testkit.New(t)
	now := k.Clock.Now()
	sets := func(name string, rep protocol.LLMReportRequest, models ...string) dispatch.Candidate {
		n := k.Machine(name, rep, models...)
		ms, err := dispatch.LoadMachines(k.Ctx, k.St.Q(), k.Clock.Now())
		k.Must(err)
		return dispatch.Candidate{Spec: pipeline.Step{ID: "s", Type: "agent", Machine: n.Name, Model: "a"}, Machines: ms, PipelineMachines: []string{n.Name},
			Task: store.Task{ID: 7}}
	}
	cases := []struct {
		name   string
		cand   func() dispatch.Candidate
		code   string
		text   string
		load   bool
		failed bool
	}{
		{"loaded", func() dispatch.Candidate { return sets("m1", report("a"), "a") }, dto.EligOK, "", false, false},
		{"installed, not loaded", func() dispatch.Candidate { return sets("m2", report(), "a") }, dto.EligModelLoading, "Loading a on m2", true, false},
		{"loaded, never listed by hand", func() dispatch.Candidate { return sets("m3", report("a")) }, dto.EligOK, "", false, false},
		{"installed, never listed by hand", func() dispatch.Candidate { return sets("m3i", report()) }, dto.EligModelLoading, "Loading a on m3i", true, false},
		{"a name the machine does not have", func() dispatch.Candidate {
			c := sets("m3x", report("a"))
			c.Spec.Model = "zz"
			return c
		}, dto.EligModelUnavailable, "zz is not a model of m3x", false, false},
		{"not installed", func() dispatch.Candidate {
			return sets("m4", testkit.StrataReport(shareURL, []string{"b"}), "a")
		}, dto.EligModelUnavailable, "a is not installed on m4", false, false},
		{"share off", func() dispatch.Candidate {
			rep := report("a")
			rep.Share.State = protocol.ShareOff
			return sets("m5", rep, "a")
		}, dto.EligModelUnavailable, "Turn on Share with other devices in Strata", false, false},
		{"openai cannot switch", func() dispatch.Candidate {
			rep := testkit.StrataReport(shareURL, nil, "b")
			rep.HostKind = protocol.HostOpenAI
			return sets("m6", rep, "a")
		}, dto.EligModelUnavailable, "m6 cannot switch models. Load a there by hand.", false, false},
		{"openai with the model loaded", func() dispatch.Candidate {
			rep := testkit.StrataReport(shareURL, nil, "a")
			rep.HostKind = protocol.HostOpenAI
			return sets("m7", rep, "a")
		}, dto.EligOK, "", false, false},
		{"needs a key", func() dispatch.Candidate {
			rep := report()
			rep.Host = protocol.HostNeedsKey
			return sets("m8", rep, "a")
		}, dto.EligModelUnavailable, "wants an API key", false, false},
		{"unknown machine", func() dispatch.Candidate {
			c := sets("m9", report("a"), "a")
			c.Spec.Machine = "gone"
			return c
		}, dto.EligModelUnavailable, "The machine gone no longer exists", false, false},
	}
	for _, c := range cases {
		got := dispatch.MachineCode(c.cand(), now)
		if got.Code != c.code || !strings.Contains(got.Text, c.text) || got.Load != c.load || got.Fail != c.failed {
			t.Errorf("%s: %+v, want %s %q load=%v", c.name, got, c.code, c.text, c.load)
		}
	}
	// offline: no report for 20 seconds
	c := sets("off", report("a"), "a")
	later := k.Clock.Now().Add(time.Minute)
	ms, err := dispatch.LoadMachines(k.Ctx, k.St.Q(), later)
	k.Must(err)
	c.Machines = ms
	if got := dispatch.MachineCode(c, later); got.Code != dto.EligMachineOffline || got.Text != "off is offline (last seen 1 min ago)" {
		t.Errorf("%+v", got)
	}
}

func TestTwoTasksRaceForOneMachine(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report("a"), "a", "b")
	const n = 6
	var workers []store.Worker
	yaml := "name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"
	for i := range n {
		workers = append(workers, k.Worker(string(rune('a'+i))+"w", 1, nil))
		k.Task(p, r, k.Spec(yaml), nil)
	}
	var mu sync.Mutex
	var got []protocol.Assignment
	var wg sync.WaitGroup
	for _, w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := k.D.Claim(k.Ctx, w.ID)
			if err != nil {
				t.Error(err)
				return
			}
			if resp.Assignment != nil {
				mu.Lock()
				got = append(got, *resp.Assignment)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(got) != 1 {
		t.Fatalf("exactly one task may use the machine, %d did", len(got))
	}
	if holder(k, pc) != got[0].TaskID {
		t.Errorf("holder %d, task %d", holder(k, pc), got[0].TaskID)
	}
}

func TestMachinesInOppositeOrderDoNotDeadlock(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	m1 := k.Machine("m1", report("a"), "a", "b")
	m2 := k.Machine("m2", report("a"), "a", "b")
	ab := "name: AB\nsteps:\n  - {id: one, type: plan, machine: m1, model: a}\n  - {id: two, type: plan, machine: m2, model: a}\n"
	ba := "name: BA\nsteps:\n  - {id: one, type: plan, machine: m2, model: a}\n  - {id: two, type: plan, machine: m1, model: a}\n"
	var ws []store.Worker
	for i := range 8 {
		ws = append(ws, k.Worker(string(rune('a'+i))+"w", 1, nil))
		if i%2 == 0 {
			k.Task(p, r, k.Spec(ab), nil)
		} else {
			k.Task(p, r, k.Spec(ba), nil)
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := map[int64]bool{}
	for _, w := range ws {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := k.D.Claim(k.Ctx, w.ID)
			if err != nil {
				t.Error(err)
				return
			}
			if resp.Assignment != nil {
				mu.Lock()
				won[resp.Assignment.TaskID] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(won) != 1 {
		t.Fatalf("one task holds both machines, %d started: %v", len(won), won)
	}
	h1, h2 := holder(k, m1), holder(k, m2)
	if h1 == 0 || h1 != h2 {
		t.Fatalf("all or none: m1 %d, m2 %d", h1, h2)
	}
}

func TestReviewLoopKeepsTheHoldAndSwitchesBack(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report("a"), "a", "b")
	w := k.Worker("w", 2, nil)
	yaml := "name: Loop\nsteps:\n" +
		"  - {id: code, type: agent, machine: pc, model: a}\n" +
		"  - {id: review, type: reviewer, machine: pc, model: b, on_reject: {goto: code, max: 2}}\n"
	task := k.Task(p, r, k.Spec(yaml), nil)
	code := k.MustClaim(w)
	if code.Local.Model != "api-a" {
		t.Fatalf("%+v", code.Local)
	}
	k.Pass(w, code)
	if resp := k.Claim(w); resp.Assignment != nil {
		t.Fatal("review needs model b")
	}
	load(t, k, pc, "b")
	rev := k.MustClaim(w)
	if rev.Local.Model != "api-b" {
		t.Fatalf("%+v", rev.Local)
	}
	k.Must(k.Result(w, rev, protocol.ResultRequest{Outcome: "rejected", DurationS: 1,
		Review: &protocol.Review{Verdict: protocol.VerdictChanges, Remarks: "Fix it."}}))
	if holder(k, pc) != task.ID {
		t.Fatal("a loop keeps the hold")
	}
	// back to code: model a is loaded again
	if resp := k.Claim(w); resp.Assignment != nil {
		t.Fatal("model a is not loaded now")
	}
	load(t, k, pc, "a")
	again := k.MustClaim(w)
	if again.Step.Key != "code" || again.Local.Model != "api-a" {
		t.Fatalf("%+v %+v", again.Step, again.Local)
	}
}

func TestFailedLoadFailsTheStepAndFreesTheMachine(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a", "b")
	w := k.Worker("w", 2, nil)
	yaml := "name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"
	task := k.Task(p, r, k.Spec(yaml), nil)
	k.Claim(w)
	give := k.MachineReport(pc, report())
	failed := report()
	failed.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdFailed, Message: "Not enough memory."}
	k.MachineReport(pc, failed)
	k.Claim(w)
	got := k.Reload(task.ID)
	if got.Status != dto.TaskFailed || got.FailureMessage == nil || !strings.Contains(*got.FailureMessage, "pc could not load a: Not enough memory.") {
		t.Fatalf("%s %v", got.Status, got.FailureMessage)
	}
	if holder(k, pc) != 0 {
		t.Fatal("the hold must be gone")
	}
}

func TestALoadThatNeverShowsUpFailsAfterAWhile(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a")
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	k.Claim(w)
	give := k.MachineReport(pc, report())
	done := report()
	done.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdDone}
	k.MachineReport(pc, done)
	k.Claim(w)
	if k.Reload(task.ID).Status == dto.TaskFailed {
		t.Fatal("the report may be late: wait")
	}
	k.Clock.Advance((dispatch.ModelWaitAfterDoneS + 1) * time.Second)
	k.MachineReport(pc, report())
	k.Beat(w, nil)
	k.Claim(w)
	if k.Reload(task.ID).Status != dto.TaskFailed {
		t.Fatal("the step should fail instead of loading again and again")
	}
}

func TestReleaseOnApprovalCancelFailureIdleAndButton(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report("a"), "a", "b")
	w := k.Worker("w", 2, nil)
	yaml := "name: Approve\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n  - {id: ok, type: approval}\n  - {id: more, type: plan, machine: pc, model: a}\n"
	keepFresh := func() { k.MachineReport(pc, report("a")); k.Beat(w, nil) }

	// approval: let go while the person decides, take it again after
	task := k.Task(p, r, k.Spec(yaml), nil)
	a := k.MustClaim(w)
	if holder(k, pc) != task.ID {
		t.Fatal("held while the step runs")
	}
	k.Pass(w, a)
	if k.Reload(task.ID).Status != dto.TaskNeedsHuman || holder(k, pc) != 0 {
		t.Fatalf("%s holder %d", k.Reload(task.ID).Status, holder(k, pc))
	}
	k.Must(k.F.Cancel(k.Ctx, task.ID))

	// cancel while held
	task = k.Task(p, r, k.Spec(yaml), nil)
	a = k.MustClaim(w)
	if holder(k, pc) != task.ID {
		t.Fatal("held")
	}
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	if holder(k, pc) != 0 {
		t.Fatal("cancel lets go")
	}

	// failure: the agent errors
	task = k.Task(p, r, k.Spec(yaml), nil)
	a = k.MustClaim(w)
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", DurationS: 1, ReasonCode: strp(protocol.ReasonHarnessFailed), Message: strp("boom")}))
	if k.Reload(task.ID).Status != dto.TaskFailed || holder(k, pc) != 0 {
		t.Fatalf("%s holder %d", k.Reload(task.ID).Status, holder(k, pc))
	}

	// the button
	task = k.Task(p, r, k.Spec(yaml), nil)
	k.MustClaim(w)
	k.Must(k.F.ReleaseMachine(k.Ctx, pc.ID))
	if holder(k, pc) != 0 {
		t.Fatal("the button lets go")
	}
	k.Must(k.F.Cancel(k.Ctx, task.ID))

	// idle: nothing of the task runs for 30 minutes
	task = k.Task(p, r, k.Spec("name: Wait\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n  - {id: code, type: agent, machine: pc, model: b}\n"), nil)
	a = k.MustClaim(w)
	k.Pass(w, a)
	if holder(k, pc) != task.ID {
		t.Fatalf("held between steps, holder %d", holder(k, pc))
	}
	k.Clock.Advance(flow.LLMHoldIdle - time.Minute)
	keepFresh()
	k.Must(k.F.Sweep(k.Ctx))
	if holder(k, pc) != task.ID {
		t.Fatal("29 minutes is not idle yet")
	}
	k.Clock.Advance(2 * time.Minute)
	keepFresh()
	k.Must(k.F.Sweep(k.Ctx))
	if holder(k, pc) != 0 {
		t.Fatal("idle for 30 minutes lets go")
	}
}

func TestAStepOfTheRunningTaskKeepsTheHoldWhileItRuns(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report("a"), "a")
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	k.MustClaim(w)
	for range 4 { // two hours with a step running
		k.Clock.Advance(30 * time.Minute)
		k.MachineReport(pc, report("a"))
		k.Beat(w, []protocol.RunningStep{})
		k.Must(k.F.ExtendLeases(k.Ctx))
		k.Must(k.F.Sweep(k.Ctx))
	}
	if h := holder(k, pc); h != task.ID && k.Reload(task.ID).Status == dto.TaskRunning {
		t.Fatalf("a running step keeps its machine, holder %d", h)
	}
}

func TestWorkerOfTheStepWinsOverTheTasks(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w1, w2 := k.Worker("w1", 2, nil), k.Worker("w2", 2, nil)
	yaml := "name: Pin\nsteps:\n  - {id: code, type: agent, profile: claude, worker: w2}\n"
	k.Task(p, r, k.Spec(yaml), func(in *flow.NewTaskInput) { in.WorkerID = &w1.ID })
	if resp := k.Claim(w1); resp.Assignment != nil {
		t.Fatal("the step runs on w2, not on the task's worker")
	}
	a := k.MustClaim(w2)
	if a.Step.Key != "code" {
		t.Fatal(a.Step.Key)
	}
}

func TestAWorkerOfRevision4CannotRunAMachineStep(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	k.Machine("pc", report("a"), "a")
	old := k.Worker("old", 2, func(i *store.WorkerInfo) { i.Revision = 4 })
	k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	resp := k.Claim(old)
	if resp.Assignment != nil || resp.IdleReason == nil || *resp.IdleReason != protocol.IdleNoMatch {
		t.Fatalf("%+v", resp)
	}
	// the answer says why, and the machine is not taken for a worker that cannot run it
	ws, err := dispatch.Views(k.Ctx, k.St.Q(), k.Clock.Now(), k.Set.Lease)
	k.Must(err)
	c := dispatch.Candidate{Spec: pipeline.Step{Type: "plan", Machine: "pc", Model: "a"}, Step: store.Step{Slots: 1}, Project: store.Project{AllWorkers: true, MaxTasks: 1}}
	if got := dispatch.Eligibility(ws[0], c, false, k.Clock.Now()); got != dto.EligUpdateRequired {
		t.Fatalf("%s", got)
	}
	if got := dispatch.Explain(ws[0], c, dto.EligUpdateRequired); got != "old must be updated to run this step. The command is on the worker's page." {
		t.Fatalf("%s", got)
	}
}

func TestTaskStartChecksTheNamesOfTheSteps(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	k.Worker("w1", 2, nil)
	k.Machine("pc", report("a"), "a")
	try := func(step string) error {
		_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "Do it",
			Spec: k.Spec("name: X\nsteps:\n  - " + step + "\n")})
		return err
	}
	for step, field := range map[string]string{
		"{id: s, type: agent, profile: claude, worker: nobody}":          "steps.s.worker",
		"{id: s, type: agent, machine: nope, model: a}":                  "steps.s.machine",
		"{id: s, type: agent, machine: pc, model: other}":                "steps.s.model",
		"{id: s, type: agent, worker: w1, machine: pc, model: a}":        "",
		"{id: s, type: check, run: make, worker: w1}":                    "",
		"{id: s, type: agent, machine: pc, model: a, profile: claude}":   "",
		"{id: s, type: agent, machine: pc, model: a, profile: opencode}": "",
	} {
		err := try(step)
		var fe *flow.Error
		switch {
		case field == "" && err != nil:
			t.Errorf("%s: %v", step, err)
		case field != "" && (!errors.As(err, &fe) || fe.Fields[field] == ""):
			t.Errorf("%s: want a problem on %s, got %v", step, field, err)
		}
	}
	// a project that does not use the worker
	p2, r2 := k.Project("other", func(pr *store.Project) { pr.AllWorkers = false })
	_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p2.ID, RepositoryID: r2.ID, Description: "Do it",
		Spec: k.Spec("name: X\nsteps:\n  - {id: s, type: agent, profile: claude, worker: w1}\n")})
	var fe *flow.Error
	if !errors.As(err, &fe) || !strings.Contains(fe.Fields["steps.s.worker"], "This project does not use w1") {
		t.Errorf("%v", err)
	}
}

// A model that was loaded for an earlier step and is gone later (evicted, or unloaded
// in Strata's own app) is loaded again; the task does not fail.
func TestAModelThatIsGoneLaterIsLoadedAgain(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a")
	w := k.Worker("w", 2, nil)
	yaml := "name: Same\nsteps:\n  - {id: one, type: plan, machine: pc, model: a}\n  - {id: two, type: plan, machine: pc, model: a}\n"
	task := k.Task(p, r, k.Spec(yaml), nil)
	k.Claim(w)
	load(t, k, pc, "a")
	a := k.MustClaim(w)
	k.Pass(w, a)
	// the model is evicted, and a long time passes
	k.Clock.Advance(5 * time.Minute)
	k.MachineReport(pc, report())
	k.Beat(w, nil)
	k.Claim(w)
	if got := k.Reload(task.ID).Status; got == dto.TaskFailed {
		t.Fatal("the task must not fail because a model went away")
	}
	load(t, k, pc, "a")
	if again := k.MustClaim(w); again.Step.Key != "two" || again.Local == nil {
		t.Fatalf("%+v", again)
	}
}

// A share address or model id a worker would refuse is a wait with plain words, never an assignment.
func TestABadShareAddressOrModelIdWaits(t *testing.T) {
	k := testkit.New(t)
	now := k.Clock.Now()
	for name, mutate := range map[string]func(*protocol.LLMReportRequest){
		"url": func(r *protocol.LLMReportRequest) { r.Share.URL = "http://user:pw@host:1" },
		"ftp": func(r *protocol.LLMReportRequest) { r.Share.URL = "ftp://host" },
		"id":  func(r *protocol.LLMReportRequest) { r.Loaded[0].APIModelID = "bad id; x" },
	} {
		rep := report("a")
		mutate(&rep)
		n := k.Machine("m-"+name, rep, "a")
		ms, err := dispatch.LoadMachines(k.Ctx, k.St.Q(), now)
		k.Must(err)
		c := dispatch.Candidate{Spec: pipeline.Step{ID: "s", Type: "agent", Machine: n.Name, Model: "a"}, Machines: ms, PipelineMachines: []string{n.Name}, Task: store.Task{ID: 7}}
		if got := dispatch.MachineCode(c, now); got.Code != dto.EligModelUnavailable || got.Text == "" {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Review round: machine switching.

func candidateFor(t *testing.T, k *testkit.Kit, n store.LLMNode, task store.Task) dispatch.Candidate {
	t.Helper()
	ms, err := dispatch.LoadMachines(k.Ctx, k.St.Q(), k.Clock.Now())
	k.Must(err)
	return dispatch.Candidate{Spec: pipeline.Step{ID: "s", Type: "agent", Machine: n.Name, Model: "a"}, Machines: ms, PipelineMachines: []string{n.Name}, Task: task}
}

// An instance in the status error is not a load in progress: the model is loaded
// again (once), it does not wait for ever.
func TestAnInstanceInErrorIsLoadedAgainNotWaitedFor(t *testing.T) {
	k := testkit.New(t)
	rep := report("a")
	rep.Loaded[0].Status = "error"
	pc := k.Machine("pc", rep, "a")
	got := dispatch.MachineCode(candidateFor(t, k, pc, store.Task{ID: 7}), k.Clock.Now())
	if got.Code != dto.EligModelLoading || !got.Load {
		t.Fatalf("error must lead to a new load: %+v", got)
	}
	rep.Loaded[0].Status = "loading"
	k.MachineReport(pc, rep)
	got = dispatch.MachineCode(candidateFor(t, k, pc, store.Task{ID: 7}), k.Clock.Now())
	if got.Code != dto.EligModelLoading || got.Load {
		t.Fatalf("loading waits: %+v", got)
	}
}

// A command that is about to unload the model (or load another) must end before a step starts on it.
func TestAStepWaitsForAnotherCommandOfTheMachine(t *testing.T) {
	k := testkit.New(t)
	pc := k.Machine("pc", report("a"), "a", "b")
	_, err := k.St.CreateLLMCommand(k.Ctx, pc.ID, protocol.LLMCommandUnload, "a", false, k.Clock.Now())
	k.Must(err)
	got := dispatch.MachineCode(candidateFor(t, k, pc, store.Task{ID: 7}), k.Clock.Now())
	if got.Code != dto.EligModelLoading || got.Load || !strings.Contains(got.Text, "finishing another load") {
		t.Fatalf("%+v", got)
	}
}

// A machine that goes silent while the task waits for its load fails the step, in a claim and in the sweep.
func TestASilentMachineFailsTheWaitingStepAndFreesTheHold(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a")
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	k.Claim(w) // the hold, the load command and the machine run
	k.MachineReport(pc, report())
	k.Clock.Advance(dispatch.LoadSilentFailS*time.Second + time.Minute)
	k.Must(k.F.Sweep(k.Ctx)) // the first sweep (or one after a gap) waits for the machines to report
	if k.Reload(task.ID).Status == dto.TaskFailed {
		t.Fatal("a sweep after a gap must not fail a step on silence it cannot judge")
	}
	k.Clock.Advance(40 * time.Second)
	k.Must(k.F.Sweep(k.Ctx))
	got := k.Reload(task.ID)
	if got.Status != dto.TaskFailed || holder(k, pc) != 0 {
		t.Fatalf("status %s holder %d", got.Status, holder(k, pc))
	}
	runs, err := k.St.Q().MachineRunsOfTask(k.Ctx, task.ID)
	k.Must(err)
	if len(runs) != 1 || runs[0].Status != store.MachineRunFailed || runs[0].Message == "" || string(runs[0].Replaced) != "[]" {
		t.Fatalf("the run must be closed as failed with the reason: %+v", runs)
	}
}

// A failed load is noticed by the sweep, with no worker asking.
func TestAFailedLoadFailsTheStepInTheSweep(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a")
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	k.Claim(w)
	give := k.MachineReport(pc, report())
	if give == nil {
		t.Fatal("no load command")
	}
	failed := report()
	failed.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdFailed, Message: "Out of memory"}
	k.MachineReport(pc, failed)
	runs, _ := k.St.Q().MachineRunsOfTask(k.Ctx, task.ID)
	if len(runs) != 1 || runs[0].Status != store.MachineRunFailed || runs[0].Message != "Out of memory" {
		t.Fatalf("the report closes the run: %+v", runs)
	}
	k.Must(k.F.Sweep(k.Ctx)) // after a gap the first sweep waits
	k.Clock.Advance(40 * time.Second)
	k.MachineReport(pc, report())
	k.Must(k.F.Sweep(k.Ctx))
	if got := k.Reload(task.ID); got.Status != dto.TaskFailed {
		t.Fatalf("status %s", got.Status)
	}
	runs, _ = k.St.Q().MachineRunsOfTask(k.Ctx, task.ID)
	if len(runs) != 1 || runs[0].Status != store.MachineRunFailed || runs[0].Message != "Out of memory" && !strings.Contains(runs[0].Message, "Out of memory") {
		t.Fatalf("a failed load shows as failed, not stopped: %+v", runs)
	}
}

// A load the machine never picked up is not a refusal: when it is back the load is issued again.
func TestALoadNobodyPickedUpIsIssuedAgain(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a")
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	k.Claim(w)
	k.Clock.Advance(protocol.LLMCommandExpireS*time.Second + 5*time.Second) // never delivered
	k.MachineReport(pc, report())                                           // back: the report expires the old command
	k.Must(k.F.Sweep(k.Ctx))
	k.Clock.Advance(40 * time.Second)
	k.MachineReport(pc, report())
	k.Must(k.F.Sweep(k.Ctx))
	if got := k.Reload(task.ID); got.Status == dto.TaskFailed {
		t.Fatalf("the task must not fail on a command nobody took: %s", got.Status)
	}
	k.Claim(w) // the claim issues the load again
	if n := k.MachineNode(pc.ID); n.LastCommandID != 2 {
		t.Fatalf("a second load command was expected, last id %d", n.LastCommandID)
	}
}

// The model is there although the report does not name the command: the sweep leaves the step alone.
func TestTheSweepLeavesAStepWhoseModelIsReady(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report(), "a")
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	k.Claim(w)
	give := k.MachineReport(pc, report())
	failed := report("a")
	failed.Command = &protocol.LLMCommandReport{ID: give.ID, State: protocol.LLMCmdFailed, Message: "late error"}
	k.MachineReport(pc, failed)
	k.Must(k.F.Sweep(k.Ctx))
	k.Clock.Advance(40 * time.Second)
	k.MachineReport(pc, report("a"))
	k.Must(k.F.Sweep(k.Ctx))
	if got := k.Reload(task.ID); got.Status == dto.TaskFailed {
		t.Fatal("the model is ready: the step must go on")
	}
}

// goto from a step that was itself returned to: review goes back to polish, whose check goes back to code.
func TestMachinesFromFollowsAChainOfGotos(t *testing.T) {
	spec := pipeline.Spec{Steps: []pipeline.Step{
		{ID: "code", Type: "agent", Machine: "m1", Model: "a"},
		{ID: "polish", Type: "agent", Machine: "m2", Model: "a"},
		{ID: "test", Type: "check", OnFail: &pipeline.OnFail{Goto: "code", Max: 2}},
		{ID: "review", Type: "reviewer", Machine: "m2", Model: "a", OnFail: &pipeline.OnFail{Goto: "polish", Max: 2}},
	}}
	if got := flow.MachinesFrom(spec, 3); len(got) != 2 || got[0] != "m1" || got[1] != "m2" {
		t.Fatalf("at review it can return to polish, and from there to code: %v", got)
	}
}

// A machine only passed steps used is let go; a later goto back to it keeps it.
func TestAMachineOfPassedStepsOnlyIsLetGo(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report("a"), "a")
	w := k.Worker("w", 2, nil)
	yaml := "name: Two\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n  - {id: code, type: agent, profile: claude}\n"
	task := k.Task(p, r, k.Spec(yaml), nil)
	a := k.MustClaim(w)
	if holder(k, pc) != task.ID {
		t.Fatal("held while its step runs")
	}
	k.Pass(w, a)
	if got := holder(k, pc); got != 0 {
		t.Fatalf("no later step needs the machine, holder %d", got)
	}
}

func TestMachinesFromKeepsWhatAGotoCanReturnTo(t *testing.T) {
	spec := pipeline.Spec{Steps: []pipeline.Step{
		{ID: "code", Type: "agent", Machine: "pc", Model: "a"},
		{ID: "test", Type: "check", OnFail: &pipeline.OnFail{Goto: "code", Max: 2}},
		{ID: "pr", Type: "pull_request"},
	}}
	if got := flow.MachinesFrom(spec, 1); len(got) != 1 || got[0] != "pc" {
		t.Fatalf("the check can go back to code: %v", got)
	}
	if got := flow.MachinesFrom(spec, 2); len(got) != 0 {
		t.Fatalf("after the check nothing returns: %v", got)
	}
}

// A pipeline names its machines: a machine held by a task cannot be renamed under a running step.
func TestAHeldMachineCannotBeRenamed(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pc := k.Machine("pc", report("a"), "a")
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a}\n"), nil)
	a := k.MustClaim(w)
	var held *store.HeldError
	if err := k.St.Q().RenameLLMNode(k.Ctx, pc.ID, "other"); !errors.As(err, &held) || held.TaskID != task.ID {
		t.Fatalf("rename while held: %v", err)
	}
	if k.MachineNode(pc.ID).Name != "pc" || holder(k, pc) != task.ID {
		t.Fatal("nothing may change")
	}
	k.Pass(w, a)
	if err := k.St.Q().RenameLLMNode(k.Ctx, pc.ID, "other"); err != nil {
		t.Fatalf("rename when free: %v", err)
	}
}

// reportWithEfforts is report(...) whose models list the given levels (nil = the machine does not say).
func reportWithEfforts(levels []string, loaded ...string) protocol.LLMReportRequest {
	r := report(loaded...)
	for i := range r.Installed {
		r.Installed[i].Efforts = levels
	}
	for i := range r.Loaded {
		r.Loaded[i].Efforts = levels
	}
	return r
}

func TestTheEffortOfAMachineStepReachesTheWorkerAndNeedsRevision6(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	k.Machine("pc", reportWithEfforts([]string{"low", "medium", "high"}, "a"), "a")
	old := k.Worker("old", 2, func(i *store.WorkerInfo) { i.Revision = protocol.RevisionMachine })
	cur := k.Worker("cur", 2, nil)
	task := k.Task(p, r, k.Spec("name: One\nsteps:\n  - {id: research, type: plan, machine: pc, model: a, effort: high}\n  - {id: code, type: agent, machine: pc, model: a}\n"), nil)
	_ = task
	// a worker of revision 5 would run the step with no effort at all: it gets nothing
	if resp := k.Claim(old); resp.Assignment != nil || resp.IdleReason == nil || *resp.IdleReason != protocol.IdleNoMatch {
		t.Fatalf("%+v", resp)
	}
	a := k.MustClaim(cur)
	if a.Local == nil || a.Local.Effort != "high" || a.Local.Model != "api-a" || a.Effort != "" {
		t.Fatalf("local %+v effort %q", a.Local, a.Effort)
	}
	k.Pass(cur, a)
	// the step with no effort runs on a worker of revision 5, with an empty effort
	b := k.MustClaim(old)
	if b.Step.Key != "code" || b.Local == nil || b.Local.Effort != "" {
		t.Fatalf("%+v", b)
	}
}

func TestTaskStartRefusesAnEffortThatTheMachinesModelDoesNotList(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	k.Machine("with", reportWithEfforts([]string{"low", "medium", "high"}), "a")
	k.Machine("none", reportWithEfforts([]string{}), "a")
	k.Machine("silent", reportWithEfforts(nil), "a") // an older farm-llm: nothing is known, so nothing is refused
	try := func(step string) error {
		_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "Do it",
			Spec: k.Spec("name: X\nsteps:\n  - " + step + "\n")})
		return err
	}
	for step, want := range map[string]string{
		"{id: s, type: agent, machine: with, model: a, effort: high}":  "",
		"{id: s, type: agent, machine: with, model: a}":                "",
		"{id: s, type: agent, machine: with, model: a, effort: xhigh}": "It takes: low, medium, high",
		"{id: s, type: agent, machine: none, model: a, effort: low}":   "has no effort levels",
		"{id: s, type: agent, machine: silent, model: a, effort: max}": "",
	} {
		err := try(step)
		var fe *flow.Error
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", step, err)
		case want != "" && !errors.As(err, &fe):
			t.Errorf("%s: want a problem, got %v", step, err)
		case want != "" && !strings.Contains(fe.Fields["steps.s.effort"], want):
			t.Errorf("%s: %+v", step, fe.Fields)
		}
	}
}
