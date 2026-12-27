package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

var update = flag.Bool("update", false, "rewrite golden files")

// The numbers of the project memory as the FAQ states them. The dashboard's
// faq.test.ts compares web-ui/src/faq/05-memory.md with this file.
func TestMemoryLimitsGolden(t *testing.T) {
	got, err := json.MarshalIndent(struct {
		Records        int     `json:"records"`          // facts and summaries together in one prompt
		Summaries      int     `json:"summaries"`        // of those, at most
		RecordChars    int     `json:"record_chars"`     // each record is cut to this
		TotalBytes     int     `json:"total_bytes"`      // all records together
		AllFactsUpTo   int     `json:"all_facts_up_to"`  // a project with at most this many facts gives all of them
		FactStems      int     `json:"fact_stems"`       // shared word stems a fact needs
		SummaryStems   int     `json:"summary_stems"`    // and a summary
		TaskTextBytes  int     `json:"task_text_bytes"`  // how much of the task the stems are taken from
		SuggestedFacts int     `json:"suggested_facts"`  // facts an agent may suggest in one task
		FactChars      int     `json:"fact_chars"`       // one fact
		SameFact       float64 `json:"same_fact_shared"` // share of stems from which a fact is offered as an update
	}{
		store.MemoryMaxRecords, store.MemoryMaxSummaries, store.MemoryBodyChars, store.MemoryMaxBytes, store.MemoryAllFactsUpTo,
		store.MemoryMinFactMatches, store.MemoryMinSummaryMatches, store.MemoryQueryBytes, protocol.MaxFactsPerTask, protocol.MaxFactBytes, store.SameFactThreshold,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "memory_limits.json")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/store -run MemoryLimits -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("a limit changed: run go test ./internal/store -run MemoryLimits -update and correct web-ui/src/faq/05-memory.md\n got: %s\nwant: %s", got, want)
	}
}

func TestAgentRowsOfRound3(t *testing.T) {
	f := newMem(t)
	// every column comes back; receives distinguishes "inherited" from "only the task"
	in := store.AgentRow{Name: "coder-2", Kind: "component", StepType: "agent", Title: "Coder 2.0", Description: "d", Model: "claude-opus-5-6", Effort: "high",
		CodexModel: "gpt-6.2-sol", CodexEffort: "low", Files: "scratch", Receives: &[]string{"rules", "diff"}, Asks: "never", Instructions: "x"}
	got, err := f.q.UpsertAgent(f.ctx, in, f.now)
	f.must(err)
	if got.Kind != "component" || got.StepType != "agent" || got.CodexModel != "gpt-6.2-sol" || got.CodexEffort != "low" || got.Files != "scratch" ||
		got.Receives == nil || !reflect.DeepEqual(*got.Receives, []string{"rules", "diff"}) || got.Asks != "never" {
		t.Errorf("%+v", got)
	}
	in.Receives, in.Files, in.Asks = nil, "", ""
	if got, err = f.q.UpsertAgent(f.ctx, in, f.now); err != nil || got.Receives != nil || got.Files != "" {
		t.Errorf("inherited: %+v %v", got, err)
	}
	in.Receives = &[]string{}
	if got, err = f.q.UpsertAgent(f.ctx, in, f.now); err != nil || got.Receives == nil || len(*got.Receives) != 0 {
		t.Errorf("only the task: %+v %v", got, err)
	}
	if h, err := f.q.UpsertAgent(f.ctx, store.AgentRow{Name: "h", Instructions: "x"}, f.now); err != nil || h.Kind != "helper" {
		t.Errorf("a row without a kind is a helper: %+v %v", h, err)
	}

	// switched off in one project
	if off, err := f.q.AgentsOff(f.ctx, f.p1.ID); err != nil || off == nil || len(off) != 0 {
		t.Errorf("none: %v %v", off, err)
	}
	for _, n := range []string{"tester", "coder-2", "coder-2"} { // twice is fine
		f.must(f.q.SetAgentOff(f.ctx, f.p1.ID, n, true))
	}
	if off, _ := f.q.AgentsOff(f.ctx, f.p1.ID); strings.Join(off, ",") != "coder-2,tester" {
		t.Errorf("off: %v", off)
	}
	if off, _ := f.q.AgentsOff(f.ctx, f.p2.ID); len(off) != 0 {
		t.Errorf("another project: %v", off)
	}
	f.must(f.q.SetAgentOff(f.ctx, f.p1.ID, "tester", false))
	f.must(f.q.SetAgentOff(f.ctx, f.p1.ID, "tester", false))

	// which projects changed an agent or switched it off, each once
	for _, id := range []int64{f.p1.ID, f.p2.ID} {
		_, err := f.q.UpsertAgent(f.ctx, store.AgentRow{ProjectID: &id, Name: "coder-2", Kind: "component", Instructions: "ours"}, f.now)
		f.must(err)
	}
	f.must(f.q.SetAgentOff(f.ctx, f.p2.ID, "adviser", true))
	in2, err := f.q.AgentProjects(f.ctx)
	f.must(err)
	if !reflect.DeepEqual(in2, map[string][]string{"coder-2": {"one", "two"}, "adviser": {"two"}}) {
		t.Errorf("projects: %v", in2)
	}
	// a row that changes nothing does not count, except that no tool list differs from the farm's list
	_, err = f.q.UpsertAgent(f.ctx, store.AgentRow{ProjectID: &f.p1.ID, Name: "planner", Kind: "component"}, f.now)
	f.must(err)
	_, err = f.q.UpsertAgent(f.ctx, store.AgentRow{ProjectID: &f.p1.ID, Name: "researcher"}, f.now)
	f.must(err)
	if in2, _ = f.q.AgentProjects(f.ctx); in2["planner"] != nil || in2["researcher"] != nil || len(in2) != 2 {
		t.Errorf("rows without a change: %v", in2)
	}
	farm, err := f.q.UpsertAgent(f.ctx, store.AgentRow{Name: "researcher", Tools: []string{"Read"}}, f.now)
	f.must(err)
	if in2, _ = f.q.AgentProjects(f.ctx); !reflect.DeepEqual(in2["researcher"], []string{"one"}) {
		t.Errorf("every tool instead of the farm's list %v: %v", farm.Tools, in2)
	}
	for _, id := range []*int64{nil, &f.p1.ID} {
		_, err = f.q.DeleteAgent(f.ctx, id, "researcher")
		f.must(err)
	}
	_, err = f.q.UpsertAgent(f.ctx, store.AgentRow{ProjectID: &f.p1.ID, Name: "planner", Kind: "component", Receives: &[]string{}}, f.now)
	f.must(err)
	if in2, _ = f.q.AgentProjects(f.ctx); !reflect.DeepEqual(in2["planner"], []string{"one"}) {
		t.Errorf("receives only the task: %v", in2)
	}
	_, err = f.q.DeleteAgent(f.ctx, &f.p1.ID, "planner")
	f.must(err)
	f.must(f.q.ArchiveProject(f.ctx, f.p2.ID, f.now))
	if in2, _ = f.q.AgentProjects(f.ctx); !reflect.DeepEqual(in2, map[string][]string{"coder-2": {"one"}}) {
		t.Errorf("archived projects do not count: %v", in2)
	}

	// deleting an agent of the farm leaves no project version and no mark
	if ok, err := f.q.DeleteFarmAgent(f.ctx, "adviser"); ok || err != nil {
		t.Errorf("the farm has no row for the adviser: %v %v", ok, err)
	}
	if off, _ := f.q.AgentsOff(f.ctx, f.p2.ID); strings.Join(off, ",") != "adviser" {
		t.Errorf("nothing was deleted, so the mark stays: %v", off)
	}
	if ok, err := f.q.DeleteFarmAgent(f.ctx, "coder-2"); !ok || err != nil {
		t.Errorf("delete: %v %v", ok, err)
	}
	for _, id := range []*int64{nil, &f.p1.ID, &f.p2.ID} {
		if _, err := f.q.AgentByName(f.ctx, id, "coder-2"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a version is left: %v", err)
		}
	}
	if off, _ := f.q.AgentsOff(f.ctx, f.p1.ID); len(off) != 0 {
		t.Errorf("a mark is left: %v", off)
	}
	if _, err := f.q.AgentByName(f.ctx, nil, "h"); err != nil {
		t.Error("another agent was deleted")
	}
}

func TestSharedTexts(t *testing.T) {
	f := newMem(t)
	if m, err := f.q.SharedTexts(f.ctx); err != nil || m == nil || len(m) != 0 {
		t.Fatalf("%v %v", m, err)
	}
	f.must(f.q.PutSharedText(f.ctx, "finish", "one", f.now))
	f.must(f.q.PutSharedText(f.ctx, "finish", "two", f.now.Add(time.Hour)))
	f.must(f.q.PutSharedText(f.ctx, "start", "", f.now))
	if m, _ := f.q.SharedTexts(f.ctx); !reflect.DeepEqual(m, map[string]string{"finish": "two", "start": ""}) {
		t.Errorf("%v", m)
	}
	if ok, err := f.q.DeleteSharedText(f.ctx, "finish"); !ok || err != nil {
		t.Error("reset")
	}
	if ok, _ := f.q.DeleteSharedText(f.ctx, "finish"); ok {
		t.Error("a second reset has nothing to do")
	}
}

func TestLockFarmFilesBlocksOtherWrites(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.New(t)
	st := store.New(pool)
	now := time.Now()
	var second error
	err := st.Tx(ctx, func(q store.Q) error {
		if err := q.LockFarmFiles(ctx); err != nil {
			return err
		}
		if _, err := q.CreatePipeline(ctx, "A", "name: A", now); err != nil {
			return err
		}
		// others can read, and cannot write until this transaction ends
		if _, err := st.Q().ListPipelines(ctx); err != nil {
			t.Errorf("read: %v", err)
		}
		short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		second = st.Q().PutSharedText(short, "start", "x", now)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if second == nil {
		t.Error("another write must wait")
	}
	if err := st.Q().PutSharedText(ctx, "start", "x", now); err != nil {
		t.Errorf("after the transaction: %v", err)
	}
}

// mkRun stores a finished run with a report.
func (f *memFix) mkRun(step store.Step, attempt int, status, files, report string, after time.Duration) store.StepRun {
	f.t.Helper()
	w, err := f.q.CreateWorker(f.ctx, step.Key+time.Now().Format("150405.000000000"), []byte(step.Key+time.Now().String()), f.now)
	f.must(err)
	yes := true
	r, err := f.q.InsertRun(f.ctx, step.ID, attempt, w.ID, "x.log", files, &yes, f.now)
	f.must(err)
	at, src := f.now.Add(after), "file"
	r.Status, r.FinishedAt = status, &at
	if report != "" {
		r.Report, r.ReportSource = &report, &src
	}
	f.must(f.q.SaveRun(f.ctx, r))
	return r
}

func (f *memFix) step(task store.Task, pos int, key, typ, status string) store.Step {
	f.t.Helper()
	s, err := f.q.InsertStep(f.ctx, store.Step{TaskID: task.ID, Position: pos, Key: key, Type: typ, Name: strings.ToUpper(key), Slots: 1}, f.now)
	f.must(err)
	s.Status = status
	f.must(f.q.SaveStep(f.ctx, s))
	return s
}

func TestRunsKeepFilesAndMayAsk(t *testing.T) {
	f := newMem(t)
	tk := f.task(f.p1, f.r1, "T", "running")
	st := f.step(tk, 0, "research", "agent", "passed")
	r := f.mkRun(st, 1, "passed", "read", "# R", 0)
	got, err := f.q.RunByStepAttempt(f.ctx, st.ID, 1)
	f.must(err)
	if got.Files != "read" || got.MayAsk == nil || !*got.MayAsk || got.ID != r.ID {
		t.Errorf("saving a run must not lose what it was started with: %+v", got)
	}
	w, err := f.q.CreateWorker(f.ctx, "w", []byte("w"), f.now)
	f.must(err)
	old, err := f.q.InsertRun(f.ctx, st.ID, 2, w.ID, "x.log", "", nil, f.now)
	f.must(err)
	if old.Files != "" || old.MayAsk != nil {
		t.Errorf("unknown stays unknown: %+v", old)
	}
}

func TestReportsBeforeAndLatestReportRun(t *testing.T) {
	f := newMem(t)
	tk := f.task(f.p1, f.r1, "T", "running")
	f.mkRun(f.step(tk, 0, "plan", "plan", "passed"), 1, "passed", "read", "# plan", 0)
	research := f.step(tk, 1, "research", "agent", "passed")
	f.mkRun(research, 1, "passed", "read", "# first", time.Minute)
	f.mkRun(research, 2, "passed", "read", "# second", 5*time.Minute)
	f.mkRun(f.step(tk, 2, "code", "agent", "passed"), 1, "passed", "keep", "# code", 2*time.Minute)
	f.mkRun(f.step(tk, 3, "silent", "agent", "passed"), 1, "passed", "scratch", "", 3*time.Minute)
	f.mkRun(f.step(tk, 4, "failed", "agent", "error"), 1, "error", "keep", "# failed", 4*time.Minute)
	f.step(tk, 5, "write", "agent", "running")
	list := func(pos int) string {
		l, err := f.q.ReportsBefore(f.ctx, tk.ID, pos)
		f.must(err)
		var s []string
		for _, r := range l {
			s = append(s, r.Name+"="+r.Text+"/"+r.Source)
			if r.At == nil || r.Attempt < 1 || r.StepID == 0 || strings.ToUpper(r.Key) != r.Name {
				t.Errorf("%+v", r)
			}
		}
		return strings.Join(s, " ")
	}
	if got := list(5); got != "RESEARCH=# second/file CODE=# code/file" {
		t.Errorf("the newest report of each passed agent step, in step order: %s", got)
	}
	if got := list(2); got != "RESEARCH=# second/file" {
		t.Errorf("only steps before: %s", got)
	}
	if got := list(1); got != "" {
		t.Errorf("a plan is not a report: %s", got)
	}
	// the newest report of all, and the newest of a step whose changes are kept
	latest := func(keep bool) string {
		r, key, ok, err := f.q.LatestReportRun(f.ctx, tk.ID, "agent", keep)
		f.must(err)
		if !ok {
			return "none"
		}
		return key + *r.Report
	}
	if got := latest(false); got != "research# second" {
		t.Errorf("any: %s", got)
	}
	if got := latest(true); got != "failed# failed" {
		t.Errorf("kept changes only: %s", got)
	}
	tk2 := f.task(f.p1, f.r1, "Old", "completed")
	f.mkRun(f.step(tk2, 0, "code", "agent", "passed"), 1, "passed", "", "# old", 0)
	if _, _, ok, _ := f.q.LatestReportRun(f.ctx, tk2.ID, "agent", true); !ok {
		t.Error("a run from before round 3 counts as one whose changes are kept")
	}
}

func TestApprovalPassedNeedsNoAgentOrPlanStepAfterIt(t *testing.T) {
	f := newMem(t)
	for _, c := range []struct {
		name  string
		steps []string // type:status
		want  bool
	}{
		{"code, approve, pr", []string{"agent:passed", "approval:passed", "pull_request:passed"}, true},
		{"no approval", []string{"agent:passed"}, false},
		{"not approved yet", []string{"agent:passed", "approval:queued"}, false},
		{"plan, approve, code", []string{"plan:passed", "approval:passed", "agent:passed"}, false},
		{"plan, approve, code, approve", []string{"plan:passed", "approval:passed", "agent:passed", "approval:passed"}, true},
		{"plan, approve", []string{"plan:passed", "approval:passed"}, true},
		{"plan, approve, plan", []string{"plan:passed", "approval:passed", "plan:passed"}, false},
		{"code, approve, plan", []string{"agent:passed", "approval:passed", "plan:passed"}, false},
		{"plan, approve, plan, approve", []string{"plan:passed", "approval:passed", "plan:passed", "approval:passed"}, true},
		{"the plan after it did not run", []string{"plan:passed", "approval:passed", "plan:skipped"}, true},
		{"the agent after it did not run", []string{"agent:passed", "approval:passed", "agent:skipped"}, true},
		{"a check after it", []string{"agent:passed", "approval:passed", "check:passed"}, true},
	} {
		tk := f.task(f.p1, f.r1, c.name, "completed")
		for i, s := range c.steps {
			typ, status, _ := strings.Cut(s, ":")
			f.step(tk, i, typ+"-"+string(rune('a'+i)), typ, status)
		}
		if got, err := f.q.ApprovalPassed(f.ctx, tk.ID); err != nil || got != c.want {
			t.Errorf("%s: %v %v", c.name, got, err)
		}
	}
}
