-- +goose Up
-- Model machines per pipeline step.
-- Each llm_nodes row gets the list of models pipelines may use on it and the
-- hold: the task that has the machine while its pipeline uses it. New columns
-- have constant defaults or none, so no row is rewritten and no other table changes.
ALTER TABLE llm_nodes
    ADD COLUMN models          jsonb NOT NULL DEFAULT '[]'::jsonb,   -- ordered unique names, at most 50
    ADD COLUMN held_by_task    bigint REFERENCES tasks(id) ON DELETE SET NULL,
    ADD COLUMN held_since      timestamptz,
    ADD COLUMN held_used_at    timestamptz,                          -- last assignment or result of the task's steps
    ADD COLUMN held_command_id bigint;                               -- the load command issued for the held task

-- +goose Down
ALTER TABLE llm_nodes
    DROP COLUMN held_command_id,
    DROP COLUMN held_used_at,
    DROP COLUMN held_since,
    DROP COLUMN held_by_task,
    DROP COLUMN models;
