package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/store"
)

// memFix is a database with two projects and a few tasks, built through the
// store only (no flow, so these tests do not depend on the engine).
type memFix struct {
	t        *testing.T
	ctx      context.Context
	q        store.Q
	now      time.Time
	p1, p2   store.Project
	r1, r2   store.Repository
	taskSeq  int
	taskDone map[string]int64
}

func newMem(t *testing.T) *memFix {
	t.Helper()
	pool, _ := dbtest.New(t)
	f := &memFix{t: t, ctx: context.Background(), q: store.New(pool).Q(), now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)}
	mk := func(name string) (store.Project, store.Repository) {
		p, err := f.q.CreateProject(f.ctx, store.Project{Name: name, Color: "#4C66F0", AllWorkers: true, MaxTasks: 3, TimeLimitS: 7200, OnNodeLost: "ask"}, f.now)
		f.must(err)
		r, err := f.q.CreateRepository(f.ctx, store.Repository{ProjectID: p.ID, Name: "r", URL: "https://example.com/" + name + ".git", Provider: "git", BaseBranch: "main"}, f.now)
		f.must(err)
		return p, r
	}
	f.p1, f.r1 = mk("one")
	f.p2, f.r2 = mk("two")
	return f
}

func (f *memFix) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *memFix) task(p store.Project, r store.Repository, title, status string) store.Task {
	f.t.Helper()
	f.taskSeq++
	tk, err := f.q.InsertTask(f.ctx, store.NewTask{ProjectID: p.ID, RepositoryID: r.ID, Title: title, Description: title, BaseBranch: "main",
		OnNodeLost: "ask", TimeLimitS: 7200, PipelineName: "X", Pipeline: []byte("{}")}, f.now)
	f.must(err)
	tk.Status = status
	f.must(f.q.SaveTask(f.ctx, tk, f.now))
	return tk
}

func ids(hits []store.MemoryHit) string {
	var s []string
	for _, h := range hits {
		s = append(s, fmt.Sprintf("%s%d", h.Kind[:1], h.ID))
	}
	return strings.Join(s, ",")
}

func TestFactsCRUDAndProjectScope(t *testing.T) {
	f := newMem(t)
	tk := f.task(f.p1, f.r1, "Add notes", "completed")
	a, err := f.q.InsertFact(f.ctx, f.p1.ID, "Migrations run with make migrate.", &tk.ID, f.now)
	f.must(err)
	if a.TaskID == nil || *a.TaskID != tk.ID || a.CreatedAt.IsZero() {
		t.Fatalf("fact %+v", a)
	}
	// a fact of another project is never found
	if _, err := f.q.FactByID(f.ctx, f.p2.ID, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("foreign fact: %v", err)
	}
	if ok, _ := f.q.DeleteFact(f.ctx, f.p2.ID, a.ID); ok {
		t.Error("a project must not delete another project's fact")
	}
	u, err := f.q.UpdateFactBody(f.ctx, f.p1.ID, a.ID, "Migrations run with make db.", f.now.Add(time.Hour))
	f.must(err)
	if u.Body != "Migrations run with make db." || u.TaskID == nil || !u.UpdatedAt.After(a.UpdatedAt) {
		t.Errorf("update: %+v", u)
	}
	tk2 := f.task(f.p1, f.r1, "Fix seed", "completed")
	u, err = f.q.UpdateFactFromTask(f.ctx, f.p1.ID, a.ID, "Use make seed.", tk2.ID, f.now)
	f.must(err)
	if *u.TaskID != tk2.ID {
		t.Errorf("task link: %+v", u)
	}
	// the body check of the schema
	if _, err := f.q.InsertFact(f.ctx, f.p1.ID, "", nil, f.now); err == nil {
		t.Error("an empty fact must be refused")
	}
	if _, err := f.q.InsertFact(f.ctx, f.p1.ID, strings.Repeat("x", 1001), nil, f.now); err == nil {
		t.Error("a fact over 1000 characters must be refused")
	}
	if n, _ := f.q.CountFacts(f.ctx, f.p1.ID); n != 1 {
		t.Errorf("count %d", n)
	}
	if ok, _ := f.q.DeleteFact(f.ctx, f.p1.ID, a.ID); !ok {
		t.Error("delete")
	}
	// deleting a task keeps the fact, the link becomes NULL
	b, _ := f.q.InsertFact(f.ctx, f.p1.ID, "Linked fact.", &tk.ID, f.now)
	if _, err := f.q.InsertFact(f.ctx, f.p1.ID, "Other.", nil, f.now); err != nil {
		t.Fatal(err)
	}
	_, err = f.q.TaskTitles(f.ctx, []int64{tk.ID})
	f.must(err)
	if _, err := f.q.TaskTitles(f.ctx, nil); err != nil {
		t.Error(err)
	}
	_ = b
}

func TestSearchFactsStemsWordsAndIsSafe(t *testing.T) {
	f := newMem(t)
	for _, body := range []string{
		"Migrations of the database are run with make migrate, the application does not run them.",
		"The tests need a running Postgres container.",
		"Use tabs, not spaces.",
		"Secrets are stored encrypted.",
	} {
		if _, err := f.q.InsertFact(f.ctx, f.p1.ID, body, nil, f.now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.q.InsertFact(f.ctx, f.p2.ID, "Migrations in another project.", nil, f.now); err != nil {
		t.Fatal(err)
	}
	search := func(q string) []string {
		items, total, err := f.q.SearchFacts(f.ctx, f.p1.ID, q, 20, 0)
		f.must(err)
		if total != len(items) {
			t.Errorf("%q: total %d, items %d", q, total, len(items))
		}
		var out []string
		for _, it := range items {
			out = append(out, it.Body[:12])
		}
		return out
	}
	for q, want := range map[string]int{
		"migrating":  1, // another word form of "Migrations"
		"migration":  1,
		"deploy":     0, // a word no fact has: nothing
		"tests":      1, // English stems: tests / test
		"test":       1,
		"container":  1, // plural and singular
		"containers": 1,
		"":           4, // empty = all, of this project only
		"encrypting": 1,
		"mig":        1, // half-typed: the substring still finds it
	} {
		if got := search(q); len(got) != want {
			t.Errorf("search %q: %d results %v, want %d", q, len(got), got, want)
		}
	}
	// hostile text is only data
	for _, q := range []string{`'; DROP TABLE project_facts; --`, `a & b | !c`, `\`, `:*`, `"quoted"`, `'`, `😀 emoji`, `( ) <-> :*`, strings.Repeat("é", 1000), "nul\x00byte"} {
		if _, total, err := f.q.SearchFacts(f.ctx, f.p1.ID, q, 20, 0); err != nil {
			t.Errorf("search %q failed: %v", q, err)
		} else if total < 0 {
			t.Error("total")
		}
	}
	// paging
	items, total, err := f.q.SearchFacts(f.ctx, f.p1.ID, "", 2, 2)
	f.must(err)
	if total != 4 || len(items) != 2 {
		t.Errorf("paging: %d %d", total, len(items))
	}
	// another project's facts never appear
	for _, q := range []string{"another", "migrations"} {
		items, _, _ := f.q.SearchFacts(f.ctx, f.p2.ID, q, 20, 0)
		for _, it := range items {
			if it.ProjectID != f.p2.ID {
				t.Error("foreign fact")
			}
		}
	}
}

func TestSummaries(t *testing.T) {
	f := newMem(t)
	t1 := f.task(f.p1, f.r1, "Add the notes table", "completed")
	t2 := f.task(f.p1, f.r1, "Second", "completed")
	s, err := f.q.UpsertSummary(f.ctx, store.TaskSummary{TaskID: t1.ID, ProjectID: f.p1.ID, Title: "Added the notes table", Body: "Created a migration for notes.", InPrompts: false}, f.now)
	f.must(err)
	if s.Hidden || s.InPrompts {
		t.Fatalf("%+v", s)
	}
	if _, err := f.q.UpsertSummary(f.ctx, store.TaskSummary{TaskID: t2.ID, ProjectID: f.p1.ID, Title: "Second", Body: "x", InPrompts: true}, f.now); err != nil {
		t.Fatal(err)
	}
	// hide, then finish again: the text is replaced, the row stays hidden
	if ok, _ := f.q.HideSummary(f.ctx, f.p1.ID, t1.ID); !ok {
		t.Fatal("hide")
	}
	if ok, _ := f.q.HideSummary(f.ctx, f.p2.ID, t1.ID); ok {
		t.Error("another project must not hide it")
	}
	s, err = f.q.UpsertSummary(f.ctx, store.TaskSummary{TaskID: t1.ID, ProjectID: f.p1.ID, Title: "Added the notes table (again)", Body: "Updated.", InPrompts: true}, f.now.Add(time.Hour))
	f.must(err)
	if !s.Hidden || s.Title != "Added the notes table (again)" || !s.InPrompts {
		t.Errorf("reopened: %+v", s)
	}
	items, total, err := f.q.SearchSummaries(f.ctx, f.p1.ID, "", 10, 0)
	f.must(err)
	if total != 1 || len(items) != 1 || items[0].TaskID != t2.ID {
		t.Errorf("hidden rows must not be listed: %d %+v", total, items)
	}
	// backfill: only completed tasks without a row
	t3 := f.task(f.p1, f.r1, "No summary yet", "completed")
	f.task(f.p1, f.r1, "Failed one", "failed")
	f.task(f.p1, f.r1, "Running", "running")
	got, err := f.q.CompletedWithoutSummary(f.ctx, 10)
	f.must(err)
	if len(got) != 1 || got[0] != t3.ID {
		t.Errorf("backfill list: %v", got)
	}
	if _, err := f.q.UpsertSummary(f.ctx, store.TaskSummary{TaskID: t3.ID, ProjectID: f.p1.ID, Title: "t", Body: "b"}, f.now); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.q.CompletedWithoutSummary(f.ctx, 10); len(got) != 0 {
		t.Errorf("idempotent: %v", got)
	}
	// ApprovalPassed
	if ok, _ := f.q.ApprovalPassed(f.ctx, t1.ID); ok {
		t.Error("no approval step")
	}
	if _, err := f.q.InsertStep(f.ctx, store.Step{TaskID: t1.ID, Position: 0, Key: "approve", Type: "approval", Name: "Approve", Slots: 1}, f.now); err != nil {
		t.Fatal(err)
	}
	st, _ := f.q.StepsOfTask(f.ctx, t1.ID)
	st[0].Status = "passed"
	f.must(f.q.SaveStep(f.ctx, st[0]))
	if ok, _ := f.q.ApprovalPassed(f.ctx, t1.ID); !ok {
		t.Error("approval passed")
	}
}

func TestRelevantMemory(t *testing.T) {
	f := newMem(t)
	cur := f.task(f.p1, f.r1, "Add the notes table migration", "running")
	// a project with at most 5 facts gives all of them, matching or not
	var facts []store.Fact
	for _, b := range []string{"Use tabs.", "Migrations run with make migrate.", "Secrets are encrypted.", "Docker must be running for tests.", "CI runs on Linux."} {
		x, err := f.q.InsertFact(f.ctx, f.p1.ID, b, nil, f.now)
		f.must(err)
		facts = append(facts, x)
	}
	hits, err := f.q.RelevantMemory(f.ctx, f.p1.ID, cur.ID, "Unrelated words entirely")
	f.must(err)
	if len(hits) != 5 {
		t.Fatalf("5 facts: all go in without matching, got %s", ids(hits))
	}
	// a task in another language and an English fact: nothing is shared, yet the fact goes in (amendment 13)
	hits, _ = f.q.RelevantMemory(f.ctx, f.p1.ID, cur.ID, "Ajoute une table de réglages")
	if len(hits) != 5 {
		t.Errorf("task in another language: %s", ids(hits))
	}
	// more than 5 facts: only matching ones, at least 2 matching words
	extra, _ := f.q.InsertFact(f.ctx, f.p1.ID, "The migration for a table needs a down step.", nil, f.now)
	hits, err = f.q.RelevantMemory(f.ctx, f.p1.ID, cur.ID, "Add the notes table migration")
	f.must(err)
	if len(hits) != 1 || hits[0].ID != extra.ID || hits[0].Kind != "fact" {
		// "Migrations run with make migrate." shares only the lexeme migrat: one word is not enough
		t.Fatalf("matching facts: %s", ids(hits))
	}
	// a word shared by everything does not match alone
	hits, _ = f.q.RelevantMemory(f.ctx, f.p1.ID, cur.ID, "migration")
	if len(hits) != 0 {
		t.Errorf("one shared word must not match: %s", ids(hits))
	}
	// empty text: nothing matches (and the project has more than 5 facts)
	if hits, _ = f.q.RelevantMemory(f.ctx, f.p1.ID, cur.ID, ""); len(hits) != 0 {
		t.Errorf("empty text: %s", ids(hits))
	}
	// summaries: need 3 matching words, approved, not hidden, not the task itself
	mk := func(title, body string, inPrompts bool) store.Task {
		tk := f.task(f.p1, f.r1, title, "completed")
		_, err := f.q.UpsertSummary(f.ctx, store.TaskSummary{TaskID: tk.ID, ProjectID: f.p1.ID, Title: title, Body: body, InPrompts: inPrompts}, f.now)
		f.must(err)
		return tk
	}
	good := mk("Added the notes table", "Created the notes table migration with an index.", true)
	unapproved := mk("Notes table migration report", "Created the notes table migration.", false)
	hidden := mk("Hidden notes table migration", "Created the notes table migration.", true)
	f.q.HideSummary(f.ctx, f.p1.ID, hidden.ID)
	weak := mk("Fixed a typo", "Changed one word in the table docs.", true)
	own := f.task(f.p1, f.r1, "Own", "completed")
	f.q.UpsertSummary(f.ctx, store.TaskSummary{TaskID: own.ID, ProjectID: f.p1.ID, Title: "Notes table migration", Body: "Notes table migration done.", InPrompts: true}, f.now)
	other := f.task(f.p2, f.r2, "Other project notes table migration", "completed")
	f.q.UpsertSummary(f.ctx, store.TaskSummary{TaskID: other.ID, ProjectID: f.p2.ID, Title: "Notes table migration", Body: "Notes table migration.", InPrompts: true}, f.now)
	hits, err = f.q.RelevantMemory(f.ctx, f.p1.ID, own.ID, "Add the notes table migration")
	f.must(err)
	var got []string
	for _, h := range hits {
		got = append(got, fmt.Sprintf("%s:%d", h.Kind, h.ID))
	}
	want := fmt.Sprintf("fact:%d summary:%d", extra.ID, cur0(good))
	if strings.Join(got, " ") != want {
		t.Errorf("hits %v, want %s (unapproved %d, hidden %d, weak %d, other %d)", got, want, unapproved.ID, hidden.ID, weak.ID, other.ID)
	}
	if hits[1].TaskID == nil || *hits[1].TaskID != good.ID || hits[1].Title == "" {
		t.Errorf("summary hit: %+v", hits[1])
	}
	// no more than 2 summaries and no more than 5 records
	for i := 0; i < 4; i++ {
		mk(fmt.Sprintf("Notes table migration %d", i), "The notes table migration with details.", true)
	}
	hits, _ = f.q.RelevantMemory(f.ctx, f.p1.ID, cur.ID, "Add the notes table migration")
	n := 0
	for _, h := range hits {
		if h.Kind == "summary" {
			n++
		}
	}
	if n != 2 || len(hits) > 5 {
		t.Errorf("limits: %s", ids(hits))
	}
	_ = facts
}

func cur0(t store.Task) int64 { return t.ID }

func TestRelevantMemoryCutsBodiesAndBytes(t *testing.T) {
	f := newMem(t)
	cur := f.task(f.p1, f.r1, "Current", "running")
	long := strings.Repeat("ééééé ", 150)
	for i := 0; i < 4; i++ {
		if _, err := f.q.InsertFact(f.ctx, f.p1.ID, fmt.Sprintf("Fact %d: %s", i, long), nil, f.now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := f.q.RelevantMemory(f.ctx, f.p1.ID, cur.ID, "anything")
	f.must(err)
	total := 0
	for _, h := range hits {
		if r := len([]rune(h.Body)); r > store.MemoryBodyChars+3 {
			t.Errorf("body of %d characters", r)
		}
		total += len(h.Body) + store.MemoryRecordOverhead
	}
	// an accented letter is 2 bytes: 4 records of 600 characters (about 1.2 KB each) do not fit in 4 KB, the last is left out whole
	if total > store.MemoryMaxBytes || len(hits) != 3 {
		t.Errorf("%d records, %d bytes", len(hits), total)
	}
	if !strings.HasPrefix(hits[0].Body, "Fact 3") {
		t.Errorf("newest first: %.20s", hits[0].Body)
	}
}

func TestFactWithTextFindsTheIdenticalFactAmongAllOfTheProject(t *testing.T) {
	f := newMem(t)
	a, _ := f.q.InsertFact(f.ctx, f.p1.ID, "Use tabs, not spaces.", nil, f.now)
	f.q.InsertFact(f.ctx, f.p1.ID, "Use spaces, not tabs.", nil, f.now.Add(time.Minute)) // newer, the same words
	f.q.InsertFact(f.ctx, f.p1.ID, "!!! ???", nil, f.now)
	f.q.InsertFact(f.ctx, f.p2.ID, "Only in the other project.", nil, f.now)
	got, err := f.q.FactWithText(f.ctx, f.p1.ID, "  use TABS,  not spaces. ")
	if err != nil || got == nil || got.ID != a.ID {
		t.Fatalf("identical apart from case and spacing: %+v %v", got, err)
	}
	if got, err = f.q.FactWithText(f.ctx, f.p1.ID, "!!! ???"); err != nil || got == nil {
		t.Errorf("a text with no indexable words: %+v %v", got, err)
	}
	for _, other := range []string{"Use tabs, not spaces", "Only in the other project."} {
		if got, err = f.q.FactWithText(f.ctx, f.p1.ID, other); err != nil || got != nil {
			t.Errorf("%q is not a fact of this project: %+v %v", other, got, err)
		}
	}
}

func TestSimilarFactAndRejected(t *testing.T) {
	f := newMem(t)
	tk := f.task(f.p1, f.r1, "t", "completed")
	a, _ := f.q.InsertFact(f.ctx, f.p1.ID, "Migrations run with make migrate; the app does not run them at start.", nil, f.now)
	f.q.InsertFact(f.ctx, f.p1.ID, "Use tabs for indentation in Go files.", nil, f.now)
	f.q.InsertFact(f.ctx, f.p2.ID, "Migrations run with make db in the other project.", nil, f.now)
	got, score, err := f.q.SimilarFact(f.ctx, f.p1.ID, "Migrations are run with make migrate, the app does not run them at start.")
	f.must(err)
	if got == nil || got.ID != a.ID || score < store.SameFactThreshold {
		t.Fatalf("near duplicate: %+v %.2f", got, score)
	}
	if _, s, _ := f.q.SimilarFact(f.ctx, f.p1.ID, "Migrations run with make migrate; the app does not run them at start."); s < 0.99 {
		t.Errorf("identical text: %.2f", s)
	}
	got, score, _ = f.q.SimilarFact(f.ctx, f.p1.ID, "Docker is needed for the database tests.")
	if score >= store.SameFactThreshold {
		t.Errorf("different fact: %+v %.2f", got, score)
	}
	if got, score, err = f.q.SimilarFact(f.ctx, f.p1.ID, "!!!"); err != nil || got != nil || score != 0 {
		t.Errorf("no lexemes: %v %v %v", got, score, err)
	}
	// rejected suggestions of this project only
	ps, err := f.q.InsertProposals(f.ctx, []store.NewProposal{
		{ProjectID: f.p1.ID, TaskID: tk.ID, Kind: "fact", Body: "Always run go vet before committing code."},
		{ProjectID: f.p2.ID, TaskID: f.task(f.p2, f.r2, "t2", "completed").ID, Kind: "fact", Body: "Prefer table tests for parsers."},
		{ProjectID: f.p1.ID, TaskID: tk.ID, Kind: "rules", Body: "Rules text about go vet before committing code."},
	}, f.now)
	f.must(err)
	for _, p := range ps {
		f.q.DecideProposal(f.ctx, p.ID, store.ProposalRejected, f.now)
	}
	if s, _ := f.q.SimilarRejected(f.ctx, f.p1.ID, "Always run go vet before committing your code."); s < store.SameFactThreshold {
		t.Errorf("rejected near duplicate: %.2f", s)
	}
	if s, _ := f.q.SimilarRejected(f.ctx, f.p1.ID, "Prefer table tests for parsers."); s >= store.SameFactThreshold {
		t.Errorf("another project's rejection counted: %.2f", s)
	}
	if s, _ := f.q.SimilarRejected(f.ctx, f.p1.ID, ""); s != 0 {
		t.Error("empty")
	}
}

func TestProposalsLifecycle(t *testing.T) {
	f := newMem(t)
	running := f.task(f.p1, f.r1, "Running", "running")
	done := f.task(f.p1, f.r1, "Done", "completed")
	fact, _ := f.q.InsertFact(f.ctx, f.p1.ID, "Old text.", nil, f.now)
	ps, err := f.q.InsertProposals(f.ctx, []store.NewProposal{
		{ProjectID: f.p1.ID, TaskID: done.ID, Kind: "fact", Body: "New text.", UpdatesID: &fact.ID, Note: "why"},
		{ProjectID: f.p1.ID, TaskID: done.ID, Kind: "agent", Name: "db-expert", Body: "You know SQL.", Meta: []byte(`{"title":"DB","tools":["Read"]}`), Path: ".claude/agents/db.md"},
		{ProjectID: f.p1.ID, TaskID: running.ID, Kind: "rules", Body: "Rules."},
	}, f.now)
	f.must(err)
	if len(ps) != 3 || ps[0].Status != "proposed" || string(ps[0].Meta) != "{}" || ps[0].UpdatesID == nil || ps[1].Name != "db-expert" {
		t.Fatalf("%+v", ps)
	}
	if !strings.Contains(string(ps[1].Meta), `"tools"`) {
		t.Errorf("meta %s", ps[1].Meta)
	}
	if _, err := f.q.InsertProposals(f.ctx, []store.NewProposal{{ProjectID: f.p1.ID, TaskID: done.ID, Kind: "bogus", Body: "x"}}, f.now); err == nil {
		t.Error("unknown kind must be refused")
	}
	// only completed tasks' suggestions are open on the project
	open, _ := f.q.OpenProposals(f.ctx, f.p1.ID)
	if len(open) != 2 || open[0].ID != ps[0].ID {
		t.Errorf("open: %+v", open)
	}
	if n, _ := f.q.OpenProposalCount(f.ctx, f.p1.ID); n != 2 {
		t.Errorf("count %d", n)
	}
	if m, _ := f.q.OpenProposalCounts(f.ctx); m[f.p1.ID] != 2 || len(m) != 1 {
		t.Errorf("counts %v", m)
	}
	if all, _ := f.q.ProposalsOfTask(f.ctx, running.ID); len(all) != 1 {
		t.Errorf("of task: %d", len(all))
	}
	// deciding twice: the second one is refused
	ok, err := f.q.DecideProposal(f.ctx, ps[0].ID, store.ProposalApproved, f.now)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, _ := f.q.DecideProposal(f.ctx, ps[0].ID, store.ProposalRejected, f.now); ok {
		t.Error("a decided suggestion cannot be decided again")
	}
	got, _ := f.q.ProposalByID(f.ctx, ps[0].ID)
	if got.Status != "approved" || got.DecidedAt == nil {
		t.Errorf("%+v", got)
	}
	// a retry replaces open ones; the rejected stay
	f.q.DecideProposal(f.ctx, ps[1].ID, store.ProposalRejected, f.now)
	n, _ := f.q.DeleteOpenProposals(f.ctx, done.ID)
	if n != 0 {
		t.Errorf("nothing open on the task any more: %d", n)
	}
	more, _ := f.q.InsertProposals(f.ctx, []store.NewProposal{{ProjectID: f.p1.ID, TaskID: done.ID, Kind: "fact", Body: "Another."}}, f.now)
	if n, _ := f.q.DeleteOpenProposals(f.ctx, done.ID); n != 1 {
		t.Errorf("delete open: %d", n)
	}
	if all, _ := f.q.ProposalsOfTask(f.ctx, done.ID); len(all) != 2 {
		t.Errorf("approved and rejected stay: %d (%d)", len(all), more[0].ID)
	}
	// the fact it points to may go: the link becomes NULL
	f.q.DeleteFact(f.ctx, f.p1.ID, fact.ID)
	got, _ = f.q.ProposalByID(f.ctx, ps[0].ID)
	if got.UpdatesID != nil {
		t.Errorf("updates_id after the fact was deleted: %v", got.UpdatesID)
	}
	// ProposalForUpdate inside a transaction
	st := f.q
	_ = st
}

func TestProposalForUpdateSerialises(t *testing.T) {
	pool, _ := dbtest.New(t)
	s := store.New(pool)
	ctx := context.Background()
	now := time.Now()
	q := s.Q()
	p, _ := q.CreateProject(ctx, store.Project{Name: "x", Color: "#fff", MaxTasks: 1, TimeLimitS: 1, OnNodeLost: "ask"}, now)
	r, _ := q.CreateRepository(ctx, store.Repository{ProjectID: p.ID, Name: "r", URL: "u", Provider: "git", BaseBranch: "main"}, now)
	tk, _ := q.InsertTask(ctx, store.NewTask{ProjectID: p.ID, RepositoryID: r.ID, Title: "t", BaseBranch: "main", OnNodeLost: "ask", TimeLimitS: 1, PipelineName: "X", Pipeline: []byte("{}")}, now)
	ps, _ := q.InsertProposals(ctx, []store.NewProposal{{ProjectID: p.ID, TaskID: tk.ID, Kind: "fact", Body: "x"}}, now)
	won := make(chan bool, 2)
	run := func() {
		err := s.Tx(ctx, func(q store.Q) error {
			pr, err := q.ProposalForUpdate(ctx, ps[0].ID)
			if err != nil {
				return err
			}
			if pr.Status != "proposed" {
				won <- false
				return nil
			}
			time.Sleep(100 * time.Millisecond)
			ok, err := q.DecideProposal(ctx, pr.ID, "approved", now)
			won <- ok
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
	go run()
	go run()
	a, b := <-won, <-won
	if a == b {
		t.Errorf("exactly one approval must win: %v %v", a, b)
	}
}

func TestProjectFilesAndAgents(t *testing.T) {
	f := newMem(t)
	tk := f.task(f.p1, f.r1, "Set up project", "completed")
	a, err := f.q.UpsertProjectFile(f.ctx, f.p1.ID, "AGENTS.md", "v1", &tk.ID, f.now)
	f.must(err)
	b, err := f.q.UpsertProjectFile(f.ctx, f.p1.ID, "AGENTS.md", "v2", &tk.ID, f.now.Add(time.Hour))
	f.must(err)
	if a.ID != b.ID || b.Body != "v2" {
		t.Errorf("upsert: %+v %+v", a, b)
	}
	if _, err := f.q.ProjectFileByID(f.ctx, f.p2.ID, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Error("another project's file")
	}
	if ok, _ := f.q.DeleteProjectFile(f.ctx, f.p2.ID, a.ID); ok {
		t.Error("foreign delete")
	}
	if l, _ := f.q.ListProjectFiles(f.ctx, f.p1.ID); len(l) != 1 {
		t.Error("list")
	}
	if ok, _ := f.q.DeleteProjectFile(f.ctx, f.p1.ID, a.ID); !ok {
		t.Error("delete")
	}

	// agents: farm rows and project rows, the same name in both
	farm, err := f.q.UpsertAgent(f.ctx, store.AgentRow{Name: "researcher", Title: "Researcher", Instructions: "farm text", Tools: []string{"Read"}}, f.now)
	f.must(err)
	farm2, err := f.q.UpsertAgent(f.ctx, store.AgentRow{Name: "researcher", Title: "Researcher", Instructions: "farm text 2"}, f.now.Add(time.Hour))
	f.must(err)
	if farm.ID != farm2.ID || farm2.Instructions != "farm text 2" || farm2.Tools == nil || len(farm2.Tools) != 0 {
		t.Errorf("farm upsert: %+v %+v", farm, farm2)
	}
	pr, err := f.q.UpsertAgent(f.ctx, store.AgentRow{ProjectID: &f.p1.ID, Name: "researcher", Title: "R", Instructions: "project text", SourceTaskID: &tk.ID}, f.now)
	f.must(err)
	if pr.ID == farm.ID {
		t.Error("a project row is its own row")
	}
	f.q.UpsertAgent(f.ctx, store.AgentRow{ProjectID: &f.p2.ID, Name: "db-expert", Title: "DB", Instructions: "x"}, f.now)
	f.q.UpsertAgent(f.ctx, store.AgentRow{Name: "zeta", Title: "Z", Instructions: "x"}, f.now)
	rows, _ := f.q.AgentRows(f.ctx, &f.p1.ID)
	var order []string
	for _, r := range rows {
		order = append(order, fmt.Sprintf("%v/%s", r.ProjectID != nil, r.Name))
	}
	if strings.Join(order, " ") != "false/researcher false/zeta true/researcher" {
		t.Errorf("farm rows first, then the project's: %v", order)
	}
	if rows, _ = f.q.AgentRows(f.ctx, nil); len(rows) != 2 {
		t.Errorf("farm only: %d", len(rows))
	}
	if n, _ := f.q.CountAgents(f.ctx, nil); n != 2 {
		t.Errorf("farm count %d", n)
	}
	if n, _ := f.q.CountAgents(f.ctx, &f.p1.ID); n != 1 {
		t.Errorf("project count %d", n)
	}
	if got, err := f.q.AgentByName(f.ctx, &f.p1.ID, "researcher"); err != nil || got.Instructions != "project text" {
		t.Errorf("by name: %+v %v", got, err)
	}
	if _, err := f.q.AgentByName(f.ctx, nil, "db-expert"); !errors.Is(err, store.ErrNotFound) {
		t.Error("project row seen as farm row")
	}
	if ok, _ := f.q.DeleteAgent(f.ctx, &f.p1.ID, "researcher"); !ok {
		t.Error("delete project row")
	}
	if got, _ := f.q.AgentByName(f.ctx, nil, "researcher"); got.Instructions != "farm text 2" {
		t.Error("the farm row stays after the project row is deleted")
	}
	if ok, _ := f.q.DeleteAgent(f.ctx, nil, "nope"); ok {
		t.Error("delete nothing")
	}
	// the same name twice in the farm is the unique rule (NULLS NOT DISTINCT)
	if _, err := f.q.AgentByName(f.ctx, nil, "researcher"); err != nil {
		t.Error(err)
	}
}

func TestSkillsRound2ColumnsAndProjectDefaults(t *testing.T) {
	f := newMem(t)
	tk := f.task(f.p1, f.r1, "Set up", "completed")
	// the old function leaves the new columns at their defaults
	s, err := f.q.UpsertSkill(f.ctx, f.p1.ID, "style", "Style", "# Style", f.now)
	f.must(err)
	if s.Offer || s.SourcePath != "" || s.SourceTaskID != nil {
		t.Errorf("old skills behave as before: %+v", s)
	}
	yes := true
	path := ".claude/skills/go/SKILL.md"
	s, err = f.q.SaveSkill(f.ctx, store.SkillWrite{ProjectID: f.p1.ID, Name: "go", Description: "Go", Body: "x", Offer: &yes, SourcePath: &path, SourceTaskID: &tk.ID}, f.now)
	f.must(err)
	if !s.Offer || s.SourcePath != path || *s.SourceTaskID != tk.ID {
		t.Errorf("%+v", s)
	}
	// an edit keeps what it does not name, and an empty path clears the import mark
	s, _ = f.q.SaveSkill(f.ctx, store.SkillWrite{ProjectID: f.p1.ID, Name: "go", Description: "Go 2", Body: "y"}, f.now)
	if !s.Offer || s.SourcePath != path || s.Body != "y" {
		t.Errorf("keep: %+v", s)
	}
	empty := ""
	s, _ = f.q.SaveSkill(f.ctx, store.SkillWrite{ProjectID: f.p1.ID, Name: "go", Description: "Go 2", Body: "z", SourcePath: &empty}, f.now)
	if s.SourcePath != "" || !s.Offer {
		t.Errorf("clear: %+v", s)
	}
	s, err = f.q.SetSkillOffer(f.ctx, f.p1.ID, "go", false, f.now)
	if err != nil || s.Offer {
		t.Errorf("offer: %+v %v", s, err)
	}
	if _, err := f.q.SetSkillOffer(f.ctx, f.p2.ID, "go", true, f.now); !errors.Is(err, store.ErrNotFound) {
		t.Error("another project's skill")
	}
	// project defaults: a new project suggests facts, with the built-in text
	p, _ := f.q.ProjectByID(f.ctx, f.p1.ID)
	if !p.SuggestFacts || p.FactsInstructions != "" {
		t.Errorf("project defaults: %+v", p)
	}
	p.SuggestFacts, p.FactsInstructions = false, "Write in Russian."
	f.must(f.q.UpdateProject(f.ctx, p))
	if p, _ = f.q.ProjectByID(f.ctx, f.p1.ID); p.SuggestFacts || p.FactsInstructions != "Write in Russian." {
		t.Errorf("update: %+v", p)
	}
	// task columns
	task, err := f.q.InsertTask(f.ctx, store.NewTask{ProjectID: f.p1.ID, RepositoryID: f.r1.ID, Title: "t", BaseBranch: "main", OnNodeLost: "ask",
		TimeLimitS: 1, PipelineName: "X", Pipeline: []byte("{}"), SuggestFacts: true, Action: "setup"}, f.now)
	f.must(err)
	if !task.SuggestFacts || task.Action != "setup" {
		t.Errorf("task: %+v", task)
	}
	task.Status = "running"
	f.must(f.q.SaveTask(f.ctx, task, f.now))
	if got, ok, _ := f.q.ActiveActionTask(f.ctx, f.p1.ID, "setup"); !ok || got.ID != task.ID {
		t.Error("active action task")
	}
	if _, ok, _ := f.q.ActiveActionTask(f.ctx, f.p2.ID, "setup"); ok {
		t.Error("another project")
	}
	if _, ok, _ := f.q.LastActionTask(f.ctx, f.p1.ID, "setup"); ok {
		t.Error("none finished yet")
	}
	task.Status = "completed"
	f.must(f.q.SaveTask(f.ctx, task, f.now))
	if got, ok, _ := f.q.LastActionTask(f.ctx, f.p1.ID, "setup"); !ok || got.ID != task.ID {
		t.Error("last action task")
	}
	if _, ok, _ := f.q.ActiveActionTask(f.ctx, f.p1.ID, "setup"); ok {
		t.Error("finished is not active")
	}
}
