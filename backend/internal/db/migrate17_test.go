package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0017 widens the kinds of task notes with 'restart' (the message of a task that was
// started again): old notes stay, the new kind is accepted, an unknown one is not, and
// down deletes the restart notes and puts the old rule back.
func TestMigration0017AddsRestartNotes(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	if err := db.MigrateTo(ctx, pool, 16); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO task_notes (task_id, kind, step_key, body) VALUES ($1,'retry','code','boom')`, s.completed)
	if _, err := pool.Exec(ctx, `INSERT INTO task_notes (task_id, kind, step_key, body) VALUES ($1,'restart','plan','')`, s.completed); err == nil {
		t.Fatal("before 0017 a restart note must be refused")
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 16 -> 17: %v", err)
	}
	exec(t, pool, `INSERT INTO task_notes (task_id, kind, step_key, body) VALUES ($1,'restart','plan','')`, s.completed)
	exec(t, pool, `INSERT INTO task_notes (task_id, kind, step_key, body) VALUES ($1,'restart','plan','also X')`, s.completed)
	if _, err := pool.Exec(ctx, `INSERT INTO task_notes (task_id, kind, step_key, body) VALUES ($1,'other','plan','x')`, s.completed); err == nil {
		t.Error("an unknown kind must be refused")
	}
	if err := db.DownTo(ctx, pool, 16); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM task_notes WHERE kind='restart'`); n != 0 {
		t.Errorf("restart notes left after down: %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM task_notes WHERE kind='retry'`); n != 1 {
		t.Errorf("the older notes must stay: %d", n)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO task_notes (task_id, kind, step_key, body) VALUES ($1,'restart','plan','')`, s.completed); err == nil {
		t.Error("after down a restart note must be refused again")
	}
}
