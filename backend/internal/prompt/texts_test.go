package prompt

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"agent-farm/internal/agents"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/texts"
)

// The texts the farm adds are in internal/texts, where the user can change them:
// this package names no file of /farm/out, neither in a string nor through the
// constant.
func TestNoSharedTextIsWrittenHere(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == token.STRING && strings.Contains(x.Value, protocol.ContainerOut+"/") {
					t.Errorf("%s: %s", fset.Position(x.Pos()), x.Value)
				}
			case *ast.SelectorExpr:
				if x.Sel.Name == "ContainerOut" {
					t.Errorf("%s: ContainerOut", fset.Position(x.Pos()))
				}
			}
			return true
		})
	}
}

// Every text the user changes reaches the prompts it is used in, and one the
// program could not work with never does.
func TestChangedTextsReachThePrompt(t *testing.T) {
	const mark = "MARKER-7"
	set := texts.Set{}
	for _, x := range texts.All {
		if !strings.HasPrefix(x.Key, "function-") {
			set[x.Key] = x.Default + "\n" + mark + ":" + x.Key
		}
	}
	base := Input{Description: "d", Texts: set, Memory: []store.MemoryHit{{Kind: "fact", ID: 1, Body: "x"}}, Skills: []string{"a"}, Offered: []OfferedSkill{{Name: "b"}},
		Subagents: []Helper{{Name: "h", Description: "d"}}, Reports: []StepReport{{"Code", "r"}}, Diff: "x", AskFacts: true, HasScript: true, NeedsBrowser: true, MayAsk: true}
	for typ, keys := range map[string][]string{
		pipeline.TypeAgent:    {"start", "memory", "skills-required", "skills-offered", "files-keep", "ask", "test-browser", "helpers", "reports-note", "finish", "facts", "facts-format"},
		pipeline.TypePlan:     {"start", "memory", "skills-required", "skills-offered", "files-read", "reports-note", "finish-plan", "ask-plan", "test-browser", "helpers"},
		pipeline.TypeReviewer: {"start", "skills-required", "skills-offered", "files-read", "test-browser", "helpers", "reports-note", "verdict-review"},
		pipeline.TypeCheck:    {"start", "memory", "skills-required", "skills-offered", "files-scratch", "test-rules", "test-script", "test-browser", "helpers", "verdict-test"},
	} {
		in := base
		in.StepType = typ
		p := Build(in)
		for _, k := range keys {
			if strings.Count(p, mark+":"+k+"\n") != 1 {
				t.Errorf("%s: the changed text %q must be in the prompt once", typ, k)
			}
		}
		if n := strings.Count(p, mark); n != len(keys) {
			t.Errorf("%s: %d changed texts, want %d", typ, n, len(keys))
		}
	}
	in := base
	in.StepType, in.MayAsk = pipeline.TypeAgent, false
	if !strings.Contains(Build(in), mark+":cannot-ask") {
		t.Error("cannot-ask")
	}
	in.Texts = texts.Set{"finish": "Just stop.", "start": ""}
	if p := Build(in); strings.Contains(p, "Just stop.") || !strings.Contains(p, "/farm/out/report.md") || strings.Contains(p, "read AGENTS.md") {
		t.Error("an outdated text falls back to the built-in one; an empty start is left out")
	}
}

func TestTheStepsOwnComponent(t *testing.T) {
	list := agents.Resolve([]store.AgentRow{{Name: "coder-2", Kind: "component", StepType: "agent", Title: "Coder 2.0", Instructions: "Test first."}}, nil)
	in := PreviewInput(store.Project{ID: 3}, pipeline.Spec{Steps: []pipeline.Step{{ID: "code", Type: "agent", Component: "coder-2"}}}, 0, list, false)
	for _, p := range Parts(in) {
		if p.Source == "role" {
			if p.Title != "Coder 2.0" || p.Link != "/agents/coder-2" || p.Text != "# How to work\n\nTest first.\n" {
				t.Errorf("%+v", p)
			}
			return
		}
	}
	t.Error("no component part")
}

// No component asks unless its own value or the step says so; the step wins.
func TestMayAskFollowsTheStepThenTheComponent(t *testing.T) {
	list := agents.Resolve(nil, nil)
	may := func(spec pipeline.Spec, i int) bool {
		return PreviewInput(store.Project{ID: 3}, spec, i, list, false).MayAsk
	}
	plan := pipeline.Step{ID: "plan", Type: "plan"}
	code := pipeline.Step{ID: "code", Type: "agent"}
	if may(pipeline.Spec{Steps: []pipeline.Step{plan, code}}, 0) || may(pipeline.Spec{Steps: []pipeline.Step{plan, code}}, 1) || may(pipeline.Spec{Steps: []pipeline.Step{code}}, 0) {
		t.Error("the built-in components never ask")
	}
	plan.Asks, code.Asks = "once", "unless_planned"
	spec := pipeline.Spec{Steps: []pipeline.Step{plan, code}}
	if !may(spec, 0) || may(spec, 1) {
		t.Errorf("the plan asks once, the agent not after a plan: %v %v", may(spec, 0), may(spec, 1))
	}
	if !may(pipeline.Spec{Steps: []pipeline.Step{code}}, 0) {
		t.Error("an agent with no plan before it asks")
	}
}
