package gitx

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPasswordTravelsThroughAskpassOnly runs git against a smart-HTTP server
// that demands basic auth, using a GIT_ASKPASS helper that reads the env.
func TestPasswordTravelsThroughAskpassOnly(t *testing.T) {
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git missing")
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend not available")
	}
	bare, sha := bareWithMain(t)
	run(t, bare, "git", "config", "http.receivepack", "true")
	const user, pass = "farm-bot", "tok-SECRET-123456"
	cgiH := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(bare), "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=/dev/null"}}
	var seenURLs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenURLs = append(seenURLs, r.URL.String())
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="farm"`)
			w.WriteHeader(401)
			return
		}
		r.Header.Set("Remote-User", u) // lets receive-pack run
		cgiH.ServeHTTP(w, r)
	}))
	defer srv.Close()
	askpass := filepath.Join(t.TempDir(), "askpass.sh")
	os.WriteFile(askpass, []byte("#!/bin/sh\ncase \"$1\" in\n  Username*) printf '%s\\n' \"$"+EnvAskpassUser+"\" ;;\n  *) printf '%s\\n' \"$"+EnvAskpassPass+"\" ;;\nesac\n"), 0o755)
	g := &Git{AskPass: askpass}
	url := srv.URL + "/" + filepath.Base(bare)
	ctx := context.Background()

	if _, err := g.EnsureCache(ctx, t.TempDir(), url, nil); err == nil {
		t.Fatal("without a credential the fetch must fail")
	}
	cacheRoot := t.TempDir()
	cache, err := g.EnsureCache(ctx, cacheRoot, url, &Cred{user, pass})
	if err != nil {
		t.Fatalf("fetch with credential: %v", err)
	}
	if got, _ := g.ResolveBranch(ctx, cache, "main"); got != sha {
		t.Fatalf("cache has %q", got)
	}
	repo := filepath.Join(t.TempDir(), "repo")
	if err := g.Clone(ctx, cache, repo, sha, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repo, "n.txt"), []byte("n"), 0o644)
	if _, err := g.CommitAll(ctx, repo, "m", Identity{"a", "a@a"}); err != nil {
		t.Fatal(err)
	}
	if err := g.Push(ctx, repo, url, "farm/t1", &Cred{user, pass}); err != nil {
		t.Fatalf("push with credential: %v", err)
	}
	run(t, bare, "git", "rev-parse", "refs/heads/farm/t1")
	for _, u := range seenURLs {
		if strings.Contains(u, pass) || strings.Contains(u, user+"@") {
			t.Fatalf("credential leaked into a URL: %s", u)
		}
	}
	// the password is not stored in any git config or file under the cache or the clone
	for _, root := range []string{cacheRoot, repo} {
		filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
			if err == nil && fi.Mode().IsRegular() && fi.Size() < 1<<20 {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), pass) {
					t.Errorf("password found in %s", p)
				}
			}
			return nil
		})
	}
}

// TestAskpassRefusesRedirectToAnotherHost: server A answers 302 to server B.
// B must never see the account token.
func TestAskpassRefusesRedirectToAnotherHost(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	var bGotAuth bool
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := r.BasicAuth(); ok {
			bGotAuth = true
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="b"`)
		w.WriteHeader(401)
	}))
	defer b.Close()
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, b.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	defer a.Close()
	// farm-node itself is the askpass program in production; here a tiny shell
	// helper calls the same function through a test binary-free route.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	g := &Git{AskPass: self}
	t.Setenv("GITX_ASKPASS_HELPER", "1")
	_, err = g.EnsureCache(context.Background(), t.TempDir(), a.URL+"/r.git", &Cred{"oauth2", "glpat-ACCOUNT"})
	if err == nil {
		t.Fatal("the fetch must fail")
	}
	if bGotAuth {
		t.Fatal("the credential reached another host")
	}
}

// TestMain lets the test binary act as the GIT_ASKPASS program.
func TestMain(m *testing.M) {
	if os.Getenv(EnvAskpass) == "1" {
		os.Exit(AskpassMain(os.Args[1:], os.Getenv, os.Stdout))
	}
	os.Exit(m.Run())
}
