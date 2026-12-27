package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func TestConvertAgentBothWays(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	convert := func(body dto.AgentConvert) dto.AgentConverted {
		t.Helper()
		var out dto.AgentConverted
		e.call("POST", "/api/agents/convert", body, 200, &out)
		if out.Errors == nil || out.Notes == nil || out.OK != (len(out.Errors) == 0) || out.OK != (out.Input != nil) {
			t.Fatalf("%+v", out)
		}
		return out
	}
	// a file with only what it must have: the answer has every value
	src := "---\nname: coder-2\ndescription: Tests first.\ncolor: red\nfarm:\n  component: agent\n---\n\nWrite the test.\n"
	c := convert(dto.AgentConvert{MD: &src})
	if !c.OK || c.Input.Model != "claude-sonnet-5-6" || c.Input.CodexModel != "gpt-6.2-sol" || c.Input.Files != "keep" || c.Input.Asks != "never" ||
		strings.Join(*c.Input.Receives, ",") != "rules,memory,plan,reports" || c.Input.StepType != "agent" || c.Claude != nil || c.Codex != nil {
		t.Fatalf("%+v", c)
	}
	if len(c.Notes) != 1 || !strings.Contains(c.Notes[0], "Line 4: 'color' is ignored") || strings.Contains(c.MD, "color") || !strings.Contains(c.MD, "receives: [rules, memory, plan, reports]") {
		t.Errorf("notes %v\n%s", c.Notes, c.MD)
	}
	// what it gives can be saved, and the form gives the same file back
	e.call("PUT", "/api/agents/coder-2", *c.Input, 200, nil)
	back := convert(dto.AgentConvert{Name: "coder-2", Input: c.Input})
	if !back.OK || back.MD != c.MD {
		t.Errorf("%+v\n%s", back.Errors, back.MD)
	}
	list := getAgents(e, 0)
	if x := agentOf(list, "coder-2"); x.MD != c.MD {
		t.Errorf("the list has the same file:\n%s", x.MD)
	}
	// on the page of an existing agent the name and what it works as are fixed
	other := strings.Replace(strings.Replace(c.MD, "name: coder-2", "name: coder-3", 1), "component: agent", "component: plan", 1)
	if x := convert(dto.AgentConvert{Name: "coder-2", MD: &other}); len(x.Errors) < 2 || x.MD != other || x.Errors[0].Line != 2 || x.Errors[0].Field != "name" {
		t.Errorf("%+v", x.Errors)
	}
	// a new file may not take the name of an agent that exists
	if x := convert(dto.AgentConvert{MD: &c.MD}); len(x.Errors) != 1 || x.Errors[0].Line != 2 || !strings.Contains(x.Errors[0].Message, "already an agent named coder-2") {
		t.Errorf("%+v", x.Errors)
	}
	reserved := strings.Replace(src, "coder-2", "texts", 1)
	if x := convert(dto.AgentConvert{MD: &reserved}); len(x.Errors) != 1 || x.Errors[0].Field != "name" || x.Errors[0].Line != 2 {
		t.Errorf("%+v", x.Errors)
	}
	// every error of the file, by line
	broken := "---\nname: x\ndescription: d\neffort: hi\nhooks: {}\n---\n"
	x := convert(dto.AgentConvert{MD: &broken})
	var lines []int
	for _, er := range x.Errors {
		lines = append(lines, er.Line)
	}
	if fmt.Sprint(lines) != "[4 5 6]" || x.MD != broken {
		t.Errorf("%+v", x.Errors)
	}
	// errors of a form name the field and have no line
	x = convert(dto.AgentConvert{Name: "coder", Input: &dto.AgentInput{Effort: "hi", Model: "gpt-6.2-sol"}})
	if len(x.Errors) != 2 || x.Errors[0].Field != "effort" || x.Errors[1].Field != "model" || x.Errors[0].Line != 0 || x.MD != "" {
		t.Errorf("%+v", x.Errors)
	}
	// the project decides the level below
	e.call("PUT", "/api/agents/coder", dto.AgentInput{Instructions: "The farm's coder.", Files: "scratch"}, 200, nil)
	x = convert(dto.AgentConvert{Name: "coder", ProjectID: proj.ID, Input: &dto.AgentInput{Model: "claude-haiku-5-5"}})
	if !x.OK || x.Input.Instructions != "The farm's coder." || x.Input.Files != "scratch" || x.Input.Model != "claude-haiku-5-5" {
		t.Errorf("%+v %+v", x.Errors, x.Input)
	}
	x = convert(dto.AgentConvert{ProjectID: proj.ID, MD: ptr(strings.Replace(src, "coder-2", "own", 1))})
	if len(x.Errors) != 1 || !strings.Contains(x.Errors[0].Message, "Add components on the Agents page") {
		t.Errorf("%+v", x.Errors)
	}

	// a helper also has what the programs receive
	helper := "---\nname: db\ndescription: Checks SQL.\ntools: Read, Grep\n---\n\nLook at \"\"\" quotes.\n"
	h := convert(dto.AgentConvert{MD: &helper})
	ag, _, _ := agents.Parse(h.MD)
	_, wantClaude := agents.ClaudeFile([]agents.Agent{ag})
	_, wantCodex := agents.CodexFile(ag)
	if !h.OK || h.Claude == nil || h.Claude.Path != "/farm/in/agents.json" || h.Claude.Body != wantClaude || h.Codex == nil ||
		h.Codex.Path != "/farm/home/.codex/agents/db.toml" || h.Codex.Body != wantCodex || len(h.Codex.Notes) != 2 {
		t.Fatalf("%+v %+v", h.Claude, h.Codex)
	}
	all := strings.Replace(helper, "tools: Read, Grep\n", "", 1)
	if h = convert(dto.AgentConvert{MD: &all}); len(h.Codex.Notes) != 1 || len(h.Input.Tools) != 0 {
		t.Errorf("%+v", h.Codex.Notes)
	}

	for _, body := range []dto.AgentConvert{{}, {MD: &src, Input: &dto.AgentInput{}}, {MD: &src, ProjectID: 999}} {
		if r := e.browser("POST", "/api/agents/convert", body); r.StatusCode != 400 {
			t.Errorf("%+v: %d", body, r.StatusCode)
		}
	}
	if n, _ := e.k.St.Q().CountAgents(e.k.Ctx, nil); n != 2 {
		t.Errorf("converting saves nothing: %d rows", n)
	}
}

// A new agent has no name, description or text at first. The page (web-ui/src/lib/agentSync.ts) sends
// "not-written-yet" for each of them and takes it out of the file again, so each must stand on a line of
// its own in the answer.
func TestConvertAcceptsWhatThePageOfANewAgentSends(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	const standIn = "not-written-yet"
	for _, c := range []struct {
		in   dto.AgentInput
		want string
	}{
		{dto.AgentInput{Kind: "component", StepType: "agent", Model: "claude-sonnet-5-6", Effort: "medium", CodexModel: "gpt-6.2-sol", CodexEffort: "medium",
			Tools: []string{}, Files: "keep", Receives: &[]string{"rules", "memory", "plan", "reports"}, Asks: "never"},
			"---\nname:\ndescription:\nmodel: claude-sonnet-5-6\neffort: medium\nfarm:\n  title:\n  component: agent\n  files: keep\n" +
				"  receives: [rules, memory, plan, reports]\n  asks: never\n  codex: {model: gpt-6.2-sol, effort: medium}\n---\n\n"},
		{dto.AgentInput{Kind: "helper", Model: "claude-sonnet-5-6", Effort: "medium", CodexModel: "gpt-6.2-sol", CodexEffort: "medium", Tools: []string{}, Receives: &[]string{}},
			"---\nname:\ndescription:\nmodel: claude-sonnet-5-6\neffort: medium\nfarm:\n  title:\n  codex: {model: gpt-6.2-sol, effort: medium}\n---\n\n"},
	} {
		in := c.in
		in.Description, in.Instructions = standIn, standIn
		var out dto.AgentConverted
		e.call("POST", "/api/agents/convert", dto.AgentConvert{Name: standIn, Input: &in}, 200, &out)
		if !out.OK || out.Input == nil {
			t.Fatalf("%s: %+v", in.Kind, out.Errors)
		}
		// the same replacements as withoutStandIns of the page
		md := strings.Replace(out.MD, "\nname: "+standIn+"\n", "\nname:\n", 1)
		md = strings.Replace(md, "\n  title: "+standIn+"\n", "\n  title:\n", 1)
		md = strings.Replace(md, "\ndescription: "+standIn+"\n", "\ndescription:\n", 1)
		md = strings.TrimSuffix(md, standIn+"\n")
		if md != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", in.Kind, md, c.want)
		}
		// a title that is written stays, also while there is no name
		in.Title = "Coder: 2.0"
		e.call("POST", "/api/agents/convert", dto.AgentConvert{Name: standIn, Input: &in}, 200, &out)
		if !out.OK || !strings.Contains(out.MD, "\n  title: 'Coder: 2.0'\n") || !strings.Contains(out.MD, "\nname: "+standIn+"\n") {
			t.Errorf("%+v\n%s", out.Errors, out.MD)
		}
	}
	// a new agent written as a file: the page reads the name from the line `name:` of the answer
	src := "---\nname: \"db-2\"\ndescription: d\n---\n\nx\n"
	var out dto.AgentConverted
	e.call("POST", "/api/agents/convert", dto.AgentConvert{MD: &src}, 200, &out)
	if !out.OK || !strings.Contains(out.MD, "\nname: db-2\n") {
		t.Errorf("%+v\n%s", out.Errors, out.MD)
	}
}

func TestAgentsAreSwitchedOffInOneProject(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	shop, other := s1Project(e, "shop"), s1Project(e, "other")
	url := fmt.Sprintf("/api/projects/%d/agents/reviewer/enabled", shop.ID)
	var a dto.Agent
	for range 2 {
		e.call("PUT", url, dto.AgentEnabled{Enabled: false}, 200, &a)
	}
	if a.Name != "reviewer" || a.Enabled {
		t.Fatalf("%+v", a)
	}
	if agentOf(getAgents(e, shop.ID), "reviewer").Enabled || !agentOf(getAgents(e, other.ID), "reviewer").Enabled {
		t.Error("the switch belongs to one project")
	}
	farm := agentOf(getAgents(e, 0), "reviewer")
	if !farm.Enabled || strings.Join(farm.ChangedIn, ",") != "shop" {
		t.Errorf("%+v", farm)
	}
	r := e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: shop.ID, RepositoryID: shop.Repositories[0].ID, Description: "d", PipelineName: "Default"})
	var bad dto.ErrorBody
	r.JSON(&bad)
	if r.StatusCode != 400 || !strings.HasPrefix(bad.Fields["steps.review.component"], "Reviewer is switched off in this project.") {
		t.Errorf("%d %+v", r.StatusCode, bad)
	}
	e.call("PUT", url, dto.AgentEnabled{Enabled: true}, 200, &a)
	if !a.Enabled {
		t.Error("on again")
	}
	e.mustStatus(e.browser("PUT", fmt.Sprintf("/api/projects/%d/agents/nobody/enabled", shop.ID), dto.AgentEnabled{}), 404)
	e.mustStatus(e.browser("PUT", "/api/projects/999/agents/reviewer/enabled", dto.AgentEnabled{}), 404)
}

// An agent the farm added goes away with everything the projects hold of it.
func TestDeletingAFarmAgentLeavesNothingInTheProjects(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	in := dto.AgentInput{Kind: "component", StepType: "agent", Description: "d", Instructions: "x"}
	e.call("PUT", "/api/agents/coder-2", in, 200, nil)
	e.call("PUT", fmt.Sprintf("/api/projects/%d/agents/coder-2", proj.ID), dto.AgentInput{Instructions: "mine"}, 200, nil)
	e.call("PUT", fmt.Sprintf("/api/projects/%d/agents/coder-2/enabled", proj.ID), dto.AgentEnabled{}, 200, nil)
	e.call("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Two\nsteps:\n  - {id: code, type: agent, component: coder-2, profile: claude}\n"}, 201, nil)
	if r := e.browser("DELETE", "/api/agents/coder-2", nil); r.StatusCode != 409 || !strings.Contains(string(r.Body), "used by the pipeline Two") {
		t.Fatalf("%d %s", r.StatusCode, r.Body)
	}
	_, err := e.k.Pool.Exec(e.k.Ctx, `DELETE FROM pipelines WHERE name='Two'`)
	e.k.Must(err)
	e.mustStatus(e.browser("DELETE", "/api/agents/coder-2", nil), 204)
	var rows []store.AgentRow
	if rows, err = e.k.St.Q().AgentRows(e.k.Ctx, &proj.ID); err != nil || len(rows) != 0 {
		t.Errorf("%v %+v", err, rows)
	}
	if off, _ := e.k.St.Q().AgentsOff(e.k.Ctx, proj.ID); len(off) != 0 {
		t.Errorf("%v", off)
	}
}

// getAgents lists the agents of a project (0 = the farm).
func getAgents(e *env, project int64) []dto.Agent {
	e.t.Helper()
	path := "/api/agents"
	if project != 0 {
		path = fmt.Sprintf("/api/projects/%d/agents", project)
	}
	var list []dto.Agent
	e.call("GET", path, nil, 200, &list)
	return list
}

func agentOf(list []dto.Agent, name string) dto.Agent {
	for _, a := range list {
		if a.Name == name {
			return a
		}
	}
	return dto.Agent{}
}

// A suggested helper without a tool list may use every tool of the step; the card
// says so (an empty list). A list in which nothing is known never widens the rights.
func TestASuggestedHelperWithoutToolsGetsEveryTool(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	_, open := setupRun(e, n, proj,
		protocol.Proposal{Kind: "agent", Name: "free", Body: "Do it.", Description: "d", Tools: []string{}},
		protocol.Proposal{Kind: "agent", Name: "typo", Body: "Do it.", Description: "d", Tools: []string{"Raed"}},
		protocol.Proposal{Kind: "agent", Name: "file", Path: ".claude/agents/file.md", Body: "---\nname: file\ndescription: d\n---\nDo it.\n", Tools: []string{"Read"}})
	for name, want := range map[string]string{"free": "", "typo": "Read,Grep,Glob", "file": ""} {
		p := proposalOf(open, "agent", name)
		if strings.Join(p.Meta.Tools, ",") != want {
			t.Errorf("the card of %s: %+v", name, p.Meta)
		}
		e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", p.ID), nil, 200, nil)
		if got := strings.Join(agentOf(getAgents(e, proj.ID), name).Tools, ","); got != want {
			t.Errorf("%s has %q, want %q", name, got, want)
		}
	}
}

// A helper file from the repository whose tool list cannot be read, or names no
// tool, gets the read-only list: a mistake never widens what the helper may do. The
// card shows what approving gives.
func TestASuggestedHelperFileNeverGetsMoreThanItsToolList(t *testing.T) {
	const readOnly = "Read,Grep,Glob"
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	cases := []struct{ name, header, want string }{
		{"comment", "tools:\n  # only reading\n  - Read", "Read"},
		{"blank", "tools:\n\n  - Read\n  - Bash", "Read,Bash"},
		{"quoted", "\"tools\": [Read]", "Read"},
		{"empty", "tools:", readOnly},
		{"nothing", "tools: []", readOnly},
		{"twice", "tools: Read\ntools: Bash", readOnly},
		{"none", "model: claude-haiku-5-5", ""},
		{"long", "description: |\n  " + strings.Repeat("Many words. ", 60) + "\ntools: Read", "Read"}, // cut, as the card shows it
		// not YAML, but what Claude Code accepts
		{"colon", "description: Use it when: always\n\"tools\":\n  # only reading\n\n  - Read", "Read"},
		{"colon-none", "description: Use it when: always", ""},
	}
	var in []protocol.Proposal
	for _, c := range cases {
		in = append(in, protocol.Proposal{Kind: "agent", Name: c.name, Path: ".claude/agents/" + c.name + ".md",
			Body: "---\nname: " + c.name + "\n" + c.header + "\n---\nDo it.\n", Tools: []string{"Bash"}, Note: "d"})
	}
	_, open := setupRun(e, n, proj, in...)
	for _, c := range cases {
		p := proposalOf(open, "agent", c.name)
		if got := strings.Join(p.Meta.Tools, ","); got != c.want {
			t.Errorf("the card of %s says %q, want %q", c.name, got, c.want)
		}
		e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", p.ID), nil, 200, nil)
		if got := strings.Join(agentOf(getAgents(e, proj.ID), c.name).Tools, ","); got != c.want {
			t.Errorf("%s has %q, want %q", c.name, got, c.want)
		}
	}
}
