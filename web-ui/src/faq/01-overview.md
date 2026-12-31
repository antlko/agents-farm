# What the farm is

## What is this? {#what-is-this}

The farm runs coding agents (Claude Code and Codex, or OpenCode on a model you serve yourself) on your own machines.

You describe a task in plain words. The farm takes a copy of your repository, gives it to an agent in a container, lets other steps check the result, and asks you when a decision is needed. In the end you have a pull request, a patch, or a written answer.

An agent says it is done when it believes so, and it can be wrong. That is why the work goes through steps: a script or another agent checks it, and you approve it.

## The parts {#parts}

| Part | What it does |
|---|---|
| Server | One program with this dashboard. It keeps projects, pipelines, agents, memory and tasks in a Postgres database, and logs and patches as files. It decides which step runs next and writes the prompts. It never runs an agent itself |
| Worker | A machine of yours with Docker and the program `farm-node`. It asks the server for work, runs it and sends back the result |
| Container | A closed environment on the worker, made new for each step and removed after it. The agent sees a copy of the repository, its prompt, the secrets of its step and the [services](#services) of its step |
| Service | A database or another program that a step may use. It already runs somewhere, or the worker starts it next to the step and removes it after the step ([Services](#services)) |
| Model machine | A PC that serves a model (Strata, Ollama or another server) and runs `farm-llm`, a small program of the farm. `farm-llm` tells the farm which models the PC has and, for Strata and Ollama, loads or unloads one when you ask. It never runs agents or your code. A step can use the model: the worker needs nothing set up ([Model machine](#model-machine)) |
| Agent program | Claude Code, Codex or, for a [local model](#local-model), OpenCode. It runs inside the container and talks to its model |

**Who connects to whom:** every worker asks the server for work every few seconds. Nothing ever connects to a worker, so a laptop behind a router works too.

```diagram
parts
```

These words are used on every page:

- **Project**: repositories with their rules, memory, secrets, services and settings.
- **Pipeline**: the list of steps a task goes through.
- **Component**: the agent that runs a step.
- **Helper**: an agent that a component can call while it works.
- **Task**: one piece of work in one repository.

## How a task flows {#how-a-task-flows}

1. You press **New task**, choose a project, a repository and a pipeline, and describe the work.
2. The task gets its own copy of the pipeline. Later changes of the saved pipeline do not touch it.
3. The first step waits in the queue. When a [suitable worker](#worker-choice) asks for work, the server gives it this step.
4. The server writes the prompt at this moment: the rules of the project, the task, notes from the memory, the text of the component and more, in [this order](#prompt-order).
5. The worker clones the repository, adds the changes made so far, starts a container (and the [services](#services) of the step, if it has any) and runs the agent or the script. You can watch the log live.
6. The worker sends the result: the changes as a patch, the report, a verdict, or a question for you.
7. The server decides what follows: the next step, a way back to an earlier one, a question for you, or the end.

```diagram
task-flow
```

Each step is a new session of the agent. A step knows only what its prompt says and what is in the files. Two steps of one task can run on two different workers.

The first step that runs fixes the commit of the branch the task starts from. All later steps of the task use the same commit.

## The states of a task {#task-states}

| State | Meaning |
|---|---|
| Queued | A step waits for a worker. The page of the task says why |
| Running | A worker works on a step |
| Needs you | The task waits for you: [three causes](#needs-you). It holds no worker while it waits for an approval or an answer |
| Done | All steps have passed |
| Failed | A step could not finish, a check failed too often, or the time limit is over. The page says what happened and what you can do. [Retry](#retry) is offered for every cause |
| Canceled | You stopped it. The work so far is kept, and you can [retry](#retry) it later |

## When a task needs you {#needs-you}

A task says **Needs you** for three reasons only:

1. **A question.** A plan or agent step may stop once, before it works, and ask you something. A step does this only when its **Questions** setting says so: **Never asks** (the value of every built-in component), **May ask once**, or **May ask once, unless a plan ran before**. The setting is on the step (pipeline page and New task) and, for all steps that use a component, on the component's page. The step's own setting wins. **Do not ask me questions** on the page New task switches it for every step of the task at once. The task page shows the question and waits for your answer.
2. **An Approve step.** A pipeline that has one waits for you there, with the changes and the results of the checks.
3. **A lost worker.** When a worker stops answering in the middle of a step and the project says **Ask me**, the farm asks whether to wait or to start the step again elsewhere. See [If a worker disappears](#worker-disappears).

Nothing else stops a task for you. An agent that is not allowed to ask looks up what is unclear in the code, the docs, the history and the web, chooses the most reasonable option and writes what it assumed in the plan or the report. Only when the work is truly impossible does it stop: then the task fails as blocked and says why.

**The time limit** counts only the time steps run, not the time the task waits (and nothing for a run that ended on a usage limit). A project starts with 8 hours; you can choose 1, 2, 4, 8, 24 or 72 hours, for the project and for each task. When it is used up, the task fails. You can [retry](#retry) it with a larger limit. A task keeps the limit it was created with: changing the project does not change tasks that are queued or running.

**What a finished task leaves:** an open pull request, a pushed branch (on other git servers than GitHub and GitLab), a patch to download when the pipeline has no pull request, or a report when no file was changed.
