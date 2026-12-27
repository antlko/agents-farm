package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
)

// get, put and del decode the answer of a call that must have the status.
func (e *env) call(method, path string, body any, want int, out any) resp {
	e.t.Helper()
	r := e.mustStatus(e.browser(method, path, body), want)
	if out != nil {
		r.JSON(out)
	}
	return r
}

func errorCode(r resp) string {
	var b dto.ErrorBody
	r.JSON(&b)
	return b.Error
}

func TestModelsCatalogueAndAliases(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var ms []dto.ModelInfo
	e.call("GET", "/api/models", nil, 200, &ms)
	by := map[string]dto.ModelInfo{}
	for _, m := range ms {
		by[m.ID] = m
	}
	opus := by["claude-opus-5-6"]
	if opus.Label != "Opus 5.6" || opus.Harness != "claude" || strings.Join(opus.Efforts, ",") != "low,medium,high,xhigh,max" || opus.AliasOf != nil || opus.Older {
		t.Fatalf("opus %+v", opus)
	}
	if by["gpt-6.3-astra"].Harness != "codex" || !by["claude-opus-5-5"].Older {
		t.Fatalf("codex or older: %+v %+v", by["gpt-6.3-astra"], by["claude-opus-5-5"])
	}
	al := by["opus"]
	if al.AliasOf == nil || *al.AliasOf != "claude-opus-5-6" || al.Label != "Opus, newest (Opus 5.6 today)" || len(al.Efforts) != 5 {
		t.Fatalf("alias %+v", al)
	}
	anon := e.req(newBrowser(), "GET", "/api/models", nil, nil)
	if anon.StatusCode != 401 {
		t.Fatalf("without a session: %d", anon.StatusCode)
	}
}

func TestAgentsBuiltinOverrideResetAndAddedHelpers(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var list []dto.Agent
	e.call("GET", "/api/agents", nil, 200, &list)
	names := []string{}
	for _, a := range list {
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "planner,coder,reviewer,tester,analyst,researcher,adviser" {
		t.Fatalf("builtins: %v", names)
	}
	find := func(l []dto.Agent, name string) dto.Agent {
		for _, a := range l {
			if a.Name == name {
				return a
			}
		}
		t.Fatalf("no agent %s", name)
		return dto.Agent{}
	}
	res := find(list, "researcher")
	if res.Model != "claude-haiku-5-5" || res.Effort != "medium" || res.Source != "builtin" || res.Kind != "helper" || res.Tools == nil || len(res.Tools) != 0 || res.CodexModel != "gpt-6-luna" || res.UsedBy == nil || !res.Enabled || !strings.HasPrefix(res.MD, "---\nname: researcher\n") {
		t.Fatalf("researcher %+v", res)
	}
	if coder := find(list, "coder"); coder.Kind != "component" || coder.StepType != "agent" || len(coder.Tools) != 0 || !strings.Contains(coder.Instructions, "author of this change") {
		t.Fatalf("coder %+v", coder)
	}
	if used := find(list, "adviser").UsedBy; strings.Join(used, ",") != "Default,Plan first,Quick fix,Research" {
		t.Fatalf("used by %v", used)
	}

	if used := find(list, "analyst").UsedBy; strings.Join(used, ",") != "Research" {
		t.Fatalf("a component is used by the steps that name it: %v", used)
	}
	if used := find(list, "coder").UsedBy; strings.Join(used, ",") != "Default,Plan first,Quick fix" {
		t.Fatalf("and the built-in one by the steps that name none: %v", used)
	}

	// change the Coder; a component's tools are ignored; the next claim has the new text
	var coder dto.Agent
	e.call("PUT", "/api/agents/coder", dto.AgentInput{Instructions: "You are the careful author.", Model: "claude-opus-5-6", Effort: "high", Tools: []string{"Bash"}}, 200, &coder)
	if coder.Source != "farm" || coder.Replaces != "builtin" || coder.Model != "claude-opus-5-6" || len(coder.Tools) != 0 || coder.Title != "Coder" || coder.Description == "" || coder.UpdatedAt == nil {
		t.Fatalf("changed coder %+v", coder)
	}
	n := e.newWorker("vm")
	s1Task(e, s1Project(e, "shop"), "Quick fix")
	a := n.claimOrFail()
	if !strings.Contains(a.Prompt, "You are the careful author.") || a.Model != "claude-opus-5-6" || a.Effort != "high" {
		t.Fatalf("the claim does not use the changed role: model=%q effort=%q", a.Model, a.Effort)
	}
	// reset is a delete; a second reset has nothing to do
	e.call("DELETE", "/api/agents/coder", nil, 204, nil)
	e.call("GET", "/api/agents", nil, 200, &list)
	if c := find(list, "coder"); c.Source != "builtin" || c.Model != "claude-sonnet-5-6" {
		t.Fatalf("after reset %+v", c)
	}
	if r := e.browser("DELETE", "/api/agents/coder", nil); r.StatusCode != 404 {
		t.Fatalf("second reset: %d %s", r.StatusCode, r.Body)
	}

	// checks of the form
	bad := func(path string, in dto.AgentInput, field string) {
		t.Helper()
		r := e.browser("PUT", path, in)
		var b dto.ErrorBody
		r.JSON(&b)
		if r.StatusCode != 400 || b.Fields[field] == "" {
			t.Errorf("%s %+v: %d %s", path, in, r.StatusCode, r.Body)
		}
	}
	ok := dto.AgentInput{Description: "Checks SQL", Instructions: "Review SQL.", Tools: []string{"Read", "Grep"}}
	bad("/api/agents/reviewer-db", dto.AgentInput{Instructions: "x", Tools: []string{"Read"}}, "description")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Instructions: "x", Tools: []string{"Read", "Read"}}, "tools")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Instructions: "x", Tools: []string{"Read", "Rm"}}, "tools")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Tools: []string{"Read"}}, "instructions")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Instructions: strings.Repeat("x", 16<<10+1), Tools: []string{"Read"}}, "instructions")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: strings.Repeat("d", 301), Instructions: "x", Tools: []string{"Read"}}, "description")
	bad("/api/agents/reviewer-db", dto.AgentInput{Title: strings.Repeat("t", 61), Description: "d", Instructions: "x", Tools: []string{"Read"}}, "title")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Instructions: "x", Tools: []string{"Read"}, Model: "claude-opus-5-6", Effort: "ultra"}, "effort")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Instructions: "x", Tools: []string{"Read"}, Model: "no spaces allowed"}, "model")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Instructions: "x", Model: "gpt-6.2-sol"}, "model")
	bad("/api/agents/reviewer-db", dto.AgentInput{Description: "d", Instructions: "x", CodexModel: "opus"}, "codex_model")
	bad("/api/agents/coder", dto.AgentInput{Kind: "helper", Instructions: "x"}, "step_type")
	bad("/api/agents/coder", dto.AgentInput{StepType: "plan", Instructions: "x"}, "step_type")
	bad("/api/agents/reviewer", dto.AgentInput{Files: "keep"}, "files")
	bad("/api/agents/coder", dto.AgentInput{Receives: &[]string{"secrets"}}, "receives")
	bad("/api/agents/tester", dto.AgentInput{Asks: "once"}, "asks")
	for _, name := range []string{"Bad_Name", "1abc", "new", "texts"} {
		if r := e.browser("PUT", "/api/agents/"+name, ok); r.StatusCode != 400 {
			t.Errorf("name %s: %d", name, r.StatusCode)
		}
	}

	// an added helper of the farm
	var h dto.Agent
	e.call("PUT", "/api/agents/reviewer-db", ok, 200, &h)
	if h.Kind != "helper" || h.Source != "farm" || h.Replaces != "" || h.Title != "reviewer-db" || strings.Join(h.Tools, ",") != "Read,Grep" {
		t.Fatalf("helper %+v", h)
	}
	e.call("GET", "/api/agents", nil, 200, &list)
	if len(list) != 8 || list[7].Name != "reviewer-db" {
		t.Fatalf("list %d", len(list))
	}

	// a saved pipeline may name a farm helper; then it cannot be deleted, and a
	// pipeline cannot name one that does not exist
	e.call("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Db\nsteps:\n  - {id: code, type: agent, profile: claude, subagents: [reviewer-db]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}, 201, nil)
	if r := e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Ghost\nsteps:\n  - {id: code, type: agent, profile: claude, subagents: [nobody]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}); r.StatusCode != 400 ||
		!strings.Contains(string(r.Body), "The helper nobody does not exist") {
		t.Fatalf("unknown helper: %d %s", r.StatusCode, r.Body)
	}
	e.call("GET", "/api/agents", nil, 200, &list)
	if used := find(list, "reviewer-db").UsedBy; strings.Join(used, ",") != "Db" {
		t.Fatalf("used by %v", used)
	}
	r := e.browser("DELETE", "/api/agents/reviewer-db", nil)
	if r.StatusCode != 409 || errorCode(r) != "in_use" || !strings.Contains(string(r.Body), "Db") {
		t.Fatalf("delete in use: %d %s", r.StatusCode, r.Body)
	}
	var pls []dto.Pipeline
	e.call("GET", "/api/pipelines", nil, 200, &pls)
	for _, p := range pls {
		if p.Name == "Db" {
			e.call("DELETE", fmt.Sprintf("/api/pipelines/%d", p.ID), nil, 204, nil)
		}
	}
	e.call("DELETE", "/api/agents/reviewer-db", nil, 204, nil)
}

func TestProjectAgentsOverrideTheFarmAndStayInTheProject(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj, other := s1Project(e, "shop"), s1Project(e, "other")
	base := fmt.Sprintf("/api/projects/%d/agents", proj.ID)
	in := dto.AgentInput{Title: "DB reviewer", Description: "Checks SQL", Instructions: "Review SQL.", Tools: []string{"Read"}}
	var h dto.Agent
	e.call("PUT", base+"/db-reviewer", in, 200, &h)
	if h.Source != "project" || h.Title != "DB reviewer" {
		t.Fatalf("%+v", h)
	}
	names := func(path string) string {
		var l []dto.Agent
		e.call("GET", path, nil, 200, &l)
		var ns []string
		for _, a := range l {
			ns = append(ns, a.Name+":"+a.Source)
		}
		return strings.Join(ns, ",")
	}
	if got := names(base); !strings.Contains(got, "db-reviewer:project") {
		t.Fatalf("project list %s", got)
	}
	for _, path := range []string{"/api/agents", fmt.Sprintf("/api/projects/%d/agents", other.ID)} {
		if got := names(path); strings.Contains(got, "db-reviewer") {
			t.Fatalf("%s leaks the helper: %s", path, got)
		}
	}
	// the project's row beats the farm's row, which beats the built-in
	e.call("PUT", "/api/agents/researcher", dto.AgentInput{Description: "Farm researcher", Instructions: "farm text", Tools: []string{"Read"}}, 200, nil)
	e.call("PUT", base+"/researcher", dto.AgentInput{Description: "Project researcher", Instructions: "project text", Tools: []string{"Read"}}, 200, nil)
	var l []dto.Agent
	e.call("GET", base, nil, 200, &l)
	for _, a := range l {
		if a.Name == "researcher" && (a.Source != "project" || a.Replaces != "farm" || a.Instructions != "project text") {
			t.Fatalf("project researcher %+v", a)
		}
	}
	e.call("GET", "/api/agents", nil, 200, &l)
	for _, a := range l {
		if a.Name == "researcher" && (a.Source != "farm" || a.Instructions != "farm text") {
			t.Fatalf("farm researcher %+v", a)
		}
	}
	// reset of the project row returns to the farm row; deleting a project helper is allowed even when a pipeline names a farm helper of that name
	e.call("DELETE", base+"/researcher", nil, 204, nil)
	e.call("GET", base, nil, 200, &l)
	for _, a := range l {
		if a.Name == "researcher" && a.Source != "farm" {
			t.Fatalf("after reset %+v", a)
		}
	}
	// a project that does not exist
	if r := e.browser("GET", "/api/projects/999/agents", nil); r.StatusCode != 404 {
		t.Fatalf("%d", r.StatusCode)
	}
	// a helper cannot be named like a role
	if r := e.browser("PUT", base+"/Planner", in); r.StatusCode != 400 {
		t.Fatalf("role name: %d", r.StatusCode)
	}
}

func TestAddedHelperLimitPerScope(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	in := dto.AgentInput{Description: "d", Instructions: "x", Tools: []string{"Read"}}
	for i := 0; i < 50; i++ {
		e.call("PUT", fmt.Sprintf("/api/agents/helper-%d", i), in, 200, nil)
	}
	r := e.browser("PUT", "/api/agents/helper-50", in)
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), "at most 50 helpers") {
		t.Fatalf("%d %s", r.StatusCode, r.Body)
	}
	// changing one that exists, or a built-in, still works
	e.call("PUT", "/api/agents/helper-3", in, 200, nil)
	e.call("PUT", "/api/agents/adviser", in, 200, nil)
	// another scope has its own 50
	proj := s1Project(e, "shop")
	e.call("PUT", fmt.Sprintf("/api/projects/%d/agents/helper-0", proj.ID), in, 200, nil)
}

// Round 3: only what differs from the level below is stored, so a field the user
// did not touch keeps following it.
// What the form sends must come back out of the agent's own file.
func TestAgentTextsAreReadable(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	r := e.browser("PUT", "/api/agents/db", dto.AgentInput{Title: "a\u200bb", Description: "d\u202e", Instructions: "x\x00y"})
	for _, want := range []string{"(U+200B) in the title. Remove it.", "(U+202E) in the description. Remove it.", "(U+0000) in the instructions. Remove it."} {
		if r.StatusCode != 400 || !strings.Contains(string(r.Body), "There is a hidden character "+want) {
			t.Errorf("want %q: %d %s", want, r.StatusCode, r.Body)
		}
	}
	// Windows line ends are line ends
	var a dto.Agent
	e.call("PUT", "/api/agents/db", dto.AgentInput{Title: "DB", Description: "d", Instructions: "one\r\ntwo\r\n"}, 200, &a)
	if a.Instructions != "one\ntwo" || !strings.HasSuffix(a.MD, "\n\none\ntwo\n") {
		t.Errorf("%q\n%s", a.Instructions, a.MD)
	}
}

func TestAgentsAreStoredFieldByField(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	base := fmt.Sprintf("/api/projects/%d/agents", proj.ID)
	var list []dto.Agent
	e.call("GET", "/api/agents", nil, 200, &list)
	coder := list[1]
	// the form sends every value; only the text is new
	full := dto.AgentInput{Title: coder.Title, Description: coder.Description, Model: coder.Model, Effort: coder.Effort, CodexModel: coder.CodexModel, CodexEffort: coder.CodexEffort,
		Tools: coder.Tools, Files: coder.Files, Receives: &coder.Receives, Asks: coder.Asks, Instructions: "My text."}
	var a dto.Agent
	e.call("PUT", "/api/agents/coder", full, 200, &a)
	if strings.Join(a.Changed, ",") != "instructions" || a.Source != "farm" {
		t.Fatalf("%+v", a)
	}
	row, err := e.k.St.Q().AgentByName(e.k.Ctx, nil, "coder")
	if err != nil || row.Model != "" || row.Title != "" || row.Receives != nil || row.Files != "" || row.Instructions != "My text." {
		t.Fatalf("stored %+v %v", row, err)
	}
	// the project changes one field and follows the farm in the others
	e.call("PUT", base+"/coder", dto.AgentInput{Model: "claude-opus-5-6", Receives: &[]string{}}, 200, &a)
	if a.Source != "project" || a.Instructions != "My text." || strings.Join(a.Changed, ",") != "model,receives" || len(a.Receives) != 0 {
		t.Fatalf("%+v", a)
	}
	e.call("PUT", "/api/agents/coder", dto.AgentInput{Instructions: "Newer text."}, 200, nil)
	e.call("GET", base, nil, 200, &list)
	if c := list[1]; c.Instructions != "Newer text." || c.Model != "claude-opus-5-6" {
		t.Fatalf("%+v", c)
	}
	e.call("GET", "/api/agents", nil, 200, &list)
	if c := list[1]; strings.Join(c.ChangedIn, ",") != "shop" {
		t.Fatalf("changed in %v", c.ChangedIn)
	}
	// saving what the level below says leaves no version behind
	e.call("PUT", base+"/coder", dto.AgentInput{Instructions: "Newer text."}, 200, &a)
	if a.Source != "farm" {
		t.Fatalf("%+v", a)
	}
	if r := e.browser("DELETE", base+"/coder", nil); r.StatusCode != 404 {
		t.Fatalf("nothing to reset: %d %s", r.StatusCode, r.Body)
	}

	// a component of the farm: used by a pipeline, changed by a project, then deleted with that version
	in := dto.AgentInput{Kind: "component", StepType: "agent", Title: "Coder 2.0", Description: "Tests first.", Instructions: "Write the test first."}
	r := e.browser("PUT", base+"/coder-2", in)
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), "Add components on the Agents page. A project can change them or switch them off.") {
		t.Fatalf("a project adds helpers only: %d %s", r.StatusCode, r.Body)
	}
	e.call("PUT", "/api/agents/coder-2", in, 200, &a)
	if a.Kind != "component" || a.StepType != "agent" || a.Files != "keep" || a.Asks != "never" || a.Model != "claude-sonnet-5-6" || !strings.Contains(a.MD, "component: agent") {
		t.Fatalf("%+v", a)
	}
	e.call("PUT", base+"/coder-2", dto.AgentInput{Effort: "high"}, 200, &a)
	var p dto.Pipeline
	e.call("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Mine\nsteps:\n  - {id: code, type: agent, component: coder-2, profile: claude}\n  - {id: pr, type: pull_request}\n"}, 201, &p)
	if len(p.Warnings) != 1 || p.Warnings[0].Code != "push_without_approval" || p.Warnings[0].Line != 4 {
		t.Fatalf("warnings %+v", p.Warnings)
	}
	if r := e.browser("DELETE", "/api/agents/coder-2", nil); r.StatusCode != 409 || errorCode(r) != "in_use" || !strings.Contains(string(r.Body), "The component coder-2 is used by the pipeline Mine.") {
		t.Fatalf("%d %s", r.StatusCode, r.Body)
	}
	e.call("DELETE", fmt.Sprintf("/api/pipelines/%d", p.ID), nil, 204, nil)
	e.call("DELETE", "/api/agents/coder-2", nil, 204, nil)
	e.call("GET", base, nil, 200, &list)
	for _, a := range list {
		if a.Name == "coder-2" {
			t.Fatalf("a version of the project lives on: %+v", a)
		}
	}
}

// Round 3: names the farm does not have are errors of validate and edit too, with
// their line, step and field.
func TestValidateNamesUnknownAgentsWithTheirLine(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	y := "name: T\ndescription: One line.\nsteps:\n  - id: code\n    type: agent\n    component: nobody\n    profile: claude\n  - {id: review, type: reviewer, profile: claude, component: adviser, subagents: [ghost]}\n"
	var v dto.ValidateResponse
	e.call("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: y}, 200, &v)
	var got []string
	for _, x := range v.Errors {
		got = append(got, fmt.Sprintf("%d %s %s", x.Line, x.Step, x.Field))
	}
	if v.OK || strings.Join(got, ", ") != "6 code component, 8 review component, 8 review subagents" || v.Spec == nil || v.Spec.Description != "One line." || v.Warnings == nil {
		t.Fatalf("%v %+v", got, v)
	}
	want := *v.Spec
	want.Steps[0].Component = ""
	var ed dto.EditResponse
	e.call("POST", "/api/pipelines/edit", dto.EditRequest{YAML: y, Spec: want}, 200, &ed)
	if ed.OK || strings.Contains(ed.YAML, "nobody") || len(ed.Errors) != 2 || ed.Errors[0].Line != 7 {
		t.Fatalf("%+v", ed)
	}
	if r := e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: y}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "Line 6: The component nobody does not exist.") {
		t.Fatalf("%d %s", r.StatusCode, r.Body)
	}
}

// Round 3: the preview takes the pipeline and, from an open editor, a draft.
func TestPromptPreviewUsesTheComponentAndTheDraft(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	text := func(pv dto.PromptPreview) string {
		s := ""
		for _, p := range pv.Parts {
			s += p.Text
		}
		return s
	}
	spec := pipeline.Spec{Steps: []pipeline.Step{{ID: "plan", Type: "plan", Profile: "claude"}, {ID: "write", Type: "agent", Component: "analyst", Profile: "codex"}}}
	var pv dto.PromptPreview
	e.call("POST", "/api/prompts/preview", dto.PromptPreviewRequest{Pipeline: spec, StepID: "write"}, 200, &pv)
	if s := text(pv); !strings.Contains(s, "You are answering a question, not changing the project.") || !strings.Contains(s, "(the plan)") || pv.Model != "gpt-6.2-sol" || pv.Effort != "high" {
		t.Fatalf("%q %q\n%s", pv.Model, pv.Effort, s)
	}
	e.call("POST", "/api/prompts/preview", dto.PromptPreviewRequest{Pipeline: spec, StepID: "write", Draft: &dto.AgentInput{Instructions: "Not saved yet.", CodexEffort: "low"}}, 200, &pv)
	if s := text(pv); !strings.Contains(s, "Not saved yet.") || pv.Model != "gpt-6.2-sol" || pv.Effort != "low" {
		t.Fatalf("draft: %q %q\n%s", pv.Model, pv.Effort, s)
	}
	if r := e.browser("POST", "/api/prompts/preview", dto.PromptPreviewRequest{Pipeline: spec, StepID: "nope"}); r.StatusCode != 400 {
		t.Fatalf("unknown step: %d", r.StatusCode)
	}
	spec.Steps[1].Component = "ghost"
	if r := e.browser("POST", "/api/prompts/preview", dto.PromptPreviewRequest{Pipeline: spec, StepID: "write"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "The component ghost does not exist") {
		t.Fatalf("unknown component: %d %s", r.StatusCode, r.Body)
	}
}
