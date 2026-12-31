# Pipelines

The user manual for pipelines, agents and files is the **FAQ** of the dashboard. Its texts are files in this repository, so this page only links to them and adds what an operator needs to know besides.

| Question | FAQ section |
|---|---|
| What a pipeline is, the four built-in ones, adding, moving and removing steps, the keys | [Pipelines](../web-ui/src/faq/03-pipelines.md), "What a pipeline is" |
| Step types, tests with a prompt, tests that only report | "The kinds of steps" |
| Pipelines whose result is a text, and an agent that changes nothing | "Pipelines without code" |
| Approval, pull request, going back, slots, lost workers | the sections of these names |
| **Every YAML key**, with a full example | "Every key of the YAML" |
| What a warning means | "Warnings" |
| Components, helpers, what an agent may do, which model runs, the file of an agent, shared texts, the order of a prompt | [Agents](../web-ui/src/faq/04-agents.md) |
| Pipelines, agents and texts as files | [The farm as files](../web-ui/src/faq/10-files.md) |
| How a step finds a worker | [Workers](../web-ui/src/faq/08-workers.md) |

## The rules in short

- 1 to 40 steps, and at least one that does work: `plan`, `agent`, `check` or `reviewer`. No step is locked; approval and pull request are optional.
- At most one `pull_request`, with an `agent` step somewhere before it. A `goto` names an earlier `agent` step and never crosses the pull request.
- `component` names the agent that runs a step. It must work as the type of the step. Without it the built-in one runs: Planner, Coder, Tester or Reviewer.
- Unknown keys, wrong names and broken rules are errors with a line. Warnings (`push_without_approval`, `push_after_approval`, `nothing_to_push`, `after_push`, `nothing_to_approve`, `nothing_to_review`) never stop you.
- A task keeps its own copy of the pipeline.
- `worker: NAME` (any step) runs the step on that worker. Without it the step runs on the task's worker, or on any suitable one. The task start refuses a name that no worker has or that the project may not use. With `on_node_lost: retry` a step with its own worker still waits for that worker.
- `asks: never|once|unless_planned` (plan and agent steps; empty = the component's value) says whether the step may stop once with a question: the task then says Needs you until you answer. Every built-in component has `never`; `unless_planned` means once, but not when a plan step stands before it. The prompt follows the value that counts (step first, then component). Other causes of Needs you: an `approval` step, and a lost worker when the project says Ask me (`on_node_lost`).
- `machine: NAME` (a step that runs an agent) runs the step on a model of a [model machine](MODEL-SWITCHING.md). It needs `model` (letters, digits and `. _ : / @ + -`, up to 128; the name must be in the machine's list), `profile` is `opencode` (also when empty), `claude` or `codex`, and `subagents` must stay empty. `effort` is empty (the server's choice) or one of `low`, `medium`, `high`, `xhigh`, `max`; the task start refuses one that the machine's model does not list (a machine that does not say what its model takes refuses nothing). The worker needs no profile, sign-in or command for it. The task start refuses a machine that does not exist or a model that is not in its list.

```yaml
  - {id: research, type: plan, worker: laptop, machine: gpu-box, model: qwen3-30b, profile: opencode}
  - {id: code, type: agent, worker: office-pc, machine: gpu-box, model: qwen3-coder-30b}
```

```yaml
name: Default
description: Code, an independent review, your approval, then a pull request.
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
```

The built-in pipelines use the profile `claude`: a worker must offer it (`farm-node setup --agents claude`), or edit the pipeline to name a profile your workers have. They have no `check` step: the agent runs the project's checks itself, as the prompt tells it. Add a `check` when the farm should run a script of its own.

## Details of the test step

- The script runs with `bash -eo pipefail`, or `sh -e` when the image has no bash, so the first line that fails stops the step. When the step goes back, the agent gets the last 200 lines.
- With a prompt, what the script leaves running (a web server) stays reachable at `127.0.0.1` for the agent. The script runs without the agent's credential variables, which only prevents accidents (see [SECURITY.md](SECURITY.md)).
- A check with neither a script nor a prompt can be saved, but a new task with it is refused, unless the project still has a **Test command** from before round 1.
- `browser: false` (a step that runs an agent; without the line it is on) keeps the browser away from the step. `browser: true` is accepted and means the same as no line. Every step that runs an agent (plan, agent of any file mode, reviewer, check with a prompt) gets the browser image and the browser rules when the worker that takes it has the capability, unless it says `browser: false`; project functions get it only with `needs: [browser]`. `browser: false` together with `needs: [browser]` is an error on the field `browser`.
- `needs: [browser]` needs a worker set up with `farm-node setup --browser`; see [WORKER.md](WORKER.md). It is the only thing that restricts the choice of worker: without it a worker with no browser still takes the step, runs it without one, and its prompt does not mention a browser.
- The test runs before you approve. Do not deploy to production in it.

## Limits worth knowing

- `on_node_lost`: the task's value wins, then the pipeline's, then the project's.
- The time limit of a project is 8 hours when you do not choose another, and at most 72 hours (project and task). Migration `0011` moved projects that still had 2 hours to 8 hours and lowered a higher value to 72 hours; tasks keep their own limit.
- The time a step spent on a worker that was lost is not charged to the time limit of the task. **Retry** of a task that used up its limit asks for a larger one (up to 72 hours). A retry can also change the settings of the steps (model, browser, and so on) for that task only: the saved pipeline stays as it is.
- The pull request text is written by the farm from the task and the report (Summary only), with secrets, addresses and emails taken out. You can edit it, and choose the commit author, until the pull request step starts. A pipeline without an approval before it gives no chance to edit. See the FAQ section "The text of a pull request".
- A pull request that is being opened holds no slot, and removing a worker does not break it.
- Secret names such as `PATH`, `HOME`, `DOCKER_*`, `GIT_*`, `FARM_*` and `*_PROXY` are reserved; a step that names one fails at start.
- Models and their effort levels are listed in code (`backend/internal/catalog`) and change with a release of the farm. "Other model..." takes any ID.
- Helpers are for steps that run in Claude Code. Codex steps run without them.
- A step on a [local model](WORKER.md#local-model-optional) worker profile (`profile: local`) uses the model of that profile: the model and the helpers of the step are not used, and the picker offers no models for it. An `effort` of the step is sent to the model server (empty: the server's choice); the component's effort is not.

## Old workers

A step is never given to a worker that would run it wrongly. It waits for a newer one and does not hold up the steps behind it.

| Step (the first row that fits) | Needs revision |
|---|---|
| A step on a local profile of the worker with an `effort` | 11 |
| An agent or check step whose [services](../web-ui/src/faq/11-services.md) use a project secret (`${NAME}`) | 10 |
| An agent or check step of a project that has [services](../web-ui/src/faq/11-services.md) | 9 |
| A project function | 3 |
| The component's `files` value is not the usual one of its step type, for example Research | 4 |
| A check with a prompt | 3 |
| A step with `machine` and an `effort` | 6 |
| A step with `machine` | 5 |
| Everything else | 2 |

## Not supported in this version

`visual_test` (use a `check` with a `prompt` and `needs: [browser]`), `output`, `when`, and choosing `project` or `nodes` inside the pipeline give a message that says where to set it instead. See [ROADMAP.md](ROADMAP.md).
