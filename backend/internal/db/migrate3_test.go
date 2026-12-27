package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/pipeline"
)

const customWithTestStep = `name: Custom
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, slots: 2, on_fail: {goto: code, max: 3}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

// a different check step with slots 2, and the test step with a comment: not the exact line
const customOther = `name: Other
steps:
  - {id: code, type: agent, profile: claude}
  - {id: build, type: check, slots: 2, run: make build, on_fail: {goto: code, max: 3}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

const customCommented = `name: Commented
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, slots: 2, on_fail: {goto: code, max: 3}} # keep
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

// oldPipelineJSON is a task's pipeline copy as stored before round 1: no
// model, effort, skills or subagents.
const oldPipelineJSON = `{"name":"Default","on_node_lost":"ask","steps":[
 {"id":"code","type":"agent","name":"Code","profile":"claude","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null},
 {"id":"test","type":"check","name":"Tests","profile":"","prompt":"","run":"","slots":2,"needs":[],"secrets":[],"on_fail":{"goto":"code","max":3}},
 {"id":"approve","type":"approval","name":"Approve","profile":"","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null},
 {"id":"pr","type":"pull_request","name":"Pull request","profile":"","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null}]}`

// seedV2 fills a version 2 database with the rows the spec's data rules touch.
type seeded struct {
	pDefault, pQuick, pCustom, pOther, pCommented int64
	projTest, projNoTest, projEmptyInstr          int64
	running, failed, completed, canceled          int64
}

func scanInt(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int64 {
	t.Helper()
	var v int64
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func scanStr(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var v string
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func seedV2(t *testing.T, pool *pgxpool.Pool) seeded {
	var s seeded
	pl := func(name, yaml string) int64 {
		return scanInt(t, pool, `INSERT INTO pipelines (name, yaml, version, updated_at) VALUES ($1,$2,3,'2026-01-01') RETURNING id`, name, yaml)
	}
	s.pDefault = pl("Default", pipeline.OldDefaultYAML)
	s.pQuick = pl("Quick fix", pipeline.OldQuickFixYAML)
	s.pCustom = pl("Custom", customWithTestStep)
	s.pOther = pl("Other", customOther)
	s.pCommented = pl("Commented", customCommented)

	pr := func(name, instr, setup, test string) int64 {
		return scanInt(t, pool, `INSERT INTO projects (name, instructions, setup_command, test_command, default_pipeline_id)
			VALUES ($1,$2,$3,$4,$5) RETURNING id`, name, instr, setup, test, s.pDefault)
	}
	s.projTest = pr("with-test", "Be careful.", "make deps", "make test")
	s.projNoTest = pr("no-test", "Keep it short.", "npm ci", "")
	s.projEmptyInstr = pr("empty-instr", "", "", "go test ./...")

	repo := func(project int64, name string) int64 {
		return scanInt(t, pool, `INSERT INTO repositories (project_id, name, url, provider, token_enc) VALUES ($1,$2,$3,'github','\x0102') RETURNING id`,
			project, name, "https://github.com/acme/"+name)
	}
	r1, r2 := repo(s.projTest, "a"), repo(s.projNoTest, "b")
	exec(t, pool, `INSERT INTO workers (name, info) VALUES ('w1', '{"slots":4}')`)

	task := func(status string, repoID, projectID int64) int64 {
		id := scanInt(t, pool, `INSERT INTO tasks (project_id, repository_id, title, description, base_branch, time_limit_s, pipeline_name, pipeline, status, updated_at)
			VALUES ($1,$2,'t','d','main',7200,'Default',$3::jsonb,$4,'2026-01-02') RETURNING id`, projectID, repoID, oldPipelineJSON, status)
		for i, st := range []struct {
			key, typ string
			slots    int
		}{{"code", "agent", 1}, {"test", "check", 2}, {"approve", "approval", 1}, {"pr", "pull_request", 1}} {
			exec(t, pool, `INSERT INTO steps (task_id, position, key, type, name, slots, status) VALUES ($1,$2,$3,$4,$3,$5,'passed')`,
				id, i, st.key, st.typ, st.slots)
		}
		exec(t, pool, `INSERT INTO step_runs (step_id, attempt, status, message) SELECT id, 1, 'passed', 'kept' FROM steps WHERE task_id=$1 AND key='code'`, id)
		exec(t, pool, `INSERT INTO task_notes (task_id, kind, body) VALUES ($1,'send_back','note')`, id)
		return id
	}
	s.running = task("running", r1, s.projTest)
	s.failed = task("failed", r1, s.projTest)
	s.completed = task("completed", r2, s.projNoTest)
	s.canceled = task("canceled", r2, s.projNoTest)
	return s
}

func TestMigration0003UpgradesExistingData(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.MigrateTo(ctx, pool, 2); err != nil {
		t.Fatal(err)
	}
	s := seedV2(t, pool)
	if err := db.MigrateTo(ctx, pool, 3); err != nil {
		t.Fatalf("migrate 2 -> 3: %v", err)
	}

	// 4.1 untouched seed pipelines get the new text and a version bump
	for _, c := range []struct {
		id   int64
		want string
	}{{s.pDefault, pipeline.Round1DefaultYAML}, {s.pQuick, pipeline.Round1QuickFixYAML}} {
		if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE id=$1`, c.id); got != c.want {
			t.Errorf("pipeline %d yaml:\n%s", c.id, got)
		}
		if v := scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, c.id); v != 4 {
			t.Errorf("pipeline %d version %d, want 4", c.id, v)
		}
		if scanInt(t, pool, `SELECT count(*) FROM pipelines WHERE id=$1 AND updated_at > now() - interval '1 hour'`, c.id) != 1 {
			t.Errorf("pipeline %d updated_at not refreshed", c.id)
		}
	}
	// 4.2 a customised pipeline loses only `slots: 2, ` on the exact test line
	want := strings.Replace(customWithTestStep, "slots: 2, ", "", 1)
	if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE id=$1`, s.pCustom); got != want {
		t.Errorf("custom yaml:\n%s", got)
	}
	if v := scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, s.pCustom); v != 4 {
		t.Errorf("custom version %d", v)
	}
	if got := scanStr(t, pool, `SELECT updated_at::text FROM pipelines WHERE id=$1`, s.pCustom); !strings.HasPrefix(got, "2026-01-01") {
		t.Errorf("custom updated_at changed: %s", got)
	}
	// not the exact line: untouched, version too
	for id, yaml := range map[int64]string{s.pOther: customOther, s.pCommented: customCommented} {
		if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE id=$1`, id); got != yaml {
			t.Errorf("pipeline %d must not change:\n%s", id, got)
		}
		if v := scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, id); v != 3 {
			t.Errorf("pipeline %d version %d, want 3", id, v)
		}
	}
	// 4.3 Plan first inserted once
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines WHERE name='Plan first' AND yaml=$1`, pipeline.Round1PlanFirstYAML); n != 1 {
		t.Errorf("Plan first rows: %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines`); n != 6 {
		t.Errorf("pipelines: %d", n)
	}
	for _, y := range []string{pipeline.Round1DefaultYAML, pipeline.Round1QuickFixYAML, pipeline.Round1PlanFirstYAML} {
		if _, errs := pipeline.Parse(y); len(errs) != 0 {
			t.Errorf("migrated seed does not parse: %v", errs)
		}
	}

	// the rest is read through the current code, so it needs the current schema
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 3 -> newest: %v", err)
	}

	// 4.4 open tasks: step slots and the pipeline copy; finished tasks untouched
	for _, c := range []struct {
		id    int64
		slots int64
	}{{s.running, 1}, {s.failed, 1}, {s.completed, 2}, {s.canceled, 2}} {
		if got := scanInt(t, pool, `SELECT slots FROM steps WHERE task_id=$1 AND key='test'`, c.id); got != c.slots {
			t.Errorf("task %d test step slots %d, want %d", c.id, got, c.slots)
		}
		if got := scanInt(t, pool, `SELECT (jsonb_path_query_first(pipeline, '$.steps[*] ? (@.id == "test")')->>'slots')::bigint FROM tasks WHERE id=$1`, c.id); got != c.slots {
			t.Errorf("task %d pipeline copy slots %d, want %d", c.id, got, c.slots)
		}
		// everything else in the copy is unchanged
		if got := scanInt(t, pool, `SELECT jsonb_array_length(pipeline->'steps') FROM tasks WHERE id=$1`, c.id); got != 4 {
			t.Errorf("task %d pipeline copy has %d steps", c.id, got)
		}
		if got := scanStr(t, pool, `SELECT (pipeline->'steps'->0->>'id') || (pipeline->'steps'->3->>'id') || (pipeline->'steps'->1->'on_fail'->>'max') FROM tasks WHERE id=$1`, c.id); got != "codepr3" {
			t.Errorf("task %d pipeline copy order or content changed: %s", c.id, got)
		}
		if got := scanInt(t, pool, `SELECT slots FROM steps WHERE task_id=$1 AND key='code'`, c.id); got != 1 {
			t.Errorf("other steps changed")
		}
		if got := scanStr(t, pool, `SELECT updated_at::text FROM tasks WHERE id=$1`, c.id); !strings.HasPrefix(got, "2026-01-02") {
			t.Errorf("task %d updated_at changed: %s", c.id, got)
		}
	}

	// 4.5 test command goes into the instructions, the column stays
	instr := func(id int64) string { return scanStr(t, pool, `SELECT instructions FROM projects WHERE id=$1`, id) }
	if got := instr(s.projTest); got != "Be careful.\n\nLocal check command: make test. Run it before you finish." {
		t.Errorf("instructions: %q", got)
	}
	if got := instr(s.projNoTest); got != "Keep it short." {
		t.Errorf("no test command: instructions must not change: %q", got)
	}
	if got := instr(s.projEmptyInstr); got != "Local check command: go test ./.... Run it before you finish." {
		t.Errorf("empty instructions: %q", got)
	}
	if got := scanStr(t, pool, `SELECT test_command FROM projects WHERE id=$1`, s.projTest); got != "make test" {
		t.Errorf("test_command must stay: %q", got)
	}

	// columns: rename and defaults
	if got := scanStr(t, pool, `SELECT setup_script FROM projects WHERE id=$1`, s.projTest); got != "make deps" {
		t.Errorf("setup_script: %q", got)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='projects' AND column_name='setup_command'`); n != 0 {
		t.Error("setup_command still exists")
	}
	if n := scanInt(t, pool, `SELECT cardinality(setup_secrets) FROM projects WHERE id=$1`, s.projTest); n != 0 {
		t.Errorf("setup_secrets default: %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM workers WHERE slots IS NULL AND name='w1'`); n != 1 {
		t.Error("workers.slots must start null")
	}
	if got := scanStr(t, pool, `SELECT info::text FROM workers WHERE name='w1'`); got != `{"slots": 4}` {
		t.Errorf("worker info changed: %s", got)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM step_runs WHERE report IS NULL AND report_source IS NULL AND model IS NULL AND message='kept'`); n != 4 {
		t.Errorf("step_runs: %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM repositories WHERE git_account_id IS NULL AND token_enc = '\x0102'`); n != 2 {
		t.Errorf("repositories: %d", n)
	}
	// nothing else changed
	if n := scanInt(t, pool, `SELECT count(*) FROM tasks`); n != 4 {
		t.Errorf("tasks %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM steps`); n != 16 {
		t.Errorf("steps %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM task_notes WHERE kind='send_back' AND body='note'`); n != 4 {
		t.Errorf("notes %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM projects WHERE default_pipeline_id=$1`, s.pDefault); n != 3 {
		t.Errorf("default pipeline links %d", n)
	}

	// new constraints
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate again must be a no-op: %v", err)
	}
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
	ok(`INSERT INTO steps (task_id, position, key, type, name, status) VALUES ($1, 9, 'plan', 'plan', 'Plan', 'skipped')`, s.running)
	bad("unknown step type", `INSERT INTO steps (task_id, position, key, type, name) VALUES ($1, 10, 'x', 'visual_test', 'X')`, s.running)
	bad("unknown step status", `UPDATE steps SET status='bogus' WHERE key='plan'`)
	ok(`INSERT INTO task_notes (task_id, kind, body) VALUES ($1,'retry','m')`, s.running)
	bad("unknown note kind", `INSERT INTO task_notes (task_id, kind, body) VALUES ($1,'zzz','m')`, s.running)
	ok(`INSERT INTO repositories (project_id, name, url, provider) VALUES ($1,'gl','https://gitlab.com/a/b','gitlab')`, s.projTest)
	bad("svn provider", `INSERT INTO repositories (project_id, name, url, provider) VALUES ($1,'sv','https://x/y','svn')`, s.projTest)
	bad("slots 0", `UPDATE workers SET slots=0`)
	bad("slots 65", `UPDATE workers SET slots=65`)
	ok(`UPDATE workers SET slots=64`)
	bad("bad report source", `UPDATE step_runs SET report_source='x'`)
	ok(`UPDATE step_runs SET report_source='file', report='# R', model='opus'`)
	bad("git provider", `INSERT INTO git_accounts (provider, base_url, name, username, token_enc) VALUES ('bitbucket','https://x','n','u','\x01')`)
	ok(`INSERT INTO git_accounts (provider, base_url, name, username, token_enc) VALUES ('gitlab','https://gitlab.example.com','gl','u','\x01')`)
	bad("account name unique", `INSERT INTO git_accounts (provider, base_url, name, username, token_enc) VALUES ('github','https://github.com','gl','u','\x01')`)
	ok(`UPDATE repositories SET git_account_id=(SELECT id FROM git_accounts LIMIT 1) WHERE name='gl'`)
	ok(`INSERT INTO project_skills (project_id, name, body) VALUES ($1,'style','# Style')`, s.projTest)
	bad("skill name unique per project", `INSERT INTO project_skills (project_id, name, body) VALUES ($1,'style','x')`, s.projTest)
	ok(`INSERT INTO artifacts (task_id, step_id, attempt, name, content_type, size, sha256, path)
	    SELECT $1, id, 1, 'a.png', 'image/png', 3, 'ab', 'p' FROM steps WHERE task_id=$1 AND key='code'`, s.running)
	bad("artifact unique", `INSERT INTO artifacts (task_id, step_id, attempt, name, content_type, size, sha256, path)
	    SELECT $1, id, 1, 'a.png', 'image/png', 3, 'ab', 'p' FROM steps WHERE task_id=$1 AND key='code'`, s.running)
}

func TestMigration0003EmptyPipelinesGetNoPlanFirst(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines`); n != 0 {
		t.Errorf("a fresh database must start with no pipelines (the server seeds them): %d", n)
	}
}

func TestMigration0003KeepsExistingPlanFirst(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.MigrateTo(ctx, pool, 2); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO pipelines (name, yaml) VALUES ('Plan first', 'name: Plan first')`)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE name='Plan first'`); got != "name: Plan first" {
		t.Errorf("an existing pipeline with that name must be kept: %q", got)
	}
}

func TestMigration0003DownWithData(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.MigrateTo(ctx, pool, 2); err != nil {
		t.Fatal(err)
	}
	seedV2(t, pool)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := db.Down(ctx, pool); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
