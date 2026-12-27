package db_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/events"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// A task's pipeline copy as the round 1 server stored it: model, effort,
// skills and subagents, but no `blocking`.
const v3PipelineJSON = `{"name":"Default","on_node_lost":"ask","steps":[
 {"id":"code","type":"agent","name":"Code","profile":"claude","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null,"model":"opus","effort":"high","skills":["style-guide"],"subagents":["researcher","adviser"]},
 {"id":"review","type":"reviewer","name":"Review","profile":"claude","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":{"goto":"code","max":2},"model":"","effort":"","skills":[],"subagents":[]},
 {"id":"approve","type":"approval","name":"Approve","profile":"","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null,"model":"","effort":"","skills":[],"subagents":[]},
 {"id":"pr","type":"pull_request","name":"Pull request","profile":"","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null,"model":"","effort":"","skills":[],"subagents":[]}]}`

// A custom pipeline with comments, a check step and a helper list.
const customV3YAML = `# our own pipeline
name: Ours
on_node_lost: wait
steps:
  - {id: plan, type: plan, profile: claude, subagents: [researcher]}
  # the author
  - {id: code, type: agent, profile: claude, model: claude-opus-4-7, effort: xhigh, skills: [style-guide]}
  - {id: test, type: check, run: make test, secrets: [NPM_TOKEN], on_fail: {goto: code, max: 3}}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

type v3 struct {
	proj, repo, worker                                              int64
	queued, running, waiting, approval, completed, failed, canceled int64
	pDefault, pCustom                                               int64
}

// seedV3 builds what a farm that has been in use since round 1 holds.
func seedV3(t *testing.T, pool *pgxpool.Pool) v3 {
	t.Helper()
	var s v3
	s.pDefault = scanInt(t, pool, `INSERT INTO pipelines (name, yaml, version, updated_at) VALUES ('Default', $1, 4, '2026-12-01') RETURNING id`, pipeline.Round1DefaultYAML)
	scanInt(t, pool, `INSERT INTO pipelines (name, yaml, version, updated_at) VALUES ('Quick fix', $1, 4, '2026-12-01') RETURNING id`, pipeline.Round1QuickFixYAML)
	scanInt(t, pool, `INSERT INTO pipelines (name, yaml, version, updated_at) VALUES ('Plan first', $1, 1, '2026-12-01') RETURNING id`, pipeline.Round1PlanFirstYAML)
	s.pCustom = scanInt(t, pool, `INSERT INTO pipelines (name, yaml, version, updated_at) VALUES ('Ours', $1, 7, '2026-12-10') RETURNING id`, customV3YAML)

	s.proj = scanInt(t, pool, `INSERT INTO projects (name, color, instructions, setup_script, setup_secrets, test_command, all_workers, default_pipeline_id, max_tasks, time_limit_s, on_node_lost)
		VALUES ('payments', '#4C66F0', 'Use tabs.

Local check command: make test. Run it before you finish.', 'make deps', '{NPM_TOKEN}', 'make test', true, $1, 3, 7200, 'ask') RETURNING id`, s.pDefault)
	scanInt(t, pool, `INSERT INTO projects (name, instructions) VALUES ('empty', '') RETURNING id`)
	s.repo = scanInt(t, pool, `INSERT INTO repositories (project_id, name, url, provider, token_enc) VALUES ($1,'payments','https://github.com/acme/payments','github','\x0102') RETURNING id`, s.proj)
	exec(t, pool, `INSERT INTO secrets (project_id, name, value_enc) VALUES ($1,'NPM_TOKEN','\x0a0b')`, s.proj)
	exec(t, pool, `INSERT INTO project_skills (project_id, name, description, body) VALUES ($1,'style-guide','How we write code','# Style
Use tabs.')`, s.proj)
	exec(t, pool, `INSERT INTO project_skills (project_id, name, description, body) VALUES ($1,'api','The API','# API')`, s.proj)

	s.worker = scanInt(t, pool, `INSERT INTO workers (name, key_hash, last_seen_at, slots, info) VALUES ('office', '\x77', now(), 2,
		'{"os":"linux","arch":"arm64","node_version":"0.2.0","cores":8,"ram_total_mb":16000,"slots":2,"capabilities":["docker"],"revision":2,
		  "profiles":[{"name":"claude","harness":"claude","model":"","version":"2.1.355","auth":"api_key","status":"ready","available_in_s":null,"max_concurrent":2}],
		  "hello_at":"2026-12-22T10:00:00Z","available_at":{}}') RETURNING id`)

	task := func(title, status, human string, stepStatuses ...string) int64 {
		var hr any
		if human != "" {
			hr = human
		}
		id := scanInt(t, pool, `INSERT INTO tasks (project_id, repository_id, title, description, done_when, base_branch, time_limit_s, pipeline_name, pipeline, status, human_reason, updated_at, created_at)
			VALUES ($1,$2,$3,$4,'Tests pass','main',7200,'Default',$5::jsonb,$6,$7,'2026-12-20','2026-12-19') RETURNING id`, s.proj, s.repo, title, "Description of "+title, v3PipelineJSON, status, hr)
		for i, st := range []struct{ key, typ, name string }{{"code", "agent", "Code"}, {"review", "reviewer", "Review"}, {"approve", "approval", "Approve"}, {"pr", "pull_request", "Pull request"}} {
			status := "pending"
			if i < len(stepStatuses) {
				status = stepStatuses[i]
			}
			exec(t, pool, `INSERT INTO steps (task_id, position, key, type, name, slots, status, attempt, queued_at) VALUES ($1,$2,$3,$4,$5,1,$6,$7, CASE WHEN $6='queued' THEN now() END)`,
				id, i, st.key, st.typ, st.name, status, map[bool]int{true: 1, false: 0}[status != "pending"])
		}
		exec(t, pool, `INSERT INTO task_events (task_id, at, status, step_key, text) VALUES ($1,'2026-12-19','queued','','Task created')`, id)
		exec(t, pool, `INSERT INTO task_notes (task_id, kind, step_key, body) VALUES ($1,'send_back','code','Please also handle the empty case.')`, id)
		return id
	}
	run := func(taskID int64, key, status string) {
		exec(t, pool, `INSERT INTO step_runs (step_id, attempt, worker_id, status, started_at, finished_at, duration_s, message, report, report_source, model)
			SELECT id, 1, $3::bigint, $4::text, '2026-12-19 10:00'::timestamptz, CASE WHEN $4::text='running' THEN NULL ELSE '2026-12-19 10:05'::timestamptz END, 300, 'kept', '# Added limits
## Summary
Done.', 'file', 'claude-opus-4-7' FROM steps WHERE task_id=$1 AND key=$2`, taskID, key, s.worker, status)
	}
	s.queued = task("Queued task", "queued", "", "queued")
	s.running = task("Running task", "running", "", "running")
	exec(t, pool, `UPDATE steps SET worker_id=$2, lease_expires_at=now() + interval '1 hour', phase='agent' WHERE task_id=$1 AND key='code'`, s.running, s.worker)
	run(s.running, "code", "running")
	s.waiting = task("Waiting for an answer", "needs_human", "question", "queued")
	exec(t, pool, `UPDATE tasks SET current_step_id=(SELECT id FROM steps WHERE task_id=$1 AND key='code') WHERE id=$1`, s.waiting)
	run(s.waiting, "code", "question")
	exec(t, pool, `UPDATE step_runs SET question='## How long?
Options:
- 1 hour (recommended)
- 24 hours' WHERE step_id=(SELECT id FROM steps WHERE task_id=$1 AND key='code')`, s.waiting)
	s.approval = task("Waiting for approval", "needs_human", "approval", "passed", "passed", "queued")
	run(s.approval, "code", "passed")
	s.completed = task("Completed task", "completed", "", "passed", "passed", "passed", "passed")
	run(s.completed, "code", "passed")
	s.failed = task("Failed task", "failed", "", "error")
	exec(t, pool, `UPDATE tasks SET failure_code='no_changes', failure_message='The agent finished without changing any files.' WHERE id=$1`, s.failed)
	s.canceled = task("Canceled task", "canceled", "", "pending")
	return s
}

// fingerprint hashes every row of a table, leaving out the columns round 2 adds.
func fingerprint(t *testing.T, pool *pgxpool.Pool, table, order string, minus ...string) string {
	t.Helper()
	if minus == nil {
		minus = []string{}
	}
	return scanStr(t, pool, fmt.Sprintf(`SELECT coalesce(md5(string_agg((to_jsonb(t) - $1::text[])::text, '|' ORDER BY %s)), 'empty') FROM %s t`, order, table), minus)
}

var v3Tables = []struct {
	table, order string
	minus        []string
}{
	{"projects", "id", []string{"suggest_facts", "facts_instructions"}},
	{"tasks", "id", []string{"suggest_facts", "action"}},
	{"project_skills", "id", []string{"offer", "source_path", "source_task_id"}},
	{"pipelines", "id", []string{"yaml", "version", "updated_at"}}, // the built-in texts, checked below
	{"repositories", "id", nil}, {"secrets", "id", nil}, {"workers", "id", nil},
	{"steps", "id", nil}, {"step_runs", "id", nil}, {"task_notes", "id", nil}, {"task_events", "id", nil},
}

func TestMigration0004UpgradesRealisticVersion3Data(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.MigrateTo(ctx, pool, 3); err != nil {
		t.Fatal(err)
	}
	s := seedV3(t, pool)
	before := map[string]string{}
	count := map[string]int64{}
	for _, tb := range v3Tables {
		before[tb.table] = fingerprint(t, pool, tb.table, tb.order, tb.minus...)
		count[tb.table] = scanInt(t, pool, `SELECT count(*) FROM `+tb.table)
	}
	if count["tasks"] != 7 || count["steps"] != 28 {
		t.Fatalf("seed: %v", count)
	}
	if err := db.MigrateTo(ctx, pool, 4); err != nil {
		t.Fatalf("migrate 3 -> 4: %v", err)
	}

	// nothing that existed changed
	for _, tb := range v3Tables {
		if got := fingerprint(t, pool, tb.table, tb.order, tb.minus...); got != before[tb.table] {
			t.Errorf("table %s changed by the migration", tb.table)
		}
		if got := scanInt(t, pool, `SELECT count(*) FROM `+tb.table); got != count[tb.table] {
			t.Errorf("table %s: %d rows, was %d", tb.table, got, count[tb.table])
		}
	}
	// defaults of 4.2
	if n := scanInt(t, pool, `SELECT count(*) FROM tasks WHERE suggest_facts = false AND action = ''`); n != 7 {
		t.Errorf("existing tasks do not ask for facts and are not functions: %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM projects WHERE suggest_facts = true AND facts_instructions = ''`); n != 2 {
		t.Errorf("projects: %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM project_skills WHERE offer = false AND source_path = '' AND source_task_id IS NULL`); n != 2 {
		t.Errorf("skills must behave as before: %d", n)
	}
	for _, tbl := range []string{"project_facts", "task_summaries", "project_files", "agents", "proposals"} {
		if n := scanInt(t, pool, `SELECT count(*) FROM `+tbl); n != 0 {
			t.Errorf("%s must start empty (the migration seeds nothing): %d", tbl, n)
		}
	}
	// untouched built-in pipelines get the current text with the same steps; nothing else about them changes
	round1 := map[string]string{"Default": pipeline.Round1DefaultYAML, "Quick fix": pipeline.Round1QuickFixYAML, "Plan first": pipeline.Round1PlanFirstYAML}
	for _, sd := range []pipeline.Seed{{Name: "Default", YAML: pipeline.Round2DefaultYAML}, {Name: "Quick fix", YAML: pipeline.Round2QuickFixYAML}, {Name: "Plan first", YAML: pipeline.Round2PlanFirstYAML}} {
		if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE name=$1`, sd.Name); got != sd.YAML {
			t.Errorf("%s:\n%s", sd.Name, got)
		}
		if a, b := mustSpec(t, round1[sd.Name]), mustSpec(t, sd.YAML); !reflect.DeepEqual(a, b) {
			t.Errorf("%s: the steps changed\n%+v\n%+v", sd.Name, a, b)
		}
	}
	if n := scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, s.pDefault); n != 5 {
		t.Errorf("an open editor must notice the new text: version %d", n)
	}
	// the custom pipeline text is untouched, and still parses
	if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE id=$1`, s.pCustom); got != customV3YAML {
		t.Errorf("custom pipeline changed:\n%s", got)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines WHERE id=$1 AND version=7 AND updated_at='2026-12-10'`, s.pCustom); n != 1 {
		t.Error("version or date of the custom pipeline changed")
	}
	if _, errs := pipeline.Parse(customV3YAML); len(errs) != 0 {
		t.Errorf("a v3 custom pipeline must parse with the round 2 parser: %v", errs)
	}
	// a second run is a no-op
	if err := db.MigrateTo(ctx, pool, 4); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	// the rest is read through the current code, so it needs the current schema
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 4 -> newest: %v", err)
	}

	// constraints and search work
	ok := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Errorf("should succeed: %s: %v", sql, err)
		}
	}
	bad := func(why, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err == nil {
			t.Errorf("should fail: %s", why)
		}
	}
	ok(`INSERT INTO project_facts (project_id, body, task_id) VALUES ($1, 'Migrations run with make migrate.', $2)`, s.proj, s.completed)
	bad("empty fact", `INSERT INTO project_facts (project_id, body) VALUES ($1, '')`, s.proj)
	bad("fact over 1000", `INSERT INTO project_facts (project_id, body) VALUES ($1, $2)`, s.proj, strings.Repeat("x", 1001))
	// the configuration the product uses, 'russian', stems English words too
	if n := scanInt(t, pool, `SELECT count(*) FROM (SELECT to_tsvector('russian', 'Add a migration for the database and run the test in containers') v) x
		WHERE v @@ to_tsquery('russian', 'migrations & container')`); n != 1 {
		t.Errorf("russian text search configuration: %d", n)
	}
	ok(`INSERT INTO task_summaries (task_id, project_id, title, body, in_prompts) VALUES ($1,$2,'Added limits','Done.',true)`, s.completed, s.proj)
	bad("summary of a task twice", `INSERT INTO task_summaries (task_id, project_id, title, body, in_prompts) VALUES ($1,$2,'x','y',true)`, s.completed, s.proj)
	ok(`INSERT INTO project_files (project_id, path, body) VALUES ($1,'AGENTS.md','x')`, s.proj)
	bad("file path unique per project", `INSERT INTO project_files (project_id, path, body) VALUES ($1,'AGENTS.md','y')`, s.proj)
	ok(`INSERT INTO agents (project_id, name, title, instructions) VALUES (NULL, 'db-expert', 'DB', 'x')`)
	bad("farm agent name unique (NULLS NOT DISTINCT)", `INSERT INTO agents (project_id, name, title, instructions) VALUES (NULL, 'db-expert', 'DB', 'y')`)
	ok(`INSERT INTO agents (project_id, name, title, instructions) VALUES ($1, 'db-expert', 'DB', 'x')`, s.proj)
	ok(`INSERT INTO proposals (project_id, task_id, kind, body) VALUES ($1,$2,'fact','x')`, s.proj, s.completed)
	bad("unknown proposal kind", `INSERT INTO proposals (project_id, task_id, kind, body) VALUES ($1,$2,'robot','x')`, s.proj, s.completed)
	bad("unknown proposal status", `UPDATE proposals SET status='maybe'`)
	// deleting a task keeps its fact and suggestion's project, drops the suggestion
	ok(`DELETE FROM tasks WHERE id=$1`, s.canceled)

	// the engine of round 2 runs on the migrated data
	clock := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	fs, err := files.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	f := flow.New(st, fs, events.NewHub(), flow.Settings{Lease: time.Minute, Undo: 10 * time.Second, SlotCPUs: 2, SlotMemoryMB: 4096,
		CommitName: "Agent Farm", CommitEmail: "agent-farm@localhost"}, now)
	d := dispatch.New(f)
	// the worker is a revision 2 one (what the user's workers are today)
	if _, err := f.Heartbeat(ctx, s.worker, protocol.HeartbeatRequest{State: "ready", Problems: []protocol.Problem{}}); err != nil {
		t.Fatal(err)
	}
	wk, _ := st.Q().WorkerByID(ctx, s.worker)
	if info := store.ParseInfo(wk.Info); info.Revision != 2 {
		t.Fatalf("worker revision %d", info.Revision)
	}
	// the running task: the worker's step is still held and passes
	rr, err := st.Q().RunByStepAttempt(ctx, stepID(t, pool, s.running, "code"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Heartbeat(ctx, s.worker, protocol.HeartbeatRequest{State: "ready", Problems: []protocol.Problem{},
		Steps: []protocol.RunningStep{{StepID: stepID(t, pool, s.running, "code"), Attempt: 1, Phase: "agent", Slots: 1}}}); err != nil {
		t.Fatal(err)
	}
	patch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n x\n+y\n"
	rel := files.DiffPath(s.running, stepID(t, pool, s.running, "code"), 1)
	sum, _, err := fs.Write(rel, strings.NewReader(patch), protocol.MaxPatchBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Q().SetRunPatch(ctx, rr.ID, rel, sum); err != nil {
		t.Fatal(err)
	}
	if err := f.Result(ctx, s.worker, stepID(t, pool, s.running, "code"), 1, protocol.ResultRequest{Outcome: "passed", DurationS: 5,
		Patch: &protocol.PatchInfo{SHA256: sum, Additions: 1}}); err != nil {
		t.Fatalf("result for a step that was running before the upgrade: %v", err)
	}
	if got := scanStr(t, pool, `SELECT status FROM steps WHERE task_id=$1 AND key='review'`, s.running); got != "queued" {
		t.Errorf("the running task goes on to review: %s", got)
	}
	// a claim: the oldest queued step is the queued task's code step; the task keeps its own pipeline copy
	resp, err := d.Claim(ctx, s.worker)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Assignment == nil || resp.Assignment.TaskID != s.queued || resp.Assignment.Step.Key != "code" {
		t.Fatalf("claim: %+v idle=%v", resp.Assignment, resp.IdleReason)
	}
	if resp.Assignment.Model != "opus" || resp.Assignment.Effort != "high" || len(resp.Assignment.Skills) != 1 {
		t.Errorf("the step's own settings from its stored copy: %+v", resp.Assignment)
	}
	// the task waiting for an answer is answered and its step is queued again
	if err := f.Answer(ctx, s.waiting, "1 hour"); err != nil {
		t.Fatalf("answer: %v", err)
	}
	if got := scanStr(t, pool, `SELECT status FROM tasks WHERE id=$1`, s.waiting); got != "queued" {
		t.Errorf("answered task: %s", got)
	}
	// the one waiting for approval is still waiting
	if got := scanStr(t, pool, `SELECT status FROM tasks WHERE id=$1`, s.approval); got != "needs_human" {
		t.Errorf("approval task: %s", got)
	}
	// a task created now has the round 2 fields filled
	task, err := f.CreateTask(ctx, flow.NewTaskInput{ProjectID: s.proj, RepositoryID: s.repo, Description: "New work", Spec: mustSpec(t, pipeline.Round1DefaultYAML)})
	if err != nil {
		t.Fatal(err)
	}
	if !task.SuggestFacts || task.Action != "" {
		t.Errorf("a new task follows the project default (true): %+v", task)
	}
}

func stepID(t *testing.T, pool *pgxpool.Pool, taskID int64, key string) int64 {
	t.Helper()
	return scanInt(t, pool, `SELECT id FROM steps WHERE task_id=$1 AND key=$2`, taskID, key)
}

func mustSpec(t *testing.T, y string) pipeline.Spec {
	t.Helper()
	s, errs := pipeline.Parse(y)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	return *s
}

func TestMigration0004DownAndUpAgain(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.MigrateTo(ctx, pool, 3); err != nil {
		t.Fatal(err)
	}
	s := seedV3(t, pool)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	// data of the new tables, then back and up again
	exec(t, pool, `INSERT INTO project_facts (project_id, body) VALUES ($1,'x')`, s.proj)
	exec(t, pool, `INSERT INTO proposals (project_id, task_id, kind, body) VALUES ($1,$2,'fact','x')`, s.proj, s.completed)
	if err := db.Down(ctx, pool); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM project_facts`); n != 0 {
		t.Errorf("facts after down and up: %d", n)
	}
}

// 0004 must not rewrite existing tables: no table gets a volatile default and
// the new columns have constants, so Postgres adds them without a rewrite.
func TestMigration0004ChangesNoConstraintOfExistingTables(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.MigrateTo(ctx, pool, 3); err != nil {
		t.Fatal(err)
	}
	list := func() string {
		return scanStr(t, pool, `SELECT coalesce(string_agg(conrelid::regclass::text || ':' || conname || ':' || pg_get_constraintdef(oid), '|' ORDER BY conrelid::regclass::text, conname), '')
			FROM pg_constraint WHERE connamespace = 'public'::regnamespace AND conrelid::regclass::text IN
			('projects','tasks','steps','step_runs','project_skills','pipelines','repositories','workers','task_notes','task_events','artifacts','secrets')`)
	}
	before := list()
	if err := db.MigrateTo(ctx, pool, 4); err != nil {
		t.Fatal(err)
	}
	after := list()
	// only the foreign key of project_skills.source_task_id is new
	if strings.Count(after, "|") != strings.Count(before, "|")+1 || !strings.Contains(after, "source_task_id") {
		t.Errorf("constraints of existing tables changed:\nbefore: %s\nafter:  %s", before, after)
	}
	for _, c := range strings.Split(before, "|") {
		if !strings.Contains(after, c) {
			t.Errorf("constraint lost: %s", c)
		}
	}
}
