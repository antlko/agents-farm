# Services

## What services are {#services}

Some tasks need more than code. A test may need a database, a cache or an API. A **service** tells the farm about such a thing, and tells the agent how to connect to it.

There are two kinds:

| | Existing service | Started for each step |
|---|---|---|
| What it is | Something that already runs: a test database on your network, an API with a test account | A small program that the worker starts next to the step and removes when the step is over |
| What you give the farm | The address, the login, the password: fields that you name yourself | A Compose text, or a preset: Postgres, MySQL or Redis |
| Its data | Whatever is in it. Every step sees the same data | Empty at the start of every step |
| Good for | Test copies of real systems | Tests that need a fresh database |

**Example.** You add the preset Postgres to a project. A check step that runs `make test` finds the variable `DATABASE_URL` in its environment. The address in it points to a new, empty Postgres that lives only for this step.

**How the agent learns about it.** The prompt lists every service with the names of its variables ([the order of a prompt](#prompt-order)). You can see the list in **Preview prompt**. A value you did not mark as secret is shown to the agent. A secret value is set in the environment but never written in the prompt.

**Which steps get services.** Steps of the type `agent` and `check` in normal tasks, also a check that is only a script. Plan, reviewer and pull request steps do not, and neither do [project functions](#project-functions).

**The setup script.** It runs inside the step's container, so a step that has services can reach them from the script. A reviewer that may change files runs the script **without** services. A script that runs migrations needs a guard for this:

```
if [ -n "$DATABASE_URL" ]; then make migrate; fi
```

**The container has no `psql` or `mysql` program.** It has Git, Go, Node, Python, make, ripgrep and jq. Use the driver of your own project, or install a client in the setup script.

## How your app is tested {#testing-the-app}

Your tests run **inside the container of the step**, not on the worker machine and not in your own Docker.

- A **check** runs your script (for example `make test`) in a fresh container with a copy of the repository and the changes so far. The script decides what is tested. A script such as `make build && make test` checks the build too. The farm does not know how to build your project.
- The container has the tools of the runner image of the worker: Git, Go, Node, Python, make, ripgrep and jq. Another language needs a worker with an image of your own. Libraries are installed by the setup script, again for every step.
- **The container has no Docker.** A test cannot start Postgres or another container itself. That is what services are for: add a Postgres preset, and the worker starts it next to the step.
- A check with a prompt runs the script first and then an agent, which tests like a person would. A program that the script leaves running is still there for the agent.

## Add a service {#services-add}

Open **Project, Settings, Services** or **Worker, Services**, press **Add service** and choose what you want: **Existing service**, **Postgres**, **MySQL**, **Redis** or **Your own Compose**.

**Project or worker?**

- A service of a **project** is used by that project, always.
- A service of a **worker** is used by a project only when you switch its name on under **From your workers** in the settings of the project. A step then waits for a worker that has the service.
- The same name may exist on several workers. Each worker then uses its own values. That is useful when every machine has its own test database.

**An existing service** has a name, a kind (it only fills in the rows), rows of label and value, and a note. A row can be a **secret**. The variable of a row is suggested from the name and the label, for example `CRM_DB_HOST`, and you can change it.

- A saved secret is never shown again. The field says "Saved. Type to replace." Leave it empty to keep the value. If you turn a saved secret into a visible value, you have to type the value again.
- A variable name has capital letters, digits and underscores. A name that starts with `ANTHROPIC_`, `CLAUDE_`, `CODEX_`, `OPENAI_` or `OPENCODE_` is refused, because it could change where the agent's own model is reached. Use `APP_` instead.
- Use a **test account**. The agent can read the password.

**A started service** has a name, a note and a Compose text. A preset fills in the text for you. See [Compose](#services-compose).

**Limits.** 20 services for each project or worker, 20 rows for each service, a value of 16 KB, a note of 500 characters, a Compose text of 16 KB, and 8 started containers for each step. A secret has at least 4 characters. The name of a service has lower-case letters, digits and dashes, and starts with a letter.

**Good to know**

- The type of a service cannot be changed. Remove it and add a new one.
- When you rename a worker's service, the projects that had its name switched on follow the new name, unless another worker still has the old one.
- When you remove a worker, its services are removed with it.
- When you remove a worker's service, the page lists the projects that use it. Their tasks wait until the service is back.

## Compose {#services-compose}

Compose is the text format of Docker for describing programs that run together. The farm understands only a small, safe part of it. It reads your text, checks it, and starts each service with a plain `docker run`. There is no Compose program on the worker.

**What works**

| Key | Meaning |
|---|---|
| `image` | The image to start. Required |
| `command`, `entrypoint` | A text or a list. Split like a shell would, but no shell is added |
| `environment` | Variables inside the service, as a map or a list |
| `x-farm-env` | Variables that the **step** gets, for example `DATABASE_URL` |
| `healthcheck` | `test`, `interval`, `timeout`, `retries`, `start_period`, `disable` |
| `tmpfs` | A folder kept in memory, for data. It counts towards the memory of the service |
| `depends_on` | Only the order of starting |
| `mem_limit` | From 64m to 4g. 512m when you write nothing |
| `user`, `working_dir` | As in Docker |

**What does not work, and why.** Any other key is refused, and the error says on which line.

- `volumes`: a folder of the worker must never be given to a service.
- `ports`: not needed. The step reaches the service by its name, for example `postgres`, inside a private network that only this step uses. Nothing is open to the outside.
- `privileged`, `network_mode`, `build` and the rest: they would give a service power over the machine.
- Anchors, aliases, merge keys, several documents in one text, the same key twice, and a circle in `depends_on`.

Use `tmpfs` for data. It is empty at every start, which is what a test wants.

**Passwords.** Write `${FARM_PASSWORD}` where a password goes, only in `environment` and `x-farm-env`. The worker makes a new random password for every step. Write `$$` for a real dollar sign. Any other `$` is an error, except the next one. **The text itself is not secret**: anyone who can open the dashboard can read it. Never type a real password in it.

**Your own secrets.** When a service needs a password or a key that you choose, for example the key of an outside service, add it as a [secret of the project](#secrets) and write its name as `${NAME}` in `environment` or `x-farm-env`, for example `API_KEY: ${PAYMENTS_API_KEY}`. The text then holds only the name. The worker puts the value in when it starts the service, and hides it in the log and in the changes. The name is written in capital letters, digits and `_`, and is not one of the names the farm keeps for itself (`PATH`, `DOCKER_*`, `FARM_*` and so on).

- Under the text the form shows every secret the text uses and how it stands: **Saved in the project**, or **Missing** with a box for the value. One line sums it up: "Missing" with the names, or "Every secret has a value". What you type is saved as a secret of the project together with the service, so you do not have to leave the form.
- It also warns when a value is written in the text under a name with `PASSWORD`, `SECRET`, `TOKEN` or `KEY`. Add it as a secret and write `${NAME}` instead. The warnings never stop you from saving.
- A secret that the project does not have makes the task wait ([why a task waits](#services-problems)), and the Services card of the project says which one. On the page of a worker the form says which secrets each project that uses the service needs. The secrets always belong to the project: a project never gets a value from another project.
- The step does not get such a secret as a variable under its own name, unless the step names it too. Only the service (and the `x-farm-env` values) get it.
- It needs a worker of revision 10. A service that uses no secret still runs on revision 9.

**The presets**

| Preset | Image | The step gets |
|---|---|---|
| Postgres | `postgres:17` | `DATABASE_URL`, with the user `postgres`, the database `app` and the password of the step |
| MySQL | `mysql:8.4`, 1 GB of memory | `MYSQL_URL`, with the user `app` and the database `app` |
| Redis | `redis:8` | `REDIS_URL`. There is no password: the private network of the step is enough |

**When a service is ready.** The worker starts the services in the order of `depends_on` and waits for each to be healthy. An image without a health check counts as ready after it has run for 2 seconds. All of them together get 120 seconds. Then the step starts.

**The first time** the worker has to download the image, which can take minutes. The time is not counted against the 120 seconds. The image stays on the worker, so the next steps start fast. Remove it with `docker rmi` when you do not need it.

**Memory.** A service takes memory on top of the slots of the step. The farm does not plan with it. Give a small worker small services.

## How the agent connects {#services-connect}

**The agent only gets what you tell it.** For a started service the step gets three things: the **name** of the service, which is also its host name, the **Note**, and the variables of `x-farm-env`. Nothing else. `environment` is for the service itself, for example `POSTGRES_PASSWORD` or `PORT`. The agent never sees it, and the farm opens no port for it. So the agent can not guess a port. Write it down.

The Compose form helps:

- An amber warning names every service that has no `x-farm-env` and no Note: the agent does not know how to connect to it. You can still save.
- **What the agent gets** lists the variables of every service as a key and a value. **Add a variable** adds a row, **Remove** takes one out. The rows are written into the text at once, and an edit of the text shows in the rows. The text stays the only source of truth.
- Tick **Secret** for a password, a token or a key. The value is then saved as a secret of the project under the name of the key, and the text gets only `${NAME}`. The row says whether the project has it.
- For a service without variables choose its type (HTTP, Postgres, MySQL, Redis, MongoDB, RabbitMQ or Other) and press **Fill in**: the form writes the usual variables, with what it can read from the image and from `environment` (for example `PORT` and `POSTGRES_DB`). Change them as you like.
- `${FARM_PASSWORD}` as a value is the password the farm makes for the step.
- A row that is not finished is marked, and the service is not saved until you finish or remove it.
- When the text is written in a form that cannot be edited safely (for example a service on one line, `x-farm-env: {A: 1}` or a tab), the form shows the lines to paste yourself.

**The names that Fill in writes**, with the name of the service in capital letters (`my-api` gives `MY_API`):

| Variable | Meaning |
|---|---|
| `API_HOST` | The name of the service |
| `API_PORT` | The port, when you give one |
| `API_URL` | The address, for every type except Other: `http://api:8080`, `postgres://user:${FARM_PASSWORD}@api:5432/app?sslmode=disable`, `mysql://...`, `redis://api:6379/0`, `mongodb://...`, `amqp://...` |
| `API_USER`, `API_PASSWORD`, `API_DB` | The user, the password (a reference) and the database, when you give them |


A variable name is used by one service only: the same name in two services is refused.

**Example, your own service.** A server of your own that listens on port 8080 and wants a key:

```
services:
  billing:
    image: registry.example.com/team/billing:1.4
    environment:
      PORT: "8080"
      LICENSE: ${BILLING_LICENSE}
    x-farm-env:
      BILLING_HOST: billing
      BILLING_PORT: "8080"
      BILLING_URL: http://billing:8080
      BILLING_TOKEN: ${BILLING_TOKEN}
```

The service gets `LICENSE` from the secret `BILLING_LICENSE`. The agent gets the host, the port, the address and the token. It never sees `LICENSE`.

## Run your own server or Docker image {#services-own}

**1. Your own image.** The worker starts an image that already exists. It does not build one (`build` is refused).

1. Build the image on your machine and push it to a registry: `docker build -t registry.example.com/team/billing:1.4 .` and `docker push registry.example.com/team/billing:1.4`.
2. Write a service with `image`, `environment` for the server, a `healthcheck` and `x-farm-env` for the agent. A full example:

```
services:
  billing:
    image: registry.example.com/team/billing:1.4
    mem_limit: 512m
    environment:
      PORT: "8080"
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://127.0.0.1:8080/health"]
      interval: 2s
      timeout: 3s
      retries: 30
    x-farm-env:
      BILLING_HOST: billing
      BILLING_PORT: "8080"
      BILLING_URL: http://billing:8080
```

3. Add it with **Your own Compose** and press **Fill in** if you want the form to write the variables.

The health check runs **inside** the service, so the image needs the tool it calls (`wget`, `curl` or your own program). Without a `healthcheck` in the text, the health check of the image is used. An image with none counts as ready after 2 seconds, which is too early for a slow server. All services together get 120 seconds to be ready.

**2. Where the image comes from.** The worker pulls it with `docker pull` on its own machine, the first time. The image stays on the worker. An image that is already on the worker is **not** pulled again, so a local image of the worker works too, and a changed image with the same tag is not fetched again. Use a new tag for a new version. A private registry: the pull runs as the user of the worker and uses the `docker login` of that user. This is how the code works, and it is **not tested** with a real private registry. If the pull fails, the step ends with "A service did not start" and the last line of Docker.

**3. The server you are changing is not a service.** A service is something the task **uses**. The code of the repository, the server that the task changes, is started by the step itself, from the repository, inside the container of the step (an agent or a check step, in the script or in the prompt). It listens on `127.0.0.1`, and the step reaches it there. Do not put your own project in Compose: the image would be an old copy of the code, not the change of the agent.

**4. A server that already runs.** A test server on your network or in the cloud is an **Existing service**: an address, a login and a password in rows. Nothing is started.

**5. What bites in a custom image**

- **Rights.** The container drops all Linux rights except `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `SETGID`, `SETUID`, `SETPCAP` and `NET_BIND_SERVICE`, and a program can not get new ones. A port below 1024 works, a program that changes its user or the owner of its files works, and the file system is writable. Anything that needs more (mounting, network settings, `ptrace`) fails.
- **User.** It runs as the user of the image, often root. Set `user:` when the image expects another one.
- **Data.** No `volumes`. Use `tmpfs` for data folders: it is empty at every start and counts towards `mem_limit`. A file that the image brings stays in the image.
- **Memory.** `mem_limit` is 512m when you write nothing, from 64m to 4g, with 1 processor and at most 512 processes. A server that is killed for memory shows up as "did not start" or as a step that loses the connection.
- **Ports.** No `ports`. The step reaches the service by its name and the port the program listens on, inside a network of its own. Listen on `0.0.0.0`, not on `127.0.0.1` of the service.
- **Time.** 120 seconds for all services to be ready, not counting the first download.

## localhost {#services-localhost}

Inside the container of a step, `localhost` means **the container itself**. A database on the worker machine or on your own computer is not there.

- Use the real address of the machine, for example `10.0.0.5`, or `host.docker.internal` for the worker machine itself. When a value of a service contains `host.docker.internal`, the farm makes the name work for the step, also on Linux.
- A program that listens only on `127.0.0.1` of the worker may not be reachable from a container on Linux. Let it listen on all addresses, or on the address of the machine.
- A started service is different. The step reaches it by its name (`postgres`), not by `localhost`.

## Who can see the passwords {#services-security}

- **A secret of an existing service** is stored encrypted and never shown again. A step gets it only when its project uses the service. A step of a project that uses a service of a worker must run on a worker that has it. Every hand-over is written in the access log under **Project, Settings, Secrets**, with the name of the variable.
- **A secret of the project that a service uses** (`${NAME}`) is the same secret as in the Secrets card: stored encrypted, recorded in the access log, masked in the log and looked for in the changes. It goes to the service containers of the step, and only from the project of the task.
- **In the log** the value is replaced by `***`, and it is looked for in the changes before they are uploaded and pushed, like [any secret](#secrets).
- **The agent can read it** and could send it away: the network is open ([what an agent can read](#what-agents-can-read)). The masking only stops accidents. That is why you use a test account.
- **The password of a started service** is made new for every step, and it is worth nothing after the step. It is masked in the log.
- **The text of a Compose service is not secret.** See above.
- **Anyone who is signed in to the dashboard** can make a worker download and start any image. They cannot reach the files of the machine or its Docker, because folders, ports and special rights are refused.
- A started service runs in its own container, with no folder of the machine, no open port, no new rights, one processor and a memory limit. Inside it runs as the user of its image, often root, with only the few rights that the official images need. Read also [what an agent can read](#what-agents-can-read).

## Why a task waits or fails {#services-problems}

| What you see | Why | What to do |
|---|---|---|
| The task waits: "Update this worker" | The worker is older than revision 9 and cannot start services (revision 10 when a service uses a secret of the project). The first service of a project makes older workers stop taking its agent and check steps | Update the worker ([Updating a worker](#update-worker)) |
| The task waits: "A service needs the secret DB_PASSWORD, which this project does not have" | The text of a service has `${DB_PASSWORD}` and the project has no secret with this name | Add it under **Project, Settings, Secrets**, or in the form of the service |
| The task waits: "mac-mini has no service crm-db" | The project switched the name on, but this worker does not have it | Add it on the page of the worker, or switch it off in the project |
| An amber line in the Services card of the project | A project service and a worker service have the same name, a variable is used twice, a container name is used twice, or there are more than 8 containers | Rename one of them. A variable that has the same name as a project secret shows up only on the waiting task |
| The step fails: "A service did not start" | The image could not be downloaded, the program exits, or it is not healthy in 120 seconds | Open the log: it ends with the last 30 lines of the service, with the password hidden. Change the text, then retry |

A task that waits does not fail. It goes on when the cause is gone.
