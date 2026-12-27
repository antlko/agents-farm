-- +goose Up
-- The unload and load of a model on a model machine, as a run of a task step
-- (shown in the task's Details, Runs). Kept apart from step_runs: it is not a
-- worker's run (no worker, no log, no usage). One row per load command a task
-- issued; replaced = the models that were loaded when it was issued, minus the target.
CREATE TABLE machine_runs (
    id          bigserial PRIMARY KEY,
    task_id     bigint NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    step_id     bigint NOT NULL REFERENCES steps(id) ON DELETE CASCADE,
    attempt     integer NOT NULL DEFAULT 1,
    node_id     bigint REFERENCES llm_nodes(id) ON DELETE SET NULL,
    machine     text NOT NULL,
    command_id  bigint NOT NULL,
    model       text NOT NULL,
    replaced    jsonb NOT NULL DEFAULT '[]'::jsonb,
    status      text NOT NULL DEFAULT 'running' CHECK (status IN ('running','done','failed','stopped')),
    message     text NOT NULL DEFAULT '',
    started_at  timestamptz NOT NULL,
    finished_at timestamptz,
    UNIQUE (node_id, command_id)
);
CREATE INDEX machine_runs_task_idx ON machine_runs (task_id, step_id);

-- +goose Down
DROP TABLE machine_runs;
