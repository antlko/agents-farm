package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
)

const prPipelineYAML = "name: PR flow\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"

func prTextPath(id int64) string { return fmt.Sprintf("/api/tasks/%d/pr-text", id) }

func TestCommitAuthorProfiles(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var list dto.CommitAuthors
	e.call("GET", "/api/commit-authors", nil, 200, &list)
	if list.Bot.Name != "Agent Farm" || list.Bot.Email != "agent-farm@localhost" || list.Authors == nil || len(list.Authors) != 0 {
		t.Fatalf("%+v", list)
	}
	var a dto.CommitAuthor
	e.call("POST", "/api/commit-authors", dto.CommitAuthorCreate{Name: "  Ann Example ", Email: "ann@example.com"}, 201, &a)
	if a.ID == 0 || a.Name != "Ann Example" {
		t.Fatalf("%+v", a)
	}
	if r := e.browser("POST", "/api/commit-authors", dto.CommitAuthorCreate{Name: "Ann Example", Email: "ann@example.com"}); r.StatusCode != 400 {
		t.Fatalf("a duplicate: %d", r.StatusCode)
	}
	for _, c := range []struct {
		in    dto.CommitAuthorCreate
		field string
	}{
		{dto.CommitAuthorCreate{Name: "", Email: "a@example.com"}, "name"},
		{dto.CommitAuthorCreate{Name: strings.Repeat("n", 101), Email: "a@example.com"}, "name"},
		{dto.CommitAuthorCreate{Name: "A <b>", Email: "a@example.com"}, "name"},
		{dto.CommitAuthorCreate{Name: "A\nB", Email: "a@example.com"}, "name"},
		{dto.CommitAuthorCreate{Name: " . - ", Email: "a@example.com"}, "name"},
		{dto.CommitAuthorCreate{Name: "A", Email: "not-an-email"}, "email"},
		{dto.CommitAuthorCreate{Name: "A", Email: "a b@example.com"}, "email"},
		{dto.CommitAuthorCreate{Name: "A", Email: "<a@example.com>"}, "email"},
		{dto.CommitAuthorCreate{Name: "A", Email: strings.Repeat("a", 250) + "@example.com"}, "email"},
	} {
		if f := fieldErrors(e.mustStatus(e.browser("POST", "/api/commit-authors", c.in), 400)); f[c.field] == "" {
			t.Errorf("%+v: fields %v", c.in, f)
		}
	}
	// a state-changing call needs the dashboard's origin like every other route
	if r := e.req(e.web, "POST", "/api/commit-authors", dto.CommitAuthorCreate{Name: "B", Email: "b@example.com"}, map[string]string{"Origin": "http://evil.test"}); r.StatusCode != 403 {
		t.Fatalf("origin: %d", r.StatusCode)
	}
	e.call("GET", "/api/commit-authors", nil, 200, &list)
	if len(list.Authors) != 1 {
		t.Fatalf("%+v", list)
	}
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/commit-authors/%d", a.ID), nil), 204)
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/commit-authors/%d", a.ID), nil), 404)
}

func TestPullRequestTextOfATask(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	s1Pipeline(e, prPipelineYAML)
	const secret = "hunter-secret-99"
	e.mustStatus(e.browser("PUT", fmt.Sprintf("/api/projects/%d/secrets/DB_KEY", proj.ID), dto.SecretValue{Value: secret}), 204)
	var author dto.CommitAuthor
	e.call("POST", "/api/commit-authors", dto.CommitAuthorCreate{Name: "Ann Example", Email: "ann@example.com"}, 201, &author)

	// an unknown author is a field error
	bad := int64(999)
	r := e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
		Description: "Add a limit", PipelineName: "PR flow", CommitAuthorID: &bad}), 400)
	if fieldErrors(r)["commit_author_id"] == "" {
		t.Fatalf("%s", r.Body)
	}
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
		Description: "Add a limit, the key is " + secret + " and the host is 192.0.2.4", DoneWhen: "tests pass", PipelineName: "PR flow", CommitAuthorID: &author.ID}), 201).JSON(&task)

	var got dto.PRText
	e.call("GET", prTextPath(task.ID), nil, 200, &got)
	if got.Edited || !got.Editable || got.HasPullRequest || got.AuthorID == nil || *got.AuthorID != author.ID || got.Title == "" {
		t.Fatalf("%+v", got)
	}
	whole := got.Title + got.Body + got.CommitMessage
	if strings.Contains(whole, secret) || strings.Contains(whole, "192.0.2.4") || strings.Contains(whole, "http") {
		t.Fatalf("the generated text leaks: %+v", got)
	}
	if len(got.Removed) != 2 || got.Removed[0] != "address" || got.Removed[1] != "secret" {
		t.Fatalf("removed %v", got.Removed)
	}

	// a text with the project's secret is refused, the value is not repeated
	r = e.mustStatus(e.browser("PUT", prTextPath(task.ID), dto.PRTextUpdate{Text: &dto.PRTextEdit{Title: "t", Body: "uses " + secret, CommitMessage: "c"}}), 400)
	if f := fieldErrors(r); !strings.Contains(f["body"], "secret") || strings.Contains(string(r.Body), secret) {
		t.Fatalf("%s", r.Body)
	}
	// a good text, with the author removed (null = the farm's own)
	e.call("PUT", prTextPath(task.ID), dto.PRTextUpdate{Text: &dto.PRTextEdit{Title: "My title", Body: "My body", CommitMessage: "My commit"}}, 200, &got)
	if !got.Edited || got.Title != "My title" || got.AuthorID != nil {
		t.Fatalf("%+v", got)
	}
	// author only: the text stays
	e.call("PUT", prTextPath(task.ID), dto.PRTextUpdate{AuthorID: &author.ID}, 200, &got)
	if !got.Edited || got.Title != "My title" || got.AuthorID == nil {
		t.Fatalf("%+v", got)
	}
	// an absent author_id means the farm's own author, like null
	e.call("PUT", prTextPath(task.ID), map[string]any{"text": nil}, 200, &got)
	if got.AuthorID != nil || !got.Edited {
		t.Fatalf("%+v", got)
	}
	e.call("PUT", prTextPath(task.ID), dto.PRTextUpdate{AuthorID: &author.ID}, 200, &got)
	e.call("DELETE", prTextPath(task.ID), nil, 200, &got)
	if got.Edited || got.Title == "My title" || got.AuthorID == nil {
		t.Fatalf("%+v", got)
	}
	// deleting an author leaves the task with the farm's own
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/commit-authors/%d", author.ID), nil), 204)
	e.call("GET", prTextPath(task.ID), nil, 200, &got)
	if got.AuthorID != nil {
		t.Fatalf("%+v", got)
	}
	// the task is canceled: nothing can change
	e.mustStatus(e.browser("POST", fmt.Sprintf("/api/tasks/%d/cancel", task.ID), nil), 200)
	e.mustStatus(e.browser("PUT", prTextPath(task.ID), dto.PRTextUpdate{}), 409)
	e.call("GET", prTextPath(task.ID), nil, 200, &got)
	if got.Editable {
		t.Fatalf("%+v", got)
	}
}

func TestPullRequestTextNeedsAPullRequestStep(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	s1Pipeline(e, "name: No PR\nsteps:\n  - {id: code, type: agent, profile: claude}\n")
	task := s1Task(e, proj, "No PR")
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		e.mustStatus(e.browser(m, prTextPath(task.ID), dto.PRTextUpdate{}), 404)
	}
	e.mustStatus(e.browser("GET", prTextPath(99999), nil), 404)
}

// What the farm knows about a task's project (services, their logins and hosts, the
// host of the farm) never reaches the pull request text.
func TestPullRequestTextHidesServiceValues(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	s1Pipeline(e, prPipelineYAML)
	e.call("POST", svcPath("projects", proj.ID, ""), extInput("crm-db",
		dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "db.corp.example.net"},
		dto.ServiceField{Key: "User", Env: "CRM_DB_USER", Value: "svc_crm_writer"},
		dto.ServiceField{Key: "Port", Env: "CRM_DB_PORT", Value: "5432"},
		dto.ServiceField{Key: "Password", Env: "CRM_DB_PASSWORD", Secret: true, Value: "pa55-word-never-shown"}), 201, nil)
	var task dto.TaskDetail
	desc := "Fix the report on db.corp.example.net as svc_crm_writer with pa55-word-never-shown on port 5432 via " + e.srv.URL
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
		Description: desc, PipelineName: "PR flow"}), 201).JSON(&task)
	var got dto.PRText
	e.call("GET", prTextPath(task.ID), nil, 200, &got)
	whole := got.Title + "|" + got.Body + "|" + got.CommitMessage
	for _, leak := range []string{"db.corp.example.net", "svc_crm_writer", "pa55-word-never-shown", e.srv.URL} {
		if strings.Contains(whole, leak) {
			t.Errorf("%q is in the text: %s", leak, whole)
		}
	}
	if !strings.Contains(whole, "5432") {
		t.Errorf("a port is not private: %s", whole)
	}
	for _, kind := range []string{"address", "login", "secret"} {
		found := false
		for _, k := range got.Removed {
			found = found || k == kind
		}
		if !found {
			t.Errorf("removed %v misses %s", got.Removed, kind)
		}
	}
}
