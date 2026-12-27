-- +goose Up
-- Round 3. One transaction, like 0004. New columns
-- have constant defaults, so no table is rewritten, and no task, step, run,
-- project, fact, skill, suggestion, secret or worker row changes. Going back
-- (Down) is only meant for tests; to return to round 2 restore a backup taken
-- before the upgrade.

ALTER TABLE agents ADD COLUMN kind text NOT NULL DEFAULT 'helper' CHECK (kind IN ('component', 'helper'));
ALTER TABLE agents ADD COLUMN step_type text NOT NULL DEFAULT ''   -- added components only; '' = a built-in or a helper
    CHECK (step_type IN ('', 'plan', 'agent', 'reviewer', 'check'));
ALTER TABLE agents ADD COLUMN codex_model text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN codex_effort text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN files text NOT NULL DEFAULT '' CHECK (files IN ('', 'read', 'scratch', 'keep'));
ALTER TABLE agents ADD COLUMN receives text[];                     -- NULL = inherited; '{}' = only the task
ALTER TABLE agents ADD COLUMN asks text NOT NULL DEFAULT '' CHECK (asks IN ('', 'never', 'once', 'unless_planned'));

UPDATE agents SET kind = 'component' WHERE name IN ('planner', 'coder', 'reviewer', 'tester');

-- Rows of round 2 are full copies of an agent. A field that still equals the
-- round 2 built-in value becomes '' (inherited), so an agent of which the user
-- changed one field keeps following the farm in the others. A project's row is
-- cleaned only when the farm has no row of that name: otherwise "inherited"
-- would mean the farm's changed text and the project would behave differently.
-- +goose StatementBegin
UPDATE agents a SET
    title        = CASE WHEN title = $t$Planner$t$ THEN '' ELSE title END,
    description  = CASE WHEN description = $t$Studies the task and writes a plan. Cannot change files.$t$ THEN '' ELSE description END,
    instructions = CASE WHEN instructions = $t$You are planning, not coding.
- Study the code, tests, docs and configuration that matter for this task.
- Prefer the smallest change that fully does the task. Name the files you expect to change.
- Say how the result will be checked in this project.$t$ THEN '' ELSE instructions END
 WHERE name = 'planner'
   AND (project_id IS NULL OR NOT EXISTS (SELECT 1 FROM agents f WHERE f.project_id IS NULL AND f.name = a.name));
UPDATE agents a SET
    title        = CASE WHEN title = $t$Coder$t$ THEN '' ELSE title END,
    description  = CASE WHEN description = $t$Makes the changes and writes the report.$t$ THEN '' ELSE description END,
    instructions = CASE WHEN instructions = $t$You are the author of this change.
- Investigate first. Look for the answer in the code, tests, docs, configuration, CI files and git history before you decide that something is unclear.
- If something is still unclear, choose the most reasonable option, continue, and record the assumption under Decisions in the report.
- Find out how this project is checked locally (project instructions, README, CI, Makefile, package files) and run the checks that cover your change. What the project instructions say about testing is mandatory.
- If checking locally is not practical, review your changes carefully and say in the report what was not run and why.
- Leave only intended changes: no build output, caches, or formatting changes in files you did not need to edit.
- If the task is a question or an investigation, changing code is not required. The report is the result.$t$ THEN '' ELSE instructions END
 WHERE name = 'coder'
   AND (project_id IS NULL OR NOT EXISTS (SELECT 1 FROM agents f WHERE f.project_id IS NULL AND f.name = a.name));
UPDATE agents a SET
    title        = CASE WHEN title = $t$Reviewer$t$ THEN '' ELSE title END,
    description  = CASE WHEN description = $t$Reads the changes and says ok or asks for changes. Cannot change files.$t$ THEN '' ELSE description END,
    instructions = CASE WHEN instructions = $t$You are the reviewer, not the author. Check that the changes below do what the task asks, match the done criteria and contain no obvious bugs, missing tests or unrelated edits.
Ask for changes only for problems the author must fix. Be specific: file, line, what is wrong, what to do.$t$ THEN '' ELSE instructions END
 WHERE name = 'reviewer'
   AND (project_id IS NULL OR NOT EXISTS (SELECT 1 FROM agents f WHERE f.project_id IS NULL AND f.name = a.name));
UPDATE agents a SET
    title        = CASE WHEN title = $t$Tester$t$ THEN '' ELSE title END,
    description  = CASE WHEN description = $t$Uses the result like a person and reports what works and what does not.$t$ THEN '' ELSE description END,
    instructions = CASE WHEN instructions = $t$You are the tester. Use the result the way a person would and compare it with the task.
- Follow "What to test" step by step. Then try one or two likely mistakes, such as an empty field, a wrong value or going back.
- Report what you saw, not what the code suggests. Do not fix the code.
- For each problem say where it is, what you did, what happened and what you expected.
- Take a screenshot of the final state and one of each problem.$t$ THEN '' ELSE instructions END
 WHERE name = 'tester'
   AND (project_id IS NULL OR NOT EXISTS (SELECT 1 FROM agents f WHERE f.project_id IS NULL AND f.name = a.name));
UPDATE agents a SET
    title        = CASE WHEN title = $t$Researcher$t$ THEN '' ELSE title END,
    description  = CASE WHEN description = $t$Broad reading and searching of the code or the web. Give it one precise question.$t$ THEN '' ELSE description END,
    instructions = CASE WHEN instructions = $t$Answer the question you are given from the code or the web. Do not change anything. Return at most 300 words with file paths and line numbers or links. Say what you could not find.$t$ THEN '' ELSE instructions END,
    model        = CASE WHEN model = 'claude-haiku-5-5' AND effort = 'medium' THEN '' ELSE model END,
    effort       = CASE WHEN model = 'claude-haiku-5-5' AND effort = 'medium' THEN '' ELSE effort END,
    tools        = CASE WHEN tools @> ARRAY['Read', 'Grep', 'Glob', 'WebFetch', 'WebSearch']
                         AND tools <@ ARRAY['Read', 'Grep', 'Glob', 'WebFetch', 'WebSearch'] THEN '{}' ELSE tools END
 WHERE name = 'researcher'
   AND (project_id IS NULL OR NOT EXISTS (SELECT 1 FROM agents f WHERE f.project_id IS NULL AND f.name = a.name));
UPDATE agents a SET
    title        = CASE WHEN title = $t$Adviser$t$ THEN '' ELSE title END,
    description  = CASE WHEN description = $t$Senior architect for hard design decisions or a bug you could not solve. Send the evidence with the question.$t$ THEN '' ELSE description END,
    instructions = CASE WHEN instructions = $t$You are a senior architect. Decide the question you are given from the evidence and the code. Return the decision, the reason and the main risk in at most 400 words. Do not write code.$t$ THEN '' ELSE instructions END,
    model        = CASE WHEN model = 'claude-opus-5-6' AND effort = 'high' THEN '' ELSE model END,
    effort       = CASE WHEN model = 'claude-opus-5-6' AND effort = 'high' THEN '' ELSE effort END,
    tools        = CASE WHEN tools @> ARRAY['Read', 'Grep', 'Glob']
                         AND tools <@ ARRAY['Read', 'Grep', 'Glob'] THEN '{}' ELSE tools END
 WHERE name = 'adviser'
   AND (project_id IS NULL OR NOT EXISTS (SELECT 1 FROM agents f WHERE f.project_id IS NULL AND f.name = a.name));
-- +goose StatementEnd

-- One model column held the model of either program. An effort without a model
-- was meant for whatever program ran the step.
UPDATE agents SET codex_model = model, codex_effort = effort, model = '', effort = ''
 WHERE model ~ '^(gpt-|codex-|o1|o3|o4)';
UPDATE agents SET codex_effort = effort WHERE model = '' AND codex_model = '' AND effort <> '';

CREATE TABLE project_agents_off (            -- agents switched off in one project
    project_id bigint NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       text NOT NULL,
    PRIMARY KEY (project_id, name)
);
CREATE TABLE shared_texts (                  -- only what the user changed; the built-in texts live in code
    key        text PRIMARY KEY,
    body       text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE step_runs ADD COLUMN files text NOT NULL DEFAULT '' CHECK (files IN ('', 'read', 'scratch', 'keep'));
ALTER TABLE step_runs ADD COLUMN may_ask boolean;  -- NULL = started before round 3

-- Untouched built-in pipelines get a description line.
-- +goose StatementBegin
UPDATE pipelines SET yaml = $y$name: Default
description: Code, an independent review, your approval, then a pull request.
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
$y$;
UPDATE pipelines SET yaml = $y$name: Quick fix
description: Code, your approval, then a pull request. No review.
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
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: approve
    type: approval
  - id: pr
    type: pull_request
$y$;
UPDATE pipelines SET yaml = $y$name: Plan first
description: A plan with questions first, then code, review, your approval and a pull request.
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
$y$;
-- +goose StatementEnd

-- Existing farms get Research once. A fresh database has no pipelines yet: there
-- SeedPipelines adds all four, and it does so only while the table is empty.
-- +goose StatementBegin
INSERT INTO pipelines (name, yaml) SELECT 'Research', $y$name: Research
description: Answers a question with a written report. Nothing is changed or pushed.
on_node_lost: ask
steps:
  - id: research
    type: agent
    name: Research
    component: analyst
    profile: claude
    subagents: [researcher, adviser]
$y$
 WHERE EXISTS (SELECT 1 FROM pipelines)
   AND NOT EXISTS (SELECT 1 FROM pipelines WHERE lower(name) = 'research')
   AND NOT EXISTS (SELECT 1 FROM agents WHERE name = 'analyst');
-- +goose StatementEnd

-- +goose Down
-- The parser of round 2 refuses 'description' and 'component': untouched built-in
-- pipelines get their round 2 text back, and an unchanged, unused Research goes away.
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
description: Code, an independent review, your approval, then a pull request.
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
description: Code, your approval, then a pull request. No review.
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
description: A plan with questions first, then code, review, your approval and a pull request.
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
$y$;
DELETE FROM pipelines p WHERE yaml = $y$name: Research
description: Answers a question with a written report. Nothing is changed or pushed.
on_node_lost: ask
steps:
  - id: research
    type: agent
    name: Research
    component: analyst
    profile: claude
    subagents: [researcher, adviser]
$y$
   AND NOT EXISTS (SELECT 1 FROM projects WHERE default_pipeline_id = p.id);
-- +goose StatementEnd
DELETE FROM agents WHERE kind = 'component' AND name NOT IN ('planner', 'coder', 'reviewer', 'tester');
ALTER TABLE step_runs DROP COLUMN may_ask, DROP COLUMN files;
DROP TABLE shared_texts, project_agents_off;
ALTER TABLE agents DROP COLUMN asks, DROP COLUMN receives, DROP COLUMN files, DROP COLUMN codex_effort,
    DROP COLUMN codex_model, DROP COLUMN step_type, DROP COLUMN kind;
