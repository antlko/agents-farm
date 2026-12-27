package store

import (
	"context"
	"time"
)

// ---- commit authors (migration 0016) ----

func (q Q) ListCommitAuthors(ctx context.Context) ([]CommitAuthor, error) {
	return many[CommitAuthor](ctx, q.db, `SELECT `+cols[CommitAuthor]()+` FROM commit_authors ORDER BY lower(name), id`)
}

func (q Q) CommitAuthorByID(ctx context.Context, id int64) (CommitAuthor, error) {
	return one[CommitAuthor](ctx, q.db, `SELECT `+cols[CommitAuthor]()+` FROM commit_authors WHERE id=$1`, id)
}

// InsertCommitAuthor adds a profile; ErrDuplicate when the same name and email exist.
func (q Q) InsertCommitAuthor(ctx context.Context, name, email string, now time.Time) (CommitAuthor, error) {
	return one[CommitAuthor](ctx, q.db, `INSERT INTO commit_authors (name, email, created_at) VALUES ($1,$2,$3) RETURNING `+cols[CommitAuthor](),
		name, email, now)
}

// DeleteCommitAuthor removes a profile (tasks that used it fall back to the farm's own
// author) and says whether it existed.
func (q Q) DeleteCommitAuthor(ctx context.Context, id int64) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM commit_authors WHERE id=$1`, id)
	return n > 0, err
}

// SetCommitAuthor stores the author of a task (nil = the farm's own).
func (q Q) SetCommitAuthor(ctx context.Context, taskID int64, authorID *int64) error {
	_, err := exec(ctx, q.db, `UPDATE tasks SET commit_author_id=$2 WHERE id=$1`, taskID, authorID)
	return err
}

// SetPRText stores the edited text of a task ("" for all three = generated).
func (q Q) SetPRText(ctx context.Context, taskID int64, title, body, commit string) error {
	_, err := exec(ctx, q.db, `UPDATE tasks SET pr_title=$2, pr_body=$3, commit_message=$4 WHERE id=$1`, taskID, title, body, commit)
	return err
}
