package api_test

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

// Local models of a worker from the dashboard: add, delivery in the heartbeat, the
// result, the machine of the profile, remove, cancel and the guards.

func (e *env) addLocal(w *nodeClient, machine int64, model string) resp {
	return e.browser("POST", "/api/workers/"+itoa(w.id)+"/local-models", dto.WorkerLocalModelInput{MachineID: machine, Model: model})
}

func (n *nodeClient) beatWith(results ...protocol.InstructionResult) protocol.HeartbeatResponse {
	var hb protocol.HeartbeatResponse
	n.e.mustStatus(n.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready", Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{},
		InstructionResults: results}), 200).JSON(&hb)
	return hb
}

func (e *env) worker(w *nodeClient) dto.Worker {
	var out dto.Worker
	e.call("GET", "/api/workers/"+itoa(w.id), nil, 200, &out)
	return out
}

func TestInstallLocalModelOnAWorkerEndToEnd(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	pc.mustReport(goodReport())
	w := e.newWorker("mac")
	if !e.worker(w).CanInstall {
		t.Fatal("a worker at the newest revision takes instructions")
	}

	// nothing is set up on the machine's page: the loaded model is installable all the same
	var wk dto.Worker
	e.mustStatus(e.addLocal(w, pc.id, "m1"), 202).JSON(&wk)
	if len(wk.Instructions) != 1 || wk.Instructions[0].State != dto.InstructionPending || wk.Instructions[0].Profile != "local-m1" ||
		wk.Instructions[0].Machine != "pc" || wk.Instructions[0].Kind != dto.InstructionAddLocal {
		t.Fatalf("%+v", wk.Instructions)
	}
	// the worker gets it in the answer of its heartbeat, with the share address and the id on the share
	hb := w.beat()
	if len(hb.Instructions) != 1 {
		t.Fatalf("instructions: %+v", hb.Instructions)
	}
	in := hb.Instructions[0]
	if in.Kind != protocol.InstructionAddLocal || in.Name != "local-m1" || in.Endpoint != "http://192.168.1.20:8792" || in.Model != "m1" || in.Context != 32768 {
		t.Fatalf("%+v", in)
	}
	if got := e.worker(w).Instructions[0].State; got != dto.InstructionSent {
		t.Errorf("state %s", got)
	}
	// until the result arrives it is given again
	if again := w.beat(); len(again.Instructions) != 1 || again.Instructions[0].ID != in.ID {
		t.Fatalf("%+v", again.Instructions)
	}
	if fin := w.beatWith(protocol.InstructionResult{ID: in.ID, State: protocol.InstructionDone}); len(fin.Instructions) != 0 || fin.Instructions == nil {
		t.Fatalf("done: %+v", fin.Instructions)
	}
	if got := e.worker(w).Instructions[0]; got.State != dto.InstructionDone || got.FinishedAt == nil {
		t.Fatalf("%+v", got)
	}
	// the worker's next hello lists the profile; the dashboard knows its machine
	e.mustStatus(w.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 4, Revision: protocol.Revision,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 4},
			{Name: "local-m1", Harness: "opencode", Model: "m1", Status: "ready", Local: true, MaxConcurrent: 1}}}), 200)
	wk = e.worker(w)
	var local dto.ProfileInfo
	for _, p := range wk.Profiles {
		if p.Local {
			local = p
		}
	}
	if local.Name != "local-m1" || local.Machine != "pc" {
		t.Fatalf("profiles: %+v", wk.Profiles)
	}

	// remove it the same way; a cloud profile and an unknown name are refused
	e.mustStatus(e.browser("DELETE", "/api/workers/"+itoa(w.id)+"/local-models/claude", nil), 404)
	e.mustStatus(e.browser("DELETE", "/api/workers/"+itoa(w.id)+"/local-models/local-nope", nil), 404)
	e.mustStatus(e.browser("DELETE", "/api/workers/"+itoa(w.id)+"/local-models/local-m1", nil), 202).JSON(&wk)
	hb = w.beat()
	if len(hb.Instructions) != 1 || hb.Instructions[0].Kind != protocol.InstructionRemoveLocal || hb.Instructions[0].Name != "local-m1" || hb.Instructions[0].Endpoint != "" {
		t.Fatalf("%+v", hb.Instructions)
	}
	w.beatWith(protocol.InstructionResult{ID: hb.Instructions[0].ID, State: protocol.InstructionFailed, Message: "Docker is not running."})
	if got := e.worker(w).Instructions[0]; got.State != dto.InstructionFailed || got.Message != "Docker is not running." {
		t.Fatalf("the failure text reaches the dashboard: %+v", got)
	}
}

func TestInstallLocalModelGuards(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	rep := goodReport()
	pc.mustReport(rep)
	w := e.newWorker("mac")

	// a name the machine does not have, no machine, a machine that does not exist
	var b dto.ErrorBody
	e.mustStatus(e.addLocal(w, pc.id, "nope"), 400).JSON(&b)
	if b.Fields["model"] == "" {
		t.Errorf("%+v", b)
	}
	e.mustStatus(e.addLocal(w, 9999, "m1"), 400).JSON(&b)
	if b.Fields["machine"] == "" {
		t.Errorf("%+v", b)
	}
	// Strata says the id on the share only while the model is loaded
	e.mustStatus(e.addLocal(w, pc.id, "m2"), 400).JSON(&b)
	if b.Fields["model"] == "" {
		t.Errorf("an installed model with no known id: %+v", b)
	}
	// an Ollama machine: the id is the name
	rep.HostKind = protocol.HostOllama
	pc.mustReport(rep)
	// Ollama: m2 is not loaded and has no saved context, so the window is unknown: load it once first
	var nb dto.ErrorBody
	e.mustStatus(e.addLocal(w, pc.id, "m2"), 400).JSON(&nb)
	if nb.Fields["model"] == "" {
		t.Errorf("%+v", nb)
	}
	e.mustStatus(e.addLocal(w, pc.id, "m1"), 202)
	// sharing off: no way to reach it
	rep.Share.State = protocol.ShareOff
	pc.mustReport(rep)
	e.mustStatus(e.addLocal(w, pc.id, "m1"), 400).JSON(&b)
	if b.Fields["model"] == "" {
		t.Errorf("%+v", b)
	}
	// a newer request for the same profile replaces the open one
	rep.Share.State = protocol.ShareOn
	pc.mustReport(rep)
	e.mustStatus(e.addLocal(w, pc.id, "m1"), 202)
	open := 0
	var wk dto.Worker
	wk = e.worker(w)
	for _, in := range wk.Instructions {
		if in.State == dto.InstructionPending {
			open++
		}
	}
	if open != 1 || len(wk.Instructions) != 2 {
		t.Fatalf("%+v", wk.Instructions)
	}
	// cancel: it is not given any more (only while the worker has not taken it)
	e.mustStatus(e.browser("DELETE", "/api/workers/"+itoa(w.id)+"/instructions/"+itoa(wk.Instructions[0].ID), nil), 200)
	if hb := w.beat(); len(hb.Instructions) != 0 {
		t.Fatalf("a canceled instruction is not given: %+v", hb.Instructions)
	}
	e.mustStatus(e.browser("DELETE", "/api/workers/"+itoa(w.id)+"/instructions/"+itoa(wk.Instructions[0].ID), nil), 404)
	// no session: refused
	e.mustStatus(e.req(&httpPlain, "POST", "/api/workers/"+itoa(w.id)+"/local-models", dto.WorkerLocalModelInput{MachineID: pc.id, Model: "m1"}, nil), 401)
}

func TestInstallLocalModelNeedsANewFarmNode(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	pc.mustReport(goodReport())
	old := e.newWorker("old")
	e.mustStatus(old.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 4, Revision: protocol.RevisionInstall - 1,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{}}), 200)
	if e.worker(old).CanInstall {
		t.Error("an older worker cannot take instructions")
	}
	var b dto.ErrorBody
	e.mustStatus(e.addLocal(old, pc.id, "m1"), 409).JSON(&b)
	if b.Error != dto.ErrWorkerUpdateRequired {
		t.Errorf("%+v", b)
	}
	if hb := old.beat(); len(hb.Instructions) != 0 {
		t.Errorf("an old worker is given nothing: %+v", hb.Instructions)
	}
}

// A second machine with the same model gets a profile of its own: the profile of the first (and the
// key stored for it on the worker) is never silently pointed at another machine.
func TestSecondMachineWithTheSameModelGetsItsOwnProfile(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	a, b := e.newLLM("pc-a"), e.newLLM("pc-b")
	a.mustReport(goodReport())
	rep := goodReport()
	rep.Share.URL = "http://192.168.1.99:8792"
	b.mustReport(rep)
	w := e.newWorker("mac")
	var wk dto.Worker
	e.mustStatus(e.addLocal(w, a.id, "m1"), 202).JSON(&wk)
	first := wk.Instructions[0].Profile
	hb := w.beat()
	w.beatWith(protocol.InstructionResult{ID: hb.Instructions[0].ID, State: protocol.InstructionDone})
	e.mustStatus(w.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 4, Revision: protocol.Revision,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: first, Harness: "opencode", Model: "m1", Status: "ready", Local: true, MaxConcurrent: 1}}}), 200)
	// the same machine again: the same profile (an update)
	e.mustStatus(e.addLocal(w, a.id, "m1"), 202).JSON(&wk)
	if wk.Instructions[0].Profile != first {
		t.Fatalf("the same machine keeps its profile: %s", wk.Instructions[0].Profile)
	}
	// another machine, the same model: another name
	e.mustStatus(e.addLocal(w, b.id, "m1"), 202).JSON(&wk)
	if got := wk.Instructions[0].Profile; got == first || !strings.HasPrefix(got, "local-") || len(got) > 32 {
		t.Fatalf("the second machine took the first one's profile: %s vs %s", got, first)
	}
}

// Ollama runs a model with the context of the profile only through the copy the farm makes for it.
func TestOllamaContextNeedsTheCopyToBeLoaded(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	rep := goodReport()
	rep.HostKind = protocol.HostOllama
	pc.mustReport(rep)
	w := e.newWorker("mac")
	e.mustStatus(e.browser("PUT", "/api/llm-nodes/"+itoa(pc.id)+"/model-context", dto.LLMModelContextInput{Model: "m1", Context: func() *int { v := 16384; return &v }()}), 200)
	var b dto.ErrorBody
	e.mustStatus(e.addLocal(w, pc.id, "m1"), 400).JSON(&b)
	if b.Fields["model"] != "Load it once with this context first." {
		t.Fatalf("%+v", b)
	}
	// the copy is loaded: the profile uses its id, so the context is real
	l := rep.Loaded[0]
	l.Model, l.APIModelID = "m1", "m1-farmctx16384"
	rep.Loaded = append(rep.Loaded, l)
	pc.mustReport(rep)
	e.mustStatus(e.addLocal(w, pc.id, "m1"), 202)
	if hb := w.beat(); len(hb.Instructions) != 1 || hb.Instructions[0].Model != "m1-farmctx16384" || hb.Instructions[0].Context != 16384 {
		t.Fatalf("%+v", hb.Instructions)
	}
}

func TestASentRequestIsNotReportedCancelled(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	pc.mustReport(goodReport())
	w := e.newWorker("mac")
	var wk dto.Worker
	e.mustStatus(e.addLocal(w, pc.id, "m1"), 202).JSON(&wk)
	id := wk.Instructions[0].ID
	w.beat() // the worker has it now
	var b dto.ErrorBody
	e.mustStatus(e.browser("DELETE", "/api/workers/"+itoa(w.id)+"/instructions/"+itoa(id), nil), 404).JSON(&b)
	if !strings.Contains(b.Message, "cannot be cancelled") {
		t.Fatalf("%+v", b)
	}
	if got := e.worker(w).Instructions[0].State; got != dto.InstructionSent {
		t.Fatalf("state %s", got)
	}
}

// "Try again now" on a task that waits for a usage limit: the farm forgets the limit and tells the worker.
func TestTryAgainNowForgetsTheLimitAndTellsTheWorker(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "payments", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://github.com/acme/payments", Token: "ghp_testtoken"}}}), 201).JSON(&proj)
	w := e.newWorker("mac")
	old := e.newWorker("old")
	hello := func(n *nodeClient, rev int, status string, avail *int) {
		e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 4, Revision: rev,
			Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "subscription", Status: status, AvailableInS: avail, MaxConcurrent: 1}}}), 200)
	}
	three := 3 * 24 * 3600
	hello(w, protocol.Revision, protocol.ProfileLimitReached, &three)
	hello(old, protocol.RevisionInstall-1, protocol.ProfileLimitReached, &three)
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: One\nsteps:\n  - {id: code, type: agent, profile: claude}\n"}), 201)
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "x", PipelineName: "One"}), 201).JSON(&task)
	var got dto.TryAgainResponse
	e.mustStatus(e.browser("POST", "/api/tasks/"+itoa(task.ID)+"/try-again", nil), 200).JSON(&got)
	if len(got.Asked) != 1 || got.Asked[0] != "mac" || len(got.NeedUpdate) != 1 || got.NeedUpdate[0] != "old" {
		t.Fatalf("%+v", got)
	}
	hb := w.beat()
	if len(hb.Instructions) != 1 || hb.Instructions[0].Kind != protocol.InstructionClearLimit || hb.Instructions[0].Name != "claude" || hb.Instructions[0].Endpoint != "" {
		t.Fatalf("%+v", hb.Instructions)
	}
	if hb := old.beat(); len(hb.Instructions) != 0 {
		t.Fatalf("an old worker is given nothing: %+v", hb.Instructions)
	}
	// the farm's own note of the limit is gone: nothing says limit reached for the worker that was told
	for _, p := range e.worker(w).Profiles {
		if p.Name == "claude" && p.Status != "ready" {
			t.Errorf("status %s", p.Status)
		}
	}
	// nothing holds a limit for the worker that was told any more; the old one still does
	var again dto.TryAgainResponse
	e.mustStatus(e.browser("POST", "/api/tasks/"+itoa(task.ID)+"/try-again", nil), 200).JSON(&again)
	if len(again.Asked) != 0 || len(again.NeedUpdate) != 1 {
		t.Fatalf("%+v", again)
	}
}

// A result text with a NUL, and more results than a worker should send at once, never fail the heartbeat.
func TestHeartbeatAcceptsBadResultTextAndManyResults(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	pc.mustReport(goodReport())
	w := e.newWorker("mac")
	var ids []int64
	for i := 0; i < 25; i++ {
		var wk dto.Worker
		e.mustStatus(e.addLocal(w, pc.id, "m1"), 202).JSON(&wk)
		ids = append(ids, wk.Instructions[0].ID)
		w.beat() // taken; the next request replaces nothing open
		_ = i
	}
	var res []protocol.InstructionResult
	for _, id := range ids {
		res = append(res, protocol.InstructionResult{ID: id, State: protocol.InstructionFailed, Message: "bad \x00 text \xff é"})
	}
	hb := w.beatWith(res...)
	_ = hb
	got := e.worker(w)
	failed := 0
	for _, in := range got.Instructions {
		if in.State == dto.InstructionFailed && in.Message != "" {
			failed++
		}
	}
	if failed == 0 {
		t.Fatalf("%+v", got.Instructions)
	}
}
