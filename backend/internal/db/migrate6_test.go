package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0007 adds the model list and the hold to llm_nodes; a node that exists before
// keeps its row and gets an empty list and no hold.
func TestMigration0007AddsModelListAndHold(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	if err := db.MigrateTo(ctx, pool, 6); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO llm_nodes (name) VALUES ('gpu-box')`)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 6 -> 7: %v", err)
	}
	if got := scanStr(t, pool, `SELECT name || '|' || models::text || '|' || (held_by_task IS NULL)::text || (held_since IS NULL)::text || (held_used_at IS NULL)::text || (held_command_id IS NULL)::text FROM llm_nodes`); got != "gpu-box|[]|truetruetruetrue" {
		t.Fatalf("the old node: %s", got)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM projects WHERE id=$1`, s.proj); n != 1 {
		t.Fatal("the data of the older release must stay")
	}
	exec(t, pool, `UPDATE llm_nodes SET models = '["qwen3-30b","llama3"]', held_by_task=$1, held_since=now(), held_used_at=now(), held_command_id=3`, s.running)
	if got := scanStr(t, pool, `SELECT models->>1 FROM llm_nodes`); got != "llama3" {
		t.Fatalf("models: %s", got)
	}
	// the hold goes when its task is deleted
	exec(t, pool, `DELETE FROM tasks WHERE id=$1`, s.running)
	if n := scanInt(t, pool, `SELECT count(*) FROM llm_nodes WHERE held_by_task IS NULL`); n != 1 {
		t.Fatal("a deleted task must not keep a machine")
	}
	if err := db.DownTo(ctx, pool, 6); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
