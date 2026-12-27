-- +goose Up
-- Seconds a run spent lost (worker silent). They do not count against the
-- task's time budget.
ALTER TABLE step_runs ADD COLUMN lost_s int NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE step_runs DROP COLUMN lost_s;
