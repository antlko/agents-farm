package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0009 adds the saved context lengths to llm_nodes: a node that exists before
// keeps its row and gets an empty map, and Down with data in it works.
func TestMigration0009AddsModelContexts(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	seedV4(t, pool)
	if err := db.MigrateTo(ctx, pool, 8); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO llm_nodes (name, models) VALUES ('gpu-box', '["qwen3-30b"]')`)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 8 -> 9: %v", err)
	}
	if got := scanStr(t, pool, `SELECT name || '|' || models::text || '|' || model_contexts::text FROM llm_nodes`); got != `gpu-box|["qwen3-30b"]|{}` {
		t.Fatalf("the old node: %s", got)
	}
	exec(t, pool, `UPDATE llm_nodes SET model_contexts = '{"qwen3-30b": 32768}'`)
	if got := scanStr(t, pool, `SELECT (model_contexts->>'qwen3-30b') FROM llm_nodes`); got != "32768" {
		t.Fatalf("contexts: %s", got)
	}
	if err := db.DownTo(ctx, pool, 8); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if got := scanStr(t, pool, `SELECT model_contexts::text FROM llm_nodes`); got != "{}" {
		t.Fatalf("after down and up: %s", got)
	}
}
