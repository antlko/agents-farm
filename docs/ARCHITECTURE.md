# Agent Farm: architecture and build plan (v1)

Status: accepted for build, 2026-12-22. Self-contained spec for developers.
Background: `docs/research/ui-mockup.md` (exact visual tokens and copy), `docs/research/agent-clis.md` (harness flags).
Precedence on conflict: this file, then ui-mockup.md.

**Round 1 (current behaviour).** Round 1 changed this document: migration `0003_round1.sql`; the `plan` step type and `skipped` step status; reports, questions and screenshots (artifacts); skills, model, effort and subagents per step; git accounts (GitHub and GitLab tokens) and the single credential function; `projects.setup_command` became `setup_script` (+ `setup_secrets`) and `test_command` is kept only for tasks that already exist; `workers.slots` is set from the dashboard (protocol revision 2: hello and heartbeat answers carry `slots`; a worker without a revision gets `update_required`); agent-step logs have marked records; slots are freed before container cleanup. Where this file and ROUND-1.md differ, ROUND-1.md wins. The seed pipelines are Default, Quick fix and Plan first, with no check step.
**Round 2 (current behaviour).** Round 2 changed this document and round 1: migration `0004_round2.sql` (project memory, agents, suggestions, project functions); the `check` step may carry a `prompt` (an agent tests the result), `blocking: false` and `needs: [browser]`; helpers (`subagents`) are any agent in the `agents` table or built in, not a fixed pair; built-in roles and helpers live in code (`internal/agents`), the model list in `internal/catalog`, project functions in `internal/actions`; protocol revision 3 with `MinRevision = 2` (a revision 2 worker keeps working but is never given a step that needs revision 3); `projects.instructions` is shown as **Rules**; the React Flow diagram is gone. Sections "Round 2" under 3, 5, 6, 7 and 8 below summarise it; ROUND-2.md has the details.
**The disk of a whole worker, memory and tokens by model (protocol revision 13, migration `0018_worker_disk.sql`).** The cache report also lists what each kind takes on the whole worker (`mirrors`, `steps`, `logs`, `containers`, `images`, `build_cache`), the dashboard clears a kind from the worker page (section 6.4a, 6.6), the heartbeat may carry the file cache inside the free memory, and a run's usage is split by model and by kind of token (section 6.6, 7.3). All additive; `MinRevision` stays 2.

**Worker cache and the browser (current behaviour).** Protocol revision 8 and migration `0014_worker_cache.sql`: the worker reports what it keeps (git mirrors and kept step folders) and the dashboard can clear it from Project, Settings, Cache (section 6.4a, 6.6). The browser: every step that runs an agent (plan, agent of any file mode, reviewer, a check with a prompt) is given the browser image and the browser rules (`needs` gets `browser` in the assignment) whenever the worker that takes it has the `browser` capability (the browser image exists), unless its pipeline step says `browser: false` (`Step.Browser`, `omitempty`; `true` is normalised to absent, so old stored copies mean on). Project functions keep no automatic browser. `needs: [browser]` ("Only on a worker with a browser" under Tools) still means only a worker with a browser takes the step; `browser: false` together with it is a validation error on `browser`. Screenshots are uploaded by every such step, and refused for a plan or reviewer that says `browser: false`. The first `farm-node setup` without questions turns the browser on too, unless `--no-browser` or an own runner image.
**Services (revision 9, migration `0015`; revision 10 adds project secrets in the Compose text)** are described in section 3 "Services", section 6.4d and `docs/WORKER.md`.

**Round 3 (current behaviour).** Round 3 changed this document and the two before it, and wins on conflict: no step of a pipeline is locked, approval and pull request are optional; a step may name its `component`; components and helpers have a kind, a model for Claude and one for Codex, and enforced rights (`files`, `receives`, `asks`); the texts the farm adds to prompts are editable (`internal/texts`); pipelines, agents and texts can be downloaded and loaded as files (`internal/farmfiles`); protocol revision 4; migration `0005_round3.sql`. Sections "Round 3" below summarise it. Round 2's word "role" is "component" now.
Words: dashboard text says **worker**; the binary is `farm-node`; the code package is `node`. The brand in the UI is **Farm**.

## 1. Decision

Build stages 1-3 of the plan completely, plus the scheduling part of stage 4 (slots, whole-worker reservation, `needs`, pause, `on_node_lost`). The result is one real path: task, queue, worker pulls, agent in a container, checks, separate reviewer, human approval, pushed branch and PR.

Stack: one Go server binary with an embedded React SPA, on Postgres. One Go worker binary, `farm-node`, drives Docker.

**Rationale**
- Stage 3's "done when" ("from task to PR without a terminal") is the first point where the product is useful.
- Slots, leases and lost-node handling belong to the queue's core and are expensive to retrofit, so they go in now.
- Developer accounts, visual testing, memory and the visual pipeline editor are separable, so they wait.

### 1.1 In scope
- Server: first-admin setup, login, projects, repositories by URL, encrypted secrets, pipelines, tasks, queue and dispatcher, leases, logs, diffs, approval, PR creation on github.com, SSE.
- Dashboard: Setup, Login, Control room, New task, Task, Projects, New project, Project settings, Worker, Pipelines, "Connect worker" dialog.
- Worker: `farm-node` for Linux and macOS, amd64 and arm64. Windows runs the Linux build inside WSL2 with the same install command.
- Harnesses: `claude`, `codex`, `script` (any executable; used for tests).
- Instructions: installer, `setup` wizard, `doctor`, README, docs.

### 1.2 Deferred
Rule: **a deferred feature is absent from the UI and CLI. No disabled buttons, no "coming soon", no sample data.** All of these are listed in `docs/ROADMAP.md`.

| Deferred | What v1 does instead |
|---|---|
| GitHub App, repo picker, "Connect GitHub" | Repository URL + access token (fine-grained PAT). The form links to instructions |
| Developer role, invites, People section | One admin account |
| More than one repository per task | A project has many repositories; a task picks exactly one |
| Visual test, `browser`/`desktop` environments, screenshots | The YAML validator rejects `visual_test`: "not supported in this version" |
| Memory, facts, skills, MCP, knowledge repo | One "Project instructions" text field, added to every agent and reviewer prompt |
| Agent suggests setup/test commands | The user types them; helper text says so |
| Drag-and-drop pipeline editor, "Save as new pipeline" | Read-only diagram + YAML editor with validation; per-task step edits on New task |
| Claude/Codex weekly limit % | The columns show real sign-in state, plus "Limit reached, resets in 2 h" after a limit error |
| Own harness | The `script` harness is the extension point. A local model and OpenCode are built (see ROADMAP) |
| Native Windows `.exe`, no-container mode | WSL2 |
| Egress allowlist, app/DB side containers, project Dockerfile | Open outbound network (disclosed); `runner.image` override per worker |
| Attachments, editing a queued task, notifications | Queued action is `Open`; the tab title shows "(2) Farm" when tasks need you |
| Server-side retention, money limits | Documented manual cleanup |

### 1.3 Rulings on contradictions in the plan
- Exhausted rounds means task `failed` (mockup), not `needs_human`. The user can still send it back.
- Worker statuses are the mock's four plus `Paused`.
- Pipeline segments show all steps, including Pull request.
- Default pipeline reviews with `claude`, not `codex`, so one sign-in is enough to start. Users can switch it per task or in YAML.
- CLI language is English, like the dashboard.

## 2. Stack

| Area | Choice | Reason |
|---|---|---|
| Module | `backend/`, module `agent-farm`, Go 1.26, `cmd/server` + `cmd/farm-node` | Reference layout; one shared protocol package |
| HTTP | stdlib `net/http` ServeMux, `slog`, env config with `FromLookup` + `Secret` | House pattern |
| DB | Postgres 17, `pgx/v5`, `goose` embedded migrations, hand SQL in `internal/store` | Plan + house pattern |
| Frontend | **React 19**, TypeScript, Vite, `react-router`, `@tanstack/react-query`, `lucide-react`, `@fontsource-variable/geist` and `geist-mono` | Deviation from the Preact/Vue repos: React was chosen in round 0 for React Flow; round 2 removed React Flow, React stays |
| Styling | Plain CSS with custom properties in `src/styles/` | House pattern; the mock gives exact tokens |
| Live updates | SSE, one stream of "something changed" hints; the client refetches | One-way feed, trivial to recover |
| Human auth | Email + password (argon2id), session cookie | Document gives no mechanism |
| Node auth | One-time token exchanged for a bearer node key | Document |
| Worker CLI | `cobra`; `modernc.org/sqlite` for `state.db`; the `docker` CLI via `os/exec`, not the SDK | Good help and typo hints; SQLite is required; the CLI follows Docker contexts |
| YAML | `go.yaml.in/yaml/v3` (maintained yaml.v3 fork). If unavailable, `gopkg.in/yaml.v3` | |
| Packaging | One distroless image with the server, SPA and the four `farm-node` binaries in `/downloads` | The worker installs from the farm itself; nothing has to be published |

No dependency beyond this table without asking the orchestrator.

### 2.1 Server configuration
| Variable | Default | Meaning |
|---|---|---|
| `PUBLIC_URL` | required | Address workers and browsers use. `https`, or `http` for localhost only. No path, query or user name. The server writes it the way a browser sends it in `Origin` (lowercase scheme and host, no `:443` or `:80`, no trailing slash) |
| `DATABASE_URL` | required | Postgres DSN |
| `MASTER_KEY` | required | base64, 32 bytes. Encrypts secrets. Kept out of the DB; losing it loses the secrets |
| `DATA_DIR` | `/data` | logs and patches |
| `LISTEN_ADDR` | `:8080` | |
| `ADMIN_SETUP_TOKEN` | random, logged at start | needed on the first-admin screen |
| `TRUST_FORWARDED_FOR` | `false` | `true` makes the client address for login limits the last `X-Forwarded-For` entry (the one your own reverse proxy appends). Leave it off unless a proxy you control is the only way in |
| `NODE_BINARIES_DIR` | `/downloads` | served at `/dl/` |
| `SLOT_CPUS` / `SLOT_MEMORY_MB` | `2` / `4096` | farm-wide slot size. The memory is the least a slot gets: a worker with more shares it between its slots (`stepMemoryMB` in `internal/dispatch/claim.go`: Docker memory minus one eighth, at least 1 GB, divided by the slots, minus the step's services) |
| `LEASE_SECONDS` | `60` | shortened in tests |
| `COMMIT_AUTHOR_NAME` / `COMMIT_AUTHOR_EMAIL` | `Agent Farm` / `agent-farm@localhost` | author of pushed commits |
| `GITHUB_API_URL` | `https://api.github.com` | overridden in tests |
| `LOG_LEVEL` | `info` | |

Subcommands: `server` (serve), `server healthcheck`, `server reset-password <email>`.

## 3. Data model

One initial migration, `0001_init.sql`. All ids are `bigint generated always as identity`; all times are `timestamptz` from the server clock. Task ids are the numbers people see.

| Table | Columns (beyond `id`, `created_at`) |
|---|---|
| `users` | `email` unique (lowercased), `name`, `password_hash`, `role` ('admin') |
| `sessions` | `token_hash` pk, `user_id`, `expires_at`, `last_seen_at` |
| `projects` | `name` unique, `color`, `instructions`, `setup_command`, `test_command`, `all_workers` bool, `default_pipeline_id`, `max_tasks` (3), `time_limit_s` (28800, at most 259200), `on_node_lost` ('ask'), `archived_at` |
| `project_workers` | `project_id`, `worker_id` (used when `all_workers` is false) |
| `repositories` | `project_id`, `name`, `url`, `provider` (`github`,`git`,`local`), `base_branch`, `token_enc` bytea null. Unique (`project_id`,`url`) |
| `secrets` | `project_id`, `name`, `value_enc`, `updated_at`. Unique (`project_id`,`name`) |
| `secret_log` | `at`, `project_id`, `secret_name`, `task_id`, `step_id`, `attempt`, `worker_id` |
| `pipelines` | `name` unique, `yaml` (as typed, source of truth), `version` int, `updated_at` |
| `worker_tokens` | `token_hash`, `expires_at` (1 h), `used_at`, `worker_id` |
| `workers` | `name` unique, `key_hash`, `revoked_at`, `paused` (dashboard pause), `last_seen_at`, `state`, `info` jsonb (hello), `heartbeat` jsonb (last), `problems` jsonb (each with server-set `since`) |
| `tasks` | `project_id`, `repository_id`, `created_by`, `title`, `description`, `done_when`, `worker_id` null (pin), `on_node_lost`, `time_limit_s`, `pipeline_name`, `pipeline` jsonb (**full copy**), `status`, `human_reason`, `failure_code`, `failure_message`, `current_step_id`, `base_sha`, `patch_path`, `patch_sha256`, `additions`, `deletions`, `tests_changed` bool, `approve_at` (not used any more), `branch`, `head_sha`, `pr_url`, `started_at`, `finished_at`, `updated_at` |
| `steps` | `task_id`, `position`, `key`, `type`, `name`, `status`, `attempt` int (0 until first queued), `loops_used`, `slots` int (**-1 = whole worker**), `queued_at`, `worker_id`, `lease_expires_at`, `reserved_worker_id`, `phase`. Unique (`task_id`,`key`) |
| `step_runs` | `step_id`, `attempt`, `worker_id`, `status`, `started_at`, `finished_at`, `duration_s`, `exit_code`, `reason_code`, `message`, `review` jsonb, `question`, `answer`, `peak_ram_mb`, `usage` jsonb, `patch_path`, `patch_sha256`, `log_path`, `log_size`, `log_truncated`. Unique (`step_id`,`attempt`) |
| `task_notes` | `task_id`, `kind` (`send_back`,`answer`,`check_failed`,`review`,`retry`,`restart`), `step_key`, `body` (feedback for the next prompt; `retry` is the failure a retry follows, `restart` the message the user gave when the task started again, `''` allowed, migration `0017_retry_notes.sql`) |
| `task_events` | `task_id`, `at`, `status`, `step_key`, `text` (timeline and 12-hour sparkline) |

### Round 2 additions (migration `0004_round2.sql`)

The only existing rows that change are the built-in pipelines nobody edited: the same steps, one field per line. No constraint on an existing table changes.

| Table or column | Meaning |
|---|---|
| `projects.suggest_facts` (default true), `projects.facts_instructions` ('' = built-in text) | The project's default of the "Suggest facts" switch and the editable request text |
| `tasks.suggest_facts` (default false), `tasks.action` ('' = normal task) | Whether the last Code step is asked for facts; the project function a task runs |
| `project_skills.offer`, `source_path`, `source_task_id` | An offered skill is listed in every step's prompt; an unchanged import (`source_path`) is a readable copy |
| `project_facts` | Short facts of a project, with `task_id` (null = written by the user) and a `russian` full-text column |
| `task_summaries` | One per finished task: `title`, `body`, `in_prompts` (only work a person approved), `hidden` (removed by the user; kept so it is not built again) |
| `project_files` | Read-only copies of the repository's own rules files, unique per (project, path) |
| `agents` | Only what a user changed or added; `project_id` null = the farm. Lookup: project row, farm row, built-in |
| `proposals` | Suggestions: `kind` (`fact`, `rules`, `repo_rules`, `skill`, `agent`, `setup_script`), `body`, `meta`, `path`, `note`, `updates_id`, `status` (`proposed`, `approved`, `rejected`) |

The `russian` text search configuration stems Cyrillic with the Russian stemmer and Latin words with the English one, and needs no extension. Finished tasks get their summary from `flow.BackfillSummaries` at the first start (idempotent).

### Round 3 additions (migration `0005_round3.sql`)

No task, step, run, project, fact, skill, secret or worker row changes. Untouched built-in pipelines get a `description` line, and an existing farm gets the pipeline Research once.

| Table or column | Meaning |
|---|---|
| `agents.kind` (`component`, `helper`), `step_type` | What the agent is, and for an added component what it works as (`plan`, `agent`, `reviewer`, `check`) |
| `agents.codex_model`, `codex_effort` | The pair for Codex; `model` and `effort` are the pair for Claude |
| `agents.files` (`read`, `scratch`, `keep`), `receives` (NULL = inherited, `{}` = only the task), `asks` (`never`, `once`, `unless_planned`) | What a component may do |
| `project_agents_off` | Agents switched off in one project |
| `shared_texts` | Only the texts the user changed, by key; the built-in ones are in `internal/texts` |
| `step_runs.files`, `may_ask` | What the step was allowed when it was handed out. `''` and NULL = started before round 3: the usual values of the step type count |

A row of `agents` holds only what differs: an empty field means "as the level below" (project, farm, built-in, then the usual value of the step type). `agents.Resolve` puts the levels together.

Files: `DATA_DIR/tasks/<task>/<step>-<attempt>.log` and `<step>-<attempt>-<sha256>.diff`. A patch is named by its content, so a file never changes under the name the database holds; a patch stored by an earlier version keeps its old name `<step>-<attempt>.diff`, and the path in `patch_path` is whatever was written. Every read of a patch (worker download, dashboard diff and download, the prompt) is checked against `patch_sha256`; a missing or changed file is an error that names the problem, never an empty patch. `PUT .../patch` records the patch under the run lock after the body was read, and only while the attempt is still current (409 `stale_attempt` otherwise); the body has 10 minutes.
Encryption: AES-256-GCM, random nonce, AAD `secret:<project_id>:<name>` or `repo:<project_id>:<url>`.
Seed at first start: pipelines `Default`, `Quick fix`, `Plan first` and `Research`.

### Worker cache (migration `0014_worker_cache.sql`, protocol revision 8)
`worker_cache(worker_id PK, report jsonb, reported_at)` holds the latest cache report of each worker; `cache_clears(id, worker_id, project_id, mirrors jsonb, steps jsonb, created_at)` holds the clears that the worker has not acknowledged yet. A clear is stored when the dashboard asks and removed only when a report of that worker names its id, so it survives a restart of the server and waits for an offline worker.

### Worker disk (migration `0018_worker_disk.sql`, protocol revision 13)
`cache_clears.project_id` is nullable and `kind text NOT NULL DEFAULT ''` is added; a check says exactly one of the two is set (a clear of a project, as before, or a clear of a kind on the whole worker), and a partial unique index allows one open clear per worker and kind. Down deletes the kind clears and puts `NOT NULL` back. `worker_cache.report` gains `storage` (`[{kind,bytes,count}]`, cleaned on arrival: known kinds only, one each, sizes clamped to 1 PiB). No table for usage: `step_runs.usage` (jsonb) gains `models`.

### Commit authors and pull request text (migration `0016_commit_authors.sql`, no protocol change)
`commit_authors(id, created_at, name, email, UNIQUE(name,email))`. `tasks` gains `commit_author_id` (FK, `ON DELETE SET NULL`: a deleted profile means the farm's own author), and `pr_title`, `pr_body`, `commit_message` (`''` = the server writes it; a task counts as edited when `pr_title` is not empty). `Q.SaveTask` never writes these columns, so a later save of the task cannot bring back an old value; `SetPRText` and `SetCommitAuthor` write them.

Text rules (`internal/flow/prtext.go`, `internal/redact`):
- **Title:** the title of the report file of the newest agent step that kept changes, else the task title; one line, at most 256 characters.
- **Body:** `## Task` (task title unless the description starts with it, description, `Done when: ...`), then `## Summary` of the report when it has one, then `Created by Agent Farm (task #N).`. No Decisions, Checks, Not done, Details or other part of the report, and no link: `PUBLIC_URL` is an address. A project function puts only its title in the task part.
- **Commit message:** title, an empty line, body. Body and commit message are clipped to 60000 characters (GitHub refuses 65536).
- **Redaction:** `redact.Clean(text, Known)` returns the text with each match replaced by `[removed]` and the sorted kinds found (`secret`, `login`, `address`, `email`, `token`, `password`), never values. It is idempotent. `Known` comes from the hook `Flow.KnownFor` (set in `api.New`, `api/prknown.go`; nil in tests = patterns only): project secrets (decrypted), secrets and logins/hosts of the project's services and of the worker services it switched on, the repository token, the git account token and user name, and the host of `PUBLIC_URL`. A value that cannot be decrypted fails the call. Known secrets (at least 6 characters) are hidden in every form the log masker hides (`masker.TextWith`); logins and addresses are whole words of at least 3 characters, except generic ones (`postgres`, `root`, `localhost`, ...). Patterns: private keys, token shapes (`ghp_`, `github_pat_`, `glpat-`, `sk-`, `AKIA`, `xox?-`, JWT, `Bearer`), `password|token|secret|api_key` assignments (after `=` always; after `:` only a value with a digit or symbol), URLs with a user name or password, URLs whose host is an IP, has no dot or ends in `.local .lan .internal .home.arpa .test`, those host names, IPv4 (not `127.0.0.1`, `0.0.0.0`), IPv6, and email addresses (not `git@host`, not `pkg@v1.2.3`). Best effort.
- **Use:** at claim (`dispatch/claim.go`, inside the transaction that locks the task) and in `ProcessOpenPR`: the stored edit, else the written text, both cleaned again. The branch name `farm/task-<id>-<slug>` is made from the cleaned title (`Flow.BranchFor`). The commit author is the chosen profile, else `COMMIT_AUTHOR_NAME` / `COMMIT_AUTHOR_EMAIL`.
- **Editing:** allowed while the task is not `canceled` or `completed` and the `pull_request` step is `pending`, `queued` or `error` (a failed step, so Retry uses the edit). Check and write are one flow transaction that locks the task, like Approve and the claim. `SendBack` clears the text and keeps the author; Retry keeps both. A text with something redact would remove is refused (400, field names the kind, never the value).

### Retry notes, log times (migration `0017_retry_notes.sql`, protocol revision 12)
`task_notes.kind` also accepts `restart` (Down deletes those rows and puts the old check back). A log gets a small file next to it, `DATA_DIR/tasks/<task>/<step>-<attempt>.times`: one line `<byte offset> <unix seconds>` per accepted log chunk, at most one per second, the offset being that of the stored log file (what the log route counts, so a log cut at 50 MB stops getting lines and keeps the old ones). A failure to write it never fails the upload; an older log has none.

### Services (migration `0015_services.sql`, protocol revision 9)
A service is something an agent may use, owned by a project or by a worker (exactly one). Two types: `external` (already running; the farm only passes its address and login as variables) and `started` (the worker starts it next to the step, from a Compose text).

| Table | Meaning |
|---|---|
| `services` | `project_id` or `worker_id`, `name` (unique per owner, `^[a-z][a-z0-9-]{0,31}$`), `type`, `kind`, `note`, `fields` jsonb (`[{key,env,secret,value}]`, `value` is `''` for a secret), `compose` text |
| `service_secrets` | `service_id`, `key` (the field), `value_enc` sealed with AAD `service:<service_id>:<key>`. Reads go to `secret_log` under the variable name |
| `project_worker_services` | `project_id`, `name`: the worker service names a project switched on |

Rules (package `internal/dispatch`, `services.go`, one resolver for the eligibility, the claim, the secrets call and the prompt; `internal/compose` parses the Compose subset):
- Who gets them: `agent` and `check` steps of normal tasks (also a check with a script only). Not `plan`, `reviewer`, `pull_request` or a project function.
- Scope: a project's own services always apply to it. A worker's apply only when the project switched the **name** on; each worker then uses its own values.
- Collisions are never resolved silently. A duplicate name in one owner, or one variable twice in one service, is a 400 on save. At run time these are a problem text: a project service and a switched-on worker service with one name; one variable set twice (also against the step's project secrets); one container name twice; more than 8 containers.
- Eligibility, in this order, after `stepNeedsUpdate`: a worker below revision 9 gets `update_required` (first case of `minRevision`); a problem gives `missing_service` ("mac-mini has no service crm-db. Add it on the worker's page or switch it off in the project."). The task waits; it does not fail. `missing_service` is in `structural`, so the preview says "No worker can run ...".
- Assignment (revision 9, last fields): `env` (non-secret values), `services` (typed `protocol.Service` list, the worker re-validates it with `compose.Validate` and runs `docker run`). The names of secret fields are added to `secrets`; their values come through `POST /api/steps/{id}/secrets`, which resolves again for this worker and this project and logs each read.
- Project secrets in the Compose text (revision 10, no migration): a value of `environment` or `x-farm-env` may hold `${NAME}`, a project secret (`pipeline.SecretNamePattern`, not `protocol.ReservedSecretName`; `${FARM_PASSWORD}` stays the password of the step, `$$` a literal `$`, any other `$` an error). `compose.Parse`, `Validate` and `Expand` read it the same way; `compose.Refs`/`SecretRefs` list the names. Only names travel, never values. Names that only services use go in `Assignment.ServiceSecrets` (never nil); the worker does not set them as step variables. A name that the step also receives (`secrets`) stays in `secrets`. The secrets call hands over `Secrets` and `ServiceSecrets` of this task's project only and logs each read. A referenced name the project lacks gives `missing_service` ("A service needs the secret X, which this project does not have. Add it to the project's secrets."), also in the project's Services card `problems` (own and switched-on worker services). Such a step needs revision 10 (`RevisionServiceSecrets`, the first case of `minRevision`, resolved for the worker); other service steps still need 9.
- Prompt: shared text `services` (placeholder `{services}`, group "The start", after the skills). One line per service; a secret is named, its value is never shown. The preview shows a project's services in full and a worker's as "(from the worker)".
- Limits: 20 services per owner, 20 fields, value 16 KB, note 500 characters, Compose text 16 KB, 8 containers per step, secret at least 4 characters. Variable names follow `pipeline.SecretNamePattern` and may not be `protocol.ReservedServiceEnv`.
- A removed worker takes its services with it (`DELETE /api/workers/{id}`): workers are revoked, not deleted, so the foreign key does not do it.

## 4. Pipeline YAML

**Round 3.** Two new keys: `description` (one line, at most 200 characters) and `component` of a step. The rules about approval and pull request below are gone: a pipeline needs one step that does work, at most one `pull_request` with an `agent` step before it, and a `goto` that does not cross it. `Parse` is strict; `Read` gives the spec of every readable text with all errors; `ApplySpec` writes also a spec that breaks a rule; `Warnings` never block. Every error names line, step and field. Names of components and helpers are checked against the database by `flow.AgentProblems`. The full list of keys is in the FAQ (`web-ui/src/faq/03-pipelines.md`).

```yaml
name: Default
on_node_lost: ask            # ask | wait | retry; the project or task may override
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, run: "make test", on_fail: {goto: code, max: 3}}   # round 1: a script of its own; the built-in pipelines have no check step
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
```
`Quick fix` is the same without `review`.

- Step fields: `id`, `type`, `name`, `profile`, `prompt`, `run`, `slots` (integer >= 1, or `all`; default 1), `needs` (list), `secrets` (list), `on_fail` (check only), `on_reject` (reviewer only).
- Default display names: Code, Tests, Review, Approve, Pull request.
- Validation: strict decoding, unknown keys rejected, every error has a line number.
  - ids match `^[a-z][a-z0-9_-]{0,31}$` and are unique
  - at least one `agent`; `agent` and `reviewer` need `profile`
  - exactly one `approval` directly followed by exactly one `pull_request`, which is last
  - `goto` names an earlier `agent` step; `max` is 1-10
  - `visual_test`, `skill`, `output`, `when`, `project`, `nodes` give a specific message saying where that is set or that this version does not support it
- JSON form (`Spec`), used by the API and `tasks.pipeline`: `{"name","on_node_lost","steps":[{"id","type","name","profile","prompt","run","slots","needs":[],"secrets":[],"on_fail":{"goto","max"}|null}]}`. `on_reject` is normalised into `on_fail`; whole worker is `slots:-1`.

## 5. State machine

Task: `queued`, `running`, `needs_human`, `completed`, `failed`, `canceled`.
Step: the plan's `queued`, `running`, `passed`, `rejected`, `error`, `lost`, plus `pending` (its turn has not come).
Task status mirrors the current step: queued step means `queued`, running step means `running`.

All transitions live in one package, `internal/flow`, each in one DB transaction that also writes `task_events`; SSE hints go out after commit.

| Event | Effect |
|---|---|
| Task created | All steps `pending`; first step `queued`, attempt 1 |
| Claimed | Step `running`, worker and lease set, `step_runs` row created |
| Result `passed` | Next step `queued`. If next is `approval`: task `needs_human`/`approval`, no slot held |
| Agent `passed`, cumulative patch empty | Step `error`; task `failed`/`no_changes`: "The agent finished without changing any files" |
| Result `rejected`, `loops_used < max` | `loops_used`+1; feedback saved to `task_notes`; target and all steps up to this one reset to `pending`; target `queued`, attempt+1 |
| Result `rejected`, limit reached or no `on_fail` | Task `failed`/`round_limit`: "Tests failed 4 times, agent stopped" |
| Result `error` | Task `failed` with the reason code |
| Result `question` | Task `needs_human`/`question` |
| Result `released` (limit, sign-in, draining) | Same step `queued`, attempt+1; not counted as a round |
| Answer | Note saved; same step `queued`, attempt+1, with the work so far |
| Approve | Passes `approval` and queues the next step in the same transaction. No waiting time, no undo |
| Send back (from `approval`, or `failed` with `round_limit`, `blocked`, `no_changes` or `push_failed`) | Note saved, all `loops_used` = 0, first `agent` step `queued`, later steps `pending` |
| Retry (a `failed` task whatever the code, a `canceled` one, a task whose step is `lost`) | One transaction. `from` (default: the step the task stands at; any step from after the last passed `pull_request` up to the current one, never later, so nothing can run behind an approval that was not given) is queued with attempt+1, the steps after it that are not `pending` become `pending`, every `loops_used` = 0. Patch, `base_sha`, reports, notes and branch stay. Notes: `retry` with the failure for the step that failed (and, when `from` is another step, for `from` with the failed step's name in front) and always a `restart` note for `from` with the user's message. A changed `pipeline` (same steps, ids, types and order; checked like task creation) replaces the task's own copy, never the saved pipeline, and the step names and slots follow it. A larger `time_limit_s` may be given; a task whose used run time is at or over its limit is refused without one. The edited pull request text is cleared when an agent step before the current one is redone. A just canceled step whose worker (revision 12) still lists it in its heartbeat and has no patch yet is waited for for up to 60 s (409 `wrong_state`) |
| Cancel | Task `canceled`; a running step is stopped through the next heartbeat. A worker of revision 12 then sends the changes of the stopped agent step (`PUT patch` is accepted for a `canceled` run of that worker while the task is `canceled`, its attempt is still the step's, it ended less than 15 minutes ago, no patch is stored yet and the body is not empty), which become the task's changes (timeline: "The changes made so far were kept: +A -D") |
| Result `error` of an agent step that keeps changes | The patch the worker sent (timeout, out of memory, harness failed, stopped on the worker) is adopted as the task's changes before the step fails. An empty, missing or unusable patch never replaces the changes the task has |
| Remaining time <= 0 | Task `failed`/`time_limit` |

- `max` counts returns to code. A check runs at most `max+1` times. UI: "Round {loops_used+1} of {max+1}".
- Time limit counts only run time (sum of attempt durations), not waiting. The remainder goes to the worker as `timeout_s`.

### Round 2 transitions

| Event | Effect |
|---|---|
| Task completed | A summary is built (`task_summaries`); `in_prompts` only if a person approved the changes |
| Check with a prompt, result `rejected` (verdict `changes`, or script failed) | As a failed check: back to Code with the tester's remarks (or the script's output) when `on_fail` allows it |
| Check with `blocking: false`, result `rejected` | The problem is recorded, the step counts as `passed` and the task goes on. `found_problems` is true on the step and shown to the reviewer and on the approval line |
| Result with `proposals` | Validated, limited and stored as `proposed`; a new list replaces the open ones of that task; cancel deletes them |
| Approve or reject a suggestion | One transaction under the flow lock. Allowed only when the task is `completed` or waiting for approval; 409 `already_decided`; 404 if a retry replaced it |
| Project function agent `passed` | Completes on any report or any accepted suggestion, otherwise fails "The agent finished without a report or suggestions."; never asks questions |
| Step needs revision 3 and the worker has 2 | Not eligible: `update_required` ("`<worker>` must be updated to run this step.") |

### Round 3 transitions

What follows a step that has ended well is one function, `Tx.advance` in `flow/advance.go`. A new task starts through it too.

| Event | Effect |
|---|---|
| No step follows | Task `completed` |
| The next step is `pull_request` and the task has no code changes | Step `skipped`, "Pull request skipped: there are no code changes to push", then on to the step after it |
| Any other next step | `queued`; an `approval` waits for the user. Several plans and approvals are allowed |
| Agent `passed`, run `files` = `keep`, with changes | The patch is adopted, then `advance` |
| Agent `passed`, `keep`, no changes | With a report file, no earlier changes and no open loop: the steps up to the next `agent` or `plan` are skipped, but not an approval that has such a step after it: the task waits there for the user. So nothing ever runs behind an approval nobody gave. The last message counts as a report only when nothing later works on changes. Otherwise `failed`/`no_changes` |
| Agent `passed`, `read` or `scratch` | A patch is ignored. With a report or a last message `advance`, nothing is skipped; without one `failed`/`no_report` |
| Approve | "Approved, Code starts": the text names the step that really comes next |
| Send back | To the step `backTarget` finds: from an approval, check or review the first `agent` step since the approval before it, else the first `plan` step since then, else the nearest of both before; from a completed task the last `agent` step, else the last `plan` step. Never at or before a pull request that passed. No target: not offered |
| Component gone or of another type at claim time | `failed`/`component_missing`; Retry works after it is added again |
| Question from a step with `may_ask` = false | The task is blocked, as for any question that is not allowed |

A completed task says what came of it: "Pull request opened", "Branch pushed", "Changes ready, not pushed" (download the patch), "Report ready, no code changes" or "All steps passed".

**Rights of a step** come from its component and are checked twice:

| `files` | Server | Worker |
|---|---|---|
| `read` | `workspace: read`, no setup script and none of its secrets, `PUT .../patch` refused, a patch in the result ignored | Read-only mount, no setup script, no patch |
| `scratch` | Setup script and its secrets, patch refused | Writable, setup script, no patch |
| `keep` (type `agent` only) | As Code | As Code |

`receives` decides which parts the prompt has (remarks of a check or review that has passed since are left out of later steps); `asks` whether the prompt offers a question. A verdict of a reviewer with `scratch` follows the strict rule of the tester.

### 5.1 Leases and lost workers
- A heartbeat that lists a step with its current attempt sets `lease_expires_at = now + LEASE_SECONDS`. That is the only renewal, so "worker gone" and "worker forgot the step" are one case.
- The sweeper runs every 5 s and handles `running` steps with an expired lease:
  - `started` was never received: silently requeue with attempt+1.
  - otherwise mark `lost`, then apply the policy. `ask`: task `needs_human`/`worker_lost`. `wait`: stay `lost`, text "Waiting for windows to come back". `retry`: requeue with attempt+1. A worker that was **removed** is never waited for: `wait` becomes `needs_human`/`worker_lost` (also for a step that was already lost and waiting when the worker is removed), `POST .../worker-lost` with `wait` is refused with 409 `wrong_state`, and the dashboard leaves "Wait for worker" out.
  - `started` not received within `flow.PrepareLimit` (45 minutes after the step was handed out) although the worker keeps its lease alive: the run ends `error`/`setup_failed` ("The worker did not finish preparing the step in 45 min ..."), the task fails and the worker is told to stop at its next heartbeat. The limit is generous because the first use of OpenCode builds an image, which can take several minutes.
- An attempt is **stale** if its number differs from `steps.attempt`, or the step is not `running` or `lost`. Stale calls get 409 `stale_attempt`.
- A `lost` step whose attempt is still current is revived by its worker's heartbeat or result.
- At startup the server extends every running lease by one full period, so a server restart does not mark all steps lost.
- `pull_request` after the push: lease cleared, `phase='open_pr'`, finished by a server background job that also resumes at startup.

### 5.1a Model machines per step (migration `0007_model_hold.sql`, protocol revision 5)

A step may carry `worker: <name>` (any step type; wins over the task's worker) and, if it runs an agent, `machine: <model machine>` with `model: <name>` (profile `""`, `opencode`, `claude` or `codex`; no helpers; `effort` empty or a level of `pipeline.Efforts`). `flow.CheckSpec` checks the names at task start as field errors: the worker exists and the project uses it; the machine exists; the model is in the machine's list; the effort is one the machine's report lists for the model (`LLMReportRequest.EffortsOf`; a report without the field, or without the model, refuses nothing). Protocol revision 6: `LLMLoaded.efforts` and `LLMInstalled.efforts` (null = not known, `[]` = none; Ollama from `/api/show` `thinking.values`, Strata low/medium/high, other servers `[]`), `dto.LLMModelEntry.efforts`, `AssignmentLocal.effort`; a machine step with an effort needs `RevisionMachineEffort` (6). Contract: `.agent-context/machine-steps-plan.md`.

- `llm_nodes.models` (jsonb, ordered unique names, at most 50) is the list pipelines may use; `PUT /api/llm-nodes/{id}/models`. State per name (`dto.LLMModel*`) comes from the last report (`dispatch.ModelState`).
- `llm_nodes.model_contexts` (jsonb object, model name -> tokens, migration 0009) is the context length a pipeline asks for when the farm loads that model on the machine; a name without a key is the server's own choice. `PUT /api/llm-nodes/{id}/model-context` `{model, context|null}` (1024 to 1048576; 400 `invalid` with `fields.context` or `fields.model`); `PUT .../models` drops the keys of names that leave the list. `LLMNode.models[].context` and `can.context` carry it to the dashboard; `can.context` is true only when the server kind can load AND the last report has `can_context` (a farm-llm older than the field never sends it, so such a machine is offered no select and is never sent a context). Protocol additions: `LLMReportRequest.can_context`, `LLMLoaded.asked_context` (the context asked at the load, when the host or the program says it), `LLMCommand.context` (omitempty); `llm_nodes.command` keeps `context` of a load. A load with a context needs `can_context` (`ErrLLMNoContext`, 400 `fields.context`). The dispatcher (`MachineCode`) asks for a reload when the model is ready but not with the saved context: the asked context is compared when the report has it, else the loaded one, and a context nobody says is accepted; a finished load command of this model with this context is believed whatever is loaded (the host may load less), so the farm never loops. "Server's choice" never forces a reload.
- The hold: `llm_nodes.held_by_task`, `held_since`, `held_used_at`, `held_command_id`. When a task's first machine step is about to be claimed, `Claim` takes EVERY machine its pipeline names, all or none (`Q.HoldLLMNodes`): the rows are locked one by one in id order (`SELECT ... FOR UPDATE`), read again under the locks and updated only if none is held by another task. The claim runs under the global flow lock, and a manual load takes only a row lock and checks the hold under it, so a person's command cannot slip in between.
- `dispatch.MachineCode` is pure (the candidate carries the machines): `machine_busy` ("<m> is in use by task #N", for any machine of the pipeline), `machine_offline`, `model_loading` ("Loading X on <m>"), `model_unavailable` (not in the list, not installed, an OpenAI-compatible server that cannot switch, sharing off, needs a key, host not running). It runs after the worker checks and the slot check, so a load is asked for only when a worker could start the step. The claim then holds the machines and asks for `load` with `keep=false` (kind of the machine must be able to load); `held_command_id` is that command. A failed or expired load fails the step with the machine's own words; a finished load that does not show up in the report within 30 s fails it too (no load loop). The task's failure releases the hold.
- The assignment gets `local` `{endpoint, model, context, harness}`: the share URL without `/v1`, the id the share serves (`api_model_id`), the loaded entry's context (0 = unknown) and the program. A worker needs no profile, sign-in or command for it. `minRevision` is 5 for such a step.
- Release: the task ends or waits for an approval (`flow.saveTask` hook, so every path is covered), the Release button (`POST /api/llm-nodes/{id}/release`), or 30 minutes with no step of the task running (`held_used_at` is refreshed at each assignment and result; swept by `Sweep`). A review or check loop keeps the hold and only switches the model. An offline machine or a lost worker keeps it. A manual load or unload while held is 409 `llm_in_use` ("<m> is in use by task #N. Release it first.").
- `dto.LLMNode` carries `models`, `held_by` and `waiting` (the queued tasks whose next step needs the machine, in queue order). The `llm_node` event is published when the hold, the model list or the queue changes.

### 5.2 Dispatcher
Runs inside `POST /api/node/claim`, in one transaction that first takes `pg_advisory_xact_lock`. Queue order: `task.created_at`, then step position.

For each queued step:
1. Skip if not eligible: project allows the worker; task pin matches; `needs` is a subset of capabilities; profile exists with status `ready` and is under its `max_concurrent`; total slots suffice; an unstarted task fits the project's `max_tasks` (active = started and `queued` or `running`).
2. Fits in free slots: lease it and return.
3. Does not fit: if no live worker holds the reservation, or this worker does, set `reserved_worker_id` and **return nothing**, so smaller tasks cannot overtake. If another live worker holds it, continue.

- Implicit need: `local_repos` for `file://` repositories. A paused worker, or one with a blocking problem, gets nothing.
- One function, `eligibility(worker, step) -> code`, serves the dispatcher, the New task preview and the "why is this queued" text.
- Codes: `ok, offline, paused, not_allowed, not_selected, missing_capability, no_profile, sign_in_required, limit_reached, too_small, needs_attention, busy, reserved, project_limit, profile_busy`, and for a step on a model machine `machine_offline, machine_busy, model_loading, model_unavailable` (see 5.1a). A step's `worker` replaces the task's pin (`not_selected`, "This step runs on W"); a step with a `machine` skips the profile checks.

**Round 3: revisions.** `Eligibility` compares the worker's revision with what the step needs: a project function 3; a component whose `files` value is not the usual one of its type 4; a check with a prompt 3; everything else 2. `Claim` resolves the agents once per project, hands the step out with `files` and `may_ask` stored in its run, and builds the prompt from the same values. A step that is too new for a worker does not hold up the steps behind it: the claim reads the queue in pages of 200 steps, with three queries for a page, until a step fits or the queue ends. There is no upper bound.

**Model of a step.** `step.model`, else the component's model for the program of the worker's profile. `step.effort`, else the component's effort if the model supports it, else the model's own. For Claude and Codex the assignment always names both, so `model:` in a worker's `config.yaml` has no effect there.

## 6. HTTP API

- JSON, snake_case. Timestamps RFC 3339 UTC.
- Errors: `{"error":"code","message":"what happened and what to do","fields":{"name":"..."}}`. Statuses: 400 `invalid`, 401 `unauthorized`, 404 `not_found`, 409 (state conflicts), 413, 426 `upgrade_required`, 429 `rate_limited`.
- Unknown `/api/` paths return JSON 404.
- **Auth split:** `/api/node/*` and `/api/steps/*` accept only a node key. Everything else accepts only a session. `/api/node/register` takes the one-time token. `/api/session`, `/api/setup`, `/api/login`, `/healthz`, `/install.sh`, `/dl/*` are public.

### 6.1 Session
| Call | Request | Response |
|---|---|---|
| `GET /api/session` | | `{"state":"setup"\|"signed_out"\|"signed_in","user":{"id","email","name"}\|null,"public_url","version"}` |
| `POST /api/setup` | `{"setup_code","email","name","password"}` | 201 as above + cookie. 409 once an admin exists |
| `POST /api/login` / `POST /api/logout` | `{"email","password"}` / none | 200 / 204 |
| `POST /api/account/password` | `{"current","new"}` | 204, other sessions ended |

Cookie `farm_session`: HttpOnly, SameSite=Strict, Secure when `PUBLIC_URL` is https, 30 days sliding; only the hash is stored. Password min 10 characters. Sign-in, setup and password change are limited per client address plus email (10/min) and per address (30/min); at most 4 argon2 hashes run at once (a request waiting over 3 s gets 429 "server is busy"). Behind a proxy, set `TRUST_FORWARDED_FOR=true`, otherwise all clients share one address. Non-GET requests must have an `Origin` equal to `PUBLIC_URL`.

### 6.2 Overview and tasks
`GET /api/overview`
```json
{"counters":{"needs_human":{"count":2,"since":"...","series":[0,0,1,1,1,2,2,2,2,2,2,2]},
             "failed":{}, "running":{}, "queued":{}},
 "alerts":[{"id":"3f2a9c1d5e7b4a60","read":false,"code":"low_disk","severity":"error","title":"Low disk space","detail":"office-linux, 6 GB left",
            "fix":"farm-node clean","worker_id":3,"since":"..."}]}
```
`id` is a hash that stays the same while the same alert persists and changes when it goes away and comes back: for a worker problem the worker, the code, the message without its changing numbers (and without a " and resets in ..." tail) and its `since` (kept per problem, not per code); for `worker_offline` the worker and its last-seen time; for `worker_update_required` the worker's and the server's protocol revision; for `text_outdated` the text key and its change time. `read` says the user marked it. `POST /api/alerts/read` `{"ids":[...]}` (1 to 500 ids of 1 to 64 characters; 422 otherwise; unknown ids are stored too) marks them, answers 204 and sends a `worker` event with id 0 so open dashboards refetch; the table is `read_alerts` (migration `0013_read_alerts.sql`). The alerts list holds read ones too, the dashboard shows unread ones by default. The problems `local_model_unreachable` and `local_model_not_loaded` are left out of `alerts` and of `Worker.problems`: a local model that does not answer or is not loaded is normal (a model machine holds one model at a time) and shows as Offline on the profile; `local_model_missing` and every other code stay. Dispatch is not changed by this. All four counters have the same shape. `since` is the oldest task (latest for `failed`), or null. `series` is 12 hourly samples from `task_events`.

`GET /api/tasks?status=&project_id=&worker_id=&q=&sort=newest|oldest&limit=8&offset=0`
returns `{"items":[TaskRow],"total":31,"status_counts":{"all","needs_human","failed","running","queued","completed","canceled"}}`. Counts follow the project filter only. The UI's "Done" chip is `completed`.
```json
TaskRow = {"id":127,"title":"...","subtitle":"Round 2 of 3","project":{"id","name","color"},
  "status":"running","human_reason":null,"failure_code":null,
  "stage_label":"Tests, running","segments":["passed","running","pending","pending","pending"],
  "additions":214,"deletions":38,"worker":{"id","name"},"pr_url":null,"branch":null,"updated_at":"...",
  "started_at":null,"finished_at":null,"run_time_s":840}
```
`started_at` is when the first step began (null: never), `finished_at` when the task ended, `run_time_s` the time agents and scripts worked on it (what the time limit counts; one query for the whole page). `segments` values: `passed, running, waiting, failed, pending`. `waiting` (amber) means the current step needs the user.

`GET /api/tasks/{id}` is TaskRow plus:
```json
{"description":"...","done_when":"","repository":{"id","name","url","provider","base_branch"},"base_sha":"...",
 "pipeline_name":"Default","pipeline":Spec,"on_node_lost":"ask","time_limit_s":7200,
 "worker_pin":null,"queue_reason":"windows is free, the step starts in a moment","failure_message":null,
 "question":null,"patch_sha256":"...","tests_changed":true,"tokens":{"input":0,"output":0},
 "steps":[{"id":456,"key":"code","type":"agent","name":"Code","profile":"claude","status":"passed","attempt":2,
   "loops_used":0,"phase":null,"idle_s":null,
   "runs":[{"attempt":1,"worker":{"id","name"},"status":"passed","started_at","finished_at","duration_s":300,
     "exit_code":0,"reason_code":null,"message":null,"review":{"verdict":"ok","remarks":""},
     "question":null,"answer":null,"log_size":18233,"log_truncated":false}]}],
 "events":[{"at","status","step_key","text"}],
 "actions":["approve","send_back","cancel"]}
```
`actions` is computed by the server: `approve, send_back, answer, retry, wait_for_worker, retry_elsewhere, cancel`. **The UI shows exactly these.** `retry` is offered for every `failed` task (also at the round limit, after `send_back`, and with the time used up: the window asks for a larger limit) and every `canceled` task that has a step to start from, not in an archived project. TaskDetail also has `retry_from` (the step keys `from` may name, in step order; empty when there is no retry), `commit_author_id`, and `retry_messages` (`[{"at","text"}]`, the non-empty messages of earlier restarts, oldest first). `run_time_s` is in TaskRow.

| Call | Request | Notes |
|---|---|---|
| `POST /api/tasks` | `{"project_id","repository_id","base_branch","description","done_when","pipeline_name","pipeline":Spec,"worker_id":null,"on_node_lost","time_limit_s"}` | 201 TaskDetail. Title = first line, max 80 characters |
| `POST /api/tasks/preview` | `{"project_id","repository_id","pipeline","worker_id"}` | see below |
| `POST /api/tasks/{id}/approve` | `{"patch_sha256","step"}` | 409 `diff_changed` if the diff is no longer the one shown; 409 `wrong_state` if `step` (the key of the approval shown, may be empty) is not the approval the task waits at, so a double click passes one approval only |
| `.../retry` | optional `{"from":"plan","text":"...","pipeline":Spec,"time_limit_s":14400}`; every field optional, an empty body is the plain retry | Allowed for a `failed` task (every code), a `canceled` one, or a task whose step is `lost`; else 409 `wrong_state`; also 409 in an archived project and while a just canceled worker still saves its work (see section 5). 400 `invalid` with `fields.from` (unknown step, or one that is not in `retry_from`), `text` (over 20000 characters), `time_limit_s` (not above the used run time, over 72 hours, or the limit is used up and none is given), `pipeline` (another step list, or a project function) or `steps.<id>.<field>` (a setting task creation would refuse). Answer: TaskDetail |
| `.../cancel` | none | |
| `.../send-back`, `.../answer` | `{"text"}` | text required |
| `.../worker-lost` | `{"action":"wait"\|"retry"}` | `wait` for a removed worker: 409 `wrong_state`. The dashboard uses `.../retry` for "Retry on another worker"; this route stays for API users |
| `GET .../diff` | | `{"base_sha","patch_sha256","files":[{"path","old_path","status","additions","deletions","is_test","binary","patch","truncated"}]}`; max 500 KB per file |
| `GET .../steps/{step_id}/log?attempt=&offset=` | | `text/plain`; headers `X-Log-Size`, `X-Log-Complete` |
| `GET .../steps/{step_id}/log-times?attempt=&offset=` | | `{"times":[[0,1767139200],[5120,1767139203]]}`: pairs of a byte offset in the stored log and unix seconds, ascending; from that byte on the log was written at about that time. The first pair is the last one at or before `offset`, then all after it. `[]` for a log without times (an older one) |

Actions return the new TaskDetail, or 409 `wrong_state`.

Preview response:
`{"state":"starts_now"|"will_queue"|"blocked","text":"First step runs on build-server.","blocked_steps":[{"step_id":"review","text":"No worker can run Review"}],"workers":[{"id","name","code":"ok","text":"Free now"}]}`

`is_test` heuristic: `_test.go`, `.test.`, `.spec.`, `test_*.py`, or a `test|tests|__tests__|e2e` path segment.

### 6.3 Projects, secrets, pipelines
| Call | Notes |
|---|---|
| `GET /api/projects`, `GET/PATCH /api/projects/{id}`, `POST /api/projects` | `{"id","name","color","instructions","setup_command","test_command","all_workers","worker_ids":[],"default_pipeline_id","max_tasks","time_limit_s","on_node_lost","repositories":[{"id","name","url","provider","base_branch","has_token"}],"secrets":[{"name","updated_at"}],"active_tasks"}`. POST also takes `repositories:[{"url","base_branch","token"}]` and `secrets:[{"name","value"}]` |
| `DELETE /api/projects/{id}` | Archives. 409 `has_active_tasks` |
| `POST /api/projects/{id}/repositories`, `PATCH/DELETE .../repositories/{rid}` | `{"url","base_branch","token"}`; tokens are write-only |
| `POST /api/repositories/check` | `{"url","token"}` gives `{"ok","provider","branches":[],"default_branch","message"}` through git smart-HTTP `info/refs`, 10 s timeout. `file://` gives `ok:true` and "The worker checks this path when a task starts" |
| `PUT/DELETE /api/projects/{id}/secrets/{NAME}` | `{"value"}`, min 4 characters; name `^[A-Z][A-Z0-9_]{0,63}$`; never returned |
| `GET /api/projects/{id}/secret-log` | last 200 rows |
| `GET/POST /api/pipelines`, `GET/PUT/DELETE /api/pipelines/{id}` | `{"id","name","yaml","version","spec":Spec,"updated_at"}`. PUT takes `{"yaml","version"}`; 409 `version_conflict`. A project's default cannot be deleted |
| `POST /api/pipelines/validate` | `{"yaml"}` gives `{"ok","errors":[{"line","message"}],"spec"}` |

Repository URLs: `https://` (or `http://`) and `file://`. SSH is rejected: "Use the https address. SSH keys are not used by the farm." Credentials inside a URL are rejected.

### 6.4 Workers
| Call | Notes |
|---|---|
| `GET /api/workers`, `GET /api/workers/{id}` | `{"id","name","status":"working"\|"idle"\|"paused"\|"needs_attention"\|"offline","status_text","last_seen_at","paused_by":"dashboard"\|"machine"\|null,"slots_total","slots_used","os","arch","cores","ram_total_mb","ram_free_mb","ram_cache_mb"(null when the worker cannot tell),"disk_free_mb","node_version","capabilities":[],"profiles":[{"name","harness","model","version","auth":"api_key"\|"subscription"\|"none","status":"ready"\|"sign_in_required"\|"limit_reached","available_at"}],"problems":[{"code","message","fix","blocking","since"}],"running":[{"task_id","title","step_name","phase","slots","running_s","idle_s"}]}` |
| `PATCH /api/workers/{id}` | `{"name"}` |
| `POST /api/workers/{id}/pause` and `/resume` | |
| `DELETE /api/workers/{id}` | Revokes the key; running steps become `lost` at once and follow the policy |
| `POST /api/worker-tokens` | 201 `{"id","token":"reg_...","expires_at","command"}`; the token is shown once |
| `GET /api/worker-tokens/{id}` | `{"status":"waiting"\|"used"\|"expired","worker":{"id","name"}\|null}`; the dialog waits on it |

### 6.4a Round 2 routes (session, same origin rules)

| Route | Meaning |
|---|---|
| `GET /api/models` | The model catalogue and alias rows |
| `GET /api/agents`, `GET /api/projects/{id}/agents`; `PUT` and `DELETE` on `.../agents/{name}` | Resolved agents; create or change a helper or role text; reset or delete. 409 `in_use` names the pipelines that use a farm helper |
| `GET /api/projects/{id}/memory?q=&facts_offset=&tasks_offset=` | Rules, facts, task summaries and file copies, with search |
| `POST /api/projects/{id}/facts`; `PUT`, `DELETE .../facts/{fid}`; `DELETE .../summaries/{task}`, `.../files/{fid}` | Notes and removals |
| `GET /api/projects/{id}/proposals`; `POST /api/projects/{id}/proposals/import {ids}` | Open suggestions; approve unchanged imports (`repo_rules`, `skill` with a path) together |
| `POST /api/proposals/{id}/approve {body?, name?}`, `/reject` | Decide one suggestion; the edited text is what is saved |
| `GET /api/projects/{id}/actions`, `POST .../actions/{action}` | Project functions; starting one creates a task (201) |
| `GET /api/workers/{id}/storage`, `POST /api/workers/{id}/storage/clear {kinds:[...]}` | The disk of the whole worker from its latest report (revision 13): `{"items":[{"kind","bytes","count","pending"}],"bytes","online","update_required","docker_measured","reported_at"}`. `items` has the kinds that were measured, in the order `mirrors, steps, logs, containers, images, build_cache` (a kind Docker could not answer for is absent; count 0 is measured and empty); `docker_measured` is false when none of the three Docker kinds is there. The POST stores one clear per kind (a repeated click changes nothing) and answers with the same shape. An empty or unknown kind is 400 `invalid` with `fields.kinds`; an unknown or removed worker 404; a worker that has not said hello, or is below revision 13, 409 `worker_update_required`. An offline worker keeps the clear. Session and origin rules as the other worker routes; the page is told through the `worker` event |
| `GET /api/projects/{id}/cache`, `POST .../cache/clear {worker_id?}` | What the project takes on each worker that serves it (`mirror_bytes`, `step_bytes`, `pending`, `online`, `update_required`; workers with nothing are left out) and a clear for one worker or, with no `worker_id`, for every worker that holds something (404 for a worker the project does not use). Session and origin rules as the other project routes; a repeated click while a clear is open changes nothing. The page is told through the `project` and `worker` events |
| `POST /api/prompts/preview` | The prompt a step would get, in parts (`PromptPart.source`: rules, task, memory, skills, step, role, farm), built by the same function as the claim |
| `POST /api/pipelines/edit {yaml, spec}` | Changes only the wanted step's fields in the YAML; 422 `cannot_edit` when the YAML is too unusual |
| `POST /api/pipelines/validate` | The answer gains `ranges` (the YAML lines of each step) |
| `PUT /api/projects/{id}/skills/{name}` | Gains `offer` |

New error codes: `in_use`, `already_decided`, `already_running` (409), `cannot_edit` (422). `Worker` gains `outdated` (revision at least `MinRevision` but below `Revision`) and `update_command`. `StepDetail` gains `blocking` and `found_problems`; `TaskDetail` gains `action`, `suggest_facts` and `proposals`.

### 6.4b Round 3 routes (session, same origin rules)

| Route | Meaning |
|---|---|
| `GET /api/agents`, `GET /api/projects/{id}/agents`; `PUT`, `DELETE` on `.../agents/{name}` | Components and helpers with every value, their file (`md`), `changed`, `used_by`, `changed_in`. An empty field in `PUT` = as the level below. Deleting a farm agent removes its project versions; 409 `in_use` names the pipelines |
| `PUT /api/projects/{id}/agents/{name}/enabled` | Switch an agent off or on in one project |
| `POST /api/agents/convert` | Form to file or file to form, with errors by line and field; saves nothing |
| `GET /api/texts`, `PUT`, `DELETE /api/texts/{key}` | Shared texts; 400 when a word the farm needs is missing; `DELETE` = reset |
| `POST /api/pipelines/validate`, `/edit` | Gain `warnings`; the spec comes with every readable text |
| `POST /api/prompts/preview` | Gains `draft` (a component that is not saved), `model`, `effort` |
| `GET /api/tasks/{id}/patch` | The changes as `task-12.patch`; 404 when there are none |
| `POST /api/projects/{id}/actions/{action}` | Gains `worker_id` |
| `GET /api/farm-files` | The farm as a ZIP |
| `POST /api/farm-files/check`, `/check-repository` | Compare a ZIP or a repository with the farm; changes nothing. Problems in files come as 200 with `errors`; an archive that is unusable as a whole is a 400 |
| `POST /api/farm-files/apply` | Applies the chosen items in one transaction; 409 `farm_changed` when the farm is not the one that was compared |

A pipeline sent as JSON that breaks rules gets 400 with `fields` such as `steps.code.secrets`. New codes: `farm_changed`; failures `component_missing`, `no_report`; alert `text_outdated`.

### 6.4c LLM nodes (migration `0006_llm_nodes.sql`)

Machine runs (migration 0008, table `machine_runs`): the load of a model on a model machine for a task step, shown as `machine_runs` of `StepDetail` before the run of the same attempt; see docs/WORKER.md, Model machine: silence, Strata jobs, machine runs.

A machine that only serves a model (a Windows, Linux or macOS PC with Strata, Ollama or any OpenAI-compatible server) runs `farm-llm`, not a worker. The report names the server by `host_kind` (`strata`, `ollama`, `openai`) and its state by `host` (`ok`, `not_running`, `unexpected`, `needs_key`); `protocol.LLMCaps(kind)` says what a kind can do (installed list, load, unload, memory) and the dashboard shows it as `can`. Contract: `.agent-context/model-servers-plan.md`. Contract and decisions: `.agent-context/llm-node-plan.md`. Table `llm_nodes` (id, name, token hash and expiry, key hash, `revoked_at`, `last_seen_at`, `info`, `report`, `command` as jsonb, `last_command_id`). Token prefix `lreg_`, key `flk_`; the worker API and the LLM API reject each other's keys.

| Route | Meaning |
|---|---|
| `POST /api/llm/register`, `POST /api/llm/report` (node key) | Register with the token; report every 5 s: `host` and `host_kind`, VRAM and RAM (null when unsaid), loaded and installed models, share state, the state of the last command. The answer carries the next command (`load` with `keep`, or `unload`) at most once. Offline after 20 s |
| `GET/PATCH/DELETE /api/llm-nodes[/{id}]`, `POST /api/llm-tokens`, `GET /api/llm-tokens/{id}` (session) | List, rename, remove (revokes the key), create a token and watch it |
| `POST /api/llm-nodes/{id}/load` `{model, keep}`, `POST /api/llm-nodes/{id}/unload` `{model}` | 202 with the node. 409 `llm_offline` or `llm_busy` (one active command: pending, running, done or failed; pending expires after 60 s); 400 `model_not_installed` (load: not in the last report or not ready), 400 `model_not_loaded` (unload); 400 `invalid` when the node's server kind cannot load or unload (OpenAI-compatible servers) |
| `PUT /api/llm-nodes/{id}/models` `{models: []}` | The names added by hand to the machine's models (`LLMNode.models` is the union of the machine's loaded and installed-and-ready models and these; each entry has `saved`, `disk_gb`, `install`, `install_note`), in order; 200 with the node; 400 `invalid` with `fields.models` for a name that does not match `pipeline.MachineModelPattern`, a repeated name or more than 50 |
| `PUT /api/llm-nodes/{id}/model-context` `{model, context}` | Saves the context length (tokens, 1024 to 1048576; null = the server's choice) a pipeline asks for when the farm loads this model of the list; 200 with the node; 400 `invalid` with `fields.context` or `fields.model` (not in the list) |
| `POST /api/llm-nodes/{id}/release` | Lets go of the task's hold (no body); 200 with the node, also when it was free |
| `GET /install-llm.ps1`, `/dl/farm-llm-windows-amd64.exe` | Public installer and program, with its line in `SHA256SUMS` |

While a task holds a machine, load and unload answer 409 `llm_in_use`. Migration `0009_model_contexts.sql` adds `model_contexts`. Migration `0007_model_hold.sql` adds `models`, `held_by_task` (references tasks, `ON DELETE SET NULL`), `held_since`, `held_used_at`, `held_command_id`; no existing row changes.

Event `llm_node` `{id}`. A worker profile whose pinned model is not in the server's `/v1/models` becomes `model_missing` (eligibility `model_missing`). Requests to the model never pass through the farm or the node.

### 6.4d Services (session, same origin rules)

| Route | Meaning |
|---|---|
| `GET /api/projects/{id}/services` | `{own: Service[], from_workers: [{name,type,kind,note,workers:[{id,name}],on}], problems: string[]}`. `from_workers` lists the names of the workers the project may use, plus a switched-on name that no such worker has (empty `workers`) so it can be switched off. `problems` is what would make a step wait, for every such worker |
| `POST /api/projects/{id}/services`, `PUT .../services/{sid}` | `ServiceInput`; 201 / 200 with the `Service`. `{sid}` must belong to `{id}`, else 404. `type` cannot change. An empty `value` on a secret keeps the saved one of the same `key`. 400 `invalid` with `fields`: `name`, `type`, `kind`, `note`, `compose` (one problem per line, `Line N: ...`), `fields`, `fields.N.key`, `fields.N.env`, `fields.N.value` |
| `DELETE /api/projects/{id}/services/{sid}` | 204 |
| `PUT /api/projects/{id}/worker-services` | `{names: []}` replaces the switched-on names; a new name that no worker has is a 400 `fields.names`; answers with `ProjectServices` |
| `GET/POST /api/workers/{id}/services`, `PUT/DELETE .../services/{sid}` | The same for a worker; `GET` is a bare array and `used_by` lists the projects that switched the name on and may use the worker. Renaming moves the switched-on names in the same transaction when no other worker has the old name |
| `GET /api/service-presets` | Bare array `[{id,title,name,compose}]`: Postgres, MySQL, Redis |

A secret's `value` is always `""` in answers; `has_value` says one is saved. A saved secret is never shown again: a field that stops being secret needs its value typed again.

### 6.4e Commit authors and pull request text (session, same origin rules)

| Route | Meaning |
|---|---|
| `GET /api/commit-authors` | `{bot: {name, email}, authors: [{id, name, email}]}`; `bot` is `COMMIT_AUTHOR_NAME` / `COMMIT_AUTHOR_EMAIL` |
| `POST /api/commit-authors` | `{name, email}`; 201 with the author. 400 `invalid` with `fields.name` (1 to 100 characters, at least one letter or digit, no control characters, no `<` `>`) or `fields.email` (basic shape, at most 254, no spaces or `<` `>`), or a duplicate |
| `DELETE /api/commit-authors/{id}` | 204; tasks that used it have no author then |
| `POST /api/tasks` | gains optional `commit_author_id` (unknown id: 400 `fields.commit_author_id`) |
| `GET /api/tasks/{id}/pr-text` | `{title, body, commit_message, edited, editable, author_id, has_pull_request, removed: kinds}`. 404 when the pipeline has no `pull_request` step. `has_pull_request` is false for a plain git or local repository (only the commit message is used) |
| `PUT /api/tasks/{id}/pr-text` | `{author_id: id\|null, text: null\|{title, body, commit_message}}`; `text` null changes the author only. `author_id` null or absent means the farm's own author (the call sets the author every time, it does not keep the old one). Title 1 to 256 characters on one line, body at most 60000, commit message 1 to 60000, no NUL. 400 with `fields.title`/`body`/`commit_message`/`author_id`; 409 `wrong_state` when not editable |
| `DELETE /api/tasks/{id}/pr-text` | back to the written text; the author stays |

The three text calls answer with the `PRText`. Each change writes a timeline line and a `task` event.

### 6.5 Live updates
`GET /api/events` is SSE with a comment ping every 20 s. Events are hints; the client invalidates queries.
- `task` `{"id":127}`; `worker` `{"id":3}`; `project` `{"id":1}`; `pipeline` `{"id":1}`
- `log` `{"task_id":127,"step_id":456,"attempt":2,"size":18233}`: fetch the log from your own offset
- After a reconnect the client refetches everything. If disconnected for over 5 s, show the banner "Connection lost. This page is as of 14:32."

### 6.6 Worker protocol
Headers: `Authorization: Bearer fnk_...`, `X-Farm-Protocol: 1`. A mismatch gives 426 with the reinstall command. The node sends durations, never dates.

**`POST /api/node/register`** `{"token","name","os","arch","node_version"}` returns 201 `{"worker_id","name","node_key":"fnk_..."}`. 401 `token_expired` or `token_used`. A duplicate name gets `-2`.

**`POST /api/node/hello`** at start and on change:
```json
{"os":"linux","arch":"arm64","node_version":"0.1.0","cores":8,"ram_total_mb":16000,"slots":2,
 "capabilities":["docker","local_repos"],
 "profiles":[{"name":"claude","harness":"claude","model":"","version":"2.1.x","auth":"api_key",
              "status":"ready","available_in_s":null,"max_concurrent":2}]}
```
Response: `{"worker_id","name","slot_cpus":2,"slot_memory_mb":4096,"heartbeat_s":10,"claim_interval_s":3,"lease_s":60}`

**`POST /api/node/heartbeat`** every 10 s:
```json
{"state":"ready","uptime_s":21600,"ram_free_mb":9200,"ram_cache_mb":5200,"disk_free_mb":62400,
 "steps":[{"step_id":456,"attempt":1,"phase":"agent","slots":2,"running_s":1080,"idle_s":9}],
 "problems":[{"code":"docker_down","message":"Docker is not running","fix":"Start Docker Desktop","blocking":true}]}
```
`state`: `ready|paused|draining`. `phase`: `prepare|agent|check|upload`.
Response: `{"paused":false,"stop":[{"step_id":456,"attempt":1,"reason":"canceled"|"stale"}]}`. On `stop` the node kills the container, deletes the folder and sends no result; for the reason `canceled` an agent step that keeps changes first sends them with `PUT patch` (revision 12, see below).

*Instructions (protocol revision 7, migration `0010_worker_instructions.sql`, table `worker_instructions`).* The answer also carries `"instructions":[{"id":7,"kind":"add_local"|"remove_local"|"clear_limit","name":"local-qwen3-30b","endpoint":"http://192.0.2.10:1234","model":"qwen3-30b-a3b","context":32768}]` (never null; `endpoint`, `model` and `context` are empty for a remove), and the request may carry `"instruction_results":[{"id":7,"state":"done"|"failed","message":""}]` (omitted when empty). The dashboard creates them: `POST /api/workers/{id}/local-models` `{machine_id, model}` (202 with the worker; 400 `fields.model|machine`; 409 `worker_update_required` for a worker below revision 7 or one that has not said hello), `DELETE /api/workers/{id}/local-models/{profile}` (a local OpenCode profile of that worker; 404 otherwise) and `DELETE /api/workers/{id}/instructions/{instruction}` (cancel one the worker has not been given yet; one that was sent is not cancelled, 404). States: `pending` (not given yet, e.g. the worker is offline), `sent` (given in a heartbeat answer; given again in every answer until the result arrives; failed with "The worker did not answer in time." after 30 minutes; a `done` that arrives later still counts), `done`, `failed`, `canceled`; a newer request for the same profile cancels the open one. The share address is the machine's report (`share.url` without `/v1`) and the id is the one the loaded entry has on the share (for Ollama and OpenAI-compatible servers the model name); the context is the one saved for the model, else the loaded one. `Worker.instructions`, `Worker.can_install` and `ProfileInfo.machine` (from the newest finished add of that profile) show them. `clear_limit` (migration `0012_instruction_clear_limit.sql`) is created by `POST /api/tasks/{id}/try-again` (200 `{asked, need_update}`; 404 when no worker of the project holds a limit), carries only `name`, and the farm also sets the profile ready in its stored hello. What the worker may do with an instruction is in docs/SECURITY.md and docs/WORKER.md.

*Cache (protocol revision 8, `MinRevision` stays 2).* The request may carry `"cache":{"mirrors":[{"name":"<16 hex>.git","bytes":0}],"steps":[{"step_id":456,"bytes":0}],"cleared":[3]}`: sent only after the start, after a step ended (at most every 30 s), after a clear or a clean, and at the latest every 10 minutes, never from the heartbeat itself (the worker walks its disk in the background). It holds the git mirrors by folder name and the kept (not running) step folders by step id, no repository URL; the server computes the name of each repository of a project with `protocol.MirrorName(url)` (first 8 bytes of the SHA-256 of the URL as sent in the assignment, hex, `.git`; the worker names its folders with the same function). The server cuts the lists (200 mirrors, 1000 steps) and drops names that are not mirror names. The answer carries `"cache_clears":[{"id":3,"mirrors":["<name>.git"],"steps":[456]}]` for a worker of revision 8 or newer, every open clear in every answer until a report names its id in `cleared`. The worker checks a name against `^[0-9a-f]{16}\.git$`, takes a step folder only by listing `work/` and matching `step-<id>-<attempt>`, never follows a link, never removes a mirror a step holds (`gitx.Hold`, from before the fetch until the clones are made) or the folder of a step that runs, and does a clear it has finished (ids kept in `state.db`) not a second time. A mirror in use keeps the clear open until the next heartbeat after the step let go.

**`POST /api/node/claim`** `{}` every 3 s while slots are free. Response `{"assignment":Assignment|null,"idle_reason":"no_work"|"paused"|"needs_attention"|"reserved"|"no_match","reserved_for":128}`.
```json
Assignment = {"step_id":456,"attempt":1,"task_id":127,"task_title":"...","project":"payments",
 "step":{"key":"code","type":"agent","name":"Code"},"profile":"claude","slots":1,
 "limits":{"cpus":2,"memory_mb":4096},"timeout_s":7200,
 "repo":{"url":"...","base_branch":"main","base_sha":null,"needs_credential":true},
 "has_patch":false,"setup_command":"make deps","run":"","prompt":"...","secrets":["STRIPE_TEST_KEY"],
 "push":null}
```
For `pull_request`: `"push":{"branch":"farm/task-127-card-limits","message":"...","author_name","author_email"}`.

All step calls take `?attempt=N`; the server checks this node holds that attempt.

| Call | Body and response |
|---|---|
| `POST /api/steps/{id}/started` | `{"base_sha":"..."}`, 204. Stored on the task if unset |
| `POST /api/steps/{id}/secrets` | Response `{"secrets":{"NAME":"value"},"git":{"username","password"}\|null}`. Only while running; every name goes to `secret_log`; `Cache-Control: no-store` |
| `GET /api/steps/{id}/patch` | Current cumulative patch (raw) |
| `PUT /api/steps/{id}/patch` | Raw, max 20 MB; returns `{"sha256"}` |
| `POST /api/steps/{id}/logs?offset=K` | Raw, max 256 KB; returns `{"next_offset"}`. Wrong offset: 409 `{"error":"offset_mismatch","next_offset"}`. Over 50 MB: accept, drop, set `log_truncated` |
| `POST /api/steps/{id}/result` | below; 200 `{}`; a repeat of an accepted result is also 200 |

```json
{"outcome":"passed|rejected|error|question|released","reason_code":null,"message":null,
 "exit_code":0,"duration_s":300,"peak_ram_mb":900,"log_size":18233,
 "usage":{"input_tokens":0,"output_tokens":0,"cost_usd":0.0},
 "patch":{"sha256":"...","additions":10,"deletions":2},
 "review":{"verdict":"ok|changes","remarks":"..."},"question":null,"push":{"branch":"...","head_sha":"..."}}
```
**Round 3 (revision 4).** The assignment gains `workspace` (`read`, `scratch`, `keep`; `""` from an old server = by step type as before) and `helper_files` (`{"name","body"}`, written as they are: `agents.json` for Claude; `<name>.toml` for Codex is built and tested but not sent, `agents.CodexHelpers`). `protocol.Version` stays 1 and `MinRevision` 2.

**Revision 5.** The assignment gains `local` (null when unused, last field): `{"endpoint","model","context","harness"}` for a step that runs on a model machine. The worker runs that harness against the endpoint with no profile of its own and builds the OpenCode image on first use if it is missing. `RevisionMachine = 5`: an older worker is never given such a step.

**Revision 13.** Three additive things. (1) The disk of the whole worker: `cache.storage` is `[{"kind","bytes","count"}]` (kinds `mirrors, steps, logs, containers, images, build_cache`; `omitempty`) and a `cache_clears` entry may carry `"kind"` (`omitempty`; its `mirrors` and `steps` are empty). The farm sends a kind clear only to a worker of revision 13 (`RevisionStorage`): an older worker would take it for an empty clear and acknowledge it. With a kind the worker clears everything of that kind, listed when it does it, not when it reported. Measuring is only in the background scan, never in the heartbeat, and every Docker call has a timeout. `mirrors`: all mirrors; `steps`: kept folders of steps that are not active; `logs`: logs of steps that are not active (any age); the guards of a project clear apply (a mirror a step holds stays and the clear is tried again, nothing is removed when the active steps are unknown, links are never followed, only valid names). `containers`: containers and networks labelled with this worker's `farm.home` that no active step uses, by the rule of the daily clean (a running step container the worker lost track of is left alone; a running service container of a step that is not active goes); the active steps are read again after the listing; bytes from `docker ps --size`. `images`: old runner, browser and OpenCode images (the current ones, and a browser or OpenCode image in use, stay), untagged images with the label `farm.image=runner`, and the service images this worker pulled (`state.db` keeps a ref only when the worker itself pulled it: the image did not exist and the pull succeeded; a ref is dropped only when Docker says "no such image"). Removed without `-f`, so Docker refuses an image a container uses; a refusal is not retried (the clear finishes, the item stays listed). An image a step is about to use is held in the process (`container.HoldImage`, 30 minutes at most, from before the existence check) and is not removed; an image an existing container uses is not counted. `build_cache`: the Reclaimable column of the Build Cache row of `docker system df` (read at most once an hour and after a clear), cleared with `docker builder prune -a -f`; it belongs to the whole machine. Docker down during a Docker kind: the clear stays open and is tried again, heartbeats and steps go on. The server cleans the report (`flow.CleanCacheReport`). (2) `ram_cache_mb` in the heartbeat (`omitempty`, a pointer: absent is not 0): `MemAvailable - MemFree` on Linux, at least 0; the server keeps it between 0 and `ram_free_mb`. `ram_free_mb` is still `MemAvailable`. (3) `usage.models` in the result, see 7.3.

**Revision 12.** A step that keeps changes sends its patch also when it ends in an error (`timeout`, `out_of_memory`, `harness_failed`, `stopped_on_worker`; the same `PUT patch` and `result.patch` as for a pass, best effort, an empty patch is not sent, `setup_failed` sends none, the secret check of 7.2 applies; when the server does not take it the error is reported without it). When the stop reason is `canceled` the worker, after the container is dead, collects the changes the same way (at most 2 minutes), sends them with `PUT patch` and ends silently as before; a 409 or any error is only logged. `RevisionCancelPatch = 12`. An older worker sends no patch in these cases; a newer worker with an older server gets 409 and ends silently.

**Revision 11.** `effort` of the assignment also counts for a step on a local profile of the worker (before, the worker ignored it and the server sent none). Only the step's own effort is sent, never the component's. `RevisionLocalEffort = 11`: such a step with an effort is not given to an older worker (`stepNeedsUpdate`, which looks at the worker's profile); without an effort nothing changes.

Unused objects are null. `reason_code`: `setup_failed, timeout, harness_failed, no_verdict, clone_failed, patch_failed, push_failed, out_of_memory, stopped_on_worker, container_gone, usage_limit, sign_in_required, draining`.

Public: `GET /install.sh` (with `PUBLIC_URL` filled in), `GET /dl/farm-node-{linux,darwin}-{amd64,arm64}`, `GET /dl/SHA256SUMS`.

## 7. Worker

### 7.1 Files
As in the plan: `~/.farm-node/{config.yaml,node.key,state.db,work/,logs/node.log,logs/steps/,cache/git/}` plus `credentials/` (dir 0700, files 0600). `--home` or `FARM_NODE_HOME` changes the location, so several workers can run on one machine.
```yaml
server: https://farm.example.ts.net
name: build-server
slots: auto                 # auto = min(Docker CPUs / slot_cpus, Docker RAM / slot_memory), at least 1
min_free_disk_gb: 10
allow_local_repos: false    # true lets projects use file:// repositories on this machine
profiles:
  claude: {harness: claude, model: "", max_concurrent: 2}
  # demo: {harness: script, path: /abs/agent.sh}
runner: {image: ""}         # empty = image built from the bundled Dockerfile
retention: {failed_step_hours: 24, step_log_days: 7, cache_max_disk_percent: 80}
```
`state.db` is also the link between the CLI and the running worker: running steps, pause flag, stop requests, last status snapshot. The daemon polls it every second, so there is no local port.

### 7.2 Running a step
1. **Prepare (host).** Every host git call has a deadline of 30 minutes and gives up a transfer that stays under 1000 bytes a second for 3 minutes (`http.lowSpeedLimit`, `http.lowSpeedTime`); the server also ends a step that never says `started` (5.1). Fetch the repository into `cache/git` (bare mirror); clone with `--no-hardlinks` into `work/step-456-1/repo`; check out `base_sha` or the branch head; `git apply` the incoming patch. Call `started`, then `secrets` if needed.
2. **Run (container).** `docker run -d --init` with a generated `run.sh`: setup command, then the harness or check command.
   - Mounts: `/workspace` (read-only for reviewers), `/farm/in` (read-only: `prompt.md`, `assignment.json` without secrets), `/farm/out`, `/farm/home` as `HOME`.
   - Flags: `--user uid:gid`, `--cpus`, `--memory`, `--pids-limit 1024`, `--cap-drop ALL`, `--security-opt no-new-privileges`, its own network, labels `farm.home`, `farm.step`, `farm.attempt`.
   - Docker keeps the container's output in at most two files of 50 MB (`--log-driver json-file --log-opt max-size=50m --log-opt max-file=2`), so a step that prints without end cannot fill the worker disk through Docker's own log. `docker logs --follow` reads across a rotation (tested); only a replay after a restart of a step that printed more than that starts at the oldest kept bytes.
   - Env values are passed as `-e NAME` with the value in the docker client's environment, never on the command line.
3. **Stream.** Read `docker logs -f`, render to readable lines, mask, write to file, upload every 1-2 s.
4. **Collect.** Agent steps: cumulative `git diff --binary --full-index base_sha`. See 7.5 for how. The same patch is collected, best effort, when the step ends in a timeout, out of memory, a harness failure or `farm-node stop`, and, after the container is dead, when the server canceled the step (revision 12).
5. **Report, clean.** Check the patch for the step's own secret values (project secrets it was given, the repository token, the agent key and login, in the forms the masker hides, added lines only): a hit fails the step with `patch_failed` and names the secret, never its value; the same check runs before the push. Save a refreshed Codex login (also when the step is stopped or taken away, or the worker shuts down after the container ended). Upload the patch, wait for the log to be fully uploaded, send the result, remove container and network. Delete the folder on success; keep it 24 h on failure, without the copy of the Codex login and env files.

- `pull_request`: fresh clone at `base_sha`, apply the patch, commit with hooks disabled, push only to `farm/task-<id>-<slug>`. The node refuses any ref not starting with `farm/`. Force-push is allowed on that branch only, so a retry is safe. When GitHub refuses a push because it changes a workflow file, the failure text (`flow.errorText`) names the missing permission; the code stays `push_failed`.
- Server side after the push: `github` and `gitlab` find or open the pull or merge request; `git` and `local` complete with "Branch pushed". The approve button reads **Create PR** or **Push branch** accordingly.
- **Restart recovery:** the daemon reads `state.db`, finds containers by label, reads the secret values to mask from the container's environment (they may have changed on the server), replays `docker logs` from the start (rendering must be deterministic, no timestamps added) and continues uploading at the server's `next_offset`. Missing container: `error`/`container_gone`.
- Network errors retry with backoff 0.5 s to 30 s with jitter. A 401 stops the worker taking tasks and explains how to reconnect.

### 7.3 Harness adapters
```go
type Harness interface {
    Command(a protocol.Assignment, p Profile) []string // runs in the container, prompt on stdin
    Env(c Credential) map[string]string
    Render(line []byte) string                         // raw output to a readable log line
    Finish(exitCode int, tail [][]byte) Outcome         // usage, limit, sign-in, error
}
```
| Harness | Command | Credential |
|---|---|---|
| `claude` | `claude -p --output-format stream-json --verbose --permission-mode bypassPermissions --strict-mcp-config --max-turns 200 [--model M]` | `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` |
| `codex` | `codex exec --json -s danger-full-access --skip-git-repo-check -C /workspace [-m M] -` | `CODEX_API_KEY`, or `auth.json` in a per-step `CODEX_HOME` |
| `script` | the configured file, mounted read-only at `/farm/harness/agent` | none |

- File convention, the same for every harness and stated in the prompt: a question goes to `/farm/out/question.md`, then stop. A review goes to `/farm/out/review.json` as `{"verdict":"ok"|"changes","remarks":"..."}`. Missing or invalid review: `error`/`no_verdict`.
- **Usage by model (revision 13).** `Usage.models` is `[{"model","input_tokens","cache_read_tokens","cache_write_tokens","output_tokens","reasoning_tokens","cost_usd"}]` (`omitempty`); `input_tokens` there is the prompt that was NOT cached, `reasoning_tokens` a part of `output_tokens` (0 when unknown). The three old fields keep their meaning (input with the cached part), so an older server or worker and the sums stay right. Claude: the `modelUsage` map of the result event (`inputTokens`, `outputTokens`, `cacheReadInputTokens`, `cacheCreationInputTokens`, `costUSD`), which names subagents and helper models too; without it one entry from `usage` under the model of the init event. The top-level `usage` may leave subagents out (not verified), so the two are not forced to agree: the sums in `usage` are what the event says, the table uses `models`. Codex: `cached_input_tokens` is a part of `input_tokens` (uncached = input - cached, at least 0), `reasoning_output_tokens` a part of output; the events name no model, so the worker uses the model the step asked for, else the profile's (a model machine: its model). OpenCode: `tokens.input` already leaves the cache out; its `reasoning` count is **not** reported because it could not be verified whether it is inside `output`. A local model costs nothing (every cost is 0). The server keeps at most 20 models of a run (names cut at 100 bytes, a name twice is added, no negative number, sizes clamped to 1 PiB, cost between 0 and 1,000,000). The task detail (`tokens.models`, never null) adds every run of the task, retries included, by model and biggest first; a run without `models` (stored before, or sent by an older worker) is an entry under the model the run said it used with `split:false`, its `input` the whole prompt and the cache columns 0, and is never merged with the entries that have a split. `tokens.input`, `output` and `cost_usd` stay the sums the runs reported.
- Claude: read the final `result` event and treat `is_error` as failure even when `subtype` is `success`. `system/api_retry` with `rate_limit` gives `released`/`usage_limit` and the profile is `limit_reached` until the reset (60 min if unknown). `authentication_failed` gives `released`/`sign_in_required` until the next `farm-node login`.
- Prompts are built on the server by one function for all types (`internal/prompt`), as a list of parts: project rules, the shared text `start`, task and done criteria, memory, skills, the step's own instructions, the data of earlier steps (plan, reports, feedback, checks, changes), the component's text, the shared texts about files, questions, tests and helpers, then how to finish. For a reviewer the data stands after the component's text and the rules. The component's `receives` decides which data is there. A plan or agent step always gets feedback (last failure with a 200-line log tail, remarks, notes, answers); a reviewer never gets the author's log.
- **Runner image:** `farm-node` embeds a Dockerfile (Debian slim, git, Go 1.26, Node 24, Python 3, make, ripgrep, jq, pinned `@anthropic-ai/claude-code` and `@openai/codex`) and builds `agent-farm-runner:<hash>` locally in `setup`. Until it exists, the blocking problem is `runner_image_missing`.

### 7.4 Credentials and subscription terms
- `farm-node login claude|codex` stores the credential in `~/.farm-node/credentials/`. The server only learns `auth` and `status`. The tool **never** reads `~/.claude`, `~/.codex` or the Keychain.
- The API key option comes first and is marked recommended. The subscription option for Claude asks the user to run `claude setup-token` and paste the token. For Codex it runs `codex login --device-auth` in the runner image with a farm-owned `CODEX_HOME`; the refreshed `auth.json` is copied back after a step, and `max_concurrent` is forced to 1.
- **Terms risk.** Anthropic documents `setup-token` for CI and scripts. Its consumer terms, however, ban automated access other than by API key, and its legal page says third parties may not collect credentials or route other people's requests through a subscription. Whether an owner's own unattended queue is allowed is **not settled** by those texts. No OpenAI rule either way was found.
- Therefore: API key by default; choosing a subscription shows this notice and needs a typed "yes"; default subscription concurrency is 1; v1 has a single user, so nobody else's work runs on the owner's login.
- **Binding rule for later:** when a second user is added, `subscription` profiles must run only tasks created by that worker's owner, enforced in the dispatcher.

### 7.5 Security rules
1. **Host git never runs in a folder an agent has touched**: a planted `.git/config` or hook would execute on the host. The diff is made in a separate container with `--network none`, using a second pristine git directory kept outside the agent's mounts, with the workspace as work tree.
2. All host git calls use `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_TERMINAL_PROMPT=0`, `core.hooksPath=/dev/null`.
3. The git password goes through `GIT_ASKPASS` (a hidden `farm-node` mode) and an env var. It never enters a container, URL, config file or log.
4. Never mounted: `docker.sock`, the home directory, SSH keys, `node.key`, `credentials/`.
5. Harness credentials go only to containers of steps that run an agent (plan, agent, reviewer, and a check with a `prompt`), never to a script-only check. In a check with a prompt the script starts without the credential variables, which only prevents accidents: a script in the same container can still read them (`/proc`, the Codex login file). It is the same exposure as the Code step, where the setup script runs. Project secrets go only to steps that name them.
6. Files taken from `/farm/out` are untrusted: regular files only (no symlinks), size-capped.
7. The worker refuses to run as root. Plain `http` servers are refused except localhost.
8. Suggestions (round 2): the worker decodes `facts.json` and `proposals.json`, masks each text field, then cuts. Imports are opened below the clone with `os.Root` from a fixed list of paths, only for read-only steps, regular UTF-8 files up to 64 KB, no links. Nothing an agent writes reaches a later prompt before a person approves its full text.
9. The agent's credential variables found in a restarted container, and every string of 20 or more characters in a Codex `auth.json`, are added to the masker (never to the step's credentials); URL encodings are covered in both hex cases and the `encodeURI`, `encodeURIComponent` and form forms.
10. The browser (optional image `agent-farm-runner:<hash>-browser`) runs Chromium without its own sandbox under the container's limits; a page that breaks out holds that container.

**Disclosed limits** (`docs/SECURITY.md`): an agent can read everything in its container, including its own model key, so use a dedicated key with a spending cap and test keys only. Outbound network is open, including to your LAN. Masking only stops accidents. Docker keeps container env and raw output in its own storage until the container is removed. Projects on one worker share a kernel.

### 7.6 Commands
| Command | Does |
|---|---|
| `setup --server URL --token reg_... [--name] [--slots] [--agents claude,codex,opencode] [--yes] [--no-service]` | first run |
| `run` | run in the foreground |
| `status [--json]`, `logs <task> [-f]`, `doctor [--json]` | as in the plan |
| `pause`, `resume`, `stop <task>`, `clean [--yes]`, `set-server <url>` | as in the plan |
| `login <agent>`, `logout <agent>` | agent credentials; both clear the profile's usage-limit and sign-in flags |
| `service install\|uninstall\|start\|stop\|status [--print]` | background service (`enable`/`disable` alias `install`/`uninstall`); the choice is kept as `no_service` and `setup` respects it |
| `uninstall`, `version` | |

- **First run.** `install.sh` picks OS and arch, verifies SHA-256, installs to `~/.local/bin/farm-node` without sudo and, if that folder is not on `PATH`, adds one marked line to the login shell's startup file (`uninstall` removes it unless other programs remain in `~/.local/bin`), then runs `setup`, which prompts through `/dev/tty`. Steps: check Docker and git, register, choose agents, build the runner image, sign in, install the service, run `doctor`, print the next command. If a step fails, `setup` can be rerun and continues where it stopped. `install.sh` without a token only updates the program and restarts the service.
- **Service.** Linux: systemd user unit; `service install` and `service start` turn lingering on (`loginctl --no-ask-password enable-linger`), and print the `sudo` command when the system refuses. macOS: LaunchAgent. Both store the current `PATH` so `docker` is found.
- **Doctor checks:** set up, server reachable + latency, key accepted, Docker running, Docker memory vs slots, git present, runner image, disk, each profile's sign-in, service running and lingering (`service_linger`, a warning on the machine only), not root, WSL2 memory.
- **Exit codes:** 0 ok, 1 error, 2 usage, 3 needs attention, 4 server unreachable, 5 not set up.

"User-friendly" means, testably:
- Every command has a one-sentence description and at least one example in `--help`.
- Every error says what happened, then what to do, with a copyable command:
  ```
  Docker is not running.
  Start Docker Desktop, then run: farm-node doctor
  ```
- Successful commands end with the useful next command. Color marks only errors and things waiting for the user; `NO_COLOR` and non-TTY are respected.
- `clean` shows what will be freed before asking. Pausing on one side tells the other side how to resume.
- Daemon problems, `doctor` lines and dashboard alerts share one catalogue of code, message and fix.

## 8. Dashboard

Tokens, spacing, copy and components: follow `docs/research/ui-mockup.md`. Light theme only.

| Route | Content |
|---|---|
| `/setup`, `/login` | The setup code hint shows the command `docker compose logs server` |
| `/` | Control room as in the mock; the tasks come in pages (`limit`, `offset`; 10 rows, 20 on a project's page). Zero workers: "Connect your first worker", then create a project, then a task; each step checks itself off from real data |
| `/tasks/new` | Mock, minus deferred controls. Repository is a single choice. The side panel uses `preview`. The box Do not ask me questions sets `asks` of the plan and agent steps in the task's copy (it is ticked when none may ask). The select Commit author shows when the pipeline has a pull request step and a profile exists |
| `/tasks/:id` | Header with the server's `actions`; pipeline strip; tabs Diff (tests listed separately), Log (live, attempt picker), Details. Primary button named by effect; the card Pull request (title, description, commit message, author; save, reset) shows while the task waits for approval or its pull request step failed; Approve saves unsaved edits first |
| `/projects`, `/projects/new`, `/projects/:id` | Settings: Repositories, Workers, Commands, Instructions, Secrets (+ access log), Limits |
| `/workers/:id` | Slots, memory, disk, profiles, problems with fixes, running steps with "last output 9 s ago", Pause, Rename, Remove |
| `/pipelines`, `/pipelines/:id` | Round 3: a numbered list of steps, the settings of the selected step beside it and the YAML as a third pane that can be hidden; errors at their fields |
| `/projects/:id` (Overview), `/memory`, `/agents`, `/agents/:name`, `/skills`, `/settings` | Round 2: the project's tabs. Overview has "Needs you", the tasks and the project functions; Memory has suggestions, rules, facts, finished tasks and repository copies |
| `/agents`, `/agents/:name`, `/agents/new`, `/agents/texts` | Components and helpers of the farm, as a form and as a file side by side; the shared texts |
| `/pipelines/files`, `/alerts`, `/faq` | Round 3: the farm as files (download, compare, apply); every alert by worker; the FAQ, whose texts are `web-ui/src/faq/*.md` |
| `/connections` | Git accounts (`/git-accounts` redirects here) and Commit authors (add, delete) |

- **Connect worker dialog:** requirements (Linux, macOS or Windows with WSL2; Docker; Tailscale); per-OS tabs; copy button; "Works once, expires in 59 min"; then live "Waiting for the worker..." until "build-server is connected", with a link to it. The Windows tab says to open Ubuntu in WSL2.
- Claude and Codex columns: `Ready`, `Sign-in required`, `Limit reached, resets in 2 h`, `Not used`. Header note: "Agent sign-in".
- **Worker page, Memory and Disk (revision 13).** Memory is one line `1.4 GB used, 5.6 GB file cache, of 11.4 GB` (used = total - available; without `ram_cache_mb`: `1.4 GB used of 11.4 GB`; unknown free memory: `unknown of 11.4 GB`), with a help tip about the hypervisor. The **Disk** card comes after Services: a row for each kind with something in it (Repository copies, Step folders, Step logs, Old containers, Unused images, Docker build cache) with its size, count and **Clear**; empty kinds are hidden, "Nothing to clean." when Docker was measured and nothing is left, "Docker was not measured." when it was not, "Measured N ago"; a pending row says "Clearing…" or "Will clear when the worker is online"; **Clear all** when two or more rows can be cleared. Clear on the build cache, and Clear all with it, ask first (the cache belongs to the whole machine, the next image build is slower); the other rows clear at once. An older worker: "Update this worker to see its disk".
- **Task details, Tokens (revision 13).** A card with a row per model (Input, Cache read, Cache write, Output with the reasoning in small text, Cost only when some row has one) and a Total row for two or more; a row without a split shows its input sum with "cached part not recorded" and blank cache columns; a model not reported is "Model not reported". It replaces the Tokens line of the Task card.
- Row actions: approval `Review diff`; question `Answer`; worker lost `Decide`; failed `Open log`; running `Watch`; queued `Open`; done `Open PR` or `Open`.
- No output for 10 min: "No output for 12 min" in amber.
- UX rules: `J`/`K`/`Enter`, status always a word, confirmation only for deletion, one layout for every width (below 760 px the menu is a list behind a button, below 721 px a table row is a card that opens as a whole), contrast at least 4.5:1.

## 9. Repository layout
```
backend/cmd/{server,farm-node,farm-llm}/
backend/internal/protocol/   worker DTOs, codes, container paths   (shared)
backend/internal/api/dto/    dashboard DTOs                        (shared)
backend/internal/pipeline/   YAML parse, validate, Spec            (shared)
backend/internal/db/         migrations                            (shared)
backend/internal/{config,store,auth,crypt,api,nodeapi,flow,dispatch,prompt,events,github,files,webui}/   server
backend/internal/{catalog,agents,actions}/   model list, built-in components and helpers, project functions
backend/internal/{texts,farmfiles,gitlab}/   shared texts; the farm as files (round 3); GitLab client
backend/internal/{llmapi,llmnode}/   LLM node: server side (/api/llm/*), the Windows program (farm-llm)
backend/internal/winres/      version resource (name, version, publisher) of farm-llm.exe, made at build time
backend/internal/node/{cli,config,state,client,runner,container,gitx,harness,doctor,service,masker}/     worker
web-ui/src/{api,app,pages,components,ui,styles,lib,help,faq,mock}/
deploy/  scripts/  test/e2e/  docs/  Dockerfile  docker-compose.yml  Makefile  .env.example  README.md
```

## 10. Work breakdown

**Rules for every contract**
- No git commits or pushes. No publishing, external accounts, apps or repositories.
- Never run real `claude` or `codex` jobs. Never read or copy `~/.claude`, `~/.codex`, the Keychain or environment tokens.
- Do not install the background service on the development machine; use `--print`.
- `docker compose down -v` only on the throwaway e2e project name.
- Shared files are frozen after A. If one must change, stop and report to the orchestrator.
- No placeholder UI. Tests ship with the code.

Order: **A**, then **B, C, D in parallel**, then **E**, then **review**, then fixes.

### A. Foundation (serial, first)
- Owns: Go module and both `cmd` stubs, the four shared packages, `web-ui` scaffold with `src/api/types.ts` and `src/styles/tokens.css`, Makefile (`help dev build test test-db lint e2e node-dist up down`), Dockerfile, compose, `.env.example`, `.gitignore`, `CLAUDE.md` (short topic map).
- Acceptance: `make build` yields both binaries and the SPA; migrations apply to an empty Postgres 17; pipeline tests cover every rule in section 4, with line numbers; Go DTOs and TS types match section 6 field for field, checked by golden JSON fixtures in `backend/internal/protocol/testdata` and `backend/internal/api/dto/testdata`.

### B. Server
- Owns: the server packages in section 9, `cmd/server`, `install.sh` template. Must not touch `internal/node`, `web-ui`.
- Two milestones, serial: B1 `store`, `flow`, `dispatch`, `nodeapi`, `files`, `prompt`; B2 `auth`, dashboard API, `crypt`, `events`, `github`, `webui`.
- Tests against real Postgres with an injected clock: every row of the section 5 table; stale attempt; revive after lost; 20 parallel claims never exceed slots; reservation; log offsets; auth split on every route; secrets refused when the step is not running and audited when it is; GitHub client against `httptest`.
- Acceptance: a Go test acting as a worker over HTTP takes a task from creation to `completed`, including one rejected check and one rejected review.

### C. Worker
- Owns: `internal/node`, `cmd/farm-node`, runner Dockerfile. Must not touch server packages, `web-ui`.
- Tests: adapters against recorded-format fixtures; masker with secrets split across reads; a planted git hook and `core.fsmonitor` do not run on the host; push to a non-`farm/` ref refused; symlink in `/farm/out` refused; `--help` example present for all commands; golden output for `status` and `doctor`. Docker tests run when `FARM_DOCKER_TESTS=1`.
- Acceptance: against an `httptest` fake server, runs agent, check, reviewer and push steps with the `script` harness and a local bare repository; after `kill -9` and restart, a running step finishes with a complete log.

### D. Dashboard
- Owns: `web-ui` except the frozen files. Must not touch `backend`.
- Develops against a typed mock API used **only** in tests and `npm run dev:mock`; it must not be in the production bundle.
- Tests (Vitest): status, segment and action mapping, relative times, diff rendering, pipeline step editing, side-panel states, SSE reconnect banner.
- Acceptance: type-check, tests and build pass; every route handles loading, empty, error and populated states; Control room and Task usable at 390 px.

### E. Integration, e2e, documentation (serial, after B, C, D)
- Owns: `scripts/`, `test/e2e/`, README, `docs/{GETTING_STARTED,WORKER,PIPELINES,SECURITY,OPERATIONS,ROADMAP}.md`, `.github/workflows/{ci,docker-publish}.yml` (files only; publishing happens when the user pushes a tag). May make small fixes anywhere and must list them.
- README: honest Status section, quick start with `openssl rand -base64 32`, `tailscale serve`, first worker, first project, first task. OPERATIONS covers backup (Postgres + data volume + `MASTER_KEY`), upgrade, password reset.

### Review (mandatory, independent)
Security (7.4, 7.5, auth split, secret handling), concurrency (`flow`, `dispatch`, leases), then the UI against section 8. Reason: this code runs untrusted code and holds credentials.

### Validation commands
```
make lint && make test && make test-db && make test-docker
FARM_DOCKER_TESTS=1 go test -race -count=1 ./internal/node/...     # in backend/
npm --prefix web-ui run typecheck && npm --prefix web-ui test && npm --prefix web-ui run build
make e2e
```

### End-to-end script (`scripts/e2e.sh`)
One Mac, no network accounts. Builds the image; starts compose as `farm-e2e-<pid>` on a free port with `LEASE_SECONDS=15`; creates a local bare repository; installs two workers through the real `/install.sh` with separate `HOME` and `FARM_NODE_HOME`; uses a small git + sh runner image and a scripted agent; removes everything at the end. Waits on conditions, never on fixed sleeps.

| # | Scenario | Must observe |
|---|---|---|
| 1 | Task whose check fails once and review rejects once | Rounds counted; approval; branch in the bare repo has the expected content; `main` unchanged |
| 2 | Approve with a wrong checksum, then twice | Refused without a push; then pushed at once, the second click is refused |
| 3 | Agent asks a question | `needs_human`; after the answer the agent sees it and continues |
| 4 | Step with a secret prints it | Log shows `***`; the value is in no server or worker file; audit row exists |
| 5 | Kill a worker mid-step, policy `retry` | Attempt 2 finishes on the other worker; the revived worker's attempt 1 is rejected as stale |
| 6 | Kill and restart the same worker within the lease | Same attempt completes with a complete log |
| 7 | Two one-slot tasks and a whole-worker task | The small ones overlap; the whole-worker task runs alone and is not overtaken |
| 8 | Pause from each side; cancel a running task | No new claims; container gone |

Scenarios 9 to 21 came with rounds 1 and 2, 22 to 27 with round 3; scenario 32 is retry (a canceled step keeps its changes, a retry with a message and a changed model starts from them); the script names each one.

Afterwards the orchestrator checks in a browser: setup, connect worker dialog, New project, New task, live log, diff, approve.

## 11. Alternatives rejected
- **Preact or Vue as in the reference repos:** would need a compatibility layer or an unofficial port of React Flow, which the plan names.
- **SQLite on the server:** the plan requires Postgres for the queue.
- **WebSocket to workers:** polling every 3 s is enough and survives sleep; the plan wants pull.
- **Server pushes code through the GitHub API:** the worker already has git, and pushing from it also works for other git servers.
- **Mounting the user's existing Claude/Codex login:** an agent could plant hooks that persist between tasks, and Keychain logins do not work in Linux containers.
- **`docker exec` into a long-lived container:** cannot be re-attached after a worker restart.
- **Developer role now:** doubles the authorization surface and raises the subscription-terms problem immediately.

## 12. Risks and unverified points
- **Real harness runs are untested.** The adapters follow documentation and fixtures. The Codex event fields and prompt on stdin (`-`) are unverified. README must say so until a smoke test passes.
- GitHub PR creation is tested only against a fake API.
- Linux service, WSL2 and Tailscale were not verified during the v1 build. The docs mark them "not yet tested".
- The runner image build downloads a lot and needs internet; agent CLI versions are pinned, so they go stale.
- Languages other than Go, Node and Python need a custom `runner.image` on the worker.
- Open container egress is the largest security gap against the plan, and first on the roadmap after the GitHub App.
- B is the largest contract. If it stalls, land B1 first; E depends on both.
