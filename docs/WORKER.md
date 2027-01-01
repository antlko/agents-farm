# The worker (`farm-node`)

A worker is a machine that runs steps for the farm. The program is `farm-node`; the dashboard calls the machine a **worker**. It pulls steps from the server over HTTPS, runs agents and checks in Docker containers, and reports back. The server never connects to it, so a laptop behind a firewall works as long as it can reach `PUBLIC_URL`.

Every command has a one-sentence description and examples: `farm-node --help`, `farm-node <command> --help`.

## Install

Copy the command from the dashboard (Control room > **Connect worker**). It is `curl -fsSL <PUBLIC_URL>/install.sh | sh -s -- --token reg_...`. The token works once and lasts one hour.

`install.sh` supports Linux and macOS on amd64 and arm64, refuses to run as root, installs to `~/.local/bin/farm-node` and verifies the SHA-256 from the farm.

So that `farm-node` works as a command, the installer adds `~/.local/bin` to your `PATH` when it is not there, with one line ending in `# added by the farm-node installer`:

| Login shell | File |
|---|---|
| zsh (macOS default) | `~/.zshrc` (`$ZDOTDIR/.zshrc` if set) |
| bash (Ubuntu, WSL2) | `~/.bashrc`, and `~/.bash_profile`, `~/.bash_login` or `~/.profile` (the first that exists, else `~/.profile`) |
| fish | `~/.config/fish/conf.d/farm-node.fish` |
| other | `~/.profile` |

New terminals find `farm-node`; in the terminal that ran the installer use the `export` line it prints last. To fix an older installation, run the update command below. On Windows see the next section.

Run the same `install.sh` command **without** `--token` to update the program: it replaces the binary and restarts the service if there is one.

## Windows

**Untested: the script has never run on a real Windows machine.** The worker is the Linux program inside WSL2; there is no native `farm-node.exe`. Docker runs Linux containers there anyway, and the worker relies on Unix file locks, permissions and services that a Windows build would have to replace.

In PowerShell **as administrator** (Connect worker > Windows shows this command with a token):

```powershell
& ([scriptblock]::Create((irm https://farm.example.ts.net/install.ps1))) -Token reg_...
```

`install.ps1` installs WSL2 and Ubuntu when they are missing, turns on systemd, installs `docker.io`, `git` and `curl` in Ubuntu, adds your Ubuntu user to the `docker` group (this is root access inside Ubuntu), runs `install.sh` there and adds the Windows task **Agent Farm worker**, which keeps Ubuntu running while you are signed in. It may restart the Ubuntu distribution, which closes what else runs in it. The first time Windows can ask for a restart; run the command again after it (a token lasts one hour). WSL, the Ubuntu inside it and the Windows task belong to one Windows account: run the script as the account that will be signed in. An administrator window opened with another account's password installs everything for that other account.

| Switch | Does |
|---|---|
| `-Token reg_...` | Connects the worker. Without it the program is only updated |
| `-DockerDesktop` | Uses Docker Desktop through its WSL integration and installs no Docker in Ubuntu. When Docker Desktop is missing it is installed with `winget`; you accept its terms in its window. It starts only when you sign in and needs a paid licence in larger companies. Needed for a local model in the Strata desktop app. It stops if Ubuntu has a Docker engine of its own: remove it first (`sudo apt-get remove -y docker.io`), and on an already connected worker run the command without `-Token` |
| `-Distro NAME` | Another Ubuntu or Debian distribution (default `Ubuntu`) |
| `-NoAutostart` | No Windows task |

| Where | Use |
|---|---|
| Windows 11 (or Windows 10 2004 or newer) | The command above |
| Windows Server that works with nobody signed in | An Ubuntu virtual machine in Hyper-V with Docker, then the Linux command. No sign-in is needed and nothing is special about Windows |
| Windows Server 2022 or newer, with someone signed in | The command above, without `-DockerDesktop` (Docker Desktop does not run on Windows Server) |

Turn sleep off, or the worker stops while the PC sleeps. Commands such as `farm-node status` are typed in the Ubuntu window. To remove the worker run `farm-node uninstall` there, then in PowerShell `Unregister-ScheduledTask -TaskName "Agent Farm worker"`.

### Without questions (scripts, CI)

Questions are asked on the terminal (`/dev/tty`). For no questions at all pass `--yes` and flags:

```bash
curl -fsSL https://farm.example.ts.net/install.sh | sh -s -- --token reg_... \
  --yes --name my-server --slots 2 --agents claude --min-free-disk-gb 10
```

`--slots` is only the starting value for a new registration. After that the number of slots is changed on the worker's page in the dashboard; it reaches the worker with its next heartbeat and running steps are not stopped when it goes down. A worker that was never given a number starts with 1 (`auto` means "let the farm decide", and the farm starts at 1). The dashboard warns when the number is more than the machine's Docker CPUs and memory allow.

Flags of `farm-node setup`: `--server`, `--token`, `--name`, `--slots N|auto`, `--agents claude,codex,opencode,NAME=/abs/script`, `--min-free-disk-gb`, `--runner-image IMAGE`, `--allow-local-repos`, `--browser`, `--no-browser`, `--no-service` (saved as `no_service: true` in `config.yaml`; `doctor` then reports "Service: none" as fine), `--yes`. With `--yes` agents are not signed in; do it with `farm-node login`.

## Commands

| Command | Does |
|---|---|
| `setup` | First run, and reconnecting. Safe to run again |
| `run` | Run the worker in this terminal (the service does this in the background) |
| `status [--json]` | Online or not, the slot count received from the farm, busy slots, what runs, a **TO DO** list. Works when the server is unreachable |
| `doctor [--json]` | Checks the machine and prints the fix for each problem |
| `logs <task> [-f]` | The log of the task's latest step on this worker. Terminal escape sequences and control characters in the log are stripped before printing |
| `pause` / `resume` | Stop or start taking new steps. Running steps finish |
| `stop <task>` | Kill the task's running step on this machine |
| `login <agent>` / `logout <agent>` | Store or delete an agent's credential |
| `service install \| uninstall \| start \| stop \| status [--print]` | Background service; `enable` and `disable` are other names for `install` and `uninstall` |
| `clean [--yes]` | Shows what it would free (step folders, old logs, git cache, leftover containers and networks, old and untagged runner images, and the service images this worker pulled itself), then asks. It never touches an image a container uses, or Docker's build cache (that belongs to the whole machine, and `--yes` is used unattended). The same can be done from the dashboard: the **Disk** card on the page of the worker (every kind, the build cache too), or Project, Settings, Cache for one project |
| `set-server <url>` | New server address, same farm |
| `uninstall [--yes]` | Removes the service, `~/.farm-node`, farm containers, runner images, the program and the installer's `PATH` line (the line stays if `~/.local/bin` holds other programs) |
| `version` | Print the version |

Exit codes: `0` ok, `1` error, `2` wrong usage, `3` needs attention, `4` server unreachable, `5` not set up. Colour marks only errors and things waiting for you; `NO_COLOR` and a non-terminal turn it off.

## What a step runs

- **Scripts.** The project's setup script (every step whose component may change files, by default Code and tests; never a project function) and a check's `run` script are written to their own files and run with `bash -eo pipefail`, or `sh -e` when the image has no bash. The first failing line stops the script. Exit code 197 still means "setup failed"; exit code 198 means "the test script failed" (see below).
- **What a step may do with the files.** The assignment says `workspace`: `read` (mounted read-only, no setup script, no patch), `scratch` (writable, setup script, no patch) or `keep` (as Code: the changes are collected). It comes from the component of the step; by default a plan and a review are `read`, a test is `scratch`, Code is `keep`. The worker decides by itself what each value means, so it is a second check of what the server said, and an unknown value counts as `read`. A reviewer with `scratch` follows the tester's rule for the verdict: `run.sh` deletes any `review.json` before the agent starts, and a verdict counts only if the agent ended cleanly.
- **Test with a prompt.** A check with a `prompt` runs its script first, then an agent. The script's lines are shown live in the log; a line that starts with `{` gets one space in front so it is never read as an event of the agent. Anything the script leaves running (a web server) keeps running and writes to `/farm/home/script.log`, where the tester can read it. The script runs without the agent's credential variables, which prevents accidents only. If the script fails, the agent is not started and the step ends as rejected with "The script exited with code N." and the script's output goes back to Code. Then the agent runs like a reviewer: it writes `/farm/out/review.json` (a missing or invalid file gives "The tester did not write a valid /farm/out/review.json."). `run.sh` deletes any `review.json` the script left before the agent starts, and a tester that exits with an error never gives a verdict, whatever file is there; a process the script left running can still write the file later (SECURITY.md, point 16). The script's output goes through a named pipe that is appended to `script.log`, so such a process cannot overwrite the end marker, and a line like `echo x > /dev/stderr` cannot erase the lines printed before it. Start a Node server with its own log file (`node server.js > /tmp/server.log 2>&1 &`): Node makes a shared output non-blocking, and another command that prints much at once can then fail or lose lines; the log says when this may have happened. The live log waits up to 30 seconds for the end of a very long output; if it is cut, it says so and shows the last 200 lines, and `script.log` has everything. The agent may save screenshots, ignores `question.md`, and no patch is collected. A check without a prompt runs exactly as before and gets no agent credentials.
- **Project functions.** A step of "Set up project" or "Analyse project" has a read-only workspace, no setup script, no project secrets and no patch, and cannot ask questions (`question.md` is ignored with a log line). Other steps with a read-only workspace, such as Research, may ask when their component allows it.
- **Suggestions.** When the assignment asks for them, the worker reads `/farm/out/facts.json` (facts) or `/farm/out/proposals.json` (project functions) after a passed step. It decodes the JSON, masks each text field, then cuts to the limits (3 facts of 1000 bytes; 40 items; 768 KB in all) and sends them with the result; the log says "Sent N suggestions for the project memory." and what was left out. Invalid JSON is one log line, not a failure. An item with a `path` (an import) is accepted only for a project function and only for the fixed paths `AGENTS.md`, `CLAUDE.md`, `docs/agents/*.md`, `.claude/skills/*/SKILL.md`, `.agents/skills/*/SKILL.md` and `.claude/agents/*.md`; files are opened below the clone and links in any part of the path, special files, files over 64 KB and non-UTF-8 files are refused.
- **Report.** The agent writes `/farm/out/report.md`. The worker reads it (at most 256 KB), masks secrets, cuts it to 32 KB and sends it with the result. If the file is missing or empty, the harness's last message is sent as the report and marked so. The model the agent says it used is reported too.
- **Screenshots.** PNG and JPEG files in `/farm/out/artifacts` (regular files, at most 10, 5 MB each, 20 MB in all) are uploaded after an agent step. A bad file is skipped with a `[farm]` log line; an upload failure never fails the step.
- **Model, effort, skills, helpers.** The server writes the file with the helpers and the worker stores it as it is: `/farm/in/agents.json` for Claude. Only that name or `<name>.toml` is accepted, at most 1 MB together; anything else fails the step. Claude gets `--model`, `--effort`, `--agents /farm/in/agents.json` and the two environment variables that limit subagents; Codex gets `-m` and `-c model_reasoning_effort=...`. Codex steps run without helpers: the worker could store their files in the `agents` folder of the Codex home, but the server does not send any, because nobody has confirmed that `codex exec` starts them. Skills are written to `/farm/in/skills/<name>/SKILL.md`. The exact Claude syntax is built from the research notes and is not confirmed with the real CLI in this container.
- **Services.** A step of type agent or check can come with services from the project's or the worker's Services list (revision 9). The assignment then holds two things: `env`, plain values of existing services (a host name, a port), and `services`, a typed list of containers to start. Secret fields of existing services are in `secrets` and come through the secrets call like project secrets. The worker does not run `docker compose`; it checks the list again (the same code the server used) and runs each service with plain `docker run`:
  1. **Prepare.** Missing images are pulled before the server is told the step started, so a long pull falls under the server's 45-minute limit for preparing. A pull that fails ends the step with `service_failed`. Pulled images stay on the worker. The worker writes down the ones it pulled itself (not an image that was on the machine before); `farm-node clean` and the Disk card of the dashboard list and remove those, without force, so an image a container uses stays. Images pulled before revision 13 are not written down: use `docker image rm` for them. Several workers on one machine share Docker's images, so clearing on one can remove a browser or OpenCode image that another uses (it is built again).
  2. **Start.** The step's network is recorded in `state.db` and then created. The services start in `depends_on` order, one after the other. A service is ready when its health check says `healthy`, or, for an image without a check, after it has run for 2 seconds. All the services together get 120 seconds. Only then the step container starts. The step reaches a service by its name (`postgres`), a network alias in the step's own network.
  2b. **Project secrets in the text (revision 10).** `${NAME}` in a service's `environment` or `x-farm-env` is replaced by the value of that project secret. The names come in `Assignment.Secrets` (the step also gets them as variables) or in `Assignment.ServiceSecrets` (only the services use them: not step variables); both are fetched with the secrets call before anything starts. A reference without a value fails the step before a container starts (`setup_failed`). The values are masked everywhere, also in the service log tail, and are part of the patch check. A service container keeps the ones it uses as `FARM_SECRET_<NAME>`, so that after a restart the worker reads them back (before it uploads any output) and masks them even when the secret was changed or deleted on the farm.
  3. **Password.** The worker makes one random password (24 bytes, hex) per attempt. `${FARM_PASSWORD}` in a service's `environment` and in the variables it gives the step is replaced by it; `$$` is a plain `$`. The step container gets it as `FARM_PASSWORD`. It is added to the log masker and read back from the container after a restart. It is not checked in a patch: it is worthless after the step.
  4. **Variables of the step container**, in this order, later ones win: the base ones (`HOME`, `FARM_*`), the plain values of existing services, what the started services give the step (`DATABASE_URL`), `FARM_PASSWORD`, the project's and the services' secrets, and the agent's own credential. A name that comes from two sources, or is reserved (`ANTHROPIC_*`, `CLAUDE_*`, `CODEX_*`, `OPENAI_*`, `OPENCODE_*`, `DOCKER_*`, `FARM_*`, ...), fails the step before anything starts.
  5. **localhost.** When a value the step gets contains `host.docker.internal`, the worker adds `host.docker.internal:host-gateway` to the step container (Linux needs it; Docker Desktop has the name already).
  6. **End.** After the result (success, failure or stop) every container of the attempt and the network are removed by label. A service that exits or does not become ready gives `service_failed`; the step log shows the last 30 lines of the service (masked) and the message the last one. A stop while the worker pulls or waits ends the step the same way as a stop of a running step.

  Memory of a service is **on top of** the step's slots (512 MB unless the Compose text says `mem_limit`, 64 MB to 4 GB). The farm does not plan for it: a worker that runs several steps with services at once needs that much more RAM. A service has one CPU, 512 processes, no mounts, no published ports and no restart policy; its data folder is a `tmpfs` that counts towards the memory limit and is gone with the container. The flags are in SECURITY.md, point 27. The janitor (the daemon's automatic clean) also removes a **running** service container whose step is not active any more, so a crash cannot leave a database running for ever; a running step container is still left alone. A worker restart while the services start gives the step back to the farm (`draining`, no attempt used) and removes them; a restart while the step runs resumes it and keeps its services.
- **Network.** A step's container is on its own bridge network, with all capabilities dropped and `no-new-privileges`, but the network is open: it reaches the internet and your LAN. With Docker Desktop (macOS, Windows) it also reaches services that listen only on `127.0.0.1` of this machine, such as a local database or the farm's dashboard port, through `host.docker.internal`. A tester with a browser can open them too. Keep nothing on this machine that a step must not touch, or run the worker on a separate VM. See [SECURITY.md](SECURITY.md), points 2 and 19.
- **Slot release.** When the farm has accepted a step's result, its slot is free at once; removing the container, network and folder happens afterwards in the background (waited for on a normal stop, finished at the next start). A Codex login that was refreshed is copied back before the result is sent, but only when it still is the same login: the same kind and account, non-empty access and refresh tokens, no new keys and, in a JWT, the same account. Otherwise the stored login stays and the log of the worker says why. What remains is in SECURITY.md, point 23.
- **Log format.** Agent-step logs mark every record with a control character and a kind letter (message, tool call, tool output, error, status, farm line, other text) so the dashboard can show them without guessing. `farm-node logs` translates the markers into readable prefixes. Older logs have no markers and are shown with a best-effort parser.

## Pause from either side

`farm-node pause` and the dashboard's **Pause** are separate. The dashboard shows who paused ("Paused by the machine" or by the dashboard). `farm-node status` says which one is active and how to resume it. The dashboard's pause reaches the worker with its next heartbeat (up to 10 seconds).

## Agents and sign-in

**Switching accounts.** `farm-node login claude` again replaces the stored sign-in; `farm-node logout claude` only forgets it (it does not revoke the token at the provider). Either one also drops the old account's usage limit, and a running worker picks the change up without a restart. A step already running keeps the old credential. `claude setup-token` issues a token for the account you sign in with there, so sign in with the other subscription first.

`setup` asks which agents the worker offers: `claude`, `codex`, `opencode`, several separated by commas (`claude,opencode`); a typo is asked again. Each is a **profile** the pipeline can name (`profile: claude`). To add one later run `farm-node setup --agents codex`; the others stay.

**OpenCode** has no sign-in: it needs the address of a [model server](#local-model-optional). `setup` asks for it and makes a profile named `opencode` (without questions: `--agents opencode --local-url URL`). Skip the address if you only use a [model machine](MODEL-SWITCHING.md): no profile is made then, and none is needed.

- **API key (recommended).** `farm-node login claude` asks for a key. Create a dedicated key with a spending cap. For scripts: `printf %s "$KEY" | farm-node login claude --key-from-stdin`. `--key-from-stdin` reads all of stdin. The menu says an API key starts with `sk-ant-api` and a subscription token with `sk-ant-oat`; `login` goes by the prefix: a token given to option 1 is explained and then goes through the same notice and typed `yes` as option 2 (on `no` nothing is stored and you can paste an API key), and an API key given to option 2 is stored as an API key. `--key-from-stdin` with a subscription token fails and asks you to run the interactive `login` and choose option 2.
- **Subscription.** Claude: run `claude setup-token` yourself and paste the token. Codex: `farm-node login codex` runs `codex login --device-auth` in the runner image. Both ask you to type `yes` after a notice, and the profile runs one step at a time. **Whether an unattended queue on a personal subscription is allowed by the vendor's terms is not settled. It is your decision.**
- **Pasting a secret.** The token from `claude setup-token` is long and wraps over two lines in a terminal. `login` reads the whole paste (several lines are joined, all whitespace is removed, nothing is echoed, nothing is left in the terminal for the shell), and `--key-from-stdin` does the same with a wrapped value. A Claude value that does not start with `sk-ant-` or is shorter than 90 characters is not saved silently: `login` explains that it looks cut off and asks you to paste again (empty paste gives up); with `--key-from-stdin` it fails unless you add `--accept-unusual-key`. Exact length is not checked.
- **What "signed in" means.** `login`, `doctor` and `status` only say the credential is **stored**. It is checked when the first task runs; a rejected one shows **sign in required**.
- The credential is stored in `~/.farm-node/credentials/` (mode 0600). The server only learns "signed in" or not. `farm-node` never reads `~/.claude`, `~/.codex` or the Keychain.
- **Not tested:** no real `claude` or `codex` job has been run through the farm yet.

A profile that hits a usage limit pauses itself until the reset, and the step is released with the work done so far (its patch is uploaded first, so the next worker continues from it); one that is rejected shows **sign in required** until `farm-node login`.

The worker records the reset time it believes: the time the agent named; only when the agent named none, the latest reset of a window its runs saw used up (`rejected`), where a window of one model family counts only for a step that runs that family (a used-up Opus week does not hold back Sonnet); and when it knows nothing, 60 minutes. A status `critical` is read as a warning (it may mean nearly full), never as used up. It sends that offset in the result (`limit_resets_in_s`, additive) and in the next hello (`available_in_s`) and waits for it. The server keeps a reset the worker reports and uses its own 60 minutes only for a worker that says nothing; it never shortens a later time that came first, and never believes more than 31 days. **Try again now** (the task page, `POST /api/tasks/{id}/try-again`) ends a wait early: for each profile of the project's workers that the farm holds as `limit_reached`, the farm forgets the limit, puts the third instruction `clear_limit` (a profile name, nothing else) in the worker's heartbeat answer, and the worker forgets the limit and the used-up windows of that profile and says so in its next hello. A worker below revision 7 is named in the answer and waits for the reset; an offline one gets the instruction when it is back. A run released with `usage_limit` counts nothing against the task's time limit (`TaskRunSeconds`, `OverTimeTasks`). The queue text of the waiting task names the sign-in and the used-up window (session, weekly, weekly for one model, the last only when it applies to the step's model) and, only when a used-up window gave one, "It resets" with the time (UTC); with no such time (Codex, or the worker's own 60 minutes) it says "The worker checks again at" instead, and for a weekly window it points to the usage settings of the provider (Claude `https://claude.ai/settings/usage`, Codex `https://chatgpt.com/codex/settings/usage`, both named on the providers' own help pages) to turn on usage credits there. Codex reports no window, so its text says only "usage limit". The farm never buys credits.

### Usage limits

After every agent step of a Claude **subscription** profile, the worker reads two things from the raw output: `rate_limit_event` (status, window type, reset time, `utilization`, and `unifiedWindows`: each window with its `utilization`, a fraction, and `resetsAt`) and, when present, a `usage_report` on an assistant message (windows with `percent` and `resets_at`, and `extra_usage` with the monthly cap and credits spent in cents). Every field is optional and read loosely. While the status is `allowed` Claude Code sends no top-level `utilization`; the numbers are only in `unifiedWindows`, which it takes from the headers of the answer and does not document ([anthropics/claude-code#91857](https://github.com/anthropics/claude-code/issues/91857)). The top-level `utilization` has no documented scale: a value below 1 is read as a fraction (0.42 is 42%), one above 1 as a percent, and exactly 1 as 100% only for a rejected window (otherwise no number). A window whose reset time has passed is no longer shown with its old percent. Nothing is asked of the provider and no model request is made to read a limit, so the data is only as fresh as the last run; the hello carries its age.

- The newest values are merged per window into `state.db` (key `limits:<profile>`). A window whose reset time has passed is dropped, one with no reset time after 2 hours, and the credit figure when the calendar month changes. `farm-node login` or `logout` clears them with the usage limit.
- They go to the server in the hello (`profiles[].limits`, offsets in seconds like `available_in_s`; additive, no protocol revision). The server bounds them (8 windows, 60 characters, percent 0..100) and the dashboard shows them in the Claude cell and in the dialog behind it.
- An API key has none. Codex: `codex exec --json` documents no rate-limit event and none is read; the cell stays "Ready".
- The server also adds its own cost estimate per worker (the `total_cost_usd` the agent reported, summed over the last 24 hours and 7 days; API prices, not a bill).
- **Not verified with a real Claude run of the farm:** `unifiedWindows` with a `setup-token` token (its shape is from the report above, seen with a claude.ai subscription), whether `usage_report` comes at all (it needs a claude.ai sign-in, not a `setup-token` token), and the scale of the top-level `utilization`.

## Files

Everything lives in `~/.farm-node` (change with `--home DIR` or the `FARM_NODE_HOME` environment variable, which is how you run **several workers on one machine**: give each its own home and name).

```
config.yaml   node.key   node.lock   state.db   credentials/   work/   cache/git/   logs/node.log   logs/steps/
```

`state.db` is also the link between the CLI and the running worker, so there is no local port.

```yaml
server: https://farm.example.ts.net
name: my-server
slots: auto                  # starting value for a new registration only; the dashboard sets the real number (a new worker starts with 1)
min_free_disk_gb: 10
allow_local_repos: false     # true lets projects use file:// repositories on this machine
profiles:
  claude: {harness: claude, max_concurrent: 2}
runner: {image: "", browser: false}   # empty image = the bundled one, built by setup; browser: see above
retention: {failed_step_hours: 24, step_log_days: 7, cache_max_disk_percent: 80}
```

A `model:` in a profile has **no effect on Claude and Codex steps** (a local profile uses it) since round 3: the farm always names the model, from the step or from its component. Change it on the Agents page.

Restart the worker after editing `config.yaml` (`farm-node service stop && farm-node service start`).

## Local model (optional)

This section is for a model that **one worker** always uses, set up by hand on that worker. To run a pipeline step on a model of a [model machine](MODEL-SWITCHING.md) nothing is typed on the worker: the assignment carries the address, the model, the context and the program (`assignment.local`, revision 5), the worker needs no profile, sign-in or key, and it builds the OpenCode image on the first such step when it is missing ("Preparing OpenCode for the first time"; a failed build fails the step with the log tail). Such a step never flags a profile of the worker (unreachable, limit, sign-in).

A profile can run on a model that you serve yourself instead of a subscription or an API key. Any local server that speaks the OpenAI format works: Ollama (port 11434), LM Studio (1234), llama.cpp (8080), vLLM (8000), [Strata](https://github.com/Niko1221/Strata) (8791, its sharing listener 8792), Basalt and others. None of them was tested for real; `farm-node doctor` checks what the server answers.

```bash
farm-node setup --local-url http://host.docker.internal:47831 --local-harness opencode
farm-node login local          # only when the server wants a key
farm-node doctor               # asks the server from inside a container
```

| Flag | Meaning |
|---|---|
| `--local-url` | The address as a **container** sees it. The model on this machine: `http://host.docker.internal:PORT` (Docker Desktop on Windows or macOS; on Linux Docker Engine the worker adds `--add-host host.docker.internal:host-gateway`). The model on another machine: `http://NAME:PORT`. Any host is allowed; plain `http` is expected. No user name or password in it. A trailing `/v1` is removed |
| `--local-harness` | `opencode` (default), `claude` or `codex` |
| `--local-model` | Default: the first id from `<url>/v1/models`, asked from inside a container (the path steps use) |
| `--local-context` | Context window in tokens, default 65536. Claude Code's system prompt is large: 64K or more |
| `--local-name` | The profile name, default `local`, or `opencode` with `--agents opencode` (not `claude` or `codex`) |

It works on a worker that is already connected, without a token, and keeps the other profiles. Run it again with other flags to change the profile.

In `config.yaml` it is a profile with an endpoint:

```yaml
profiles:
  local: {harness: opencode, endpoint: "http://host.docker.internal:47831", model: qwen3-coder, context: 65536}
```

- **Other servers.** Usual addresses (all untested for real, the worker only needs an OpenAI-compatible `/v1/models`): Ollama `http://host.docker.internal:11434` (it listens on `127.0.0.1` only unless started with `OLLAMA_HOST=0.0.0.0`; Codex needs `/v1/responses`, which Ollama has from 0.13.3), LM Studio `:1234` (turn on **Serve on Local Network** for another machine), llama.cpp `llama-server` `:8080`, vLLM `:8000` (`--api-key` for a key). For Claude Code the server must serve `/v1/messages`: Ollama, LM Studio, llama.cpp, vLLM, Strata and Basalt document it. Another server (Basalt, ...): give its address, `farm-node doctor` says what it does not answer.
- **Ports.** Seen on Strata desktop 0.2.40: the app listens on `127.0.0.1:47831`, its sharing listener on `0.0.0.0:47832`; the shared port answers `/v1/models`, `/v1/chat/completions`, `/v1/messages` and `/v1/responses`, and not `/api/native`. Its public source names 8791 and 8792; `strata launch` in a terminal serves on 8080.
- **Another machine.** Turn on sharing on the Serving page of the app and set an API key there (without one anyone on the network can use the model), or start `strata launch --access lan|tailscale --api-key KEY`; then `farm-node login local` on the worker. The worker needs only Docker. On a network you do not trust, the key and the code travel unencrypted over `http`; Tailscale is fine.
- **Windows.** A container reaches `127.0.0.1` of Windows only through Docker Desktop (`host.docker.internal`). Install the worker with the PowerShell command of Connect worker plus `-DockerDesktop`, which installs Docker Desktop when missing; then type the setup command in the Ubuntu window.
- **The key** is stored like other credentials, under the profile's name (`credentials/local.json`), never sent to the farm and hidden in logs. A profile is ready without a key.
- **No limits, no cost.** A local profile has no usage limits and no subscription logic; its cost is always 0. A rejected key or an unreachable server fails the step with the address and the fix, and a rejected key shows "sign in required" until `farm-node login local`. It takes one step at a time unless you set `max_concurrent`.
- **Model and helpers.** The steps' model and helpers are not used; the profile's model is. The step's own effort is (`assignment.effort`, revision 11; the component's is not sent).
- **Effort of a step on a model machine** (`assignment.local.effort`, revision 6) or on a local profile of the worker (`assignment.effort`, revision 11). OpenCode: `settings.reasoningEffort` on the model in `opencode.json`, which OpenCode 2.6.7 turns into `reasoning_effort` in the chat request; verified against a fake OpenAI server with the config the worker generates (the small model that names the session keeps its own `low`). Claude Code: `CLAUDE_CODE_EFFORT_LEVEL` and `CLAUDE_CODE_ALWAYS_ENABLE_EFFORT=1` in the environment and the settings file. Codex: `-c model_reasoning_effort="LEVEL"`. The last two are unit-tested only (no real Claude Code or Codex run). The worker refuses a level outside low, medium, high, xhigh, max.
- **OpenCode** (`@opencode/cli` 2.6.7, not the old `opencode-ai`) is not in the runner image. `farm-node setup` builds a layer `agent-farm-runner:<hash>-opencode` (on top of the browser image when the browser is on) only when a profile uses it. It runs as `opencode run --standalone --format json --auto -m local/MODEL` with a generated `opencode.json` in the step's home; the key reaches it through `{env:FARM_LOCAL_API_KEY}`, not in the file.
- **Claude Code** gets `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`, the model in all model variables, `CLAUDE_CODE_MAX_CONTEXT_TOKENS` and `CLAUDE_CODE_MAX_OUTPUT_TOKENS`. `CLAUDE_CODE_SIMPLE` is **not** set: it strips the tools and skills a farm step relies on. **Codex** gets `-c` options for a `local` provider with `wire_api="responses"` and `FARM_LOCAL_API_KEY`. Both are unit-tested on command and environment only.
- **Reachability.** The daemon probes every local profile from a container at start and about every 2 minutes, on its own, so a sleeping PC never holds up a heartbeat or a step. A server that does not answer makes the profile `unreachable` (the dashboard says **Offline**, not a problem or an alert; the server gives it no steps, queued tasks say why); a step that fails with a connection error flags it at once. It clears when a probe answers. A 401 (only 401) makes it `sign_in_required` until the key works. `doctor` asks `/v1/models` and, for Codex `/v1/responses`, for Claude Code `/v1/messages` (a 404 is explained). Text from the server is stripped of control characters before it is printed; the probe container has 128 MB, 32 processes and a 2 MB `/tmp`, and reads at most 256 KB.
- **The repository's config does not win.** Verified with OpenCode 2.6.7: an `opencode.json` in `/workspace` redirected the model (the key and the conversation went to its address). The step now sets `OPENCODE_DISABLE_PROJECT_CONFIG=1`, which stops that (verified; `OPENCODE_CONFIG_PROJECT_DISABLE=1` also did). With a git repository containing `AGENTS.md`, its text did **not** appear in the request in any mode I tried, so whether OpenCode reads it is unconfirmed. Claude Code is started with `--settings /farm/home/.farm-local/claude-settings.json` holding `env` with the address and model variables; by Claude Code's documented order the command line outranks the project's `.claude/settings.json`. **Not verified** (no real Claude run).
- **Files outside `/workspace`.** Verified: with `--auto` OpenCode reads `/farm/in/...` and writes `/farm/out/report.md` without a permission block.
- **Model not loaded.** The same probe reads the list in `/v1/models`. When the answer is 2xx and the list is readable, and a pinned model is not in it (or, with `--local-model auto`, the list is empty), the profile becomes `model_missing` (the dashboard says **Offline**, not an alert; queued tasks say why) and gets no steps. It clears when a probe finds the model, about 2 minutes after the model is loaded. A list that cannot be read (a client error such as 401 or 404, another shape, a body over 256 KB) flags nothing; a server error (5xx) counts as not answering, because a server with no model loaded often says so that way. `unreachable` and `sign_in_required` come first. This is how a model switched remotely on an LLM node (the page of a model machine) is noticed. A step that reaches a worker while the model is missing (`auto` and the list is empty, or the profile is already flagged) does not fail and uses no attempt: the worker flags the profile first, then releases the step with the reason `sign_in_required` (the way a local sign-in problem is released), so the server marks the profile until the next hello and the step waits. The step history then says the agent is not signed in; the log of the step has the real words.
- **One profile per model, from the dashboard.** To give one worker a model of a model machine as its own, use **Install to worker** on the machine's page or **Add model** on the worker's page. The farm puts an instruction in the answer of the worker's next heartbeat (`instructions`: `add_local` or `remove_local`, a profile name `local-<slug>`, the machine's share address without `/v1`, the model id on the share and the context; revision 7), and the worker answers with `instruction_results` (`done` or `failed` with the reason, shown in the dashboard). farm-node reads `config.yaml` again from disk, adds or updates that one profile (`harness: opencode`, `endpoint`, `model`, `context`), builds the OpenCode image when it is missing (a failed build is the failure text), saves the file atomically with every other profile as it was, sends a new hello and probes the new profile. It never touches a cloud profile, a key, a path or any other setting, and refuses a name that is not `local-...`, a profile that is not a local OpenCode one, an address with a user name, a query or a scheme other than http or https, and a model name with characters outside `A-Za-z0-9._:/@+-`. Both kinds are safe to apply twice. An instruction for an offline worker waits (state pending) and can be cancelled; one the worker took and never answered fails after 30 minutes. The newest request for a profile replaces an open older one. The machine of a profile made this way is kept by the farm (the worker keeps the address to itself), so the card shows it.
- **One profile per loaded model, by hand (optional).** The same thing by hand: `farm-node setup --local-url URL --local-harness opencode --local-model ID --local-name local-NAME` once per model; a pipeline step chooses the profile by its name. Steps that name a `machine` do not need this. A profile made by hand with another program is not removed by the dashboard.
- **Verified:** with OpenCode 2.6.7 against a fake server: the config above, a tool call that writes a file, the JSON lines, exit code 0 even when a tool call failed, 1 with an `error` event for an unreachable server (after about 85 seconds of retries) or a 401 (`provider.auth`). **Not verified:** the real Strata, Claude Code and Codex in local mode.

## The LLM node (`farm-llm`, optional)

A PC that only runs the model (a Windows, Linux or macOS PC with Strata, Ollama, LM Studio, llama.cpp, vLLM, Basalt or another OpenAI-compatible server) does not need Docker or a worker. It runs `farm-llm.exe`, a small console program that connects out to the farm, like a worker. Workers on other machines use the model through the address the server shares on the network; the requests do **not** pass through the node.

| Server | Models the farm shows | Load and unload from the farm | Memory |
|---|---|---|---|
| Strata (`--model-app strata`, port 47831) | installed and loaded | yes | VRAM and RAM |
| Ollama (`ollama`, 11434) | installed (`/api/tags`, cloud models left out) and loaded (`/api/ps`) | yes | not reported |
| Any other OpenAI-compatible server (`openai`: LM Studio, llama.cpp, vLLM, Basalt...) | what `GET /v1/models` lists, shown as loaded | no | not reported |

A thing a server cannot do is not offered in the dashboard (the load and unload routes answer 400 for it). Numbers a server does not give are null, never 0.

Create a token in the dashboard (Control room, **Connect worker**, **Only a model**) and run the line it shows: PowerShell on Windows, or on Linux and macOS `curl -fsSL <PUBLIC_URL>/install-llm.sh | sh -s -- --token lreg_...` (installs `farm-llm` into `~/.local/bin` without sudo, checks the SHA-256, runs `farm-llm setup --no-start` and then `farm-llm run` in that terminal). Linux and macOS have no autostart: start it again with `farm-llm run`. The binaries `farm-llm-{linux,darwin}-{amd64,arm64}` are served at `/dl/` next to `farm-llm-windows-amd64.exe` (Dockerfile, `make node-dist`). Data folder: `~/.config/farm-llm` (Linux), `~/Library/Application Support/farm-llm` (macOS). **Verified only** by tests on this Mac and cross-builds for linux and darwin: not run on a real Linux or macOS model machine. It downloads `farm-llm.exe` from `<PUBLIC_URL>/dl/`, checks the SHA-256, runs `farm-llm setup --no-start`, makes the Startup shortcut (`Agent Farm LLM node.lnk`, not with `-NoAutostart`), starts the node and checks that it runs. `farm-llm` itself starts no other program and makes no shortcut (`farm-llm setup` by hand gives no autostart); it only removes the shortcut (`uninstall`, `setup --no-autostart`). Run it again without a token to update. A killed copy leaves a fresh `run.lock`; a lock whose process is dead is ignored, and the script removes it. Setup forgets the old command state, so a re-registered machine takes commands from id 1 again. By hand:

```
farm-llm setup --server URL --token lreg_...    # also --name, --model-app strata|ollama|openai, --model-port, --share-port, --share-url, --no-autostart
farm-llm run | check | status | uninstall
```

- **Which server.** `setup` decides once; `run` never looks again. Without `--model-app` and `--model-port` it looks on the loopback of this machine in this order: Strata (47831, then 8791, `/api/native`), Ollama (11434, `/api/tags`), then an OpenAI-compatible server (`/v1/models` with a `data` list) on 1234, 8080, 9931 and 8000. With only `--model-port` it finds the kind on that port in the same order; with only `--model-app` it takes the usual port (`openai` has none: it looks on the four ports). It looks BEFORE it registers: when nothing is found the error names `--model-app` and `--model-port` and the token is not used up. The choice is kept in `config.json` (`model_app`, `model_port`); a config of an earlier version (`strata_port` only) reads as Strata. The share port is the model port plus one for Strata and the model port for the others (`--share-port` and `--share-url` override). Making a server reachable from other machines: Strata, **Share with other devices**; Ollama, start it with `OLLAMA_HOST=0.0.0.0`; others, start them on `0.0.0.0`; then allow the port in the Windows firewall. A server that answers 401 or 403 is reported as `needs_key` (farm-llm sends no key).
- **Use in pipelines.** The machine's models are one list (page: Models): what it has loaded, what is installed and ready, and the names added by hand (`PUT /api/llm-nodes/{id}/models`, up to 50 names; a name it does not list). A step may use any of them with nothing set up. A task whose pipeline names the machine holds it, so others wait; see [MODEL-SWITCHING.md](MODEL-SWITCHING.md). Manual load and unload answer 409 while it is held.
- **What it does.** Every 5 seconds it reads the server at `http://127.0.0.1:<port>` (no proxy, no redirects, small answers) and sends the memory (Strata `/api/monitor`), the loaded and the installed models (Strata `/api/native`; Ollama `/api/ps` and `/api/tags`; others `/v1/models`) and whether the sharing listener answers. The farm shows the machine offline after 20 seconds of silence.
- **Remote actions** (Strata and Ollama only). Load a model (replacing the loaded ones, or alongside) and unload one. One command at a time; each is delivered once and expires after 60 seconds if the PC does not pick it up. The node re-checks the model in Strata's own list, never forces, and shows the host's refusal as is. A load is done when Strata lists the model with the status `ready` (`loading` keeps waiting, `error` fails the command with the host's words; an instance that was already in error when the load started is asked again and does not end the new load at once). An unload takes every instance of the model and is done when they are gone (`unloading` still counts as there). **Ollama:** a load is `POST /api/generate` with `{"model": NAME, "keep_alive": -1}` and no prompt, which keeps the model in memory until it is unloaded (not for the usual five minutes); replacing first unloads the other loaded models (`keep_alive: 0`); an unload is `keep_alive: 0`. Ollama answers the preload only when the model is loaded, so it runs in the background for at most 10 minutes (the only call with a longer time) while the reports go on; its failure fails the command with Ollama's words. Ollama does not refuse an unload because a model is busy. A model name travels only in a JSON body, never in a path.
- **Context length.** A load may carry a context in tokens (1024 to 1048576; the dashboard offers 8,192 to 262,144 and "Server's choice", which sends nothing). It is saved per model of the machine's list (any of its models) and used for every load the farm does for a step, and it is preselected, not saved, in the manual Load of an installed model. farm-llm says it can apply one (`can_context` in the report; Strata and Ollama); an older farm-llm does not say it, and the page then hides the selects and says "Update farm-llm on this machine to choose the context", and the farm sends such a machine no context. A step whose model is loaded with another context is loaded again with the saved one before it starts (shown as a load in the task's machine runs); the farm believes a finished load of this model with this context whatever the server then reports, so it never loads in a loop. **Strata:** `args.context` of the load; when the model is already ready with another (or an unsaid) context it is unloaded first (the unload route, Strata's refusals shown as they are), because it is unknown whether Strata's "already ready" looks at the context; `instances[].askedContext` is read when Strata gives it. **Ollama:** a context given only at the preload is lost, because the agents call `/v1`, which cannot carry `num_ctx`. So farm-llm makes a copy of the model entry named `<model>-farmctx<N>` (`POST /api/create` with `from` and `parameters.num_ctx`, `stream: false`; the weights are shared, no extra disk) and preloads that name; the workers get it as the model id. The copies are shown as the model they are of (never as installed models of their own), unloading the model unloads the copy, and the farm deletes nothing from Ollama. With "Server's choice" nothing changes. Untested against a real Strata and a real Ollama: the range Strata accepts, whether its "already ready" ignores the context, `askedContext`, and Ollama's `/api/create` shape on your version are read from sources and documentation and run only against fakes.
- **Its data** is in `%LOCALAPPDATA%\FarmLLM` (the key, the last command id). `uninstall` removes the Startup shortcut and the key. The reason a run stops (a revoked key, "already running") is written to `farm-llm.log` in that folder, because the minimized window closes at once.
- **An antivirus may report `farm-llm.exe`.** It is not code-signed and each release is a new file that antivirus programs have not seen. Its properties (Details) show the name, the version and the publisher "Agent Farm"; that is plain text, not proof of who made it. Compare the file (`Get-FileHash`) with its line in `<PUBLIC_URL>/dl/SHA256SUMS`, then report a false alarm to the maker of the antivirus or allow this one file. Do not switch the antivirus off.
- **Unverified on a real PC.** Nothing was run against a real Ollama, LM Studio, llama.cpp, vLLM or Basalt: the Ollama routes and the shapes above are from its documentation and a fake. The Strata routes (`/api/native/operations`, `/api/native/instances/<id>/unload`, the `multiple` flag), the refusal texts, the Windows installer, the Startup shortcut, SmartScreen for the unsigned exe and the Windows Firewall are not run on a real Windows PC. `make e2e` scenario 28 runs the program against a fake Strata (`test/e2e/fakestrata.go`) and scenario 29 against a fake Ollama and a fake plain OpenAI-compatible server (`test/e2e/fakeollama.go`).

## Browser (optional)

Every step that runs an agent (plan, agent, reviewer, check with a prompt) gets the browser when its worker has one, unless the step says `browser: false`. `needs: [browser]` in a pipeline makes the step wait for a worker that has one; without it any worker may take the step. The first `setup` adds the browser: it asks, and Enter means yes (no with your own `--runner-image`). With `--yes` nothing is asked and the first setup adds it too, unless `--no-browser` is given or there is a `--runner-image` of your own. Later runs never change the choice by themselves. To change it:

```bash
farm-node setup --browser       # builds agent-farm-runner:<hash>-browser, about 1.1 GB, once
farm-node setup --no-browser    # turns it off; farm-node clean removes the image
```

It is a layer on top of the worker's own runner image (bundled or `runner.image`) with Chromium and `@playwright/cli` 0.1.27, saved as `runner: {browser: true}` in `config.yaml`. The worker reports the `browser` capability only when it is configured and the image exists, so a step that needs a browser goes to another worker. Configured but missing is a warning ("The browser image is not built. Steps that need a browser go to other workers."); the fix is `farm-node setup`. `doctor` shows one Browser line. A custom `runner.image` must be Debian or Ubuntu with Node, because the layer installs the browser with the system's package manager.

Chromium runs under the container's usual limits (no capabilities, `no-new-privileges`, non-root) and therefore **without its own sandbox**; see [SECURITY.md](SECURITY.md). The tester is told to run `playwright-cli` from outside `/workspace`, to save screenshots with `--filename=/farm/out/artifacts/<name>.png`, and to ignore the 404 for a missing favicon. The install step uses `playwright-core`'s own `install --with-deps chromium` (`--only-shell` does not work). The browser test is `make test-browser`; it has been run on arm64 only.

## Revisions

The worker and the server agree on a protocol revision. An older worker keeps working: it gets every step it can run correctly, and its page says "An update is available" with the update command.

| Revision | Added | Without it the worker is not given |
|---|---|---|
| 13 (disk, memory, tokens by model) | `cache.storage` and `cache_clears[].kind` (the Disk card), `ram_cache_mb` in the heartbeat, `usage.models` in a result | an older worker works as before; its Disk card says "Update this worker to see its disk", its memory line has no file cache, and the tokens of its runs have no split by model |
| 12 (work kept) | a step that ends in an error or is canceled sends the changes made so far | an older worker works as before; the changes of a step you cancel on it, or that ended in an error there, are not kept |
| 11 (effort on a local profile) | `assignment.effort` also counts for a local profile of the worker | steps on such a profile with an `effort` |
| 10 (secrets of services) | `assignment.service_secrets`: `${NAME}` in the text of a service | steps whose services use a project secret |
| 9 (services) | `assignment.env` and `assignment.services`: existing services and services the worker starts | agent and check steps of a project that has services (the page says "Update farm-node on this worker") |
| 7 (instructions) | `HeartbeatResponse.instructions` and `HeartbeatRequest.instruction_results`: the dashboard's Install to worker, Add model and Remove | local models added or removed from the dashboard (the page says "Update farm-node on this worker") |
| 6 (effort on a model machine) | `assignment.local.effort` | steps with `machine` and an `effort` |
| 5 (model machine) | `assignment.local`: a step on a model machine needs no profile on the worker | steps with `machine` |
| 4 (round 3) | `workspace` and the helper files of an assignment | steps with special file rights, such as Research |
| 3 (round 2) | tests with a prompt, project functions, suggestions, helper effort, the browser | also tests with a prompt and project functions |
| 2 (round 1) | slots set from the dashboard, plans, reports, skills | |

 A worker below revision 2 gets "Update this worker" and no steps. A new worker resumes steps written by the old version, and works against an old server (it sends `proposals` only when asked).

## The runner image

Steps run inside `agent-farm-runner:<hash>`, built locally by `setup` from a Dockerfile bundled in the program: Debian, git, Go 1.26, Node 24, Python 3, make, ripgrep, jq and pinned versions of the Claude Code and Codex CLIs. The versions are pinned and go stale; a new `farm-node` brings new ones. A custom image needs Claude Code 2.1.354 or newer, because components and helpers run on full model IDs such as `claude-opus-5-6`.

Other languages (Rust, Java, ...) need your own image: build it with `git`, `sh` and whatever your project needs plus the agent CLIs you use, then set `runner: {image: my-image:1}` in `config.yaml` (or `setup --runner-image my-image:1`). The e2e test uses a 20 MB Alpine image with only `sh` and `git`.

## Background service

```bash
farm-node service install      # installs and starts it
farm-node service status       # exit 0 running, 3 installed but stopped, 1 not installed
farm-node service install --print    # shows the file and commands without changing anything
```
**Turning autostart off.** During installation answer `n` to the service question, or add `--no-service` to the install command. Later run `farm-node service disable` (`service enable` turns it back on). The choice is remembered: running `setup` again does not bring the service back unless you say yes. `service stop` only stops it until the next login or restart. Without the service the worker runs while `farm-node run` is open.


- macOS: a LaunchAgent under `~/Library/LaunchAgents` (covered by unit tests; not yet run on a real Mac, because the project's tests never install a service on the development machine).
- Linux: a systemd **user** unit. systemd stops the services of a user at the last sign-out and starts them at the first sign-in, unless *lingering* is on for that user. `service install` and `service start` turn it on (`loginctl enable-linger`), without asking for a password. If the system refuses, they print the command to run once: `sudo loginctl enable-linger $USER`; until then `farm-node doctor` warns. Removing the service leaves lingering on (off: `sudo loginctl disable-linger $USER`). Covered by unit tests only.
- The current `PATH` is stored in the service so `docker` is found.
- `farm-node run` prints one line when it takes a step and one when it finishes (task id, no secrets).
- Secret values reach the container through a 0600 env file in the temp folder, removed after the run; the Docker client itself gets only the real environment. Secret names that would change Docker or tool behaviour (`PATH`, `HOME`, `DOCKER_*`, `GIT_*`, `SSL_*`, `*_PROXY` and similar) make the step fail with a clear message.
- If the machine sleeps, a step in progress waits; if it sleeps longer than the lease the server treats the step as lost and applies the task's policy (ask, wait or retry). Give long tasks to always-on machines.

## Restarts and crashes

If `farm-node` is killed or the machine restarts, steps keep running in their containers. On start the worker finds them by label, replays the container log from the beginning and continues uploading, so the log is complete. Docker keeps at most 100 MB of a container's output (two files of 50 MB); a step that printed more than that and is picked up again after a restart has only the newest part replayed. The secret values to hide are read from the container itself, because a secret may have been changed on the server meanwhile; if they cannot be read, the step fails and its output is not uploaded. This is tested (`make e2e`, scenario 6) when the worker is back within the lease (60 seconds by default). If it comes back later, the server has already re-queued the step; the worker learns that its attempt is stale, stops the container and sends nothing.

## Troubleshooting

`farm-node doctor` finds most things. Each line has a fix.

| Line | Meaning and fix |
|---|---|
| Docker is not running | Start Docker Desktop (or the Docker service), then `farm-node doctor` |
| Docker memory | Docker has less memory than the slots the farm gave this worker need: raise Docker's memory, or lower the slots on the worker's page in the dashboard |
| Update this worker | The farm needs a newer `farm-node` (the dashboard shows the command). The worker takes no new steps until it is updated; its heartbeat is still accepted |
| Runner image is not built | `farm-node setup` |
| Cannot reach the local model / needs a key / has no model | `farm-node doctor` says which: start the server, check the address and port, `farm-node login local`, or `farm-node setup --local-name local --local-model NAME` |
| The OpenCode image is not built | `farm-node setup` |
| The browser image is not built | `farm-node setup` (or `farm-node setup --no-browser` if you do not want it) |
| An update is available | A newer `farm-node` exists. The worker's page says which steps it does not get until then. Run the install command without a token |
| A service did not start (`service_failed`) | The step log has the last lines of the service. Usual causes: the image cannot be pulled (no internet on the worker, a wrong tag), the image exits at once (a wrong `command` or `environment`), or it is not healthy in 120 seconds (Docker has too little memory: MySQL needs 1 GB). Try the same image by hand: `docker run --rm IMAGE` |
| Low disk space | `farm-node clean`. Below `min_free_disk_gb` the worker takes no tasks |
| An agent needs signing in | `farm-node login <agent>` |
| The server rejected this worker's key | The worker was removed in the dashboard: `farm-node setup --server URL --token reg_...` with a new token |
| Server unreachable | Is Tailscale or the VPN connected? Address changed: `farm-node set-server URL` |
| upgrade required | Run the install command again to update `farm-node` |
| The worker is offline until you sign in to the machine (SSH), then comes online | Lingering is off (Linux). Run once: `sudo loginctl enable-linger $USER` |
| Service not installed or stopped | `farm-node service install` / `farm-node service start` |
| farm-node refuses to run as root | Run it as a normal user |
| WSL2 memory | Set `memory=...GB` in `.wslconfig` in your Windows user folder, then `wsl --shutdown` in PowerShell (untested) |

A task stays queued although the worker looks fine: open the task, the side text says why (paused, busy, wrong profile, the project's worker list, a whole-worker step waiting for its turn).

### Model machine: silence, Strata jobs, machine runs

- **Silence.** `farm-llm` logs to `farm-llm.log` first and to the console from its own goroutine (a console that is paused never stops a report), turns **QuickEdit** off for its console on Windows (a click in a console window with QuickEdit on freezes the program at its next write), and survives a panic in one cycle (logged with its stack, the next cycle runs). The farm shows a machine that did not report for 20 s as offline with "last seen"; its loaded models and memory are not shown; a running command of such a machine is shown failed ("The machine stopped reporting ...", not stored), and when the machine reports it done, it becomes done. A task waiting for its load on a machine silent for 15 minutes fails its step (claim and sweep) and frees the machine.
- **Strata jobs.** A load is `POST /api/native/operations` and answers 202 with a job (`id`, `state`); a failure appears only in `jobs[]` of `GET /api/native`. farm-llm keeps the job id in `state.json` and fails the command with the job's `error` or `summary` when that job ends in `error` or `cancelled` (matched by id, never by model alone; without an id, the newest load job of the model that was not in the list before the load). "Finish or cancel ..." is asked again for 90 s.
- **Machine runs.** Table `machine_runs` (migration 0008): one row per load a task issued (task, step, attempt, machine, command id, model, the models it replaced, status running/done/failed/stopped). Inserted in the claim with the command, closed in the report that ends the command (same transaction), closed as stopped when the task lets the machine go, failed by the sweep when never reported. Shown as `machine_runs` of each step in the task detail.

## The cache the dashboard sees

The worker reports (protocol revision 8) the size of each git mirror in `cache/git` and of the kept folders of finished steps in `work/`, in a heartbeat after it starts, after a step ends, after a clear and at the latest every 10 minutes. Project, Settings, Cache adds up what belongs to the project: the mirror of each of its repositories and the step folders of its tasks. **Clear** is stored on the server and given to the worker in the answer of its next heartbeat; the worker removes the named mirrors and step folders, leaves a mirror that a step is just using until that step has made its copy, never touches a step that runs, and says so in its next report. A worker that is offline does it when it is back. There is no cache of libraries.

## The disk the dashboard sees (revision 13)

The same report lists what each kind of thing takes on the whole worker (`cache.storage`): repository copies, step folders, step logs, leftover containers and networks, unused images, and Docker's build cache. The **Disk** card on the page of the worker shows them and **Clear** stores a request for one kind, which the worker does when its next heartbeat has been answered: it lists the kind when it does it, never touches a step that runs or a container or network of one, leaves an image a container uses or a step is about to use, and Docker refusing an image is not retried. With Docker down the clear waits. The build cache is read with `docker system df` at most once an hour (it can be slow) and after a clear, and cleared with `docker builder prune -a -f`; it belongs to the whole machine, so the dashboard asks first. The memory line of the page uses `ram_cache_mb`: used = total - available, the file cache (available - free) apart.
