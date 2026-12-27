package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseRepo(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/payments":     "acme/payments",
		"https://github.com/acme/payments.git": "acme/payments",
		"https://github.com/acme/payments/":    "acme/payments",
	} {
		o, n, ok := ParseRepo(in)
		if !ok || o+"/"+n != want {
			t.Errorf("%s: %s/%s %v", in, o, n, ok)
		}
	}
	for _, bad := range []string{"https://gitlab.com/a/b", "https://github.com/acme", "file:///x", "::"} {
		if _, _, ok := ParseRepo(bad); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

func fake(t *testing.T, h http.HandlerFunc) *Client {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL)
}

func TestOpenPRCreates(t *testing.T) {
	var got map[string]any
	var auth, ver, ua string
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/repos/acme/payments/pulls" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		auth, ver, ua = r.Header.Get("Authorization"), r.Header.Get("X-GitHub-Api-Version"), r.Header.Get("User-Agent")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(201)
		fmt.Fprint(w, `{"html_url":"https://github.com/acme/payments/pull/84"}`)
	})
	u, err := c.OpenPR(context.Background(), "ghp_tok", PR{Owner: "acme", Repo: "payments", Head: "farm/task-1-x", Base: "main", Title: "T", Body: "B"})
	if err != nil || u != "https://github.com/acme/payments/pull/84" {
		t.Fatalf("%q %v", u, err)
	}
	if auth != "Bearer ghp_tok" || ver == "" || ua == "" || got["head"] != "farm/task-1-x" || got["base"] != "main" || got["title"] != "T" {
		t.Fatalf("request: auth=%q body=%v", auth, got)
	}
}

func TestOpenPRFindsExisting(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(422)
			fmt.Fprint(w, `{"message":"Validation Failed","errors":[{"message":"A pull request already exists for acme:farm/task-1-x."}]}`)
			return
		}
		if r.URL.Query().Get("head") != "acme:farm/task-1-x" || r.URL.Query().Get("state") != "open" {
			t.Errorf("query %v", r.URL.Query())
		}
		fmt.Fprint(w, `[{"html_url":"https://github.com/acme/payments/pull/7"}]`)
	})
	u, err := c.OpenPR(context.Background(), "t", PR{Owner: "acme", Repo: "payments", Head: "farm/task-1-x", Base: "main", Title: "T"})
	if err != nil || !strings.HasSuffix(u, "/pull/7") {
		t.Fatalf("%q %v", u, err)
	}
}

func TestOpenPRErrorsAreActionable(t *testing.T) {
	for status, want := range map[int]string{401: "rejected the access token", 403: "Pull requests: write", 404: "cannot find acme/payments", 500: "answered 500"} {
		c := fake(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, `{"message":"nope"}`)
		})
		_, err := c.OpenPR(context.Background(), "t", PR{Owner: "acme", Repo: "payments", Head: "h", Base: "main"})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %v (want %q)", status, err, want)
		}
	}
	// the token never appears in an error
	c := fake(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	_, err := c.OpenPR(context.Background(), "ghp_secret_value", PR{Owner: "a", Repo: "b"})
	if err == nil || strings.Contains(err.Error(), "ghp_secret_value") {
		t.Fatalf("token leaked: %v", err)
	}
	// unreachable server
	c = New("http://127.0.0.1:1")
	if _, err := c.OpenPR(context.Background(), "t", PR{Owner: "a", Repo: "b"}); err == nil || !strings.Contains(err.Error(), "cannot reach GitHub") {
		t.Fatalf("unreachable: %v", err)
	}
}

func pkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

func TestListRefs(t *testing.T) {
	var gotAuth, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotQuery = r.Header.Get("Authorization"), r.URL.RawQuery
		if r.URL.Path != "/org/repo/info/refs" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, pkt("# service=git-upload-pack\n")+"0000"+
			pkt("1111111111111111111111111111111111111111 HEAD\x00multi_ack symref=HEAD:refs/heads/develop agent=git/2\n")+
			pkt("1111111111111111111111111111111111111111 refs/heads/develop\n")+
			pkt("2222222222222222222222222222222222222222 refs/heads/main\n")+
			pkt("3333333333333333333333333333333333333333 refs/tags/v1\n")+"0000")
	}))
	defer srv.Close()
	refs, err := ListRefs(context.Background(), srv.Client(), srv.URL+"/org/repo", "git", "tok")
	if err != nil || refs.DefaultBranch != "develop" || strings.Join(refs.Branches, ",") != "develop,main" {
		t.Fatalf("%+v %v", refs, err)
	}
	if gotQuery != "service=git-upload-pack" || !strings.HasPrefix(gotAuth, "Basic ") {
		t.Fatalf("query=%q auth=%q", gotQuery, gotAuth)
	}
	if _, err := ListRefs(context.Background(), srv.Client(), srv.URL+"/org/missing", "", ""); err == nil || !strings.Contains(err.Error(), "No git repository") {
		t.Fatalf("404: %v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>hello</html>") }))
	defer bad.Close()
	if _, err := ListRefs(context.Background(), bad.Client(), bad.URL, "", ""); err == nil || !strings.Contains(err.Error(), "did not answer like a git server") {
		t.Fatalf("html: %v", err)
	}
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer auth.Close()
	if _, err := ListRefs(context.Background(), auth.Client(), auth.URL, "", ""); err == nil || !strings.Contains(err.Error(), "needs an access token") {
		t.Fatalf("401: %v", err)
	}
}

func TestListRefsDoesNotLeaveTheHost(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	_, err := ListRefs(context.Background(), srv.Client(), srv.URL+"/org/repo", "git", "tok")
	if err == nil || !strings.Contains(err.Error(), "redirects") || hit {
		t.Fatalf("err=%v hit=%v", err, hit)
	}
}
