package agents_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/catalog"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

func ptr[T any](v T) *T { return &v }

func TestBuiltinsInOrder(t *testing.T) {
	list := agents.Resolve(nil, nil)
	want := []struct{ name, kind, step, model, effort, codex, codexEffort, files, receives, asks string }{
		{"planner", "component", "plan", "claude-opus-5-6", "high", "gpt-6.2-sol", "high", "read", "rules,memory,reports", "never"},
		{"coder", "component", "agent", "claude-sonnet-5-6", "medium", "gpt-6.2-sol", "medium", "keep", "rules,memory,plan,reports", "never"},
		{"reviewer", "component", "reviewer", "claude-sonnet-5-6", "high", "gpt-6.2-sol", "high", "read", "rules,reports,diff,checks", "never"},
		{"tester", "component", "check", "claude-sonnet-5-6", "medium", "gpt-6.2-sol", "medium", "scratch", "rules,memory,diff", "never"},
		{"analyst", "component", "agent", "claude-sonnet-5-6", "high", "gpt-6.2-sol", "high", "read", "rules,memory,plan,reports", "never"},
		{"researcher", "helper", "", "claude-haiku-5-5", "medium", "gpt-6-luna", "medium", "", "", ""},
		{"adviser", "helper", "", "claude-opus-5-6", "high", "gpt-6.2-sol", "high", "", "", ""},
	}
	if len(list) != len(want) {
		t.Fatalf("%d agents", len(list))
	}
	for i, a := range list {
		w := want[i]
		if a.Name != w.name || a.Kind != w.kind || a.StepType != w.step || a.Model != w.model || a.Effort != w.effort || a.CodexModel != w.codex ||
			a.CodexEffort != w.codexEffort || a.Files != w.files || strings.Join(a.Receives, ",") != w.receives || a.Asks != w.asks {
			t.Errorf("%s: %+v", w.name, a)
		}
		if a.Source != "builtin" || a.Replaces != "" || len(a.Changed) != 0 || a.Off || a.UpdatedAt != nil || a.Title == "" || a.Description == "" || a.Instructions == "" {
			t.Errorf("%s: %+v", a.Name, a)
		}
		if a.Tools == nil || len(a.Tools) != 0 || a.Receives == nil {
			t.Errorf("%s: no built-in agent has a tool list, and lists are never nil: %+v", a.Name, a)
		}
		if ps := agents.Problems(a); len(ps) != 0 {
			t.Errorf("%s: %+v", a.Name, ps)
		}
		for _, h := range []string{"claude", "codex"} {
			id, effort := a.ModelFor(h)
			m, ok := catalog.Find(id)
			if !ok || m.ID != id || m.Harness != h || !catalog.ValidEffort(id, effort) {
				t.Errorf("%s: the %s model must be an exact catalogue ID with a valid effort: %q %q", a.Name, h, id, effort)
			}
		}
		if m, e := a.ModelFor("script"); m != "" || e != "" {
			t.Errorf("another program has no models: %q %q", m, e)
		}
		if a.Kind == "component" && (a.StepType == "" || (a.Name != "analyst" && agents.ComponentFor(a.StepType) != a.Name)) {
			t.Errorf("%s: step type %q", a.Name, a.StepType)
		}
		if !agents.IsBuiltin(a.Name) {
			t.Error(a.Name)
		}
	}
	// Builtins and Resolve return copies
	list[1].Receives[0] = "changed"
	if agents.Builtins()[1].Receives[0] != "rules" {
		t.Error("copy")
	}
}

func TestComponentFor(t *testing.T) {
	for typ, want := range map[string]string{"plan": "planner", "agent": "coder", "reviewer": "reviewer", "check": "tester", "approval": "", "pull_request": "", "": ""} {
		if got := agents.ComponentFor(typ); got != want {
			t.Errorf("ComponentFor(%q) = %q", typ, got)
		}
	}
	for _, typ := range agents.StepTypes {
		if agents.ComponentFor(typ) == "" || agents.UsualFiles(typ) == "" || len(agents.UsualReceives(typ)) == 0 || agents.UsualAsks(typ) == "" {
			t.Errorf("%s has a component and usual values", typ)
		}
	}
	if agents.UsualFiles("approval") != "" || agents.UsualReceives("approval") == nil || agents.UsualAsks("pull_request") != "" {
		t.Error("types without a component")
	}
}

func TestForStep(t *testing.T) {
	list := agents.Resolve([]store.AgentRow{
		{Name: "coder-2", Kind: "component", StepType: "agent", Files: "scratch", Instructions: "x"},
		{Name: "critic", Kind: "component", StepType: "reviewer", Instructions: "x"},
	}, []string{"critic"})
	for _, c := range []struct {
		st   pipeline.Step
		want string
	}{
		{pipeline.Step{Type: "agent"}, "coder"}, {pipeline.Step{Type: "plan"}, "planner"}, {pipeline.Step{Type: "reviewer"}, "reviewer"},
		{pipeline.Step{Type: "check", Prompt: "look"}, "tester"}, {pipeline.Step{Type: "check", Run: "make"}, ""}, {pipeline.Step{Type: "approval"}, ""},
		{pipeline.Step{Type: "agent", Component: "coder-2"}, "coder-2"}, {pipeline.Step{Type: "agent", Component: "analyst"}, "analyst"},
		{pipeline.Step{Type: "agent", Component: "gone"}, ""}, {pipeline.Step{Type: "agent", Component: "adviser"}, ""}, {pipeline.Step{Type: "agent", Component: "critic"}, ""},
		{pipeline.Step{Type: "reviewer", Component: "critic"}, "critic"}, // switched off matters only when a task is created
	} {
		a, ok := agents.ForStep(list, c.st)
		if ok != (c.want != "") || a.Name != c.want {
			t.Errorf("%+v: %q %v, want %q", c.st, a.Name, ok, c.want)
		}
	}
	files := agents.FilesOf(list)
	for st, want := range map[string]string{"coder-2": "scratch", "analyst": "read", "gone": "keep", "": "keep"} {
		if got := files(pipeline.Step{Type: "agent", Component: st}); got != want {
			t.Errorf("files of %q: %q, want %q", st, got, want)
		}
	}
}

func TestResolveProjectOverFarmOverBuiltin(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	p1 := int64(1)
	rows := []store.AgentRow{
		{ID: 1, Kind: "helper", Name: "researcher", Title: "Researcher", Description: "farm d", Model: "claude-sonnet-5-6", Effort: "low", Tools: []string{"Read"}, Instructions: "farm text", UpdatedAt: at},
		{ID: 2, Kind: "component", Name: "coder", Title: "Coder", Description: "d", Model: "claude-opus-5-6", Effort: "high", Tools: []string{"Bash"}, Instructions: "farm coder", UpdatedAt: at},
		{ID: 3, Kind: "helper", Name: "db-expert", Title: "DB expert", Description: "Schema questions", Tools: []string{"Read", "Grep"}, Instructions: "farm db", UpdatedAt: at},
		{ID: 4, Kind: "helper", ProjectID: &p1, Name: "researcher", Title: "Researcher", Instructions: "project text", Tools: []string{"Read", "Grep"}, SourcePath: ".claude/agents/r.md", SourceTaskID: ptr(int64(40)), UpdatedAt: at},
		{ID: 5, Kind: "helper", ProjectID: &p1, Name: "db-expert", Title: "DB expert (project)", Instructions: "project db", Tools: []string{"Read"}, UpdatedAt: at},
		{ID: 6, Kind: "helper", ProjectID: &p1, Name: "zebra", Title: "Zebra", Instructions: "only here", Tools: []string{"Read"}, UpdatedAt: at},
		{ID: 7, Kind: "component", ProjectID: &p1, Name: "reviewer", Title: "Reviewer", Instructions: "project reviewer", UpdatedAt: at},
	}
	list := agents.Resolve(rows, nil)
	get := func(n string) agents.Agent {
		a, ok := agents.Find(list, n)
		if !ok {
			t.Fatalf("%s missing", n)
		}
		return a
	}
	var names []string
	for _, a := range list {
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "planner,coder,reviewer,tester,analyst,researcher,adviser,db-expert,zebra" {
		t.Errorf("order: %v", names)
	}
	// project over farm, field by field: the model comes from the farm, the text from the project
	r := get("researcher")
	if r.Source != "project" || r.Replaces != "farm" || r.Instructions != "project text" || r.SourcePath != ".claude/agents/r.md" || *r.SourceTaskID != 40 || r.UpdatedAt == nil || len(r.Tools) != 2 {
		t.Errorf("researcher %+v", r)
	}
	if r.Description != "farm d" || r.Model != "claude-sonnet-5-6" || r.Effort != "low" || r.CodexModel != "gpt-6-luna" || strings.Join(r.Changed, ",") != "tools,instructions" {
		t.Errorf("researcher %+v", r)
	}
	// farm over built-in
	c := get("coder")
	if c.Source != "farm" || c.Replaces != "builtin" || c.Model != "claude-opus-5-6" || c.Effort != "high" || c.Instructions != "farm coder" || c.Kind != "component" || c.StepType != "agent" {
		t.Errorf("coder %+v", c)
	}
	if len(c.Tools) != 0 || strings.Join(c.Changed, ",") != "description,model,effort,instructions" {
		t.Errorf("a component has no tool list: %v, changed %v", c.Tools, c.Changed)
	}
	// project over built-in, no farm row
	if rv := get("reviewer"); rv.Source != "project" || rv.Replaces != "builtin" || rv.Instructions != "project reviewer" || rv.Model != "claude-sonnet-5-6" || strings.Join(rv.Changed, ",") != "instructions" {
		t.Errorf("reviewer %+v", rv)
	}
	// an untouched built-in stays built-in
	if p := get("planner"); p.Source != "builtin" || p.Instructions != agents.PlannerInstructions {
		t.Errorf("planner %+v", p)
	}
	// added helpers: farm, project over farm, project only
	if d := get("db-expert"); d.Source != "project" || d.Replaces != "farm" || d.Kind != "helper" || d.Title != "DB expert (project)" || d.Description != "Schema questions" {
		t.Errorf("db-expert %+v", d)
	}
	// no model anywhere: the farm's default for each program
	if z := get("zebra"); z.Source != "project" || z.Replaces != "" || z.Kind != "helper" || z.Model != "claude-sonnet-5-6" || z.Effort != "medium" || z.CodexModel != "gpt-6.2-sol" || z.CodexEffort != "medium" || len(z.Changed) != 0 {
		t.Errorf("zebra %+v", z)
	}
	// reset = delete the row: the farm's row (or the built-in) shows again
	farmOnly := agents.Resolve(rows[:3], nil)
	if r, _ := agents.Find(farmOnly, "researcher"); r.Source != "farm" || r.Instructions != "farm text" {
		t.Errorf("farm only: %+v", r)
	}
	if r, _ := agents.Find(agents.Resolve(nil, nil), "researcher"); r.Source != "builtin" {
		t.Error("builtin again")
	}
	// another project's rows are not passed in: the caller asks AgentRows(projectID)

	// what a reset returns to
	if b := agents.Below(rows, true, "researcher", "helper"); b == nil || b.Source != "farm" || b.Instructions != "farm text" {
		t.Errorf("below the project: %+v", b)
	}
	if b := agents.Below(rows, false, "researcher", "helper"); b == nil || b.Source != "builtin" {
		t.Errorf("below the farm: %+v", b)
	}
	if agents.Below(rows, false, "db-expert", "helper") != nil || agents.Below(rows, true, "zebra", "helper") != nil || agents.Below(nil, false, "analyst", "helper") != nil {
		t.Error("an added agent has nothing below it")
	}
}

func TestReceivesNilIsInheritedAndEmptyIsOnlyTheTask(t *testing.T) {
	p1 := int64(1)
	get := func(rows ...store.AgentRow) agents.Agent {
		a, _ := agents.Find(agents.Resolve(rows, nil), "coder")
		return a
	}
	if a := get(store.AgentRow{Kind: "component", Name: "coder", Instructions: "x"}); strings.Join(a.Receives, ",") != "rules,memory,plan,reports" {
		t.Errorf("NULL: %v", a.Receives)
	}
	if a := get(store.AgentRow{Kind: "component", Name: "coder", Receives: &[]string{}}); a.Receives == nil || len(a.Receives) != 0 || strings.Join(a.Changed, ",") != "receives" {
		t.Errorf("empty: %+v", a)
	}
	// a project can take back what the farm took away; the order is always the same
	a := get(store.AgentRow{Kind: "component", Name: "coder", Receives: &[]string{}}, store.AgentRow{ProjectID: &p1, Kind: "component", Name: "coder", Receives: &[]string{"diff", "rules", "bogus", "rules"}})
	if strings.Join(a.Receives, ",") != "rules,diff" || !a.Receive("diff") || a.Receive("memory") {
		t.Errorf("project: %v", a.Receives)
	}
}

func TestAUsersHelperHidesABuiltinComponent(t *testing.T) {
	list := agents.Resolve([]store.AgentRow{{Kind: "helper", Name: "analyst", Title: "My analyst", Description: "d", Instructions: "mine"}}, nil)
	a, _ := agents.Find(list, "analyst")
	if a.Kind != "helper" || a.Source != "farm" || a.Replaces != "" || a.Files != "" || a.Effort != "medium" || a.Instructions != "mine" {
		t.Errorf("the row's kind decides, and nothing is inherited from the hidden one: %+v", a)
	}
	n := 0
	for _, x := range list {
		if x.Name == "analyst" {
			n++
		}
	}
	if _, ok := agents.ForStep(list, pipeline.Step{Type: "agent", Component: "analyst"}); ok || n != 1 {
		t.Error("the built-in component is hidden")
	}
}

func TestAddedComponentsAndOff(t *testing.T) {
	p1 := int64(1)
	farm := store.AgentRow{Kind: "component", StepType: "reviewer", Name: "critic", Title: "Critic", Description: "d", Instructions: "x", Effort: "low"}
	proj := store.AgentRow{ProjectID: &p1, Kind: "component", Name: "critic", Model: "claude-opus-5-6"}
	list := agents.Resolve([]store.AgentRow{farm, proj}, []string{"critic", "researcher", "gone"})
	c, _ := agents.Find(list, "critic")
	if c.StepType != "reviewer" || c.Files != "read" || c.Asks != "never" || strings.Join(c.Receives, ",") != "rules,reports,diff,checks" ||
		c.Model != "claude-opus-5-6" || c.Effort != "low" || c.Title != "Critic" || strings.Join(c.Changed, ",") != "model" || !c.Off {
		t.Errorf("critic %+v", c)
	}
	if r, _ := agents.Find(list, "researcher"); !r.Off || r.Source != "builtin" {
		t.Errorf("researcher %+v", r)
	}
	if a, _ := agents.Find(list, "adviser"); a.Off {
		t.Error("adviser is on")
	}
	// a project's version of a component that no longer exists is not a component of its own
	if _, ok := agents.Find(agents.Resolve([]store.AgentRow{proj}, nil), "critic"); ok {
		t.Error("an orphan version must not show")
	}
}

func TestARowThatChangesNothingIsNoVersion(t *testing.T) {
	for _, r := range []store.AgentRow{{Kind: "component", Name: "coder"}, {Kind: "component", Name: "coder", Title: "Coder", Model: "claude-sonnet-5-6", Files: "keep"}} {
		if a, _ := agents.Find(agents.Resolve([]store.AgentRow{r}, nil), "coder"); a.Source != "builtin" {
			t.Errorf("%+v", a)
		}
	}
	if a, _ := agents.Find(agents.Resolve([]store.AgentRow{{Kind: "helper", Name: "adviser", SourcePath: ".claude/agents/adviser.md"}}, nil), "adviser"); a.Source != "farm" || a.SourcePath == "" {
		t.Errorf("a copy of a repository file stays one: %+v", a)
	}
}

// Saving: a value equal to the level below is stored empty, and resolving the
// stored row gives the saved agent back.
func TestRowStoresOnlyTheDifference(t *testing.T) {
	below, _ := agents.Builtin("coder")
	same := agents.Row(below, &below)
	if same.Title+same.Description+same.Model+same.Effort+same.CodexModel+same.CodexEffort+same.Files+same.Asks+same.Instructions+same.StepType != "" || same.Receives != nil || same.Kind != "component" || same.Tools == nil {
		t.Errorf("an unchanged agent stores nothing: %+v", same)
	}
	a := below
	a.Instructions = "Mine."
	if r := agents.Row(a, &below); r.Instructions != "Mine." || r.Model != "" || r.Effort != "" || r.Description != "" {
		t.Errorf("only the text: %+v", r)
	}
	// missing values are stored as missing
	if r := agents.Row(agents.Agent{Name: "coder", Effort: "high"}, &below); r.Effort != "high" || r.Model != "" || r.Kind != "component" || r.Receives != nil {
		t.Errorf("only the effort: %+v", r)
	}
	// an added component keeps its models and what it works as; the usual values are inherited
	n := agents.Complete(agents.Agent{Name: "c2", Kind: "component", StepType: "agent", Title: "C2", Description: "d", Instructions: "x"}, nil)
	if r := agents.Row(n, nil); r.StepType != "agent" || r.Model != "claude-sonnet-5-6" || r.CodexEffort != "medium" || r.Files != "" || r.Receives != nil || r.Asks != "" || r.Title != "C2" {
		t.Errorf("added: %+v", r)
	}
	// a helper keeps its tool list even when it equals the one below
	h := agents.Agent{Name: "researcher", Kind: "helper", Tools: []string{"Read"}}
	hb := agents.Complete(h, nil)
	if r := agents.Row(h, &hb); strings.Join(r.Tools, ",") != "Read" {
		t.Errorf("tools are stored as they are: %+v", r)
	}

	rng := rand.New(rand.NewSource(3))
	p1 := int64(1)
	for i := 0; i < 2000; i++ {
		base := randomAgent(rng, "agent-x")
		farmRow := agents.Row(base, nil)
		got := agents.Resolve([]store.AgentRow{farmRow}, nil)
		f, ok := agents.Find(got, "agent-x")
		if !ok || len(agents.Differences(f, base)) != 0 || f.StepType != base.StepType {
			t.Fatalf("farm: %v\n%+v\n%+v", agents.Differences(f, base), f, base)
		}
		over := randomAgent(rng, "agent-x")
		over.Kind, over.StepType = base.Kind, base.StepType
		over = agents.Complete(over, nil)
		if over.Files == "keep" && over.StepType != "agent" {
			over.Files = "read"
		}
		pr := agents.Row(over, &f)
		pr.ProjectID = &p1
		p, ok := agents.Find(agents.Resolve([]store.AgentRow{farmRow, pr}, nil), "agent-x")
		if !ok || len(agents.Differences(p, over)) != 0 {
			t.Fatalf("project: %v\n%+v\n%+v\nrow %+v", agents.Differences(p, over), p, over, pr)
		}
	}
}

func TestNamesAndTools(t *testing.T) {
	for n, want := range map[string]bool{"db-expert": true, "a": true, "planner": false, "coder": false, "reviewer": false, "tester": false, "analyst": false, "new": false, "texts": false, "researcher": true, "Db": false, "1a": false, "": false, strings.Repeat("a", 65): false, "a_b": false} {
		if agents.ValidName(n) != want {
			t.Errorf("ValidName(%q) = %v", n, !want)
		}
	}
	if !agents.ValidTools([]string{"Read", "Bash"}) || !agents.ValidTools(nil) || agents.ValidTools([]string{"Read", "Read"}) || agents.ValidTools([]string{"Read", "Fly"}) {
		t.Error("ValidTools")
	}
}

func TestTextsMatchTheSpec(t *testing.T) {
	// the coder text keeps today's bullets word for word
	for _, s := range []string{
		"- Investigate first. Look for the answer in the code, tests, docs, configuration, CI files and git history before you decide that something is unclear.",
		"- If the task is a question or an investigation, changing code is not required. The report is the result.",
	} {
		if !strings.Contains(agents.CoderInstructions, s) {
			t.Errorf("coder lacks %q", s)
		}
	}
	if !strings.HasPrefix(agents.CoderInstructions, "You are the author of this change.\n- Investigate first.") ||
		!strings.HasPrefix(agents.PlannerInstructions, "You are planning, not coding.\n") ||
		!strings.HasPrefix(agents.ReviewerInstructions, "You are the reviewer, not the author.") ||
		!strings.HasPrefix(agents.AnalystInstructions, "You are answering a question, not changing the project.\n- Read the code") ||
		!strings.HasPrefix(agents.TesterInstructions, "You are the tester.") {
		t.Error("text starts")
	}
}

func TestProblems(t *testing.T) {
	ok := agents.Agent{Name: "x", Kind: "component", StepType: "agent"}
	for _, c := range []struct {
		mod        func(a *agents.Agent)
		field, msg string
	}{
		{func(a *agents.Agent) {}, "", ""},
		{func(a *agents.Agent) { a.Title = strings.Repeat("é", 61) }, "title", "at most 60"},
		{func(a *agents.Agent) { a.Description = strings.Repeat("é", 301) }, "description", "at most 300"},
		{func(a *agents.Agent) { a.Instructions = strings.Repeat("x", 16<<10+1) }, "instructions", "at most 16 KB"},
		{func(a *agents.Agent) { a.Model = "a b" }, "model", "'a b' is not a valid model name."},
		{func(a *agents.Agent) { a.Model = "gpt-6.2-sol" }, "model", "is a Codex model"},
		{func(a *agents.Agent) { a.CodexModel = "claude-opus-5-6" }, "codex_model", "is a Claude model"},
		{func(a *agents.Agent) { a.Model = "my-own/model:1" }, "", ""},
		{func(a *agents.Agent) { a.Effort = "hi" }, "effort", "effort must be one of: low, medium, high, xhigh, max (not 'hi')."},
		{func(a *agents.Agent) { a.CodexEffort = "ultra" }, "codex_effort", "effort must be one of"},
		{func(a *agents.Agent) { a.Files = "x" }, "files", "files must be one of: read, scratch, keep (not 'x')."},
		{func(a *agents.Agent) { a.StepType, a.Files = "reviewer", "keep" }, "files", "'keep' is only for a component that works as an agent."},
		{func(a *agents.Agent) { a.StepType, a.Files = "reviewer", "scratch" }, "", ""},
		{func(a *agents.Agent) { a.Receives = []string{"rules", "x"} }, "receives", "(not 'x')"},
		{func(a *agents.Agent) { a.Asks = "x" }, "asks", "asks must be one of: never, once, unless_planned (not 'x')."},
		{func(a *agents.Agent) { a.StepType, a.Asks = "check", "once" }, "asks", "Only a component that works as a plan or an agent can ask."},
		{func(a *agents.Agent) { a.StepType = "robot"; a.Files, a.Asks = "keep", "once" }, "step_type", "component must be one of: plan, agent, reviewer, check (not 'robot')."},
		{func(a *agents.Agent) { a.Kind, a.StepType, a.Tools = "helper", "", []string{"Rm"} }, "tools", "Unknown tool 'Rm'."},
		{func(a *agents.Agent) { a.Kind, a.StepType, a.Tools = "helper", "", []string{"Read", "Read"} }, "tools", "listed twice"},
	} {
		a := ok
		c.mod(&a)
		ps := agents.Problems(a)
		if c.field == "" {
			if len(ps) != 0 {
				t.Errorf("%+v: %+v", a, ps)
			}
			continue
		}
		if len(ps) != 1 || ps[0].Field != c.field || !strings.Contains(ps[0].Message, c.msg) {
			t.Errorf("want %s %q, got %+v", c.field, c.msg, ps)
		}
	}
}

// A value that Parse would refuse in the agent's own file cannot be saved.
func TestProblemsHiddenCharacters(t *testing.T) {
	ok := agents.Agent{Name: "x", Kind: agents.KindHelper, Title: "Fàmîly \U0001F468\u200D\U0001F469", Description: "a\tb", Instructions: "one\n\ttwo\u00a0"}
	if ps := agents.Problems(ok); len(ps) != 0 {
		t.Errorf("%+v", ps)
	}
	for _, r := range []rune{0, 0x1b, '\r', 0x202e, 0x200b, 0xe0041} {
		for field, a := range map[string]agents.Agent{
			"title":        {Kind: agents.KindHelper, Title: "a" + string(r) + "b"},
			"description":  {Kind: agents.KindHelper, Description: "a" + string(r) + "b"},
			"instructions": {Kind: agents.KindComponent, StepType: "agent", Instructions: "a\nb" + string(r)},
		} {
			want := agents.Problem{Field: field, Message: fmt.Sprintf("There is a hidden character (U+%04X) in the %s. Remove it.", r, field)}
			if ps := agents.Problems(a); len(ps) != 1 || ps[0] != want {
				t.Errorf("%U in %s: %+v", r, field, ps)
			}
		}
	}
}
