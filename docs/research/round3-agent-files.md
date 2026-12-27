# Round 3 research: agent and skill files of Claude Code and Codex

Date: 2026-12-24. Versions: Claude Code 2.1.355, Codex 0.179.0 (the ones pinned in `runner.Dockerfile`).

Pages were read through a summarising fetcher, not as raw text. Confirm field names against the pinned binaries (`claude --debug` logs unknown keys as `does not recognize or apply`, v2.1.296+; `codex debug models` for models). Tags: [established] = stated by official docs; [emerging] = new or feature-flagged; [unverified] = not confirmed.

## 1. Claude Code subagent files
Source: https://code.claude.com/docs/en/sub-agents
- [established] Locations, highest priority first: managed settings `.claude/agents/`; `--agents` JSON (file path accepted with `-p` from v2.1.281); project `.claude/agents/` (walks up from cwd to repo root, nearest wins; `--add-dir` dirs also contribute); user `~/.claude/agents/`; plugin `agents/` (lowest). Same `name` at several levels: the higher one wins.
- [established] Files without `name` are skipped as documentation. A file with `name` but no `description` is skipped. `name` must not start with `-` or contain `:`.
- [unverified] `CLAUDE_CONFIG_DIR/agents` is not mentioned on the subagent page. Treat it as unverified until checked with `claude --debug` in the pinned image.
- [established] Front matter keys: `name` (required), `description` (required), `tools`, `disallowedTools`, `model`, `effort` (low/medium/high/xhigh/max, by model), `permissionMode` (default, acceptEdits, auto, dontAsk, bypassPermissions, plan, manual; ignored for plugin agents), `maxTurns`, `autoCompactWindow` (min 100000, v2.1.296+), `skills` (up to 32, preloaded in full), `mcpServers`, `hooks`, `memory` (user/project/local), `background`, `omitClaudeMd` (v2.1.271+), `isolation` (`worktree`), `color`, `initialPrompt` (only with `--agent`), `experimental.cacheTtl` (`5m`/`1h`, v2.1.248+). Unknown keys are ignored silently. The body is the system prompt.
- [established] `tools` omitted: the subagent inherits every tool available to subagents, minus a fixed list (e.g. AskUserQuestion, EnterPlanMode, ExitPlanMode, Workflow). Background subagents get a smaller built-in set. If nothing resolves, the subagent usually fails to launch.
- [established] `disallowedTools` is applied first, then `tools` resolves against what is left.
- [established] `model` omitted: the subagent uses the first match in this order: per-call `model` parameter (aliases only), frontmatter `model` (including `inherit`), `CLAUDE_CODE_SUBAGENT_MODEL`, then the parent's model. Accepted values: `sonnet`, `opus`, `haiku`, `fable`, a full ID (example given: `claude-opus-5-5`), or `inherit`. `CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1` (v2.1.257+) overrides frontmatter. Pin full IDs, because family aliases can resolve differently.
- [established] Headless: `--agents` works with `-p`. `--append-subagent-system-prompt[-file]` (v2.1.205 / v2.1.261) applies only with `-p`. `CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS=1` removes built-in types.
- [established] Trust: project-level agent frontmatter hooks run only after the folder trust dialog is accepted. Hooks in `~/.claude/agents/` and `--agents` definitions run without it. A `-p` session does not count as trusted for project agents. Project and `--add-dir` agent files need folder trust before inline MCP servers load (v2.1.238+). Servers from `~/.claude/agents/`, `--agents` or managed settings load without that check. So a file in the user config directory does not hit the project trust prompt. Prompt-free loading for a file in `CLAUDE_CONFIG_DIR` is [unverified].
- [established] Forks: `/subtask`, and Claude can start forks itself (default from v2.1.302). `CLAUDE_CODE_FORK_SUBAGENT=0` turns this off. Relevant to headless farm runs.

## 2. Codex custom agents
Source: https://learn.chatgpt.com/docs/agent-configuration/subagents (the developers.openai.com URL redirects there).
- [established] Global settings under `[agents]` in `config.toml`: `enabled` (default true), `max_concurrent_threads_per_session`, `default_subagent_model`, `default_subagent_reasoning_effort`, `interrupt_message` (default true). `agents.max_threads` is a legacy alias. Explicit spawn values override the `default_subagent_*` keys.
- [established] Agent files: one agent per standalone TOML file in `~/.codex/agents/` (personal) or `.codex/agents/` (project). The page says "add standalone TOML files" and does not mention Markdown. So the Markdown format is [unverified] and the farm should write TOML.
- [established] Required keys: `name`, `description`, `developer_instructions`. Optional: `model`, `model_reasoning_effort`, `model_reasoning_summary`, `model_verbosity`. Capability restrictions: `features.shell_tool`, `features.apps`, `features.plugins`, `features.memories`, `features.request_permissions_tool` set to false. Skill controls: `skills.config`, `skills.bundled.enabled`, `skills.include_instructions`.
- [established] `sandbox_mode` is NOT a custom agent key. The page says session settings such as `sandbox_mode` "don't override the parent configuration when placed in a custom agent file." Subagents inherit the parent's sandbox and approval settings. This conflicts with the earlier assumption that it is a key, so do not put it in farm-generated agent files.
- [unverified] Whether `codex exec` runs custom agents: the page does not say. Also unverified: the version that introduced them and whether they are experimental. The page says only "Current Codex releases enable subagent workflows by default." Check `codex --version` and a test run in the pinned image.
- [unverified] Full list of `model_reasoning_effort` values for each model: see `docs/research/round2-models-agents.md`, section 4.

## 3. SKILL.md format
Claude Code: https://code.claude.com/docs/en/skills
- [established] Required: none. All keys are optional. `description` is recommended. The file must start with `---` on its first line.
- [established] Keys: `name` (defaults to directory name), `description`, `when_to_use`, `argument-hint`, `arguments`, `disable-model-invocation`, `user-invocable`, `allowed-tools`, `disallowed-tools`, `model`, `effort`, `context` (`fork`), `agent` (with fork), `background` (fork only), `hooks`, `paths`, `shell` (`bash`/`powershell`), `metadata`, `license`, `compatibility`. Unknown keys are ignored in Claude Code. claude.ai uploads and the Skills API accept only `name`, `description`, `license`, `compatibility`, `metadata`, `allowed-tools` and error on any other key.
- [established] Locations: `~/.claude/skills/<name>/SKILL.md` (personal), `.claude/skills/<name>/SKILL.md` (project), nested subdirectories (load on first access), `--add-dir` directories, plugin `skills/`, and claude.ai account skills.
- [established] `-p` mode: a project skill's `allowed-tools` applies even in an untrusted folder. Through `-p` or the SDK only the first skill is loaded, with the rest of the line as arguments. Set `CLAUDE_CODE_SYNC_SKILLS=1` so a short run waits for a newly added skill to download.
- [unverified] `CLAUDE_CONFIG_DIR` skill location: not stated on the page (the page was truncated near the end).

Codex: https://learn.chatgpt.com/docs/build-skills (developers.openai.com redirects here)
- [established] Required frontmatter: `name` and `description`. The description should state when the skill should and should not trigger.
- [established] Optional: `scripts/`, `references/`, `assets/`, and `agents/openai.yaml` (UI metadata, `allow_implicit_invocation`, default true, and tool dependencies).
- [established] Locations: `$CWD/.agents/skills`, `$CWD/../.agents/skills` (inside a Git repo), `$REPO_ROOT/.agents/skills`, `$HOME/.agents/skills` (user), `/etc/codex/skills` (admin). Bundled skills include `skill-creator` and `skill-installer`. `~/.codex/skills` is not listed; `~/.codex/config.toml` is for configuration only, such as disabling skills.
- [unverified] Whether skills are experimental: the page links to a Feature Maturity page that was not read.

## Recommendations for the farm (from the researcher)
- Claude Code agent files: put `name`, `description`, explicit `tools`, a full-ID `model`, and an explicit `effort` in each file, since a subagent on a different model does not take the session's `--effort`. Give Claude a project-level file in the workspace, or a user-level file under the config directory the farm controls. Avoid frontmatter hooks in project files.
- Codex agent files: TOML only, with `name`, `description`, `developer_instructions`, and optionally `model` and `model_reasoning_effort`. Leave `sandbox_mode` out.
- Before relying on either in the farm, run one test in the pinned images: `claude --debug -p` with an agent file, and `codex exec` with a `.codex/agents/*.toml` file.

## Addendum by the author of the design (same two pages read again, 2026-12-24)
- [established] The Claude page's priority table: managed settings 1, `--agents` 2, `.claude/agents/` 3, `~/.claude/agents/` 4, plugins 5. So a farm helper written as a user-level file would be replaced by a repository file with the same `name`; one passed with `--agents` is not. ROUND-3.md keeps `--agents` for this reason and does not follow the recommendation above.
- [established] `--agents` takes a JSON object keyed by name whose fields have the same names as the front matter, plus `prompt` for the body. It does not take a Markdown file.
- [established] Managed agents live in `.claude/agents/` inside the managed settings directory. The page does not give the Linux path, so this way is [unverified].
- [established] Agent folders are scanned recursively; identity comes only from `name`.
- [established] Codex: "Current local Codex releases spawn agents after a direct request or applicable project or skill instruction." So a prompt that names the helpers is needed. `codex exec` is still not mentioned.

## Sources
- https://code.claude.com/docs/en/sub-agents (fetched 2026-12-24)
- https://code.claude.com/docs/en/skills (fetched 2026-12-24)
- https://learn.chatgpt.com/docs/agent-configuration/subagents (fetched 2026-12-24)
- https://learn.chatgpt.com/docs/build-skills (fetched 2026-12-24)
- Existing notes: `docs/research/round2-models-agents.md`, `docs/research/agent-clis.md`
