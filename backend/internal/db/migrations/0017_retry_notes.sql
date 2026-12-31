-- +goose Up
-- A task started again keeps the message the user gave: a note of kind 'restart' (the
-- step it starts from and the text, which may be empty).
ALTER TABLE task_notes DROP CONSTRAINT task_notes_kind_check;
ALTER TABLE task_notes ADD CONSTRAINT task_notes_kind_check
    CHECK (kind IN ('send_back', 'answer', 'check_failed', 'review', 'retry', 'restart'));

-- +goose Down
DELETE FROM task_notes WHERE kind = 'restart';
ALTER TABLE task_notes DROP CONSTRAINT task_notes_kind_check;
ALTER TABLE task_notes ADD CONSTRAINT task_notes_kind_check
    CHECK (kind IN ('send_back', 'answer', 'check_failed', 'review', 'retry'));
