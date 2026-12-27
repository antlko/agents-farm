package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/farmfiles"
	"agent-farm/internal/github"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
	"agent-farm/internal/texts"
)

// farmDownload is the farm's own ZIP, unpacked.
func (e *env) farmDownload() []farmfiles.File {
	e.t.Helper()
	files, errs := farmfiles.ReadZip(e.mustStatus(e.browser("GET", "/api/farm-files", nil), 200).Body)
	if len(errs) > 0 {
		e.t.Fatal(errs)
	}
	return slices.DeleteFunc(farmfiles.Kept(files), func(f farmfiles.File) bool { return strings.HasSuffix(f.Path, "/") })
}

// farmCheck compares files with the farm.
func (e *env) farmCheck(files []farmfiles.File) dto.FarmFilesPlan {
	e.t.Helper()
	b, err := farmfiles.Zip(files)
	e.k.Must(err)
	var p dto.FarmFilesPlan
	e.mustStatus(e.browser("POST", "/api/farm-files/check", b), 200).JSON(&p)
	return p
}

func (e *env) farmApply(p dto.FarmFilesPlan, ids ...string) resp {
	e.t.Helper()
	return e.browser("POST", "/api/farm-files/apply", dto.FarmFilesApply{Files: p.Files, Select: ids, State: p.State})
}

func (e *env) farmHash() string { e.t.Helper(); return e.farmCheck(e.farmDownload()).State }

func fileEdit(t *testing.T, files []farmfiles.File, path, old, new string) []farmfiles.File {
	t.Helper()
	files = slices.Clone(files)
	for i, f := range files {
		if f.Path == path {
			if !strings.Contains(f.Body, old) {
				t.Fatalf("%s has no %q", path, old)
			}
			files[i].Body = strings.Replace(f.Body, old, new, 1)
			return files
		}
	}
	t.Fatalf("no file %s", path)
	return nil
}

func dropFile(files []farmfiles.File, path string) []farmfiles.File {
	return slices.DeleteFunc(slices.Clone(files), func(f farmfiles.File) bool { return f.Path == path })
}

func differences(p dto.FarmFilesPlan) string {
	var out []string
	for _, it := range p.Items {
		if it.Action != farmfiles.ActionSame {
			s := it.Action + " " + it.ID
			for _, w := range it.Warnings {
				s += " " + w.Code
			}
			if it.Blocked != "" {
				s += " blocked"
			}
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n")
}

func problemsOf(r resp) dto.ErrorBody {
	var b dto.ErrorBody
	r.JSON(&b)
	return b
}

const coderTwo = `---
name: coder-2
description: Writes the change with the tests first.
farm:
  title: Coder 2.0
  component: agent
---

You are the author of this change.
`

const usesCoderTwo = `name: Careful
steps:
  - id: code
    type: agent
    component: coder-2
    profile: claude
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`

func TestFarmFilesDownload(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	r := e.mustStatus(e.browser("GET", "/api/farm-files", nil), 200)
	if want := `attachment; filename="farm-files-` + e.k.Clock.Now().UTC().Format("2006-01-02") + `.zip"`; r.Header.Get("Content-Disposition") != want ||
		r.Header.Get("Content-Type") != "application/zip" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("%v", r.Header)
	}
	files := e.farmDownload()
	if len(files) != 4+len(agents.Builtins())+len(texts.All) {
		t.Errorf("%d files", len(files))
	}

	// the farm's own download is no change, also with a text that is out of date
	e.k.Must(e.k.St.Q().PutSharedText(e.k.Ctx, "finish", "An old text.", e.k.Clock.Now()))
	p := e.farmCheck(e.farmDownload())
	if len(p.Errors) > 0 || differences(p) != "" || len(p.Items) == 0 || p.Source.Kind != "zip" || !strings.HasPrefix(p.State, "sha256:") {
		t.Errorf("%+v", p)
	}
	if e.req(newBrowser(), "GET", "/api/farm-files", nil, nil).StatusCode != 401 {
		t.Error("the files are open to everybody")
	}
}

func TestFarmFilesApply(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	q := e.k.St.Q()
	quick, err := q.PipelineByName(e.k.Ctx, "Quick fix")
	e.k.Must(err)
	files := e.farmDownload()
	files = fileEdit(t, files, "pipelines/quick-fix.yaml", "  - id: approve\n    type: approval\n", "")
	files = fileEdit(t, files, "agents/reviewer.md", "files: read", "files: scratch")
	files = fileEdit(t, files, "texts/files-keep.md", "Do not commit", "Never commit")
	files = dropFile(files, "pipelines/plan-first.yaml")
	files = append(files, farmfiles.File{Path: "agents/coder-2.md", Body: coderTwo}, farmfiles.File{Path: "pipelines/careful.yaml", Body: usesCoderTwo})
	p := e.farmCheck(files)
	want := "change pipeline:Quick fix push_without_approval\nadd pipeline:Careful\nremove pipeline:Plan first\nchange agent:reviewer files\nadd agent:coder-2\nchange text:files-keep"
	if got := differences(p); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}

	events, stop := e.k.Hub.Subscribe()
	defer stop()
	var done dto.FarmFilesApplied
	e.mustStatus(e.farmApply(p, "pipeline:Quick fix", "pipeline:Careful", "agent:reviewer", "agent:coder-2", "text:files-keep"), 200).JSON(&done)
	if done.Applied != 5 {
		t.Errorf("%+v", done)
	}
	select {
	case ev := <-events:
		if ev.Name != dto.EventPipeline {
			t.Errorf("%+v", ev)
		}
	case <-time.After(time.Second):
		t.Error("open pages were not told")
	}
	after, err := q.PipelineByID(e.k.Ctx, quick.ID)
	if err != nil || after.Version != quick.Version+1 || strings.Contains(after.YAML, "type: approval") {
		t.Errorf("%+v %v", after, err)
	}
	rows, err := q.AgentRows(e.k.Ctx, nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	// only what differs from the built-in one is stored
	if r := rows[1]; r.Name != "reviewer" || r.Files != "scratch" || r.Instructions != "" || r.Model != "" || r.Receives != nil {
		t.Errorf("%+v", r)
	}
	if r := rows[0]; r.Name != "coder-2" || r.Kind != "component" || r.StepType != "agent" || r.Title != "Coder 2.0" {
		t.Errorf("%+v", r)
	}
	if set, _ := q.SharedTexts(e.k.Ctx); len(set) != 1 || !strings.Contains(set["files-keep"], "Never commit") {
		t.Errorf("%v", set)
	}
	// what was not chosen is still there, and is all that is left
	if got := differences(e.farmCheck(files)); got != "remove pipeline:Plan first" {
		t.Error(got)
	}

	// back to the first state: the built-in ones leave no row behind
	back := e.farmCheck(fileEdit(t, dropFile(dropFile(dropFile(files, "agents/coder-2.md"), "pipelines/careful.yaml"), "texts/files-keep.md"), "agents/reviewer.md", "files: scratch", "files: read"))
	e.mustStatus(e.farmApply(back, "agent:reviewer", "agent:coder-2", "pipeline:Careful", "text:files-keep"), 200)
	rows, _ = q.AgentRows(e.k.Ctx, nil)
	set, _ := q.SharedTexts(e.k.Ctx)
	if len(rows) != 0 || len(set) != 0 {
		t.Errorf("%+v %v", rows, set)
	}
	if _, err := q.PipelineByName(e.k.Ctx, "Careful"); err != store.ErrNotFound {
		t.Error(err)
	}
}

func TestFarmFilesApplyIsAllOrNothing(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	q := e.k.St.Q()
	plan, err := q.PipelineByName(e.k.Ctx, "Plan first")
	e.k.Must(err)
	e.k.Project("payments", func(p *store.Project) { p.DefaultPipelineID = &plan.ID })
	files := append(dropFile(dropFile(e.farmDownload(), "pipelines/plan-first.yaml"), "pipelines/quick-fix.yaml"),
		farmfiles.File{Path: "agents/coder-2.md", Body: coderTwo}, farmfiles.File{Path: "pipelines/careful.yaml", Body: usesCoderTwo})
	files = fileEdit(t, files, "texts/start.md", "Before", "Long before")
	p := e.farmCheck(files)
	before := e.farmHash()
	refused := func(r resp, field, words string) {
		t.Helper()
		b := problemsOf(e.mustStatus(r, 400))
		if b.Error != dto.ErrInvalid || !strings.Contains(b.Fields[field], words) || b.Message == "" {
			t.Errorf("%+v", b)
		}
		if e.farmHash() != before {
			t.Fatal("something was written")
		}
	}

	// a component that is not there and was not chosen
	refused(e.farmApply(p, "text:start", "pipeline:Careful"), "pipeline:Careful", "The component coder-2 does not exist.")
	// the default pipeline of a project
	refused(e.farmApply(p, "text:start", "pipeline:Plan first"), "pipeline:Plan first", "The project payments uses it as its default.")
	refused(e.farmApply(p, "text:start", "agent:nobody"), "select", "'agent:nobody' is not in this comparison.")
	refused(e.farmApply(p), "select", "Choose at least one change.")

	// the browser is not trusted: the files are checked again
	bad := p
	bad.Files = append(slices.Clone(p.Files), farmfiles.File{Path: "pipelines/../../evil.yaml", Body: usesCoderTwo})
	refused(e.farmApply(bad, "text:start"), "pipelines/../../evil.yaml", "must not contain '..'")
	bad.Files = fileEdit(t, p.Files, "agents/coder.md", "effort: medium", "effort: hi")
	refused(e.farmApply(bad, "text:start"), "agents/coder.md", "Line 5: effort must be one of")
	bad.Files = fileEdit(t, p.Files, "texts/start.md", "Long", "Lo\u202Eng")
	refused(e.farmApply(bad, "text:start"), "texts/start.md", "Line 1: There is a hidden character (U+202E)")

	// a project that is archived does not hold its default
	quick, err := q.PipelineByName(e.k.Ctx, "Quick fix")
	e.k.Must(err)
	old, _ := e.k.Project("old", func(p *store.Project) { p.DefaultPipelineID = &quick.ID })
	e.mustStatus(e.browser("DELETE", "/api/projects/"+itoa(old.ID), nil), 204)
	e.mustStatus(e.farmApply(p, "text:start", "agent:coder-2", "pipeline:Careful", "pipeline:Quick fix"), 200)
	if _, err := q.PipelineByName(e.k.Ctx, "Quick fix"); err != store.ErrNotFound {
		t.Error(err)
	}
}

func TestFarmFilesRemoveAnAgent(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	q := e.k.St.Q()
	project, _ := e.k.Project("payments", nil)
	files := e.farmDownload()
	add := e.farmCheck(append(slices.Clone(files), farmfiles.File{Path: "agents/coder-2.md", Body: coderTwo}, farmfiles.File{Path: "pipelines/careful.yaml", Body: usesCoderTwo}))
	e.mustStatus(e.farmApply(add, "agent:coder-2", "pipeline:Careful"), 200)
	_, err := q.UpsertAgent(e.k.Ctx, store.AgentRow{ProjectID: &project.ID, Name: "coder-2", Kind: "component", Instructions: "Ours."}, e.k.Clock.Now())
	e.k.Must(err)
	e.k.Must(q.SetAgentOff(e.k.Ctx, project.ID, "coder-2", true))

	p := e.farmCheck(files)
	if got := differences(p); got != "remove pipeline:Careful\nremove agent:coder-2 removes_versions" {
		t.Error(got)
	}
	for _, it := range p.Items {
		if it.ID == "agent:coder-2" && it.Warnings[0].Message != "Also removes its versions in: payments." {
			t.Errorf("%+v", it)
		}
	}
	// a pipeline that stays still names it
	b := problemsOf(e.mustStatus(e.farmApply(p, "agent:coder-2"), 400))
	if !strings.Contains(b.Fields["pipeline:Careful"], "coder-2 does not exist") || !strings.Contains(b.Fields["agent:coder-2"], "The pipeline Careful uses it.") {
		t.Errorf("%+v", b)
	}
	e.mustStatus(e.farmApply(p, "agent:coder-2", "pipeline:Careful"), 200)
	rows, _ := q.AgentRows(e.k.Ctx, &project.ID)
	off, _ := q.AgentsOff(e.k.Ctx, project.ID)
	if len(rows) != 0 || len(off) != 0 {
		t.Errorf("%+v %v", rows, off)
	}

	// a reset of a built-in agent keeps the projects' versions
	for _, scope := range []*int64{nil, &project.ID} {
		_, err := q.UpsertAgent(e.k.Ctx, store.AgentRow{ProjectID: scope, Name: "coder", Kind: "component", Instructions: "Mine."}, e.k.Clock.Now())
		e.k.Must(err)
	}
	p = e.farmCheck(dropFile(files, "agents/coder.md"))
	if got := differences(p); got != "remove agent:coder" {
		t.Error(got)
	}
	e.mustStatus(e.farmApply(p, "agent:coder"), 200)
	if rows, _ = q.AgentRows(e.k.Ctx, &project.ID); len(rows) != 1 || rows[0].ProjectID == nil {
		t.Errorf("%+v", rows)
	}
}

func TestFarmFilesStateChanged(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	files := fileEdit(t, e.farmDownload(), "texts/start.md", "Before", "Long before")
	p := e.farmCheck(files)
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: strings.Replace(usesCoderTwo, "    component: coder-2\n", "", 1)}), 201)
	b := problemsOf(e.mustStatus(e.farmApply(p, "text:start"), 409))
	if b.Error != dto.ErrFarmChanged || b.Message != "The farm changed after this comparison. Compare again." {
		t.Errorf("%+v", b)
	}
	if set, _ := e.k.St.Q().SharedTexts(e.k.Ctx); len(set) != 0 {
		t.Error(set)
	}
	e.mustStatus(e.farmApply(e.farmCheck(files), "text:start"), 200)
}

func TestFarmFilesTwoAppliesAtOnce(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	files := e.farmDownload()
	const n = 6
	var plans []dto.FarmFilesPlan
	for i := range n {
		plans = append(plans, e.farmCheck(fileEdit(t, files, "texts/start.md", "Before", fmt.Sprintf("Number %d before", i))))
	}
	var wg sync.WaitGroup
	status := make([]int, n)
	for i, p := range plans {
		body, _ := json.Marshal(dto.FarmFilesApply{Files: p.Files, Select: []string{"text:start"}, State: p.State})
		wg.Go(func() {
			rq, _ := http.NewRequest("POST", e.srv.URL+"/api/farm-files/apply", bytes.NewReader(body))
			rq.Header.Set("Origin", e.srv.URL)
			res, err := e.web.Do(rq)
			if err != nil {
				return
			}
			res.Body.Close()
			status[i] = res.StatusCode
		})
	}
	wg.Wait()
	won := slices.Index(status, 200)
	slices.Sort(status)
	if status[0] != 200 || status[1] != 409 || status[n-1] != 409 {
		t.Fatal(status)
	}
	if set, _ := e.k.St.Q().SharedTexts(e.k.Ctx); !strings.Contains(set["start"], fmt.Sprintf("Number %d ", won)) {
		t.Errorf("%d won, but the text is %q", won, set["start"])
	}
}

func TestFarmFilesRefusedArchives(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	check := func(b []byte, status int, code, words string) {
		t.Helper()
		if got := problemsOf(e.mustStatus(e.browser("POST", "/api/farm-files/check", b), status)); got.Error != code || !strings.Contains(got.Message, words) {
			t.Errorf("%+v", got)
		}
	}
	check(nil, 400, dto.ErrInvalid, "Choose a ZIP file.")
	check([]byte("name: x"), 400, dto.ErrInvalid, "not a ZIP archive")
	check(make([]byte, dto.MaxFarmFilesZIP+1), 413, dto.ErrTooLarge, "The ZIP is too large (at most 2 MB).")
	other, _ := farmfiles.Zip([]farmfiles.File{{Path: "main.go", Body: "x"}})
	check(other, 400, dto.ErrInvalid, "This archive has no pipelines, agents or texts folder.")

	// one bad file: every problem, and nothing to apply
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range map[string]string{"../evil": "x", "pipelines/good.yaml": strings.Replace(usesCoderTwo, "    component: coder-2\n", "", 1), "pipelines/bad.yaml": "name: Bad\nstepz: []\n"} {
		f, _ := w.Create(name)
		_, _ = f.Write([]byte(body))
	}
	h := &zip.FileHeader{Name: "agents/link.md"}
	h.SetMode(fs.ModeSymlink | 0o777)
	f, _ := w.CreateHeader(h)
	_, _ = f.Write([]byte("/etc/passwd"))
	e.k.Must(w.Close())
	var p dto.FarmFilesPlan
	e.mustStatus(e.browser("POST", "/api/farm-files/check", buf.Bytes()), 200).JSON(&p)
	found := map[string]int{}
	for _, x := range p.Errors {
		found[x.File] = x.Line
	}
	if len(p.Errors) != 3 || found["pipelines/bad.yaml"] != 2 || p.Items == nil || len(p.Items) > 0 || p.Files == nil || len(p.Files) > 0 || p.State != "" {
		t.Errorf("%+v", p)
	}
	for _, name := range []string{"../evil", "agents/link.md"} {
		if _, ok := found[name]; !ok {
			t.Errorf("no problem for %s in %+v", name, p.Errors)
		}
	}
}

// ---- from a repository ----

// repoServer is a fake GitHub API and GitLab server with one repository. It checks
// nothing itself: tokens holds what every request carried.
type repoServer struct {
	*httptest.Server
	mu     sync.Mutex
	files  map[string]string
	status int // 0 = answer
	tokens []string
}

func newRepoServer(t *testing.T) *repoServer {
	const commit = "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d"
	s := &repoServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.tokens = append(s.tokens, r.Header.Get("Authorization")+r.Header.Get("PRIVATE-TOKEN"))
		if r.URL.Path == "/user" || r.URL.Path == "/api/v4/user" {
			fmt.Fprint(w, `{"login":"ann","username":"ann"}`)
			return
		}
		if s.status != 0 {
			w.WriteHeader(s.status)
			return
		}
		path := strings.TrimPrefix(r.URL.EscapedPath(), "/repos/acme/farm")
		path = strings.TrimPrefix(path, "/api/v4/projects/acme%2Fops%2Ffarm/repository")
		dir := strings.TrimPrefix(path, "/contents/")
		if path == "/tree" {
			dir = r.URL.Query().Get("path")
			w.Header().Set("X-Next-Page", "")
		}
		var list []map[string]any
		for p, body := range s.files {
			sha := fmt.Sprintf("%040x", len(p)*1000+int(p[len(p)-6]))
			if name, ok := strings.CutPrefix(p, dir+"/"); ok && !strings.Contains(name, "/") {
				kind := map[bool]string{true: "blob", false: "file"}[path == "/tree"]
				list = append(list, map[string]any{"name": name, "type": kind, "mode": "100644", "sha": sha, "size": len(body)})
			}
			switch path {
			case "/git/blobs/" + sha:
				_ = json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(body))})
				return
			case "/files/" + strings.ReplaceAll(p, "/", "%2F") + "/raw":
				fmt.Fprint(w, body)
				return
			}
		}
		switch {
		case strings.HasPrefix(path, "/commits/main"):
			fmt.Fprintf(w, `{"sha":%q,"id":%q}`, commit, commit)
		case len(list) > 0:
			_ = json.NewEncoder(w).Encode(list)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestFarmFilesFromARepository(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	s := newRepoServer(t)
	e.app.GH = github.New(s.URL)
	account := func(provider, base string) dto.GitAccount {
		var g dto.GitAccount
		e.mustStatus(e.browser("POST", "/api/git-accounts", dto.GitAccountCreate{Provider: provider, BaseURL: base, Name: provider, Token: "secret-" + provider}), 201).JSON(&g)
		return g
	}
	gh, gl := account("github", ""), account("gitlab", s.URL)
	body := strings.Replace(pipeline.Seeds()[0].YAML, "on_node_lost: ask", "on_node_lost: wait", 1)
	s.files = map[string]string{"ops/pipelines/default.yaml": body, "ops/agents/coder-2.md": coderTwo}

	for _, req := range []dto.FarmFilesRepository{
		{GitAccountID: gh.ID, URL: "https://github.com/acme/farm.git", Branch: "main", Folder: "ops/"},
		{GitAccountID: gl.ID, URL: s.URL + "/acme/ops/farm", Branch: "main", Folder: "ops"},
	} {
		s.tokens = nil
		r := e.mustStatus(e.browser("POST", "/api/farm-files/check-repository", req), 200)
		var p dto.FarmFilesPlan
		r.JSON(&p)
		name, token := "acme/farm", "Bearer secret-github"
		if req.GitAccountID == gl.ID {
			name, token = "acme/ops/farm", "secret-gitlab"
		}
		if p.Source != (dto.FarmFilesSource{Kind: "repository", Name: name, Branch: "main", Commit: "1a2b3c4", Folder: "ops"}) {
			t.Errorf("%+v", p.Source)
		}
		// only the pipelines the files do not have are proposed for removal; texts are not there at all
		if got := differences(p); got != "change pipeline:Default\nremove pipeline:Quick fix\nremove pipeline:Plan first\nremove pipeline:Research\nadd agent:coder-2" {
			t.Errorf("%s\n%+v", got, p.Errors)
		}
		if strings.Contains(string(r.Body), "secret-") {
			t.Error("the token is in the answer")
		}
		for _, x := range s.tokens {
			if x != token {
				t.Errorf("a request with %q", x)
			}
		}
	}
	// the plan of a repository is applied like one of a ZIP
	var p dto.FarmFilesPlan
	e.mustStatus(e.browser("POST", "/api/farm-files/check-repository", dto.FarmFilesRepository{GitAccountID: gh.ID, URL: "https://github.com/acme/farm", Branch: "main", Folder: "ops"}), 200).JSON(&p)
	e.mustStatus(e.farmApply(p, "pipeline:Default", "agent:coder-2"), 200)

	// refused before any request is sent
	s.tokens = nil
	good := dto.FarmFilesRepository{GitAccountID: gh.ID, URL: "https://github.com/acme/farm", Branch: "main"}
	for _, c := range []struct {
		field string
		edit  func(*dto.FarmFilesRepository)
	}{
		{"git_account_id", func(r *dto.FarmFilesRepository) { r.GitAccountID = 999 }},
		{"url", func(r *dto.FarmFilesRepository) { r.URL = "https://evil.example/acme/farm" }},
		{"url", func(r *dto.FarmFilesRepository) { r.URL = "http://github.com/acme/farm" }},
		{"url", func(r *dto.FarmFilesRepository) { r.URL = "https://github.com@evil.example/acme/farm" }},
		{"url", func(r *dto.FarmFilesRepository) { r.URL = "https://github.com/acme/.." }},
		{"url", func(r *dto.FarmFilesRepository) { r.URL = "https://github.com/acme" }},
		{"url", func(r *dto.FarmFilesRepository) { r.GitAccountID, r.URL = gl.ID, "https://github.com/acme/farm" }},
		{"url", func(r *dto.FarmFilesRepository) { r.GitAccountID, r.URL = gl.ID, s.URL+"/acme/../farm" }},
		{"branch", func(r *dto.FarmFilesRepository) { r.Branch = "" }},
		{"branch", func(r *dto.FarmFilesRepository) { r.Branch = "a..b" }},
		{"branch", func(r *dto.FarmFilesRepository) { r.Branch = "main?x=1" }},
		{"folder", func(r *dto.FarmFilesRepository) { r.Folder = "../ops" }},
		{"folder", func(r *dto.FarmFilesRepository) { r.Folder = "/ops" }},
		{"folder", func(r *dto.FarmFilesRepository) { r.Folder = `ops\x` }},
	} {
		req := good
		c.edit(&req)
		b := problemsOf(e.mustStatus(e.browser("POST", "/api/farm-files/check-repository", req), 400))
		if b.Fields[c.field] == "" || len(b.Fields) != 1 {
			t.Errorf("%+v: %+v", req, b)
		}
	}
	if len(s.tokens) > 0 {
		t.Errorf("%d requests", len(s.tokens))
	}
	for status, field := range map[int]string{401: "git_account_id", 403: "git_account_id", 404: "url", 302: "url"} {
		s.status = status
		for _, req := range []dto.FarmFilesRepository{good, {GitAccountID: gl.ID, URL: s.URL + "/acme/ops/farm", Branch: "main"}} {
			b := problemsOf(e.mustStatus(e.browser("POST", "/api/farm-files/check-repository", req), 400))
			if b.Fields[field] == "" || strings.Contains(b.Message, "secret-") {
				t.Errorf("%d: %+v", status, b)
			}
		}
	}
	s.status = 502
	if b := problemsOf(e.mustStatus(e.browser("POST", "/api/farm-files/check-repository", good), 400)); !strings.Contains(b.Message, "GitHub answered 502") || len(b.Fields) > 0 {
		t.Errorf("%+v", b)
	}
}

// Nobody can open an archived project, so its default does not keep a pipeline: round 2 answered 500 here.
func TestAnArchivedProjectDoesNotKeepAPipeline(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	p, err := e.k.St.Q().PipelineByName(e.k.Ctx, "Quick fix")
	e.k.Must(err)
	old, _ := e.k.Project("old", func(x *store.Project) { x.DefaultPipelineID = &p.ID })
	url := "/api/pipelines/" + itoa(p.ID)
	if b := problemsOf(e.mustStatus(e.browser("DELETE", url, nil), 409)); b.Error != dto.ErrDefaultPipeline {
		t.Errorf("%+v", b)
	}
	e.mustStatus(e.browser("DELETE", "/api/projects/"+itoa(old.ID), nil), 204)
	e.mustStatus(e.browser("DELETE", url, nil), 204)
}
