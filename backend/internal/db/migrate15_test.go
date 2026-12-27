package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0015 adds services: up and down work with data in them, a service has exactly one
// owner, names are unique per owner, and secrets and switched-on names go with it.
func TestMigration0015AddsServices(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	seedV4(t, pool)
	if err := db.MigrateTo(ctx, pool, 14); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 14 -> 15: %v", err)
	}
	pid := scanInt(t, pool, `INSERT INTO projects (name) VALUES ('p15') RETURNING id`)
	wid := scanInt(t, pool, `INSERT INTO workers (name, created_at) VALUES ('w15', now()) RETURNING id`)
	ins := func(project, worker any, name string) error {
		_, err := pool.Exec(ctx, `INSERT INTO services (project_id, worker_id, name, type, created_at, updated_at) VALUES ($1,$2,$3,'external',now(),now())`, project, worker, name)
		return err
	}
	if err := ins(pid, nil, "crm-db"); err != nil {
		t.Fatal(err)
	}
	if err := ins(nil, wid, "crm-db"); err != nil {
		t.Fatalf("the same name on a worker: %v", err)
	}
	if ins(pid, nil, "crm-db") == nil || ins(nil, wid, "crm-db") == nil {
		t.Error("a duplicate name of one owner must fail")
	}
	if ins(pid, wid, "both") == nil || ins(nil, nil, "none") == nil {
		t.Error("a service needs exactly one owner")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO services (project_id, name, type, created_at, updated_at) VALUES ($1,'x','other',now(),now())`, pid); err == nil {
		t.Error("an unknown type must fail")
	}
	sid := scanInt(t, pool, `SELECT id FROM services WHERE project_id=$1`, pid)
	exec(t, pool, `INSERT INTO service_secrets (service_id, key, value_enc) VALUES ($1,'Password','\x00')`, sid)
	exec(t, pool, `INSERT INTO project_worker_services (project_id, name) VALUES ($1,'crm-db')`, pid)
	exec(t, pool, `DELETE FROM services WHERE id=$1`, sid)
	if n := scanInt(t, pool, `SELECT count(*) FROM service_secrets`); n != 0 {
		t.Errorf("secrets left after delete: %d", n)
	}
	exec(t, pool, `DELETE FROM projects WHERE id=$1`, pid)
	if n := scanInt(t, pool, `SELECT count(*) FROM project_worker_services`) + scanInt(t, pool, `SELECT count(*) FROM services WHERE project_id IS NOT NULL`); n != 0 {
		t.Errorf("rows left after the project went: %d", n)
	}
	if err := db.DownTo(ctx, pool, 14); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('services','service_secrets','project_worker_services')`); n != 0 {
		t.Errorf("tables left after down: %d", n)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
