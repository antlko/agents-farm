package api_test

import (
	"reflect"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

// Model machines per pipeline step: the model list, the hold, the queue and Release.

func (e *env) putModels(n *llmClient, models ...string) resp {
	if models == nil {
		models = []string{}
	}
	return e.browser("PUT", "/api/llm-nodes/"+itoa(n.id)+"/models", dto.LLMModelsInput{Models: models})
}

func TestMachineModelListStatesAndValidation(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	if got := pc.node(); got.Models == nil || len(got.Models) != 0 || got.HeldBy != nil || got.Waiting == nil || len(got.Waiting) != 0 {
		t.Fatalf("a new machine has an empty list, not null: %+v", got)
	}
	pc.mustReport(goodReport())
	var got dto.LLMNode
	e.mustStatus(e.putModels(pc, "m2", "m1", "typed-by-hand"), 200).JSON(&got)
	none := []string{} // this report lists no levels: an empty list, never null
	// one list: what is loaded, then what is installed, then the names added by hand
	if len(got.Models) != 3 || got.Models[0].Model != "m1" || got.Models[0].State != dto.LLMModelLoaded || !got.Models[0].Saved || got.Models[0].DiskGB == nil ||
		got.Models[1].Model != "m2" || got.Models[1].State != dto.LLMModelInstalled || !got.Models[1].Saved ||
		got.Models[2].Model != "typed-by-hand" || got.Models[2].State != dto.LLMModelMissing || !got.Models[2].Saved || got.Models[2].Efforts == nil {
		t.Fatalf("%+v", got.Models)
	}
	_ = none
	// with nothing saved the machine's own models are listed all the same
	e.mustStatus(e.putModels(pc), 200).JSON(&got)
	if len(got.Models) != 2 || got.Models[0].Model != "m1" || got.Models[1].Model != "m2" || got.Models[1].Saved {
		t.Fatalf("no setup needed: %+v", got.Models)
	}
	e.mustStatus(e.putModels(pc, "m2", "m1", "typed-by-hand"), 200)
	// an OpenAI-compatible server cannot say what is installed
	rep := goodReport()
	rep.HostKind, rep.Installed = protocol.HostOpenAI, []protocol.LLMInstalled{}
	pc.mustReport(rep)
	if st := pc.node().Models[len(pc.node().Models)-1].State; st != dto.LLMModelUnchecked {
		t.Errorf("openai: %s", st)
	}
	// invalid input: 400 with fields.models, and the list stays
	many := make([]string, dto.MaxLLMModels+1)
	for i := range many {
		many[i] = "m" + itoa(int64(i))
	}
	for _, bad := range [][]string{{"has space"}, {"-start"}, {"a", "a"}, {""}, many, {strings.Repeat("x", 129)}} {
		r := e.putModels(pc, bad...)
		var b dto.ErrorBody
		e.mustStatus(r, 400).JSON(&b)
		if b.Error != dto.ErrInvalid || b.Fields["models"] == "" {
			t.Errorf("%q: %+v", bad, b)
		}
	}
	if len(pc.node().Models) != 3 {
		t.Error("a refused list changes nothing")
	}
	e.mustStatus(e.putModels(pc), 200)
	e.mustStatus(e.browser("PUT", "/api/llm-nodes/9999/models", dto.LLMModelsInput{Models: []string{}}), 404)
}

func TestMachineHeldByWaitingReleaseAndManualLoad(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "payments", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://github.com/acme/payments", Token: "ghp_testtoken"}}}), 201).JSON(&proj)
	pc := e.newLLM("pc")
	pc.mustReport(goodReport())
	e.mustStatus(e.putModels(pc, "m1", "m2"), 200)
	w := e.newWorker("mac")
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Local\nsteps:\n  - {id: research, type: plan, machine: pc, model: m1}\n"}), 201)
	newTask := func(title string) dto.TaskDetail {
		var task dto.TaskDetail
		e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
			Description: title, PipelineName: "Local"}), 201).JSON(&task)
		return task
	}
	// a name the machine does not list is refused at task start
	var bad dto.ErrorBody
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Bad\nsteps:\n  - {id: research, type: plan, machine: pc, model: nope}\n"}), 201)
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
		Description: "x", PipelineName: "Bad"}), 400).JSON(&bad)
	if bad.Fields["steps.research.model"] == "" {
		t.Errorf("%+v", bad)
	}

	first, second := newTask("First"), newTask("Second")
	c := w.claim()
	if c.Assignment == nil || c.Assignment.TaskID != first.ID {
		t.Fatalf("%+v", c)
	}
	a := c.Assignment
	if a.Local == nil || a.Local.Endpoint != "http://192.168.1.20:8792" || a.Local.Model != "m1" || a.Local.Context != 32768 || a.Local.Harness != "opencode" {
		t.Fatalf("local %+v", a.Local)
	}
	node := pc.node()
	if node.HeldBy == nil || node.HeldBy.TaskID != first.ID || node.HeldBy.Title != "First" {
		t.Fatalf("held_by %+v", node.HeldBy)
	}
	if len(node.Waiting) != 1 || node.Waiting[0].TaskID != second.ID || node.Waiting[0].Title != "Second" {
		t.Fatalf("waiting %+v", node.Waiting)
	}
	var detail dto.TaskDetail
	e.mustStatus(e.browser("GET", "/api/tasks/"+itoa(second.ID), nil), 200).JSON(&detail)
	if detail.QueueReason == nil || *detail.QueueReason != "pc is in use by task #"+itoa(first.ID) {
		t.Fatalf("queue reason %v", detail.QueueReason)
	}
	// load and unload are refused while a task holds it
	var b dto.ErrorBody
	e.mustStatus(pc.load("m2"), 409).JSON(&b)
	if b.Error != dto.ErrLLMInUse || b.Message != "pc is in use by task #"+itoa(first.ID)+". Release it first." {
		t.Fatalf("%+v", b)
	}
	e.mustStatus(e.browser("POST", "/api/llm-nodes/"+itoa(pc.id)+"/unload", dto.LLMUnloadRequest{Model: "m1"}), 409)
	// the button
	var freed dto.LLMNode
	e.mustStatus(e.browser("POST", "/api/llm-nodes/"+itoa(pc.id)+"/release", nil), 200).JSON(&freed)
	if freed.HeldBy != nil {
		t.Fatalf("%+v", freed.HeldBy)
	}
	e.mustStatus(e.browser("POST", "/api/llm-nodes/"+itoa(pc.id)+"/release", nil), 200) // free already: not an error
	e.mustStatus(pc.load("m2"), 202)
	e.mustStatus(e.browser("POST", "/api/llm-nodes/9999/release", nil), 404)
}

func (e *env) putContext(n *llmClient, model string, c *int) resp {
	return e.browser("PUT", "/api/llm-nodes/"+itoa(n.id)+"/model-context", dto.LLMModelContextInput{Model: model, Context: c})
}

// The context length: saved per model of the machine's list, offered only where the
// machine's program says it can apply one, validated, and dropped with its model.
func TestMachineModelContext(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	rep := goodReport()
	pc.mustReport(rep)
	// the report of a farm-llm older than the context fields has neither can_context nor asked_context
	old := map[string]any{"host": "ok", "host_kind": "strata", "vram_used_gb": nil, "vram_total_gb": nil, "ram_used_gb": nil, "ram_total_gb": nil,
		"loaded":    []map[string]any{{"model": "m1", "api_model_id": "m1", "label": "", "status": "ready", "context": 4096}},
		"installed": []map[string]any{{"model": "m1", "name": "M1", "ready": true, "disk_gb": nil}},
		"share":     map[string]any{"url": "http://192.168.1.20:8792", "state": "on"}, "command": nil}
	e.mustStatus(pc.raw("POST", protocol.PathLLMReport, old, nil), 200)
	if pc.node().Can.Context {
		t.Fatal("an old report says nothing of context")
	}
	pc.mustReport(rep)
	e.mustStatus(e.putModels(pc, "m1", "m2"), 200)
	if got := pc.node(); got.Can.Context || got.Models[0].Context != nil {
		t.Fatalf("an older farm-llm is not offered the choice: %+v %+v", got.Can, got.Models)
	}
	rep.CanContext = true
	pc.mustReport(rep) // a report of a newer farm-llm is accepted, and says so
	if !pc.node().Can.Context {
		t.Fatal("can.context follows the report")
	}
	var got dto.LLMNode
	e.mustStatus(e.putContext(pc, "m1", ptr(32768)), 200).JSON(&got)
	if got.Models[0].Context == nil || *got.Models[0].Context != 32768 || got.Models[1].Context != nil {
		t.Fatalf("%+v", got.Models)
	}
	for _, bad := range []int{0, 1023, 1048577, -5} {
		var b dto.ErrorBody
		e.mustStatus(e.putContext(pc, "m1", ptr(bad)), 400).JSON(&b)
		if b.Error != dto.ErrInvalid || b.Fields["context"] == "" {
			t.Errorf("%d: %+v", bad, b)
		}
	}
	var b dto.ErrorBody
	e.mustStatus(e.putContext(pc, "not-in-list", ptr(8192)), 400).JSON(&b)
	if b.Fields["model"] == "" {
		t.Errorf("%+v", b)
	}
	e.mustStatus(e.browser("PUT", "/api/llm-nodes/9999/model-context", dto.LLMModelContextInput{Model: "m1"}), 404)
	if g := pc.node(); g.Models[0].Context == nil || *g.Models[0].Context != 32768 {
		t.Error("a refused value changes nothing")
	}
	// the server's choice again
	e.mustStatus(e.putContext(pc, "m1", nil), 200).JSON(&got)
	if got.Models[0].Context != nil {
		t.Errorf("%+v", got.Models)
	}
	// a name added by hand that leaves the list takes its context along; a model the machine itself
	// lists keeps its context whatever is added or removed
	e.mustStatus(e.putModels(pc, "typed"), 200)
	e.mustStatus(e.putContext(pc, "typed", ptr(8192)), 200)
	e.mustStatus(e.putContext(pc, "m2", ptr(16384)), 200)
	e.mustStatus(e.putModels(pc), 200)
	e.mustStatus(e.putModels(pc, "typed"), 200).JSON(&got)
	for _, m := range got.Models {
		if m.Model == "typed" && m.Context != nil {
			t.Errorf("typed came back with its old context: %+v", got.Models)
		}
		if m.Model == "m2" && (m.Context == nil || *m.Context != 16384) {
			t.Errorf("the machine's own model lost its context: %+v", got.Models)
		}
	}
}

func TestManualLoadWithAContext(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	rep := goodReport()
	pc.mustReport(rep)
	load := func(c int) resp {
		return e.browser("POST", "/api/llm-nodes/"+itoa(pc.id)+"/load", dto.LLMLoadRequest{Model: "m2", Context: c})
	}
	var b dto.ErrorBody
	e.mustStatus(load(8192), 400).JSON(&b)
	if b.Error != dto.ErrInvalid || b.Fields["context"] == "" {
		t.Fatalf("a machine that cannot apply a context refuses one: %+v", b)
	}
	rep.CanContext = true
	pc.mustReport(rep)
	e.mustStatus(load(100), 400)
	e.mustStatus(load(-1), 400)
	e.mustStatus(load(65536), 202)
	cmd := pc.mustReport(rep)
	if cmd == nil || cmd.Kind != protocol.LLMCommandLoad || cmd.Model != "m2" || cmd.Context != 65536 {
		t.Fatalf("the context is given to the machine: %+v", cmd)
	}
	// nothing saved by a manual load
	e.mustStatus(e.putModels(pc, "m2"), 200)
	if g := pc.node(); g.Models[0].Context != nil {
		t.Errorf("%+v", g.Models)
	}
}

func TestMachineModelEfforts(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	rep := goodReport()
	rep.Loaded[0].Efforts = []string{"low", "high"}
	rep.Installed[0].Efforts = []string{"medium"} // the loaded entry is asked first
	rep.Installed[1].Efforts = []string{"low", "medium", "high"}
	rep.Installed[2].Efforts = []string{}
	pc.mustReport(rep)
	var got dto.LLMNode
	e.mustStatus(e.putModels(pc, "m1", "m2", "m3", "unknown"), 200).JSON(&got)
	for i, want := range [][]string{{"low", "high"}, {"low", "medium", "high"}, {}, {}} {
		if got.Models[i].Efforts == nil || !reflect.DeepEqual(got.Models[i].Efforts, want) {
			t.Errorf("%s: %#v, want %#v", got.Models[i].Model, got.Models[i].Efforts, want)
		}
	}
	// a level the card does not know is refused, and so is a repeat
	for name, levels := range map[string][]string{"unknown level": {"extreme"}, "repeated": {"low", "low"}, "case": {"High"}} {
		r := goodReport()
		r.Installed[0].Efforts = levels
		if c := errCode(e.mustStatus(pc.report(r), 400)); c != dto.ErrInvalid {
			t.Errorf("%s: %q", name, c)
		}
		r = goodReport()
		r.Loaded[0].Efforts = levels
		e.mustStatus(pc.report(r), 400)
	}
	// the report of a farm-llm older than the field says nothing: no levels, no error
	old := map[string]any{"host": "ok", "host_kind": "strata", "vram_used_gb": nil, "vram_total_gb": nil, "ram_used_gb": nil, "ram_total_gb": nil,
		"loaded":    []map[string]any{{"model": "m1", "api_model_id": "m1", "label": "", "status": "ready", "context": 4096}},
		"installed": []map[string]any{{"model": "m1", "name": "M1", "ready": true, "disk_gb": nil}},
		"share":     map[string]any{"url": "http://192.168.1.20:8792", "state": "on"}, "command": nil}
	e.mustStatus(pc.raw("POST", protocol.PathLLMReport, old, nil), 200)
	if g := pc.node(); g.Models[0].Efforts == nil || len(g.Models[0].Efforts) != 0 {
		t.Errorf("an older farm-llm: %#v", g.Models[0].Efforts)
	}
}

// A step may use any model the machine says it has (loaded or installed and ready),
// with nothing added on its page; a name it does not have is refused at task start.
func TestStepModelNeedsNoSetupOnTheMachine(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "payments", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://github.com/acme/payments", Token: "ghp_testtoken"}}}), 201).JSON(&proj)
	pc := e.newLLM("pc")
	pc.mustReport(goodReport())
	e.newWorker("mac")
	for _, c := range []struct {
		model  string
		status int
	}{{"m1", 201}, {"m2", 201}, {"m3", 400}, {"nope", 400}} {
		e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: P" + c.model + "\nsteps:\n  - {id: research, type: plan, machine: pc, model: " + c.model + "}\n"}), 201)
		e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
			Description: "x", PipelineName: "P" + c.model}), c.status)
	}
}

// A model server that is closed makes farm-llm report empty lists: the saved contexts of the machine's own
// models (never in the added names) must survive a change of the added names meanwhile.
func TestContextsSurviveAnEmptyReportOfAClosedServer(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	pc := e.newLLM("pc")
	pc.mustReport(goodReport())
	e.mustStatus(e.putContext(pc, "m2", ptr(16384)), 200)
	closed := protocol.LLMReportRequest{Host: protocol.HostNotRunning, HostKind: protocol.HostStrata, Loaded: []protocol.LLMLoaded{}, Installed: []protocol.LLMInstalled{}, Share: protocol.LLMShare{State: protocol.ShareOff}}
	pc.mustReport(closed)
	e.mustStatus(e.putModels(pc, "typed"), 200)
	e.mustStatus(e.putModels(pc), 200)
	pc.mustReport(goodReport())
	for _, m := range pc.node().Models {
		if m.Model == "m2" && (m.Context == nil || *m.Context != 16384) {
			t.Fatalf("the context of m2 was wiped while the server was closed: %+v", pc.node().Models)
		}
	}
}
