package db_test

import (
	"context"
	"testing"

	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
)

// 0016 adds commit authors and the edited pull request text of a task: tasks keep
// their data with empty text and no author, an author is unique by name and email,
// deleting one clears it from the tasks, and down removes it all.
func TestMigration0016AddsCommitAuthors(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	if err := db.MigrateTo(ctx, pool, 15); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 15 -> 16: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM tasks WHERE id=$1 AND pr_title='' AND pr_body='' AND commit_message='' AND commit_author_id IS NULL`, s.completed); n != 1 {
		t.Fatalf("an existing task must have no edited text and no author: %d", n)
	}
	aid := scanInt(t, pool, `INSERT INTO commit_authors (name, email, created_at) VALUES ('Ann Example','ann@example.com', now()) RETURNING id`)
	if _, err := pool.Exec(ctx, `INSERT INTO commit_authors (name, email, created_at) VALUES ('Ann Example','ann@example.com', now())`); err == nil {
		t.Error("the same name and email twice must fail")
	}
	exec(t, pool, `INSERT INTO commit_authors (name, email, created_at) VALUES ('Ann Example','ann@example.org', now())`)
	exec(t, pool, `UPDATE tasks SET commit_author_id=$1, pr_title='T' WHERE id=$2`, aid, s.completed)
	exec(t, pool, `DELETE FROM commit_authors WHERE id=$1`, aid)
	if n := scanInt(t, pool, `SELECT count(*) FROM tasks WHERE id=$1 AND commit_author_id IS NULL AND pr_title='T'`, s.completed); n != 1 {
		t.Errorf("deleting an author must clear it from the task and keep the rest: %d", n)
	}
	if err := db.DownTo(ctx, pool, 15); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='tasks' AND column_name IN ('commit_author_id','pr_title','pr_body','commit_message')`) +
		scanInt(t, pool, `SELECT count(*) FROM information_schema.tables WHERE table_name='commit_authors'`); n != 0 {
		t.Errorf("left after down: %d", n)
	}
}
