# Workers

## Workers {#workers}

```diagram
connect-worker
```

A worker is a machine with Docker that runs the program `farm-node`: Linux, macOS, or [Windows with WSL2](#windows).

**To add one,** press Connect worker on the Control room (it opens on the Linux tab; choose macOS or Windows for those) and run the command on that machine. It installs the program, checks Docker, asks which [agents](#sign-in) to use, and signs them in. No port has to be open, because the worker asks the server for work. On another machine than the server it needs the server at an `https` address: a private network such as Tailscale, a Cloudflare Tunnel (the sign-in page is then public) or your own proxy.

A worker runs as many steps at the same time as its [slots](#slots) allow. A subscription runs one agent at a time.

- **Pause** stops it from taking new steps. Steps that run finish. You can pause it here or on the machine with `farm-node pause`.
- **Remove** takes away its key. Its running steps count as lost, and a task that was waiting for it asks you what to do (start the step again on another worker). A step that a worker does not manage to start within 45 minutes (a repository fetch that hangs, for example) is failed by the farm; look at the worker with `farm-node doctor`, then retry.
- `farm-node status` shows what runs on the machine, and `farm-node doctor` finds problems and says how to fix them.

If the program restarts, the containers go on, and the worker finds them again.

**Offline until you sign in to the machine?** On Linux the background service stops when you sign out, unless the system may keep it running. The installer turns this on; if the system refuses, it prints the command. Run it once on the machine: `sudo loginctl enable-linger $USER`. `farm-node doctor` warns while it is off.

Everything a worker keeps is in the folder `~/.farm-node`. What takes space on the machine is on the page of the worker, under **Disk** (see [Disk of a worker](#worker-disk)), and how much memory is used under **Memory** (see [Memory](#worker-memory)).

## Memory {#worker-memory}

The page of a worker shows memory as `1.4 GB used, 5.6 GB file cache, of 11.4 GB`.

- **Used** is the total minus what programs can get at once (`MemAvailable` on Linux).
- **File cache** is memory that the system uses to keep files it read. It is given back when a program needs it, so the farm counts it as free when it decides whether a step fits. It is shown only when the worker can tell (Linux, revision 13). Without it the line is `1.4 GB used of 11.4 GB`. **Unknown of 11.4 GB** means the worker did not report its free memory.
- **Proxmox** and other hypervisors count the file cache as used, so the number there is about used plus file cache. That is why the two numbers differed before.
- **The total** is a little below the size of the VM: the kernel keeps some memory for itself.

## Windows {#windows}

The worker runs inside WSL2, the Linux part of Windows. **Untested on a real Windows machine.**

**To add one,** choose Windows in Connect worker and paste the command into PowerShell as administrator, under the Windows account you will be signed in with. It sets up WSL2, Ubuntu, Docker and the worker. The token works for one hour. The first time Windows may ask to restart; then run the same command again.

| Case | What to do |
|---|---|
| Windows 11, or Windows 10 (2004) and newer | The command. With Docker Desktop instead of Docker inside Ubuntu, add `-DockerDesktop`: it is installed when missing, and a [local model](#local-model) on the same machine needs it |
| Windows Server that works with nobody signed in | An Ubuntu virtual machine in Hyper-V, then the Linux command |
| Windows Server 2022 or newer, with someone signed in | The command, without `-DockerDesktop` |

The worker runs while you are signed in to Windows and the PC is awake. Its commands, such as `farm-node status`, are typed in the Ubuntu window.

## How a step finds a worker {#worker-choice}

Every worker asks for work every 3 seconds. The server goes through the waiting steps, those of the oldest task first, and gives the worker the first one it can run. A worker can run a step when all of this is true:

1. It is online, not paused, and has no problem that stops work, such as a full disk.
2. The project may use it. The project settings allow all workers or only the chosen ones.
3. The task is not bound to another worker, and the step has no other `worker` of its own ([a worker for a step](#step-worker)). When you remove a worker, its tasks are free for any other.
4. It is new enough for the step. A step that uses [services](#services) needs a worker of revision 9 (revision 10 when a service uses a secret of the project), and one that sets an effort for the worker's own local model needs revision 11.
5. It has what the step needs, for example a browser, or a [service](#services) that the project switched on by name.
6. It has the program of the step, is signed in to it, and has not reached a limit. A step on a [model machine](#model-machine) needs none of this: it needs only that the machine is online, free and has the model loaded.
7. The project has not reached its number of tasks at the same time. A task that has started already is not stopped by this.
8. It has enough free slots.

If only the slots are missing, the worker is **reserved**: it takes no other step until this one fits. Otherwise small steps would overtake a large one forever.

A task that waits says why on its page, for example "Starts when pve or office is online". A worker that is offline is named there only if it could run the step when it is back.

**The 60 seconds.** The worker reports every 10 seconds. If the farm hears nothing for 60 seconds, the step counts as lost, and [the setting of the task](#worker-disappears) decides. A result that comes from a run that was replaced meanwhile is refused.

## Signing in {#sign-in}

**Which agents.** Setup asks for them: `claude`, `codex`, `opencode`, several separated by commas, for example `claude,opencode`. To add one later, run `farm-node setup --agents codex` on the machine; the others stay. OpenCode has no sign-in. It runs on your own model server, so setup asks for its address and makes a [local model](#local-model) named `opencode`. Press Enter to skip the address if you use a [model machine](#model-machine): its steps need nothing on the worker.

Each worker signs in to Claude Code and Codex by itself, on the machine: `farm-node login claude` or `farm-node login codex`. A [local model](#local-model) has no sign-in, only an optional key: `farm-node login local`. The server learns whether it is signed in, and what the runs showed about its [usage limits](#usage-limits).

- **API key** (recommended): make one for the farm only, with a spending limit.
- **Subscription:** works too, one agent at a time. Whether the terms of the provider allow a queue without a person is not settled. That is your decision.

The farm never reads the sign-in of your own Claude Code or Codex on that machine.

When a usage limit is reached, the step goes back to the queue with the work done so far, and the task waits. The worker takes no steps for this sign-in until the reset the agent named. A session limit just ends. For a weekly limit the farm does nothing but say so on the task and point to the provider's usage settings, where you can turn on usage credits on your own subscription (the farm buys nothing). If the limit ended sooner than the reset, for example after you turned credits on, press **Try again now** on the waiting task: the farm forgets the limit it holds for the workers of the project, tells them to forget it too and to try the step again (a worker with an older farm-node is named and waits for the reset). The task text says "It resets ..." only when the agent gave a time for a used-up window; otherwise it says when the worker checks again. A run that ended on a usage limit counts nothing against the time limit of the task, and neither does the wait, so the limit costs none of it.

The waiting task says which sign-in on which worker reached which limit (session or weekly, when the worker saw it) and when it resets. A **session** limit resets within hours and the task goes on by itself. A **weekly** limit can be days away: the task waits for it, or you choose another worker or program. When the weekly window is the one that is used up, the page adds that you can turn on usage credits in your provider account, with the address of the provider's usage page (Claude: claude.ai/settings/usage, Codex: chatgpt.com/codex/settings/usage). The farm buys nothing and does not turn them on. Codex does not tell the farm which window is used up, so for Codex the page says only that the usage limit was reached.

## Local model {#local-model}

A worker can run steps on a model that you serve yourself, in Ollama, LM Studio, llama.cpp, vLLM, Strata, Basalt or another server, instead of a subscription or an API key. The worker's containers reach it by a web address. It has no usage limits and costs nothing.

**This is the way for a model that one worker always uses.** To run a step on the model of a [model machine](#model-machine) nothing is typed on the worker; use that instead. To give a worker a model of a model machine as its own, use **Install to worker** on the machine's page or **Add model** on the worker's page (the farm then does what the command below does).

**To add one by hand,** open the page of a worker (the small "Local model" fold under Local models; or Connect worker), choose the model server, where the model is and which agent program should use it, and copy the command. It is typed on the worker, in the Ubuntu window on Windows:

```
farm-node setup --local-url http://host.docker.internal:47831 --local-harness opencode
farm-node login local
```

| Where the model is | Address and what the machine needs |
|---|---|
| On the worker machine | `http://host.docker.internal:PORT`. Docker Desktop (Windows, macOS) or Docker Engine (Linux). On Windows the install command of Connect worker with `-DockerDesktop` installs Docker Desktop when it is missing |
| On another machine | `http://NAME-OR-ADDRESS:PORT`. On that machine make the server listen on the network (below). Anyone on the network can reach that port unless the server asks for a key. The worker then needs only Docker |

| Model server | Usual port | Make it listen on the network |
|---|---|---|
| Ollama | 11434 | start it with `OLLAMA_HOST=0.0.0.0` |
| LM Studio | 1234 | "Serve on Local Network" in the server settings |
| llama.cpp | 8080 | `llama-server --host 0.0.0.0` |
| vLLM | 8000 | `--host 0.0.0.0` |
| Strata app | 47831 (on its machine), 47832 (shared to other machines); the Serving page of the app shows both | turn on sharing on the Serving page and set an API key there |
| Another server (Basalt and others) | type the address | listen on `0.0.0.0` or the network address |

The ports are the usual ones from each server's documentation; check yours. Take the address and key from the server. `farm-node doctor` asks the address from inside a container and says what is wrong. The second command is needed only when the server wants a key.

- **Agent program.** OpenCode (the default), Claude Code or Codex. Nothing is installed by hand: Claude Code and Codex are in the worker's image, and OpenCode is built into one more image layer the first time. Codex needs `/v1/responses`: Ollama (from 0.13.3), LM Studio, llama.cpp and vLLM have it according to their documentation, and the sharing of Strata 0.2.40 answers it; for another server it is not known and `farm-node doctor` checks. Claude Code needs `/v1/messages`: Ollama, LM Studio, llama.cpp, vLLM, Strata and Basalt have it according to their documentation.
- **Model and context.** The first model the server lists is used; `--local-model NAME` chooses one. `--local-context` (default 65536 tokens) says how large its window is. Claude Code sends a large system prompt, so give it 64K or more.
- **Checked every 2 minutes.** The worker asks the server from a container at start and about every 2 minutes. While it does not answer (the PC sleeps, the server is closed) the profile shows **Offline** (not an alert; a model machine often holds one model at a time) and gets no steps; it is **Online** again by itself. A key that the server refuses shows **Key needed**: `farm-node login local`. If the server needs a key, `setup` cannot ask for its models; `farm-node login local` then picks the first one.
- **Model not loaded.** If the server answers and lists its models, but not the model of the profile (or, for `--local-model auto`, none at all), the profile shows **Offline** and gets no steps. A step that arrives just then is not failed and uses no attempt: the worker flags the profile and puts the step back in the queue, and it waits until a model is loaded. Load the model again, on the [model machine](#model-machine) page (Strata and Ollama only) or in the server itself; the profile recovers by itself within about 2 minutes. If the list cannot be read, nothing is flagged; a server that answers with a server error (5xx) shows **Offline**.
- **Another machine:** use its IP address or Tailscale name, allow the port in its firewall (Windows Firewall), and on Linux Docker Engine make the server listen on the network, not only on `127.0.0.1`.
- **A worker on Windows that is already connected** and has its own Docker in Ubuntu: first remove it in Ubuntu (`sudo apt-get remove -y docker.io`), then run the PowerShell command with `-DockerDesktop` again, without a token (a new token makes a second worker). The installer stops with these words if Ubuntu still has its own Docker. Untested.
- **The repository's own settings do not count.** An `opencode.json` or `.opencode` folder in the repository is ignored for a local profile (they could send the key and the code elsewhere), and Claude Code gets its address from a settings file of the command line. The farm tells every agent to read `AGENTS.md`; whether OpenCode also loads it by itself is not confirmed.
- **One step at a time.** A local server usually answers one request at a time, so the profile takes one step at once. Slots are shared with the other profiles of the worker.
- **No model on the step.** A step on a local profile uses the model of the profile; the model of the step and its component is not used, and neither are helpers.
- **Effort.** The step settings show **Effort** under **Runs with** when a local model of the worker is chosen: **Server's choice** (nothing is sent) or a level. When the dashboard made the profile, these are the levels its model machine reports for the model, and there is no choice when it reports none; else low, medium and high. A model without levels may ignore the choice. The effort of the component is not used. The worker needs revision 11. (A step that names a model machine is another thing: it chooses the model itself.)
- **Where it shows.** The worker's page has a **Local models** card (one line each: the model, its machine when the dashboard made it, how it is, Remove; a search box and a scroll from more than 8). In the Workers table a Local column appears when a worker has such a profile and says only **Online**, "2 of 3 online", **Offline** or **Key needed**; a click opens the list with **Add model**. A local Claude profile is not in the Claude column.
- **Add and remove from the dashboard.** **Add model** on the card asks for a model machine, then a model of it, and does what Install to worker does. **Remove** takes a local OpenCode profile (whoever made it) away from the worker's `config.yaml`, with the key stored for it; a local profile that uses another program, and the sign-ins of Claude and Codex, are never touched by the farm. A second machine with the same model gets a profile of its own, and an existing profile is never pointed at another machine. Without a model machine the card says how to connect one.
- **The key** is kept on the worker and never sent to the farm. An agent in the container can read it (see [what an agent can read](#what-agents-can-read)). On a network you do not trust, plain `http` sends the key and the code unencrypted; over Tailscale it is fine.
- **Strata's own agent** (`strata code`) is not offered: it is a stub in the public repository, and its harness runs commands on the host, not in a container.
- **Untested** with a real Ollama, LM Studio, llama.cpp, vLLM, Strata or Basalt, and with real Claude Code and Codex runs; OpenCode 2.6.7 was run against a fake server of the same kind. The ports and the `/v1/responses` and `/v1/messages` answers above are read from documentation; those of Strata are the ones of version 0.2.40.

## Model machine {#model-machine}

A PC that only runs a model server runs `farm-llm`, a small program of the farm, and connects with **Connect worker, Only a model** (tabs Linux, macOS and Windows; Linux is the first. On Windows the command is PowerShell and farm-llm starts minimized at sign-in; on Linux and macOS it is a shell command, it keeps running in that terminal and after a restart you start it again with `farm-llm run`; there is no autostart there). It works with Strata, Ollama or any OpenAI-compatible server (LM Studio, llama.cpp, vLLM, Basalt). The installer looks for the server on the usual ports of this machine. If yours uses another one, open "The command cannot find the model server?" under the command and type it; and when it finds none it says so and the one-time command is not used up. What the page shows depends on the server; what a server cannot do is not on the page:

| Server | Loaded models | Installed models | Load and unload | Memory |
|---|---|---|---|---|
| Strata | yes | yes | yes | yes |
| Ollama | yes | yes | yes | no |
| Others (LM Studio, llama.cpp, vLLM, Basalt) | the models it lists, titled "Models" | no | no (load in the server itself) | no |

Several models can be loaded at once in Strata.

**The size of an installed model** is the number the server reports for it on disk. It may be wrong: Strata can report a size that is much smaller than the one its own page lists, and the same size for two packs of a model that differ. It is not the video memory the model needs.

**Use it in a pipeline.** A pipeline step on a model machine has not been confirmed on real hardware. In the settings of a step choose **Model runs on** (the first option, "Cloud or the worker's own model", is the usual way), then **Runs with** (OpenCode, Claude Code or Codex) and a **Model** from that machine; the model that is loaded is chosen at first. Nothing is typed on the worker and the worker needs no profile or sign-in: the farm tells it the address and the model, and a worker that has no OpenCode builds it on the first such step (a few hundred MB). The worker only has to reach the machine's sharing address, and sharing has to be on. The farm loads the model on the machine before the step starts, and says "Loading X on the machine" until it is ready. Each step can use another model: a plan with one, the code with another. The task's Details tab, under Runs, shows each switch as a row before the step's run: "<Step>: switch model", the machine, and "Unloaded A, loaded B", "Loading B" or "Failed: the reason" (a switch the task left unfinished says Stopped). Strata accepts a load at once and fails it later in its jobs list: the farm reads that list and shows Strata's own words; a refusal "Finish or cancel ..." is asked again for about 90 seconds first.

- **Models.** One card on the machine page lists every model the machine has: loaded, installed and ready, and the names you added by hand. A step can use any of them, with nothing set up first. A row shows the name, the size, the state (Loaded, Installed, Not installed), the context and what can be done: Load, Load alongside, Unload, Install to worker. The size is the number the server reports on disk and it can be wrong (see above). A name the server does not list can be added at the bottom ("Add a model by name") and removed again; such a name that is not installed on a Strata or Ollama machine is marked Not installed, and a step that uses it waits. From more than 8 models the card has a search box and scrolls.
- **Install to worker.** Gives a worker the model as its own, so a step can use it without naming the machine: pick the worker in the window that opens. The farm tells the worker through its next heartbeat (about 10 seconds); farm-node adds a local OpenCode profile named `local-` and the model's id, with the machine's sharing address and the context saved for the model (else the loaded one), builds OpenCode when the worker has none yet (a few hundred MB), keeps the rest of `config.yaml` as it is and tells the farm when it is done or why it could not. A worker that is offline gets it when it is back; the window and the worker's page show the request and can cancel it as long as the worker has not taken it. For a model that is not loaded, Strata does not say the id it has on the share: the window then asks you to load it once. A worker with an older farm-node shows "Update farm-node on this worker". The same list is on the worker's page, [Local model](#local-model).
- **Context.** The select beside each model of that card is how many tokens of text the model keeps in mind at once; **Server's choice** sends nothing and leaves it to the server. The farm uses it for every load it does for a step: when the model is loaded with another context, it is loaded again with this one before the step starts (a row in the task's Runs). The server may load less than you ask (Strata may lower it); the farm then takes what was loaded and does not try again. More context needs more video memory. **Load** and **Load alongside** of an installed model have their own Context select, which starts at the saved one; choosing there does not save it. The selects are on Strata and Ollama machines only, and only when farm-llm on the machine is new enough; otherwise the card says "Update farm-llm on this machine to choose the context". On Ollama the farm makes a copy of the model entry named like `qwen3:30b-farmctx32768` (shared weights, no extra disk, nothing of yours is deleted or changed) and loads that one, because the agents talk to Ollama in a way that cannot carry the context; the copies are not listed as models. On Strata the model is unloaded first when it is loaded with another context, so Strata's refusal while a request runs may show up here.
- **In use.** While a task has a pipeline that names the machine, other tasks wait for it, so nobody switches the model under it. The page says Free or In use by task N, and lists the tasks that wait in the order they will go. It is let go when the task ends, when it waits for your approval (it takes it again after), after 30 minutes with no step of the task running, or when you press **Release** (it asks first, because a step of that task may still be running on the machine). A step whose worker stopped answering counts as running for 30 minutes; after that the machine is let go too. Going back to an earlier step keeps it. A machine that is offline stays held for up to 15 minutes of waiting for a load (see below). A machine that does not report for 20 seconds shows as **Offline, last seen ...**: what it had loaded and its memory are not shown as current, its Load and Unload buttons are gone, and a command that was running ends as failed with "The machine stopped reporting". When it reports again and says the command finished, that is shown instead. A task that waits for a load on a machine that has been silent for 15 minutes fails its step and lets the machine go. A machine that only steps already passed used is let go; the machine stays held while the pipeline can still return to a step that needs it (a check or review that goes back).
- **Effort.** If the machine tells which levels a model takes, the step settings show **Effort** under **Model**: **Server's choice** (nothing is sent) or one of those levels. Ollama names them for each model. Strata takes low, medium and high but does not say which models use them, so a model may ignore the choice. A plain OpenAI-compatible server, and a `farm-llm` older than this, offer none (run the install command on the machine again). The task start refuses a level the model does not list, and a step with an effort needs a worker of revision 6.
- **Load and unload by hand** are not offered while a task holds the machine: press **Release** first.
- **A machine that cannot switch models** (LM Studio, llama.cpp, vLLM, Basalt) never gets a load command. A step waits until the model is loaded there by hand; the models of its list that the server does not list are marked Not checked.
- **A failed load** fails the step with the words of the machine, and the machine is let go.

- **Load** replaces the loaded models. **Load alongside** keeps them. Nothing checks that two models fit in video memory together; watch the memory bar. **Unload** removes a model (every instance of it, when Strata holds more than one). Ollama keeps a model that is loaded from here until it is unloaded (it is loaded with `keep_alive` of -1). Each asks first and says how many running steps are on workers with a local model and may fail.
- **The server decides.** Strata refuses a load or an unload while a model is answering a request; the page shows its words, and nothing is forced. Ollama does not refuse an unload the way Strata does; a load that fails shows the server's words. A load is done only when the server says the model is **ready**: while it is loading the page waits, and if the server reports an error the page shows its words. An unload is done when the model is gone.
- **A worker with its own profile.** Use **Install to worker** (above). Nothing is typed on the worker any more; the hand-made way with `farm-node setup --local-url ...` still works and is described under [Local model](#local-model).
- **The result of a load or an unload** stays on the page for 10 minutes, or until you press the cross (Dismiss) in its corner. It stays closed after the page is loaded again.
- **After the farm is upgraded,** run the install command on the model machine again, without a token (`& ([scriptblock]::Create((irm FARM-ADDRESS/install-llm.ps1)))`). It keeps the connection. An older `farm-llm` may be refused and then shows as offline.
- **If the model is gone,** the profile shows **Offline** ([Local model](#local-model)) and takes no steps until it is loaded again.
- **If the server is closed,** the page says "Model server is not running" and that nothing can be read until it runs: no memory and no model list are shown, and it does not claim that nothing is loaded. farm-llm looks only for the server it was set up with: to go from Strata to Ollama, for example, connect the machine again. If the server asks for a key, the page says so: farm-llm sends no key yet, so nothing can be read from such a server.
- **Sharing is open to the network.** Anyone who can reach the shared port can use the model unless the server asks for a key. Use a network you trust, such as Tailscale. To share: Ollama with `OLLAMA_HOST=0.0.0.0`, Strata with "Share with other devices", another server by listening on `0.0.0.0`. Whether Strata can ask for a key has not been checked.
- **Requests do not go through the node.** The workers talk to the model on the PC directly, by the sharing address of the server. The node only reports and carries out load and unload; if it stops, the model keeps answering.
- **What the node can do, and cannot.** It reads the model server on the same PC and, for Strata and Ollama, can load or unload an installed model when you ask. It cannot download, delete or change models, run commands, or read files. Its key stays on the PC.
- **If an antivirus reports `farm-llm.exe`:** the program is not signed, so an antivirus may take it for a threat. Compare the file with its line in `FARM-ADDRESS/dl/SHA256SUMS` (`Get-FileHash` in PowerShell). If they are the same, report a false alarm to the maker of the antivirus, or allow this one file. Do not switch the antivirus off.
- **Not confirmed on real hardware:** the Startup shortcut, SmartScreen, Windows Firewall with sharing on, and a Linux or macOS model machine. The Strata routes, loading several models, unloading and the host's refusal texts are read from its source, and tested only against a fake Strata. The Ollama routes (`/api/tags`, `/api/ps`, `/api/generate`) and the `/v1/models` list of the other servers are read from documentation and tested only against fakes; they are not confirmed against a real Ollama, LM Studio, llama.cpp, vLLM or Basalt. Try it with one model first.

## Usage limits {#usage-limits}

On a worker with a Claude **subscription**, the Claude cell of the Workers table shows how much of the **session** (the short window) and of the **week** is used, with a thin bar: grey below 60%, amber below 80%, red from 80%. Click the cell to see every window with its bar from 0 to 100%, the percent and when it resets, the usage credits and how old the numbers are. The same is on the page of the worker.

- **Only from this farm's runs.** The farm asks the provider for nothing and runs no task to read the limit. A number is as old as the last run of that sign-in, and "As of" says how old. A window that has reset is dropped.
- **After an upgrade.** An older `farm-node` misses the percent in normal use and shows only the reset time or nothing; the dialog then tells you to update the worker. Run the install command on the worker again, without a token; the numbers appear after the next Claude run.
- **Claude may leave things out.** A window with no number says "No number reported"; then the cell shows when the window resets. With no data at all (no Claude run on this worker yet) the cell stays "Ready" and the dialog says why.
- **Offline worker.** The cell says **Offline**, not "Ready". The numbers of its last run stay until their window resets.
- **Usage credits** are paid use beyond the plan. Their cap is **monthly**, not daily, so the dialog shows what was spent of it, or "no cap reported".
- **Codex** does not tell the farm how much of its limit is used, and an API key has no plan limit, so they show only "Ready".
- **The farm estimate** is the cost the agents reported for the runs of this worker in the last 24 hours and 7 days, at API prices. A subscription is not billed that way, so it is not a bill.
- `farm-node login` or `logout` forgets the numbers of that agent.
- **Tokens of a run.** The farm estimate and the sums of a run count the whole prompt as "in", the cached part included, so it can be far larger than "out". The split by model and kind is in [Tokens of a task](#task-tokens).

Claude Code sends the numbers with its answers but does not document them, so a new version may change them; then the cell goes back to "Ready". **Untested with a real Claude run.**

## Browser {#browser}

With a browser, agents can open pages and take screenshots. It needs a larger image, about 1.1 GB. The first setup of a worker adds it: it asks, and Enter means yes. A first setup without questions (`--yes`) adds it too. Only with your own runner image, or with `--no-browser`, it stays off. A later setup never changes the choice by itself. To add it later, run this on the machine:

```
farm-node setup --browser
```

`farm-node setup --no-browser` turns it off.

Every step that runs an agent (plan, agent, reviewer, a test with a prompt) gets the browser when the worker that takes it has one. Under **Tools** in the pipeline editor the box **Browser** is ticked; untick it for a step that never needs one (`browser: false`). The box **Only on a worker with a browser** below it (`needs: [browser]`) makes the step wait for such a worker; without it any worker may take the step, and a worker without a browser runs it without one. Project functions get no browser by themselves. The agent is told how to drive a Chromium without a window, to save a screenshot of what a user sees, and where to save it. Screenshots of every such step are kept.

In the window of [Retry](#retry) every step that runs again has a box **Browser**. It starts as the step has it, and the choice counts for this task only; the saved pipeline stays as it is.

The browser runs without its own protection inside the container. Test only sites you trust.

## Disk of a worker {#worker-disk}

The page of a worker has a card **Disk**. It lists what takes space on that machine and has **Clear** for each row. The worker measures it in the background, about every ten minutes and after a step or a clear, and the card says how long ago (**Measured**). Rows with nothing in them are hidden. **Clear all** appears when two or more rows can be cleared.

| Row | What it is | What Clear does |
|---|---|---|
| Repository copies | The copy of every repository the worker keeps | Removes them. The next step downloads the copy again. A copy that a step is taking is left until the step has it, and then removed |
| Step folders | Kept folders of steps that do not run, such as failed ones | Removes them, all ages. What a retry could go on from is on the server, not here |
| Step logs | The worker's own logs of steps that do not run | Removes them, all ages. The logs on the server stay |
| Old containers | Containers and networks of this worker that no running step uses | Removes them. A container of a step that runs, and a running one the worker lost track of, is never touched |
| Unused images | Older runner, browser and OpenCode images, unnamed runner images, and service images that this worker pulled | Removes them without force. An image that a container uses stays, and so does the image of a service for up to half an hour after a step started it |
| Docker build cache | Docker's cache of image builds | Removes all of it |

- **The build cache belongs to the whole machine**, not only to the farm: other programs that build images use it too. Clearing it makes the next image build slower, so **Clear** on that row and **Clear all** with it ask first.
- **Service images.** Only images the worker pulled itself are listed, because it wrote them down when it pulled. An image that was on the machine before is never listed. Images pulled before this version are not listed either. Several workers on one machine share Docker's images, so clearing on one can remove a browser or OpenCode image that another worker uses; that worker builds it again.
- **Docker not running.** The Docker rows are missing and the card says **Docker was not measured**. A clear of a Docker row waits and is done when Docker answers.
- **Offline worker.** The clear is kept and done when the worker is back (**Will clear when the worker is online**). One click per row is enough; a second click changes nothing. A clear that Docker refuses for an image (a container uses it) is not tried again; the row stays.
- **Old worker.** A worker before revision 13 shows **Update this worker to see its disk**. On the machine, `farm-node clean` does the same for the folders, containers and images, asks first, and does not touch the build cache.
- The per-project cache is in [Cache](#worker-cache).

## Cache {#worker-cache}

A worker keeps a copy of each repository, so the next step does not download it again, and the folders of failed steps for a day. **Project, Settings, Cache** shows how much your project takes on each worker, the copy and the folders apart, and **Clear** removes them there. **Clear all** does it on every worker. Nothing is lost: the next step downloads the copy again. A worker that is offline clears when it is back; one that is running a step with the copy clears when the step has taken it.

Projects with the same repository share one copy, so clearing it in one shows less in the other. Libraries are not cached: every step installs them again with the setup script. A worker needs revision 8 to report its cache; an older one shows "Update this worker to see its cache" and can still be cleaned with `farm-node clean` on its machine. Everything a worker keeps, for all projects and Docker too, is on the page of the worker: see [Disk of a worker](#worker-disk).

## Updating a worker {#update-worker}

Update the server first, then the workers when it suits you. The page of a worker shows the command when there is an update. Each version of the worker program has a revision number; the current one is 13. A project that uses services only runs its agent and check steps on workers of revision 9 or newer, and of revision 10 when a service uses a secret of the project.

| The worker is | What it still does |
|---|---|
| one version behind (revision 12) | Everything, except that its [disk](#worker-disk) is not shown and cannot be cleared from the dashboard, its memory line has no file cache, and the tokens of its runs have no split by model |
| revision 11 | Also a step that was canceled or failed does not send its changes, so a [retry](#retry) cannot go on from them |
| revision 10 | Also no steps that set an effort for the worker's own [local model](#local-model). Such a step waits for another worker |
| revision 9 | Also no steps whose [services](#services) use a secret of the project |
| revision 8 | Also no steps that use services |
| revision 7 | Also its cache is not shown and cannot be cleared from the dashboard (Project, Settings, Cache) |
| revision 6 | Also local models cannot be added to it or removed from the dashboard (Install to worker, Add model) |
| revision 5 | Also no effort on a step on a model machine |
| revision 4 | Also no steps on a model machine |
| revision 3 | Also no steps with special file rights, such as the pipeline Research |
| revision 2 | Also no checks with a prompt and no project functions |
| older | No new steps until it is updated |

A step that a worker is too old for waits for another worker and does not hold up the steps behind it. A step on a model machine needs a worker of revision 5 or newer (6 with an effort).
