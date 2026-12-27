package api_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

var pngFile = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 64)...)

func s1Project(e *env, name string) dto.Project {
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: name, AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/" + name}}}), 201).JSON(&proj)
	return proj
}

func s1Task(e *env, proj dto.Project, pipeline string) dto.TaskDetail {
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
		Description: "Investigate the cache", PipelineName: pipeline}), 201).JSON(&task)
	return task
}

// s1Pipeline saves a pipeline: the built-in ones never ask, so a test of a question needs its own.
func s1Pipeline(e *env, yaml string) {
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: yaml}), 201)
}

func getTask(e *env, id int64) dto.TaskDetail {
	var d dto.TaskDetail
	e.mustStatus(e.browser("GET", "/api/tasks/"+itoa(id), nil), 200).JSON(&d)
	return d
}

func TestPlanQuestionsReachTheCardAndAnswersAreChecked(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	s1Pipeline(e, "name: Ask plan\nsteps:\n  - {id: plan, type: plan, profile: claude, asks: once}\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	task := s1Task(e, s1Project(e, "shop"), "Ask plan")
	a := *n.claim().Assignment
	if a.Step.Type != "plan" {
		t.Fatal(a.Step.Type)
	}
	q := "## Which DB?\nI read go.mod.\nOptions:\n- Postgres (recommended)\n- SQLite\n## Which port?\nsome text"
	e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "question", Question: &q, DurationS: 3}), 200)
	d := getTask(e, task.ID)
	if d.Status != "needs_human" || d.Subtitle != "2 questions: Which DB?" || len(d.Questions) != 2 || d.Question == nil || *d.Question != q {
		t.Fatalf("%s %q %+v", d.Status, d.Subtitle, d.Questions)
	}
	if d.Questions[0].Recommended == nil || *d.Questions[0].Recommended != 0 || d.Questions[0].Options[1] != "SQLite" {
		t.Fatalf("%+v", d.Questions[0])
	}
	if strings.Join(d.Actions, ",") != "answer,cancel" {
		t.Fatalf("actions %v", d.Actions)
	}
	url := "/api/tasks/" + itoa(task.ID) + "/answer"
	for _, body := range []string{`{"answers":["Postgres"]}`, `{"answers":["Postgres","  "]}`, `{"answers":[]}`} {
		r := e.browser("POST", url, body)
		if r.StatusCode != 400 || !strings.Contains(string(r.Body), `"answers"`) {
			t.Errorf("%s: %d %s", body, r.StatusCode, r.Body)
		}
	}
	e.mustStatus(e.browser("POST", url, `{"answers":["Postgres","8080"]}`), 200)
	if d := getTask(e, task.ID); d.Status != "queued" {
		t.Fatal(d.Status)
	}
	// the answer reaches the plan step's prompt
	b := *n.claim().Assignment
	if !strings.Contains(b.Prompt, "Question: Which DB?\nAnswer: Postgres") || !strings.Contains(b.Prompt, "Your question was answered") {
		t.Fatalf("prompt: %s", b.Prompt)
	}
}

func TestBlockedTaskShowsItsQuestion(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	s1Pipeline(e, "name: Ask code\nsteps:\n  - {id: code, type: agent, profile: claude, asks: once}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	task := s1Task(e, s1Project(e, "shop"), "Ask code")
	for i := 0; i < 2; i++ {
		a := *n.claim().Assignment
		q := fmt.Sprintf("## Question %d?\nbody", i+1)
		e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "question", Question: &q, DurationS: 1}), 200)
		if i == 0 {
			e.mustStatus(e.browser("POST", "/api/tasks/"+itoa(task.ID)+"/answer", `{"text":"go on"}`), 200)
		}
	}
	d := getTask(e, task.ID)
	if d.Status != "failed" || *d.FailureCode != "blocked" || d.Subtitle != "The agent could not continue: Question 2?" ||
		len(d.Questions) != 1 || d.Questions[0].Title != "Question 2?" || strings.Join(d.Actions, ",") != "send_back,retry" {
		t.Fatalf("%s %q %+v %v", d.Status, d.Subtitle, d.Questions, d.Actions)
	}
	e.mustStatus(e.browser("POST", "/api/tasks/"+itoa(task.ID)+"/send-back", `{"text":"use the default"}`), 200)
	if d := getTask(e, task.ID); d.Status != "queued" || len(d.Questions) != 0 {
		t.Fatalf("%s %+v", d.Status, d.Questions)
	}
}

func TestReportOnlyTaskDetailAndScreenshots(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	task := s1Task(e, s1Project(e, "shop"), "Default")
	a := *n.claim().Assignment
	md := "# The cache is fine\n## Summary\nChecked.\n## Details\nlong"
	e.mustStatus(n.raw("PUT", stepURL(a, "/artifacts/shot.png", ""), pngFile, map[string]string{"Origin": ""}), 204)
	e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "passed", DurationS: 5, Report: &md, ReportSource: ptr("file"), Model: ptr("claude-x")}), 200)
	d := getTask(e, task.ID)
	if d.Status != "completed" || d.Subtitle != "Report ready, no code changes" || d.StageLabel != "Report ready" || d.Branch != nil {
		t.Fatalf("%s %q %q", d.Status, d.Subtitle, d.StageLabel)
	}
	if d.Report == nil || d.Report.Title != "The cache is fine" || d.Report.Body != "## Summary\nChecked." || d.Report.Details != "long" || d.Report.Source != "file" || d.Report.StepKey != "code" || d.Plan != nil {
		t.Fatalf("report %+v", d.Report)
	}
	if got := strings.Join(d.Segments, ","); got != "passed,skipped,skipped,skipped" {
		t.Fatalf("segments %s", got)
	}
	if d.Steps[0].Runs[0].Model == nil || *d.Steps[0].Runs[0].Model != "claude-x" {
		t.Fatalf("run %+v", d.Steps[0].Runs[0])
	}
	if strings.Join(d.Actions, ",") != "send_back" {
		t.Fatalf("actions %v", d.Actions)
	}
	if len(d.Artifacts) != 1 || d.Artifacts[0].Name != "shot.png" || d.Artifacts[0].ContentType != "image/png" || d.Artifacts[0].StepKey != "code" {
		t.Fatalf("artifacts %+v", d.Artifacts)
	}

	// download: type from the database, never sniffed, shown inline
	r := e.mustStatus(e.browser("GET", fmt.Sprintf("/api/tasks/%d/artifacts/%d", task.ID, d.Artifacts[0].ID), nil), 200)
	h := r.Header
	if h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Disposition") != "inline" ||
		h.Get("Cache-Control") != "private" || !bytes.Equal(r.Body, pngFile) {
		t.Fatalf("headers %v", h)
	}
	// another task's id does not reach it, and the route needs a session
	other := s1Task(e, s1Project(e, "other"), "Default")
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/tasks/%d/artifacts/%d", other.ID, d.Artifacts[0].ID), nil), 404)
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/tasks/%d/artifacts/99999", task.ID), nil), 404)
	anon := e.req(newBrowser(), "GET", fmt.Sprintf("/api/tasks/%d/artifacts/%d", task.ID, d.Artifacts[0].ID), nil, nil)
	if anon.StatusCode != 401 {
		t.Fatalf("without a session: %d", anon.StatusCode)
	}
}

func TestPreviewBlocksWhatCreationRefuses(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	e.newWorker("vm")
	proj := s1Project(e, "shop")
	var yamlSpec dto.TaskDetail
	_ = yamlSpec
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Needs\nsteps:\n  - {id: code, type: agent, profile: claude, skills: [style], secrets: [NOPE]}\n" +
		"  - {id: test, type: check}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}), 201)
	var pl []dto.Pipeline
	e.mustStatus(e.browser("GET", "/api/pipelines", nil), 200).JSON(&pl)
	var spec = dto.Pipeline{}
	for _, p := range pl {
		if p.Name == "Needs" {
			spec = p
		}
	}
	var pr dto.PreviewResponse
	e.mustStatus(e.browser("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Pipeline: spec.Spec}), 200).JSON(&pr)
	var texts []string
	for _, b := range pr.BlockedSteps {
		texts = append(texts, b.StepID+": "+b.Text)
	}
	all := strings.Join(texts, "\n")
	if pr.State != "blocked" || !strings.Contains(all, "The step Tests needs a script or a prompt.") || !strings.Contains(all, "NOPE") || !strings.Contains(all, "skill style") {
		t.Fatalf("%s\n%s", pr.State, all)
	}
	// an empty pipeline is a field error, in preview and in creation
	r := e.browser("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID})
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), "Choose a pipeline.") {
		t.Fatalf("preview with no pipeline: %d %s", r.StatusCode, r.Body)
	}
	r = e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "d"})
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), "Choose a pipeline.") {
		t.Fatalf("create with no pipeline: %d %s", r.StatusCode, r.Body)
	}
	// creating with the pipeline names the first problem
	r = e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "d", PipelineName: "Needs"})
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), "needs a script or a prompt") {
		t.Fatalf("create: %d %s", r.StatusCode, r.Body)
	}
}

func TestQueueTextNamesTheBlockingProblem(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	sick := e.newWorker("sick")
	task := s1Task(e, s1Project(e, "shop"), "Default")
	e.mustStatus(sick.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready", Steps: []protocol.RunningStep{},
		Problems: []protocol.Problem{{Code: "docker_down", Message: "Docker is not running.", Blocking: true}}}), 200)
	d := getTask(e, task.ID)
	if d.QueueReason == nil || *d.QueueReason != "Waiting: sick needs attention: Docker is not running." {
		t.Fatalf("%v", d.QueueReason)
	}
}
