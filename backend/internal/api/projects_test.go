package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agent-farm/internal/api"
	"agent-farm/internal/api/dto"
)

func TestRepositoryURLRules(t *testing.T) {
	good := map[string][2]string{
		"https://github.com/acme/payments":     {"github", "payments"},
		"https://github.com/acme/payments.git": {"github", "payments"},
		"https://git.example.com/team/app/":    {"git", "app"},
		"file:///srv/repos/app":                {"local", "app"},
	}
	for in, want := range good {
		_, prov, name, err := api.NormalizeRepoURL(in)
		if err != nil || prov != want[0] || name != want[1] {
			t.Errorf("%s: %s %s %v", in, prov, name, err)
		}
	}
	bad := map[string]string{
		"git@github.com:acme/payments.git":    "SSH keys are not used",
		"ssh://git@github.com/acme/payments":  "SSH keys are not used",
		"https://user:pass@github.com/acme/x": "Remove the user name and password",
		"https://ghp_abc@github.com/acme/x":   "Remove the user name and password",
		"":                                    "Enter the repository address",
		"github.com/acme/x":                   "not an address",
		"ftp://example.com/x":                 "https://",
		"file://host/path":                    "absolute path",
		"https://github.com":                  "host and a path",
		"git://github.com/acme/x":             "not supported",
	}
	for in, want := range bad {
		if _, _, _, err := api.NormalizeRepoURL(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v (want %q)", in, err, want)
		}
	}
}

func TestProjectLifecycleAndSecrets(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("office")

	// validation
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: " ", Color: "red", MaxTasks: 99}); r.StatusCode != 400 ||
		!strings.Contains(string(r.Body), `"name"`) || !strings.Contains(string(r.Body), `"color"`) || !strings.Contains(string(r.Body), `"max_tasks"`) {
		t.Fatalf("validation: %d %s", r.StatusCode, r.Body)
	}
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "p", AllWorkers: true, Repositories: []dto.RepositoryInput{{URL: "git@github.com:a/b.git"}}}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "SSH keys are not used") {
		t.Fatalf("ssh: %d %s", r.StatusCode, r.Body)
	}
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "p", AllWorkers: true, Secrets: []dto.SecretInput{{Name: "lower", Value: "abcd"}}}); r.StatusCode != 400 {
		t.Fatalf("secret name: %d", r.StatusCode)
	}
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "p", AllWorkers: true, Secrets: []dto.SecretInput{{Name: "API_KEY", Value: "abc"}}}); r.StatusCode != 400 {
		t.Fatalf("short secret: %d", r.StatusCode)
	}
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "p", WorkerIDs: []int64{4242}}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "worker_ids") {
		t.Fatalf("unknown worker: %d %s", r.StatusCode, r.Body)
	}

	var p dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", Color: "#112233", AllWorkers: false, WorkerIDs: []int64{w.id},
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/team/shop", BaseBranch: "develop", Token: "tok_repo_secret"}},
		Secrets:      []dto.SecretInput{{Name: "STRIPE_TEST_KEY", Value: "sk_test_abcdef"}}}), 201).JSON(&p)
	if p.Name != "shop" || p.AllWorkers || len(p.WorkerIDs) != 1 || p.MaxTasks != 3 || p.TimeLimitS != 28800 || p.OnNodeLost != "ask" ||
		p.DefaultPipelineID != nil || len(p.Secrets) != 1 || p.Secrets[0].Name != "STRIPE_TEST_KEY" || p.Repositories[0].BaseBranch != "develop" || !p.Repositories[0].HasToken || p.Repositories[0].Provider != "git" {
		t.Fatalf("created %+v", p)
	}
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "already exists") {
		t.Fatalf("duplicate name: %d %s", r.StatusCode, r.Body)
	}

	// secrets and tokens are write-only: not in any response, encrypted in the database
	for _, path := range []string{"/api/projects", "/api/projects/" + itoa(p.ID)} {
		body := string(e.mustStatus(e.browser("GET", path, nil), 200).Body)
		if strings.Contains(body, "sk_test_abcdef") || strings.Contains(body, "tok_repo_secret") {
			t.Fatalf("%s leaks a secret: %s", path, body)
		}
	}
	var leaked int
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT (SELECT count(*) FROM secrets WHERE position('sk_test'::bytea in value_enc)>0)
		+ (SELECT count(*) FROM repositories WHERE token_enc IS NOT NULL AND position('tok_repo'::bytea in token_enc)>0)`).Scan(&leaked))
	if leaked != 0 {
		t.Fatal("plaintext in the database")
	}

	// patch
	e.mustStatus(e.browser("PATCH", "/api/projects/"+itoa(p.ID), dto.ProjectPatch{Name: ptr("shop2"), SetupScript: ptr("make check"), AllWorkers: ptr(true), MaxTasks: ptr(5)}), 200).JSON(&p)
	if p.Name != "shop2" || p.SetupScript != "make check" || !p.AllWorkers || p.MaxTasks != 5 || len(p.WorkerIDs) != 1 {
		t.Fatalf("patched %+v", p)
	}
	if r := e.browser("PATCH", "/api/projects/"+itoa(p.ID), dto.ProjectPatch{OnNodeLost: ptr("explode")}); r.StatusCode != 400 {
		t.Fatalf("bad policy: %d", r.StatusCode)
	}
	e.mustStatus(e.browser("PATCH", "/api/projects/"+itoa(p.ID), `{"worker_ids":[]}`), 200).JSON(&p)
	if len(p.WorkerIDs) != 0 {
		t.Fatalf("worker ids not cleared: %+v", p.WorkerIDs)
	}

	// secrets API
	e.mustStatus(e.browser("PUT", "/api/projects/"+itoa(p.ID)+"/secrets/OTHER_KEY", dto.SecretValue{Value: "value-1234"}), 204)
	if r := e.browser("PUT", "/api/projects/"+itoa(p.ID)+"/secrets/bad-name", dto.SecretValue{Value: "value-1234"}); r.StatusCode != 400 {
		t.Fatalf("bad name: %d", r.StatusCode)
	}
	for _, bad := range []string{"DOCKER_HOST", "DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "HTTPS_PROXY", "SSL_CERT_FILE", "GIT_ASKPASS", "PATH", "HOME", "USER", "SHELL"} {
		if r := e.browser("PUT", "/api/projects/"+itoa(p.ID)+"/secrets/"+bad, dto.SecretValue{Value: "value-1234"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "reserved") {
			t.Fatalf("%s: %d %s", bad, r.StatusCode, r.Body)
		}
	}
	if r := e.browser("PUT", "/api/projects/"+itoa(p.ID)+"/secrets/OTHER_KEY", dto.SecretValue{Value: "abc"}); r.StatusCode != 400 {
		t.Fatalf("short value: %d", r.StatusCode)
	}
	e.mustStatus(e.browser("GET", "/api/projects/"+itoa(p.ID), nil), 200).JSON(&p)
	if len(p.Secrets) != 2 {
		t.Fatalf("secrets %+v", p.Secrets)
	}
	e.mustStatus(e.browser("DELETE", "/api/projects/"+itoa(p.ID)+"/secrets/OTHER_KEY", nil), 204)
	e.mustStatus(e.browser("DELETE", "/api/projects/"+itoa(p.ID)+"/secrets/OTHER_KEY", nil), 404)

	// repositories
	var rep dto.Repository
	e.mustStatus(e.browser("POST", "/api/projects/"+itoa(p.ID)+"/repositories", dto.RepositoryInput{URL: "https://github.com/acme/web"}), 201).JSON(&rep)
	if rep.Provider != "github" || rep.HasToken || rep.Name != "web" {
		t.Fatalf("repo %+v", rep)
	}
	if r := e.browser("POST", "/api/projects/"+itoa(p.ID)+"/repositories", dto.RepositoryInput{URL: "https://github.com/acme/web"}); r.StatusCode != 400 {
		t.Fatalf("duplicate repo: %d", r.StatusCode)
	}
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", p.ID, rep.ID), dto.RepositoryPatch{Token: ptr("ghp_new_token"), BaseBranch: ptr("trunk")}), 200).JSON(&rep)
	if !rep.HasToken || rep.BaseBranch != "trunk" {
		t.Fatalf("patched repo %+v", rep)
	}
	// the token survives a URL change (re-sealed) and can be cleared
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", p.ID, rep.ID), dto.RepositoryPatch{URL: ptr("https://github.com/acme/web2")}), 200).JSON(&rep)
	if !rep.HasToken || rep.Name != "web2" {
		t.Fatalf("url change %+v", rep)
	}
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", p.ID, rep.ID), dto.RepositoryPatch{Token: ptr("")}), 200).JSON(&rep)
	if rep.HasToken {
		t.Fatalf("token not cleared %+v", rep)
	}
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/projects/%d/repositories/%d", p.ID, rep.ID), nil), 204)
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/projects/%d/repositories/%d", p.ID, 99999), nil), 404)

	// archive: refused while tasks are active, fine afterwards, and the name is free again
	var full dto.Project
	e.mustStatus(e.browser("GET", "/api/projects/"+itoa(p.ID), nil), 200).JSON(&full)
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: p.ID, RepositoryID: full.Repositories[0].ID, Description: "do it", PipelineName: "Quick fix"}), 201).JSON(&task)
	if r := e.browser("DELETE", "/api/projects/"+itoa(p.ID), nil); r.StatusCode != 409 || !strings.Contains(string(r.Body), "has_active_tasks") {
		t.Fatalf("archive with active task: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("POST", fmt.Sprintf("/api/tasks/%d/cancel", task.ID), nil), 200)
	e.mustStatus(e.browser("DELETE", "/api/projects/"+itoa(p.ID), nil), 204)
	e.mustStatus(e.browser("GET", "/api/projects/"+itoa(p.ID), nil), 404)
	var all []dto.Project
	e.mustStatus(e.browser("GET", "/api/projects", nil), 200).JSON(&all)
	if len(all) != 0 {
		t.Fatalf("archived project listed: %+v", all)
	}
	// its tasks still show with the project name
	var list dto.TaskList
	e.mustStatus(e.browser("GET", "/api/tasks", nil), 200).JSON(&list)
	if list.Total != 1 || list.Items[0].Project.Name == "" {
		t.Fatalf("history %+v", list)
	}
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop2", AllWorkers: true}), 201)
}

func TestSecretLogEndpoint(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("office")
	var p dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/b"}}, Secrets: []dto.SecretInput{{Name: "API_KEY", Value: "value-1"}}}), 201).JSON(&p)
	yaml := "name: S\nsteps:\n  - {id: code, type: agent, profile: claude, secrets: [API_KEY]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
	var v dto.ValidateResponse
	e.mustStatus(e.browser("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: yaml}), 200).JSON(&v)
	if !v.OK {
		t.Fatalf("%+v", v)
	}
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: p.ID, RepositoryID: p.Repositories[0].ID, Description: "d", Pipeline: *v.Spec}), 201).JSON(&task)
	a := *w.claim().Assignment
	e.mustStatus(w.call("POST", stepURL(a, "/secrets", ""), nil), 200)
	var rows []dto.SecretLogRow
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/projects/%d/secret-log", p.ID), nil), 200).JSON(&rows)
	if len(rows) != 1 || rows[0].SecretName != "API_KEY" || rows[0].Worker == nil || rows[0].Worker.Name != "office" || *rows[0].TaskID != task.ID || *rows[0].StepKey != "code" || rows[0].Attempt != 1 {
		t.Fatalf("secret log %+v", rows)
	}
}

func fakeGit(t *testing.T) *httptest.Server {
	pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/team/app/info/refs" {
			w.WriteHeader(404)
			return
		}
		if _, pw, ok := r.BasicAuth(); !ok || pw != "good-token" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, pkt("# service=git-upload-pack\n")+"0000"+
			pkt("1111111111111111111111111111111111111111 HEAD\x00symref=HEAD:refs/heads/main agent=git\n")+
			pkt("1111111111111111111111111111111111111111 refs/heads/main\n")+
			pkt("2222222222222222222222222222222222222222 refs/heads/dev\n")+"0000")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRepositoryCheck(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	g := fakeGit(t)
	var c dto.RepoCheckResponse
	e.mustStatus(e.browser("POST", "/api/repositories/check", dto.RepoCheckRequest{URL: g.URL + "/team/app", Token: "good-token"}), 200).JSON(&c)
	if !c.OK || c.Provider != "git" || c.DefaultBranch != "main" || strings.Join(c.Branches, ",") != "dev,main" {
		t.Fatalf("ok: %+v", c)
	}
	e.mustStatus(e.browser("POST", "/api/repositories/check", dto.RepoCheckRequest{URL: g.URL + "/team/app"}), 200).JSON(&c)
	if c.OK || !strings.Contains(c.Message, "needs an access token") || c.Branches == nil {
		t.Fatalf("no token: %+v", c)
	}
	e.mustStatus(e.browser("POST", "/api/repositories/check", dto.RepoCheckRequest{URL: g.URL + "/team/missing", Token: "x"}), 200).JSON(&c)
	if c.OK || !strings.Contains(c.Message, "No git repository") {
		t.Fatalf("missing: %+v", c)
	}
	e.mustStatus(e.browser("POST", "/api/repositories/check", dto.RepoCheckRequest{URL: "file:///srv/x"}), 200).JSON(&c)
	if !c.OK || c.Provider != "local" || c.Message != "The worker checks this path when a task starts." {
		t.Fatalf("file: %+v", c)
	}
	e.mustStatus(e.browser("POST", "/api/repositories/check", dto.RepoCheckRequest{URL: "git@github.com:a/b.git"}), 200).JSON(&c)
	if c.OK || !strings.Contains(c.Message, "SSH keys are not used") {
		t.Fatalf("ssh: %+v", c)
	}
}

func TestPatchWithOverlongInstructionsKeepsWorking(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var p dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "p", AllWorkers: true}), 201).JSON(&p)
	row, err := e.k.St.Q().ProjectByID(e.k.Ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	row.Instructions = strings.Repeat("x", 20010) // as after the migration appended the test command
	if err := e.k.St.Q().UpdateProject(e.k.Ctx, row); err != nil {
		t.Fatal(err)
	}
	e.mustStatus(e.browser("PATCH", "/api/projects/"+itoa(p.ID), dto.ProjectPatch{Color: ptr("#112233")}), 200)
	if r := e.browser("PATCH", "/api/projects/"+itoa(p.ID), dto.ProjectPatch{Instructions: ptr(strings.Repeat("y", 20001))}); r.StatusCode != 400 {
		t.Fatalf("changed long instructions: %d", r.StatusCode)
	}
}
