-- +goose Up
-- What each worker keeps on disk for projects (protocol revision 8): the latest report of
-- the worker (git mirrors by name and size, kept step folders by step id and size) and the
-- requests to clear it. A request stays until the worker's report names its id, so it
-- survives a restart of the farm and waits for a worker that is offline.
CREATE TABLE worker_cache (
    worker_id   bigint PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    report      jsonb NOT NULL,
    reported_at timestamptz NOT NULL
);

CREATE TABLE cache_clears (
    id         bigserial PRIMARY KEY,
    worker_id  bigint NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    mirrors    jsonb NOT NULL DEFAULT '[]'::jsonb,
    steps      jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_at timestamptz NOT NULL
);
CREATE INDEX cache_clears_worker_idx ON cache_clears (worker_id, id);
CREATE INDEX cache_clears_project_idx ON cache_clears (project_id);

-- +goose Down
DROP TABLE cache_clears;
DROP TABLE worker_cache;
