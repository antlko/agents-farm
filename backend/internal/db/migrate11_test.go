package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0011: the usual time limit of a project is 8 hours and the highest 72. A project
// that still has the old 2 hours moves to 8; one that chose another value keeps it,
// except a value above 72 hours, which is lowered; a task keeps its own limit.
func TestMigration0011MovesTheTimeLimit(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	seedV4(t, pool)
	if err := db.MigrateTo(ctx, pool, 10); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO projects (name, time_limit_s) VALUES ('old', 7200), ('four', 14400), ('week', 604800), ('edge', 259200)`)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 10 -> 11: %v", err)
	}
	for name, want := range map[string]int64{"old": 28800, "four": 14400, "week": 259200, "edge": 259200} {
		if got := scanInt(t, pool, `SELECT time_limit_s FROM projects WHERE name=$1`, name); got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}
	// a project made without a limit gets 8 hours; the tasks seeded before keep theirs
	exec(t, pool, `INSERT INTO projects (name) VALUES ('new')`)
	if got := scanInt(t, pool, `SELECT time_limit_s FROM projects WHERE name='new'`); got != 28800 {
		t.Errorf("new project: %d", got)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM tasks WHERE time_limit_s = 7200`); n == 0 {
		t.Error("the seeded tasks lost their own limit")
	}
	if err := db.DownTo(ctx, pool, 10); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
