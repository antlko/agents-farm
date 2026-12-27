package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

func TestOldWorkerShowsUpdateNoticeAndAlert(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	// registered but no hello yet: not flagged (register does not set the hello time)
	var tok dto.WorkerTokenCreated
	e.mustStatus(e.browser("POST", "/api/worker-tokens", nil), 201).JSON(&tok)
	fresh := &nodeClient{e: e, http: newBrowser()}
	var reg protocol.RegisterResponse
	e.mustStatus(fresh.raw("POST", protocol.PathRegister, protocol.RegisterRequest{Token: tok.Token, Name: "fresh", OS: "linux", Arch: "arm64", NodeVersion: "0.1.0"}, map[string]string{"Authorization": ""}), 201).JSON(&reg)
	var wk dto.Worker
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(reg.WorkerID), nil), 200).JSON(&wk)
	if wk.UpdateRequired || wk.UpdateCommand != "" || wk.SlotsFit != nil {
		t.Fatalf("registered only: %+v", wk)
	}

	// an old worker (no revision) that has said hello
	n := e.newWorker("old-box")
	e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.0.9", Cores: 8, RAMTotalMB: 16000, Slots: 2,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 4}}}), 200)
	n.beat()
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	if !wk.UpdateRequired || wk.Status != "needs_attention" || wk.StatusText != "Update this worker: it runs an older farm-node and gets no new tasks." ||
		wk.UpdateCommand != "curl -fsSL "+e.srv.URL+"/install.sh | sh" {
		t.Fatalf("old worker: %+v", wk)
	}
	var ov dto.Overview
	e.mustStatus(e.browser("GET", "/api/overview", nil), 200).JSON(&ov)
	var found []dto.Alert
	for _, a := range ov.Alerts {
		if a.Code == dto.AlertWorkerUpdateRequired {
			found = append(found, a)
		}
	}
	if len(found) != 1 || found[0].Severity != "warning" || found[0].WorkerID == nil || *found[0].WorkerID != n.id || !strings.Contains(found[0].Fix, "/install.sh | sh") {
		t.Fatalf("alerts %+v", ov.Alerts)
	}
	// it still gets its heartbeat and claim answered, but no work
	if c := n.claim(); c.Assignment != nil {
		t.Fatalf("an old worker was given work: %+v", c)
	}
	// a new hello with the current revision clears the notice and the alert
	e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.2.0", Cores: 8, RAMTotalMB: 16000, Slots: 2, Revision: protocol.Revision,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 4}}}), 200)
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	if wk.UpdateRequired || wk.UpdateCommand != "" || wk.Status == "needs_attention" {
		t.Fatalf("after update: %+v", wk)
	}
	e.mustStatus(e.browser("GET", "/api/overview", nil), 200).JSON(&ov)
	for _, a := range ov.Alerts {
		if a.Code == dto.AlertWorkerUpdateRequired {
			t.Fatalf("alert stays: %+v", a)
		}
	}
}

func TestSlotsFitFollowsDockerResources(t *testing.T) {
	e := newEnv(t) // slot size: 2 CPUs and 4096 MB
	e.signUp()
	n := e.newWorker("vm")
	hello := func(cpus, mem int) dto.Worker {
		e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.2.0", Revision: protocol.Revision,
			DockerCPUs: cpus, DockerMemoryMB: mem, Capabilities: []string{"docker"}, Profiles: []protocol.Profile{}}), 200)
		var wk dto.Worker
		e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
		return wk
	}
	for _, c := range []struct {
		cpus, mem int
		want      int // -1 = null
	}{{8, 16384, 4}, {8, 8192, 2}, {2, 16384, 1}, {1, 1024, 1}, {6, 0, 3}, {0, 8192, 2}, {0, 0, -1}} {
		wk := hello(c.cpus, c.mem)
		switch {
		case c.want < 0 && wk.SlotsFit != nil:
			t.Errorf("cpus=%d mem=%d: want null, got %d", c.cpus, c.mem, *wk.SlotsFit)
		case c.want >= 0 && (wk.SlotsFit == nil || *wk.SlotsFit != c.want):
			t.Errorf("cpus=%d mem=%d: want %d, got %v", c.cpus, c.mem, c.want, wk.SlotsFit)
		}
	}
}

func TestSkillsLifecycle(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/b"}}}), 201).JSON(&proj)
	if proj.Skills == nil || len(proj.Skills) != 0 {
		t.Fatalf("a new project has [] skills: %+v", proj.Skills)
	}
	url := fmt.Sprintf("/api/projects/%d/skills/", proj.ID)
	var sk dto.Skill
	body := "---\nname: style-guide\ndescription: How we write code\n---\n# Style\nUse tabs.\n"
	e.mustStatus(e.browser("PUT", url+"style-guide", dto.SkillInput{Body: body}), 200).JSON(&sk)
	if sk.Name != "style-guide" || sk.Description != "How we write code" || sk.Body != body || sk.UpdatedAt.IsZero() {
		t.Fatalf("put %+v", sk)
	}
	e.mustStatus(e.browser("GET", url+"style-guide", nil), 200).JSON(&sk)
	if sk.Body != body {
		t.Fatalf("get %+v", sk)
	}
	// replace without a front matter: the description is the first text line
	e.mustStatus(e.browser("PUT", url+"style-guide", dto.SkillInput{Body: "\n# Tabs only\nmore"}), 200).JSON(&sk)
	if sk.Description != "Tabs only" {
		t.Fatalf("replace %+v", sk)
	}
	e.mustStatus(e.browser("PUT", url+"release", dto.SkillInput{Body: "Cut a release"}), 200)
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/projects/%d", proj.ID), nil), 200).JSON(&proj)
	if len(proj.Skills) != 2 || proj.Skills[0].Name != "release" || proj.Skills[1].Name != "style-guide" || proj.Skills[1].Description != "Tabs only" {
		t.Fatalf("project skills %+v", proj.Skills)
	}
	// validation
	for name, c := range map[string]struct {
		path, body string
		code       int
	}{
		"bad name":   {"Style_Guide", `{"body":"x"}`, 400},
		"digit":      {"1abc", `{"body":"x"}`, 400},
		"long name":  {strings.Repeat("a", 65), `{"body":"x"}`, 400},
		"empty body": {"ok-name", `{"body":"  \n"}`, 400},
		"too large":  {"ok-name", `{"body":"` + strings.Repeat("a", 64<<10+1) + `"}`, 400},
		"not json":   {"ok-name", `{`, 400},
	} {
		if r := e.browser("PUT", url+c.path, c.body); r.StatusCode != c.code {
			t.Errorf("%s: %d %.80s", name, r.StatusCode, r.Body)
		}
	}
	e.mustStatus(e.browser("PUT", url+"max-size", dto.SkillInput{Body: strings.Repeat("a", 64<<10)}), 200)
	e.mustStatus(e.browser("GET", url+"missing", nil), 404)
	e.mustStatus(e.browser("PUT", "/api/projects/999/skills/x", dto.SkillInput{Body: "x"}), 404)
	// at most 50 per project (replacing one is still fine)
	for i := 4; i <= 50; i++ {
		e.mustStatus(e.browser("PUT", fmt.Sprintf("%ssk-%d", url, i), dto.SkillInput{Body: "t"}), 200)
	}
	if r := e.browser("PUT", url+"one-too-many", dto.SkillInput{Body: "t"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "50") {
		t.Fatalf("51st: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("PUT", url+"release", dto.SkillInput{Body: "Cut a release, again"}), 200)
	// delete
	e.mustStatus(e.browser("DELETE", url+"release", nil), 204)
	e.mustStatus(e.browser("DELETE", url+"release", nil), 404)
	e.mustStatus(e.browser("GET", url+"release", nil), 404)
	if r := e.req(newBrowser(), "GET", url+"style-guide", nil, nil); r.StatusCode != 401 {
		t.Fatalf("anonymous: %d", r.StatusCode)
	}
}

func TestProjectDefaultPipelineNoneAndSetupSecrets(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true}), 201).JSON(&proj)
	if proj.DefaultPipelineID != nil || proj.SetupSecrets == nil || len(proj.SetupSecrets) != 0 {
		t.Fatalf("a project created without a pipeline keeps None: %+v", proj)
	}
	var pls []dto.Pipeline
	e.mustStatus(e.browser("GET", "/api/pipelines", nil), 200).JSON(&pls)
	url := fmt.Sprintf("/api/projects/%d", proj.ID)
	e.mustStatus(e.browser("PATCH", url, dto.ProjectPatch{DefaultPipelineID: &pls[0].ID}), 200).JSON(&proj)
	if proj.DefaultPipelineID == nil || *proj.DefaultPipelineID != pls[0].ID {
		t.Fatalf("set default %+v", proj)
	}
	e.mustStatus(e.browser("PATCH", url, dto.ProjectPatch{Name: ptr("renamed")}), 200).JSON(&proj)
	if proj.DefaultPipelineID == nil {
		t.Fatal("an unrelated patch cleared the default pipeline")
	}
	e.mustStatus(e.browser("PATCH", url, dto.ProjectPatch{DefaultPipelineID: ptr(int64(0))}), 200).JSON(&proj)
	if proj.DefaultPipelineID != nil {
		t.Fatalf("0 should clear it: %+v", proj)
	}
	if r := e.browser("PATCH", url, dto.ProjectPatch{DefaultPipelineID: ptr(int64(4242))}); r.StatusCode != 400 {
		t.Fatalf("unknown pipeline: %d", r.StatusCode)
	}
	// setup script and setup secrets
	e.mustStatus(e.browser("PATCH", url, dto.ProjectPatch{SetupScript: ptr("set -e\nmake deps\nmake seed"), SetupSecrets: []string{"NPM_TOKEN", "DB_PASS"}}), 200).JSON(&proj)
	if proj.SetupScript != "set -e\nmake deps\nmake seed" || strings.Join(proj.SetupSecrets, ",") != "NPM_TOKEN,DB_PASS" {
		t.Fatalf("setup %+v", proj)
	}
	e.mustStatus(e.browser("PATCH", url, dto.ProjectPatch{Name: ptr("again")}), 200).JSON(&proj)
	if len(proj.SetupSecrets) != 2 {
		t.Fatalf("an unrelated patch changed the setup secrets: %+v", proj.SetupSecrets)
	}
	e.mustStatus(e.browser("PATCH", url, `{"setup_secrets":[]}`), 200).JSON(&proj)
	if proj.SetupSecrets == nil || len(proj.SetupSecrets) != 0 {
		t.Fatalf("an empty list clears them: %+v", proj.SetupSecrets)
	}
	for name, p := range map[string]dto.ProjectPatch{
		"lowercase": {SetupSecrets: []string{"npm_token"}},
		"twice":     {SetupSecrets: []string{"A_B", "A_B"}},
		"reserved":  {SetupSecrets: []string{"DOCKER_HOST"}},
		"long":      {SetupScript: ptr(strings.Repeat("x", 32<<10+1))},
	} {
		if r := e.browser("PATCH", url, p); r.StatusCode != 400 || !strings.Contains(string(r.Body), "setup_") {
			t.Errorf("%s: %d %s", name, r.StatusCode, r.Body)
		}
	}
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "other", AllWorkers: true, SetupSecrets: []string{"bad name"}}); r.StatusCode != 400 {
		t.Fatalf("create with a bad setup secret: %d", r.StatusCode)
	}
	// 0 on create also means None
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "third", AllWorkers: true, DefaultPipelineID: ptr(int64(0))}), 201).JSON(&proj)
	if proj.DefaultPipelineID != nil {
		t.Fatalf("0 on create: %+v", proj)
	}
}
