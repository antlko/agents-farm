package store_test

import (
	"errors"
	"testing"
	"time"

	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func TestProjectSetupSecretsAndRepositoryAccount(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	p, repo := k.Project("shop", func(p *store.Project) { p.SetupSecrets = []string{"NPM_TOKEN", "B"} })
	got, err := q.ProjectByID(k.Ctx, p.ID)
	k.Must(err)
	if got.SetupScript != "make deps" || len(got.SetupSecrets) != 2 || got.SetupSecrets[0] != "NPM_TOKEN" {
		t.Fatalf("project %+v", got)
	}
	got.SetupSecrets = nil // nil must be stored as an empty list, not NULL
	k.Must(q.UpdateProject(k.Ctx, got))
	if got, _ = q.ProjectByID(k.Ctx, p.ID); got.SetupSecrets == nil || len(got.SetupSecrets) != 0 {
		t.Fatalf("setup secrets %v", got.SetupSecrets)
	}
	acc, err := k.St.CreateGitAccount(k.Ctx, store.GitAccount{Provider: "github", BaseURL: "https://github.com", Name: "me", Username: "ann"}, "tok",
		func(id int64, token string) []byte { return []byte("sealed:" + token) }, k.Clock.Now())
	k.Must(err)
	repo.GitAccountID = &acc.ID
	k.Must(q.UpdateRepository(k.Ctx, repo))
	repo, err = q.RepositoryByID(k.Ctx, repo.ID)
	k.Must(err)
	if repo.GitAccountID == nil || *repo.GitAccountID != acc.ID {
		t.Fatalf("repository %+v", repo)
	}
}

func TestGitAccountLifecycle(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	var sealedFor int64
	acc, err := k.St.CreateGitAccount(k.Ctx, store.GitAccount{Provider: "gitlab", BaseURL: "https://gitlab.example.com", Name: "work", Username: "ann"}, "glpat",
		func(id int64, token string) []byte { sealedFor = id; return []byte("sealed:" + token) }, k.Clock.Now())
	k.Must(err)
	if sealedFor != acc.ID || string(acc.TokenEnc) != "sealed:glpat" {
		t.Fatalf("the token must be sealed with the new id: %d %q", sealedFor, acc.TokenEnc)
	}
	if got, _ := q.GitAccountByID(k.Ctx, acc.ID); string(got.TokenEnc) != "sealed:glpat" {
		t.Fatalf("stored token %q", got.TokenEnc)
	}
	// the empty placeholder never survives the transaction
	var empty int
	k.Must(k.Pool.QueryRow(k.Ctx, `SELECT count(*) FROM git_accounts WHERE octet_length(token_enc) = 0`).Scan(&empty))
	if empty != 0 {
		t.Fatalf("%d accounts without a token", empty)
	}
	// duplicate name
	if _, err := k.St.CreateGitAccount(k.Ctx, store.GitAccount{Provider: "github", BaseURL: "https://github.com", Name: "work", Username: "u"}, "t",
		func(id int64, token string) []byte { return []byte("x") }, k.Clock.Now()); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("duplicate name: %v", err)
	}
	k.Must(q.SetGitAccountCheck(k.Ctx, acc.ID, k.Clock.Now(), "GitLab rejected the token (401)."))
	if got, _ := q.GitAccountByID(k.Ctx, acc.ID); got.CheckError == "" || got.CheckedAt == nil {
		t.Fatalf("check result not stored: %+v", got)
	}
	k.Must(q.SetGitAccountIdentity(k.Ctx, acc.ID, "bob", []byte("sealed:new"), k.Clock.Now()))
	if got, _ := q.GitAccountByID(k.Ctx, acc.ID); got.Username != "bob" || got.CheckError != "" || string(got.TokenEnc) != "sealed:new" {
		t.Fatalf("replace token: %+v", got)
	}

	// used by an active project and an archived one
	active, ar := k.Project("active", nil)
	archived, arch := k.Project("archived", nil)
	ar.GitAccountID, arch.GitAccountID = &acc.ID, &acc.ID
	k.Must(q.UpdateRepository(k.Ctx, ar))
	k.Must(q.UpdateRepository(k.Ctx, arch))
	k.Must(q.ArchiveProject(k.Ctx, archived.ID, k.Clock.Now()))
	if n, _ := q.GitAccountRepoCounts(k.Ctx); n[acc.ID] != 2 {
		t.Fatalf("repo counts %v", n)
	}
	uses, err := q.GitAccountUses(k.Ctx, acc.ID)
	k.Must(err)
	if len(uses) != 2 {
		t.Fatalf("uses %+v", uses)
	}
	names, err := k.St.DeleteGitAccount(k.Ctx, acc.ID)
	k.Must(err)
	if len(names) != 1 || names[0] != active.Name {
		t.Fatalf("a conflict names only active projects: %v", names)
	}
	if _, err := q.GitAccountByID(k.Ctx, acc.ID); err != nil {
		t.Fatal("nothing may be deleted on a conflict")
	}
	// unlink the active project: the archived link is cleared and the account goes
	ar.GitAccountID = nil
	k.Must(q.UpdateRepository(k.Ctx, ar))
	if names, err = k.St.DeleteGitAccount(k.Ctx, acc.ID); err != nil || len(names) != 0 {
		t.Fatalf("delete: %v %v", names, err)
	}
	if _, err := q.GitAccountByID(k.Ctx, acc.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("account still there: %v", err)
	}
	if got, _ := q.RepositoryByID(k.Ctx, arch.ID); got.GitAccountID != nil {
		t.Fatal("the archived project's link must be cleared")
	}
}

func TestSkills(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	p, _ := k.Project("shop", nil)
	s1, err := q.UpsertSkill(k.Ctx, p.ID, "style", "Style", "# Style", k.Clock.Now())
	k.Must(err)
	k.Clock.Advance(time.Minute)
	s2, err := q.UpsertSkill(k.Ctx, p.ID, "style", "Style v2", "# Style 2", k.Clock.Now())
	k.Must(err)
	if s2.ID != s1.ID || s2.Body != "# Style 2" || !s2.UpdatedAt.After(s1.UpdatedAt) || !s2.CreatedAt.Equal(s1.CreatedAt) {
		t.Fatalf("replace: %+v -> %+v", s1, s2)
	}
	_, err = q.UpsertSkill(k.Ctx, p.ID, "api", "", "x", k.Clock.Now())
	k.Must(err)
	if n, _ := q.CountSkills(k.Ctx, p.ID); n != 2 {
		t.Fatalf("count %d", n)
	}
	list, _ := q.ListSkills(k.Ctx, p.ID)
	if len(list) != 2 || list[0].Name != "api" {
		t.Fatalf("list %+v", list)
	}
	by, _ := q.SkillsByNames(k.Ctx, p.ID, []string{"style", "gone"})
	if len(by) != 1 || by[0].Name != "style" {
		t.Fatalf("by names %+v", by)
	}
	if _, err := q.SkillByName(k.Ctx, p.ID, "gone"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if ok, _ := q.DeleteSkill(k.Ctx, p.ID, "style"); !ok {
		t.Fatal("delete")
	}
	if ok, _ := q.DeleteSkill(k.Ctx, p.ID, "style"); ok {
		t.Fatal("second delete must report false")
	}
}

func TestArtifactsReplaceSameName(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	p, r := k.Project("shop", nil)
	task := k.Task(p, r, k.DefaultSpec(), nil)
	step := k.Step(task.ID, "code")
	a := store.Artifact{TaskID: task.ID, StepID: step.ID, Attempt: 1, Name: "a.png", ContentType: "image/png", Size: 10, SHA256: "aa", Path: "tasks/1/a1"}
	got, old, err := q.UpsertArtifact(k.Ctx, a, k.Clock.Now())
	k.Must(err)
	if old != "" || got.ID == 0 {
		t.Fatalf("first insert: %+v old=%q", got, old)
	}
	a.Size, a.SHA256, a.Path = 20, "bb", "tasks/1/a2"
	got2, old, err := q.UpsertArtifact(k.Ctx, a, k.Clock.Now())
	k.Must(err)
	if got2.ID != got.ID || old != "tasks/1/a1" || got2.Size != 20 {
		t.Fatalf("replace: %+v old=%q", got2, old)
	}
	b := a
	b.Name, b.Path, b.Size = "b.jpg", "tasks/1/b", 5
	_, _, err = q.UpsertArtifact(k.Ctx, b, k.Clock.Now())
	k.Must(err)
	n, total, _ := q.ArtifactStats(k.Ctx, step.ID, 1, "a.png")
	if n != 1 || total != 5 {
		t.Fatalf("stats except a.png: %d %d", n, total)
	}
	n, total, _ = q.ArtifactStats(k.Ctx, step.ID, 1, "new.png")
	if n != 2 || total != 25 {
		t.Fatalf("stats: %d %d", n, total)
	}
	if list, _ := q.ArtifactsOfTask(k.Ctx, task.ID); len(list) != 2 {
		t.Fatalf("list %+v", list)
	}
	if byID, err := q.ArtifactByID(k.Ctx, got.ID); err != nil || byID.TaskID != task.ID {
		t.Fatalf("by id: %+v %v", byID, err)
	}
}

func TestWorkerSlotsAndQuestionCountAndReports(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	w, err := q.CreateWorker(k.Ctx, "w", []byte("k"), k.Clock.Now())
	k.Must(err)
	if w.EffectiveSlots() != 1 || w.Slots != nil {
		t.Fatalf("new worker: %+v", w)
	}
	if ok, _ := q.InitWorkerSlots(k.Ctx, w.ID, 3); !ok {
		t.Fatal("first init must write")
	}
	if ok, _ := q.InitWorkerSlots(k.Ctx, w.ID, 5); ok {
		t.Fatal("second init must not write")
	}
	k.Must(q.SetWorkerSlots(k.Ctx, w.ID, 2))
	if w, _ = q.WorkerByID(k.Ctx, w.ID); w.EffectiveSlots() != 2 {
		t.Fatalf("slots %v", w.Slots)
	}
	if err := q.SetWorkerSlots(k.Ctx, w.ID, 0); err == nil {
		t.Fatal("0 slots must violate the check constraint")
	}

	p, r := k.Project("shop", nil)
	task := k.Task(p, r, k.Spec(`name: P
steps:
  - {id: plan, type: plan, profile: claude}
  - {id: code, type: agent, profile: claude}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`), nil)
	plan, code := k.Step(task.ID, "plan"), k.Step(task.ID, "code")
	run, err := q.InsertRun(k.Ctx, plan.ID, 1, w.ID, "x.log", "", nil, k.Clock.Now())
	k.Must(err)
	if n, _ := q.CountQuestionRuns(k.Ctx, plan.ID); n != 0 {
		t.Fatalf("question runs %d", n)
	}
	rep, src, model := "# Plan\n## Summary\nX", "file", "opus"
	fin := k.Clock.Now()
	run.Status, run.FinishedAt, run.Report, run.ReportSource, run.Model = "question", &fin, &rep, &src, &model
	k.Must(q.SaveRun(k.Ctx, run))
	if n, _ := q.CountQuestionRuns(k.Ctx, plan.ID); n != 1 {
		t.Fatalf("question runs %d", n)
	}
	got, key, ok, err := q.LatestReportRun(k.Ctx, task.ID, "plan", false)
	k.Must(err)
	if !ok || key != "plan" || got.Report == nil || *got.Report != rep || *got.ReportSource != "file" || *got.Model != "opus" {
		t.Fatalf("latest report: %+v %q %v", got, key, ok)
	}
	if _, _, ok, _ := q.LatestReportRun(k.Ctx, task.ID, "agent", false); ok {
		t.Fatal("no agent report yet")
	}
	if s, ok, _ := q.LatestStepReport(k.Ctx, plan.ID); !ok || s != rep {
		t.Fatalf("latest step report %q %v", s, ok)
	}
	if _, ok, _ := q.LatestStepReport(k.Ctx, code.ID); ok {
		t.Fatal("none for code")
	}
	runs, _ := q.RunsOfTask(k.Ctx, task.ID)
	if len(runs) != 1 || runs[0].Report == nil {
		t.Fatalf("runs of task must carry the new columns: %+v", runs)
	}
	if c, _ := q.TaskCost(k.Ctx, task.ID); c != 0 {
		t.Fatalf("cost %v", c)
	}
	run.Usage = []byte(`{"input_tokens":1,"output_tokens":2,"cost_usd":0.25}`)
	k.Must(q.SaveRun(k.Ctx, run))
	if c, _ := q.TaskCost(k.Ctx, task.ID); c != 0.25 {
		t.Fatalf("cost %v", c)
	}
	// the worker's own estimate: a run of 2 days ago counts for the week only
	costs, err := q.WorkerCosts(k.Ctx, k.Clock.Now())
	k.Must(err)
	if len(costs) != 1 || costs[0].WorkerID != w.ID || costs[0].Day != 0.25 || costs[0].Week != 0.25 {
		t.Fatalf("%+v", costs)
	}
	costs, _ = q.WorkerCosts(k.Ctx, k.Clock.Now().Add(48*time.Hour))
	if len(costs) != 1 || costs[0].Day != 0 || costs[0].Week != 0.25 {
		t.Fatalf("%+v", costs)
	}
	costs, _ = q.WorkerCosts(k.Ctx, k.Clock.Now().Add(8*24*time.Hour))
	if len(costs) != 0 {
		t.Fatalf("%+v", costs)
	}
}
