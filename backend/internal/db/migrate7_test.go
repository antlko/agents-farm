package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0008 adds machine_runs: a farm without it keeps all its data, the table
// follows its task (cascade) and keeps a row when the machine goes (set null),
// and Down with rows in it works.
func TestMigration0008AddsMachineRuns(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	if err := db.MigrateTo(ctx, pool, 7); err != nil {
		t.Fatal(err)
	}
	node := scanInt(t, pool, `INSERT INTO llm_nodes (name) VALUES ('gpu-box') RETURNING id`)
	step := scanInt(t, pool, `INSERT INTO steps (task_id, position, key, type, name) VALUES ($1, 20, 'machine-step', 'agent', 'Code') RETURNING id`, s.running)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 7 -> 8: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM llm_nodes WHERE name='gpu-box'`); n != 1 {
		t.Fatal("the node of the older release must stay")
	}
	exec(t, pool, `INSERT INTO machine_runs (task_id, step_id, node_id, machine, command_id, model, started_at) VALUES ($1,$2,$3,'gpu-box',4,'qwen',now())`, s.running, step, node)
	if got := scanStr(t, pool, `SELECT status || '|' || replaced::text || '|' || attempt::text FROM machine_runs`); got != "running|[]|1" {
		t.Fatalf("defaults: %s", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO machine_runs (task_id, step_id, node_id, machine, command_id, model, started_at) VALUES ($1,$2,$3,'gpu-box',4,'other',now())`, s.running, step, node); err == nil {
		t.Fatal("one run per command of a node")
	}
	if _, err := pool.Exec(ctx, `UPDATE machine_runs SET status='weird'`); err == nil {
		t.Fatal("the status is one of four words")
	}
	// the machine goes: the run stays, without a node
	exec(t, pool, `DELETE FROM llm_nodes WHERE id=$1`, node)
	if n := scanInt(t, pool, `SELECT count(*) FROM machine_runs WHERE node_id IS NULL AND machine='gpu-box'`); n != 1 {
		t.Fatal("a removed machine keeps the history")
	}
	// Down with rows in the table, and up again
	if err := db.DownTo(ctx, pool, 7); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
	// the run goes with its task
	exec(t, pool, `INSERT INTO machine_runs (task_id, step_id, machine, command_id, model, started_at) VALUES ($1,$2,'gpu-box',5,'qwen',now())`, s.running, step)
	exec(t, pool, `DELETE FROM tasks WHERE id=$1`, s.running)
	if n := scanInt(t, pool, `SELECT count(*) FROM machine_runs`); n != 0 {
		t.Fatal("a deleted task must not leave runs")
	}
}
