# Claude Code headless (`claude -p`) for Agent Farm round 1 (checked 2026-12-23)


Tags: [established] = stated in official docs (URL). [unverified] = inference or not exercised. No prompt was run.
Some long pages were read through a summarizing fetcher; spot-check exact field names before coding.

## 0. Local facts
- Runner image pins Claude Code 2.1.355, Codex 0.179.0 (backend/internal/node/container/runner.Dockerfile). Opus 5.6 / Sonnet 5.6 need >= 2.1.354, Fable 5.2 >= 2.1.321. So the pin is just enough. [established] model-config
- Host CLI is 2.1.42 (old, irrelevant to containers). `claude --help` refuses to run inside a Claude Code session; the guard was not bypassed. Flag strings in the binary show --model, --effort, --agents, --agent, --json-schema, --tools, --setting-sources, --permission-mode, --max-turns, --add-dir, --include-partial-messages.
- Current invocation (internal/node/harness/claude.go): `-p --output-format stream-json --verbose --permission-mode bypassPermissions --strict-mcp-config --max-turns 200 [--model X]`.

## 1. Subagents (G5): yes, available in -p
- Docs: https://code.claude.com/docs/en/sub-agents , /headless , /cli-reference [established]. No restriction tied to API key vs CLAUDE_CODE_OAUTH_TOKEN is documented; behaviour under each auth inside our container is [unverified] (needs one real run by the user).
- Tool is `Agent` (renamed from `Task` in 2.1.63; init `tools` array may still say `Task`). Input: description, prompt, subagent_type, model (only sonnet|opus|haiku|fable), effort, run_in_background. [established] /agent-sdk/typescript
- Definition precedence: managed > `--agents` > project `.claude/agents/*.md` > user `~/.claude/agents/*.md` > plugin. [established]
- `--agents '<json>'` or, with -p, a path to a JSON file (>= 2.1.281). Object keyed by name; fields: description, prompt, tools, disallowedTools, model, effort, maxTurns, skills (preload), permissionMode, mcpServers, hooks, background, omitClaudeMd, isolation, memory. Validated at startup, exits on invalid. [established]
- .md form: YAML frontmatter `name`, `description` required, same camelCase fields; body = system prompt; unknown fields silently ignored. [established]
- `model`: sonnet|opus|haiku|fable|full ID|inherit. Order: per-call param > definition > CLAUDE_CODE_SUBAGENT_MODEL > parent model. CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1 overrides all. [established]
- `effort`: low|medium|high|xhigh|max; default for subagents via CLAUDE_CODE_SUBAGENT_EFFORT (>= 2.1.315); CLAUDE_CODE_EFFORT_LEVEL overrides everything. [established] /env-vars
- Parent in bypassPermissions/acceptEdits/auto: subagent inherits it; its permissionMode is ignored. Read-only must therefore come from `tools`. [established]
- Background: subagents start in background by default; in -p Claude decides whether to wait. Exit waits, but idle wait is capped at 10 min (CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS) and then work is dropped with exit 0. Set CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1 to force foreground (also disables background Bash). [established] /headless
- Limits: nesting depth 3 (CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH=1 disables nesting), 32/64 concurrent. [established]
- Logs: subagent tool_use/tool_result appear with `parent_tool_use_id` = the Agent call id; add `--forward-subagent-text` (>= 2.1.211) for their text/thinking. [established]
- Built-ins Explore, Plan, general-purpose exist already; CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS=1 removes the first two. [established]

## 2. Skills (G4)
- https://code.claude.com/docs/en/skills . `.claude/skills/<name>/SKILL.md` from project (cwd and parents up to repo root) and `~/.claude/skills/` both load in -p without --bare. Precedence enterprise > personal > project. --add-dir also loads that dir's .claude/skills. [established]
- Invocation: Claude picks by `description` via the Skill tool, or the prompt STARTS with `/name args`. In -p only the first of stacked skills loads, rest of line = its args. A `/name` after plain text does not run it. [established]
- Frontmatter: description, disable-model-invocation, user-invocable, allowed-tools, model, effort, context: fork, agent. Keep SKILL.md < 500 lines; description capped 1536 chars in the listing. [established]
- Deterministic attach per pipeline step: [unverified design] write the step's skills to $HOME/.claude/skills (container HOME=/farm/home, leave CLAUDE_CONFIG_DIR unset) and name them in the step prompt ("use skill X"), or put the SKILL.md text in --append-system-prompt-file (guaranteed load, costs tokens each step). Subagent `skills:` preloads full content.
- CLAUDE_CONFIG_DIR relocates personal settings, history, plugins, .claude.json [established] /claude-directory; that it also moves user skills/agents is [unverified].
- Slash commands and custom commands work in -p; terminal-only built-ins (/login) do not; /model, /effort accept args. [established] /headless

## 3. Models and effort (G3)
- `--model <alias|full ID>`; also ANTHROPIC_MODEL, settings `model`; flag wins over both. https://code.claude.com/docs/en/model-config [established]
- Aliases: default, best (=opus), fable, opus, sonnet, haiku, opus[1m], sonnet[1m], opusplan. [established]
- Current IDs: claude-fable-5-2 ($8/$40 per MTok), claude-opus-5-6 ($4/$20), claude-sonnet-5-6 ($2/$10), claude-haiku-5-5 (from $0.10/$0.50). https://platform.claude.com/docs/en/about-claude/models/overview [established]
- Alias targets move; pin full IDs or ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU,FABLE}_MODEL. [established]
- Default with no --model: Opus 5.6 (Pro/Max/Team/API); Enterprise Opus 5.5; setup-token with no saved login: Sonnet 5.6 (so which default our token containers get should be checked in the init event). [established table]
- `--effort low|medium|high|xhigh|max` (+ultracode); default medium on Opus 5.5+/Sonnet 5.5+/Haiku 5.5. --fallback-model a,b (max 3). [established]
- Fable may bill usage credits on subscriptions and -p does not ask. [established]
- Listing models: no CLI list command found in the cli-reference [unverified absence]; `/model` picker is interactive. Options: Models API GET /v1/models with API key (https://platform.claude.com/docs/en/api/models/list) [established]; Agent SDK supportedModels() -> {value, displayName, supportedEffortLevels} [established] /agent-sdk/typescript; whether the API accepts the subscription token for listing [unverified]. UI suggestion: static alias list + free-text ID.

## 4. Planning, questions, structured output (A1-A3, C5)
- `--permission-mode plan` works with -p: reads plus classifier-approved shell; anything needing approval is denied; shell can still change files. Behaviour of ExitPlanMode in -p is not documented. https://code.claude.com/docs/en/permission-modes [established / unverified]. Not recommended as the planning step.
- Recommended planning run [unverified design]: `--tools "Read,Grep,Glob"` (hard read-only; add Bash only if needed) + `--json-schema` returning {plan, questions[{header, question, options}], needs_human}. Batch of questions, process exits, worker is freed; next run gets answers in the prompt or `--resume <session_id>`.
- `--json-schema`: JSON Schema draft-07 (2020-12 declarations rejected); invalid schema = startup error; result field `structured_output`; subtype error_max_structured_output_retries; also treat is_error=true or missing structured_output as failure. Stream shows a `StructuredOutput` tool call - hide it in logs. https://code.claude.com/docs/en/agent-sdk/structured-outputs [established]. Works with stream-json output [unverified; docs show json and SDK].
- `AskUserQuestion`: no mode auto-approves it, so currently it is denied. `--permission-prompts none` (>= 2.1.259) removes such tools. [established]
- Native pause alternative: PreToolUse hook returns permissionDecision "defer" -> result has stop_reason "tool_deferred" + deferred_tool_use{id,name,input}; later `claude -p --resume <id>` (pass --permission-mode again), hook returns allow + updatedInput.answers. https://code.claude.com/docs/en/hooks [established]. For us it needs $HOME/.claude/projects persisted between containers; the existing /farm/out/question.md convention is simpler.
- Resume in general needs the session transcript on disk (no --no-session-persistence).

## 5. stream-json events (C1)
https://code.claude.com/docs/en/agent-sdk/typescript , /headless [established]. One JSON object per line. Ignore unknown types/subtypes.
- system/init: model, tools, agents, skills, slash_commands, permissionMode, claude_code_version, apiKeySource, cwd, mcp_servers, plugins, effort.
- system/api_retry: attempt, max_retries, retry_delay_ms, error_status, error (authentication_failed|billing_error|rate_limit|overloaded|model_not_found|...), usage_limit{resets_at,rate_limit_type} only with CLAUDE_CODE_RETRY_WATCHDOG.
- system/: thinking_tokens{estimated_tokens,delta} (frequent, noise); status{compacting|null}; compact_boundary{trigger,pre_tokens}; permission_denied{tool_name,message}; informational{content,level}; model_refusal_fallback / no_fallback; hook_started|hook_progress|hook_response{hook_name,outcome,exit_code}; plugin_install; task_started{task_id,tool_use_id,description,subagent_type,task_type}; task_progress{usage{total_tokens,tool_uses,duration_ms},last_tool_name,summary}; task_updated{patch{status,error}}; task_notification{status completed|failed|stopped,summary,usage}; background_tasks_changed{tasks[]}; session_state_changed (opt-in env).
- assistant: message.content blocks text|thinking|tool_use{id,name,input}; parent_tool_use_id; error?.
- user: message.content tool_result{tool_use_id,content string|blocks,is_error}; also the first message of a subagent (its prompt), parent_tool_use_id set; tool_use_result (structured) optional.
- stream_event: only with --include-partial-messages (raw API deltas). Not needed.
- tool_progress{tool_use_id,tool_name,elapsed_time_seconds,parent_tool_use_id,heartbeat,subagent_retry}.
- tool_use_summary{summary,preceding_tool_use_ids}.
- rate_limit_event: rate_limit_info{status allowed|allowed_warning|rejected, resetsAt, utilization, ...} (now documented; agent-clis.md says otherwise).
- result: subtype success|error_max_turns|error_during_execution|error_max_budget_usd|error_max_structured_output_retries; is_error (can be true with success); result (success) or errors[] (error arms); duration_ms, num_turns, total_cost_usd, usage, modelUsage per model, permission_denials, structured_output, deferred_tool_use, stop_reason, terminal_reason. Several result lines are possible when a background task starts another turn (earlier_results >= 2.1.353): take the last.

Finding for C1: harness/claude.go Render returns the raw line for every unhandled type and for every system subtype except init/api_retry, so thinking_tokens, task_*, status, hook_*, tool_progress appear as raw JSON. It also has no parent_tool_use_id indent. Fix: default to "" (keep raw in the stored log), render the few above, correlate tool_result to tool_use by id, hide StructuredOutput.

For cost: whether top-level `usage` includes subagents is [unverified]; modelUsage is per model and is the better source.

## 6. Codex, briefly
- `codex exec -m <model>`; effort via `-c model_reasoning_effort="medium"`; `--json`; `--output-schema`; `codex exec resume`. List models: `codex debug models` (JSON catalog). https://learn.chatgpt.com/docs/developer-commands?surface=cli [established]; presence in pinned 0.179.0 [unverified].
- Subagents: TOML per agent in ~/.codex/agents/ or .codex/agents/ (name, description, developer_instructions required; model, model_reasoning_effort optional); `[agents]` default_subagent_model, default_subagent_reasoning_effort, max_concurrent_threads_per_session, enabled; built-ins default/worker/explorer. https://learn.chatgpt.com/docs/agent-configuration/subagents [established]. Behaviour under `codex exec` not stated; forum reports of per-agent model being ignored [unverified].
- `/plan` is TUI only; no documented plan mode in exec.

## 7. Risks to carry into the plan
- -p in an untrusted repo still runs the repo's settings hooks, `env` block, helper commands, skill allowed-tools and (without --strict-mcp-config) .mcp.json. `--setting-sources user` avoids that but also drops project CLAUDE.md, skills and agents. `--settings '{"disableAllHooks":true}'` disables hooks only. https://code.claude.com/docs/en/permissions [established]
- `--bare` will become the -p default in a future release; it ignores CLAUDE_CODE_OAUTH_TOKEN and skips CLAUDE.md, skills, agents. Keep the CLI pinned and re-check on each bump. [established] /headless
- Since 2.1.302 -p with no mode starts in Manual; we set bypassPermissions explicitly, keep it. [established]
