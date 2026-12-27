# Agent CLIs: headless invocation, auth, terms

Date: 2026-12-22. Official pages fetched that day; no CLI version pinned, so re-check against the
installed binary. Flags, terms and limits go stale.

## Claude Code
- Headless: `claude -p "<prompt>" --output-format stream-json --verbose`. https://code.claude.com/docs/en/headless
- Flags: `--max-turns`, `--model`, `--resume <session_id>`, `--mcp-config`, `--strict-mcp-config`, `--json-schema`,
  `--append-system-prompt[-file]`, `--allowedTools`, `--permission-mode` (default, acceptEdits, plan, auto, dontAsk,
  bypassPermissions), `--max-budget-usd`. https://code.claude.com/docs/en/cli-reference
- Final event `type:"result"`: `subtype` (success, error_max_turns, error_during_execution, error_max_budget_usd,
  error_max_structured_output_retries), `is_error` (can be true with subtype success on API errors), `result`,
  `session_id`, `total_cost_usd` (estimate), `usage`, `num_turns`, `permission_denials`, `structured_output`.
  https://code.claude.com/docs/en/agent-sdk/agent-loop
- `bypassPermissions` / `--dangerously-skip-permissions` refuses to run as root or sudo: run containers as non-root.
  https://code.claude.com/docs/en/permission-modes
- `--bare` does not read `CLAUDE_CODE_OAUTH_TOKEN`: unusable with subscription auth.
- Limit signal: `system/api_retry` events carry `error` (rate_limit, authentication_failed, billing_error),
  sometimes `usage_limit.resets_at`. A `rate_limit_event` is community-reported only, not documented.
- Subscription auth in a container: `claude setup-token` prints a one-year token; pass as
  `CLAUDE_CODE_OAUTH_TOKEN`. `ANTHROPIC_API_KEY` outranks it. macOS Keychain logins cannot be copied to Linux.
  https://code.claude.com/docs/en/authentication
- Install: `npm install -g @anthropic-ai/claude-code` (Node 18+) or `curl -fsSL https://claude.ai/install.sh | bash`.
  No official container image found.

## Codex CLI
- Headless: `codex exec "<task>" --json -s workspace-write -C <dir>`; `-m`, `-o`, `--output-schema`,
  `--skip-git-repo-check`, `codex exec resume <SESSION_ID>`. `--full-auto` is gone.
  `danger-full-access` only inside an isolated container. https://learn.chatgpt.com/docs/non-interactive-mode
- `--json` events: `thread.started`, `turn.started`, `item.*`, `turn.completed` (usage.input_tokens,
  cached_input_tokens, output_tokens, reasoning_output_tokens), `turn.failed`, `error`. Exact fields unverified.
- Auth: `$CODEX_HOME/auth.json` (refreshed in place, must persist) or `CODEX_API_KEY`. Headless login:
  `codex login --device-auth`. API key is the recommended default for automation. https://learn.chatgpt.com/docs/auth
- Install: `npm install -g @openai/codex`.

## Terms (decision-critical)
- Anthropic consumer terms ban automated access except via API key and bar sharing logins (effective 2025-10-08).
  https://www.anthropic.com/legal/consumer-terms
- Legal page: subscription OAuth is for the purchaser; products and third parties must not route requests through
  users' subscription credentials; a user may sign in to the unmodified binary with their own subscription.
  https://code.claude.com/docs/en/legal-and-compliance
- Interpretation (not settled by the docs): an owner running their own jobs on their own node is the safest
  subscription case; queuing other people's work onto someone's subscription is risky. Use API keys there.
- OpenAI: no explicit permission or ban found for unattended ChatGPT-plan use; Terms of Use not checked.
