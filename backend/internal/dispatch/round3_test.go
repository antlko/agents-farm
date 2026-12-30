package dispatch_test

import (
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
	"agent-farm/internal/texts"
)

const researchYAML = "name: Research\nsteps:\n  - {id: research, type: agent, name: Research, component: analyst, profile: claude, subagents: [researcher, adviser]}\n"

func component(k *testkit.Kit, r store.AgentRow) {
	k.T.Helper()
	r.Kind = "component"
	if r.StepType != "" && r.Instructions == "" {
		r.Title, r.Description, r.Instructions = "Mine", "d", "Do it."
	}
	_, err := k.St.Q().UpsertAgent(k.Ctx, r, k.Clock.Now())
	k.Must(err)
}

// Every step type with every value of `files`: the assignment, the run row, the
// setup script and its secrets, and the prompt all follow the component.
// Changing the component is the only difference.
func TestFilesOfTheComponentAreEnforcedInTheAssignment(t *testing.T) {
	names := map[string]string{"plan": "planner", "agent": "coder", "reviewer": "reviewer", "check": "tester"}
	for typ, files := range map[string][]string{"plan": {"read", "scratch"}, "agent": {"read", "scratch", "keep"}, "reviewer": {"read", "scratch"}, "check": {"read", "scratch"}} {
		for _, f := range files {
			k := testkit.New(t)
			p, r := k.Project("shop", func(p *store.Project) { p.SetupSecrets = []string{"NPM_TOKEN"} })
			for _, n := range []string{"NPM_TOKEN", "OWN"} {
				k.Must(k.St.Q().UpsertSecret(k.Ctx, p.ID, n, []byte("x"), k.Clock.Now()))
			}
			w := k.Worker("w", 2, nil)
			component(k, store.AgentRow{Name: names[typ], Files: f})
			step := "  - {id: s, type: " + typ + ", profile: claude, secrets: [OWN]"
			if typ == "check" {
				step += ", prompt: Look."
			}
			task := k.Task(p, r, k.Spec("name: T\nsteps:\n"+step+"}\n"), nil)
			a := k.MustClaim(w)
			name := typ + " with files " + f
			writes := f != "read"
			if a.Workspace != f || a.ReadOnly != (!writes && (typ == "agent" || typ == "check")) {
				t.Errorf("%s: workspace %q read_only %v", name, a.Workspace, a.ReadOnly)
			}
			if (a.SetupCommand == "make deps") != writes {
				t.Errorf("%s: setup command %q", name, a.SetupCommand)
			}
			if want := map[bool]string{true: "OWN,NPM_TOKEN", false: "OWN"}[writes]; strings.Join(a.Secrets, ",") != want {
				t.Errorf("%s: secrets %v", name, a.Secrets)
			}
			run, err := k.St.Q().RunByStepAttempt(k.Ctx, k.Step(task.ID, "s").ID, 1)
			k.Must(err)
			if run.Files != f || run.MayAsk == nil {
				t.Errorf("%s: the run has files %q may_ask %v", name, run.Files, run.MayAsk)
			}
			want := map[string]string{"read": texts.KeyFilesRead, "scratch": texts.KeyFilesScratch, "keep": texts.KeyFilesKeep}[f]
			if !strings.Contains(a.Prompt, texts.Default(want)) {
				t.Errorf("%s: the prompt says something else", name)
			}
		}
	}
}

// The rest of a claim: a script check, a pull request and a project function.
func TestWorkspaceOfStepsWithoutAComponent(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	component(k, store.AgentRow{Name: "tester", Files: "read"}) // a script check has no component
	component(k, store.AgentRow{Name: "coder", Files: "scratch"})
	fn, err := k.Action(p, r, "setup", "Set up project")
	k.Must(err)
	a := k.MustClaim(w)
	run, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, 1)
	if a.TaskID != fn.ID || a.Workspace != "read" || !a.ReadOnly || run.Files != "read" || run.MayAsk == nil || *run.MayAsk {
		t.Errorf("function: %q %v, run %q %v", a.Workspace, a.ReadOnly, run.Files, run.MayAsk)
	}
	k.Task(p, r, k.Spec("name: T\nsteps:\n  - {id: test, type: check, run: make}\n"), nil)
	if a = k.MustClaim(w); a.Workspace != "scratch" || a.ReadOnly || a.SetupCommand == "" {
		t.Errorf("script check: %+v", a)
	}
}

func TestReceivesAtClaimTime(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.Instructions = "THE-RULES" })
	w := k.Worker("w", 2, nil)
	_, err := k.St.Q().InsertFact(k.Ctx, p.ID, "The card limit lives in limits.go.", nil, k.Clock.Now())
	k.Must(err)
	all, none := agents.ReceiveKeys, []string{}
	component(k, store.AgentRow{Name: "nosy", StepType: "agent", Receives: &all})
	component(k, store.AgentRow{Name: "deaf", StepType: "agent", Receives: &none})
	yaml := "name: T\nsteps:\n  - {id: plan, type: plan, name: Plan, profile: claude}\n  - {id: code, type: agent, name: Code, profile: claude}\n  - {id: test, type: check, name: Tests, run: make}\n" +
		"  - {id: nosy, type: agent, name: Nosy, component: nosy, profile: claude}\n  - {id: deaf, type: agent, name: Deaf, component: deaf, profile: claude}\n"
	k.Task(p, r, k.Spec(yaml), func(in *flow.NewTaskInput) { in.Description = "Change the card limit" })
	k.Must(k.Result(w, k.MustClaim(w), rep("# Plan\nTHE-PLAN")))
	code := k.MustClaim(w)
	if !strings.Contains(code.Prompt, "THE-PLAN") || strings.Contains(code.Prompt, "# Reports of earlier steps") {
		t.Error("Code receives the plan, and nobody wrote a report yet")
	}
	req := rep("# Code\nTHE-REPORT")
	req.Patch = &protocol.PatchInfo{SHA256: k.Upload(code, testkit.SamplePatch), Additions: 2}
	k.Must(k.Result(w, code, req))
	k.Pass(w, k.MustClaim(w))
	marks := []string{"THE-RULES", "limits.go", "THE-PLAN", "## Code\n\n# Code\nTHE-REPORT", "Tests: passed", "+y"}
	nosy := k.MustClaim(w)
	k.Pass(w, nosy)
	deaf := k.MustClaim(w)
	for _, m := range marks {
		if !strings.Contains(nosy.Prompt, m) {
			t.Errorf("a component that receives everything lacks %q", m)
		}
		if strings.Contains(deaf.Prompt, m) {
			t.Errorf("a component that receives only the task got %q", m)
		}
	}
	if !strings.Contains(deaf.Prompt, "Change the card limit") {
		t.Error("the task is always there")
	}
}

// With two plans every step gets the one that stands before it, also when it runs
// again after the second one was written.
func TestAStepGetsThePlanBeforeIt(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: T\nsteps:\n  - {id: p1, type: plan, profile: claude}\n  - {id: code, type: agent, profile: claude}\n  - {id: p2, type: plan, profile: claude}\n  - {id: ok, type: approval}\n"+
		"  - {id: fix, type: agent, profile: claude}\n"), nil)
	k.Must(k.Result(w, k.MustClaim(w), rep("# FIRST")))
	k.Pass(w, k.MustClaim(w))
	k.Must(k.Result(w, k.MustClaim(w), rep("# SECOND")))
	k.Must(k.F.SendBack(k.Ctx, task.ID, "again"))
	code := k.MustClaim(w)
	if code.Step.Key != "code" || !strings.Contains(code.Prompt, "# FIRST") || strings.Contains(code.Prompt, "# SECOND") {
		t.Errorf("%s\n%s", code.Step.Key, code.Prompt)
	}
	k.Pass(w, code)
	k.Must(k.Result(w, k.MustClaim(w), rep("# THIRD")))
	k.Approve(task.ID)
	if fix := k.MustClaim(w); !strings.Contains(fix.Prompt, "# THIRD") || strings.Contains(fix.Prompt, "# FIRST") {
		t.Errorf("%s", fix.Prompt)
	}
}

func TestAReviewerOfATextIsToldThereAreNoChanges(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	k.Task(p, r, k.Spec(strings.Replace(researchYAML, "profile: claude,", "profile: claude, asks: once,", 1)+"  - {id: review, type: reviewer, profile: claude}\n"), nil)
	a := k.MustClaim(w)
	if !strings.Contains(a.Prompt, "Your report is the result of this task.") || !strings.Contains(a.Prompt, "You can ask once") {
		t.Errorf("Research ends with a text and may ask when its step says so:\n%s", a.Prompt)
	}
	k.Pass(w, a)
	if a = k.MustClaim(w); !strings.Contains(a.Prompt, "There are no file changes. Review the report.") || !strings.Contains(a.Prompt, "# The author's report") {
		t.Errorf("%s", a.Prompt)
	}
}

// ---- old workers ----

func TestMinRevisionOfEveryKindOfStep(t *testing.T) {
	at := func(rev int) dispatch.WorkerView {
		one := 4
		v := dispatch.WorkerView{W: store.Worker{ID: 1, Name: "w", Slots: &one}, Live: true, ProfileUsed: map[string]int{}}
		v.Info.Revision, v.Info.HelloAt = rev, testkit.New(t).Clock.Now()
		v.Info.Profiles = []protocol.Profile{{Name: "claude", Harness: "claude", Status: "ready"}}
		return v
	}
	views := map[int]dispatch.WorkerView{2: at(2), 3: at(3), 4: at(4)}
	for _, c := range []struct {
		action string
		step   pipeline.Step
		files  string
		need   int
	}{
		{"", pipeline.Step{Type: "plan"}, "read", 2}, {"", pipeline.Step{Type: "plan"}, "scratch", 4},
		{"", pipeline.Step{Type: "agent"}, "keep", 2}, {"", pipeline.Step{Type: "agent"}, "read", 4}, {"", pipeline.Step{Type: "agent"}, "scratch", 4},
		{"", pipeline.Step{Type: "reviewer"}, "read", 2}, {"", pipeline.Step{Type: "reviewer"}, "scratch", 4},
		{"", pipeline.Step{Type: "check", Run: "make"}, "scratch", 2}, {"", pipeline.Step{Type: "check", Prompt: "Look."}, "scratch", 3},
		{"", pipeline.Step{Type: "check", Prompt: "Look."}, "read", 4}, {"", pipeline.Step{Type: "pull_request"}, "", 2},
		{"setup", pipeline.Step{Type: "agent"}, "read", 3}, {"", pipeline.Step{Type: "agent"}, "", 2},
	} {
		for rev, v := range views {
			got := dispatch.Eligibility(v, dispatch.Candidate{Spec: c.step, Files: c.files, Task: store.Task{Action: c.action}, Step: store.Step{Slots: 1},
				Project: store.Project{AllWorkers: true, MaxTasks: 1}}, false, v.Info.HelloAt)
			if want := map[bool]string{true: dto.EligOK, false: dto.EligUpdateRequired}[rev >= c.need]; got != want {
				t.Errorf("%s%+v files %q on revision %d: %s, want %s", c.action, c.step, c.files, rev, got, want)
			}
		}
	}
}

// filesRevision is the first revision that knows the file rights of a step.
const filesRevision = 4

// Research waits at the head of the queue for an updated worker; the steps behind
// it go on.
func TestResearchDoesNotHoldUpTheStepsBehindIt(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	research := k.Task(p, r, k.Spec(researchYAML), nil)
	code := k.Task(p, r, k.DefaultSpec(), nil)
	// research (a read-only plan) needs revision 4; revisions 2 and 3 are too old for it
	for rev := protocol.MinRevision; rev < filesRevision; rev++ {
		w := k.Worker(map[int]string{2: "two", 3: "three"}[rev], 2, func(i *store.WorkerInfo) { i.Revision = rev })
		if rev == protocol.MinRevision {
			a := k.MustClaim(w)
			if a.TaskID != code.ID {
				t.Fatalf("revision %d got task %d", rev, a.TaskID)
			}
			continue
		}
		if resp := k.Claim(w); resp.Assignment != nil || resp.ReservedFor != nil {
			t.Fatalf("revision %d: %+v", rev, resp)
		}
	}
	if s := k.Step(research.ID, "research"); s.ReservedWorkerID != nil {
		t.Error("nobody saves room for it")
	}
	if a := k.MustClaim(k.Worker("new", 2, nil)); a.TaskID != research.ID || a.Workspace != "read" {
		t.Fatalf("%+v", a)
	}
}

// ---- helpers ----

func TestHelperFilesForClaudeAndCodex(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	codexOnly := func(i *store.WorkerInfo) {
		i.Profiles = []protocol.Profile{{Name: "claude", Harness: "codex", Status: "ready", MaxConcurrent: 4}}
	}
	yaml := "name: T\nsteps:\n  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}\n"
	claim := func(name string, mutate func(*store.WorkerInfo)) protocol.Assignment {
		k.Task(p, r, k.Spec(yaml), nil)
		w := k.Worker(name, 2, mutate)
		a := k.MustClaim(w)
		k.Pass(w, a)
		return a
	}
	list := agents.Resolve(nil, nil)
	researcher, _ := agents.Find(list, "researcher")
	adviser, _ := agents.Find(list, "adviser")

	a := claim("claude", nil)
	_, want := agents.ClaudeFile([]agents.Agent{researcher, adviser})
	if len(a.HelperFiles) != 1 || a.HelperFiles[0] != (protocol.HelperFile{Name: "agents.json", Body: want}) || len(a.Subagents) != 2 {
		t.Errorf("Claude gets the file, and the list for an older worker: %+v", a.HelperFiles)
	}
	if !strings.Contains(a.Prompt, "- researcher: ") {
		t.Error("the prompt names them")
	}

	none := func(a protocol.Assignment, why string) {
		t.Helper()
		if len(a.HelperFiles) != 0 || a.HelperFiles == nil || len(a.Subagents) != 0 || strings.Contains(a.Prompt, "- researcher: ") {
			t.Errorf("%s: %+v", why, a.HelperFiles)
		}
	}
	none(claim("codex", codexOnly), "Codex gets none while CodexHelpers is false")
	k.D.CodexHelpers = true
	a = claim("codex-new", codexOnly)
	name, body := agents.CodexFile(researcher)
	if len(a.HelperFiles) != 2 || a.HelperFiles[0] != (protocol.HelperFile{Name: name, Body: body}) || a.HelperFiles[1].Name != "adviser.toml" || !strings.Contains(a.Prompt, "- researcher: ") {
		t.Errorf("switched on: %+v", a.HelperFiles)
	}
	none(claim("codex-old", func(i *store.WorkerInfo) { codexOnly(i); i.Revision = 3 }), "an older worker never gets any")
}

func TestAHelperThatIsSwitchedOffIsLeftOutAndNamed(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	k.Must(k.St.Q().SetAgentOff(k.Ctx, p.ID, "researcher", true))
	task := k.Task(p, r, k.Spec(researchYAML), nil)
	k.Must(k.St.Q().SetAgentOff(k.Ctx, p.ID, "analyst", true)) // a running task keeps its component
	a := k.MustClaim(k.Worker("w", 2, nil))
	if strings.Contains(a.HelperFiles[0].Body, "researcher") || !strings.Contains(a.HelperFiles[0].Body, "adviser") || strings.Contains(a.Prompt, "- researcher:") {
		t.Errorf("%s", a.HelperFiles[0].Body)
	}
	evs, _ := k.St.Q().EventsOfTask(k.Ctx, task.ID)
	if !slices.ContainsFunc(evs, func(e store.TaskEvent) bool {
		return e.Text == "Researcher is switched off in this project; Research ran without it."
	}) {
		t.Errorf("%+v", evs)
	}
}

func TestTooManyHelpersAreLeftOutFromTheEnd(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	for i := range 12 { // JSON writes this character with six bytes: 96 KB each
		_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{ProjectID: &p.ID, Name: "helper-" + string(rune('a'+i)), Description: "d", Instructions: strings.Repeat("\x01", 16<<10)}, k.Clock.Now())
		k.Must(err)
	}
	k.Task(p, r, k.Spec("name: T\nsteps:\n  - {id: code, type: agent, profile: claude, subagents: [adviser]}\n"), nil)
	a := k.MustClaim(k.Worker("w", 2, nil))
	if n := len(a.HelperFiles[0].Body); n > protocol.MaxHelperFilesBytes || len(a.Subagents) != 11 || strings.Contains(a.Prompt, "- helper-k:") || !strings.Contains(a.Prompt, "- helper-j:") {
		t.Errorf("%d bytes, %d helpers", n, len(a.Subagents))
	}
}

// ---- shared texts ----

func TestChangedTextsAreUsedAtClaimTime(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	for key, body := range map[string]string{"start": "START-MARK", "finish": "Just stop.", "function-analyse": "ANALYSE-MARK"} {
		k.Must(k.St.Q().PutSharedText(k.Ctx, key, body, k.Clock.Now()))
	}
	k.Task(p, r, k.DefaultSpec(), nil)
	a := k.MustClaim(w)
	if !strings.Contains(a.Prompt, "START-MARK") || strings.Contains(a.Prompt, "Just stop.") || !strings.Contains(a.Prompt, "/farm/out/report.md") {
		t.Errorf("the user's text, and the built-in one where the user's cannot work:\n%s", a.Prompt)
	}
	_, err := k.Action(p, r, "analyse", "Analyse project")
	k.Must(err)
	if a = k.MustClaim(w); !strings.Contains(a.Prompt, "ANALYSE-MARK") || strings.Contains(a.Prompt, "Study this project.") {
		t.Errorf("%s", a.Prompt)
	}
}

// After "component_missing" the user adds the component again and retries.
func TestRetryAfterTheComponentIsBack(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	mine := store.AgentRow{Name: "coder-2", StepType: "agent"}
	component(k, mine)
	task := k.Task(p, r, k.Spec("name: M\nsteps:\n  - {id: code, type: agent, component: coder-2, profile: claude}\n"), nil)
	component(k, store.AgentRow{Name: "coder-2", StepType: "reviewer"}) // it works as something else now
	if resp := k.Claim(w); resp.Assignment != nil || k.Reload(task.ID).Status != "failed" {
		t.Fatalf("%+v", resp)
	}
	if err := k.F.Retry(k.Ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	component(k, mine)
	if a := k.MustClaim(w); a.TaskID != task.ID || a.Attempt != 2 {
		t.Errorf("%+v", a)
	}
}

// A step on a local profile (a model on a URL) gets no model and no helpers: the worker
// uses the model of the profile. The effort is the step's own.
func TestLocalProfileGetsNoModelOrHelpers(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	yaml := "name: T\nsteps:\n  - {id: code, type: agent, profile: local, model: claude-opus-5-6, effort: high, subagents: [researcher]}\n"
	k.Task(p, r, k.Spec(yaml), nil)
	w := k.Worker("llm", 2, func(i *store.WorkerInfo) {
		i.Profiles = []protocol.Profile{{Name: "local", Harness: "opencode", Model: "qwen3", Status: "ready", MaxConcurrent: 1, Local: true}}
	})
	a := k.MustClaim(w)
	if a.Model != "" || a.Effort != "high" || len(a.HelperFiles) != 0 || len(a.Subagents) != 0 || strings.Contains(a.Prompt, "- researcher: ") {
		t.Errorf("model %q effort %q helpers %v subagents %v", a.Model, a.Effort, a.HelperFiles, a.Subagents)
	}
	if a.Profile != "local" || a.Prompt == "" {
		t.Errorf("the step still runs with its prompt: %+v", a.Profile)
	}
}

func TestTheEffortOfALocalProfileStepNeedsRevision11(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	local := func(rev int) func(i *store.WorkerInfo) {
		return func(i *store.WorkerInfo) {
			i.Revision = rev
			i.Profiles = []protocol.Profile{
				{Name: "claude", Harness: "claude", Status: "ready"},
				{Name: "local", Harness: "opencode", Model: "qwen3", Status: "ready", Local: true}}
		}
	}
	old := k.Worker("old", 2, local(protocol.RevisionLocalEffort-1))
	k.Task(p, r, k.Spec("name: T\nsteps:\n  - {id: code, type: agent, profile: local, effort: low}\n"), nil)
	// an older worker would run the step without the effort: it gets nothing
	if resp := k.Claim(old); resp.Assignment != nil {
		t.Fatalf("%+v", resp.Assignment)
	}
	cur := k.Worker("cur", 2, local(protocol.Revision))
	if a := k.MustClaim(cur); a.Effort != "low" || a.Model != "" || a.Local != nil {
		t.Fatalf("effort %q model %q local %+v", a.Effort, a.Model, a.Local)
	}
	// without an effort of the step nothing is sent: the component's is for Claude and Codex.
	// Such a step, and an effort on Claude, still run on the older worker
	k.Task(p, r, k.Spec("name: T\nsteps:\n  - {id: code, type: agent, profile: local}\n"), nil)
	if a := k.MustClaim(old); a.Profile != "local" || a.Effort != "" {
		t.Fatalf("profile %q effort %q", a.Profile, a.Effort)
	}
	k.Task(p, r, k.Spec("name: T\nsteps:\n  - {id: code, type: agent, profile: claude, effort: low}\n"), nil)
	if a := k.MustClaim(old); a.Profile != "claude" || a.Effort != "low" {
		t.Fatalf("profile %q effort %q", a.Profile, a.Effort)
	}
}
