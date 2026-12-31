package api_test

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

func TestPipelinesCRUD(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var list []dto.Pipeline
	e.mustStatus(e.browser("GET", "/api/pipelines", nil), 200).JSON(&list)
	if len(list) != 4 || list[3].Name != "Research" || len(list[3].Spec.Steps) != 1 || !strings.HasPrefix(list[0].Description, "Code, an independent review") || list[0].Warnings == nil || len(list[0].Warnings) != 0 || list[0].Name != "Default" || list[1].Name != "Quick fix" || list[2].Name != "Plan first" ||
		len(list[0].Spec.Steps) != 4 || len(list[1].Spec.Steps) != 3 || len(list[2].Spec.Steps) != 5 || list[0].Version != 1 {
		t.Fatalf("seeds %+v", list)
	}
	// validate reports line numbers; the spec is there whenever the text is readable (round 3)
	var v dto.ValidateResponse
	e.mustStatus(e.browser("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: "name: X\nsteps:\n  - {id: code, type: visual_test}\n"}), 200).JSON(&v)
	last := v.Errors[len(v.Errors)-1]
	if v.OK || v.Spec == nil || v.Spec.Steps[0].Type != "visual_test" || last.Step != "code" || last.Field != "type" || last.Line != 3 || !strings.Contains(last.Message, "is not a step type") {
		t.Fatalf("validate %+v", v)
	}
	v = dto.ValidateResponse{}
	e.mustStatus(e.browser("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: "name: X\nsteps:\n  - {type: agent}\n"}), 200).JSON(&v)
	if v.OK || v.Spec != nil || len(v.Errors) == 0 || v.Warnings == nil || v.Ranges == nil {
		t.Fatalf("a text that cannot be read has no spec: %+v", v)
	}
	e.mustStatus(e.browser("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: list[0].YAML}), 200).JSON(&v)
	if !v.OK || v.Spec == nil || len(v.Errors) != 0 || v.Errors == nil {
		t.Fatalf("validate ok %+v", v)
	}
	// create
	yaml := "name: UI change\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
	var p dto.Pipeline
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: yaml}), 201).JSON(&p)
	if p.Name != "UI change" || p.Version != 1 || len(p.Spec.Steps) != 3 {
		t.Fatalf("created %+v", p)
	}
	if r := e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: yaml}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "already exists") {
		t.Fatalf("duplicate: %d %s", r.StatusCode, r.Body)
	}
	if r := e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Bad\nsteps: []\n"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "Line ") {
		t.Fatalf("invalid: %d %s", r.StatusCode, r.Body)
	}
	// update with versions
	e.mustStatus(e.browser("PUT", fmt.Sprintf("/api/pipelines/%d", p.ID), dto.PipelineUpdate{YAML: strings.Replace(yaml, "UI change", "UI work", 1), Version: 1}), 200).JSON(&p)
	if p.Version != 2 || p.Name != "UI work" {
		t.Fatalf("updated %+v", p)
	}
	if r := e.browser("PUT", fmt.Sprintf("/api/pipelines/%d", p.ID), dto.PipelineUpdate{YAML: yaml, Version: 1}); r.StatusCode != 409 || !strings.Contains(string(r.Body), "version_conflict") {
		t.Fatalf("stale version: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("PUT", "/api/pipelines/9999", dto.PipelineUpdate{YAML: yaml, Version: 1}), 404)
	// existing tasks keep their own copy
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true, DefaultPipelineID: &list[0].ID,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/b"}}}), 201).JSON(&proj)
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "x", PipelineName: "Quick fix"}), 201).JSON(&task)
	quick := list[1]
	e.mustStatus(e.browser("PUT", fmt.Sprintf("/api/pipelines/%d", quick.ID), dto.PipelineUpdate{YAML: yaml[:0] + "name: Quick fix\nsteps:\n  - {id: only, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n", Version: 1}), 200)
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/tasks/%d", task.ID), nil), 200).JSON(&task)
	if len(task.Pipeline.Steps) != 3 || task.Pipeline.Steps[0].ID != "code" {
		t.Fatalf("the task's pipeline copy changed: %+v", task.Pipeline)
	}
	// delete: a project's default is protected
	if r := e.browser("DELETE", fmt.Sprintf("/api/pipelines/%d", list[0].ID), nil); r.StatusCode != 409 || !strings.Contains(string(r.Body), "default_pipeline") {
		t.Fatalf("delete default: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/pipelines/%d", p.ID), nil), 204)
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/pipelines/%d", p.ID), nil), 404)
}

func TestWorkersAPI(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	e.mustStatus(e.browser("GET", "/api/workers", nil), 200)
	var none []dto.Worker
	e.browser("GET", "/api/workers", nil).JSON(&none)
	if none == nil || len(none) != 0 || strings.TrimSpace(string(e.browser("GET", "/api/workers", nil).Body)) != "[]" {
		t.Fatalf("an empty list must be []: %s", e.browser("GET", "/api/workers", nil).Body)
	}
	n := e.newWorker("office-linux")
	var wk dto.Worker
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	if wk.Name != "office-linux" || wk.Status != "idle" || wk.SlotsTotal != 4 || wk.SlotsUsed != 0 || wk.OS != "linux" || wk.RAMFreeMB != nil || wk.DiskFreeMB != nil ||
		len(wk.Profiles) != 1 || wk.Profiles[0].Auth != "api_key" || wk.Problems == nil || wk.Running == nil || wk.PausedBy != nil {
		t.Fatalf("worker %+v", wk)
	}
	// a heartbeat fills RAM and disk, a problem shows with its fix and `since`
	_ = n.callBeatWithProblem(protocol.Problem{Code: "low_disk", Message: "Low disk space", Fix: "farm-node clean", Blocking: false})
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	if wk.RAMFreeMB == nil || *wk.RAMFreeMB != 9000 || len(wk.Problems) != 1 || wk.Problems[0].Fix != "farm-node clean" || wk.Problems[0].Since.IsZero() {
		t.Fatalf("after heartbeat %+v", wk)
	}
	var ov dto.Overview
	e.mustStatus(e.browser("GET", "/api/overview", nil), 200).JSON(&ov)
	if len(ov.Alerts) != 1 || ov.Alerts[0].Code != "low_disk" || ov.Alerts[0].Severity != "warning" || ov.Alerts[0].Title != "Low disk space" || ov.Alerts[0].Detail != "office-linux" || *ov.Alerts[0].WorkerID != n.id {
		t.Fatalf("alerts %+v", ov.Alerts)
	}
	// pause and resume from the dashboard
	e.mustStatus(e.browser("POST", "/api/workers/"+itoa(n.id)+"/pause", nil), 200).JSON(&wk)
	if wk.Status != "paused" || wk.PausedBy == nil || *wk.PausedBy != "dashboard" {
		t.Fatalf("paused %+v", wk)
	}
	if hb := n.beat(); !hb.Paused {
		t.Fatal("the heartbeat must tell the node it is paused")
	}
	if c := n.claim(); c.Assignment != nil || *c.IdleReason != "paused" {
		t.Fatalf("claim while paused %+v", c)
	}
	e.mustStatus(e.browser("POST", "/api/workers/"+itoa(n.id)+"/resume", nil), 200).JSON(&wk)
	if wk.Status != "idle" || wk.PausedBy != nil {
		t.Fatalf("resumed %+v", wk)
	}
	// rename
	e.mustStatus(e.browser("PATCH", "/api/workers/"+itoa(n.id), dto.WorkerPatch{Name: ptr("garage")}), 200).JSON(&wk)
	if wk.Name != "garage" {
		t.Fatal(wk.Name)
	}
	other := e.newWorker("other")
	if r := e.browser("PATCH", "/api/workers/"+itoa(other.id), dto.WorkerPatch{Name: ptr("garage")}); r.StatusCode != 400 {
		t.Fatalf("duplicate rename: %d", r.StatusCode)
	}
	if r := e.browser("PATCH", "/api/workers/"+itoa(other.id), dto.WorkerPatch{Name: ptr(" ")}); r.StatusCode != 400 {
		t.Fatalf("blank rename: %d", r.StatusCode)
	}
	// a worker that stops reporting is offline, and says since when
	e.k.Clock.Advance(5 * time.Minute)
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	if wk.Status != "offline" || !strings.Contains(wk.StatusText, "last seen 5 min ago") {
		t.Fatalf("offline %+v", wk)
	}
	// a blocking problem needs attention
	n.callBeatWithProblem(protocol.Problem{Code: "docker_down", Message: "Docker is not running", Fix: "Start Docker Desktop", Blocking: true})
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	if wk.Status != "needs_attention" || wk.StatusText != "Docker is not running" {
		t.Fatalf("attention %+v", wk)
	}
	// remove: the key stops working at once
	e.mustStatus(e.browser("DELETE", "/api/workers/"+itoa(n.id), nil), 204)
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 404)
	if r := n.call("POST", protocol.PathClaim, map[string]any{}); r.StatusCode != 401 {
		t.Fatalf("removed worker's key: %d", r.StatusCode)
	}
	var ws []dto.Worker
	e.mustStatus(e.browser("GET", "/api/workers", nil), 200).JSON(&ws)
	if len(ws) != 1 || ws[0].Name != "other" {
		t.Fatalf("list %+v", ws)
	}
}

func (n *nodeClient) callBeatWithProblem(p protocol.Problem) protocol.HeartbeatResponse {
	var hb protocol.HeartbeatResponse
	n.e.mustStatus(n.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready", RAMFreeMB: 9000, DiskFreeMB: 50000, Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{p}}), 200).JSON(&hb)
	return hb
}

func TestTasksListPreviewAndActions(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/b"}}}), 201).JSON(&proj)
	rid := proj.Repositories[0].ID
	var def dto.Pipeline
	var pls []dto.Pipeline
	e.mustStatus(e.browser("GET", "/api/pipelines", nil), 200).JSON(&pls)
	def = pls[0]

	// preview with no worker connected: blocked, with the step named
	var pv dto.PreviewResponse
	e.mustStatus(e.browser("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: rid, Pipeline: def.Spec}), 200).JSON(&pv)
	if pv.State != "blocked" || len(pv.BlockedSteps) == 0 || !strings.HasPrefix(pv.BlockedSteps[0].Text, "No worker can run Code") || pv.Workers == nil || pv.BlockedSteps[0].StepID != "code" {
		t.Fatalf("preview without workers: %+v", pv)
	}
	n := e.newWorker("pve-vm")
	e.mustStatus(e.browser("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: rid, Pipeline: def.Spec}), 200).JSON(&pv)
	if pv.State != "starts_now" || pv.Text != "First step runs on pve-vm." || len(pv.Workers) != 1 || pv.Workers[0].Code != "ok" || pv.Workers[0].Text != "Free now" || len(pv.BlockedSteps) != 0 {
		t.Fatalf("preview: %+v", pv)
	}
	// a step that needs an agent the worker lacks: blocked
	spec := def.Spec
	spec.Steps = append([]pipelineStep{}, spec.Steps...)
	spec.Steps[1].Profile = "codex" // the review step of the Default pipeline
	e.mustStatus(e.browser("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: rid, Pipeline: spec}), 200).JSON(&pv)
	if pv.State != "blocked" || pv.BlockedSteps[0].StepID != "review" || !strings.Contains(pv.BlockedSteps[0].Text, "No worker can run Review") {
		t.Fatalf("blocked review: %+v", pv)
	}
	// busy worker: will_queue
	fill := func(i int) {
		e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: rid, Description: fmt.Sprintf("task %d\nbody", i), PipelineName: "Quick fix"}), 201)
	}
	for i := 1; i <= 3; i++ {
		fill(i)
	}
	for i := 0; i < 4; i++ {
		n.claim()
	}
	e.mustStatus(e.browser("POST", "/api/tasks/preview", dto.PreviewRequest{ProjectID: proj.ID, RepositoryID: rid, Pipeline: def.Spec}), 200).JSON(&pv)
	if pv.State != "will_queue" {
		t.Fatalf("busy: %+v", pv)
	}
	// validation errors of create
	if r := e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: rid, Description: "", PipelineName: "Default"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "description") {
		t.Fatalf("empty description: %d %s", r.StatusCode, r.Body)
	}
	if r := e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: rid, Description: "x", PipelineName: "Nope"}); r.StatusCode != 400 {
		t.Fatalf("unknown pipeline: %d", r.StatusCode)
	}
	if r := e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: 4242, RepositoryID: rid, Description: "x", PipelineName: "Default"}); r.StatusCode != 400 {
		t.Fatalf("unknown project: %d", r.StatusCode)
	}
	longTitle := strings.Repeat("a", 120) + "\nsecond line"
	var td dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: rid, Description: longTitle, PipelineName: "Default"}), 201).JSON(&td)
	if len(td.Title) != 80 {
		t.Fatalf("title length %d", len(td.Title))
	}

	// list: filters, search, sort, paging, counts
	var l dto.TaskList
	e.mustStatus(e.browser("GET", "/api/tasks?limit=2&offset=0", nil), 200).JSON(&l)
	if l.Total != 4 || len(l.Items) != 2 || l.StatusCounts.All != 4 || l.StatusCounts.Running != 3 || l.StatusCounts.Queued != 1 || l.Items[0].Title != td.Title[:80] {
		t.Fatalf("page 1: total=%d items=%d counts=%+v first=%q", l.Total, len(l.Items), l.StatusCounts, l.Items[0].Title)
	}
	e.mustStatus(e.browser("GET", "/api/tasks?sort=oldest&limit=1", nil), 200).JSON(&l)
	if l.Items[0].Title != "task 1" {
		t.Fatalf("oldest first: %q", l.Items[0].Title)
	}
	e.mustStatus(e.browser("GET", "/api/tasks?status=running&q=task%202", nil), 200).JSON(&l)
	if l.Total != 1 || l.Items[0].Title != "task 2" || l.Items[0].StageLabel != "Code, running" || l.Items[0].Worker == nil || l.StatusCounts.All != 4 {
		t.Fatalf("filter: %+v", l)
	}
	e.mustStatus(e.browser("GET", "/api/tasks?status=queued", nil), 200).JSON(&l)
	if l.Total != 1 || l.Items[0].Subtitle == "" || l.Items[0].StageLabel != "Not started" || strings.Join(l.Items[0].Segments, ",") != "pending,pending,pending,pending" {
		t.Fatalf("queued row: %+v", l.Items[0])
	}
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/tasks?worker_id=%d&project_id=%d", n.id, proj.ID), nil), 200).JSON(&l)
	if l.Total != 3 {
		t.Fatalf("worker filter: %d", l.Total)
	}
	e.mustStatus(e.browser("GET", "/api/tasks?project_id=99999", nil), 200).JSON(&l)
	if l.Total != 0 || l.Items == nil {
		t.Fatalf("empty: %+v", l)
	}
	if r := e.browser("GET", "/api/tasks?status=bogus", nil); r.StatusCode != 400 {
		t.Fatalf("bad status: %d", r.StatusCode)
	}
	// % and _ in search are literal
	e.mustStatus(e.browser("GET", "/api/tasks?q=%25", nil), 200).JSON(&l)
	if l.Total != 0 {
		t.Fatalf("wildcard search matched %d", l.Total)
	}

	// actions: wrong state is a 409 wrong_state
	for _, p := range []string{"approve", "retry", "answer", "send-back", "worker-lost"} {
		body := any(map[string]any{"text": "x", "action": "wait", "patch_sha256": "x"})
		if r := e.browser("POST", fmt.Sprintf("/api/tasks/%d/%s", td.ID, p), body); r.StatusCode != 409 || !strings.Contains(string(r.Body), "wrong_state") {
			t.Errorf("%s on a queued task: %d %s", p, r.StatusCode, r.Body)
		}
	}
	if r := e.browser("POST", fmt.Sprintf("/api/tasks/%d/send-back", td.ID), dto.TextRequest{}); r.StatusCode != 400 {
		t.Errorf("blank send-back text: %d", r.StatusCode)
	}
	e.mustStatus(e.browser("POST", fmt.Sprintf("/api/tasks/%d/cancel", td.ID), nil), 200).JSON(&td)
	// a canceled task can be retried now
	if td.Status != "canceled" || strings.Join(td.Actions, ",") != "retry" || len(td.RetryFrom) != 1 {
		t.Fatalf("canceled %+v %v", td.TaskRow, td.Actions)
	}
	if r := e.browser("POST", fmt.Sprintf("/api/tasks/%d/cancel", td.ID), nil); r.StatusCode != 409 {
		t.Fatalf("cancel twice: %d", r.StatusCode)
	}
	e.mustStatus(e.browser("GET", "/api/tasks/99999", nil), 404)
	e.mustStatus(e.browser("GET", "/api/tasks/abc", nil), 404)
}

func TestEventsStream(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true, Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/b"}}}), 201).JSON(&proj)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rq, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	res, err := e.web.Do(rq)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("sse: %d %v", res.StatusCode, res.Header)
	}
	rd := bufio.NewReader(res.Body)
	rd.ReadString('\n') // ": connected"
	rd.ReadString('\n')
	go e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "x", PipelineName: "Quick fix"})
	for i := 0; i < 20; i++ {
		l, err := rd.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(l, "event: task") {
			return
		}
	}
	t.Fatal("no task hint arrived")
}

func TestPublicRoutes(t *testing.T) {
	e := newEnv(t)
	plain := &http.Client{}
	// install.sh: PUBLIC_URL filled in, the documented invocation, POSIX sh syntax
	r := e.req(plain, "GET", "/install.sh", nil, nil)
	body := string(r.Body)
	if r.StatusCode != 200 || strings.Contains(body, "__PUBLIC_URL__") || !strings.Contains(body, "SERVER='"+e.srv.URL+"'") || !strings.Contains(body, "/dl/SHA256SUMS") ||
		!strings.Contains(body, `"$BIN" setup --server "$SERVER" "$@" || rc=$?`) || !strings.HasPrefix(body, "#!/bin/sh") || !strings.Contains(body, ".local/bin") {
		t.Fatalf("install.sh: %d\n%s", r.StatusCode, body)
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/x-shellscript") {
		t.Fatalf("content type %q", r.Header.Get("Content-Type"))
	}
	// install.ps1: the Windows installer runs install.sh of the same farm inside WSL2
	r = e.req(plain, "GET", "/install.ps1", nil, nil)
	ps := string(r.Body)
	if r.StatusCode != 200 || strings.Contains(ps, "__PUBLIC_URL__") || !strings.Contains(ps, "curl -fsSL '"+e.srv.URL+"/install.sh'") ||
		!strings.Contains(ps, e.srv.URL+"/install.ps1") || !strings.Contains(ps, "[switch]$DockerDesktop") {
		t.Fatalf("install.ps1: %d\n%s", r.StatusCode, ps)
	}
	// Windows PowerShell reads the script whatever the code page only when it is plain ASCII
	for i := 0; i < len(ps); i++ {
		if ps[i] > 127 {
			t.Fatalf("install.ps1 has a non-ASCII byte at %d", i)
		}
	}
	// downloads: only the known names, from NODE_BINARIES_DIR
	if r := e.req(plain, "GET", "/dl/farm-node-linux-arm64", nil, nil); r.StatusCode != 404 || !strings.Contains(string(r.Body), "make node-dist") {
		t.Fatalf("missing binary: %d %s", r.StatusCode, r.Body)
	}
	os.WriteFile(filepath.Join(e.dl, "farm-node-linux-arm64"), []byte("BINARY"), 0o755)
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte("abc  farm-node-linux-arm64\n"), 0o644)
	os.WriteFile(filepath.Join(e.dl, "secret.txt"), []byte("no"), 0o644)
	if r := e.req(plain, "GET", "/dl/farm-node-linux-arm64", nil, nil); r.StatusCode != 200 || string(r.Body) != "BINARY" {
		t.Fatalf("binary: %d %q", r.StatusCode, r.Body)
	}
	if r := e.req(plain, "GET", "/dl/SHA256SUMS", nil, nil); r.StatusCode != 200 || !strings.Contains(string(r.Body), "farm-node-linux-arm64") {
		t.Fatalf("sums: %d", r.StatusCode)
	}
	for _, p := range []string{"/dl/secret.txt", "/dl/..%2Fsecret.txt", "/dl/farm-node-windows-amd64", "/dl/", "/dl/farm-node-linux-arm64/x"} {
		if r := e.req(plain, "GET", p, nil, nil); r.StatusCode != 404 {
			t.Errorf("%s: %d, want 404", p, r.StatusCode)
		}
	}
	// healthz, SPA fallback and security headers
	if r := e.req(plain, "GET", "/healthz", nil, nil); r.StatusCode != 200 || strings.TrimSpace(string(r.Body)) != "ok" {
		t.Fatalf("healthz %d", r.StatusCode)
	}
	r = e.req(plain, "GET", "/tasks/127", nil, nil)
	if r.StatusCode != 200 || !strings.Contains(string(r.Body), "spa") {
		t.Fatalf("spa: %d", r.StatusCode)
	}
	for h, want := range map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY"} {
		if r.Header.Get(h) != want {
			t.Errorf("%s = %q", h, r.Header.Get(h))
		}
	}
	if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("csp %q", csp)
	}
	// the health check stops answering ok when the database is gone
	e.k.Pool.Close()
	if r := e.req(plain, "GET", "/healthz", nil, nil); r.StatusCode != 503 {
		t.Errorf("healthz without a database: %d", r.StatusCode)
	}
}

func TestOverviewCountersAndSeries(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("pve-vm")
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true, MaxTasks: 10,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/b"}}}), 201).JSON(&proj)
	mk := func() {
		e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "x", PipelineName: "Quick fix"}), 201)
	}
	mk()
	e.k.Clock.Advance(3 * time.Hour)
	n.beat()
	mk()
	mk()
	n.claim() // the oldest becomes running
	var ov dto.Overview
	e.mustStatus(e.browser("GET", "/api/overview", nil), 200).JSON(&ov)
	c := ov.Counters
	if c.Running.Count != 1 || c.Queued.Count != 2 || c.NeedsHuman.Count != 0 || c.Failed.Count != 0 {
		t.Fatalf("counts %+v", c)
	}
	if c.Running.Since == nil || c.Failed.Since != nil || len(c.Failed.Series) != 12 {
		t.Fatalf("since/series shape %+v", c)
	}
	if c.Queued.Series[11] != 2 || c.Running.Series[11] != 1 {
		t.Fatalf("last sample must equal the count: queued=%v running=%v", c.Queued.Series, c.Running.Series)
	}
	// 3 hours earlier the first task was queued and nothing else existed
	if c.Queued.Series[8] != 1 || c.Queued.Series[7] != 0 || c.Queued.Series[10] != 1 {
		t.Fatalf("history: %v", c.Queued.Series)
	}
}

func TestSeedPipelinesOnlyOnFreshInstall(t *testing.T) {
	e := newEnv(t) // already seeded by the harness
	seeds := map[string]string{"Default": "x"}
	if ok, err := e.k.St.SeedPipelines(e.k.Ctx, seeds, []string{"Default"}, e.k.Clock.Now()); err != nil || ok {
		t.Fatalf("a second seed must do nothing: %v %v", ok, err)
	}
	n, _ := e.k.St.Q().CountPipelines(e.k.Ctx)
	if n != 4 {
		t.Fatalf("pipelines: %d", n)
	}
}

// Queue wording: an idle worker must not be described as busy.
func TestQueueTextForIdleWorker(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	p, r := e.k.Project("shop", nil)
	e.k.Worker("office", 2, nil)
	task := e.k.Task(p, r, e.k.FullSpec(), nil)
	var d dto.TaskDetail
	e.mustStatus(e.browser("GET", "/api/tasks/"+itoa(task.ID), nil), 200).JSON(&d)
	if d.QueueReason == nil || strings.Contains(*d.QueueReason, "Starts when") {
		t.Fatalf("queue reason %v", d.QueueReason)
	}
}
