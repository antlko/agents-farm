-- +goose Up
-- Commit authors: who a commit of a task is made by (name and email as shown in git
-- history), chosen per task. No author chosen = the farm's own (COMMIT_AUTHOR_NAME and
-- COMMIT_AUTHOR_EMAIL). pr_title, pr_body and commit_message hold the text a person edited
-- before the pull request; '' = the server writes it from the task and the report.
CREATE TABLE commit_authors (
    id         bigserial PRIMARY KEY,
    created_at timestamptz NOT NULL,
    name       text NOT NULL,
    email      text NOT NULL,
    UNIQUE (name, email)
);

ALTER TABLE tasks
    ADD COLUMN commit_author_id bigint REFERENCES commit_authors(id) ON DELETE SET NULL,
    ADD COLUMN pr_title         text NOT NULL DEFAULT '',
    ADD COLUMN pr_body          text NOT NULL DEFAULT '',
    ADD COLUMN commit_message   text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE tasks
    DROP COLUMN commit_message,
    DROP COLUMN pr_body,
    DROP COLUMN pr_title,
    DROP COLUMN commit_author_id;
DROP TABLE commit_authors;
