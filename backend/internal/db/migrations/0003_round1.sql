-- +goose Up
-- Round 1. Runs in one transaction (goose
-- default) and upgrades a database with real data in place. Going back
-- (Down) is only meant for tests; to return to the old version restore a
-- backup taken before the upgrade.

-- 1. CHECK constraints: look up the real names, drop, recreate with the new values.
-- +goose StatementBegin
DO $mig$
DECLARE
    t record;
    c text;
BEGIN
    FOR t IN SELECT * FROM (VALUES ('steps', 'type'), ('steps', 'status'), ('task_notes', 'kind'), ('repositories', 'provider')) v(tbl, col) LOOP
        FOR c IN
            SELECT con.conname FROM pg_constraint con
            JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = con.conkey[1]
            WHERE con.contype = 'c' AND con.conrelid = ('public.' || t.tbl)::regclass
              AND array_length(con.conkey, 1) = 1 AND a.attname = t.col
        LOOP
            EXECUTE format('ALTER TABLE %I DROP CONSTRAINT %I', t.tbl, c);
        END LOOP;
    END LOOP;
END
$mig$;
-- +goose StatementEnd

ALTER TABLE steps ADD CONSTRAINT steps_type_check
    CHECK (type IN ('plan', 'agent', 'check', 'reviewer', 'approval', 'pull_request'));
ALTER TABLE steps ADD CONSTRAINT steps_status_check
    CHECK (status IN ('pending', 'queued', 'running', 'passed', 'rejected', 'error', 'lost', 'skipped'));
ALTER TABLE task_notes ADD CONSTRAINT task_notes_kind_check
    CHECK (kind IN ('send_back', 'answer', 'check_failed', 'review', 'retry'));
ALTER TABLE repositories ADD CONSTRAINT repositories_provider_check
    CHECK (provider IN ('github', 'gitlab', 'git', 'local'));

-- 2. New tables.
CREATE TABLE git_accounts (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    provider   text NOT NULL CHECK (provider IN ('github', 'gitlab')),
    base_url   text NOT NULL, -- https://github.com or the GitLab address, no trailing slash
    name       text NOT NULL UNIQUE,
    username   text NOT NULL,
    token_enc  bytea NOT NULL, -- empty only between the two statements that create the account
    checked_at timestamptz,
    check_error text NOT NULL DEFAULT ''
);

CREATE TABLE project_skills (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    project_id  bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    body        text NOT NULL,
    UNIQUE (project_id, name)
);

CREATE TABLE artifacts (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at   timestamptz NOT NULL DEFAULT now(),
    task_id      bigint NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    step_id      bigint NOT NULL REFERENCES steps(id) ON DELETE CASCADE,
    attempt      int NOT NULL,
    name         text NOT NULL,
    content_type text NOT NULL,
    size         bigint NOT NULL,
    sha256       text NOT NULL,
    path         text NOT NULL,
    UNIQUE (step_id, attempt, name)
);
CREATE INDEX artifacts_task_idx ON artifacts (task_id);

-- 3. New columns.
ALTER TABLE projects RENAME COLUMN setup_command TO setup_script;
ALTER TABLE projects ADD COLUMN setup_secrets text[] NOT NULL DEFAULT '{}';
ALTER TABLE workers ADD COLUMN slots int CHECK (slots BETWEEN 1 AND 64);
ALTER TABLE step_runs ADD COLUMN report text;
ALTER TABLE step_runs ADD COLUMN report_source text CHECK (report_source IN ('file', 'final_message'));
ALTER TABLE step_runs ADD COLUMN model text;
ALTER TABLE repositories ADD COLUMN git_account_id bigint REFERENCES git_accounts(id);

-- 4. Data.
-- 4.1 Untouched built-in pipelines get the new texts.
-- +goose StatementBegin
UPDATE pipelines SET yaml = $y$name: Default
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$, version = version + 1, updated_at = now()
 WHERE yaml = $y$name: Default
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, slots: 2, on_fail: {goto: code, max: 3}}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$;
UPDATE pipelines SET yaml = $y$name: Quick fix
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$, version = version + 1, updated_at = now()
 WHERE yaml = $y$name: Quick fix
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, slots: 2, on_fail: {goto: code, max: 3}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$;
-- +goose StatementEnd

-- 4.2 Other pipelines: the old test step no longer asks for 2 slots (only the exact line).
UPDATE pipelines
   SET yaml = regexp_replace(yaml,
           '(^|\n)(  - \{id: test, type: check, )slots: 2, (on_fail: \{goto: code, max: 3\}\})(\r?\n|$)',
           '\1\2\3\4', 'g'),
       version = version + 1
 WHERE yaml ~ '(^|\n)  - \{id: test, type: check, slots: 2, on_fail: \{goto: code, max: 3\}\}\r?(\n|$)';

-- 4.3 Plan first, when the farm already has pipelines.
-- +goose StatementBegin
INSERT INTO pipelines (name, yaml)
SELECT 'Plan first', $y$name: Plan first
on_node_lost: ask
steps:
  - {id: plan, type: plan, profile: claude, subagents: [researcher, adviser]}
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$
 WHERE EXISTS (SELECT 1 FROM pipelines)
   AND NOT EXISTS (SELECT 1 FROM pipelines WHERE name = 'Plan first');
-- +goose StatementEnd

-- 4.4 Open tasks: the test step uses 1 slot (in the task's pipeline copy too).
-- The pipeline copy is changed first, because it looks at the steps table.
UPDATE tasks t
   SET pipeline = jsonb_set(t.pipeline, '{steps}', (
        SELECT jsonb_agg(
                 CASE WHEN e->>'id' = 'test' AND e->>'type' = 'check' AND e->'slots' = '2'::jsonb
                      THEN jsonb_set(e, '{slots}', '1'::jsonb) ELSE e END
                 ORDER BY ord)
          FROM jsonb_array_elements(t.pipeline->'steps') WITH ORDINALITY AS x(e, ord)))
 WHERE t.status NOT IN ('completed', 'canceled')
   AND jsonb_typeof(t.pipeline->'steps') = 'array'
   AND EXISTS (SELECT 1 FROM steps s WHERE s.task_id = t.id AND s.key = 'test' AND s.type = 'check' AND s.slots = 2);

UPDATE steps s SET slots = 1
  FROM tasks t
 WHERE t.id = s.task_id AND t.status NOT IN ('completed', 'canceled')
   AND s.key = 'test' AND s.type = 'check' AND s.slots = 2;

-- 4.5 The old test command moves into the project instructions (the column stays for old tasks).
UPDATE projects
   SET instructions = CASE WHEN btrim(instructions) = '' THEN '' ELSE instructions || E'\n\n' END
       || 'Local check command: ' || test_command || '. Run it before you finish.'
 WHERE btrim(test_command) <> '';

-- +goose Down
-- Test-only. Rows that use round 1 values are converted or removed first.
DELETE FROM steps WHERE type = 'plan';
UPDATE steps SET status = 'passed' WHERE status = 'skipped';
UPDATE task_notes SET kind = 'send_back' WHERE kind = 'retry';
UPDATE repositories SET provider = 'git' WHERE provider = 'gitlab';

ALTER TABLE repositories DROP COLUMN git_account_id;
ALTER TABLE step_runs DROP COLUMN model;
ALTER TABLE step_runs DROP COLUMN report_source;
ALTER TABLE step_runs DROP COLUMN report;
ALTER TABLE workers DROP COLUMN slots;
ALTER TABLE projects DROP COLUMN setup_secrets;
ALTER TABLE projects RENAME COLUMN setup_script TO setup_command;
DROP TABLE artifacts, project_skills, git_accounts;

ALTER TABLE repositories DROP CONSTRAINT repositories_provider_check;
ALTER TABLE repositories ADD CONSTRAINT repositories_provider_check CHECK (provider IN ('github', 'git', 'local'));
ALTER TABLE task_notes DROP CONSTRAINT task_notes_kind_check;
ALTER TABLE task_notes ADD CONSTRAINT task_notes_kind_check CHECK (kind IN ('send_back', 'answer', 'check_failed', 'review'));
ALTER TABLE steps DROP CONSTRAINT steps_status_check;
ALTER TABLE steps ADD CONSTRAINT steps_status_check
    CHECK (status IN ('pending', 'queued', 'running', 'passed', 'rejected', 'error', 'lost'));
ALTER TABLE steps DROP CONSTRAINT steps_type_check;
ALTER TABLE steps ADD CONSTRAINT steps_type_check CHECK (type IN ('agent', 'check', 'reviewer', 'approval', 'pull_request'));
