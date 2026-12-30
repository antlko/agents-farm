package api_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/actions"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

const commented = `# the default pipeline
name: Commented
steps:
  # the coder
  - {id: code, type: agent, profile: claude}  # keep me

  # the reviewer
  - id: review
    type: reviewer
    profile: claude   # who reviews
    on_reject: {goto: code, max: 2}

  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

func TestValidateGivesRangesAndEditChangesOnlyTheDifference(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var v dto.ValidateResponse
	e.call("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: commented}, 200, &v)
	if !v.OK || len(v.Ranges) != 4 || v.Ranges[0].ID != "code" || v.Ranges[0].Index != 0 || v.Ranges[0].Start != 5 || v.Ranges[0].End != 5 ||
		v.Ranges[1].ID != "review" || v.Ranges[1].Start != 8 || v.Ranges[1].End != 12-1 {
		t.Fatalf("ranges %+v", v.Ranges)
	}
	// ranges are there when a rule fails, and [] when the steps cannot be read
	e.call("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: "name: X\nsteps:\n  - {id: a, type: agent}\n"}, 200, &v)
	if v.OK || len(v.Ranges) != 1 || v.Ranges[0].ID != "a" || v.Errors == nil {
		t.Fatalf("invalid: %+v", v)
	}
	r := e.mustStatus(e.browser("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: "name: [\n"}), 200)
	if !strings.Contains(string(r.Body), `"ranges":[]`) {
		t.Fatalf("no steps: %s", r.Body)
	}

	// change one field of one step in the form: one line changes, comments stay
	var okv dto.ValidateResponse
	e.call("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: commented}, 200, &okv)
	want := *okv.Spec
	want.Steps = slices.Clone(want.Steps)
	want.Steps[0].Model = "claude-opus-5-6"
	var ed dto.EditResponse
	e.call("POST", "/api/pipelines/edit", dto.EditRequest{YAML: commented, Spec: want}, 200, &ed)
	if !ed.OK || ed.Spec == nil || ed.Spec.Steps[0].Model != "claude-opus-5-6" || ed.Errors == nil || len(ed.Ranges) != 4 {
		t.Fatalf("edit %+v", ed)
	}
	old, now := strings.Split(commented, "\n"), strings.Split(ed.YAML, "\n")
	if len(old) != len(now) {
		t.Fatalf("line count changed:\n%s", ed.YAML)
	}
	changed := 0
	for i := range old {
		if old[i] != now[i] {
			changed++
		}
	}
	if changed != 1 || !strings.Contains(ed.YAML, "# keep me") || !strings.Contains(ed.YAML, "# who reviews") || !strings.Contains(ed.YAML, "# the reviewer") {
		t.Fatalf("one line changes (%d):\n%s", changed, ed.YAML)
	}
	// no change at all: the same text
	e.call("POST", "/api/pipelines/edit", dto.EditRequest{YAML: commented, Spec: *okv.Spec}, 200, &ed)
	if !ed.OK || ed.YAML != commented {
		t.Fatalf("no change: %+v", ed)
	}

	// round 3: a spec that breaks a rule is written, and the answer names the error; a YAML that
	// cannot be read is ok:false with the text as sent and no spec
	bad := *okv.Spec
	bad.Steps = slices.Clone(bad.Steps)
	bad.Steps[0].Type = "teleport"
	e.call("POST", "/api/pipelines/edit", dto.EditRequest{YAML: commented, Spec: bad}, 200, &ed)
	if ed.OK || !strings.Contains(ed.YAML, "type: teleport") || len(ed.Errors) == 0 || ed.Errors[0].Step != bad.Steps[0].ID || ed.Errors[0].Field != "type" ||
		ed.Errors[0].Line == 0 || ed.Spec == nil || ed.Spec.Steps[0].Type != "teleport" || len(ed.Ranges) != len(bad.Steps) {
		t.Fatalf("invalid spec: %+v", ed)
	}
	e.call("POST", "/api/pipelines/edit", dto.EditRequest{YAML: "name: [\n", Spec: want}, 200, &ed)
	if ed.OK || ed.YAML != "name: [\n" || len(ed.Errors) == 0 || ed.Spec != nil || ed.Warnings == nil {
		t.Fatalf("broken yaml: %+v", ed)
	}
	// a YAML the form cannot change is 422 cannot_edit
	flowSteps := "name: Flow\nsteps: [{id: code, type: agent, profile: claude}, {id: approve, type: approval}, {id: pr, type: pull_request}]\n"
	var fs dto.ValidateResponse
	e.call("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: flowSteps}, 200, &fs)
	w2 := *fs.Spec
	w2.Steps = slices.Clone(w2.Steps)
	w2.Steps[0].Model = "claude-opus-5-6"
	rr := e.browser("POST", "/api/pipelines/edit", dto.EditRequest{YAML: flowSteps, Spec: w2})
	if rr.StatusCode != 422 || errorCode(rr) != "cannot_edit" || !strings.Contains(string(rr.Body), "Edit the text instead.") {
		t.Fatalf("cannot edit: %d %s", rr.StatusCode, rr.Body)
	}
	if anon := e.req(newBrowser(), "POST", "/api/pipelines/edit", dto.EditRequest{YAML: commented, Spec: want}, nil); anon.StatusCode != 401 {
		t.Fatalf("anonymous: %d", anon.StatusCode)
	}
}

// previewOf asks for the prompt of a step that is a pipeline of its own.
func previewOf(project int64, st pipeline.Step) dto.PromptPreviewRequest {
	return dto.PromptPreviewRequest{ProjectID: project, Pipeline: pipeline.Spec{Steps: []pipeline.Step{st}}, StepID: st.ID}
}

func TestPromptPreviewIsBuiltByTheFunctionTheClaimUses(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	step := pipeline.Step{ID: "code", Type: "agent", Profile: "claude", Prompt: "Mind the cache."}
	var pv dto.PromptPreview
	e.call("POST", "/api/prompts/preview", previewOf(proj.ID, step), 200, &pv)
	var sources []string
	total := 0
	for _, p := range pv.Parts {
		sources = append(sources, p.Source)
		total += len(p.Text)
	}
	if total != pv.Bytes || pv.Bytes == 0 || strings.Join(sources[:1], "") != "farm" {
		t.Fatalf("parts %v bytes %d/%d", sources, total, pv.Bytes)
	}
	all := ""
	for _, p := range pv.Parts {
		all += p.Text
	}
	for _, want := range []string{"(the task you write)", "Mind the cache.", "You are the author of this change."} {
		if !strings.Contains(all, want) {
			t.Errorf("preview misses %q", want)
		}
	}
	// the rules, the memory and the offered skills of the project are parts with a link to edit them
	e.call("PATCH", "/api/projects/"+pid(proj), map[string]any{"instructions": "Use tabs."}, 200, nil)
	e.call("PUT", "/api/projects/"+pid(proj)+"/skills/style", dto.SkillInput{Body: "---\nname: style\ndescription: how code looks here\n---\nTabs."}, 200, nil)
	e.call("POST", "/api/prompts/preview", previewOf(proj.ID, step), 200, &pv)
	links := map[string]string{}
	skillsText := ""
	for _, p := range pv.Parts {
		links[p.Source] = p.Link
		if p.Source == "skills" {
			skillsText = p.Text
		}
	}
	if links["rules"] != fmt.Sprintf("/projects/%d/memory", proj.ID) || links["role"] != "/agents/coder" || !strings.Contains(skillsText, "/farm/in/skills/style/SKILL.md: how code looks here") {
		t.Fatalf("links %v\nskills %q", links, skillsText)
	}
	// a changed Coder text shows at once, and the project's own row wins
	e.call("PUT", "/api/agents/coder", dto.AgentInput{Instructions: "Farm coder text."}, 200, nil)
	e.call("PUT", fmt.Sprintf("/api/projects/%d/agents/coder", proj.ID), dto.AgentInput{Instructions: "Project coder text."}, 200, nil)
	e.call("POST", "/api/prompts/preview", previewOf(proj.ID, step), 200, &pv)
	all, role := "", dto.PromptPart{}
	for _, p := range pv.Parts {
		all += p.Text
		if p.Source == "role" {
			role = p
		}
	}
	if !strings.Contains(all, "Project coder text.") || strings.Contains(all, "Farm coder text.") || role.Link != fmt.Sprintf("/projects/%d/agents/coder", proj.ID) {
		t.Fatalf("role %+v", role)
	}
	// no project: the farm's Agents page
	e.call("POST", "/api/prompts/preview", previewOf(0, pipeline.Step{ID: "r", Type: "reviewer", Profile: "claude"}), 200, &pv)
	if len(pv.Parts) == 0 {
		t.Fatal("no parts")
	}
	// a test with a prompt has one; a script test and an approval have none
	e.call("POST", "/api/prompts/preview", previewOf(proj.ID, pipeline.Step{ID: "look", Type: "check", Profile: "claude", Prompt: "Open the site.", Needs: []string{"browser"}}), 200, &pv)
	all = ""
	for _, p := range pv.Parts {
		all += p.Text
	}
	if !strings.Contains(all, "# Your job") || !strings.Contains(all, "playwright-cli") || !strings.Contains(all, "Open the site.") {
		t.Fatalf("tester prompt:\n%s", all)
	}
	for _, st := range []pipeline.Step{{ID: "t", Type: "check", Run: "make test"}, {ID: "a", Type: "approval"}} {
		if r := e.browser("POST", "/api/prompts/preview", previewOf(proj.ID, st)); r.StatusCode != 400 {
			t.Errorf("%s: %d", st.Type, r.StatusCode)
		}
	}
	if r := e.browser("POST", "/api/prompts/preview", previewOf(999, step)); r.StatusCode != 400 {
		t.Fatalf("no project: %d", r.StatusCode)
	}
}

func TestATestThatOnlyReportsShowsInTheApprovalLineAndKeepsScreenshotsOfBothSteps(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	e.call("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Looky\nsteps:\n  - {id: code, type: agent, profile: claude}\n" +
		"  - {id: look, type: check, name: Look at the site, profile: claude, prompt: Open the page and click, blocking: false}\n" +
		"  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}, 201, nil)
	task := s1Task(e, proj, "Looky")
	if d := getTask(e, task.ID); !d.Steps[0].Blocking || d.Steps[1].Blocking || d.Steps[1].FoundProblems {
		t.Fatalf("blocking: %+v", d.Steps)
	}
	code := n.claimOrFail()
	n.started(code, "base123")
	e.mustStatus(n.raw("PUT", stepURL(code, "/artifacts/code.png", ""), pngFile, map[string]string{"Origin": ""}), 204)
	info := n.patch(code, patchV1)
	e.mustStatus(n.result(code, protocol.ResultRequest{Outcome: "passed", DurationS: 5, Patch: &info}), 200)

	look := n.claimOrFail()
	if look.Step.Key != "look" || look.Prompt == "" {
		t.Fatalf("look %+v", look.Step)
	}
	n.started(look, "base123")
	e.mustStatus(n.raw("PUT", stepURL(look, "/artifacts/page.png", ""), pngFile, map[string]string{"Origin": ""}), 204)
	e.mustStatus(n.result(look, protocol.ResultRequest{Outcome: "rejected", DurationS: 6, Review: &protocol.Review{Verdict: "changes", Remarks: "The button does nothing."}}), 200)

	d := getTask(e, task.ID)
	if d.Status != "needs_human" || d.Steps[1].Status != "passed" || !d.Steps[1].FoundProblems || d.Steps[0].FoundProblems || d.Steps[1].Blocking {
		t.Fatalf("task %s steps %+v", d.Status, d.Steps)
	}
	if d.Subtitle != "Look at the site found problems" {
		t.Fatalf("subtitle %q", d.Subtitle)
	}
	var list dto.TaskList
	e.call("GET", "/api/tasks?status=needs_human", nil, 200, &list)
	if len(list.Items) != 1 || list.Items[0].Subtitle != "Look at the site found problems" {
		t.Fatalf("list %+v", list.Items)
	}
	keys := []string{}
	for _, a := range d.Artifacts {
		keys = append(keys, a.StepKey+"/"+a.Name)
	}
	if strings.Join(keys, ",") != "code/code.png,look/page.png" {
		t.Fatalf("artifacts of both steps: %v", keys)
	}
}

func TestOutdatedWorkerIsNotedAndNotGivenWhatItCannotRun(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("old-box")
	e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.2.0", Cores: 8, RAMTotalMB: 16000, Slots: 2, Revision: protocol.MinRevision,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 4}}}), 200)
	n.beat()
	var wk dto.Worker
	e.call("GET", "/api/workers/"+itoa(n.id), nil, 200, &wk)
	if !wk.Outdated || wk.OutdatedText != "An update is available. Until then this worker cannot run tests with a prompt or project functions." || wk.UpdateRequired || wk.Status == "needs_attention" || wk.UpdateCommand != "curl -fsSL "+e.srv.URL+"/install.sh | sh" {
		t.Fatalf("outdated worker %+v", wk)
	}
	var ov dto.Overview
	e.call("GET", "/api/overview", nil, 200, &ov)
	for _, a := range ov.Alerts {
		t.Fatalf("no alert for an outdated worker: %+v", a)
	}

	proj := s1Project(e, "shop")
	// it still gets a normal step ...
	task := s1Task(e, proj, "Quick fix")
	if a := n.claim(); a.Assignment == nil || a.Assignment.Step.Key != "code" {
		t.Fatalf("a revision 2 worker keeps getting normal steps: %+v", a)
	}
	// ... but not a project function, and the queue text says why
	e.call("POST", "/api/tasks/"+itoa(task.ID)+"/cancel", nil, 200, nil)
	var act dto.TaskDetail
	e.call("POST", "/api/projects/"+pid(proj)+"/actions/analyse", dto.ActionStart{RepositoryID: proj.Repositories[0].ID}, 201, &act)
	if c := n.claim(); c.Assignment != nil {
		t.Fatalf("a revision 2 worker was given a project function: %+v", c.Assignment)
	}
	d := getTask(e, act.ID)
	if d.QueueReason == nil || !strings.Contains(*d.QueueReason, "old-box must be updated to run this step.") {
		t.Fatalf("queue reason %v", d.QueueReason)
	}
	// the preview shows a test with a prompt as blocked while no worker is new enough
	var pv dto.PreviewResponse
	spec := pipeline.Spec{Name: "T", Steps: []pipeline.Step{{ID: "code", Type: "agent", Profile: "claude"},
		{ID: "look", Type: "check", Name: "Look", Profile: "claude", Prompt: "Open it."}, {ID: "approve", Type: "approval"}, {ID: "pr", Type: "pull_request"}}}
	e.call("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Pipeline: spec}, 200, &pv)
	if pv.State != "blocked" || len(pv.BlockedSteps) != 1 || pv.BlockedSteps[0].StepID != "look" || !strings.Contains(pv.BlockedSteps[0].Text, "must be updated to run this step") {
		t.Fatalf("preview %+v", pv)
	}
	// a worker with the current revision makes it startable
	e.newWorker("new-box")
	e.call("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Pipeline: spec}, 200, &pv)
	if pv.State == "blocked" {
		t.Fatalf("preview %+v", pv)
	}
}

func TestANewProjectFunctionIsOneRegistryEntry(t *testing.T) {
	old := actions.All
	t.Cleanup(func() { actions.All = old })
	actions.All = append(append([]actions.Action{}, old...), actions.Action{ID: "audit", Title: "Audit project", Description: "Reads the code for risks.",
		Button: "Audit", StepName: "Audit", Prompt: "Audit this project.", Model: map[string]string{"claude": "claude-haiku-5-5"}, Effort: "low"})
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	var acts []dto.ProjectAction
	e.call("GET", "/api/projects/"+pid(proj)+"/actions", nil, 200, &acts)
	if len(acts) != 3 || acts[2].ID != "audit" || acts[2].Button != "Audit" {
		t.Fatalf("actions %+v", acts)
	}
	var task dto.TaskDetail
	e.call("POST", "/api/projects/"+pid(proj)+"/actions/audit", dto.ActionStart{}, 201, &task) // one repository: no id needed
	if task.Action != "audit" || task.Title != "Audit project" {
		t.Fatalf("%+v", task.TaskRow)
	}
	a := n.claimOrFail()
	if !a.ReadOnly || a.Model != "claude-haiku-5-5" || a.Effort != "low" || !strings.Contains(a.Prompt, "Audit this project.") || a.Proposals != "project" {
		t.Fatalf("assignment %+v", a)
	}
	if r := e.browser("POST", "/api/projects/"+pid(proj)+"/actions/nothing", dto.ActionStart{}); r.StatusCode != 404 {
		t.Fatalf("unknown function: %d", r.StatusCode)
	}
}

func TestStartingAProjectFunctionChecksTheForm(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	url := "/api/projects/" + pid(proj) + "/actions/analyse"
	repo := proj.Repositories[0].ID
	for name, in := range map[string]dto.ActionStart{
		"model of another program": {RepositoryID: repo, Profile: "claude", Model: "gpt-6.3-astra"},
		"effort the model lacks":   {RepositoryID: repo, Model: "claude-sonnet-5-6", Effort: "ultra"},
		"long notes":               {RepositoryID: repo, Notes: strings.Repeat("é", 4001)},
		"bad profile":              {RepositoryID: repo, Profile: "no spaces"},
		"foreign repository":       {RepositoryID: 99999},
	} {
		if r := e.browser("POST", url, in); r.StatusCode != 400 {
			t.Errorf("%s: %d %s", name, r.StatusCode, r.Body)
		}
	}
	// Codex has a model of its own (round 3)
	var task dto.TaskDetail
	e.call("POST", url, dto.ActionStart{RepositoryID: repo, Profile: "codex"}, 201, &task)
	if task.Pipeline.Steps[0].Model != "gpt-6.2-sol" || task.Pipeline.Steps[0].Effort != "medium" || task.Pipeline.Steps[0].Profile != "codex" {
		t.Fatalf("codex step %+v", task.Pipeline.Steps[0])
	}
	var done dto.TaskDetail
	e.call("POST", "/api/tasks/"+itoa(task.ID)+"/cancel", nil, 200, &done)
	e.call("POST", url, dto.ActionStart{RepositoryID: repo}, 201, &task)
	if s := task.Pipeline.Steps[0]; s.Model != "claude-sonnet-5-6" || s.Effort != "medium" {
		t.Fatalf("claude step %+v", s)
	}
}

// Round 3: a worker of round 2 gets a note of its own, and keeps its tests and functions.
func TestRevision3WorkerIsNoted(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	hello := func(revision int) dto.Worker {
		n := e.newWorker(fmt.Sprintf("box-%d", revision))
		e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.3.0", Cores: 8, RAMTotalMB: 16000, Slots: 2, Revision: revision,
			Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 4}}}), 200)
		n.beat()
		var wk dto.Worker
		e.call("GET", "/api/workers/"+itoa(n.id), nil, 200, &wk)
		return wk
	}
	if wk := hello(3); !wk.Outdated || wk.UpdateRequired || wk.OutdatedText != "An update is available. Until then this worker does not run steps with special file rights, such as Research." {
		t.Errorf("revision 3: %+v", wk)
	}
	// every newer revision names what it lacks, and not something it can do
	for rev, want := range map[int]string{6: "local models cannot be added", 7: "steps that use services", 8: "steps that use services", 9: "a secret of the project", 10: "an effort for its own local model"} {
		if wk := hello(rev); !wk.Outdated || !strings.Contains(wk.OutdatedText, want) {
			t.Errorf("revision %d: %q", rev, wk.OutdatedText)
		}
	}
	if wk := hello(protocol.Revision); wk.Outdated || wk.OutdatedText != "" {
		t.Errorf("newest: %+v", wk)
	}
}
