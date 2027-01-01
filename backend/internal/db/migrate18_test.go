package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0018 lets a clear be for a kind of thing on the whole worker instead of a project:
// exactly one of the two is set, a worker has one open clear per kind, old clears of a
// project stay, and down removes the kind clears and puts the old rule back.
func TestMigration0018KindClears(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	if err := db.MigrateTo(ctx, pool, 17); err != nil {
		t.Fatal(err)
	}
	wid := scanInt(t, pool, `INSERT INTO workers (name, created_at) VALUES ('w18', now()) RETURNING id`)
	pid := scanInt(t, pool, `INSERT INTO projects (name) VALUES ('p18') RETURNING id`)
	exec(t, pool, `INSERT INTO cache_clears (worker_id, project_id, created_at) VALUES ($1,$2,now())`, wid, pid)
	if _, err := pool.Exec(ctx, `INSERT INTO cache_clears (worker_id, project_id, created_at) VALUES ($1,NULL,now())`, wid); err == nil {
		t.Fatal("before 0018 a clear needs a project")
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 17 -> 18: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM cache_clears WHERE project_id IS NOT NULL AND kind = ''`); n != 1 {
		t.Fatalf("the clear of a project stays: %d", n)
	}
	exec(t, pool, `INSERT INTO cache_clears (worker_id, project_id, kind, created_at) VALUES ($1,NULL,'images',now())`, wid)
	exec(t, pool, `INSERT INTO cache_clears (worker_id, project_id, kind, created_at) VALUES ($1,NULL,'mirrors',now())`, wid)
	for name, q := range map[string]string{
		"the same kind twice":      `INSERT INTO cache_clears (worker_id, project_id, kind, created_at) VALUES ($1,NULL,'images',now())`,
		"neither project nor kind": `INSERT INTO cache_clears (worker_id, project_id, kind, created_at) VALUES ($1,NULL,'',now())`,
	} {
		if _, err := pool.Exec(ctx, q, wid); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO cache_clears (worker_id, project_id, kind, created_at) VALUES ($1,$2,'images',now())`, wid, pid); err == nil {
		t.Error("both a project and a kind must be refused")
	}
	if err := db.DownTo(ctx, pool, 17); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM cache_clears`); n != 1 {
		t.Errorf("down drops the kind clears and keeps the project's: %d", n)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO cache_clears (worker_id, project_id, created_at) VALUES ($1,NULL,now())`, wid); err == nil {
		t.Error("after down a clear needs a project again")
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
}
