package prompt

import (
	"strings"
	"testing"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
	"agent-farm/internal/texts"
)

// everything is an input with every piece of data a step could get.
func everything(stepType string) Input {
	return Input{StepType: stepType, ProjectID: 4, Instructions: "THE-RULES", Description: "THE-TASK", StepPrompt: "THE-STEP", Plan: "THE-PLAN",
		Memory: []store.MemoryHit{{Kind: "fact", ID: 1, Body: "THE-NOTE"}}, Reports: []StepReport{{"Look", "REPORT-1"}, {"Code", "REPORT-2"}},
		Diff: "THE-DIFF", ChangedFiles: []string{"changed.go"}, Checks: []string{"THE-CHECK"},
		Notes: []store.Note{{Kind: "send_back", Body: "THE-REMARK"}}, PreviousReport: "MY-NOTES"}
}

// Every key of `receives` puts its own data into the prompt and nothing else, for
// every step type.
func TestReceivesDecidesWhatIsInThePrompt(t *testing.T) {
	marks := map[string]string{agents.ReceiveRules: "THE-RULES", agents.ReceiveMemory: "THE-NOTE", agents.ReceivePlan: "THE-PLAN",
		agents.ReceiveReports: "REPORT-1", agents.ReceiveDiff: "THE-DIFF", agents.ReceiveChecks: "THE-CHECK"}
	for _, typ := range agents.StepTypes {
		base, _ := agents.Builtin(agents.ComponentFor(typ))
		sets := [][]string{{}, agents.ReceiveKeys, base.Receives}
		for _, k := range agents.ReceiveKeys {
			sets = append(sets, []string{k})
		}
		for _, receives := range sets {
			in := everything(typ)
			in.Component = base
			in.Component.Receives = receives
			p := Build(in)
			for key, mark := range marks {
				if typ == pipeline.TypeCheck && key == agents.ReceiveDiff {
					if strings.Contains(p, mark) {
						t.Errorf("%s: a check gets the list of changed files, never the diff", typ)
					}
					mark = "- changed.go"
				}
				if got, want := strings.Contains(p, mark), in.Component.Receive(key); got != want {
					t.Errorf("%s receives %v: %s in the prompt is %v", typ, receives, mark, got)
				}
			}
			if !strings.Contains(p, "THE-TASK") || !strings.Contains(p, "THE-STEP") {
				t.Errorf("%s: the task and the step's own text are always there", typ)
			}
			works := agents.CanAsk(typ)
			if strings.Contains(p, "THE-REMARK") != works || strings.Contains(p, "MY-NOTES") != works {
				t.Errorf("%s: remarks and earlier notes are for plan and agent steps, whatever they receive", typ)
			}
		}
	}
}

func TestOrderOfTheData(t *testing.T) {
	all := func(typ string) string {
		in := everything(typ)
		in.Component, _ = agents.Builtin(agents.ComponentFor(typ))
		in.Component.Receives = agents.ReceiveKeys
		in.Subagents = []Helper{{"researcher", "Broad."}}
		in.MayAsk = true
		return Build(in)
	}
	inOrder(t, all("plan"), []string{"# Extra instructions for this step", "# Reports of earlier steps", "# Feedback on earlier work", "# Your notes from the previous attempt",
		"# The plan", "# Check results", "# The changes", "# How to plan", "The workspace is read-only;", "only moment to ask", "You can delegate", "- Write the plan to"})
	inOrder(t, all("agent"), []string{"# Extra instructions for this step", "# The plan", "# Reports of earlier steps", "# Feedback on earlier work", "# Your notes from the previous attempt",
		"# Check results", "# The changes", "# How to work", "- Work in /workspace", "You can ask once", "You can delegate", "# How to finish"})
	inOrder(t, all("check"), []string{"# What to test", "# Changed files", "# The plan", "# Reports of earlier steps", "# Check results", "# Your job", "# Rules of the test", "You can delegate", "# How to answer"})
	inOrder(t, all("reviewer"), []string{"# What the farm remembers", "# Extra instructions for this review", "# Your job", "The workspace is read-only;", "You can delegate", "# The plan", "# Check results",
		"# Reports of earlier steps", "# The changes", "# How to answer"})
}

// The file rights choose the text about files and, for an agent step, how it ends.
func TestFilesChooseTheTexts(t *testing.T) {
	first := func(key string) string { return strings.SplitN(texts.Default(key), "\n", 2)[0] }
	for _, typ := range agents.StepTypes {
		for files, key := range map[string]string{"read": texts.KeyFilesRead, "scratch": texts.KeyFilesScratch, "keep": texts.KeyFilesKeep} {
			p := Build(Input{StepType: typ, Description: "d", Files: files})
			for _, k := range []string{texts.KeyFilesRead, texts.KeyFilesScratch, texts.KeyFilesKeep} {
				if strings.Contains(p, first(k)) != (k == key) {
					t.Errorf("%s with files %s: the text %s", typ, files, k)
				}
			}
			if typ != "agent" {
				continue
			}
			text := strings.Contains(p, "Your report is the result of this task.")
			if text != (files != "keep") || strings.Contains(p, "When you are done, write") == text {
				t.Errorf("agent with files %s ends the wrong way", files)
			}
		}
	}
	analyst, _ := agents.Builtin(agents.Analyst)
	if p := Build(Input{StepType: "agent", Description: "d", Component: analyst}); !strings.Contains(p, "You are answering a question") || !strings.Contains(p, "The workspace is read-only;") {
		t.Error("the value of the component counts when the caller gives none")
	}
}

func TestReportsOfEarlierSteps(t *testing.T) {
	two := []StepReport{{"Research", "found it"}, {"Code\n# x", "did it"}}
	p := Build(Input{StepType: "agent", Description: "d", Reports: two})
	if !strings.Contains(p, "# Reports of earlier steps\n\nThese are the author's claims. Verify them against the changes.\n\n## Research\n\nfound it\n\n## Code # x\n\ndid it\n\n") {
		t.Errorf("%s", p)
	}
	if one := Build(Input{StepType: "agent", Description: "d", Reports: two[:1]}); !strings.Contains(one, "## Research\n\nfound it") {
		t.Error("a second agent step gets what the first one wrote")
	}
	r := Build(Input{StepType: "reviewer", Description: "d", Reports: two, Diff: "x"})
	if !strings.Contains(r, "# Reports of earlier steps") || strings.Contains(r, "# The author's report") {
		t.Error("a reviewer with two reports")
	}
	// three full reports fit, a fourth pushes the oldest out whole
	var long []StepReport
	for _, n := range []string{"One", "Two", "Three", "Four"} {
		long = append(long, StepReport{n, strings.Repeat("é", MaxReportBytes)})
	}
	p = Build(Input{StepType: "agent", Description: "d", Reports: long})
	if strings.Contains(p, "## One") || strings.Count(p, "(cut here)") != 3 || !strings.Contains(p, "## Two") || !strings.Contains(p, "## Four") {
		t.Error("whole reports are left out, oldest first")
	}
}

func TestAReviewerWithoutChangesIsToldSo(t *testing.T) {
	p := Build(Input{StepType: "reviewer", Description: "d", Reports: author("the answer")})
	inOrder(t, p, []string{"# The author's report", "the answer", "# The changes\n\nThere are no file changes. Review the report.", "# How to answer"})
	in := everything("agent")
	in.Diff = ""
	in.Component, _ = agents.Builtin(agents.Coder)
	in.Component.Receives = agents.ReceiveKeys
	if strings.Contains(Build(in), "# The changes") {
		t.Error("only a reviewer is told")
	}
}

// Each shared text is its own part with its own link; the parts of the farm without
// a link are the fixed ones of a project function.
func TestEveryEditableTextHasItsOwnLink(t *testing.T) {
	in := everything("check")
	in.Component, _ = agents.Builtin(agents.Tester)
	in.Skills, in.Offered = []string{"a"}, []OfferedSkill{{Name: "b"}}
	in.HasScript, in.NeedsBrowser, in.Subagents = true, true, []Helper{{"h", "d"}}
	links := map[string]string{}
	for _, p := range Parts(in) {
		if p.Link != "" {
			links[p.Link] = p.Title
		}
	}
	for _, key := range []string{"start", "memory", "skills-required", "skills-offered", "files-scratch", "test-rules", "test-script", "test-browser", "helpers", "verdict-test"} {
		x, _ := texts.Find(key)
		if links["/agents/texts#"+key] != x.Title {
			t.Errorf("%s: %q", key, links["/agents/texts#"+key])
		}
	}
	for _, l := range []string{"/projects/4/memory", "/pipelines", "/agents/tester"} {
		if links[l] == "" {
			t.Errorf("no part links to %s", l)
		}
	}
	facts := Input{StepType: "agent", ProjectID: 4, Description: "d", AskFacts: true, FactsInstructions: "Only commands."}
	ps := Parts(facts)
	if x := ps[len(ps)-2]; x.Link != "/projects/4/memory" || x.Text != "\n# Notes for later tasks\n\nOnly commands.\n" {
		t.Errorf("the project's own text about facts: %+v", x)
	}
	if x := ps[len(ps)-1]; x.Link != "/agents/texts#facts-format" {
		t.Errorf("%+v", x)
	}
	var fixed []string
	for _, p := range Parts(Input{StepType: "agent", ProjectID: 4, Description: "d", Action: "setup", ActionText: "Prepare."}) {
		if p.Source == dto.PromptSourceFarm && p.Link == "" {
			fixed = append(fixed, p.Title)
		}
		if p.Text == "Prepare.\n\n" && p.Link != "/agents/texts#function-setup" {
			t.Errorf("%+v", p)
		}
	}
	if strings.Join(fixed, ",") != "What the farm already has,Questions" {
		t.Errorf("fixed parts %v", fixed)
	}
}

func TestSwitchedOffHelpersAreLeftOut(t *testing.T) {
	pid := int64(2)
	list := agents.Resolve(rows(store.AgentRow{ProjectID: &pid, Name: "proj-helper", Description: "P.", Instructions: "Help."}), []string{"researcher", "proj-helper"})
	helpers, missing, off := HelpersFor(list, pipeline.Step{ID: "code", Type: "agent", Subagents: []string{"researcher", "adviser", "gone"}})
	if len(helpers) != 1 || helpers[0].Name != "adviser" || len(missing) != 1 || len(off) != 1 || off[0] != "Researcher" {
		t.Errorf("helpers %+v missing %v off %v", helpers, missing, off)
	}
}

// The file says what the list for older workers says.
func TestClaudeFilesAndCodexFiles(t *testing.T) {
	list := agents.Resolve(rows(store.AgentRow{Name: "db", Description: "Checks\nSQL.", Model: "gpt-6.2-sol", Effort: "high", Tools: []string{"Read"}, Instructions: "Look."}), nil)
	helpers, _, _ := HelpersFor(list, pipeline.Step{ID: "code", Type: "agent", Subagents: []string{"db", "researcher"}})
	f := ClaudeFiles(helpers)
	if len(f) != 1 || f[0].Name != "agents.json" || !strings.Contains(f[0].Body, `"description": "Checks SQL."`) || strings.Contains(f[0].Body, "gpt-") || !strings.Contains(f[0].Body, `"model": "claude-haiku-5-5"`) {
		t.Errorf("%+v", f)
	}
	c := CodexFiles(helpers)
	if len(c) != 2 || c[0].Name != "db.toml" || c[1].Name != "researcher.toml" || !strings.Contains(c[1].Body, `model = "gpt-6-luna"`) {
		t.Errorf("%+v", c)
	}
	if ClaudeFiles(nil) == nil || len(ClaudeFiles(nil)) != 0 || CodexFiles(nil) == nil {
		t.Error("no helpers, no file, and never nil")
	}
}
