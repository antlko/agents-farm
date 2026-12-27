-- +goose Up
-- Changes the dashboard asks a worker to make to its local models (protocol revision
-- 7): add or update a local OpenCode profile, or remove one. The worker gets them in
-- the answer of its heartbeat and reports the outcome in the next heartbeat. An
-- instruction for a worker that is offline stays pending until it is back.
-- machine is the model machine's name and model_name the name the person chose, both
-- only for display; the profile itself is name, endpoint, model and context.
CREATE TABLE worker_instructions (
    id          bigserial PRIMARY KEY,
    worker_id   bigint NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
    kind        text NOT NULL CHECK (kind IN ('add_local','remove_local')),
    name        text NOT NULL,
    endpoint    text NOT NULL DEFAULT '',
    model       text NOT NULL DEFAULT '',
    context     integer NOT NULL DEFAULT 0,
    machine     text NOT NULL DEFAULT '',
    model_name  text NOT NULL DEFAULT '',
    state       text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','sent','done','failed','canceled')),
    message     text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL,
    sent_at     timestamptz,
    finished_at timestamptz
);
CREATE INDEX worker_instructions_worker_idx ON worker_instructions (worker_id, id);

-- +goose Down
DROP TABLE worker_instructions;
