package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func pid(p dto.Project) string { return itoa(p.ID) }

func TestMemoryFactsAreChecked_SearchedAndStayInTheirProject(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj, other := s1Project(e, "shop"), s1Project(e, "other")
	base := "/api/projects/" + pid(proj)

	var f dto.Fact
	e.call("POST", base+"/facts", dto.FactInput{Body: "  Migrations run with make migrate.  "}, 201, &f)
	if f.Body != "Migrations run with make migrate." || f.Task != nil || f.ID == 0 {
		t.Fatalf("fact %+v", f)
	}
	var second dto.Fact
	e.call("POST", base+"/facts", dto.FactInput{Body: "The tests are started with make test inside a container."}, 201, &second)

	for name, body := range map[string]string{"empty": "   ", "long": strings.Repeat("é", 1001), "hidden": "a\u202eb", "control": "a\x07b"} {
		r := e.browser("POST", base+"/facts", dto.FactInput{Body: body})
		var b dto.ErrorBody
		r.JSON(&b)
		if r.StatusCode != 400 || b.Fields["body"] == "" {
			t.Errorf("%s: %d %s", name, r.StatusCode, r.Body)
		}
	}
	if r := e.browser("POST", base+"/facts", dto.FactInput{Body: strings.Repeat("é", 1000)}); r.StatusCode != 201 {
		t.Errorf("1000 characters are allowed: %d %s", r.StatusCode, r.Body)
	}

	var m dto.Memory
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.FactsTotal != 3 || len(m.Facts) != 3 || m.Facts == nil || m.Summaries == nil || m.Files == nil || m.Rules != "" {
		t.Fatalf("memory %+v", m)
	}
	// word forms: the query is stemmed
	e.call("GET", base+"/memory?q=testing", nil, 200, &m)
	if m.FactsTotal != 1 || m.Facts[0].ID != second.ID {
		t.Fatalf("stemmed search: %+v", m.Facts)
	}
	e.call("GET", base+"/memory?q=migration", nil, 200, &m)
	if m.FactsTotal != 1 || m.Facts[0].ID != f.ID {
		t.Fatalf("english stem: %+v", m.Facts)
	}
	for _, q := range []string{"%27", "a%5C", "%26%3A*", "%F0%9F%98%80", "'%20OR%201%3D1"} { // quote, backslash, & :*, emoji, quote and OR
		if r := e.browser("GET", base+"/memory?q="+q, nil); r.StatusCode != 200 {
			t.Errorf("q=%s: %d %s", q, r.StatusCode, r.Body)
		}
	}
	// a page past the end is empty, not an error
	e.call("GET", base+"/memory?facts_offset=100", nil, 200, &m)
	if len(m.Facts) != 0 || m.FactsTotal != 3 {
		t.Fatalf("offset: %+v", m)
	}

	// edit and delete; another project's id is not found
	e.call("PUT", fmt.Sprintf("%s/facts/%d", base, f.ID), dto.FactInput{Body: "Migrations run with make db."}, 200, &f)
	if f.Body != "Migrations run with make db." {
		t.Fatalf("edited %+v", f)
	}
	otherBase := "/api/projects/" + pid(other)
	if r := e.browser("PUT", fmt.Sprintf("%s/facts/%d", otherBase, f.ID), dto.FactInput{Body: "stolen"}); r.StatusCode != 404 {
		t.Fatalf("put on another project's fact: %d", r.StatusCode)
	}
	if r := e.browser("DELETE", fmt.Sprintf("%s/facts/%d", otherBase, f.ID), nil); r.StatusCode != 404 {
		t.Fatalf("delete on another project's fact: %d", r.StatusCode)
	}
	e.call("GET", otherBase+"/memory", nil, 200, &m)
	if m.FactsTotal != 0 {
		t.Fatalf("another project sees facts: %+v", m.Facts)
	}
	e.call("DELETE", fmt.Sprintf("%s/facts/%d", base, f.ID), nil, 204, nil)
	if r := e.browser("DELETE", fmt.Sprintf("%s/facts/%d", base, f.ID), nil); r.StatusCode != 404 {
		t.Fatalf("second delete: %d", r.StatusCode)
	}
	if r := e.browser("GET", "/api/projects/999/memory", nil); r.StatusCode != 404 {
		t.Fatalf("no project: %d", r.StatusCode)
	}
}

func TestMemorySummariesAndFilesCanBeRemoved(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj, other := s1Project(e, "shop"), s1Project(e, "other")
	base := "/api/projects/" + pid(proj)
	task := s1Task(e, proj, "Default")
	a := n.claimOrFail()
	md := "# The cache is fine\n## Summary\nChecked the cache.\n## Details\nlong"
	e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "passed", DurationS: 5, Report: &md, ReportSource: ptr("file")}), 200)

	var m dto.Memory
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.SummariesTotal != 1 || m.Summaries[0].Task.ID != task.ID || m.Summaries[0].Title != "The cache is fine" || m.Summaries[0].InPrompts || m.Summaries[0].Task.Title == "" {
		t.Fatalf("a report-only task is searchable and not in prompts: %+v", m.Summaries)
	}
	e.call("GET", base+"/memory?q=cache", nil, 200, &m)
	if m.SummariesTotal != 1 {
		t.Fatalf("search: %+v", m.Summaries)
	}
	e.call("DELETE", fmt.Sprintf("%s/summaries/%d", base, task.ID), nil, 204, nil)
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.SummariesTotal != 0 || len(m.Summaries) != 0 {
		t.Fatalf("hidden: %+v", m.Summaries)
	}
	if r := e.browser("DELETE", fmt.Sprintf("/api/projects/%s/summaries/%d", pid(other), task.ID), nil); r.StatusCode != 404 {
		t.Fatalf("another project's task: %d", r.StatusCode)
	}

	ctx := e.k.Ctx
	file, err := e.k.St.Q().UpsertProjectFile(ctx, proj.ID, "AGENTS.md", "# Rules", &task.ID, e.k.Clock.Now())
	e.k.Must(err)
	e.call("GET", base+"/memory", nil, 200, &m)
	if len(m.Files) != 1 || m.Files[0].Path != "AGENTS.md" || m.Files[0].Task == nil || m.Files[0].Task.ID != task.ID {
		t.Fatalf("files %+v", m.Files)
	}
	if r := e.browser("DELETE", fmt.Sprintf("/api/projects/%s/files/%d", pid(other), file.ID), nil); r.StatusCode != 404 {
		t.Fatalf("another project's file: %d", r.StatusCode)
	}
	e.call("DELETE", fmt.Sprintf("%s/files/%d", base, file.ID), nil, 204, nil)
	e.call("GET", base+"/memory", nil, 200, &m)
	if len(m.Files) != 0 {
		t.Fatalf("files %+v", m.Files)
	}
}

func proposalOf(list []dto.Proposal, kind, name string) dto.Proposal {
	for _, p := range list {
		if p.Kind == kind && (name == "" || p.Name == name) {
			return p
		}
	}
	return dto.Proposal{}
}

func TestSetUpProjectSuggestionsAreApprovedOneByOneOrImported(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)

	var acts []dto.ProjectAction
	e.call("GET", base+"/actions", nil, 200, &acts)
	if len(acts) != 2 || acts[0].ID != "setup" || acts[0].Button != "Set up" || acts[1].ID != "analyse" || acts[0].RunningTask != nil || acts[0].LastTask != nil {
		t.Fatalf("actions %+v", acts)
	}
	var task dto.TaskDetail
	e.call("POST", base+"/actions/setup", dto.ActionStart{RepositoryID: proj.Repositories[0].ID, Notes: "Focus on the Go code."}, 201, &task)
	if task.Action != "setup" || task.Title != "Set up project" || task.Status != "queued" || len(task.Steps) != 1 || task.Steps[0].Name != "Study the project" || task.SuggestFacts ||
		!strings.Contains(task.Description, "Focus on the Go code.") {
		t.Fatalf("task %+v", task.TaskRow)
	}
	// a second start while one is active is refused, with the number of the first
	r := e.browser("POST", base+"/actions/setup", dto.ActionStart{RepositoryID: proj.Repositories[0].ID})
	if r.StatusCode != 409 || errorCode(r) != "already_running" || !strings.Contains(string(r.Body), fmt.Sprintf("Set up project is already running: task #%d.", task.ID)) {
		t.Fatalf("second start: %d %s", r.StatusCode, r.Body)
	}
	e.call("GET", base+"/actions", nil, 200, &acts)
	if acts[0].RunningTask == nil || acts[0].RunningTask.ID != task.ID {
		t.Fatalf("running %+v", acts[0])
	}

	a := n.claimOrFail()
	if !a.ReadOnly || a.Proposals != "project" || a.Model != "claude-sonnet-5-6" || a.Effort != "medium" || len(a.Secrets) != 0 || a.SetupCommand != "" ||
		!strings.Contains(a.Prompt, "Prepare this project for coding agents.") || !strings.Contains(a.Prompt, "Focus on the Go code.") {
		t.Fatalf("assignment %+v", a)
	}
	n.started(a, "base123")
	e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "passed", DurationS: 4, Proposals: []protocol.Proposal{
		{Kind: "repo_rules", Path: "AGENTS.md", Body: "# Rules\nUse tabs.", Tools: []string{}},
		{Kind: "repo_rules", Path: "docs/agents/go.md", Body: "Go notes.", Tools: []string{}},
		{Kind: "skill", Name: "go-style", Path: ".claude/skills/go-style/SKILL.md", Body: "---\nname: go-style\ndescription: how Go is written\n---\nUse tabs.", Tools: []string{}},
		{Kind: "skill", Name: "add-migration", Body: "---\nname: add-migration\ndescription: how to add a migration\n---\nRun make migration.", Description: "how to add a migration", Tools: []string{}},
		{Kind: "agent", Name: "reviewer-db", Body: "Review SQL.", Description: "Checks SQL", Tools: []string{"Read", "Grep"}, Model: "claude-haiku-5-5", Effort: "medium", Note: "the project has many queries"},
		{Kind: "rules", Body: "Run make test before you finish.", Note: "short", Tools: []string{}},
		{Kind: "rules", Body: "Second rules text.", Tools: []string{}},
		{Kind: "setup_script", Body: "npm ci", Tools: []string{}},
	}}), 200)

	e.call("GET", "/api/tasks/"+itoa(task.ID), nil, 200, &task)
	if task.Status != "completed" || len(task.Proposals) != 8 {
		t.Fatalf("task %s %d", task.Status, len(task.Proposals))
	}
	var open []dto.Proposal
	e.call("GET", base+"/proposals", nil, 200, &open)
	if len(open) != 8 || open[0].Task.ID != task.ID || open[0].Task.Title != "Set up project" || open[0].Status != "proposed" {
		t.Fatalf("open %+v", open)
	}
	var got dto.Project
	e.call("GET", base, nil, 200, &got)
	if got.OpenProposals != 8 || !got.SuggestFacts || got.FactsInstructionsDefault == "" || got.FactsInstructions != "" {
		t.Fatalf("project %+v", got)
	}
	e.call("GET", base+"/actions", nil, 200, &acts)
	if acts[0].RunningTask != nil || acts[0].LastTask == nil || acts[0].LastTask.ID != task.ID {
		t.Fatalf("after: %+v", acts[0])
	}
	ag := proposalOf(open, "agent", "")
	if ag.Meta.Description != "Checks SQL" || ag.Meta.Model != "claude-haiku-5-5" || strings.Join(ag.Meta.Tools, ",") != "Read,Grep" || ag.Replaces != "" {
		t.Fatalf("agent proposal %+v", ag)
	}

	// an import together takes only unchanged copies of files
	rules1, rules2 := proposalOf(open, "rules", ""), open[6]
	for name, ids := range map[string][]int64{"rules": {rules1.ID}, "written skill": {proposalOf(open, "skill", "add-migration").ID}, "empty": {}, "unknown": {99999}} {
		if r := e.browser("POST", base+"/proposals/import", dto.ProposalImport{IDs: ids}); r.StatusCode != 400 {
			t.Errorf("import of %s: %d %s", name, r.StatusCode, r.Body)
		}
	}
	var imp dto.ProposalImportResult
	e.call("POST", base+"/proposals/import", dto.ProposalImport{IDs: []int64{open[0].ID, open[1].ID, open[2].ID}}, 200, &imp)
	if len(imp.Approved) != 3 || len(imp.Failed) != 0 || imp.Approved[0].Status != "approved" {
		t.Fatalf("import %+v", imp)
	}
	var m dto.Memory
	e.call("GET", base+"/memory", nil, 200, &m)
	if len(m.Files) != 2 || m.Files[0].Path != "AGENTS.md" || m.Files[0].Body != "# Rules\nUse tabs." || m.Files[0].Task.ID != task.ID {
		t.Fatalf("files %+v", m.Files)
	}
	if m.Rules != "" {
		t.Fatalf("an imported rules file is not pasted into the rules: %q", m.Rules)
	}
	var sk dto.Skill
	e.call("GET", base+"/skills/go-style", nil, 200, &sk)
	if sk.Offer || sk.SourcePath != ".claude/skills/go-style/SKILL.md" || sk.SourceTask == nil || sk.SourceTask.ID != task.ID || sk.Description != "how Go is written" {
		t.Fatalf("imported skill %+v", sk)
	}
	// importing again: they are decided
	e.call("POST", base+"/proposals/import", dto.ProposalImport{IDs: []int64{open[0].ID}}, 200, &imp)
	if len(imp.Approved) != 0 || len(imp.Failed) != 1 || imp.Failed[0].ID != open[0].ID {
		t.Fatalf("second import %+v", imp)
	}

	// a skill the agent wrote: edited name and text, offered to every step
	skill := proposalOf(open, "skill", "add-migration")
	var done dto.Proposal
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", skill.ID), dto.ProposalApprove{Name: ptr("migrations"), Body: ptr("---\nname: migrations\ndescription: adding a migration\n---\nRun make migration NAME=x.")}, 200, &done)
	if done.Status != "approved" {
		t.Fatalf("%+v", done)
	}
	e.call("GET", base+"/skills/migrations", nil, 200, &sk)
	if !sk.Offer || sk.SourcePath != "" || sk.Description != "adding a migration" || !strings.Contains(sk.Body, "NAME=x") || sk.SourceTask == nil {
		t.Fatalf("written skill %+v", sk)
	}
	// the helper goes to the project, not the farm
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", ag.ID), nil, 200, &done)
	var agents []dto.Agent
	e.call("GET", base+"/agents", nil, 200, &agents)
	var helper dto.Agent
	for _, a := range agents {
		if a.Name == "reviewer-db" {
			helper = a
		}
	}
	if helper.Source != "project" || helper.Model != "claude-haiku-5-5" || helper.SourceTask == nil || helper.SourceTask.ID != task.ID || helper.Instructions != "Review SQL." || helper.Title != "Reviewer db" {
		t.Fatalf("helper %+v", helper)
	}
	e.call("GET", "/api/agents", nil, 200, &agents)
	for _, a := range agents {
		if a.Name == "reviewer-db" {
			t.Fatalf("the farm got the project's helper")
		}
	}

	// rules are appended, separated by a blank line; a too long result is refused and stays open
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", rules1.ID), nil, 200, &done)
	big := strings.Repeat("x", 20000)
	r = e.browser("POST", fmt.Sprintf("/api/proposals/%d/approve", rules2.ID), dto.ProposalApprove{Body: &big})
	var eb dto.ErrorBody
	r.JSON(&eb)
	if r.StatusCode != 400 || eb.Fields["body"] == "" {
		t.Fatalf("too long: %d %s", r.StatusCode, r.Body)
	}
	e.call("GET", base+"/proposals", nil, 200, &open)
	if proposalOf(open, "rules", "").ID != rules2.ID {
		t.Fatalf("a refused suggestion stays open: %+v", open)
	}
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", rules2.ID), nil, 200, &done)
	e.call("GET", base, nil, 200, &got)
	if got.Instructions != "Run make test before you finish.\n\nSecond rules text." {
		t.Fatalf("rules %q", got.Instructions)
	}
	// approving twice
	r = e.browser("POST", fmt.Sprintf("/api/proposals/%d/approve", rules2.ID), nil)
	if r.StatusCode != 409 || errorCode(r) != "already_decided" {
		t.Fatalf("twice: %d %s", r.StatusCode, r.Body)
	}
	r = e.browser("POST", fmt.Sprintf("/api/proposals/%d/reject", rules2.ID), nil)
	if r.StatusCode != 409 || errorCode(r) != "already_decided" {
		t.Fatalf("reject after approve: %d %s", r.StatusCode, r.Body)
	}
	// the setup script is replaced; reject keeps it out
	script := proposalOf(open, "setup_script", "")
	if script.Replaces != "" && script.Replaces != got.SetupScript {
		t.Fatalf("replaces %q", script.Replaces)
	}
	e.call("POST", fmt.Sprintf("/api/proposals/%d/reject", script.ID), nil, 200, &done)
	if done.Status != "rejected" {
		t.Fatalf("%+v", done)
	}
	e.call("GET", base, nil, 200, &got)
	if got.SetupScript != "" || got.OpenProposals != 0 {
		t.Fatalf("setup %q open %d", got.SetupScript, got.OpenProposals)
	}
	e.call("GET", "/api/tasks/"+itoa(task.ID), nil, 200, &task)
	if proposalOf(task.Proposals, "setup_script", "").Status != "rejected" || proposalOf(task.Proposals, "rules", "").Status != "approved" {
		t.Fatalf("the task page keeps every status: %+v", task.Proposals)
	}
	e.call("GET", base+"/proposals", nil, 200, &open)
	if open == nil || len(open) != 0 {
		t.Fatalf("open %v", open)
	}
}

func TestFactSuggestionsAreSavedUpdatedAndGuardedByTaskState(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)

	run := func(facts ...string) (dto.TaskDetail, protocol.Assignment) {
		task := s1Task(e, proj, "Quick fix")
		a := n.claimOrFail()
		if a.Proposals != "facts" || !strings.Contains(a.Prompt, "/farm/out/facts.json") {
			t.Fatalf("assignment asks for %q", a.Proposals)
		}
		n.started(a, "base123")
		info := n.patch(a, patchV1)
		var props []protocol.Proposal
		for _, f := range facts {
			props = append(props, protocol.Proposal{Kind: "fact", Body: f, Tools: []string{}})
		}
		e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "passed", DurationS: 3, Patch: &info, Proposals: props}), 200)
		return getTask(e, task.ID), a
	}
	t1, _ := run("Migrations run with make migrate; the app does not run them at start.", "Seed data lives in db/seed.sql.")
	if t1.Status != "needs_human" || len(t1.Proposals) != 2 || !t1.SuggestFacts {
		t.Fatalf("task %s %d", t1.Status, len(t1.Proposals))
	}
	// a task that waits for approval shows its suggestions on its own page only
	var open []dto.Proposal
	e.call("GET", base+"/proposals", nil, 200, &open)
	var got dto.Project
	e.call("GET", base, nil, 200, &got)
	if len(open) != 0 || got.OpenProposals != 0 {
		t.Fatalf("not completed yet: %+v %d", open, got.OpenProposals)
	}
	// ... but it can be saved there; an edited text is what is saved
	var done dto.Proposal
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", t1.Proposals[0].ID), dto.ProposalApprove{Body: ptr("Migrations run with make migrate; the app never runs them.")}, 200, &done)
	e.call("POST", fmt.Sprintf("/api/proposals/%d/reject", t1.Proposals[1].ID), nil, 200, &done)
	var m dto.Memory
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.FactsTotal != 1 || m.Facts[0].Body != "Migrations run with make migrate; the app never runs them." || m.Facts[0].Task == nil || m.Facts[0].Task.ID != t1.ID {
		t.Fatalf("facts %+v", m.Facts)
	}
	// a similar fact becomes an update of the first; saving it keeps one fact
	t2, _ := run("Migrations run with make migrate; the app does not run them when it starts.")
	if len(t2.Proposals) != 1 || t2.Proposals[0].Updates == nil || t2.Proposals[0].Updates.ID != m.Facts[0].ID || !strings.Contains(t2.Proposals[0].Updates.Body, "never runs") {
		t.Fatalf("an update: %+v", t2.Proposals)
	}
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", t2.Proposals[0].ID), nil, 200, &done)
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.FactsTotal != 1 || !strings.Contains(m.Facts[0].Body, "does not run them when it starts") || m.Facts[0].Task.ID != t2.ID {
		t.Fatalf("updated %+v", m.Facts)
	}
	// the fact it would correct was deleted meanwhile: it is saved as a new one
	t3, _ := run("Migrations run with make migrate; nothing else starts them.")
	e.call("DELETE", fmt.Sprintf("%s/facts/%d", base, m.Facts[0].ID), nil, 204, nil)
	e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", t3.Proposals[0].ID), nil, 200, &done)
	e.call("GET", base+"/memory", nil, 200, &m)
	if m.FactsTotal != 1 || !strings.Contains(m.Facts[0].Body, "nothing else starts them") {
		t.Fatalf("new fact %+v", m.Facts)
	}

	// a task that is still queued or running cannot have its suggestions saved
	queued := s1Task(e, proj, "Quick fix")
	props, err := e.k.St.Q().InsertProposals(e.k.Ctx, []store.NewProposal{{ProjectID: proj.ID, TaskID: queued.ID, Kind: "fact", Body: "Too early."}}, e.k.Clock.Now())
	e.k.Must(err)
	r := e.browser("POST", fmt.Sprintf("/api/proposals/%d/approve", props[0].ID), nil)
	if r.StatusCode != 409 || errorCode(r) != "wrong_state" {
		t.Fatalf("running task: %d %s", r.StatusCode, r.Body)
	}
	// a suggestion a retry replaced (deleted) answers with the stale message
	r = e.browser("POST", "/api/proposals/987654/approve", nil)
	if r.StatusCode != 404 || !strings.Contains(string(r.Body), "This suggestion was replaced by a newer one.") {
		t.Fatalf("stale: %d %s", r.StatusCode, r.Body)
	}
	// canceling a task deletes its open suggestions
	e.call("POST", "/api/tasks/"+itoa(queued.ID)+"/cancel", nil, 200, nil)
	e.call("GET", "/api/tasks/"+itoa(queued.ID), nil, 200, &t1)
	if len(t1.Proposals) != 0 {
		t.Fatalf("after cancel: %+v", t1.Proposals)
	}
}

// Three tasks suggest facts before any is saved; the first two are identical and
// the third has the same words in another order. Saving them in any order never
// saves an identical fact twice, and the fact with another word order stays.
func TestApprovingAnIdenticalFactSavesItOnlyOnce(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	suggest := func(text string) int64 {
		task := s1Task(e, proj, "Quick fix")
		if _, err := e.k.St.Pool().Exec(e.k.Ctx, `UPDATE tasks SET status='completed' WHERE id=$1`, task.ID); err != nil {
			t.Fatal(err)
		}
		ps, err := e.k.St.Q().InsertProposals(e.k.Ctx, []store.NewProposal{{ProjectID: proj.ID, TaskID: task.ID, Kind: "fact", Body: text}}, e.k.Clock.Now())
		e.k.Must(err)
		return ps[0].ID
	}
	for _, tc := range []struct {
		first, second, third string
		want                 int
	}{
		{"Use tabs, not spaces.", "Use tabs, not spaces.", "Use spaces, not tabs.", 2},
		{"!!! ???", "!!! ???", "!!! ???", 1},
	} {
		ids := []int64{suggest(tc.first), suggest(tc.second), suggest(tc.third)}
		for _, i := range []int{0, 2, 1} {
			e.call("POST", fmt.Sprintf("/api/proposals/%d/approve", ids[i]), nil, 200, nil)
		}
		var m dto.Memory
		e.call("GET", base+"/memory", nil, 200, &m)
		if m.FactsTotal != tc.want {
			t.Errorf("%q: %d facts saved, want %d: %+v", tc.first, m.FactsTotal, tc.want, m.Facts)
		}
		for _, f := range m.Facts {
			e.call("DELETE", fmt.Sprintf("%s/facts/%d", base, f.ID), nil, 204, nil)
		}
	}
}

// U+2028 counts as hidden since round 3. A text stored before must not block the
// other settings of the project.
func TestAnOldFactsTextWithAHiddenCharacterDoesNotBlockTheProject(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	if _, err := e.k.Pool.Exec(e.k.Ctx, "UPDATE projects SET facts_instructions=$1 WHERE id=$2", "a\u2028b", proj.ID); err != nil {
		t.Fatal(err)
	}
	base := "/api/projects/" + pid(proj)
	var got dto.Project
	e.call("PATCH", base, map[string]any{"name": "shop two"}, 200, &got)
	if got.Name != "shop two" {
		t.Fatalf("%+v", got)
	}
	if r := e.browser("PATCH", base, map[string]any{"facts_instructions": "c\u2028d"}); r.StatusCode != 400 {
		t.Fatalf("a new text with it: %d", r.StatusCode)
	}
}

func TestSuggestFactsDefaultAndInstructionsOfAProject(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj)
	var got dto.Project
	e.call("PATCH", base, map[string]any{"suggest_facts": false, "facts_instructions": "Note only commands."}, 200, &got)
	if got.SuggestFacts || got.FactsInstructions != "Note only commands." || got.FactsInstructionsDefault == "" {
		t.Fatalf("%+v", got)
	}
	// a task takes the project's default unless the request says otherwise
	task := s1Task(e, proj, "Quick fix")
	if task.SuggestFacts {
		t.Fatal("the project default is off")
	}
	var on dto.TaskDetail
	e.call("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "d", PipelineName: "Quick fix", SuggestFacts: ptr(true)}, 201, &on)
	if !on.SuggestFacts {
		t.Fatal("the request wins")
	}
	// the project's text is in the prompt
	n := e.newWorker("vm")
	a := n.claimOrFail()
	if a.Proposals != "" || strings.Contains(a.Prompt, "Note only commands.") {
		t.Fatalf("the first task asks for nothing: %q", a.Proposals)
	}
	// the built-in text is stored as empty; too long or hidden text is refused
	e.call("PATCH", base, map[string]any{"facts_instructions": got.FactsInstructionsDefault}, 200, &got)
	if got.FactsInstructions != "" {
		t.Fatalf("stored %q", got.FactsInstructions)
	}
	for _, text := range []string{strings.Repeat("é", 4001), "a\u202eb"} {
		if r := e.browser("PATCH", base, map[string]any{"facts_instructions": text}); r.StatusCode != 400 {
			t.Errorf("%d", r.StatusCode)
		}
	}
	e.call("PATCH", base, map[string]any{"suggest_facts": true}, 200, &got)
	if !got.SuggestFacts {
		t.Fatal("on")
	}
}

func TestSkillOfferAndEditsClearTheImportMark(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	base := "/api/projects/" + pid(proj) + "/skills/"
	var sk dto.Skill
	e.call("PUT", base+"style", dto.SkillInput{Body: "Use tabs."}, 200, &sk)
	if !sk.Offer || sk.SourcePath != "" || sk.SourceTask != nil {
		t.Fatalf("a new skill is offered: %+v", sk)
	}
	e.call("PUT", base+"style", dto.SkillInput{Body: "Use tabs.", Offer: ptr(false)}, 200, &sk)
	if sk.Offer {
		t.Fatalf("%+v", sk)
	}
	e.call("PUT", base+"style", dto.SkillInput{Body: "Use tabs always."}, 200, &sk)
	if sk.Offer || sk.Body != "Use tabs always." {
		t.Fatalf("omitted keeps the stored value: %+v", sk)
	}
	var got dto.Project
	e.call("GET", "/api/projects/"+pid(proj), nil, 200, &got)
	if len(got.Skills) != 1 || got.Skills[0].Offer || got.Skills[0].SourcePath != "" {
		t.Fatalf("%+v", got.Skills)
	}
	// an imported skill that is edited in the farm becomes the farm's own
	_, err := e.k.St.Q().SaveSkill(e.k.Ctx, store.SkillWrite{ProjectID: proj.ID, Name: "imp", Description: "d", Body: "Imported.", SourcePath: ptr(".claude/skills/imp/SKILL.md")}, e.k.Clock.Now())
	e.k.Must(err)
	e.call("PUT", base+"imp", dto.SkillInput{Body: "Imported."}, 200, &sk)
	if sk.SourcePath == "" {
		t.Fatalf("saving it unchanged keeps the mark: %+v", sk)
	}
	e.call("PUT", base+"imp", dto.SkillInput{Body: "Edited."}, 200, &sk)
	if sk.SourcePath != "" {
		t.Fatalf("an edit clears it: %+v", sk)
	}
}
