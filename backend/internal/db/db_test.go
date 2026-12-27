package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

var wantTables = []string{
	"users", "sessions", "projects", "project_workers", "repositories", "secrets", "secret_log",
	"pipelines", "worker_tokens", "workers", "tasks", "steps", "step_runs", "task_notes", "task_events",
	"git_accounts", "project_skills", "artifacts",
	"project_facts", "task_summaries", "project_files", "agents", "proposals",
	"project_agents_off", "shared_texts",
}

func TestMigrateAppliesAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	for i := 0; i < 2; i++ { // the second run must be a no-op
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatalf("migrate run %d: %v", i+1, err)
		}
	}
	for _, tbl := range wantTables {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass('public.'||$1) IS NOT NULL`, tbl).Scan(&ok); err != nil || !ok {
			t.Errorf("table %s missing (err %v)", tbl, err)
		}
	}
}

func TestSchemaConstraints(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.New(t)
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustFail := func(why, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err == nil {
			t.Errorf("expected failure: %s", why)
		}
	}
	mustExec(`INSERT INTO users (email, name, password_hash) VALUES ('a@x.io','A','h')`)
	mustFail("email must be lowercase", `INSERT INTO users (email, name, password_hash) VALUES ('B@x.io','B','h')`)
	mustExec(`INSERT INTO projects (name) VALUES ('p')`)
	mustExec(`INSERT INTO repositories (project_id, name, url, provider) VALUES (1,'r','https://h/r','git')`)
	mustFail("repository url unique per project", `INSERT INTO repositories (project_id, name, url, provider) VALUES (1,'r2','https://h/r','git')`)
	mustFail("bad provider", `INSERT INTO repositories (project_id, name, url, provider) VALUES (1,'r3','https://h/z','svn')`)
	mustExec(`INSERT INTO tasks (project_id, repository_id, title, description, base_branch, time_limit_s, pipeline_name, pipeline)
	          VALUES (1,1,'t','d','main',7200,'Default','{}')`)
	mustFail("bad task status", `UPDATE tasks SET status='bogus'`)
	mustExec(`INSERT INTO steps (task_id, position, key, type, name, slots) VALUES (1,0,'code','agent','Code',-1)`)
	mustFail("slots 0 invalid", `INSERT INTO steps (task_id, position, key, type, name, slots) VALUES (1,1,'t','check','T',0)`)
	mustFail("step key unique per task", `INSERT INTO steps (task_id, position, key, type, name) VALUES (1,2,'code','agent','Code')`)
	mustExec(`INSERT INTO step_runs (step_id, attempt) VALUES (1,1)`)
	mustFail("attempt unique per step", `INSERT INTO step_runs (step_id, attempt) VALUES (1,1)`)
}

func TestDownThenUp(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.New(t)
	if err := db.Down(ctx, pool); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
