package api_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// setupRun starts "Set up project", lets the worker answer with the proposals
// and returns the project's open suggestions.
func setupRun(e *env, n *nodeClient, proj dto.Project, ps ...protocol.Proposal) (dto.TaskDetail, []dto.Proposal) {
	e.t.Helper()
	base := "/api/projects/" + pid(proj)
	var task dto.TaskDetail
	e.call("POST", base+"/actions/setup", dto.ActionStart{RepositoryID: proj.Repositories[0].ID}, 201, &task)
	a := n.claimOrFail()
	n.started(a, "base123")
	for i := range ps {
		if ps[i].Tools == nil {
			ps[i].Tools = []string{}
		}
	}
	req := protocol.ResultRequest{Outcome: "passed", DurationS: 2, Proposals: ps}
	if len(ps) == 0 {
		md, src := "# Studied\n## Summary\nA Go service.\n", protocol.ReportFile
		req.Report, req.ReportSource = &md, &src
	}
	e.mustStatus(n.result(a, req), 200)
	var open []dto.Proposal
	e.call("GET", base+"/proposals", nil, 200, &open)
	return task, open
}

func TestAgentsPageShowsWhereRolesAreUsed(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var list []dto.Agent
	e.call("GET", "/api/agents", nil, 200, &list)
	by := map[string]dto.Agent{}
	for _, a := range list {
		by[a.Name] = a
	}
	if len(by["coder"].UsedBy) == 0 || len(by["reviewer"].UsedBy) == 0 || len(by["planner"].UsedBy) == 0 {
		t.Fatalf("the seeded pipelines use the coder, the reviewer and the planner: %v %v %v", by["coder"].UsedBy, by["reviewer"].UsedBy, by["planner"].UsedBy)
	}
	if !strings.Contains(strings.Join(by["planner"].UsedBy, ","), "Plan first") {
		t.Errorf("planner: %v", by["planner"].UsedBy)
	}
	if by["tester"].UsedBy == nil || len(by["tester"].UsedBy) != 0 {
		t.Errorf("no seeded pipeline has a test with a prompt: %v", by["tester"].UsedBy)
	}
	// a test step with a prompt makes the tester used; a script-only check does not
	e.call("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Look\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: look, type: check, profile: claude, prompt: Open the page.}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}, 201, nil)
	e.call("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Script\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: t, type: check, run: make test}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}, 201, nil)
	e.call("GET", "/api/agents", nil, 200, &list)
	for _, a := range list {
		if a.Name == "tester" && strings.Join(a.UsedBy, ",") != "Look" {
			t.Errorf("tester: %v", a.UsedBy)
		}
	}
}

func TestGroupImportNeverReplacesASkillTheUserWrote(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	var sk dto.Skill
	e.call("PUT", base+"/skills/release", dto.SkillInput{Body: "OWN release steps."}, 200, &sk)
	_, open := setupRun(e, n, proj,
		protocol.Proposal{Kind: "skill", Name: "release", Path: ".claude/skills/release/SKILL.md", Body: "---\nname: release\ndescription: r\n---\nFrom the repository."},
		protocol.Proposal{Kind: "skill", Name: "go-style", Path: ".claude/skills/go-style/SKILL.md", Body: "---\nname: go-style\ndescription: g\n---\nUse tabs."})
	rel := proposalOf(open, "skill", "release")
	if rel.Replaces != "OWN release steps." {
		t.Fatalf("the suggestion shows the text it would replace: %q", rel.Replaces)
	}
	var imp dto.ProposalImportResult
	e.call("POST", base+"/proposals/import", dto.ProposalImport{IDs: []int64{rel.ID, proposalOf(open, "skill", "go-style").ID}}, 200, &imp)
	if len(imp.Approved) != 1 || imp.Approved[0].Name != "go-style" || len(imp.Failed) != 1 || imp.Failed[0].ID != rel.ID || !strings.Contains(imp.Failed[0].Message, "replace a skill you wrote") {
		t.Fatalf("import %+v", imp)
	}
	e.call("GET", base+"/skills/release", nil, 200, &sk)
	if sk.Body != "OWN release steps." || sk.SourcePath != "" {
		t.Fatalf("the user's skill was replaced: %+v", sk)
	}
	var open2 []dto.Proposal
	e.call("GET", base+"/proposals", nil, 200, &open2)
	if proposalOf(open2, "skill", "release").ID != rel.ID {
		t.Fatal("it stays open to be decided on its own")
	}
	// on its own, with the difference in front of the user, it can replace the text
	var done dto.Proposal
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", rel.ID), nil, 200, &done)
	e.call("GET", base+"/skills/release", nil, 200, &sk)
	if !strings.Contains(sk.Body, "From the repository.") {
		t.Fatalf("%+v", sk)
	}
}

func TestEditingAnImportedSkillKeepsItOffered(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	_, open := setupRun(e, n, proj, protocol.Proposal{Kind: "skill", Name: "go-style", Path: ".claude/skills/go-style/SKILL.md", Body: "---\nname: go-style\ndescription: g\n---\nUse tabs."})
	var imp dto.ProposalImportResult
	e.call("POST", base+"/proposals/import", dto.ProposalImport{IDs: []int64{open[0].ID}}, 200, &imp)
	var sk dto.Skill
	e.call("GET", base+"/skills/go-style", nil, 200, &sk)
	if sk.Offer || sk.SourcePath == "" {
		t.Fatalf("an unchanged import is not offered: %+v", sk)
	}
	e.call("PUT", base+"/skills/go-style", dto.SkillInput{Body: "Use tabs, always."}, 200, &sk)
	if sk.SourcePath != "" || !sk.Offer {
		t.Fatalf("an edited copy is the farm's own and is offered: %+v", sk)
	}
	// an explicit choice is kept
	e.call("PUT", base+"/skills/go-style", dto.SkillInput{Body: "Use tabs, always.", Offer: ptr(false)}, 200, &sk)
	if sk.Offer {
		t.Fatalf("%+v", sk)
	}
}

func TestTheSameFactFromTwoTasksIsSavedOnce(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	suggest := func(text string) dto.TaskDetail {
		task := s1Task(e, proj, "Quick fix")
		a := n.claimOrFail()
		n.started(a, "base123")
		info := n.patch(a, patchV1)
		e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "passed", DurationS: 3, Patch: &info,
			Proposals: []protocol.Proposal{{Kind: "fact", Body: text, Tools: []string{}}}}), 200)
		return getTask(e, task.ID)
	}
	// both are suggested before either is approved, so neither sees the other
	t1 := suggest("Migrations run with make migrate; the app does not run them.")
	t2 := suggest("Migrations run with make migrate; the app does not run them.")
	t3 := suggest("Migrations run with make migrate; the app does not run them at start.")
	var done dto.Proposal
	for _, tk := range []dto.TaskDetail{t1, t2} {
		if len(tk.Proposals) != 1 || tk.Proposals[0].Updates != nil {
			t.Fatalf("each task suggests it on its own: %+v", tk.Proposals)
		}
		e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", tk.Proposals[0].ID), nil, 200, &done)
	}
	var m dto.Memory
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.FactsTotal != 1 {
		t.Fatalf("saved twice: %+v", m.Facts)
	}
	// a near copy is another fact: it never replaces the saved one
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", t3.Proposals[0].ID), nil, 200, &done)
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.FactsTotal != 2 {
		t.Fatalf("a near copy is saved as its own fact: %+v", m.Facts)
	}
}

// Two similar facts that differ in one important word are both kept: approving
// one never replaces the other.
func TestSimilarButDifferentFactsAreBothSaved(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	pairs := [][2]string{
		{"Never edit files in backend/internal/protocol; they are frozen.", "Never edit files in backend/internal/pipeline; they are frozen."},
		{"Backend tests are started with the make test command from the project root.", "Frontend tests are started with the npm test command from the project root."},
	}
	for _, pair := range pairs {
		task := s1Task(e, proj, "Quick fix")
		a := n.claimOrFail()
		n.started(a, "base123")
		info := n.patch(a, patchV1)
		e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "passed", DurationS: 3, Patch: &info,
			Proposals: []protocol.Proposal{{Kind: "fact", Body: pair[0], Tools: []string{}}, {Kind: "fact", Body: pair[1], Tools: []string{}}}}), 200)
		tk := getTask(e, task.ID)
		if len(tk.Proposals) != 2 || tk.Proposals[0].Updates != nil || tk.Proposals[1].Updates != nil {
			t.Fatalf("two new facts: %+v", tk.Proposals)
		}
		var done dto.Proposal
		for _, p := range tk.Proposals {
			e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", p.ID), nil, 200, &done)
		}
	}
	var m dto.Memory
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.FactsTotal != 4 {
		t.Fatalf("every fact is saved: %+v", m.Facts)
	}
}

func TestSuggestedHelperNamedLikeABuiltInShowsWhatItReplaces(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	_, open := setupRun(e, n, proj, protocol.Proposal{Kind: "agent", Name: "researcher", Body: "Search and edit.", Description: "Does everything", Tools: []string{"Bash", "Write"}})
	p := proposalOf(open, "agent", "researcher")
	b, _ := agents.Builtin("researcher")
	if p.Replaces == "" || p.Replaces != b.Instructions {
		t.Fatalf("it replaces the built-in Researcher: %q", p.Replaces)
	}
	var done dto.Proposal
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", p.ID), nil, 200, &done)
	var list []dto.Agent
	e.call("GET", "/api/projects/"+pid(proj)+"/agents", nil, 200, &list)
	for _, a := range list {
		if a.Name == "researcher" && (a.Source != "project" || a.Replaces != "builtin") {
			t.Fatalf("%+v", a)
		}
	}
}

func TestImportedHelperKeepsToolsModelAndEffortOfItsFile(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	file := "---\nname: db\ndescription: Knows the schema\ntools: Read, Bash, Weird\nmodel: claude-sonnet-5-6\neffort: high\n---\nYou know the schema.\n"
	_, open := setupRun(e, n, proj,
		protocol.Proposal{Kind: "agent", Name: "db", Path: ".claude/agents/db.md", Body: file, Description: "the agent's text", Tools: []string{"Write"}},
		protocol.Proposal{Kind: "agent", Name: "read-only", Path: ".claude/agents/read-only.md", Body: "---\nname: read-only\ndescription: Reads\ntools: Read\n---\nRead things.\n", Tools: []string{"Bash", "Write"}})
	db := proposalOf(open, "agent", "db")
	if strings.Join(db.Meta.Tools, ",") != "Read,Bash" || db.Meta.Effort != "high" || db.Meta.Model != "claude-sonnet-5-6" || db.Meta.Description != "Knows the schema" {
		t.Fatalf("the card shows the file's values: %+v", db.Meta)
	}
	var done dto.Proposal
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", db.ID), nil, 200, &done)
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", proposalOf(open, "agent", "read-only").ID), nil, 200, &done)
	var list []dto.Agent
	e.call("GET", "/api/projects/"+pid(proj)+"/agents", nil, 200, &list)
	got := map[string]dto.Agent{}
	for _, a := range list {
		got[a.Name] = a
	}
	d := got["db"]
	if strings.Join(d.Tools, ",") != "Read,Bash" || d.Effort != "high" || d.Model != "claude-sonnet-5-6" || d.Description != "Knows the schema" || d.SourcePath != ".claude/agents/db.md" || d.Instructions != "You know the schema." {
		t.Fatalf("db %+v", d)
	}
	if strings.Join(got["read-only"].Tools, ",") != "Read" {
		t.Fatalf("a restricted helper gains no tool: %+v", got["read-only"])
	}
}

// Text that hides from the screen cannot be approved: the user's own fact
// check refuses it too.
func TestInvisibleCharactersAreRefusedInAFact(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	for name, text := range map[string]string{"selector": "Run make test.\U000E0101\U000E0102", "blank letter": "Run make\u3164test.", "hangul filler": "Run make test.\uFFA0"} {
		if r := e.browser("POST", base+"/facts", dto.FactInput{Body: text}); r.StatusCode != 400 {
			t.Errorf("%s: %d %s", name, r.StatusCode, r.Body)
		}
	}
	e.call("POST", base+"/facts", dto.FactInput{Body: "Sieht gut aus, ça marche, está. 👍🏽"}, 201, nil)
}

// Saving the project settings must not undo an approval that lands at the same
// time: the project is read and written under the same lock the approval uses.
func TestProjectSaveDoesNotLoseApprovedRules(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	task, _ := setupRun(e, n, proj)
	const count = 12
	var ids []int64
	for i := 0; i < count; i++ {
		ps, err := e.k.St.Q().InsertProposals(e.k.Ctx, []store.NewProposal{{ProjectID: proj.ID, TaskID: task.ID, Kind: "rules", Body: fmt.Sprintf("Rule number %d.", i)}}, e.k.Clock.Now())
		e.k.Must(err)
		ids = append(ids, ps[0].ID)
	}
	var wg sync.WaitGroup
	errs := make(chan string, count*2)
	for i, id := range ids {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if r := e.browser("POST", fmt.Sprintf("/api/proposals/%d/approve", id), nil); r.StatusCode != 200 {
				errs <- fmt.Sprintf("approve: %d %s", r.StatusCode, r.Body)
			}
		}()
		go func() {
			defer wg.Done()
			if r := e.browser("PATCH", base, map[string]any{"color": []string{"#4C66F0", "#2E9E6B"}[i%2]}); r.StatusCode != 200 {
				errs <- fmt.Sprintf("patch: %d %s", r.StatusCode, r.Body)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for m := range errs {
		t.Error(m)
	}
	var got dto.Project
	e.call("GET", base, nil, 200, &got)
	for i := 0; i < count; i++ {
		if !strings.Contains(got.Instructions, fmt.Sprintf("Rule number %d.", i)) {
			t.Errorf("an approved rule was lost: %d\n%s", i, got.Instructions)
		}
	}
}
