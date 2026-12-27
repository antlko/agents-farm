package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/github"
	"agent-farm/internal/protocol"
)

func gitPkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

// provider is a fake GitHub API plus a fake GitLab server in one: it records
// every request so tests can assert where a token went.
type provider struct {
	srv   *httptest.Server
	mu    sync.Mutex
	reqs  []string // "METHOD path" of every request
	auths []string // Authorization / PRIVATE-TOKEN / basic password of every request
	total int      // repositories served by /user/repos and /api/v4/projects
	// git side
	push string // "ok", "denied" or "unknown": answer to the receive-pack advertisement
	// API side: access level GitLab reports for grp/app, and push permission GitHub reports
	level  int
	ghPush bool
	userOK string // token accepted by the user calls
}

func newProvider(t *testing.T) *provider {
	p := &provider{total: 3, push: "ok", level: 30, ghPush: true, userOK: "good-token"}
	p.srv = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *provider) hits() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.reqs) }

func (p *provider) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	cred := firstOf(r.Header.Get("PRIVATE-TOKEN"), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if u, pw, ok := r.BasicAuth(); ok {
		cred = u + ":" + pw
	}
	p.mu.Lock()
	p.reqs = append(p.reqs, r.Method+" "+r.URL.EscapedPath()+" "+string(body))
	p.auths = append(p.auths, cred)
	p.mu.Unlock()
	pass := strings.TrimPrefix(cred, "oauth2:")
	pass = strings.TrimPrefix(pass, "x-access-token:")
	pass = strings.TrimPrefix(pass, "git:")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	switch {
	case r.URL.Path == "/user" || r.URL.Path == "/api/v4/user":
		if pass != p.userOK {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"login":"ann","username":"ann"}`)
	case r.URL.Path == "/user/repos":
		if pass != p.userOK {
			w.WriteHeader(401)
			return
		}
		var out []map[string]any
		for i := (page - 1) * 100; i < p.total && i < page*100; i++ {
			owner := []string{"zeta", "Acme", "beta"}[i%3]
			out = append(out, map[string]any{"full_name": fmt.Sprintf("%s/r%04d", owner, i), "html_url": fmt.Sprintf("https://github.com/%s/r%04d", owner, i),
				"default_branch": "main", "private": i%2 == 0, "owner": map[string]any{"login": owner}, "permissions": map[string]any{"push": i%5 != 0}})
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.URL.Path == "/api/v4/projects":
		if pass != p.userOK {
			w.WriteHeader(401)
			return
		}
		var out []map[string]any
		for i := (page - 1) * 100; i < p.total && i < page*100; i++ {
			out = append(out, map[string]any{"path_with_namespace": fmt.Sprintf("g/r%04d", i), "web_url": fmt.Sprintf("%s/g/r%04d", p.srv.URL, i),
				"default_branch": "main", "visibility": "private", "namespace": map[string]any{"full_path": "g"},
				"permissions": map[string]any{"project_access": map[string]any{"access_level": 30}}})
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.URL.EscapedPath() == "/api/v4/projects/grp%2Fapp":
		fmt.Fprintf(w, `{"permissions":{"project_access":{"access_level":%d}}}`, p.level)
	case r.URL.EscapedPath() == "/api/v4/projects/grp%2Fapp/merge_requests" && r.Method == "POST":
		w.WriteHeader(201)
		fmt.Fprint(w, `{"web_url":"`+p.srv.URL+`/grp/app/-/merge_requests/3"}`)
	case r.URL.Path == "/repos/acme/payments" && r.Method == "GET":
		fmt.Fprintf(w, `{"permissions":{"push":%v}}`, p.ghPush)
	case r.URL.Path == "/repos/acme/payments/pulls" && r.Method == "POST":
		w.WriteHeader(201)
		fmt.Fprint(w, `{"html_url":"https://github.com/acme/payments/pull/9"}`)
	case strings.HasSuffix(r.URL.Path, "/info/refs"):
		if pass != "good-token" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Query().Get("service") == "git-receive-pack" {
			switch p.push {
			case "denied":
				w.WriteHeader(403)
			case "unknown":
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html>")
			default:
				w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
				fmt.Fprint(w, gitPkt("# service=git-receive-pack\n")+"0000")
			}
			return
		}
		fmt.Fprint(w, gitPkt("# service=git-upload-pack\n")+"0000"+
			gitPkt("1111111111111111111111111111111111111111 HEAD\x00symref=HEAD:refs/heads/main\n")+
			gitPkt("1111111111111111111111111111111111111111 refs/heads/main\n")+"0000")
	default:
		w.WriteHeader(404)
	}
}

func firstOf(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// githubEnv returns a signed-in env whose GitHub API is the fake provider.
func githubEnv(t *testing.T) (*env, *provider) {
	e := newEnv(t)
	e.signUp()
	p := newProvider(t)
	e.app.GH = github.New(p.srv.URL)
	return e, p
}

func (e *env) addAccount(provider, base, name, token string) dto.GitAccount {
	e.t.Helper()
	var g dto.GitAccount
	e.mustStatus(e.browser("POST", "/api/git-accounts", dto.GitAccountCreate{Provider: provider, BaseURL: base, Name: name, Token: token}), 201).JSON(&g)
	return g
}

func TestGitHubAccountLifecycle(t *testing.T) {
	e, p := githubEnv(t)
	// a bad token is refused and nothing is saved
	r := e.browser("POST", "/api/git-accounts", dto.GitAccountCreate{Provider: "github", Name: "personal", Token: "ghp_wrong"})
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), `"token"`) || strings.Contains(string(r.Body), "ghp_wrong") {
		t.Fatalf("bad token: %d %s", r.StatusCode, r.Body)
	}
	var none []dto.GitAccount
	e.mustStatus(e.browser("GET", "/api/git-accounts", nil), 200).JSON(&none)
	if none == nil || len(none) != 0 {
		t.Fatalf("saved after a bad token: %+v", none)
	}
	for name, body := range map[string]dto.GitAccountCreate{
		"name":     {Provider: "github", Name: " ", Token: "good-token"},
		"base_url": {Provider: "github", BaseURL: "https://ghe.example.com", Name: "x", Token: "good-token"},
		"token":    {Provider: "github", Name: "x", Token: " "},
		"provider": {Provider: "gitea", Name: "x", Token: "good-token"},
	} {
		if r := e.browser("POST", "/api/git-accounts", body); r.StatusCode != 400 || !strings.Contains(string(r.Body), `"`+name+`"`) {
			t.Errorf("%s: %d %s", name, r.StatusCode, r.Body)
		}
	}
	// connect
	cr := e.mustStatus(e.browser("POST", "/api/git-accounts", dto.GitAccountCreate{Provider: "github", Name: "personal", Token: "good-token"}), 201)
	var g dto.GitAccount
	cr.JSON(&g)
	if g.Provider != "github" || g.BaseURL != "https://github.com" || g.Username != "ann" || g.CheckedAt == nil || g.CheckError != "" || g.Repositories != 0 {
		t.Fatalf("account %+v", g)
	}
	if strings.Contains(string(cr.Body), "good-token") {
		t.Fatal("the token is in the response")
	}
	if r := e.browser("POST", "/api/git-accounts", dto.GitAccountCreate{Provider: "github", Name: "personal", Token: "good-token"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "already exists") {
		t.Fatalf("duplicate: %d %s", r.StatusCode, r.Body)
	}
	// the token is stored encrypted, bound to the account id
	row, err := e.k.St.Q().GitAccountByID(e.k.Ctx, g.ID)
	if err != nil || len(row.TokenEnc) == 0 || strings.Contains(string(row.TokenEnc), "good-token") {
		t.Fatalf("stored %v %q", err, row.TokenEnc)
	}
	// rename, then replace the token (checked first)
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/git-accounts/%d", g.ID), `{}`), 400)
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/git-accounts/%d", g.ID), dto.GitAccountPatch{Name: ptr("work")}), 200).JSON(&g)
	if g.Name != "work" {
		t.Fatalf("rename %+v", g)
	}
	if r := e.browser("PATCH", fmt.Sprintf("/api/git-accounts/%d", g.ID), dto.GitAccountPatch{Token: ptr("ghp_wrong")}); r.StatusCode != 400 || strings.Contains(string(r.Body), "ghp_wrong") {
		t.Fatalf("patch bad token: %d %s", r.StatusCode, r.Body)
	}
	p.userOK = "new-token"
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/git-accounts/%d", g.ID), dto.GitAccountPatch{Token: ptr("new-token")}), 200)
	var list []dto.GitRepo
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/git-accounts/%d/repositories", g.ID), nil), 200).JSON(&list)
	if len(list) != 3 {
		t.Fatalf("repos with the new token: %d", len(list))
	}
	e.mustStatus(e.browser("GET", "/api/git-accounts/999/repositories", nil), 404)
	// the page can show why a token stopped working
	p.userOK = "revoked"
	if r := e.browser("GET", fmt.Sprintf("/api/git-accounts/%d/repositories", g.ID), nil); r.StatusCode != 400 || !strings.Contains(string(r.Body), "rejected") || strings.Contains(string(r.Body), "new-token") {
		t.Fatalf("revoked: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("GET", "/api/git-accounts", nil), 200).JSON(&none)
	if len(none) != 1 || none[0].CheckError == "" || strings.Contains(none[0].CheckError, "new-token") {
		t.Fatalf("check error %+v", none)
	}
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/git-accounts/%d", g.ID), nil), 204)
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/git-accounts/%d", g.ID), nil), 404)
	// signed-out calls are refused
	if r := e.req(newBrowser(), "GET", "/api/git-accounts", nil, nil); r.StatusCode != 401 {
		t.Fatalf("anonymous: %d", r.StatusCode)
	}
}

func TestGitHubRepositoryListIsSortedAndCutAtAThousand(t *testing.T) {
	e, p := githubEnv(t)
	g := e.addAccount("github", "", "personal", "good-token")
	p.total = 7
	var list []dto.GitRepo
	r := e.mustStatus(e.browser("GET", fmt.Sprintf("/api/git-accounts/%d/repositories", g.ID), nil), 200)
	r.JSON(&list)
	if r.Header.Get(dto.HeaderTruncated) != "" || len(list) != 7 {
		t.Fatalf("short list: %d %q", len(list), r.Header.Get(dto.HeaderTruncated))
	}
	for i := 1; i < len(list); i++ {
		a, b := list[i-1], list[i]
		if strings.ToLower(a.Owner) > strings.ToLower(b.Owner) || (a.Owner == b.Owner && a.FullName > b.FullName) {
			t.Fatalf("not sorted by owner then name: %v before %v", a.FullName, b.FullName)
		}
	}
	if list[0].Owner != "Acme" || list[0].CanPush == nil {
		t.Fatalf("first %+v", list[0])
	}
	p.total = 1005
	r = e.mustStatus(e.browser("GET", fmt.Sprintf("/api/git-accounts/%d/repositories", g.ID), nil), 200)
	r.JSON(&list)
	if len(list) != 1000 || r.Header.Get(dto.HeaderTruncated) != "true" {
		t.Fatalf("cut: %d %q", len(list), r.Header.Get(dto.HeaderTruncated))
	}
}

func TestGitLabAccountLinkingCredentialsAndMergeRequest(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	p := newProvider(t)
	if r := e.browser("POST", "/api/git-accounts", dto.GitAccountCreate{Provider: "gitlab", BaseURL: "http://gitlab.com", Name: "x", Token: "good-token"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), "base_url") {
		t.Fatalf("public http: %d %s", r.StatusCode, r.Body)
	}
	g := e.addAccount("gitlab", p.srv.URL+"/", "work gitlab", "good-token")
	if g.Provider != "gitlab" || g.BaseURL != p.srv.URL || g.Username != "ann" {
		t.Fatalf("account %+v", g)
	}
	p.mu.Lock()
	if p.auths[len(p.auths)-1] != "good-token" {
		t.Errorf("the token goes in PRIVATE-TOKEN: %q", p.auths[len(p.auths)-1])
	}
	p.mu.Unlock()

	// a repository on another host cannot use the account
	r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "bad", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://gitlab.com/grp/app", GitAccountID: &g.ID}}})
	if r.StatusCode != 400 || !strings.Contains(string(r.Body), "repositories") || !strings.Contains(string(r.Body), p.srv.URL) {
		t.Fatalf("other host: %d %s", r.StatusCode, r.Body)
	}
	if r := e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "bad", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: p.srv.URL + "/grp/app", GitAccountID: ptr(int64(999))}}}); r.StatusCode != 400 {
		t.Fatalf("unknown account: %d %s", r.StatusCode, r.Body)
	}

	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "app", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: p.srv.URL + "/grp/app", GitAccountID: &g.ID}}}), 201).JSON(&proj)
	rep := proj.Repositories[0]
	if rep.Provider != "gitlab" || rep.GitAccountID == nil || *rep.GitAccountID != g.ID || rep.HasToken {
		t.Fatalf("repository %+v", rep)
	}
	var accs []dto.GitAccount
	e.mustStatus(e.browser("GET", "/api/git-accounts", nil), 200).JSON(&accs)
	if accs[0].Repositories != 1 {
		t.Fatalf("count %+v", accs)
	}

	// the worker's credential call hands out the account token (user oauth2)
	n := e.newWorker("vm")
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: rep.ID, Description: "d", PipelineName: "Quick fix"}), 201).JSON(&task)
	a := n.claimOrFail()
	var sec protocol.SecretsResponse
	e.mustStatus(n.call("POST", stepURL(a, protocol.SuffixSecrets, ""), nil), 200).JSON(&sec)
	if sec.Git == nil || sec.Git.Username != "oauth2" || sec.Git.Password != "good-token" {
		t.Fatalf("credential %+v", sec.Git)
	}

	// the merge request is opened with the account token on the account's host
	stored, err := e.k.St.Q().RepositoryByID(e.k.Ctx, rep.ID)
	if err != nil {
		t.Fatal(err)
	}
	url, err := e.k.F.OpenPR(e.k.Ctx, flow.PRInput{Repo: stored, Branch: "farm/task-1-x", Base: "main", Title: "T", Body: "B"})
	if err != nil || !strings.HasSuffix(url, "/grp/app/-/merge_requests/3") {
		t.Fatalf("merge request %q %v", url, err)
	}
	p.mu.Lock()
	last := p.reqs[len(p.reqs)-1]
	lastAuth := p.auths[len(p.auths)-1]
	p.mu.Unlock()
	if !strings.HasPrefix(last, "POST /api/v4/projects/grp%2Fapp/merge_requests ") || !strings.Contains(last, `"source_branch":"farm/task-1-x"`) || lastAuth != "good-token" {
		t.Fatalf("mr request %q auth %q", last, lastAuth)
	}

	// moving the repository to another origin drops the link and the provider
	var out dto.Repository
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{URL: ptr("https://gitlab.com/grp/app")}), 200).JSON(&out)
	if out.GitAccountID != nil || out.Provider != "git" || out.HasToken {
		t.Fatalf("after move %+v", out)
	}
	stored, _ = e.k.St.Q().RepositoryByID(e.k.Ctx, rep.ID)
	if _, tok, ok, err := e.app.RepoCredentialsForTest(e.k.Ctx, stored); ok || tok != "" || err != nil {
		t.Fatalf("a moved repository still has a credential: %v %v", ok, err)
	}
	// link it back (same origin as the account), then unlink with 0
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{URL: ptr(p.srv.URL + "/grp/app"), GitAccountID: &g.ID}), 200).JSON(&out)
	if out.GitAccountID == nil || out.Provider != "gitlab" {
		t.Fatalf("relinked %+v", out)
	}
	if r := e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{GitAccountID: ptr(int64(999))}); r.StatusCode != 400 {
		t.Fatalf("link unknown: %d", r.StatusCode)
	}
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{GitAccountID: ptr(int64(0))}), 200).JSON(&out)
	if out.GitAccountID != nil || out.Provider != "git" {
		t.Fatalf("unlinked %+v", out)
	}
}

func TestGitHubAccountOpensPullRequestAndHandsOutCredential(t *testing.T) {
	e, p := githubEnv(t)
	g := e.addAccount("github", "", "personal", "good-token")
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "pay", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://github.com/acme/payments", GitAccountID: &g.ID}}}), 201).JSON(&proj)
	rep := proj.Repositories[0]
	if rep.Provider != "github" || rep.HasToken || rep.GitAccountID == nil {
		t.Fatalf("repo %+v", rep)
	}
	stored, _ := e.k.St.Q().RepositoryByID(e.k.Ctx, rep.ID)
	u, tok, ok, err := e.app.RepoCredentialsForTest(e.k.Ctx, stored)
	if err != nil || !ok || u != "x-access-token" || tok != "good-token" {
		t.Fatalf("credential %q %q %v %v", u, tok, ok, err)
	}
	url, err := e.k.F.OpenPR(e.k.Ctx, flow.PRInput{Repo: stored, Branch: "farm/t", Base: "main", Title: "T", Body: "B"})
	if err != nil || url != "https://github.com/acme/payments/pull/9" {
		t.Fatalf("pr %q %v", url, err)
	}
	p.mu.Lock()
	if p.auths[len(p.auths)-1] != "good-token" {
		t.Errorf("pull request auth %q", p.auths[len(p.auths)-1])
	}
	p.mu.Unlock()
	// the repository's own token wins over the account's
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{Token: ptr("own-token")}), 200)
	stored, _ = e.k.St.Q().RepositoryByID(e.k.Ctx, rep.ID)
	if _, tok, _, _ := e.app.RepoCredentialsForTest(e.k.Ctx, stored); tok != "own-token" {
		t.Fatalf("own token should win, got %q", tok)
	}
	// http:// on the account's host never gets the account token
	var out dto.Repository
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{Token: ptr("")}), 200)
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{URL: ptr("http://github.com/acme/payments")}), 200).JSON(&out)
	if out.GitAccountID != nil || out.HasToken {
		t.Fatalf("http://github.com kept the account: %+v", out)
	}
	stored, _ = e.k.St.Q().RepositoryByID(e.k.Ctx, rep.ID)
	if _, tok, ok, _ := e.app.RepoCredentialsForTest(e.k.Ctx, stored); ok || tok != "" {
		t.Fatal("clear-text origin got a token")
	}
	if r := e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, rep.ID), dto.RepositoryPatch{GitAccountID: &g.ID}); r.StatusCode != 400 {
		t.Fatalf("linking an http:// repository to the https account: %d %s", r.StatusCode, r.Body)
	}
}

func TestPatchRepositoryDropsSavedTokenWhenTheOriginChanges(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/team/shop", Token: "tok_saved"}}}), 201).JSON(&proj)
	url := fmt.Sprintf("/api/projects/%d/repositories/%d", proj.ID, proj.Repositories[0].ID)
	var out dto.Repository
	check := func(body dto.RepositoryPatch, wantToken bool, what string) {
		t.Helper()
		e.mustStatus(e.browser("PATCH", url, body), 200).JSON(&out)
		if out.HasToken != wantToken {
			t.Fatalf("%s: has_token=%v", what, out.HasToken)
		}
	}
	check(dto.RepositoryPatch{BaseBranch: ptr("dev")}, true, "branch only")
	check(dto.RepositoryPatch{URL: ptr("https://git.example.com/team/shop2")}, true, "same origin, other path")
	check(dto.RepositoryPatch{URL: ptr("https://git.example.com:8443/team/shop2")}, false, "other port")
	check(dto.RepositoryPatch{URL: ptr("https://git.example.com/team/shop2"), Token: ptr("tok_new")}, true, "new origin with a new token")
	check(dto.RepositoryPatch{URL: ptr("http://git.example.com/team/shop2")}, false, "other scheme")
}

func TestCheckAccessUsesSavedTokensOnlyForTheirOwnOrigin(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	home, evil := newProvider(t), newProvider(t)
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: home.srv.URL + "/team/app", Token: "good-token"}}}), 201).JSON(&proj)
	rid := proj.Repositories[0].ID
	check := func(req dto.RepoCheckRequest) dto.RepoCheckResponse {
		t.Helper()
		var c dto.RepoCheckResponse
		e.mustStatus(e.browser("POST", "/api/repositories/check", req), 200).JSON(&c)
		return c
	}
	// the saved repository token is not sent to another server
	c := check(dto.RepoCheckRequest{URL: evil.srv.URL + "/team/app", RepositoryID: &rid})
	if c.OK || !strings.Contains(c.Message, "saved token was not used") || evil.hits() != 0 {
		t.Fatalf("other origin: %+v hits=%d", c, evil.hits())
	}
	// not even for another path on the repository's own server, without an account
	if c := check(dto.RepoCheckRequest{URL: home.srv.URL + "/team/other", RepositoryID: &rid}); c.OK {
		t.Fatalf("other path: %+v", c)
	}
	// a git account of another origin is not used either
	acct := newProvider(t)
	g := e.addAccount("gitlab", acct.srv.URL, "lab", "good-token")
	before := acct.hits()
	if c := check(dto.RepoCheckRequest{URL: evil.srv.URL + "/team/app", GitAccountID: &g.ID}); c.OK || !strings.Contains(c.Message, "not for this address") || evil.hits() != 0 {
		t.Fatalf("account, other origin: %+v hits=%d", c, evil.hits())
	}
	if acct.hits() != before {
		t.Fatalf("the account's server was contacted for a check of another address")
	}
	// the saved token of the repository itself works, and the write answer follows the server
	for _, tc := range []struct {
		push  string
		write string
		msg   string
	}{
		{"ok", "true", "The farm can read and push to this repository."},
		{"denied", "false", "The farm can read this repository but cannot push. Give the token write access to contents."},
		{"unknown", "nil", "The farm can read this repository. It could not confirm that it can push."},
	} {
		home.push = tc.push
		c := check(dto.RepoCheckRequest{URL: home.srv.URL + "/team/app", RepositoryID: &rid})
		got := "nil"
		if c.CanWrite != nil {
			got = fmt.Sprint(*c.CanWrite)
		}
		if !c.OK || !c.CanRead || got != tc.write || c.Message != tc.msg || c.DefaultBranch != "main" {
			t.Fatalf("push=%s: %+v", tc.push, c)
		}
	}
	// a token in the request wins over the saved one
	home.push = "ok"
	if c := check(dto.RepoCheckRequest{URL: home.srv.URL + "/team/app", RepositoryID: &rid, Token: "wrong"}); c.OK {
		t.Fatalf("the request token should win: %+v", c)
	}
	// no token at all: readable but never writable
	if c := check(dto.RepoCheckRequest{URL: home.srv.URL + "/team/app"}); c.OK {
		t.Fatalf("no token: %+v", c)
	}
}

func TestCheckAccessWithAnAccountCombinesGitAndApi(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	p := newProvider(t)
	g := e.addAccount("gitlab", p.srv.URL, "lab", "good-token")
	check := func() dto.RepoCheckResponse {
		var c dto.RepoCheckResponse
		e.mustStatus(e.browser("POST", "/api/repositories/check", dto.RepoCheckRequest{URL: p.srv.URL + "/grp/app", GitAccountID: &g.ID}), 200).JSON(&c)
		return c
	}
	c := check()
	if !c.OK || c.Provider != "gitlab" || c.CanWrite == nil || !*c.CanWrite {
		t.Fatalf("both agree: %+v", c)
	}
	p.mu.Lock()
	sawBasic := false
	for _, a := range p.auths {
		sawBasic = sawBasic || a == "oauth2:good-token"
	}
	p.mu.Unlock()
	if !sawBasic {
		t.Fatal("the account token was not sent as oauth2 basic auth")
	}
	p.level = 20 // the API says reporter, the git server still offers receive-pack
	if c := check(); !c.OK || c.CanWrite != nil || !strings.Contains(c.Message, "could not confirm") {
		t.Fatalf("disagree must be unknown: %+v", c)
	}
	p.push = "denied"
	if c := check(); c.CanWrite == nil || *c.CanWrite {
		t.Fatalf("both say no: %+v", c)
	}
}

func TestDeletingAnAccountNamesActiveProjectsAndClearsArchivedOnes(t *testing.T) {
	e, _ := githubEnv(t)
	g := e.addAccount("github", "", "personal", "good-token")
	mk := func(name, repo string) dto.Project {
		var pr dto.Project
		e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: name, AllWorkers: true,
			Repositories: []dto.RepositoryInput{{URL: repo, GitAccountID: &g.ID}}}), 201).JSON(&pr)
		return pr
	}
	active, old := mk("active one", "https://github.com/acme/payments"), mk("old one", "https://github.com/acme/legacy")
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/projects/%d", old.ID), nil), 204) // archived, but still linked
	r := e.browser("DELETE", fmt.Sprintf("/api/git-accounts/%d", g.ID), nil)
	var eb dto.ErrorBody
	r.JSON(&eb)
	if r.StatusCode != 409 || eb.Error != dto.ErrGitAccountInUse || !strings.Contains(eb.Message, "active one") || strings.Contains(eb.Message, "old one") {
		t.Fatalf("in use: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("PATCH", fmt.Sprintf("/api/projects/%d/repositories/%d", active.ID, active.Repositories[0].ID), dto.RepositoryPatch{GitAccountID: ptr(int64(0))}), 200)
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/git-accounts/%d", g.ID), nil), 204)
	rep, err := e.k.St.Q().RepositoryByID(e.k.Ctx, old.Repositories[0].ID)
	if err != nil || rep.GitAccountID != nil {
		t.Fatalf("the archived project's link should be cleared: %v %+v", err, rep.GitAccountID)
	}
}
