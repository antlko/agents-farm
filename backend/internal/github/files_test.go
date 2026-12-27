package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/farmfiles"
)

const (
	tok    = "ghp_very_secret"
	commit = "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d"
)

// repo is a fake GitHub with one repository, acme/farm. A test changes the answer
// of single addresses with special.
type repo struct {
	t       *testing.T
	files   map[string]string // path in the repository to body
	extra   map[string][]map[string]any
	special map[string]http.HandlerFunc

	mu       sync.Mutex
	calls    []string
	now, max int // blob requests at the same time
}

func sha(path string) string { return fmt.Sprintf("%040x", []byte(path)[max(0, len(path)-20):]) }

func (g *repo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.calls = append(g.calls, r.Method+" "+r.URL.RequestURI())
	g.mu.Unlock()
	if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+tok {
		g.t.Errorf("%s %s with %q", r.Method, r.URL, r.Header.Get("Authorization"))
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/farm")
	if h := g.special[path]; h != nil {
		h(w, r)
		return
	}
	switch {
	case !ok:
	case path == "/commits/main" || path == "/commits/feature/x":
		fmt.Fprintf(w, `{"sha":%q,"files":[{"sha":"other"}]}`, commit)
		return
	case strings.HasPrefix(path, "/contents/"):
		if r.URL.Query().Get("ref") != commit {
			g.t.Errorf("%s is not read at the commit", r.URL)
		}
		dir := strings.TrimPrefix(path, "/contents/") + "/"
		list := append([]map[string]any{}, g.extra[strings.TrimSuffix(dir, "/")]...)
		for p, body := range g.files {
			if name, ok := strings.CutPrefix(p, dir); ok && !strings.Contains(name, "/") {
				list = append(list, map[string]any{"name": name, "type": "file", "sha": sha(p), "size": len(body),
					"git_url": "https://evil.example/git/blobs/" + sha(p), "download_url": "https://evil.example/" + p})
			}
		}
		if len(list) == 0 {
			break
		}
		_ = json.NewEncoder(w).Encode(list)
		return
	case strings.HasPrefix(path, "/git/blobs/"):
		for p, body := range g.files {
			if sha(p) != strings.TrimPrefix(path, "/git/blobs/") {
				continue
			}
			g.mu.Lock()
			g.now++
			g.max = max(g.max, g.now)
			g.mu.Unlock()
			time.Sleep(2 * time.Millisecond)
			g.mu.Lock()
			g.now--
			g.mu.Unlock()
			b := base64.StdEncoding.EncodeToString([]byte(body))
			var lines []string
			for ; len(b) > 60; b = b[60:] {
				lines = append(lines, b[:60])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"content": strings.Join(append(lines, b), "\n") + "\n", "encoding": "base64", "size": len(body)})
			return
		}
	}
	w.WriteHeader(404)
	fmt.Fprint(w, `{"message":"Not Found"}`)
}

func newRepo(t *testing.T) (*repo, *Client) {
	g := &repo{t: t, files: map[string]string{"pipelines/a.yaml": "name: A\n", "pipelines/README.md": "x", "agents/x.md": "---\n" + strings.Repeat("é", 100), "src/main.go": "x"},
		extra: map[string][]map[string]any{}, special: map[string]http.HandlerFunc{}}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return g, New(srv.URL)
}

func read(c *Client, branch, folder string) (string, map[string]string, []string, error) {
	sha, files, errs, err := c.ReadFiles(context.Background(), tok, "acme", "farm", branch, folder)
	got := map[string]string{}
	for _, f := range files {
		got[f.Path] = f.Body
	}
	var problems []string
	for _, e := range errs {
		problems = append(problems, e.Error())
	}
	return sha, got, problems, err
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code); fmt.Fprint(w, `{"message":"no"}`) }
}

func TestReadFiles(t *testing.T) {
	g, c := newRepo(t)
	sha, files, problems, err := read(c, "main", "")
	if err != nil || len(problems) > 0 || sha != commit {
		t.Fatal(sha, problems, err)
	}
	// the README is not fetched, src is not even listed, texts does not exist
	if len(files) != 3 || files["pipelines/a.yaml"] != g.files["pipelines/a.yaml"] || files["agents/x.md"] != g.files["agents/x.md"] || files["pipelines/README.md"] != "" {
		t.Errorf("%q", files)
	}
	if len(g.calls) != 6 {
		t.Errorf("%d calls: %v", len(g.calls), g.calls)
	}

	// another folder and a branch with a slash
	g.files = map[string]string{"my farm/ops/texts/start.md": "Go."}
	if _, files, problems, err = read(c, "feature/x", "my farm/ops"); err != nil || len(problems) > 0 || len(files) != 1 || files["texts/start.md"] != "Go." {
		t.Error(files, problems, err)
	}
	if last := strings.Join(g.calls, "\n"); !strings.Contains(last, "/commits/feature%2Fx") || !strings.Contains(last, "/contents/my%20farm/ops/texts?ref="+commit) {
		t.Error(last)
	}
}

func TestReadFilesReadsAFewAtATime(t *testing.T) {
	g, c := newRepo(t)
	g.files = map[string]string{}
	for i := range 40 {
		g.files[fmt.Sprintf("pipelines/p%02d.yaml", i)] = fmt.Sprint(i)
	}
	_, files, _, err := read(c, "main", "")
	if err != nil || len(files) != 40 || files["pipelines/p07.yaml"] != "7" {
		t.Fatal(len(files), err)
	}
	if g.max > 6 || g.max < 2 {
		t.Errorf("%d requests at the same time", g.max)
	}
}

func TestReadFilesRefusesLinksSubmodulesAndLargeFiles(t *testing.T) {
	g, c := newRepo(t)
	g.files["agents/big.md"] = strings.Repeat("x", 33<<10)
	g.files["texts/odd.md"] = "x"
	g.extra["pipelines"] = []map[string]any{
		{"name": "link.yaml", "type": "symlink", "sha": commit},
		{"name": "sub", "type": "file", "size": 0, "sha": commit, "git_url": "https://api.github.com/repos/o/r/git/trees/" + commit},
		{"name": "sub2", "type": "submodule", "sha": commit},
		{"name": "old", "type": "dir", "sha": commit},
		{"name": "../up.yaml", "type": "file", "sha": commit},
	}
	_, files, problems, err := read(c, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(problems, "\n")
	for _, want := range []string{"pipelines/link.yaml: This is a link.", "pipelines/sub: This is a submodule.", "pipelines/sub2: This is a submodule.",
		"pipelines/../up.yaml: The path must not contain '..'.", "agents/big.md: The file is too large (at most 32 KB)."} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in\n%s", want, all)
		}
	}
	if len(problems) != 5 || files["pipelines/a.yaml"] == "" || files["texts/odd.md"] != "x" {
		t.Error(problems, files)
	}
	// the size in the list is not trusted
	g.extra = map[string][]map[string]any{"agents": {{"name": "liar.md", "type": "file", "size": 3, "sha": sha("agents/big.md")}}}
	if _, _, problems, _ = read(c, "main", ""); !strings.Contains(strings.Join(problems, "\n"), "agents/liar.md: The file is too large") {
		t.Error(problems)
	}
}

// What cannot be read is an error of the whole comparison: files that were only not
// seen must never look removed.
func TestReadFilesErrors(t *testing.T) {
	list := "/contents/agents"
	blob := "/git/blobs/" + sha("pipelines/a.yaml")
	cut := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "5000")
		fmt.Fprint(w, `[{"name":"x.md","type":"file"}`)
	}
	many := func(w http.ResponseWriter, _ *http.Request) {
		var l []map[string]any
		for i := range 501 {
			l = append(l, map[string]any{"name": fmt.Sprintf("n%d.txt", i), "type": "file", "sha": commit})
		}
		_ = json.NewEncoder(w).Encode(l)
	}
	body := func(s string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, s) }
	}
	for _, c := range []struct {
		name, path   string
		h            http.HandlerFunc
		field, words string
	}{
		{"commit 401", "/commits/main", status(401), "git_account_id", "rejected the access token"},
		{"commit 403", "/commits/main", status(403), "git_account_id", "needs to read 'Contents'"},
		{"commit 429", "/commits/main", status(429), "git_account_id", "limiting requests"},
		{"commit 404", "/commits/main", status(404), "url", "GitHub cannot find acme/farm"},
		{"no branch", "/commits/main", status(422), "branch", "There is no branch main in acme/farm."},
		{"empty repository", "/commits/main", status(409), "url", "is empty"},
		{"commit 500", "/commits/main", status(500), "", "GitHub answered 500"},
		{"no commit id", "/commits/main", body(`{"sha":"../x"}`), "", "did not say which commit"},
		{"no JSON", "/commits/main", body(`<html>`), "", "did not say which commit"},
		{"list 401", list, status(401), "git_account_id", "rejected"},
		{"list 403", list, status(403), "git_account_id", "refused"},
		{"list 502", list, status(502), "", "GitHub answered 502 for agents. Nothing was compared."},
		{"list cut", list, cut, "", "cut short"},
		{"list not JSON", list, body(`[{"name":`), "", "could not be read"},
		{"list is a file", list, body(`{"type":"symlink"}`), "folder", "agents is a file or a link"},
		{"501 entries", list, many, "folder", "agents has too many files (at most 500)"},
		{"blob 404", blob, status(404), "", "GitHub answered 404 for pipelines/a.yaml"},
		{"blob 500", blob, status(500), "", "GitHub answered 500 for pipelines/a.yaml"},
		{"blob without content", blob, body(`{"encoding":"none","content":""}`), "", "did not send the content of pipelines/a.yaml"},
		{"blob not base64", blob, body(`{"encoding":"base64","content":"%%%"}`), "", "did not send the content"},
	} {
		g, client := newRepo(t)
		g.special[c.path] = c.h
		_, files, _, err := read(client, "main", "")
		var se *farmfiles.SourceError
		if !errors.As(err, &se) || se.Field != c.field || !strings.Contains(se.Message, c.words) || len(files) > 0 {
			t.Errorf("%s: %+v", c.name, err)
		} else if strings.Contains(se.Message, tok) {
			t.Errorf("%s: the message has the token", c.name)
		}
	}

	_, c := newRepo(t)
	if _, _, _, err := read(c, "main", "nope"); err == nil || err.Error() != "The folder nope has no pipelines, agents or texts folder on this branch." {
		t.Error(err)
	}
	c = New("http://127.0.0.1:1")
	if _, _, _, err := read(c, "main", ""); err == nil || err.Error() != "GitHub could not be reached. Try again." {
		t.Error(err)
	}
}

func TestReadFilesNeverSendsTheTokenElsewhere(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer other.Close()
	for _, path := range []string{"/commits/main", "/contents/agents", "/git/blobs/" + sha("agents/x.md")} {
		g, c := newRepo(t)
		g.special[path] = func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
		}
		if _, _, _, err := read(c, "main", ""); err == nil || !strings.Contains(err.Error(), "moved or renamed") {
			t.Errorf("%s: %v", path, err)
		}
	}
	if hits > 0 {
		t.Errorf("%d requests to another host", hits)
	}
}

func TestReadFilesHasALimitOfTime(t *testing.T) {
	g, c := newRepo(t)
	g.special["/contents/agents"] = func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, _, err := c.ReadFiles(ctx, tok, "acme", "farm", "main", ""); err == nil || !strings.Contains(err.Error(), "took too long") {
		t.Error(err)
	}
}
