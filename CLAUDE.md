# Agent Farm

Self-hosted farm that runs coding agents (Claude Code, Codex) on your own machines: task, queue, worker pulls it, agent works in a Docker container, checks, separate reviewer, human approval, pushed branch and PR. One Go server binary with an embedded React dashboard on Postgres, plus the `farm-node` worker CLI. Dashboard text says **worker**; the binary is `farm-node`; the Go package is `node`.

Keep this file small. Read the doc for the topic, not everything.

## Topic map
| Topic | Where |
|---|---|
| Authoritative spec (data model, state machine, API, worker, contracts A-E) | `docs/ARCHITECTURE.md` |
| UI tokens and copy, harness flags | `docs/research/{ui-mockup,agent-clis}.md` |
| Worker protocol DTOs, codes, container paths (frozen) | `backend/internal/protocol/` |
| Dashboard DTOs (frozen) and golden JSON | `backend/internal/api/dto/`, TS mirror `web-ui/src/api/types.ts` |
| Pipeline YAML parse + validation (frozen) | `backend/internal/pipeline/` |
| Migrations (frozen) and test database helper | `backend/internal/db/`, `backend/internal/db/dbtest/` |
| FAQ and help tips | `web-ui/src/faq/`, `web-ui/src/help/` |
| Services (existing and started, per project or worker): resolver, routes, prompt lines | `backend/internal/{dispatch/services.go,compose}`, `backend/internal/api/services.go`, `docs/ARCHITECTURE.md` section 3 "Services" and 6.4d |
| Shared texts of the prompts; farm files (download, compare, load) | `backend/internal/texts/`; `backend/internal/farmfiles/` |
| Model catalogue, built-in agents and their texts, project functions | `backend/internal/{catalog,agents,actions}/` (prompts are built in `backend/internal/prompt/`) |
| Design tokens (frozen) | `web-ui/src/styles/tokens.css` |
| User docs: install, worker (and the LLM node), pipelines (tests, agents, models), security, operations (upgrades), roadmap | `README.md`, `docs/{GETTING_STARTED,WORKER,PIPELINES,SECURITY,OPERATIONS,ROADMAP}.md` |
| End-to-end run (31 scenarios) and its scripted agent | `scripts/e2e.sh`, `test/e2e/agent.sh`, `test/e2e/{fakestrata,fakeollama}.go` |
| CI and image publishing (image tag = git tag, with the `v`) | `.github/workflows/{ci,docker-publish}.yml` |

## Layout
`backend/cmd/{server,farm-node,farm-llm}`, `backend/internal/{protocol,api/dto,pipeline,db}` shared; server packages (`config store auth crypt api nodeapi flow dispatch prompt texts farmfiles events github gitlab files webui catalog agents actions compose`); worker `internal/node/*`; LLM node `internal/{llmapi,llmnode}`; `web-ui/src/{api,app,pages,components,ui,styles,lib,help,faq,mock}`; `deploy/`, `scripts/`, `test/e2e/`, `docs/`.

## Commands
`make help` lists everything. Main ones: `make build` (both binaries + dashboard), `make lint`, `make test`, `make test-db` (throwaway Postgres 17), `make test-docker` (worker tests with real containers, `FARM_DOCKER_TESTS=1`), `make test-browser` (the optional browser image, `FARM_BROWSER_TESTS=1`, downloads about 1 GB), `make dev`, `make node-dist`, `make e2e`.
`make e2e` needs Docker, git, curl, jq, openssl, zip, unzip; 10 to 20 min (31 scenarios); own compose project `farm-e2e-<pid>`, removes what it creates (`E2E_ONLY="1 5"`, `E2E_KEEP=1`, `E2E_TMP=dir`).
Single checks: `cd backend && go test -race -count=1 ./...`; `npm --prefix web-ui run typecheck | test | build`.
Go DTO or pipeline change: `cd backend && go test ./internal/protocol ./internal/api/dto -update`, then `npm --prefix web-ui test`.

## Hard rules
- No git commit or push unless the user asks. No publishing, external accounts or repositories.
- Never run real `claude` or `codex` jobs. Never read `~/.claude`, `~/.codex`, the Keychain or environment tokens.
- Do not install the background service on the dev machine (use `--print`). `docker compose down -v` only on a throwaway project name.
- No dependency outside the stack table in `docs/ARCHITECTURE.md` section 2 without asking. `go.mod` and `package.json` are frozen after contract A.
- Frozen shared files (above) change only through the orchestrator.
- A deferred feature is absent from UI and CLI: no disabled buttons, no "coming soon", no sample data.
- Tests ship with the code; never weaken a test to get green. Update the doc in the same change.
- **Every change of behaviour, a page, a field or a limit updates the FAQ (`web-ui/src/faq/`) in the same change**, and its help tip if it has one. Tests check anchors and numbers, not content: read the section you touched.
