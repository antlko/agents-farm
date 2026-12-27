package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUserAndBadToken(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user" || r.Header.Get("Authorization") != "Bearer ghp_good" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"login":"ann"}`)
	})
	if u, err := c.User(context.Background(), "ghp_good"); err != nil || u != "ann" {
		t.Fatalf("%q %v", u, err)
	}
	_, err := c.User(context.Background(), "ghp_secret_bad")
	if err != ErrBadToken || strings.Contains(err.Error(), "ghp_secret_bad") {
		t.Fatalf("401: %v", err)
	}
}

func TestListReposPagesAndPermissions(t *testing.T) {
	var pages []string
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		pages = append(pages, r.URL.Query().Get("page")+"/"+r.URL.Query().Get("per_page"))
		var parts []string
		n := 100
		if r.URL.Query().Get("page") == "3" {
			n = 5
		}
		for i := 0; i < n; i++ {
			perm := `,"permissions":{"push":true}`
			if i == 1 {
				perm = ""
			}
			arch := "false"
			if i == 2 {
				arch = "true"
			}
			parts = append(parts, fmt.Sprintf(`{"full_name":"o/r%s%d","html_url":"https://github.com/o/r%s%d","default_branch":"main","private":true,"archived":%s,"owner":{"login":"o"}%s}`,
				r.URL.Query().Get("page"), i, r.URL.Query().Get("page"), i, arch, perm))
		}
		fmt.Fprint(w, "["+strings.Join(parts, ",")+"]")
	})
	repos, truncated, err := c.ListRepos(context.Background(), "tok", 1000)
	if err != nil || truncated || len(repos) != 100+100+5-3 {
		t.Fatalf("%d %v %v (pages %v)", len(repos), truncated, err, pages)
	}
	if strings.Join(pages, ",") != "1/100,2/100,3/100" {
		t.Fatalf("pages %v", pages)
	}
	if repos[0].CanPush == nil || !*repos[0].CanPush || repos[1].CanPush != nil || repos[0].Owner != "o" {
		t.Fatalf("permissions: %+v %+v", repos[0], repos[1])
	}
	cut, truncated, err := c.ListRepos(context.Background(), "tok", 150)
	if err != nil || !truncated || len(cut) != 150 {
		t.Fatalf("cut: %d %v %v", len(cut), truncated, err)
	}
}

func TestAccountCallsDoNotFollowRedirects(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	c := fake(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL+"/user", http.StatusFound) })
	if _, err := c.User(context.Background(), "ghp_x"); err == nil || hit {
		t.Fatalf("err=%v hit=%v", err, hit)
	}
	if _, _, err := c.ListRepos(context.Background(), "ghp_x", 10); err == nil || hit {
		t.Fatalf("err=%v hit=%v", err, hit)
	}
}

func TestCanPushAndPushAdvert(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/rw":
			fmt.Fprint(w, `{"permissions":{"push":true}}`)
		case "/repos/o/ro":
			fmt.Fprint(w, `{"permissions":{"push":false}}`)
		case "/repos/o/none":
			fmt.Fprint(w, `{}`)
		default:
			w.WriteHeader(404)
		}
	})
	for name, want := range map[string]string{"rw": "true", "ro": "false", "none": "nil"} {
		got, err := c.CanPush(context.Background(), "t", "o", name)
		s := "nil"
		if got != nil {
			s = fmt.Sprint(*got)
		}
		if err != nil || s != want {
			t.Errorf("%s: %s %v", name, s, err)
		}
	}
	git := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/o/rw/info/refs":
			w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
			fmt.Fprint(w, pkt("# service=git-receive-pack\n")+"0000")
		case "/o/ro/info/refs":
			w.WriteHeader(403)
		default:
			w.Header().Set("Content-Type", "text/html")
		}
	}))
	defer git.Close()
	for path, want := range map[string]string{"/o/rw": "true", "/o/ro": "false", "/o/odd": "nil"} {
		got := PushAdvert(context.Background(), git.Client(), git.URL+path, "git", "t")
		s := "nil"
		if got != nil {
			s = fmt.Sprint(*got)
		}
		if s != want {
			t.Errorf("%s: %s", path, s)
		}
	}
}

func TestPushAdvertFollowsSameOriginRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect left the origin")
	}))
	defer other.Close()
	git := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/o/rw/info/refs":
			http.Redirect(w, r, "/o/rw.git/info/refs?service=git-receive-pack", http.StatusMovedPermanently)
		case "/o/rw.git/info/refs":
			if _, _, ok := r.BasicAuth(); !ok {
				w.WriteHeader(401)
				return
			}
			w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
			fmt.Fprint(w, pkt("# service=git-receive-pack\n")+"0000")
		case "/o/away/info/refs":
			http.Redirect(w, r, other.URL+"/x", http.StatusMovedPermanently)
		}
	}))
	defer git.Close()
	if got := PushAdvert(context.Background(), git.Client(), git.URL+"/o/rw", "git", "t"); got == nil || !*got {
		t.Errorf("same-origin 301: %v", got)
	}
	if got := PushAdvert(context.Background(), git.Client(), git.URL+"/o/away", "git", "t"); got != nil {
		t.Errorf("cross-origin 301: %v", got)
	}
}
