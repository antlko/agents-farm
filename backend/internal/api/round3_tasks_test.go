package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

// kitTask starts a task of the project with a pipeline text.
func kitTask(e *env, proj dto.Project, steps string) int64 {
	e.t.Helper()
	p, err := e.k.St.Q().ProjectByID(e.k.Ctx, proj.ID)
	e.k.Must(err)
	r, err := e.k.St.Q().RepositoryByID(e.k.Ctx, proj.Repositories[0].ID)
	e.k.Must(err)
	return e.k.Task(p, r, e.k.Spec("name: T\nsteps:\n"+steps), nil).ID
}

const (
	stCode     = "  - {id: code, type: agent, name: Code, profile: claude}\n"
	stResearch = "  - {id: research, type: agent, name: Research, component: analyst, profile: claude}\n"
	stTest     = "  - {id: test, type: check, name: Tests, run: make test}\n"
	stApprove  = "  - {id: ok, type: approval, name: Approve}\n"
	stPR       = "  - {id: pr, type: pull_request, name: Pull request}\n"
	stPlan     = "  - {id: plan, type: plan, name: Plan, profile: claude}\n"
)

// The table "The result of a completed task" of the specification.
func TestTheResultOfACompletedTask(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	w := e.k.Worker("vm", 4, nil)
	for _, c := range []struct {
		name, steps     string
		passes          int
		stage, subtitle string
		patch           bool
		actions         string
	}{
		{"pushed", stCode + stPR, 2, "All steps passed", "Branch pushed", true, ""},
		{"changes, not pushed", stCode + stTest, 2, "All steps passed", "Changes ready, not pushed", true, "send_back"},
		{"a report", stResearch, 1, "Report ready", "Report ready, no code changes", false, "send_back"},
		{"a report, the pull request skipped", stResearch + stTest + stPR, 2, "Report ready", "Report ready, no code changes", false, "send_back"},
		{"a plan", stPlan, 1, "Report ready", "Report ready, no code changes", false, "send_back"},
		{"only a check", stTest, 1, "All steps passed", "All steps passed", false, ""},
	} {
		id := kitTask(e, proj, c.steps)
		for range c.passes {
			e.k.Pass(w, e.k.MustClaim(w))
		}
		d := getTask(e, id)
		if d.Status != "completed" || d.StageLabel != c.stage || d.Subtitle != c.subtitle || strings.Join(d.Actions, ",") != c.actions {
			t.Errorf("%s: %s %q %q %v", c.name, d.Status, d.StageLabel, d.Subtitle, d.Actions)
		}
		r := e.browser("GET", fmt.Sprintf("/api/tasks/%d/patch", id), nil)
		if !c.patch {
			if r.StatusCode != 404 {
				t.Errorf("%s: no changes, no patch: %d", c.name, r.StatusCode)
			}
			continue
		}
		h := r.Header
		if r.StatusCode != 200 || string(r.Body) != testkit.SamplePatch || h.Get("Content-Type") != "text/plain; charset=utf-8" ||
			h.Get("Content-Disposition") != fmt.Sprintf(`attachment; filename="task-%d.patch"`, id) || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %v", c.name, r.StatusCode, h)
		}
	}
	e.mustStatus(e.browser("GET", "/api/tasks/9999/patch", nil), 404)
	if r := e.req(newBrowser(), "GET", "/api/tasks/1/patch", nil, nil); r.StatusCode != 401 {
		t.Errorf("without a session: %d", r.StatusCode)
	}
}

func TestApprovalWithoutChangesAndWhatComesNext(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	w := e.k.Worker("vm", 4, nil)
	for _, c := range []struct{ steps, status, event string }{
		{stCode + stApprove + stPR, "queued", "Approved, the pull request starts"},
		{stPlan + stApprove + stCode, "queued", "Approved, Code starts"},
		{stResearch + stApprove, "completed", "Approved, the task completes"},
		{stResearch + stApprove + stPR, "completed", "Approved, the task completes"},
	} {
		id := kitTask(e, proj, c.steps)
		e.k.Pass(w, e.k.MustClaim(w))
		d := getTask(e, id)
		if d.StageLabel != "Waiting for approval" || strings.Join(d.Actions, ",") != "approve,send_back,cancel" {
			t.Fatalf("%q %v", d.StageLabel, d.Actions)
		}
		sha := ""
		if d.PatchSHA256 != nil {
			sha = *d.PatchSHA256
		}
		e.call("POST", fmt.Sprintf("/api/tasks/%d/approve", id), dto.ApproveRequest{PatchSHA256: sha}, 200, &d)
		said := false
		for _, ev := range d.Events {
			said = said || ev.Text == c.event
		}
		if d.Status != c.status || !said {
			t.Errorf("%s, want %s and %q in %+v", d.Status, c.status, c.event, d.Events)
		}
		if d.Status == "queued" {
			e.k.Must(e.k.F.Cancel(e.k.Ctx, id))
		}
	}
}

func TestTaskDetailNamesComponentsFilesAndEarlierReports(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	w := e.k.Worker("vm", 4, nil)
	e.call("PUT", "/api/agents/coder", dto.AgentInput{Title: "My coder"}, 200, nil)
	id := kitTask(e, proj, stResearch+stCode+"  - {id: look, type: check, name: Look, prompt: Look., profile: claude}\n"+stTest+stApprove)
	a := e.k.MustClaim(w)
	if d := getTask(e, id); d.Subtitle != "Analyst is working" || len(d.EarlierReports) != 0 || d.EarlierReports == nil {
		t.Errorf("%q %v", d.Subtitle, d.EarlierReports)
	}
	report := func(a protocol.Assignment, text string) {
		src := "file"
		req := protocol.ResultRequest{Outcome: "passed", DurationS: 1, Report: &text, ReportSource: &src}
		if a.Workspace == "keep" {
			req.Patch = &protocol.PatchInfo{SHA256: e.k.Upload(a, testkit.SamplePatch), Additions: 2}
		}
		e.k.Must(e.k.Result(w, a, req))
	}
	report(a, "# Found\n## Summary\nA")
	report(e.k.MustClaim(w), "# Done\n## Summary\nB")
	// the analyst may write now: the step that ran keeps what it had
	e.call("PUT", "/api/agents/analyst", dto.AgentInput{Files: "scratch"}, 200, nil)
	d := getTask(e, id)
	var got []string
	for _, s := range d.Steps {
		got = append(got, s.Key+":"+s.Component+":"+s.Files)
	}
	if want := "research:Analyst:read code:My coder:keep look:Tester:scratch test:: ok::"; strings.Join(got, " ") != want {
		t.Errorf("%s\nwant %s", strings.Join(got, " "), want)
	}
	if d.Report == nil || d.Report.StepKey != "code" || len(d.EarlierReports) != 1 || d.EarlierReports[0].StepKey != "research" || d.EarlierReports[0].Title != "Found" {
		t.Errorf("%+v %+v", d.Report, d.EarlierReports)
	}
}

func TestPreviewNamesTheFieldOfEveryProblem(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	e.call("PATCH", "/api/projects/"+pid(proj), map[string]any{"setup_secrets": []string{"NPM_TOKEN"}}, 200, nil)
	step := func(id, typ, component string) pipelineStep {
		return pipelineStep{ID: id, Type: typ, Name: id, Profile: "claude", Component: component}
	}
	req := dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID}
	fields := func(steps ...pipelineStep) string {
		t.Helper()
		req.Pipeline.Name, req.Pipeline.Steps = "T", steps
		var pr dto.PreviewResponse
		e.call("POST", "/api/tasks/preview", req, 200, &pr)
		var out []string
		for _, b := range pr.BlockedSteps {
			if b.Field != "" {
				out = append(out, b.StepID+"."+b.Field)
			}
		}
		return strings.Join(out, " ")
	}
	e.k.Worker("vm", 2, nil)
	// the setup secrets belong to the first step that runs the setup script
	if got := fields(step("look", "agent", "analyst"), step("code", "agent", "")); got != "code.secrets" {
		t.Errorf("%q", got)
	}
	if got := fields(step("look", "agent", "analyst"), step("plan", "plan", "")); got != "" {
		t.Errorf("no step runs the setup script: %q", got)
	}
	if got := fields(step("look", "agent", "nobody")); got != "look.component look.secrets" {
		t.Errorf("%q", got)
	}
	// a rule is a 400 with every field
	req.Pipeline.Steps = []pipelineStep{{ID: "code", Type: "agent", Name: "Code"}, {ID: "look", Type: "check", Name: "Look", Prompt: "Look."}}
	r := e.browser("POST", "/api/tasks/preview", req)
	var bad dto.ErrorBody
	r.JSON(&bad)
	if r.StatusCode != 400 || bad.Fields["steps.code.profile"] == "" || bad.Fields["steps.look.profile"] == "" || bad.Fields["pipeline"] != bad.Message {
		t.Errorf("%d %+v", r.StatusCode, bad)
	}
}

// An offline worker that is too old for a step will not run it when it is back.
func TestPreviewAndQueueTextOfAnOldWorker(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	e.k.Worker("old", 2, func(i *store.WorkerInfo) { i.Revision = 3 })
	id := kitTask(e, proj, stResearch)
	const want = "old must be updated to run this step. The command is on the worker's page."
	check := func(when string) {
		t.Helper()
		if d := getTask(e, id); d.QueueReason == nil || *d.QueueReason != "Waiting: "+want {
			t.Errorf("%s: %v", when, *d.QueueReason)
		}
		var pr dto.PreviewResponse
		e.call("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Pipeline: getTask(e, id).Pipeline}, 200, &pr)
		if pr.State != "blocked" || len(pr.BlockedSteps) != 1 || pr.BlockedSteps[0].Text != "No worker can run Research: "+want {
			t.Errorf("%s: %+v", when, pr)
		}
	}
	check("online")
	e.k.Clock.Advance(2 * e.k.Set.Lease)
	check("offline")
}

func TestAProjectFunctionRunsOnTheChosenWorker(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	e.k.Worker("office", 2, nil)
	pve := e.k.Worker("pve", 2, nil)
	url := fmt.Sprintf("/api/projects/%d/actions/analyse", proj.ID)
	var d dto.TaskDetail
	e.call("POST", url, dto.ActionStart{WorkerID: &pve.ID}, 201, &d)
	if d.WorkerPin == nil || d.WorkerPin.Name != "pve" {
		t.Fatalf("%+v", d.WorkerPin)
	}
	e.k.Must(e.k.F.Cancel(e.k.Ctx, d.ID))
	e.call("PATCH", "/api/projects/"+pid(proj), map[string]any{"all_workers": false, "worker_ids": []int64{}}, 200, nil)
	r := e.browser("POST", url, dto.ActionStart{WorkerID: &pve.ID})
	var bad dto.ErrorBody
	r.JSON(&bad)
	if r.StatusCode != 400 || bad.Fields["worker_id"] != "This project does not use pve. Choose another worker, or allow it in the project settings." {
		t.Errorf("%d %+v", r.StatusCode, bad)
	}
}
