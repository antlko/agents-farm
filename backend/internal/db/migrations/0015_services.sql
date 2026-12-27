-- +goose Up
-- Services (protocol revision 9): databases and other things an agent may use. A service
-- belongs to a project or to a worker (exactly one). type external: already running, the
-- farm only passes its address and login (fields). type started: the worker starts it next
-- to each step (compose, a text that is not secret). The value of a secret field is not in
-- fields: it is sealed in service_secrets (AAD service:<id>:<key>).
CREATE TABLE services (
    id         bigserial PRIMARY KEY,
    project_id bigint REFERENCES projects(id) ON DELETE CASCADE,
    worker_id  bigint REFERENCES workers(id)  ON DELETE CASCADE,
    name       text NOT NULL,
    type       text NOT NULL CHECK (type IN ('external', 'started')),
    kind       text NOT NULL DEFAULT '',
    note       text NOT NULL DEFAULT '',
    fields     jsonb NOT NULL DEFAULT '[]'::jsonb,
    compose    text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK (num_nonnulls(project_id, worker_id) = 1)
);
CREATE UNIQUE INDEX services_project_name ON services (project_id, name) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX services_worker_name  ON services (worker_id, name)  WHERE worker_id IS NOT NULL;

CREATE TABLE service_secrets (
    service_id bigint NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    key        text NOT NULL,
    value_enc  bytea NOT NULL,
    PRIMARY KEY (service_id, key)
);

-- The names of worker services a project switched on.
CREATE TABLE project_worker_services (
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       text NOT NULL,
    PRIMARY KEY (project_id, name)
);

-- +goose Down
DROP TABLE project_worker_services;
DROP TABLE service_secrets;
DROP TABLE services;
