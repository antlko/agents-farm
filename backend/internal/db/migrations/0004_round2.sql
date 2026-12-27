-- +goose Up
-- Round 2. One transaction, like 0003. The
-- only existing rows that change are the untouched built-in pipelines, and no
-- constraint on an existing table changes: new columns have constant defaults,
-- so the tables are not rewritten. Going back
-- (Down) is only meant for tests; to return to the old version restore a backup
-- taken before the upgrade.

ALTER TABLE projects ADD COLUMN suggest_facts boolean NOT NULL DEFAULT true;
ALTER TABLE projects ADD COLUMN facts_instructions text NOT NULL DEFAULT ''; -- '' = the built-in text
ALTER TABLE tasks ADD COLUMN suggest_facts boolean NOT NULL DEFAULT false;   -- false: tasks that exist now do not change
ALTER TABLE tasks ADD COLUMN action text NOT NULL DEFAULT '';                -- project function id, '' = normal task
ALTER TABLE project_skills ADD COLUMN offer boolean NOT NULL DEFAULT false;  -- false: today's skills behave as before
ALTER TABLE project_skills ADD COLUMN source_path text NOT NULL DEFAULT '';
ALTER TABLE project_skills ADD COLUMN source_task_id bigint REFERENCES tasks(id) ON DELETE SET NULL;

CREATE TABLE project_facts (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    body       text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 1000),
    task_id    bigint REFERENCES tasks(id) ON DELETE SET NULL, -- the task it came from; NULL = written by the user
    search     tsvector GENERATED ALWAYS AS (to_tsvector('russian', body)) STORED
);
CREATE INDEX project_facts_project_idx ON project_facts (project_id, updated_at DESC);
CREATE INDEX project_facts_search_idx ON project_facts USING gin (search);

CREATE TABLE task_summaries (
    task_id    bigint PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    title      text NOT NULL,
    body       text NOT NULL,
    in_prompts boolean NOT NULL, -- only work a person approved (section 5.2)
    hidden     boolean NOT NULL DEFAULT false, -- removed by the user; kept so it is not built again
    search     tsvector GENERATED ALWAYS AS (to_tsvector('russian', title || ' ' || body)) STORED
);
CREATE INDEX task_summaries_project_idx ON task_summaries (project_id, created_at DESC);
CREATE INDEX task_summaries_search_idx ON task_summaries USING gin (search);

CREATE TABLE project_files ( -- read-only copies of the repository's own rules
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    updated_at timestamptz NOT NULL DEFAULT now(),
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    path       text NOT NULL,
    body       text NOT NULL,
    task_id    bigint REFERENCES tasks(id) ON DELETE SET NULL,
    UNIQUE (project_id, path)
);

CREATE TABLE agents ( -- only what the user changed or added; the built-in texts live in code
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    project_id   bigint REFERENCES projects(id) ON DELETE CASCADE, -- NULL = the whole farm
    name         text NOT NULL,
    title        text NOT NULL,
    description  text NOT NULL DEFAULT '',
    model        text NOT NULL DEFAULT '',
    effort       text NOT NULL DEFAULT '',
    tools        text[] NOT NULL DEFAULT '{}',
    instructions text NOT NULL,
    source_path  text NOT NULL DEFAULT '',
    source_task_id bigint REFERENCES tasks(id) ON DELETE SET NULL,
    UNIQUE NULLS NOT DISTINCT (project_id, name)
);

CREATE TABLE proposals (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    task_id    bigint NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('fact', 'rules', 'repo_rules', 'skill', 'agent', 'setup_script')),
    name       text NOT NULL DEFAULT '',   -- skill or agent name
    body       text NOT NULL,
    meta       jsonb NOT NULL DEFAULT '{}', -- agent: title, description, model, effort, tools
    path       text NOT NULL DEFAULT '',   -- the file in the repository, '' = written by the agent
    note       text NOT NULL DEFAULT '',   -- why, in the agent's words
    updates_id bigint REFERENCES project_facts(id) ON DELETE SET NULL,
    status     text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'approved', 'rejected'))
);
CREATE INDEX proposals_open_idx ON proposals (project_id, id) WHERE status = 'proposed';
CREATE INDEX proposals_task_idx ON proposals (task_id);

-- Untouched built-in pipelines get the same steps written with one field per line.
-- +goose StatementBegin
UPDATE pipelines SET yaml = $y$name: Default
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
$y$, version = version + 1, updated_at = now()
 WHERE yaml = $y$name: Default
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$;
UPDATE pipelines SET yaml = $y$name: Quick fix
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: approve
    type: approval
  - id: pr
    type: pull_request
$y$, version = version + 1, updated_at = now()
 WHERE yaml = $y$name: Quick fix
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$;
UPDATE pipelines SET yaml = $y$name: Plan first
on_node_lost: ask
steps:
  - id: plan
    type: plan
    profile: claude
    subagents: [researcher, adviser]
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
$y$, version = version + 1, updated_at = now()
 WHERE yaml = $y$name: Plan first
on_node_lost: ask
steps:
  - {id: plan, type: plan, profile: claude, subagents: [researcher, adviser]}
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
$y$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE proposals, agents, project_files, task_summaries, project_facts;
ALTER TABLE project_skills DROP COLUMN source_task_id, DROP COLUMN source_path, DROP COLUMN offer;
ALTER TABLE tasks DROP COLUMN action, DROP COLUMN suggest_facts;
ALTER TABLE projects DROP COLUMN facts_instructions, DROP COLUMN suggest_facts;
