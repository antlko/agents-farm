# Operations

Commands run in the folder that holds `docker-compose.yml` and `.env`.

## Everyday

```bash
docker compose ps                  # state
docker compose logs -f server      # server log (set LOG_LEVEL=debug in .env for more)
docker compose restart server
docker compose down                # stop; volumes are kept
```

**`docker compose down -v` deletes the database and all logs.** Do not use it unless you mean to start from nothing.

A server restart does not lose running work: at start it extends the lease of every running step by one full period, so workers have time to reconnect.

## Configuration

`.env` is read by Docker Compose. After a change run `docker compose up -d`.

| Variable | Default | Meaning |
|---|---|---|
| `PUBLIC_URL` | required | Address workers and browsers use. `https`, or `http` for localhost only. Only scheme, host and an optional port: a path, query or user name stops the server at start. It is written the way a browser sends it as `Origin` (lowercase, `:443` and a trailing `/` dropped), which is what the dashboard's origin check compares. Changing it means every worker needs `farm-node set-server NEW_URL` |
| `MASTER_KEY` | required | base64 of 32 bytes. **Never change it after storing secrets**: stored secrets could no longer be read |
| `POSTGRES_PASSWORD` | required | Letters and digits only |
| `ADMIN_SETUP_TOKEN` | random, logged at start | First-admin code |
| `HOST_PORT` | `8080` | Published on `127.0.0.1` only |
| `SLOT_CPUS`, `SLOT_MEMORY_MB` | `2`, `4096` | Farm-wide slot size. The memory is the least a slot gets; a worker with more memory shares all of it but one eighth (at least 1 GB) between its slots |
| `TRUST_FORWARDED_FOR` | `false` | `true` makes the client address for login limits the last `X-Forwarded-For` entry (the one your own reverse proxy appends). Leave it off unless a proxy you control is the only way in |
| `LEASE_SECONDS` | `60` | A step whose worker is silent this long is treated as lost |
| `COMMIT_AUTHOR_NAME`, `COMMIT_AUTHOR_EMAIL` | `Agent Farm`, `agent-farm@localhost` | Author of pushed commits when a task has no chosen author (see Connections, Commit authors) |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `APP_TAG` | `latest` | Tag of the image |

The server binary itself also reads `DATABASE_URL`, `DATA_DIR` (`/data`), `LISTEN_ADDR` (`:8080`), `NODE_BINARIES_DIR` (`/downloads`) and `GITHUB_API_URL` (`https://api.github.com`); the compose file sets them for you.

## HTTPS: Tailscale, Cloudflare Tunnel, a proxy

The compose file publishes the server on `127.0.0.1:${HOST_PORT}` and nothing else. Put an HTTPS front in front of it and set `PUBLIC_URL` to the address people use:

- Tailscale (untested here): `tailscale serve --bg 8080` on the server machine gives `https://<machine>.<tailnet>.ts.net`.
- Cloudflare Tunnel (untested here): see below. It makes the farm reachable from the internet.
- Caddy on the same machine: `farm.example.com { reverse_proxy 127.0.0.1:8080 }`.
- nginx: proxy to `http://127.0.0.1:8080`, and for `/api/events` (live updates) turn off buffering: `proxy_buffering off;`.

Behind a proxy every browser appears to come from the proxy's address, so the login limit (10 bad attempts a minute per address and email, 30 per address) would lock you out after a few typos. Set `TRUST_FORWARDED_FOR=true` in `.env` so the server uses the client address your proxy appends to `X-Forwarded-For`. Only do this when the server is reachable through that proxy alone.

### Cloudflare Tunnel

For people without a private network. Untested here; the steps follow Cloudflare's documentation as of December 2026.

With your own domain on Cloudflare:

1. Finish the first-run setup of the farm (your admin account) before you expose it.
2. In the Cloudflare dashboard: **Networking > Tunnels > Create Tunnel**, and run on the server machine the connector command it shows.
3. Add a **Published application** route: your hostname, service `http://localhost:8080`.
4. In `.env` set `PUBLIC_URL=https://your-hostname` and `TRUST_FORWARDED_FOR=true`, then `docker compose up -d`.
5. Workers that already exist: `farm-node set-server https://your-hostname`.

Know before you do it:

- **The sign-in page is now public.** Use a long, unique password.
- **Cloudflare Access** in front of the whole farm stops workers: `farm-node` cannot send its service token. If you use Access, leave `/api/node/`, `/api/steps/`, `/install.sh`, `/install.ps1`, `/dl/` and `/healthz` without it. Workers sign their requests with their own key.
- **A quick tunnel** (`cloudflared tunnel --url http://localhost:8080`, no domain) is only for a short try. Its address changes at every restart, so `PUBLIC_URL` and every worker would need the new one. It does not pass live updates (SSE): the dashboard then refreshes every 15 seconds and an open log every 3.

## Backup

You need three things: the **database**, the **data volume** (step logs and patches), and your **`MASTER_KEY`** (keep it in a password manager, apart from the backups).

```bash
# database
docker compose exec -T db pg_dump -U farm farm > farm-db-$(date +%F).sql

# data volume (find its name with: docker volume ls | grep data)
docker run --rm -v <project>_data:/data:ro -v "$PWD":/backup alpine:3 \
  tar czf /backup/farm-data-$(date +%F).tgz -C /data .
```

`<project>` is the Compose project name, by default the name of the folder (`agent-farm_data`). The data volume is the less critical part: without it tasks keep their history but old logs and diffs are gone.

## Restore

On a fresh install with the **same `MASTER_KEY`** in `.env`:

```bash
docker compose up -d db
docker compose exec -T db psql -U farm -d farm < farm-db-YYYY-MM-DD.sql
docker run --rm -v <project>_data:/data -v "$PWD":/backup alpine:3 tar xzf /backup/farm-data-YYYY-MM-DD.tgz -C /data
docker run --rm -v <project>_data:/data alpine:3 chown -R 65532:65532 /data
docker compose up -d
```

The dump restores into an empty database. The server runs as user 65532, hence the `chown`. After a restore, workers reconnect by themselves if the address is unchanged.

## Upgrade

```bash
# back up first (see above)
git pull
docker compose up -d --build
```

Database migrations run automatically at start and are forward-only: **keep the backup** if you want to go back. Update each worker with its install command **without** a token (`curl -fsSL <PUBLIC_URL>/install.sh | sh`); it replaces `farm-node` and restarts the service. A worker that is too old gets "upgrade required" and the same advice.

Update each model machine too: run `& ([scriptblock]::Create((irm <PUBLIC_URL>/install-llm.ps1)))` in PowerShell there, **without** a token. Until then a `farm-llm` from an older build may be refused and shows as offline.

To pin a version, set `APP_TAG` in `.env` before building.

### Upgrading to round 1 (from version 2 of the database)

Do it in this order, and expect that going back means restoring the backup, because the migration changes data. To go back in place: stop the server, drop and recreate an empty `farm` database (the dump does not load over the migrated one, existing tables conflict), load the dump, restore the data volume if needed, set `APP_TAG=before-round1` in `.env` and start the server from the tagged image without `--build`. Put the saved `farm-node` back on each worker and restart its service.

1. Wait for running tasks to finish (or cancel them). Queued tasks are fine.
2. Back up the database and the data volume (see above). Tag the current image and keep a copy of the current worker binary, because the build overwrites `agent-farm:latest`: `docker tag agent-farm:latest agent-farm:before-round1` and `cp ~/.local/bin/farm-node ~/farm-node.before-round1` (on each worker machine).
3. Update the server (`git pull`, `docker compose up -d --build`). The migration (`0003_round1`) runs at start.
4. Update each worker with its install command (`curl -fsSL <PUBLIC_URL>/install.sh | sh`). Until a worker is updated the dashboard shows "Update this worker" with the command and the worker takes no new steps.
5. Raise the worker's slots if you need more than one: a worker that was on `auto` now starts with **1 slot** until you set a number on its page in the dashboard. Any custom pipeline step with `slots: 2` or more, in a saved pipeline or in a queued task, waits as "needs N slots, the worker has 1" until you raise the slots or edit the step. Look for `slots:` in **Pipelines** and in queued tasks.

What the migration changes:

- The built-in `Default` and `Quick fix` pipelines, if you never edited them, are replaced by the new seeds (no `test` step, one slot each, subagents on). `Plan first` is added. Edited pipelines are kept; only the exact old line `{id: test, type: check, slots: 2, ...}` loses `slots: 2`.
- A project's **Test command** is no longer a setting. If it was set, it is appended to the project's instructions ("Local check command: ... Run it before you finish."). A check step with no script in an existing pipeline still works for that project: at task creation the legacy test command is copied into the task's check step. New tasks are refused when both are empty. If a custom pipeline already has a check step with no script, the old command now reaches the agent twice (in the instructions and in the check step); delete the "Local check command" line from the instructions if you do not want that.
- The project's **Setup command** is now the **Setup script** and runs with `bash -eo pipefail` (or `sh -e` when the image has no bash). A command that relied on errors being ignored, such as `a; b` where `a` may fail, now stops at `a`. Review your setup scripts and add `set +e` at the top (or `|| true`) where you want the old behaviour. The same holds for check scripts.
- New tasks need a pipeline: creating a project without a default pipeline leaves it empty, and New task asks you to choose.
- The log format of agent steps changed (marked records). Old logs are still shown, with a best-effort parser that hides JSON lines behind "Other events".

### Upgrading to round 2 (from version 3 of the database)

Round 2 adds project memory, the Agents page, tests with a prompt, project functions and an optional browser. Nothing running or queued changes, and existing workers keep working. Order:

1. Back up the database and the data volume (see above). Tag the current image (`docker tag agent-farm:latest agent-farm:before-round2`) and keep a copy of the worker binary (`cp ~/.local/bin/farm-node ~/farm-node.before-round2`) if you may want to go back.
2. Update the server (`git pull`, `docker compose up -d --build`). Running tasks continue; the server extends their leases at start. Migration `0004_round2` runs at start. It adds columns with constant defaults and new tables, so it is quick. The only rows it rewrites are the built-in pipelines you never edited. It is forward-only like the others: to go back, restore the backup into an empty database and start the tagged image.
3. On the first start the server builds a summary for each finished task in the background (`BackfillSummaries`; safe to repeat). Every finished task gets one and the Memory tab of a project lists them under "Finished tasks", but only the summaries of tasks whose changes you approved are given to agents. Look at the server log if the Memory tab stays empty for a project with finished tasks.
4. Workers are not required to update. A worker still on protocol revision 2 keeps getting every step it can run correctly (plan, agent, script checks, reviewer, pull request). It is not given a test with a prompt or a project function, and its page shows "An update is available" with the command. Update each worker when it suits you with `curl -fsSL <PUBLIC_URL>/install.sh | sh`.
5. A worker set up before the browser was on by itself has none: run `farm-node setup --browser` on it (about 1.1 GB, built once) so that steps with an agent can open pages. A later `setup` never turns it on by itself; a first one without questions does.
6. Open a project and run "Set up project" once (it needs an updated worker, see step 4). It imports the repository's rules, skills and helpers and suggests what is missing; you approve each item.

What changes for you:

- **Memory.** New tasks ask the Code agent for up to 3 facts (switch off per project or per task). Nothing is saved until you approve it, and an item can be approved only after its task is completed or waits for approval. Tasks that exist now do not ask. Facts are suggested by the Code agent itself, not by a separate step with its own model, so there is no extra paid run.
- **Project page.** The project settings are split into Overview, Memory, Agents, Skills and Settings. The old "Project instructions" field is the project's **Rules** on the Memory tab (same column, same place in the prompt). Existing skills stay as they were: they are not offered to every step until you tick "Offer to agents".
- **Researcher and Adviser** now run on exact models, Haiku 5.5 and Opus 5.6 (they were the aliases `haiku` and `opus`). Change them on the Agents page. Full model IDs need Claude Code 2.1.354 or newer; the bundled runner image has it, a custom `runner.image` must too.
- **Pipelines page.** The diagram is replaced by the step cards and a coloured YAML editor. The built-in pipelines you never edited are rewritten with one field per line, with the same steps; pipelines you edited are unchanged. A saved pipeline that names a helper that does not exist cannot be saved until it is fixed.
- **Connections.** The Git accounts page is now Connections (`/connections`; the old address redirects).

### Upgrading to round 3 (from version 4 of the database)

Round 3 makes every step of a pipeline optional, adds your own components, editable shared texts, the farm as files, the pages Alerts and FAQ, and the pipeline Research. Running and queued tasks continue. Order:

1. Back up the database and the data volume (see above). Tag the current image (`docker tag agent-farm:latest agent-farm:before-round3`) and keep a copy of the worker binary (`cp ~/.local/bin/farm-node ~/farm-node.before-round3`) if you may want to go back.
2. Update the server (`git pull`, `docker compose up -d --build`). Migration `0005_round3` runs at start and is quick. It is forward-only: to go back, restore the backup into an empty database and start the tagged image.
3. Update the workers when it suits you (`curl -fsSL <PUBLIC_URL>/install.sh | sh`). A worker of revision 3 keeps everything it does today; only steps with special file rights, such as Research, wait for an updated one. Revision 2 also gets no tests with a prompt and no project functions, as before.

What changes for you:

- **Cost.** A step without its own model used the default of your account or of the worker. It now runs on the model of its component: Planner Opus 5.6 high, Coder Sonnet 5.6 medium, Reviewer Sonnet 5.6 high, Tester Sonnet 5.6 medium; in Codex GPT-6.2 Sol. Change it on the Agents page. A `model:` in a worker's `config.yaml` no longer has an effect on Claude and Codex steps.
- **Helpers.** A helper without a model used the model of its caller and now runs on Sonnet 5.6 medium. Researcher and Adviser may use every tool the step has, also if you edited them but left their tool list as it was. A list you changed is kept.
- **Agents you edited** keep your changes. The fields you did not touch now follow the built-in ones, also after later updates.
- **Pipelines** you never edited get a description line; the others stay as they are and take the same path as before. The built-in ones still ask before a push. A pipeline of yours can now push without asking, if you remove the approval or let an agent work after it; the farm warns.
- **Prompts** of the planner and the tester have a new order, and a later agent step now receives the reports of the agent steps before it.
- **New:** the pipeline Research and the component Analyst (not added if you have a helper named `analyst`), **Files** on the Pipelines page. Download the files once after the upgrade: they are a readable copy of how your farm works.

### Upgrading to the local-model and questions release (migrations 0010 and 0011)
- **Order:** the server first (it runs the migrations), then each model machine (`farm-llm`), then each worker (`farm-node`). A worker below protocol revision 7 keeps working; it only cannot be given local models from the dashboard until it is updated (its page says so).
- **Questions are off now.** Components you added yourself (kind component, with a step type) that had no "may ask" value of their own, or the value that used to be usual for their step type, now never ask (questions are off everywhere by default). The upgrade does not restore the old behaviour. To let one ask again, set "Can ask" in the component (Agents page) or in the step settings.
- **Time limit:** see the notes of the time-limit change (default 8 hours).

### Upgrading to the services release (migration 0015, protocol revision 9)
- **Order:** the server first (it runs the migration, which only adds tables and is quick), then the workers. Back up the database first, as with every migration; it is forward-only, so going back means restoring the backup.
- A worker below revision 9 keeps working. It stops taking the agent and check steps of a project **only after** that project gets its first service; the task waits and its page says "Update this worker". Plan, reviewer and pull request steps are not affected.
- Project secrets in the Compose text (`${NAME}`) need a worker of revision 10, like the farm release that added them (no migration). A step whose services use a secret waits for such a worker ("Update this worker"); service steps without secrets still run on revision 9.
- Services need nothing else on the worker than Docker. The images of started services are downloaded on first use and stay in Docker; remove them with `docker rmi` when you do not need them. A service takes memory on top of the slots of its step.
- Services are not in the farm files and not in a backup of files: they are in the database, with their secrets encrypted by the `MASTER_KEY`.

### Upgrading to the commit authors release (migration 0016)
- **Order:** the server only. The migration adds a table and four columns and is quick; no protocol change, so workers need no update. It is forward-only: back up the database first.
- Existing tasks keep the farm's own author and a written text. From now on the pull request text holds the task and the Summary of the report, not Decisions, checks or a link to the farm.

### Upgrading to the retry release (migration 0017, protocol revision 12)
- **Order:** the server first (the migration only widens a check on the notes and is quick; forward-only, so back up the database first), then the workers. A worker below revision 12 keeps working, but the changes of a step you cancel on it, or that ended in an error there (timeout, out of memory, harness failure, `farm-node stop`), are not kept: a retry then starts that step again from the changes the task had before. A newer worker with an older server ends a canceled step silently as before.
- A canceled task can be retried now, from a step of your choice and with a message; a failed one may be retried from an earlier step too, also after the round limit or the time limit (give a larger limit when it is used up). Steps already passed stay; the changes, reports and notes are kept. When you cancel a step, **Retry** waits up to a minute for the worker to send its changes.
- A log gets a small `.times` file next to it (one line per second at most) so the dashboard can show the time of its lines; older logs show none.

### Upgrading to the disk release (migration 0018, protocol revision 13)
- **Order:** the server first (the migration makes `cache_clears.project_id` nullable and adds a `kind` column and a check; it is quick and forward-only, so back up the database first), then the workers. A worker below revision 13 keeps working: its page says "Update this worker to see its disk", its memory line shows no file cache, and the tokens of its runs have no split by model. The server never sends such a worker a clear of a kind.
- The worker page has a **Disk** card (repository copies, step folders, step logs, old containers, unused images, Docker build cache) with **Clear** for each. Service images pulled before this version are not listed (the worker did not write them down); remove those with `docker image rm`. Several workers on one machine share Docker's images, so clearing on one can remove a browser or OpenCode image that another uses.
- The Docker build cache belongs to the whole machine, not only to the farm; **Clear** asks first, and `farm-node clean` does not touch it.
- **Memory.** The worker page shows used memory and the file cache apart, so it can be compared with a hypervisor (Proxmox counts the file cache as used). `ram_free_mb` is still what Linux calls available.
- **Tokens.** The task's Details have a Tokens card by model and kind of token. Runs from before, or from an older worker, show only their sum (the cached part is not recorded).

### Upgrading to the alerts release (migration 0013)
- The server creates the table `read_alerts` (alerts marked as read). Nothing else to do; workers need no update. Going back means restoring the backup, as with every migration.
- A local model that does not answer or is not loaded is no longer an alert; the dashboard shows it as Offline.

### Published images

`.github/workflows/docker-publish.yml` builds `linux/amd64` and `linux/arm64` images and pushes them to `ghcr.io/<owner>/<repo>` when you push a tag (`git tag v0.1.0 && git push origin v0.1.0`). The image tag is the git tag, with the `v` (`v0.1.1`; also `v0.1`, `latest` and `sha-<commit>`). Only the first release differs: its image is `0.1.0`, without the `v`. Nothing is published until you push a tag, and `docker-compose.yml` builds from source by default; to use a published image replace its `build:` block and `image:` line.

## Password reset

```bash
docker compose exec server /server reset-password you@example.com
```

It asks for the new password twice and ends all sessions. It needs a terminal; from a script, pipe one line: `printf '%s\n' "$NEW" | docker compose exec -T server /server reset-password you@example.com`.

## Moving or removing a worker

- Remove it from the dashboard (Worker page) and run `farm-node uninstall` on the machine. A task that was running there, or waiting for it to come back, now asks what to do (retry on another worker, from the step it was at or an earlier one); a removed worker is never waited for.
- Wrong server address: `farm-node set-server URL`.
- Worker was removed in the dashboard but still runs: `farm-node doctor` says the key was rejected; reconnect with `farm-node setup --server URL --token reg_...`.

## Browser tests

`make test-browser` builds the optional browser layer on the bundled runner image and checks that Chromium opens a local page and writes a PNG under the real container limits. It downloads about 1 GB and tags a throwaway image; it is a separate switch (`FARM_BROWSER_TESTS=1`) and not part of `make test-docker`. Set `FARM_TEST_BROWSER_BASE` to use another base image.

## Disk

Step logs and patches live in the `data` volume (a log is kept to 50 MB per step). Workers keep a git cache and failed step folders (24 hours, without the copy of the Codex login): Project, Settings, Cache shows how much a project takes on each worker and clears it from the dashboard (a worker needs revision 8; it is stored in the database, so a restart of the server or an offline worker does not lose the request), and `farm-node clean` on the machine shows what it would free before deleting. The **Disk** card on the page of a worker shows everything a worker keeps, Docker's containers, images and build cache included, and clears each kind (a worker needs revision 13; the build cache belongs to the whole machine). Upgrading: migration `0014_worker_cache.sql` runs by itself; workers of revision 7 keep working and show "Update this worker to see its cache". Docker keeps at most 100 MB of output per step container (two files of 50 MB). Nothing limits what a running step writes into its own folder: see the roadmap.

A step whose worker never reports `started` (stuck fetching the repository, for example) is failed by the server after 45 minutes (`setup_failed`, "The worker did not finish preparing the step"); on the worker every git call stops after 30 minutes, or when a transfer stalls for 3 minutes. Retry the task after you looked at that worker (`farm-node doctor`).

## Health

`GET /healthz` pings the database; the image has a Docker `HEALTHCHECK` (`/server healthcheck`).

## End-to-end test

`make e2e` is the best check after any change or upgrade of your own: it starts a throwaway farm with its own Postgres, installs two workers through the real installer, and runs 27 scenarios with a scripted agent (15 to 21 cover memory, project functions, the test step with a prompt, the Agents page, editing a pipeline and an older worker; 22 to 27 cover Research, own components, pipelines with no or two approvals, farm files, shared texts and a worker of revision 3). It needs `git`, `curl`, `jq`, `openssl`, `zip` and `unzip`. It uses its own Compose project name (`farm-e2e-<pid>`), a temp folder under `/tmp` and an image tag `agent-farm:e2e-<pid>`, and removes all of them at the end. It keeps a 20 MB image `farm-e2e-runner:1` as a cache (remove it with `docker rmi farm-e2e-runner:1`). `E2E_KEEP=1` leaves everything for debugging.
