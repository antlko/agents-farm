# Roadmap

What is **not** in version 0.1. None of it appears in the dashboard or the CLI (no disabled buttons, no "coming soon"). The first group is what is built but not yet proven.

## Built but untested

These need a real smoke test before you rely on them. Each is in the README Status table.

| Item | What is missing |
|---|---|
| Real Claude Code runs | One small real task with an API key. The adapter follows the documentation and recorded-format fixtures only |
| Real Codex runs | The same, plus the exact `codex exec --json` event fields for usage, rate limits and auth errors, and whether `-` reads the prompt from stdin |
| GitHub pull requests | Opening and finding a PR against github.com (tested only against a fake API) |
| Linux service (systemd user unit), WSL2, Tailscale | Run once on real systems; the `.github` workflows too |
| Windows installer (`/install.ps1`) | Never run: check it on Windows 11 and on Windows Server |
| macOS LaunchAgent | Installed on a real Mac (tests use `--print`) |
| Local model (any server) | OpenCode 2.6.7 ran against a fake OpenAI-compatible server (real recorded runs are the test fixtures). Not run: whether OpenCode reads `AGENTS.md` with the project config off, the `--settings` precedence of Claude Code, the real Strata (which port and key the desktop app gives a local client, and whether its sharing listener serves `/v1/messages` for Claude Code), Claude Code and Codex in local mode (command and environment are unit-tested only; `CLAUDE_CODE_SIMPLE` is left off on purpose, because it would strip tools), a Linux Docker Engine with `host.docker.internal:host-gateway`, and Windows with Docker Desktop |
| LLM node (`farm-llm`) | Tested against a fake Strata, a fake Ollama and a fake plain OpenAI-compatible server only (Go tests and `make e2e` scenarios 28 and 29). Never run against a real Ollama, LM Studio, llama.cpp, vLLM or Basalt (the Ollama routes, `keep_alive: -1`, `context_length` and the cloud-model filter are from its documentation). On Windows with Strata, running the installer (`/install-llm.ps1`) and loading a model are confirmed; a pipeline step on that model is not. Not run or not confirmed on Windows: the Strata routes for unload and the `multiple` flag, the host's refusal texts, the Startup shortcut, SmartScreen, the Windows Firewall with sharing on, the memory fields of `/api/monitor`. The count of running steps in the confirm dialog is an upper bound (all workers with a local profile) |
| Services (existing and started for each step) | Built with fakes and with real-container tests of the Postgres, MySQL and Redis presets and `make e2e` scenario 31. Not tried on a real project. Unproven on a real machine: the capability set of the service containers with images other than the presets, MySQL within 1 GB on a small worker, and a Linux Docker Engine with `host.docker.internal:host-gateway` for a service on the worker machine |
| Helpers in Codex steps | One agreed test run that shows whether `codex exec` starts custom agents. The files, their tab and the worker's part are built and tested; the server sends none (`agents.CodexHelpers`) |
| Codex models | Whether your account may use GPT-6.2 Sol and GPT-6 Luna depends on its plan. Change them on the Agents page |
| Farm files from GitHub and GitLab | Reading a repository was tested only against fake servers |
| Round 2 with the real CLIs | One small paid run each of: the facts request, a test with a prompt, "Set up project", and the full model IDs (Claude Code 2.1.354 or newer). The prompts follow the specification and run only against the scripted agent |
| Browser tests | The browser image was proved with a script on arm64 only (`make test-browser`); x86-64 and a real tester driving `playwright-cli` are untested |

## Next

1. **Network allowlist for containers.** Outbound access is open today (see [SECURITY.md](SECURITY.md)). First on the list.
2. **GitHub App or OAuth** instead of a pasted token. Git accounts today are tokens, because OAuth needs a registered application and a callback address the provider can reach.
3. **Developer role and invites.** With it: subscription profiles may run only tasks created by the worker's owner (a rule the dispatcher must enforce before a second user exists).
4. **Several repositories per task.**
5. **Server-side retention** of old logs and patches, and money limits per project or task.
6. **Several models loaded on one model machine for pipelines.** Today a pipeline step loads its model in place of the others (`keep: false`). Loading alongside exists only as a manual action on the machine page (Strata needs "Run multiple models").
7. **Several model machines for one pipeline step** (pick any free one). Today a step names exactly one machine.

## Later

| Feature | Today |
|---|---|
| Desktop environments, and a console environment as a step type | Browser tests exist (a test step with a prompt and `needs: [browser]`); a desktop needs another machine set-up and the console needs nothing special |
| A knowledge git repository for project memory | Memory lives in the farm database; the repository's own files are copied in on request |
| MCP servers, refreshing the model list from a provider, scheduled project functions, versions or rollback of pipelines and agents, memory shared between projects, skills with several files | Not built. A git repository with the [farm files](../web-ui/src/faq/10-files.md) gives pipelines and agents a history |
| Rules, facts, skills and a project's own agents in the farm files | They belong to one project, and facts may quote private code. The files describe the farm |
| Tasks without a repository | A task always works in a copy of one repository, also when its result is only a text (Research) |
| Farm files from a git server that is not under Connections; writing them to a repository; loading them by itself | A ZIP works everywhere. A person applies every change |
| Components that exist in one project only | A component is added for the farm and can be changed or switched off per project |
| Giving agents the summary of a task that had no approval | Such a summary is only for you |
| Network allowlist for the tester | Open for every step, as today; see Next, item 1 |
| Usage percentages for Codex, and for Claude on demand | Claude subscription: the session and week percent, resets and usage credits as far as its own events say, from this farm's runs only (see [WORKER.md](WORKER.md#usage-limits)). Codex reports none. Nothing asks the provider |
| Own harness | The `script` harness (any executable) is the extension point |
| Native Windows build and a no-container mode (macOS builds, windowed programs) | WSL2, set up by `install.ps1` |
| Per-project Dockerfile and application side containers | One runner image per worker, overridable with `runner.image`. Databases and other programs: [Services](../web-ui/src/faq/11-services.md) |
| Folders, published ports or special rights for a started service | Refused on purpose, so that nobody who is signed in can reach the machine of a worker. Data lives in memory and starts empty for every step |
| Planning memory for services | A service takes memory on top of the slots of its step; nothing schedules for it yet |
| Attachments, editing a queued task, notifications | The browser tab title shows how many tasks need you |

## Known rough edges

- The runner image pins the agent CLI versions; they go stale and are bumped by releasing a new `farm-node`.
- Languages beyond Go, Node and Python need your own `runner.image`.
- A running step can fill the worker disk: nothing limits what it writes into its workspace (Docker's own log of the step is capped at 100 MB). Run workers on a disk you can afford to fill, and use `farm-node clean`.
- Archived projects keep their stored secrets (and repository tokens); archiving does not delete them.
- **Worker cache.** A worker keeps a bare mirror of each repository (`cache/git` in its data folder), so history is downloaded once and later only new commits; every step then makes its own local copy. Project, Settings, Cache shows how much the project takes on each worker (the copy and the folders of failed steps) and clears it remotely; the Disk card of a worker shows and clears everything on the machine (revision 13). **Not done:** service images pulled before revision 13 are not listed in it, and there is no automatic clear of the Docker build cache. **Not done: a library cache.** Each step starts with an empty home folder, so npm, Go or pip packages are downloaded again. A shared library cache between steps needs care: one step must not be able to poison what another installs.
- `docker compose` builds from source; published images exist only after you push a tag.
- The dashboard reports its version as the image tag (`latest`) when built through Compose; set `APP_TAG` to a release name to see it.
