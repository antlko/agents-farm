package nodeapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-farm/internal/crypt"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func TestScreenshotsFromATesterButNotFromAScriptCheckOrAStepWithoutTheBrowser(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", nil)
	spec := e.k.Spec(`name: T
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, run: make test}
  - {id: look, type: check, profile: claude, prompt: Open the page.}
  - {id: review, type: reviewer, profile: claude}
  - {id: review2, type: reviewer, profile: claude, browser: false}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`)
	e.k.Task(p, r, spec, nil)
	put := func(a protocol.Assignment) int {
		resp, _ := e.do("PUT", artifactPath(a, "shot.png"), pngBytes, nil)
		return resp.StatusCode
	}
	code := e.k.MustClaim(e.w)
	if c := put(code); c != 204 {
		t.Fatalf("agent step: %d", c)
	}
	e.k.Pass(e.w, code)
	script := e.k.MustClaim(e.w)
	if c := put(script); c != 400 {
		t.Fatalf("a script check has no screenshots: %d", c)
	}
	e.k.Pass(e.w, script)
	look := e.k.MustClaim(e.w)
	if c := put(look); c != 204 {
		t.Fatalf("a test with a prompt: %d", c)
	}
	e.k.Pass(e.w, look)
	review := e.k.MustClaim(e.w)
	if c := put(review); c != 204 {
		t.Fatalf("a reviewer that may have the browser: %d", c)
	}
	e.k.Pass(e.w, review)
	review2 := e.k.MustClaim(e.w)
	if c := put(review2); c != 400 {
		t.Fatalf("a reviewer with browser: false: %d", c)
	}
}

func TestResultBodyLimitIsTwoMegabytes(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	big := strings.Repeat("a", 1500<<10) // more than the 1 MB of round 1
	resp, body := e.json("POST", stepPath(a, "/result", ""), protocol.ResultRequest{Outcome: "error", ReasonCode: ptr("harness_failed"), Message: ptr(big)})
	if resp.StatusCode != 200 {
		t.Fatalf("1.5 MB: %d %.200s", resp.StatusCode, body)
	}
	b := claimed2(e)
	resp, _ = e.json("POST", stepPath(b, "/result", ""), protocol.ResultRequest{Outcome: "error", ReasonCode: ptr("harness_failed"), Message: ptr(strings.Repeat("a", 2100<<10))})
	if resp.StatusCode != 413 {
		t.Fatalf("2.1 MB: %d", resp.StatusCode)
	}
}

// claimed2 claims the next task's step, for a test that needs a second one.
func claimed2(e *env) protocol.Assignment {
	p, r := e.k.Project("second", nil)
	e.k.Task(p, r, e.k.FullSpec(), nil)
	return e.k.MustClaim(e.w)
}

func TestProjectFunctionGetsNoSecretsOnlyTheRepositoryCredential(t *testing.T) {
	e := setup(t)
	e.k.WithActions()
	p, r := e.k.Project("shop", func(p *store.Project) { p.SetupSecrets = []string{"NPM_TOKEN"} })
	e.k.Must(e.k.St.Q().UpsertSecret(e.k.Ctx, p.ID, "NPM_TOKEN", e.k.Box.Seal("npm_secret", crypt.SecretAAD(p.ID, "NPM_TOKEN")), e.k.Clock.Now()))
	r.TokenEnc = e.k.Box.Seal("ghp_repo_token", crypt.RepoAAD(p.ID, r.URL))
	e.k.Must(e.k.St.Q().UpdateRepository(e.k.Ctx, r))
	if _, err := e.k.Action(p, r, "setup", "Set up project"); err != nil {
		t.Fatal(err)
	}
	a := e.k.MustClaim(e.w)
	if len(a.Secrets) != 0 {
		t.Fatalf("assignment secrets %v", a.Secrets)
	}
	resp, body := e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
	var sr protocol.SecretsResponse
	_ = json.Unmarshal(body, &sr)
	if resp.StatusCode != 200 || len(sr.Secrets) != 0 || sr.Git == nil || sr.Git.Password != "ghp_repo_token" {
		t.Fatalf("a function has no secrets, but clones with the repository credential: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "npm_secret") {
		t.Fatal("a setup secret reached a function")
	}
	if n := logRows(e); n != 0 {
		t.Fatalf("nothing was handed over, nothing is audited: %d", n)
	}
}

func TestSuggestionsTravelInTheResultBody(t *testing.T) {
	e := setup(t)
	e.k.WithActions()
	p, r := e.k.Project("shop", nil)
	task, err := e.k.Action(p, r, "setup", "Set up project")
	e.k.Must(err)
	a := e.k.MustClaim(e.w)
	req := protocol.ResultRequest{Outcome: "passed", DurationS: 2, Proposals: []protocol.Proposal{{Kind: "rules", Body: "Run make test.", Note: "why", Tools: []string{}}}}
	if resp, body := e.json("POST", stepPath(a, "/result", ""), req); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	ps, err := e.k.St.Q().ProposalsOfTask(e.k.Ctx, task.ID)
	e.k.Must(err)
	if len(ps) != 1 || ps[0].Kind != "rules" || ps[0].Body != "Run make test." || e.k.Reload(task.ID).Status != "completed" {
		t.Fatalf("%+v", ps)
	}
}
