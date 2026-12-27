-- +goose Up
-- The time limit of a project: 8 hours is the usual value (it was 2 hours) and 72 hours
-- the highest. A project that still has the old 2 hours moves to 8 hours; one above 72
-- hours (the old highest was 7 days) is lowered to 72 hours. A task keeps the limit it
-- was created with, queued or running.
UPDATE projects SET time_limit_s = 28800 WHERE time_limit_s = 7200;
UPDATE projects SET time_limit_s = 259200 WHERE time_limit_s > 259200;
ALTER TABLE projects ALTER COLUMN time_limit_s SET DEFAULT 28800;

-- +goose Down
-- The values stay as they are: only the column's usual value goes back.
ALTER TABLE projects ALTER COLUMN time_limit_s SET DEFAULT 7200;
