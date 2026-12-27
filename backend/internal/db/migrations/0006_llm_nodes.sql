-- +goose Up
-- LLM nodes: machines that only serve a local
-- model. One new table, nothing else changes. A registration token creates a
-- pending row (used_at NULL, name ''); registering fills the name and the key.
-- report and command hold what the node last said and the newest command.

CREATE TABLE llm_nodes (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at       timestamptz NOT NULL DEFAULT now(),
    name             text NOT NULL DEFAULT '',
    token_hash       bytea UNIQUE,
    token_expires_at timestamptz,
    used_at          timestamptz,          -- the token was used: the node is registered
    key_hash         bytea UNIQUE,         -- NULL after the node is removed
    revoked_at       timestamptz,
    last_seen_at     timestamptz,
    info             jsonb NOT NULL DEFAULT '{}'::jsonb,
    report           jsonb NOT NULL DEFAULT '{}'::jsonb,
    command          jsonb NOT NULL DEFAULT '{}'::jsonb,  -- {} = never had one
    last_command_id  bigint NOT NULL DEFAULT 0
);
-- a name is unique among nodes that are in use; pending rows have none
CREATE UNIQUE INDEX llm_nodes_name_key ON llm_nodes (name) WHERE name <> '' AND revoked_at IS NULL;

-- +goose Down
DROP TABLE llm_nodes;
