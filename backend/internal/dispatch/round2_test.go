package dispatch_test

import (
	"strings"
	"testing"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func strp(s string) *string { return &s }

// view finds the worker's view.
func view(t *testing.T, k *testkit.Kit, w store.Worker) dispatch.WorkerView {
	t.Helper()
	views, err := dispatch.Views(k.Ctx, k.St.Q(), k.Clock.Now(), k.Set.Lease)
	k.Must(err)
	for _, x := range views {
		if x.W.ID == w.ID {
			return x
		}
	}
	t.Fatal("no such worker")
	return dispatch.WorkerView{}
}

// eligFor evaluates Eligibility of the step with the key for the worker, with
// the candidate and view it used.
func eligFor(t *testing.T, k *testkit.Kit, w store.Worker, task store.Task, key string) (string, dispatch.Candidate, dispatch.WorkerView) {
	t.Helper()
	task = k.Reload(task.ID)
	proj, _ := k.St.Q().ProjectByID(k.Ctx, task.ProjectID)
	repo, _ := k.St.Q().RepositoryByID(k.Ctx, task.RepositoryID)
	spec, _ := flow.SpecOf(task)
	allowed, _ := k.St.Q().ProjectWorkerIDs(k.Ctx, proj.ID)
	c := dispatch.Candidate{Step: k.Step(task.ID, key), Task: task, Spec: spec.Steps[spec.Index(key)], Project: proj, Allowed: allowed, RepoURL: repo.URL}
	v := view(t, k, w)
	return dispatch.Eligibility(v, c, false, k.Clock.Now()), c, v
}

const allKindsYAML = `name: All
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, run: make test}
  - id: look
    type: check
    name: Look at the site
    profile: claude
    prompt: Open the page.
  - {id: review, type: reviewer, profile: claude}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

func TestRevisionTwoWorkerKeepsWhatItCanRunAndNeverGetsTheRest(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	old := k.Worker("old", 2, func(i *store.WorkerInfo) { i.Revision = protocol.MinRevision })
	fresh := k.Worker("fresh", 2, nil)
	task := k.Task(p, r, k.Spec(allKindsYAML), nil)

	a := k.MustClaim(old)
	if a.Step.Type != "agent" {
		t.Fatalf("a revision 2 worker is not 'update required': %+v", a.Step)
	}
	k.Pass(old, a)
	a = k.MustClaim(old)
	if a.Step.Key != "test" || a.Run == "" {
		t.Fatalf("a script check still goes to it: %+v", a.Step)
	}
	k.Pass(old, a)

	// the test with a prompt would run as its script alone and report success
	code, c, v := eligFor(t, k, old, task, "look")
	if code != dto.EligUpdateRequired {
		t.Fatalf("code %s", code)
	}
	if got := dispatch.Explain(v, c, code); got != "old must be updated to run this step. The command is on the worker's page." {
		t.Fatalf("text %q", got)
	}
	if r := k.Claim(old); r.Assignment != nil {
		t.Fatalf("a revision 2 worker was given a test with a prompt: %+v", r.Assignment.Step)
	}
	if code, _, _ := eligFor(t, k, fresh, task, "look"); code != dto.EligOK {
		t.Fatalf("a new worker takes it: %s", code)
	}
	look := k.MustClaim(fresh)
	if look.Step.Key != "look" || !strings.Contains(look.Prompt, "# What to test") {
		t.Fatalf("%+v", look.Step)
	}
	k.Pass(fresh, look)
	for _, want := range []string{"reviewer", "approval"} {
		if want == "approval" {
			k.Approve(task.ID)
			break
		}
		a = k.MustClaim(old)
		if a.Step.Type != want {
			t.Fatalf("%s: %+v", want, a.Step)
		}
		k.Pass(old, a)
	}
	if a := k.MustClaim(old); a.Step.Type != "pull_request" {
		t.Fatalf("the pull request goes to the old worker too: %+v", a.Step)
	}

	// a project function: the old worker would mount the workspace writable and drop the suggestions
	fn, err := k.Action(p, r, "setup", "Set up project")
	k.Must(err)
	code, c, v = eligFor(t, k, old, fn, "study")
	if code != dto.EligUpdateRequired || !strings.Contains(dispatch.Explain(v, c, code), "must be updated to run this step") {
		t.Fatalf("function for an old worker: %s", code)
	}
	if code, _, _ := eligFor(t, k, fresh, fn, "study"); code != dto.EligOK {
		t.Fatalf("function for a new worker: %s", code)
	}
	// the worker-level rule is unchanged: revision below MinRevision gets nothing
	ancient := k.Worker("ancient", 2, func(i *store.WorkerInfo) { i.Revision = 1 })
	if code, c, v := eligFor(t, k, ancient, fn, "study"); code != dto.EligUpdateRequired || dispatch.Explain(v, c, code) != dispatch.UpdateRequiredText {
		t.Fatalf("ancient: %s", code)
	}
}

func TestBrowserNeedIsACapabilityWithItsOwnText(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	plain := k.Worker("plain", 2, nil)
	withBrowser := k.Worker("with-browser", 2, func(i *store.WorkerInfo) { i.Capabilities = append(i.Capabilities, protocol.CapBrowser) })
	task := k.Task(p, r, k.Spec("name: B\nsteps:\n  - {id: code, type: agent, profile: claude, needs: [browser]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	code, c, v := eligFor(t, k, plain, task, "code")
	if code != dto.EligMissingCapability || dispatch.Explain(v, c, code) != "plain has no browser. Run on it: farm-node setup --browser" {
		t.Fatalf("%s %q", code, dispatch.Explain(v, c, code))
	}
	if k.Claim(plain).Assignment != nil {
		t.Fatal("a worker without a browser must not get the step")
	}
	a := k.MustClaim(withBrowser)
	if len(a.Needs) != 1 || a.Needs[0] != protocol.CapBrowser {
		t.Fatalf("needs %v", a.Needs)
	}
	// every assignment carries needs as a list, never null
	k2 := testkit.New(t)
	p2, r2 := k2.Project("shop", nil)
	k2.Task(p2, r2, k2.DefaultSpec(), nil)
	if a := k2.MustClaim(k2.Worker("w", 1, nil)); a.Needs == nil || a.Proposals != protocol.ProposalsFacts || a.ReadOnly {
		t.Fatalf("%+v", a)
	}
}

func TestStepSecretsOfAProjectFunctionAreEmptyNotNil(t *testing.T) {
	proj := store.Project{SetupSecrets: []string{"NPM_TOKEN"}}
	sp := pipeline.Step{Type: pipeline.TypeAgent, Secrets: []string{"OWN"}}
	if got := dispatch.StepSecrets(store.Task{}, proj, sp, "keep"); strings.Join(got, ",") != "OWN,NPM_TOKEN" {
		t.Fatalf("%v", got)
	}
	got := dispatch.StepSecrets(store.Task{Action: "setup"}, proj, sp, "keep")
	if got == nil || len(got) != 0 {
		t.Fatalf("a function gets no secrets, and the slice is not nil: %#v", got)
	}
}

func TestFunctionAssignmentEndToEnd(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", func(p *store.Project) { p.Instructions = "Use tabs."; p.SetupScript = "npm ci" })
	pid := p.ID
	_, err := k.St.Q().UpsertSkill(k.Ctx, p.ID, "go-style", "How Go is written", "body", k.Clock.Now())
	k.Must(err)
	_, err = k.St.Q().UpsertProjectFile(k.Ctx, p.ID, "AGENTS.md", "# Rules", nil, k.Clock.Now())
	k.Must(err)
	_, err = k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{ProjectID: &pid, Name: "reviewer-db", Title: "R", Tools: []string{"Read"}, Instructions: "x"}, k.Clock.Now())
	k.Must(err)
	w := k.Worker("w", 2, nil)
	_, err = k.Action(p, r, "setup", "Set up project")
	k.Must(err)
	a := k.MustClaim(w)
	for _, want := range []string{"Use tabs.", "Prepare this project.", "- Skills: go-style", "- Helpers added to the project: reviewer-db",
		"- Imported repository rules files: AGENTS.md", "- Setup script: yes", "You cannot ask questions in this step."} {
		if !strings.Contains(a.Prompt, want) {
			t.Errorf("prompt misses %q", want)
		}
	}
	if len(a.Skills) != 0 || len(a.Subagents) != 0 || a.SetupCommand != "" || !a.ReadOnly {
		t.Errorf("a function gets no skills, helpers or setup script: %+v", a)
	}
}

// Round 3: the assignment always names a model for Claude and Codex.
func TestComponentModelAndEffortAtClaimTime(t *testing.T) {
	row := func(k *testkit.Kit, r store.AgentRow) {
		r.Kind = "component"
		_, err := k.St.Q().UpsertAgent(k.Ctx, r, k.Clock.Now())
		k.Must(err)
	}
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 4, nil)
	row(k, store.AgentRow{Name: "coder", Model: "claude-opus-5-6", Effort: "high", Instructions: "Be the coder."})
	row(k, store.AgentRow{Name: "reviewer", CodexModel: "gpt-6.1-sol", CodexEffort: "max", Instructions: "Be the reviewer."}) // the other program's model does not matter here
	yaml := `name: M
steps:
  - {id: plan, type: plan, profile: claude, model: opus}
  - {id: code, type: agent, profile: claude}
  - {id: review, type: reviewer, profile: claude}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
	k.Task(p, r, k.Spec(yaml), nil)
	plan := k.MustClaim(w)
	if plan.Model != "opus" || plan.Effort != "high" {
		t.Fatalf("a step's own model wins, with the component's effort: %q %q", plan.Model, plan.Effort)
	}
	k.Must(k.Result(w, plan, rep("# Plan\n## Steps\n1. x\n")))
	code := k.MustClaim(w)
	if code.Model != "claude-opus-5-6" || code.Effort != "high" || !strings.Contains(code.Prompt, "Be the coder.") {
		t.Fatalf("the component's model, effort and text: %q %q", code.Model, code.Effort)
	}
	k.Pass(w, code)
	rv := k.MustClaim(w)
	if rv.Model != "claude-sonnet-5-6" || rv.Effort != "high" || !strings.Contains(rv.Prompt, "Be the reviewer.") {
		t.Fatalf("a field the user did not change comes from the built-in component: %q %q", rv.Model, rv.Effort)
	}
	// a component of the user, named by the step; one with only an effort
	k2 := testkit.New(t)
	p2, r2 := k2.Project("shop", nil)
	w2 := k2.Worker("w", 2, nil)
	row(k2, store.AgentRow{Name: "coder", Effort: "low"})
	row(k2, store.AgentRow{Name: "coder-2", StepType: "agent", Title: "Coder 2.0", Model: "claude-haiku-5-5", Effort: "medium", Instructions: "Write the test first."})
	k2.Task(p2, r2, k2.Spec("name: M\nsteps:\n  - {id: code, type: agent, component: coder-2, profile: claude}\n  - {id: fix, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	a := k2.MustClaim(w2)
	if a.Model != "claude-haiku-5-5" || a.Effort != "medium" || !strings.Contains(a.Prompt, "# How to work\n\nWrite the test first.") || strings.Contains(a.Prompt, "You are the author") {
		t.Fatalf("the step's own component: %q %q\n%s", a.Model, a.Effort, a.Prompt)
	}
	if a.HelperFiles == nil {
		t.Error("protocol slices are never null")
	}
	k2.Pass(w2, a)
	if a := k2.MustClaim(w2); a.Model != "claude-sonnet-5-6" || a.Effort != "low" {
		t.Fatalf("only the effort was changed: %q %q", a.Model, a.Effort)
	}
}

// The table of the specification.
func TestStepModel(t *testing.T) {
	planner, _ := agents.Builtin("planner") // Opus 5.6 high, GPT-6.2 Sol high
	odd := planner
	odd.Effort = "ultra" // no model has it
	for _, c := range []struct {
		comp                 agents.Agent
		harness              string
		model, effort        string
		wantModel, wantLevel string
	}{
		{planner, "claude", "", "", "claude-opus-5-6", "high"},
		{planner, "codex", "", "", "gpt-6.2-sol", "high"},
		{planner, "script", "", "", "", ""}, // a program without models gets nothing
		{planner, "script", "x", "low", "x", "low"},
		{planner, "", "", "", "", ""},
		{planner, "claude", "claude-haiku-5-5", "", "claude-haiku-5-5", "high"},
		{planner, "claude", "claude-haiku-5-5", "low", "claude-haiku-5-5", "low"},
		{planner, "claude", "", "max", "claude-opus-5-6", "max"},
		{planner, "codex", "gpt-6-luna", "", "gpt-6-luna", "high"},
		{odd, "claude", "claude-opus-4-7", "", "claude-opus-4-7", "xhigh"}, // the component's effort does not fit: the model's default
		{odd, "claude", "", "", "claude-opus-5-6", "medium"},
	} {
		m, e := dispatch.StepModel(c.comp, pipeline.Step{Type: "plan", Model: c.model, Effort: c.effort}, c.harness)
		if m != c.wantModel || e != c.wantLevel {
			t.Errorf("%s %q %q: got %q %q, want %q %q", c.harness, c.model, c.effort, m, e, c.wantModel, c.wantLevel)
		}
	}
}

// A component can disappear between the start of a task and the claim.
func TestAMissingComponentFailsTheStep(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: "coder-2", Kind: "component", StepType: "agent", Instructions: "x"}, k.Clock.Now())
	k.Must(err)
	task := k.Task(p, r, k.Spec("name: M\nsteps:\n  - {id: code, type: agent, component: coder-2, profile: claude}\n"), nil)
	_, err = k.St.Q().DeleteFarmAgent(k.Ctx, "coder-2")
	k.Must(err)
	if resp, err := k.D.Claim(k.Ctx, w.ID); err != nil || resp.Assignment != nil {
		t.Fatalf("%+v %v", resp, err)
	}
	got := k.Reload(task.ID)
	if got.Status != "failed" || *got.FailureCode != "component_missing" || *got.FailureMessage != "The component coder-2 no longer exists or works differently now. Add it again or start a new task." {
		t.Fatalf("%s %v %v", got.Status, *got.FailureCode, *got.FailureMessage)
	}
}

// The workers in use today are revision 3. They run tests with a prompt and
// project functions, and must keep them when the farm knows a newer revision.
func TestARevision3WorkerKeepsTestsWithAPromptAndFunctions(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	w := k.Worker("w3", 2, func(i *store.WorkerInfo) { i.Revision = 3 })
	_, err := k.Action(p, r, "setup", "Set up project")
	k.Must(err)
	a := k.MustClaim(w)
	if !a.ReadOnly || a.Proposals != "project" {
		t.Fatalf("function: %+v", a)
	}
	k.Must(k.Result(w, a, rep("# Studied\n## Summary\nX")))
	k.Task(p, r, k.Spec("name: L\nsteps:\n  - {id: look, type: check, profile: claude, prompt: Open the site.}\n  - {id: code, type: agent, profile: claude}\n"), nil)
	if a := k.MustClaim(w); a.Step.Key != "look" || a.Model != "claude-sonnet-5-6" {
		t.Fatalf("test with a prompt: %+v", a)
	}
}

func TestOfferedSkillsAreWrittenForEveryAgentStep(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	q := k.St.Q()
	yes, no := true, false
	save := func(name, body string, offer *bool, path string) {
		_, err := q.SaveSkill(k.Ctx, store.SkillWrite{ProjectID: p.ID, Name: name, Description: "about " + name + "\nsecond line", Body: body, Offer: offer, SourcePath: &path}, k.Clock.Now())
		k.Must(err)
	}
	save("listed", "L", &no, "")
	save("style", "S", &yes, "")
	save("hidden", "H", &no, "")
	save("in-claude", "C", &no, ".claude/skills/in-claude/SKILL.md")
	save("in-agents", "A", &no, ".agents/skills/in-agents/SKILL.md")
	save("huge-a", strings.Repeat("a", 200<<10), &yes, "")
	save("huge-b", strings.Repeat("b", 100<<10), &yes, "")
	w := k.Worker("w", 2, func(i *store.WorkerInfo) {
		i.Profiles = append(i.Profiles, protocol.Profile{Name: "codex", Harness: "codex", Auth: "api_key", Status: "ready", MaxConcurrent: 2})
	})
	spec := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, skills: [listed]}\n  - {id: codex, type: agent, profile: codex}\n  - {id: review, type: reviewer, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	k.Task(p, r, spec, nil)

	a := k.MustClaim(w)
	var names []string
	for _, s := range a.Skills {
		names = append(names, s.Name)
	}
	// the listed one first; then by name; the Claude folder is read by Claude itself; 256 KB in all
	if got := strings.Join(names, ","); got != "listed,huge-a,in-agents,style" {
		t.Fatalf("skills %s", got)
	}
	for _, want := range []string{"Read these files before you start and follow them: /farm/in/skills/listed/SKILL.md", "These skills are available. Read one only if it fits this task:",
		"- /farm/in/skills/style/SKILL.md: about style second line\n", "/farm/in/skills/in-agents/SKILL.md"} {
		if !strings.Contains(a.Prompt, want) {
			t.Errorf("prompt misses %q", want)
		}
	}
	if strings.Contains(a.Prompt, "in-claude") || strings.Contains(a.Prompt, "/hidden/") || strings.Contains(a.Prompt, "huge-b") {
		t.Error("only offered skills are listed")
	}
	k.Pass(w, a)
	cx := k.MustClaim(w)
	names = nil
	for _, s := range cx.Skills {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "huge-a,in-claude,style" {
		t.Fatalf("codex skills %s (Codex reads .agents/skills itself)", got)
	}
	k.Pass(w, cx)
	rv := k.MustClaim(w)
	if len(rv.Skills) == 0 || !strings.Contains(rv.Prompt, "These skills are available") {
		t.Error("a reviewer is offered skills too")
	}
}

func TestHelpersAtClaimTime(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	pid := p.ID
	q := k.St.Q()
	up := func(row store.AgentRow) {
		_, err := q.UpsertAgent(k.Ctx, row, k.Clock.Now())
		k.Must(err)
	}
	up(store.AgentRow{ProjectID: &pid, Name: "reviewer-db", Title: "R", Description: "Checks SQL.", Model: "gpt-6.2-sol", Effort: "high", Tools: []string{"Read"}, Instructions: "Look."})
	up(store.AgentRow{ProjectID: &pid, Name: "own-helper", Title: "O", Description: "Does a thing.", Tools: []string{"Read", "Grep"}, Instructions: "Do."})
	up(store.AgentRow{ProjectID: &pid, Name: "imported", Title: "I", Description: "From the repo.", Tools: []string{"Read"}, Instructions: "x", SourcePath: ".claude/agents/imported.md"})
	w := k.Worker("w", 2, func(i *store.WorkerInfo) {
		i.Profiles = append(i.Profiles, protocol.Profile{Name: "codex", Harness: "codex", Auth: "api_key", Status: "ready", MaxConcurrent: 2})
	})
	spec := k.Spec("name: H\nsteps:\n  - {id: code, type: agent, name: Code, profile: claude, subagents: [researcher, reviewer-db]}\n  - {id: other, type: agent, profile: codex, subagents: [researcher]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	task := k.Task(p, r, spec, nil)
	k.Must(func() error { _, err := q.DeleteAgent(k.Ctx, &pid, "reviewer-db"); return err }())

	a := k.MustClaim(w)
	var names []string
	for _, s := range a.Subagents {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "researcher,own-helper" {
		t.Fatalf("helpers %s (the missing one is left out, the project's own follows, the import is a readable copy)", got)
	}
	if a.Subagents[0].Model != "claude-haiku-5-5" || a.Subagents[0].Effort != "medium" {
		t.Errorf("exact model: %+v", a.Subagents[0])
	}
	if !strings.Contains(a.Prompt, "- own-helper: Does a thing.") || strings.Contains(a.Prompt, "imported") {
		t.Errorf("prompt:\n%s", a.Prompt)
	}
	ev, _ := q.EventsOfTask(k.Ctx, task.ID)
	found := false
	for _, e := range ev {
		if e.Text == "The helper reviewer-db no longer exists; Code ran without it." {
			found = true
		}
	}
	if !found {
		t.Errorf("the timeline names the missing helper: %+v", ev)
	}
	if got := k.Reload(task.ID); got.Status != "running" {
		t.Fatalf("the task does not fail: %s", got.Status)
	}
	k.Pass(w, a)
	cx := k.MustClaim(w)
	if len(cx.Subagents) != 0 || strings.Contains(cx.Prompt, "subagents") {
		t.Errorf("helpers are for Claude profiles only: %+v", cx.Subagents)
	}
}

func TestHelperOfAnotherProgramIsSentWithoutAModel(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: "codex-helper", Title: "C", Description: "d", Model: "gpt-6.2-sol", Effort: "high", Tools: []string{"Read"}, Instructions: "x"}, k.Clock.Now())
	k.Must(err)
	w := k.Worker("w", 2, nil)
	k.Task(p, r, k.Spec("name: H\nsteps:\n  - {id: code, type: agent, profile: claude, subagents: [codex-helper]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	a := k.MustClaim(w)
	if len(a.Subagents) != 1 || a.Subagents[0].Model != "" || a.Subagents[0].Effort != "" {
		t.Fatalf("%+v", a.Subagents)
	}
}

func TestMemoryInThePromptButNotForTheReviewer(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	q := k.St.Q()
	p.FactsInstructions = "Only the commands."
	k.Must(q.UpdateProject(k.Ctx, p))
	_, err := q.InsertFact(k.Ctx, p.ID, "Migrations run with make migrate; the app does not run them at start.", nil, k.Clock.Now())
	k.Must(err)
	_, err = q.InsertFact(k.Ctx, p.ID, "Frontend: npm run build.\n# a heading in a fact", nil, k.Clock.Now())
	k.Must(err)
	w := k.Worker("w", 2, nil)
	k.Task(p, r, k.DefaultSpec(), nil)
	a := k.MustClaim(w)
	for _, want := range []string{"# What the farm remembers", "- [F1] Migrations run with make migrate", "- [F2] Frontend: npm run build. # a heading in a fact",
		"# Notes for later tasks", "Only the commands.", "Write in the language of the task"} {
		if !strings.Contains(a.Prompt, want) {
			t.Errorf("prompt misses %q", want)
		}
	}
	if strings.Contains(a.Prompt, "Suggest at most 3 facts") {
		t.Error("the project's own text replaces the built-in one")
	}
	k.Pass(w, a)
	rv := k.MustClaim(w)
	if strings.Contains(rv.Prompt, "remembers") || strings.Contains(rv.Prompt, "Notes for later tasks") {
		t.Error("the reviewer gets no memory and no request for facts")
	}
}

func TestMemoryOfAnotherProjectIsNeverInThePrompt(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	other, _ := k.Project("other", nil)
	_, err := k.St.Q().InsertFact(k.Ctx, other.ID, "Secret plan of the other project.", nil, k.Clock.Now())
	k.Must(err)
	w := k.Worker("w", 2, nil)
	k.Task(p, r, k.DefaultSpec(), nil)
	if a := k.MustClaim(w); strings.Contains(a.Prompt, "Secret plan") || strings.Contains(a.Prompt, "remembers") {
		t.Error("another project's memory leaked")
	}
}

func TestRussianTaskGetsAnEnglishFactWhenTheProjectHasFew(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	_, err := k.St.Q().InsertFact(k.Ctx, p.ID, "Run the unit tests with make test inside the container.", nil, k.Clock.Now())
	k.Must(err)
	w := k.Worker("w", 2, nil)
	k.Task(p, r, k.DefaultSpec(), func(in *flow.NewTaskInput) { in.Description = "Àjouté une limite de cartes et des tests" })
	a := k.MustClaim(w)
	if !strings.Contains(a.Prompt, "- [F1] Run the unit tests with make test") {
		t.Fatal("up to five facts go in without matching")
	}
}

func TestReviewerSeesTheOutcomeOfAReportingTestNotItsStepStatus(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 4, nil)
	spec := k.Spec(`name: R
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, name: Tests, run: make test}
  - id: look
    type: check
    name: Look at the site
    profile: claude
    prompt: Open the page.
    blocking: false
  - {id: review, type: reviewer, profile: claude}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`)
	k.Task(p, r, spec, nil)
	k.Pass(w, k.MustClaim(w))
	k.Pass(w, k.MustClaim(w))
	look := k.MustClaim(w)
	remarks := "The button is gone.\n# not a heading\n" + strings.Repeat("é", 3000)
	k.Must(k.Result(w, look, protocol.ResultRequest{Outcome: "passed", DurationS: 2, Review: &protocol.Review{Verdict: "changes", Remarks: remarks}}))
	rv := k.MustClaim(w)
	for _, want := range []string{"- Tests: passed", "- Look at the site: found problems (it only reports). The tester wrote:\n  The button is gone.\n  # not a heading"} {
		if !strings.Contains(rv.Prompt, want) {
			t.Errorf("reviewer prompt misses %q:\n%s", want, rv.Prompt)
		}
	}
	if strings.Contains(rv.Prompt, "Look at the site: passed") {
		t.Error("the reviewer must not be told the test passed")
	}
	if !strings.Contains(rv.Prompt, "(cut here)") {
		t.Error("remarks are cut to 2 KB")
	}
}

func TestTesterAssignment(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 4, func(i *store.WorkerInfo) { i.Capabilities = append(i.Capabilities, protocol.CapBrowser) })
	spec := k.Spec(`name: T
steps:
  - {id: code, type: agent, profile: claude}
  - id: look
    type: check
    run: ./deploy.sh
    profile: claude
    model: claude-sonnet-5-6
    effort: low
    prompt: Open https://staging.example.com
    needs: [browser]
    secrets: [TEST_USER]
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`)
	k.Must(k.St.Q().UpsertSecret(k.Ctx, p.ID, "TEST_USER", k.Box.Seal("u", crypt.SecretAAD(p.ID, "TEST_USER")), k.Clock.Now()))
	k.Task(p, r, spec, nil)
	k.Pass(w, k.MustClaim(w))
	a := k.MustClaim(w)
	if a.Step.Type != "check" || a.Run != "./deploy.sh" || a.Model != "claude-sonnet-5-6" || a.Effort != "low" || a.SetupCommand != "make deps" ||
		strings.Join(a.Secrets, ",") != "TEST_USER" || len(a.Needs) != 1 || a.Proposals != "" {
		t.Fatalf("%+v", a)
	}
	for _, want := range []string{"# What to test", "Open https://staging.example.com", "# Changed files", "- a.go", "- a_test.go", "script.log", "playwright-cli", "# Your job"} {
		if !strings.Contains(a.Prompt, want) {
			t.Errorf("tester prompt misses %q", want)
		}
	}
}

// The browser is used when the worker has one: every step that runs an agent (plan, agent
// of any file mode, reviewer, a test with a prompt) gets the browser image and the browser
// rules, unless it says browser: false. Only needs: [browser] restricts the worker.
func TestAStepGetsTheBrowserOfItsWorkerWithoutTheCheckbox(t *testing.T) {
	cases := []struct {
		name, step string
		browser    bool // the worker has a browser
		want       bool
	}{
		{"agent that keeps changes", "{id: s, type: agent, profile: claude}", true, true},
		{"agent on a worker without a browser", "{id: s, type: agent, profile: claude}", false, false},
		{"agent that only reads (analyst)", "{id: s, type: agent, component: analyst, profile: claude}", true, true},
		{"reviewer", "{id: s, type: reviewer, profile: claude}", true, true},
		{"plan", "{id: s, type: plan, profile: claude}", true, true},
		{"plan on a worker without a browser", "{id: s, type: plan, profile: claude}", false, false},
		{"agent that says false", "{id: s, type: agent, profile: claude, browser: false}", true, false},
		{"analyst that says false", "{id: s, type: agent, component: analyst, profile: claude, browser: false}", true, false},
		{"reviewer that says false", "{id: s, type: reviewer, profile: claude, browser: false}", true, false},
		{"plan that says false", "{id: s, type: plan, profile: claude, browser: false}", true, false},
		{"test that says false", "{id: s, type: check, profile: claude, prompt: Look at it., browser: false}", true, false},
		{"test with a prompt", "{id: s, type: check, profile: claude, prompt: Look at it.}", true, true},
		{"test with a script only", "{id: s, type: check, run: make test}", true, false},
		{"reviewer that asks for it", "{id: s, type: reviewer, profile: claude, needs: [browser]}", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k := testkit.New(t)
			p, r := k.Project("shop", nil)
			w := k.Worker("w", 2, func(i *store.WorkerInfo) {
				if tc.browser {
					i.Capabilities = append(i.Capabilities, protocol.CapBrowser)
				}
			})
			k.Task(p, r, k.Spec("name: B\nsteps:\n  - "+tc.step+"\n  - {id: approve, type: approval}\n"), nil)
			a := k.MustClaim(w)
			got := false
			for _, n := range a.Needs {
				got = got || n == protocol.NeedBrowser
			}
			if got != tc.want {
				t.Fatalf("needs %v, want the browser: %v", a.Needs, tc.want)
			}
			if has := strings.Contains(a.Prompt, "playwright-cli"); has != tc.want {
				t.Fatalf("browser rules in the prompt: %v, want %v", has, tc.want)
			}
		})
	}
}

func TestTheBrowserOfAWorkerDoesNotChangeWhichWorkerTakesAStep(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	plain := k.Worker("plain", 2, nil)
	k.Worker("with-browser", 2, func(i *store.WorkerInfo) { i.Capabilities = append(i.Capabilities, protocol.CapBrowser) })
	task := k.Task(p, r, k.Spec("name: B\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	if code, _, _ := eligFor(t, k, plain, task, "code"); code != dto.EligOK {
		t.Fatalf("a worker without a browser takes a step that did not ask for one: %s", code)
	}
	a := k.MustClaim(plain)
	if len(a.Needs) != 0 || strings.Contains(a.Prompt, "playwright-cli") {
		t.Fatalf("it must not be told about a browser it has not got: %v", a.Needs)
	}
}
