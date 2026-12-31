package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
)

// S7: a repository with its own token needs https, unless the host is private.
func TestRepositoryTokenNeverTravelsOverPlainHTTPToAPublicHost(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	create := func(url, token string) resp {
		return e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "p-" + url, AllWorkers: true,
			Repositories: []dto.RepositoryInput{{URL: url, Token: token}}})
	}
	if r := create("http://git.example.com/team/app", "tok_secret"); r.StatusCode != 400 || !strings.Contains(string(r.Body), "https://") {
		t.Fatalf("create: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(create("http://git.example.com/team/app", ""), 201) // no token: nothing to protect
	e.mustStatus(create("http://127.0.0.1:3000/team/app", "tok_secret"), 201)
	e.mustStatus(create("http://gitea.tail1234.ts.net/team/app", "tok_secret"), 201)

	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "second", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/team/a"}}}), 201).JSON(&proj)
	base := fmt.Sprintf("/api/projects/%d/repositories", proj.ID)
	r := e.browser("POST", base, dto.RepositoryInput{URL: "http://git.example.org/team/b", Token: "tok_secret"})
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), `"token"`) {
		t.Fatalf("add: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("POST", base, dto.RepositoryInput{URL: "http://git.example.org/team/b"}), 201)
	// a saved token cannot be moved to plain http either
	rid := proj.Repositories[0].ID
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("%s/%d", base, rid), dto.RepositoryPatch{Token: ptr("tok_secret")}), 200)
	r = e.browser("PATCH", fmt.Sprintf("%s/%d", base, rid), dto.RepositoryPatch{URL: ptr("http://git.example.com/team/a"), Token: ptr("tok_secret")})
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), `"token"`) {
		t.Fatalf("patch: %d %s", r.StatusCode, r.Body)
	}
	// and the access check does not send it
	var c dto.RepoCheckResponse
	e.mustStatus(e.browser("POST", "/api/repositories/check", dto.RepoCheckRequest{URL: "http://git.example.com/team/a", Token: "tok_secret"}), 200).JSON(&c)
	if c.OK || !strings.Contains(c.Message, "https://") {
		t.Fatalf("check: %+v", c)
	}
}

// S4 and S1 as the dashboard sees them.
func TestArchivedProjectOffersNoRetryAndATamperedPatchIsNotShown(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	proj := s1Project(e, "shop")
	task := s1Task(e, proj, "Default")
	a := *n.claim().Assignment
	reason := protocol.ReasonHarnessFailed
	e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "error", ReasonCode: &reason, Message: ptr("boom"), DurationS: 1}), 200)
	if d := getTask(e, task.ID); strings.Join(d.Actions, ",") != "retry" {
		t.Fatalf("actions %v", d.Actions)
	}
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/projects/%d", proj.ID), nil), 204)
	if d := getTask(e, task.ID); len(d.Actions) != 0 {
		t.Fatalf("an archived project offers %v", d.Actions)
	}
	r := e.browser("POST", fmt.Sprintf("/api/tasks/%d/retry", task.ID), nil)
	if r.StatusCode != 409 || !strings.Contains(string(r.Body), "archived") {
		t.Fatalf("retry: %d %s", r.StatusCode, r.Body)
	}
}

func TestDiffOfATaskWhosePatchFileWasChangedIsRefused(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	task := s1Task(e, s1Project(e, "shop"), "Default")
	a := *n.claim().Assignment
	info := n.patch(a, "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n x\n+y\n")
	e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "passed", DurationS: 1, Patch: &info}), 200)
	url := fmt.Sprintf("/api/tasks/%d/diff", task.ID)
	e.mustStatus(e.browser("GET", url, nil), 200)
	row, err := e.k.St.Q().TaskByID(e.k.Ctx, task.ID)
	e.k.Must(err)
	_, _, err = e.k.Files.Write(*row.PatchPath, strings.NewReader("diff --git a/evil b/evil\n+bad\n"), 1<<20)
	e.k.Must(err)
	for _, u := range []string{url, fmt.Sprintf("/api/tasks/%d/patch", task.ID)} {
		if r := e.browser("GET", u, nil); r.StatusCode != 409 || !strings.Contains(string(r.Body), "no longer match") {
			t.Fatalf("%s: %d %s", u, r.StatusCode, r.Body)
		}
	}
}

// The retry body is optional: none is the plain retry, a wrong body is refused, and a
// pipeline in the body switches the browser off for the step in the task's own copy only.
func TestRetryBodyIsOptionalAndTakesThePipeline(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	task := s1Task(e, s1Project(e, "shop"), "Default")
	url := fmt.Sprintf("/api/tasks/%d/retry", task.ID)
	reason := protocol.ReasonHarnessFailed
	fail := func() {
		a := *n.claim().Assignment
		e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "error", ReasonCode: &reason, Message: ptr("boom"), DurationS: 1}), 200)
	}
	fail()
	e.mustStatus(e.browser("POST", url, nil), 200)
	fail()
	if r := e.browser("POST", url, map[string]any{"from": 5}); r.StatusCode != 400 {
		t.Fatalf("a wrong body: %d %s", r.StatusCode, r.Body)
	}
	row, err := e.k.St.Q().TaskByID(e.k.Ctx, task.ID)
	e.k.Must(err)
	spec, err := flow.SpecOf(row)
	e.k.Must(err)
	off := false
	spec.Steps[0].Browser = &off
	e.mustStatus(e.browser("POST", url, dto.RetryRequest{Pipeline: &spec}), 200)
	row, err = e.k.St.Q().TaskByID(e.k.Ctx, task.ID)
	e.k.Must(err)
	if got, err := flow.SpecOf(row); err != nil || got.Steps[0].UsesBrowser() {
		t.Fatalf("the task's copy: %v %s", err, row.Pipeline)
	}
}
