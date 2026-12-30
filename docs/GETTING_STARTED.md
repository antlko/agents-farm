# Getting started

About 30 minutes, most of it the first Docker builds. At the end a task of yours has run through an agent, checks and a reviewer and waits for your approval.

Before you start, read the **Status** table in the [README](../README.md): real Claude Code and Codex runs and GitHub pull requests are not tested yet. To see the whole loop working without any real agent or account, run `make e2e` first: it starts a throwaway farm, two workers and a scripted agent, and prints PASSED for 27 scenarios.

## What you need

| | Server machine | Worker machine (can be the same) |
|---|---|---|
| OS | any with Docker Compose | macOS or Linux (Windows: WSL2, untested) |
| Software | Docker with Compose, `openssl` | Docker running, `git`, `curl` |
| Size | 2 cores, 4 GB RAM is enough | about 4 GB RAM and 2 CPUs per slot, 10 GB free disk plus 2 GB for the runner image |
| Accounts | none | an API key for the agent you will use (Anthropic or OpenAI), with a spending cap |

## 1. Start the server

```bash
cd agent-farm
cp .env.example .env
openssl rand -base64 32     # paste as MASTER_KEY in .env
openssl rand -hex 24        # paste as POSTGRES_PASSWORD in .env
docker compose up -d --build
docker compose ps
```

You should see `db` and `server` both `healthy`. If `docker compose` stops with `Set MASTER_KEY in .env`, the value is still empty.

## 2. Create your account

Open http://localhost:8080. The page asks for a **setup code**:

```bash
docker compose logs server | grep setup_code
```

Enter that code, your email, a name and a password of at least 10 characters. You land in the **Control room**, which shows a **Get started** list with three steps. Each one checks itself off.

If you forget the password later: `docker compose exec server /server reset-password you@example.com`.

## 3. Make the farm reachable by your other machines

Skip this if the worker runs on the server machine itself and `PUBLIC_URL` is `http://localhost:8080`.

Workers and browsers must use the exact address in `PUBLIC_URL`, and it must be `https` unless it is `localhost`. The easiest private way is Tailscale on the server machine:

```bash
tailscale serve --bg 8080
```

It prints an address like `https://farm.example.ts.net`. Put it in `.env` as `PUBLIC_URL`, run `docker compose up -d`, and open that address. (Tailscale is untested in this project. Any reverse proxy that forwards HTTPS to `127.0.0.1:8080` works: see [OPERATIONS.md](OPERATIONS.md).)

## 4. Connect a worker

In the Control room click **Connect worker**. The dialog shows one command and waits. Run it in a terminal on the worker machine:

```bash
curl -fsSL https://farm.example.ts.net/install.sh | sh -s -- --token reg_...
```

What happens, in order:

1. `install.sh` downloads `farm-node` from your farm, checks its SHA-256 against the farm's list, and installs it to `~/.local/bin` without sudo. If that folder is not on your `PATH` it adds it in your shell startup file and prints the line to run in the current terminal. `farm-node uninstall` removes the worker again.
2. `farm-node setup` runs in the same terminal and walks through seven numbered steps: check Docker and git, register with the one-time token, choose the agents and whether to add a browser (Enter means yes), build the runner image (about 1.5 GB, with the browser 1.1 GB more, 5 to 15 minutes the first time; `tail -f` of the log is shown), sign in the agents, install the background service, run `doctor`.
3. The dialog turns green and the worker appears under **Workers**.

Choose the **API key** option when asked to sign in an agent (the default). A subscription login asks you to type `yes` after a notice about the vendor's terms; read it. You can skip sign-in and do it later with `farm-node login claude`.

If something fails, `setup` says what to do. It is safe to run again and continues where it stopped. After setup:

```bash
farm-node status     # is it online, what is running, what needs you
farm-node doctor     # checks the machine and gives the fix for each problem
```

More: [WORKER.md](WORKER.md).

## 5. Create a project

**Projects > New project**:

- **Name**: shown in the task list.
- **Repository**: connect a GitHub or GitLab account first (**Connections** in the menu: a GitHub fine-grained token with **Contents** and **Pull requests** read and write, one per organisation, or a classic token with `repo` for several organisations; a GitLab token with `api`; to let tasks change `.github/workflows`, GitHub also needs **Workflows** read and write, or the classic scope `workflow`). Then pick repositories from the list, grouped by owner, without typing an address. The other way is **Use a repository URL** with a token for that one repository. **Check access** shows separately whether the farm can read and whether it can push (and says so when it cannot tell).
- **Setup script** (optional, several lines) runs with bash before every step that may change files (by default Code and tests), for example `make deps`. Tick the secrets it may use; the agent runs in the same container and can read them.
- After saving, the project page opens. It has the tabs Overview, Memory, Agents, Skills and Settings. Under **Memory > Rules** write what every agent should know about the project, including how to run its tests (the built-in pipelines have no separate Tests step: the agent runs the project's checks itself). On **Overview**, **Set up project** reads the repository and suggests rules, skills and helpers; you approve each one. Agents also suggest short facts after a task; nothing is saved until you approve it.
- **Skills** (optional): paste or upload a `.md` file; a pipeline step can list it.
- **Workers**: all, or only some.
- **Secrets** (optional): see [SECURITY.md](SECURITY.md) before adding anything. Use test keys only.
- **Services** (optional): a database or another program your tests need. Under **Settings > Services** choose **Postgres**, **MySQL** or **Redis** and the worker starts a new, empty one next to every agent and check step and removes it after the step. The step finds its address in a variable such as `DATABASE_URL`. Or choose **Existing service** to give the farm the address and login of a test database that already runs. Read the FAQ section Services first.

## 6. Create a task

**New task**: choose the project and a pipeline (there is no silent default: with "None" the button stays disabled and says why), write what should change and why, optionally **Done when**, and look at the panel on the right. It says whether the task **starts right away** or **goes to the queue** and why. Press **Start task**.

Open the task. You see the steps (for example Code, Review, Approve, Pull request), the live log, and a **Round 2**, **Round 3** label on a step when a check or the reviewer sends the work back to the agent. The **Result** tab opens first and shows the agent's report; the diff is under **Code changes**. If the agent had questions (in a **Plan first** pipeline, all at once) a card with the questions appears above the steps and the task waits, freeing its worker. When the task needs you it turns to **Needs you**:

- read the report and the diff;
- **Create PR** (**Push branch** on a repository that is not on GitHub or GitLab). It starts at once, without an undo;
- or write a note and **Send back**.

The default pipelines use the agent profile `claude`, so the worker must have that agent. See [PIPELINES.md](PIPELINES.md) to change this.

## If something is stuck

| You see | Do this |
|---|---|
| Task is **Queued**, text says a worker is paused or offline | Control room > Workers, or `farm-node status` on the worker |
| Worker does not appear after the install command | `farm-node doctor` on that machine; check that it reaches `PUBLIC_URL` (`curl -fsS $PUBLIC_URL/healthz`) |
| The command says the token expired | Tokens last one hour and work once: click **Connect worker** again |
| `426 upgrade required` / "protocol" message | Update the worker: run the install command again |
| Anything else | `docker compose logs server`, `farm-node logs <task>`, [OPERATIONS.md](OPERATIONS.md) |
