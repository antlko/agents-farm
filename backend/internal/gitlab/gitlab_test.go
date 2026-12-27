package gitlab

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

func fake(t *testing.T, h http.HandlerFunc) (*Client, string) {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(), srv.URL
}

func TestUserSendsPrivateTokenAndHidesIt(t *testing.T) {
	var hdr, auth string
	c, base := fake(t, func(w http.ResponseWriter, r *http.Request) {
		hdr, auth = r.Header.Get("PRIVATE-TOKEN"), r.Header.Get("Authorization")
		if r.URL.Path != "/api/v4/user" || hdr != "glpat-good" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"username":"ann"}`)
	})
	if u, err := c.User(context.Background(), base, "glpat-good"); err != nil || u != "ann" || auth != "" {
		t.Fatalf("%q %v auth=%q", u, err, auth)
	}
	_, err := c.User(context.Background(), base, "glpat-secret-bad")
	if err != ErrBadToken || strings.Contains(err.Error(), "secret-bad") {
		t.Fatalf("401: %v", err)
	}
	_, err = New().User(context.Background(), "http://127.0.0.1:1", "glpat-secret-bad")
	if err == nil || strings.Contains(err.Error(), "secret-bad") {
		t.Fatalf("unreachable: %v", err)
	}
}

func TestListReposPagesAndAccessLevels(t *testing.T) {
	var pages []string
	c, base := fake(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v4/projects" || q.Get("membership") != "true" || q.Get("archived") != "false" || q.Get("per_page") != "100" {
			t.Errorf("unexpected %s", r.URL)
		}
		pages = append(pages, q.Get("page"))
		n := 100
		if q.Get("page") == "2" {
			n = 3
		}
		var parts []string
		for i := 0; i < n; i++ {
			perm := `"permissions":{"project_access":{"access_level":20},"group_access":{"access_level":30}}`
			switch i {
			case 1:
				perm = `"permissions":{"project_access":{"access_level":20},"group_access":null}`
			case 2:
				perm = `"permissions":null`
			}
			parts = append(parts, fmt.Sprintf(`{"path_with_namespace":"grp/sub/p%s%d","web_url":"%s/grp/sub/p%s%d","default_branch":"main","visibility":"private","namespace":{"full_path":"grp/sub"},%s}`,
				q.Get("page"), i, "https://gl.example.com", q.Get("page"), i, perm))
		}
		fmt.Fprint(w, "["+strings.Join(parts, ",")+"]")
	})
	repos, truncated, err := c.ListRepos(context.Background(), base, "t", 1000)
	if err != nil || truncated || len(repos) != 103 || strings.Join(pages, ",") != "1,2" {
		t.Fatalf("%d %v %v %v", len(repos), truncated, err, pages)
	}
	if repos[0].CanPush == nil || !*repos[0].CanPush || repos[1].CanPush == nil || *repos[1].CanPush || repos[2].CanPush != nil || repos[0].Owner != "grp/sub" || !repos[0].Private {
		t.Fatalf("levels: %+v %+v %+v", repos[0], repos[1], repos[2])
	}
	if _, truncated, _ = c.ListRepos(context.Background(), base, "t", 10); !truncated {
		t.Fatal("not truncated")
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	c, base := fake(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	})
	if _, err := c.User(context.Background(), base, "glpat-x"); err == nil || hit {
		t.Fatalf("err=%v hit=%v", err, hit)
	}
}

func TestProjectPath(t *testing.T) {
	for _, c := range []struct{ base, url, want string }{
		{"https://gitlab.com", "https://gitlab.com/grp/sub/app", "grp/sub/app"},
		{"https://gitlab.com", "https://gitlab.com/grp/app.git", "grp/app"},
		{"https://h.example/gitlab", "https://h.example/gitlab/grp/app/", "grp/app"},
		{"https://h.example/gitlab", "https://h.example/grp/app", ""},
		{"https://gitlab.com", "https://gitlab.com/app", ""},
	} {
		got, ok := ProjectPath(c.base, c.url)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s %s: %q %v", c.base, c.url, got, ok)
		}
	}
}

func TestOpenMRCreatesAndFindsExisting(t *testing.T) {
	var body map[string]any
	var rawPath string
	existing := false
	c, base := fake(t, func(w http.ResponseWriter, r *http.Request) {
		rawPath = r.URL.EscapedPath()
		switch {
		case r.Method == "POST" && !existing:
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			w.WriteHeader(201)
			fmt.Fprint(w, `{"web_url":"https://gl.example.com/grp/app/-/merge_requests/7"}`)
		case r.Method == "POST":
			w.WriteHeader(409)
			fmt.Fprint(w, `{"message":["Another open merge request already exists for this source branch: !7"]}`)
		default:
			if r.URL.Query().Get("source_branch") != "farm/t-1" || r.URL.Query().Get("state") != "opened" {
				t.Errorf("lookup %s", r.URL)
			}
			fmt.Fprint(w, `[{"web_url":"https://gl.example.com/grp/app/-/merge_requests/7"}]`)
		}
	})
	mr := MR{Project: "grp/app", Source: "farm/t-1", Target: "main", Title: "T", Description: "D"}
	u, err := c.OpenMR(context.Background(), base, "t", mr)
	if err != nil || !strings.HasSuffix(u, "/merge_requests/7") || body["source_branch"] != "farm/t-1" || body["target_branch"] != "main" || body["title"] != "T" || body["description"] != "D" {
		t.Fatalf("%q %v %v", u, err, body)
	}
	if rawPath != "/api/v4/projects/grp%2Fapp/merge_requests" {
		t.Fatalf("path %s", rawPath)
	}
	existing = true
	if u, err = c.OpenMR(context.Background(), base, "t", mr); err != nil || !strings.HasSuffix(u, "/merge_requests/7") {
		t.Fatalf("existing: %q %v", u, err)
	}
}
