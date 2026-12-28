<div align="center">

# Agent Farm

**Your own machines write the code. Your own tests check it. You press one button.**

A self-hosted farm for coding agents: Claude Code, Codex, or OpenCode on a model running on your own PC.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8) ![React](https://img.shields.io/badge/React-19-61DAFB) ![Postgres](https://img.shields.io/badge/Postgres-17-336791) ![License](https://img.shields.io/badge/license-MIT-green)

[How it works](#how-it-works) · [What you get](#what-you-get) · [Quick start](#quick-start) · [Your own models](#your-own-models) · [Status](#status) · [Documents](#documents)

![The control room: what waits for you, what runs, and every worker](docs/images/control-room.png)

</div>

Describe a task in plain words and walk away. An agent writes the change in a fresh Docker container, your checks run, a second agent reviews the diff and sends it back if it is wrong. Then it waits for **you**: read the report and the changes, approve, and the farm pushes a branch and opens the pull request.

- **The agent cannot mark its own work as done.** Checks and a separate reviewer decide whether it comes back to you.
- **Nothing is public.** Server and workers live on your own network. Workers call the server; the server never connects to them.
- **Your subscription, your API key or your graphics card.** Each worker signs in by itself, or uses a model you host.

## How it works

![Architecture: you use the dashboard of the farm server, workers and model machines call the server, workers run agents in containers, start services such as Postgres next to a step, and push to your git host](docs/images/architecture.svg)

A task walks through a **pipeline** that you can change step by step:

```mermaid
flowchart LR
    T([Your task]) --> P[Plan] --> C[Code] --> K{Your checks}
    K -- fail --> C
    K -- pass --> R{Reviewer}
    R -- remarks --> C
    R -- pass --> A([You approve]) --> PR([Pull request])
```

That is one example. A pipeline is any order of **plan, agent, check, reviewer, approval and pull request** steps, with loops back when something says no. It can be a single agent that answers a question and changes nothing. If a step needs a database, the worker starts one next to the step (Postgres, MySQL or Redis, or your own) and removes it afterwards: see **Services** below.

## What you get

### Review a change, not a chat

The report, what was tested, the reviewer's verdict, warnings such as "tests were changed", and the real diff, on one page.

![A task waiting for approval](docs/images/task-review.png)

### Watch it work

<table>
<tr>
<td width="50%"><img src="docs/images/task-live-log.png" alt="Live log of a running step"><br><sub><b>Live log</b> of the step that runs now.</sub></td>
<td width="50%"><img src="docs/images/task-failed.png" alt="A failed task with the test log"><br><sub><b>Why it failed</b>, with the end of the log and what you can do.</sub></td>
</tr>
<tr>
<td><img src="docs/images/task-completed.png" alt="A finished task with its pull request"><br><sub><b>Done</b>: the pull request and the report.</sub></td>
<td><img src="docs/images/task-details.png" alt="Runs of a task, with model loads and unloads"><br><sub><b>Every run</b>, including which model was unloaded and loaded.</sub></td>
</tr>
</table>

### Build the pipeline you trust

A form and short YAML that always show the same thing. Choose per step which agent runs it, on which model, how much it should think, and which secrets it gets.

![The pipeline editor](docs/images/pipeline-editor.png)

### Start a task in one minute

![The New task form](docs/images/new-task.png)

The form starts from the project's values; you change only what differs.

### And the rest

| | |
|---|---|
| **Project memory** | Agents suggest facts and notes after a task; nothing reaches a later prompt before you approve it |
| **Project functions** | "Set up project" suggests rules, skills, helpers and a setup script; "Analyse project" reports risks. They never write to the repository |
| **Your own agents** | Planner, Coder, Reviewer, Tester, Analyst and any you add, each as a form and as a file, with a preview of the whole prompt |
| **Usage limits** | A step that hits a limit keeps its work, waits for the reset and goes on by itself. Added usage credits? Press **Try again now** |
| **Secrets** | Per project, encrypted, given only to the steps that ask, masked in logs, with an audit list |
| **Services** | A test database or another program your tests need. Pick Postgres, MySQL or Redis and the worker starts a new one next to each step and removes it after it, or add one that already runs (address, login, password) |
| **The farm as files** | Keep pipelines, agents and texts in a git repository and load them back after comparing |
| **`farm-node`** | One program per worker: `setup`, `status`, `doctor`, `logs`, `pause`, `login`, `clean` and a background service |
| **Built-in FAQ** | How everything works, in plain words: open **FAQ** in the dashboard (the text files are in [web-ui/src/faq](web-ui/src/faq)) |

<sub>The screenshots are the real dashboard on a demo farm with sample projects. The agent and the model server there are scripted, so no model was called.</sub>

## Your own models

Put `farm-llm` on the PC with the graphics card (Windows, Linux or macOS): **Connect worker > Only a model** in the dashboard shows the command. `farm-llm` is a small program that tells the farm which models the PC has and, for Strata and Ollama, loads or unloads one when you ask. It does not run agents. It works with Strata, Ollama or any OpenAI-compatible server (details in [the FAQ](web-ui/src/faq/08-workers.md)).

![A model machine: who uses it, its models and memory](docs/images/model-machine.png)

- In a step, choose **Model runs on**, **Runs with** (OpenCode, Claude Code or Codex) and **Model**. The farm loads the model, holds the machine for the task, switches models between steps and lets the machine go afterwards. Nothing is set up on the worker.
- **Install to worker** adds the model to a worker as its own local model, without typing a command there.
- With Strata and Ollama you can load, unload and choose the context length from the dashboard. A plain OpenAI-compatible server only lists what it serves.

## Status

Version 0.1, built for one person with a few machines. Read this before you trust it with real work.

| Part | State |
|---|---|
| Server, dashboard, task flow, queue, leases, worker CLI | Built and tested. `make e2e` runs the whole system (real server, Postgres, workers, scripted agent) through 31 scenarios on macOS |
| Claude Code | Has run real tasks on macOS with a subscription login. Subagents, skills and the browser step are not confirmed with it |
| Codex | **Untested with the real CLI.** Built from the vendor's documentation and tested against fakes. Helpers are not sent to Codex steps |
| Model machine with Strata | On Windows, installing `farm-llm` and loading a model have run. **A pipeline step on that model is not confirmed**, and `farm-llm` on Linux and macOS is not run on real machines |
| Ollama and plain OpenAI-compatible servers | **Untested with a real server** |
| GitHub and GitLab (pull requests, repository lists, push checks) | **Untested against the real services**; tested against fake APIs. Pushing a branch is tested |
| Services | The Postgres, MySQL and Redis presets are covered by real-container tests and `make e2e` scenario 31. **Not tried on a real project yet** |
| Linux service (systemd), WSL2 | **Untested** |
| CI and image publishing (`.github/workflows`) | Both ran on GitHub; `v0.1.0` published for amd64 and arm64 |

Known limits you should accept before using it: agents have open network access from their container, one agent can read its own model key, and masking of secrets in logs only stops accidents. See [docs/SECURITY.md](docs/SECURITY.md).

## Quick start

You need Docker with Compose on the server machine and `openssl`. For your first try the server and the first worker can be the same Mac.

**1. Get the code** and go into it:

```bash
git clone <address of your copy of this repository> agent-farm
cd agent-farm
```

**2. Create `.env`:**

```bash
cp .env.example .env
openssl rand -base64 32      # paste the output as MASTER_KEY in .env
openssl rand -hex 24         # paste the output as POSTGRES_PASSWORD in .env
```

Keep a copy of `MASTER_KEY` somewhere safe. It encrypts the project secrets and repository tokens; without it they are lost. Leave `PUBLIC_URL=http://localhost:8080` for a local try-out.

**3. Start the farm:**

```bash
docker compose up -d --build
docker compose ps            # db and server should be "healthy" after a few seconds
```

The first build takes a few minutes. The server listens on `127.0.0.1:8080` only.

**4. Create your account.** Open http://localhost:8080. The first-admin screen asks for a setup code. Print it with:

```bash
docker compose logs server | grep setup_code
```

(Or set `ADMIN_SETUP_TOKEN` in `.env` before step 3.) Choose an email and a password of at least 10 characters.

**5. Put it on your private network (optional, needed for other machines).** With Tailscale:

```bash
tailscale serve --bg 8080            # prints your https://<machine>.<tailnet>.ts.net address
```

Set `PUBLIC_URL` in `.env` to that address and run `docker compose up -d` again. Workers and browsers must use the same address as `PUBLIC_URL`. Plain `http` is accepted for `localhost` only. (Tailscale is untested here; any HTTPS reverse proxy to `127.0.0.1:8080` works the same way, see [docs/OPERATIONS.md](docs/OPERATIONS.md).)

**6. Connect your first worker.** In the dashboard's Control room, click **Connect worker** (in the Workers card, or in the Get started list) and copy the command. It looks like this and expires after one hour:

```bash
curl -fsSL http://localhost:8080/install.sh | sh -s -- --token reg_...
```

Run it on the machine that should run agents. It downloads `farm-node` from your own farm, checks the SHA-256, installs it into `~/.local/bin` (no sudo, adding it to your `PATH` if needed; `farm-node uninstall` removes everything again), and starts `farm-node setup`, which asks a few questions: Docker check, which agents to use, whether to add a browser, building the runner image (large, once), signing in the agents and installing the background service. The dashboard shows the worker when it is done. Details and troubleshooting: [docs/WORKER.md](docs/WORKER.md).

**7. Create the first project.** **Projects > New project**: a name, the repository (connect a GitHub or GitLab account under **Connections** and pick from the list, or use a repository address with its own token), a setup script if it needs one, and which workers may run it. Write how to run its tests under **Memory > Rules** afterwards, and run **Set up project** once on the project's page. Use **Check access** before saving: it says separately whether the farm can read and whether it can push.

**8. Create the first task.** **New task**: choose the project and a pipeline, describe the change in plain words, and press **Start task**. Watch it in the Control room. The **Result** tab shows the agent's report first. When the task shows **Needs you**, read the report and the changes and press **Create PR** (**Push branch** for a repository that is not on GitHub or GitLab), or send it back with a note. A question or an investigation can end as "Report ready, no code changes".

A guided version of steps 1 to 8 with what you will see: [docs/GETTING_STARTED.md](docs/GETTING_STARTED.md).

## Configuration

Set in `.env`; `docker-compose.yml` passes them to the server.

| Variable | Default | Meaning |
|---|---|---|
| `PUBLIC_URL` | required | Address that workers and browsers use. `https`, or `http` for localhost only |
| `MASTER_KEY` | required | base64, 32 bytes (`openssl rand -base64 32`). Encrypts secrets. Not stored in the database |
| `POSTGRES_PASSWORD` | required | Password of the bundled Postgres. Letters and digits only |
| `ADMIN_SETUP_TOKEN` | random, logged at start | Code for the first-admin screen |
| `HOST_PORT` | `8080` | Port on this machine (localhost only) |
| `SLOT_CPUS` / `SLOT_MEMORY_MB` | `2` / `4096` | Size of one worker slot, for the whole farm |
| `COMMIT_AUTHOR_NAME` / `COMMIT_AUTHOR_EMAIL` | `Agent Farm` / `agent-farm@localhost` | Author of the commits the farm pushes, unless the task has a chosen author (Connections, Commit authors) |
| `LEASE_SECONDS` / `UNDO_SECONDS` | `60` / `10` | Time before a silent worker's step is treated as lost / the undo window after Approve |
| `TRUST_FORWARDED_FOR` | `false` | `true` makes the client address for login limits the last `X-Forwarded-For` entry (the one your own reverse proxy appends). Leave it off unless a proxy you control is the only way in |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `APP_TAG` | `latest` | Tag of the image built or run |

More in [docs/OPERATIONS.md](docs/OPERATIONS.md) (backup, upgrade, password reset, advanced server variables).

## Your data

Two Docker volumes hold everything: `pgdata` (Postgres) and `data` (step logs and patches). `docker compose down` keeps them; **`docker compose down -v` deletes them**, together with all tasks and project secrets. Back up before you upgrade or move: [docs/OPERATIONS.md](docs/OPERATIONS.md). Upgrade the server first, then `farm-llm` and `farm-node`.

## Development

```bash
make help        # every target
make dev         # Postgres in Docker, Go server on :8080, Vite on :5173
make build       # bin/server (with the dashboard) and bin/farm-node
make lint        # gofmt, go vet, TypeScript type check
make test        # Go tests (no database) and dashboard tests
make test-db     # Go tests against a throwaway Postgres 17 container
make test-docker # worker tests that run real containers
make test-browser # the optional browser image (downloads about 1 GB)
make e2e         # the end-to-end run (31 scenarios, 10 to 20 minutes, needs Docker)
```

| Check | Command |
|---|---|
| Worker tests that use Docker | `cd backend && FARM_DOCKER_TESTS=1 go test -race -count=1 ./internal/node/...` |
| Dashboard | `npm --prefix web-ui run typecheck`, `npm --prefix web-ui test`, `npm --prefix web-ui run build` |
| Browser image | `make test-browser` |
| Whole system | `make e2e` (see `scripts/e2e.sh` for options such as `E2E_ONLY="1 5"`) |

**What runs where.** The commands above run on your machine, outside the farm. `make dev` starts Postgres in Docker and the server on your machine. `make test-db` starts a throwaway Postgres 17 container for the Go tests and removes it. `make e2e` starts a whole farm of its own in Docker and removes it again.

**How the farm tests *your* app.** A check step runs your script (for example `make build && make test`) inside the container of the step, on a copy of the repository. That container has the tools of the runner image (Git, Go, Node, Python, make) but no Docker, so a test cannot start a database itself. If your tests need Postgres, MySQL or Redis, add it under **Settings > Services** of the project: the worker starts it next to the step and removes it after the step. See the FAQ section Services. For your own server or Docker image (what the agent gets, `x-farm-env`, private registries, limits) see [web-ui/src/faq/11-services.md](web-ui/src/faq/11-services.md), section "Run your own server or Docker image".

The screenshots in this page come from a throwaway demo farm, so they can be taken again after any change:

```bash
scripts/demo.sh up            # a real server and real workers with sample projects; the agent is scripted
```

```bash
node scripts/screenshots.mjs  # writes docs/images/
```

```bash
scripts/demo.sh down
```

## Documents

| | |
|---|---|
| [docs/GETTING_STARTED.md](docs/GETTING_STARTED.md) | First hour, step by step |
| [docs/WORKER.md](docs/WORKER.md) | Install, commands, files, agents, service, troubleshooting |
| [web-ui/src/faq](web-ui/src/faq) | The FAQ of the dashboard: pipelines, agents, memory, workers, services, secrets, farm files |
| [docs/PIPELINES.md](docs/PIPELINES.md) | Short: links into the FAQ, rules and limits of pipelines |
| [docs/SECURITY.md](docs/SECURITY.md) | What is protected, what is not, how to run safely |
| [docs/OPERATIONS.md](docs/OPERATIONS.md) | Backup, upgrade, password reset, proxy, publishing |
| [docs/MODEL-SWITCHING.md](docs/MODEL-SWITCHING.md) | How a model machine loads and switches models between steps |
| [docs/ROADMAP.md](docs/ROADMAP.md) | What is not built yet |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | The authoritative design: data model, state machine, API |

## License

MIT, see [LICENSE](LICENSE).
