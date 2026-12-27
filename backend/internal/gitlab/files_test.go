package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"agent-farm/internal/farmfiles"
)

const (
	tok    = "glpat-very-secret"
	commit = "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d"
)

// repo is a fake GitLab at /gitlab with one project, grp/sub/farm.
type repo struct {
	t       *testing.T
	files   map[string]string
	extra   map[string][]map[string]any
	special map[string]http.HandlerFunc // by path below /repository, with page for a tree: "/tree agents 2"

	mu    sync.Mutex
	calls []string
}

func (g *repo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.calls = append(g.calls, r.URL.RequestURI())
	g.mu.Unlock()
	if r.Method != "GET" || r.Header.Get("PRIVATE-TOKEN") != tok || r.Header.Get("Authorization") != "" {
		g.t.Errorf("%s %s with %q", r.Method, r.URL, r.Header.Get("PRIVATE-TOKEN"))
	}
	path, ok := strings.CutPrefix(r.URL.EscapedPath(), "/gitlab/api/v4/projects/grp%2Fsub%2Ffarm/repository")
	q := r.URL.Query()
	key := path
	if path == "/tree" {
		key = "/tree " + q.Get("path") + " " + q.Get("page")
	}
	if h := g.special[key]; h != nil {
		h(w, r)
		return
	}
	switch {
	case !ok:
	case path == "/commits/main" || path == "/commits/feature%2Fx":
		fmt.Fprintf(w, `{"id":%q,"short_id":"1a2b3c4d"}`, commit)
		return
	case q.Get("ref") != commit:
		g.t.Errorf("%s is not read at the commit", r.URL)
	case path == "/tree":
		if q.Get("per_page") != "100" {
			g.t.Errorf("%s", r.URL)
		}
		dir := q.Get("path")
		list := append([]map[string]any{}, g.extra[dir]...)
		var names []string
		for p := range g.files {
			if name, ok := strings.CutPrefix(p, dir+"/"); ok && !strings.Contains(name, "/") {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, n := range names {
			list = append(list, map[string]any{"id": commit, "name": n, "type": "blob", "path": dir + "/" + n, "mode": "100644"})
		}
		if len(list) == 0 {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"message":"404 Tree Not Found"}`)
			return
		}
		page, _ := strconv.Atoi(q.Get("page"))
		from, to := min((page-1)*100, len(list)), min(page*100, len(list))
		next := ""
		if to < len(list) {
			next = strconv.Itoa(page + 1)
		}
		w.Header().Set("X-Next-Page", next)
		_ = json.NewEncoder(w).Encode(list[from:to])
		return
	case strings.HasPrefix(path, "/files/") && strings.HasSuffix(path, "/raw"):
		p := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(path, "/files/"), "/raw"), "%2F", "/")
		if body, ok := g.files[strings.ReplaceAll(p, "%20", " ")]; ok {
			fmt.Fprint(w, body)
			return
		}
	}
	w.WriteHeader(404)
	fmt.Fprint(w, `{"message":"404 Not Found"}`)
}

func newRepo(t *testing.T) (*repo, *Client, string) {
	g := &repo{t: t, files: map[string]string{"pipelines/a.yaml": "name: A\n", "agents/x.md": "---\né", "src/main.go": "x"},
		extra: map[string][]map[string]any{}, special: map[string]http.HandlerFunc{}}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return g, New(), srv.URL + "/gitlab/"
}

func read(c *Client, base, branch, folder string) (string, map[string]string, []string, error) {
	sha, files, errs, err := c.ReadFiles(context.Background(), base, tok, "grp/sub/farm", branch, folder)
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

func answer(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code); fmt.Fprint(w, body) }
}

func TestReadFiles(t *testing.T) {
	g, c, base := newRepo(t)
	sha, files, problems, err := read(c, base, "main", "")
	if err != nil || len(problems) > 0 || sha != commit || len(files) != 2 || files["pipelines/a.yaml"] != "name: A\n" || files["agents/x.md"] != "---\né" {
		t.Fatal(sha, files, problems, err)
	}
	g.files = map[string]string{"my farm/ops/texts/start.md": "Go."}
	if _, files, problems, err = read(c, base, "feature/x", "my farm/ops"); err != nil || len(problems) > 0 || files["texts/start.md"] != "Go." {
		t.Error(files, problems, err)
	}
	if last := g.calls[len(g.calls)-1]; !strings.Contains(last, "/files/my%20farm%2Fops%2Ftexts%2Fstart.md/raw?ref="+commit) {
		t.Error(last)
	}
}

func TestReadFilesFollowsThePages(t *testing.T) {
	g, c, base := newRepo(t)
	for i := range 250 {
		g.files[fmt.Sprintf("texts/t%03d.md", i)] = fmt.Sprint(i)
	}
	_, files, _, err := read(c, base, "main", "")
	if err != nil || len(files) != 252 || files["texts/t249.md"] != "249" {
		t.Fatal(len(files), err)
	}
	pages := 0
	for _, call := range g.calls {
		if strings.Contains(call, "path=texts") {
			pages++
		}
	}
	if pages != 3 {
		t.Errorf("%d pages", pages)
	}
	// a page that fails is an error, never "these files are gone"
	g.special["/tree texts 3"] = answer(500, "")
	if _, files, _, err = read(c, base, "main", ""); err == nil || len(files) > 0 || !strings.Contains(err.Error(), "GitLab answered 500 for texts. Nothing was compared.") {
		t.Error(len(files), err)
	}
	g.special["/tree texts 3"] = answer(404, "")
	if _, _, _, err = read(c, base, "main", ""); err == nil || !strings.Contains(err.Error(), "GitLab answered 404 for texts") {
		t.Error(err)
	}
}

func TestReadFilesRefusesLinksSubmodulesAndLargeFiles(t *testing.T) {
	g, c, base := newRepo(t)
	g.files["agents/big.md"] = strings.Repeat("x", 33<<10)
	g.extra["pipelines"] = []map[string]any{
		{"name": "link.yaml", "type": "blob", "mode": "120000"},
		{"name": "sub", "type": "commit", "mode": "160000"},
		{"name": "old", "type": "tree", "mode": "040000"},
	}
	_, files, problems, err := read(c, base, "main", "")
	all := strings.Join(problems, "\n")
	if err != nil || len(problems) != 3 || !strings.Contains(all, "pipelines/link.yaml: This is a link.") || !strings.Contains(all, "pipelines/sub: This is a submodule.") ||
		!strings.Contains(all, "agents/big.md: The file is too large (at most 32 KB).") {
		t.Error(problems, err)
	}
	if _, ok := files["pipelines/old"]; !ok || files["pipelines/a.yaml"] == "" {
		t.Error(files)
	}
}

func TestReadFilesErrors(t *testing.T) {
	cut := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "5000")
		fmt.Fprint(w, "name: A")
	}
	next := func(page, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("X-Next-Page", page); fmt.Fprint(w, body) }
	}
	const one = `[{"name":"x.md","type":"blob","mode":"100644"}]`
	for _, c := range []struct {
		name, path   string
		h            http.HandlerFunc
		field, words string
	}{
		{"commit 401", "/commits/main", answer(401, ""), "git_account_id", "rejected the access token"},
		{"commit 403", "/commits/main", answer(403, ""), "git_account_id", "read_api"},
		{"no project", "/commits/main", answer(404, `{"message":"404 Project Not Found"}`), "url", "GitLab cannot find grp/sub/farm"},
		{"no branch", "/commits/main", answer(404, `{"message":"404 Commit Not Found"}`), "branch", "There is no branch main in grp/sub/farm."},
		{"no commit id", "/commits/main", answer(200, `{"id":"main"}`), "", "did not say which commit"},
		{"list 401", "/tree agents 1", answer(401, ""), "git_account_id", "rejected"},
		{"list 403", "/tree agents 1", answer(403, ""), "git_account_id", "refused"},
		{"list 502", "/tree agents 1", answer(502, ""), "", "GitLab answered 502 for agents"},
		{"list not JSON", "/tree agents 1", next("", "<html>"), "", "could not be read to its end"},
		{"no word about pages", "/tree agents 1", answer(200, one), "", "does not say whether there are more pages"},
		{"pages go in a circle", "/tree agents 1", next("1", one), "", "the next page is wrong"},
		{"a page that is no number", "/tree agents 1", next("x", one), "", "the next page is wrong"},
		{"file 404", "/files/agents%2Fx.md/raw", answer(404, ""), "", "GitLab answered 404 for agents/x.md"},
		{"file cut", "/files/agents%2Fx.md/raw", cut, "", "cut short"},
	} {
		g, client, base := newRepo(t)
		g.special[c.path] = c.h
		_, files, _, err := read(client, base, "main", "")
		var se *farmfiles.SourceError
		if !errors.As(err, &se) || se.Field != c.field || !strings.Contains(se.Message, c.words) || len(files) > 0 {
			t.Errorf("%s: %+v", c.name, err)
		} else if strings.Contains(se.Message, tok) {
			t.Errorf("%s: the message has the token", c.name)
		}
	}

	g, c, base := newRepo(t)
	for i := range 501 {
		g.files[fmt.Sprintf("texts/n%d.txt", i)] = ""
	}
	if _, _, _, err := read(c, base, "main", ""); err == nil || !strings.Contains(err.Error(), "texts has too many files (at most 500)") {
		t.Error(err)
	}
	if _, _, _, err := read(c, base, "main", "nope"); err == nil || !strings.Contains(err.Error(), "The folder nope has no pipelines, agents or texts folder") {
		t.Error(err)
	}
	// an older server says "[]" for a folder that does not exist
	g, c, base = newRepo(t)
	g.special["/tree texts 1"] = next("", "[]")
	if _, files, _, err := read(c, base, "main", ""); err != nil || len(files) != 2 {
		t.Error(files, err)
	}
}

func TestReadFilesNeverSendsTheTokenElsewhere(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer other.Close()
	for _, path := range []string{"/commits/main", "/tree agents 1", "/files/agents%2Fx.md/raw"} {
		g, c, base := newRepo(t)
		g.special[path] = func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
		}
		if _, _, _, err := read(c, base, "main", ""); err == nil || !strings.Contains(err.Error(), "moved or renamed") {
			t.Errorf("%s: %v", path, err)
		}
	}
	if hits > 0 {
		t.Errorf("%d requests to another host", hits)
	}
}
