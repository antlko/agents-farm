-- +goose Up
-- Agent Farm initial schema (spec section 3). All ids are identity columns,
-- all times are timestamptz taken from the server clock.

CREATE TABLE users (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at    timestamptz NOT NULL DEFAULT now(),
    email         text NOT NULL UNIQUE CHECK (email = lower(email)),
    name          text NOT NULL,
    password_hash text NOT NULL,
    role          text NOT NULL DEFAULT 'admin' CHECK (role IN ('admin'))
);

CREATE TABLE sessions (
    token_hash   bytea PRIMARY KEY,
    created_at   timestamptz NOT NULL DEFAULT now(),
    user_id      bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at   timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

CREATE TABLE pipelines (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    name       text NOT NULL UNIQUE,
    yaml       text NOT NULL,
    version    int NOT NULL DEFAULT 1,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE projects (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at          timestamptz NOT NULL DEFAULT now(),
    name                text NOT NULL UNIQUE,
    color               text NOT NULL DEFAULT '#4C66F0',
    instructions        text NOT NULL DEFAULT '',
    setup_command       text NOT NULL DEFAULT '',
    test_command        text NOT NULL DEFAULT '',
    all_workers         boolean NOT NULL DEFAULT true,
    default_pipeline_id bigint REFERENCES pipelines(id) ON DELETE RESTRICT,
    max_tasks           int NOT NULL DEFAULT 3 CHECK (max_tasks BETWEEN 1 AND 50),
    time_limit_s        int NOT NULL DEFAULT 7200 CHECK (time_limit_s > 0),
    on_node_lost        text NOT NULL DEFAULT 'ask' CHECK (on_node_lost IN ('ask', 'wait', 'retry')),
    archived_at         timestamptz
);

CREATE TABLE workers (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at   timestamptz NOT NULL DEFAULT now(),
    name         text NOT NULL UNIQUE,
    key_hash     bytea UNIQUE,
    revoked_at   timestamptz,
    paused       boolean NOT NULL DEFAULT false,
    last_seen_at timestamptz,
    state        text NOT NULL DEFAULT '' CHECK (state IN ('', 'ready', 'paused', 'draining')),
    info         jsonb NOT NULL DEFAULT '{}'::jsonb,
    heartbeat    jsonb NOT NULL DEFAULT '{}'::jsonb,
    problems     jsonb NOT NULL DEFAULT '[]'::jsonb
);

CREATE TABLE project_workers (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    worker_id  bigint NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
    UNIQUE (project_id, worker_id)
);

CREATE TABLE repositories (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at  timestamptz NOT NULL DEFAULT now(),
    project_id  bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name        text NOT NULL,
    url         text NOT NULL,
    provider    text NOT NULL CHECK (provider IN ('github', 'git', 'local')),
    base_branch text NOT NULL DEFAULT 'main',
    token_enc   bytea,
    UNIQUE (project_id, url)
);

CREATE TABLE secrets (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       text NOT NULL,
    value_enc  bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, name)
);

CREATE TABLE worker_tokens (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    worker_id  bigint REFERENCES workers(id) ON DELETE SET NULL
);

CREATE TABLE tasks (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at       timestamptz NOT NULL DEFAULT now(),
    project_id       bigint NOT NULL REFERENCES projects(id),
    repository_id    bigint NOT NULL REFERENCES repositories(id),
    created_by       bigint REFERENCES users(id) ON DELETE SET NULL,
    title            text NOT NULL,
    description      text NOT NULL,
    done_when        text NOT NULL DEFAULT '',
    base_branch      text NOT NULL,
    worker_id        bigint REFERENCES workers(id) ON DELETE SET NULL, -- pin
    on_node_lost     text NOT NULL DEFAULT 'ask' CHECK (on_node_lost IN ('ask', 'wait', 'retry')),
    time_limit_s     int NOT NULL CHECK (time_limit_s > 0),
    pipeline_name    text NOT NULL,
    pipeline         jsonb NOT NULL, -- full copy of the Spec
    status           text NOT NULL DEFAULT 'queued'
                     CHECK (status IN ('queued', 'running', 'needs_human', 'completed', 'failed', 'canceled')),
    human_reason     text CHECK (human_reason IN ('approval', 'question', 'worker_lost')),
    failure_code     text,
    failure_message  text,
    current_step_id  bigint, -- FK added below (steps is created after tasks)
    base_sha         text,
    patch_path       text,
    patch_sha256     text,
    additions        int NOT NULL DEFAULT 0,
    deletions        int NOT NULL DEFAULT 0,
    tests_changed    boolean NOT NULL DEFAULT false,
    approve_at       timestamptz,
    branch           text,
    head_sha         text,
    pr_url           text,
    started_at       timestamptz,
    finished_at      timestamptz,
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tasks_status_idx ON tasks (status);
CREATE INDEX tasks_project_idx ON tasks (project_id, created_at DESC);
CREATE INDEX tasks_created_idx ON tasks (created_at, id);
CREATE INDEX tasks_approve_idx ON tasks (approve_at) WHERE approve_at IS NOT NULL;

CREATE TABLE steps (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at         timestamptz NOT NULL DEFAULT now(),
    task_id            bigint NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    position           int NOT NULL,
    key                text NOT NULL,
    type               text NOT NULL CHECK (type IN ('agent', 'check', 'reviewer', 'approval', 'pull_request')),
    name               text NOT NULL,
    status             text NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'queued', 'running', 'passed', 'rejected', 'error', 'lost')),
    attempt            int NOT NULL DEFAULT 0,
    loops_used         int NOT NULL DEFAULT 0,
    slots              int NOT NULL DEFAULT 1 CHECK (slots = -1 OR slots >= 1), -- -1 = whole worker
    queued_at          timestamptz,
    worker_id          bigint REFERENCES workers(id) ON DELETE SET NULL,
    lease_expires_at   timestamptz,
    reserved_worker_id bigint REFERENCES workers(id) ON DELETE SET NULL,
    phase              text,
    UNIQUE (task_id, key),
    UNIQUE (task_id, position)
);
CREATE INDEX steps_queue_idx ON steps (queued_at, position) WHERE status = 'queued';
CREATE INDEX steps_lease_idx ON steps (lease_expires_at) WHERE status = 'running';
CREATE INDEX steps_worker_idx ON steps (worker_id) WHERE status IN ('running', 'lost');

ALTER TABLE tasks ADD CONSTRAINT tasks_current_step_fk
    FOREIGN KEY (current_step_id) REFERENCES steps(id) ON DELETE SET NULL;

CREATE TABLE step_runs (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at    timestamptz NOT NULL DEFAULT now(),
    step_id       bigint NOT NULL REFERENCES steps(id) ON DELETE CASCADE,
    attempt       int NOT NULL,
    worker_id     bigint REFERENCES workers(id) ON DELETE SET NULL,
    status        text NOT NULL DEFAULT 'running'
                  CHECK (status IN ('running', 'passed', 'rejected', 'error', 'lost', 'released', 'question', 'canceled')),
    started_at    timestamptz, -- null until the node sends `started`
    finished_at   timestamptz,
    duration_s    int,
    exit_code     int,
    reason_code   text,
    message       text,
    review        jsonb,
    question      text,
    answer        text,
    peak_ram_mb   int,
    usage         jsonb,
    patch_path    text,
    patch_sha256  text,
    log_path      text,
    log_size      bigint NOT NULL DEFAULT 0,
    log_truncated boolean NOT NULL DEFAULT false,
    UNIQUE (step_id, attempt)
);

CREATE TABLE secret_log (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at  timestamptz NOT NULL DEFAULT now(),
    at          timestamptz NOT NULL DEFAULT now(),
    project_id  bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    secret_name text NOT NULL,
    task_id     bigint REFERENCES tasks(id) ON DELETE SET NULL,
    step_id     bigint REFERENCES steps(id) ON DELETE SET NULL,
    attempt     int NOT NULL,
    worker_id   bigint REFERENCES workers(id) ON DELETE SET NULL
);
CREATE INDEX secret_log_project_idx ON secret_log (project_id, at DESC);

CREATE TABLE task_notes (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    task_id    bigint NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('send_back', 'answer', 'check_failed', 'review')),
    step_key   text NOT NULL DEFAULT '',
    body       text NOT NULL
);
CREATE INDEX task_notes_task_idx ON task_notes (task_id, id);

CREATE TABLE task_events (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    task_id    bigint NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    at         timestamptz NOT NULL DEFAULT now(),
    status     text NOT NULL,
    step_key   text NOT NULL DEFAULT '',
    text       text NOT NULL DEFAULT ''
);
CREATE INDEX task_events_task_idx ON task_events (task_id, at);
CREATE INDEX task_events_status_idx ON task_events (status, at);

-- +goose Down
ALTER TABLE tasks DROP CONSTRAINT tasks_current_step_fk;
DROP TABLE task_events, task_notes, secret_log, step_runs, steps, tasks, worker_tokens,
    secrets, repositories, project_workers, workers, projects, pipelines, sessions, users;
