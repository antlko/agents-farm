# Models, effort and subagents (research for round 2)

Checked 2026-12-23. **[E]** = stated by the linked source. **[U]** = not confirmed. No CLI was run, and pages were read through a summarising fetcher, so check field names against the versions pinned in `backend/internal/node/container/runner.Dockerfile` (Claude Code 2.1.355, Codex 0.179.0).

**Result.** Use a static catalogue of full model IDs with their effort levels, plus a free-text ID. Listing models without a paid call works officially only with an API key, not with a subscription token.

## 1. Claude models and effort

Source unless noted: https://code.claude.com/docs/en/model-config

- [E] Aliases on the Anthropic API: `opus` = `claude-opus-5-6`, `sonnet` = `claude-sonnet-5-6`, `haiku` = `claude-haiku-5-5`, `fable` = `claude-fable-5-2`, `best` = `opus`. On Bedrock, Google Cloud, Foundry and Claude Platform on AWS `haiku` is Haiku 4.5.
- [E] Older models still on the API (https://platform.claude.com/docs/en/models/overview): `claude-fable-5-1`, `claude-fable-5`, `claude-opus-5-5`, `claude-opus-5`, `claude-opus-4-8`, `claude-opus-4-7`, `claude-opus-4-6`, `claude-opus-4-5`, `claude-sonnet-5-5`, `claude-sonnet-5`, `claude-sonnet-4-6`, `claude-haiku-4-5`. Retired: Opus 4.1, Opus 4, Sonnet 4.5, Sonnet 4. Mythos has limited access. [U] Exact dated IDs of the 4.5 models.
- [E] Sonnet 4.6 left the Pro, Max and Ultra lists on 2026-12-17.

| Models | Effort levels [E] | Claude Code default [E] |
|---|---|---|
| Fable 5.2, Opus 5.5 and 5.6, Sonnet 5.5 and 5.6, Haiku 5.5 | low, medium, high, xhigh, max | medium |
| Opus 4.7 | low, medium, high, xhigh, max | xhigh |
| Fable 5 and 5.1, Opus 4.8 and 5, Sonnet 5 | low, medium, high, xhigh, max | high |
| Opus 4.6, Sonnet 4.6 | low, medium, high, max (no xhigh) | high |
| Others, including Haiku 4.5 | none; no effort is sent | none |

- [E] An unsupported level runs as the highest supported level at or below it; it is not an error. Organisation caps also clamp.
- [E] The raw API default for Fable 5.2 is `high`.
- [E] `--effort` also accepts `ultracode` (xhigh plus workflows). Do not offer it (https://code.claude.com/docs/en/cli-reference). [U] Behaviour with an unknown string, so the farm validates.
- [E] Minimum CLI: Opus 5.6 and Sonnet 5.6 need 2.1.354; Fable 5.2 needs 2.1.321.

## 2. Custom subagents

Source: https://code.claude.com/docs/en/sub-agents

- [E] `.claude/agents/*.md` front matter: `name`, `description` (required), `tools`, `disallowedTools`, `model`, `effort`, `permissionMode`, `maxTurns`, `autoCompactWindow` (at least 100000), `skills` (up to 32, full text preloaded), `mcpServers`, `hooks`, `memory` (user, project, local), `background`, `omitClaudeMd`, `isolation` (worktree), `color`, `initialPrompt` (only with `--agent`), `experimental.cacheTtl`. The body is the system prompt. Unknown fields are ignored silently.
- [E] `--agents` takes a JSON object keyed by name, with `prompt`, `description` and the fields above; `color` and `experimental` are ignored.
- [E] `model`: `sonnet`, `opus`, `haiku`, `fable`, a full ID, or `inherit`. The model named in an Agent call (alias only) beats the definition. A family alias runs on the parent's exact version when the parent is in the same family, so **pin full IDs**. `CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1` only if every subagent should ignore both.
- [E] Same name in several places: managed, then `--agents`, then project, then user, then plugin.
- [E] Effort order: `CLAUDE_CODE_EFFORT_LEVEL`, then the definition, then the spawner or turn, then `CLAUDE_CODE_SUBAGENT_EFFORT`. An effort in the call overrides the definition. A subagent on a different model does not take the session's `--effort`, so **set effort in each definition**.

## 3. Listing models

- [U] No list command was seen in the CLI reference.
- [E] `GET https://api.anthropic.com/v1/models` with `anthropic-version` returns `id`, `display_name`, `line`, `lifecycle` (active, deprecated, retired), `retires_at` and `capabilities.effort.{level}.supported`; use `limit=1000` (https://platform.claude.com/docs/en/api/models/list).
- [E] Auth is `Authorization: Bearer <access token or Developer API key>`; `x-api-key` is legacy (https://platform.claude.com/docs/en/api/overview).
- [U] Whether a `claude setup-token` token works there. It is documented only for Claude Code (https://code.claude.com/docs/en/authentication), and the legal page forbids routing subscription credentials through products, so do not build on it.
- [U] That listing is free.

## 4. Codex CLI 0.179.0

Release of 17 December: https://github.com/openai/codex/releases/tag/rust-v0.179.0. Catalogue: https://raw.githubusercontent.com/openai/codex/rust-v0.179.0/codex-rs/models-manager/models.json

| Model | Effort levels [E] | Default [E] |
|---|---|---|
| `gpt-6.3-astra` | low to max, ultra, persistent | low |
| `gpt-6.2-sol`, `gpt-6.2-astra`, `gpt-6.1-sol`, `gpt-6.1-terra` | low, medium, high, xhigh, max, ultra | low |
| `gpt-6-luna` | low to max | medium |
| `gpt-5.6-sol`, `gpt-5.6-terra` | low to max, ultra | low, medium |
| `gpt-5.6-luna` | low to max | medium |
| `gpt-5.5` | low to xhigh | medium |

- [U] `gpt-6-astra` and `gpt-6-sol` are in the catalogue (default of sol: medium), but their effort lists were cut off, and one or two more entries may exist. `codex debug models` in the pinned image is authoritative.
- [E] Availability depends on plan, rollout and API project. GPT-5.6 Sol and Terra are being removed from the picker (https://learn.chatgpt.com/docs/models). `gpt-5.5` was retired for ChatGPT sign-in on 2026-10-14 and is API key only.
- [E] `codex exec -m <id> -c model_reasoning_effort="high"`; documented values are low to max, and ultra for some models (https://learn.chatgpt.com/docs/config-file/config-reference; `-c`: https://learn.chatgpt.com/docs/developer-commands?surface=cli). `ultra` uses parallel subagents. [U] What `codex exec` does with an unsupported effort.

## 5. System prompt flags

Source: https://code.claude.com/docs/en/cli-reference

- [E] `--system-prompt[-file]` replaces, `--append-system-prompt[-file]` appends; all work with `-p`, and append may be combined with replace. From 2.1.283 the inline and file forms combine, file first.
- [E] `--append-subagent-system-prompt[-file]`: `-p` only, from 2.1.205, the file form from 2.1.261.
- [E] Prompts are recorded on the first request of a conversation and reused on resume; `--system-prompt-snapshot off` (from 2.1.257) rebuilds them.

## 6. Recommendation

1. Static catalogue `{provider, id, label, efforts[], default_effort}` plus free text. Store and show full IDs, not aliases.
2. Give every subagent an explicit model and effort and show them in the UI. They override repository files of the same name.
3. If a role text ever goes into the system prompt, use `--append-system-prompt-file`, not `--system-prompt`. Round 2 keeps it in the normal prompt: as decided in round 2.
4. Optional later: refresh the catalogue from `/v1/models` with an API key.
