# Pipelines

## What a pipeline is {#pipelines}

A pipeline is a list of 1 to 40 steps. A task goes through them from top to bottom. A step starts when the one before it has passed.

Four pipelines are there from the start:

| Pipeline | Steps |
|---|---|
| Default | Code, a review, your approval, a pull request |
| Quick fix | Code, your approval, a pull request |
| Plan first | A plan, code, a review, your approval, a pull request |
| Research | One agent that answers a question. Nothing is changed or pushed |

You can change them, delete them and add your own. The default pipeline of a project cannot be deleted while the project uses it. **Copy** on the page of a pipeline opens a new one with the same steps, which is stored when you press Create pipeline.

**Changing the steps.** No step is locked. A pipeline needs only one step that does work: a plan, an agent, a check or a review.

- **Add** puts a new step after the chosen one. You choose a component, a script, an approval or a pull request.
- **Move** a step with its handle, or with the keys below.
- **Remove** a step with the x in its row. **Undo** under the list brings it back, until your next change.
- If a check or a review went back to a step that is gone or stands later now, it goes back to the nearest agent step before it. If there is none, it no longer goes back. The note under the list says so.

| Key in the list of steps | What it does |
|---|---|
| Up, Down, Home, End | Choose a step |
| Enter | Go to the settings of the step |
| Alt with Up or Down | Move the step |
| Delete or Backspace | Remove the step |

**Form and YAML** are the same pipeline. A change in one shows in the other, also while something is still wrong. The mistake is marked at its field and at its line, and you can save when it is fixed. **Show YAML** and **Hide YAML** open and close the text; the browser remembers your choice. If the text cannot be read at all, the form waits until you have repaired it.

## The kinds of steps {#step-types}

| Type | What it does | It passes when |
|---|---|---|
| `plan` | An agent studies the task and writes a plan. Later steps that receive a plan get the last one before them | there is a plan |
| `agent` | An agent does the work and writes a report. In the built-in pipelines this step is called Code | it has changed files, or its report is the result (see [no code](#no-code-pipelines)) |
| `check` | Runs your script. With a prompt, an agent then uses the result like a person would | the script ends without an error, and the agent says "ok" |
| `reviewer` | An agent reads the changes and says "ok" or "changes" | the verdict is "ok" |
| `approval` | The task waits for you | you approve |
| `pull_request` | Pushes the changes and opens a pull request | the branch is pushed and the request is open |

**A check without a prompt** is a script only. It uses no tokens. The first line that fails stops it.

**A check with a prompt** runs the script first, if there is one, for example to build and start your program. If the script fails, the agent does not start. The prompt says what to test. The agent may change files while it tests, but nothing of that is kept.

**A check that only reports** (`blocking: false`) never stops the task. What it finds is shown to you in amber.

A check that stands before your approval runs without it. Do not deploy to production there.

**Services.** Agent and check steps get the [services](#services) of their project: a test database, for example. Plan, reviewer and pull request steps do not. There is no key in the YAML for this: the project decides.

## Pipelines without code {#no-code-pipelines}

One agent step is a full pipeline. The built-in **Research** is an example: the component Analyst cannot change files, and its report is the result of the task. A task always works in a copy of one repository, also when its result is only a text.

Use a component that [cannot change files, or whose changes are not kept](#what-it-may-do), when the result is a text or something outside the repository, for example a deployment. Every step after it runs as usual.

A component whose changes are kept, such as the Coder, can also end with a report only, for example because the task was a question. Then:

- The steps up to the next agent or plan step are skipped, because there is nothing to check or to push.
- An approval with an agent or plan step after it is not skipped. The task waits there for you, without changes to read, and nothing after it runs before you approve.
- If no such step follows, the task is done, and the report is its result.

But the step **fails with "no changes"** in these cases, so an agent that did nothing never makes a check green:

- It wrote no report file, and a check, a review or a pull request comes later that works on its changes. (If nothing like that comes later, its last message counts as the report.)
- An earlier step has changed files already.
- A check or a review sent the work back, and the agent changed nothing.

Then you can press [Retry](#retry), or Send back with a note. In the window of Retry each step that runs again has a box **Browser**: it starts as the step has it, and it counts for this task only. See [Browser](#browser).

Without a pull request step the changes are not pushed. The page of the task offers them as a patch.

## Approval {#approval}

The task waits until you decide. It holds no worker meanwhile.

- **Approve** starts the next step at once, and there is no undo. The button is called Create PR or Push branch when that comes next.
- **Send back** needs a note. The work goes back to the first agent step after the previous approval. If there is none, it goes to the first plan step after it, else to the nearest agent or plan step before. All rounds start from zero again.

An approval is skipped only when a report without changes ends the task there, so nothing runs after it. See [no code](#no-code-pipelines).

A pipeline can have several approvals, or none. For example "plan, approval, code, approval, pull request" lets you agree on the plan first.

If the changes were updated after you opened the page, the farm refuses the approval and asks you to read them again.

A finished task can be sent back too: to its last agent step, or to the last plan step if it has no agent step. If a pull request step has pushed the changes, only steps after it count.

## Pull request {#pull-request}

The step makes one commit from all kept changes of the task and pushes it to a new branch, `farm/task-<number>-<title>`. The worker refuses to push to any branch that does not start with `farm/`, so your base branch is never touched.

On GitHub and GitLab the farm then opens a pull request (GitLab calls it a merge request) into the branch the task started from. On other git servers it only pushes the branch.

The title and the text are written by the farm itself, from the task and the report of the agent (see [the text of a pull request](#pr-text)). The pull request is opened by the account that owns the access token. The commit gets the [author](#commit-authors) you choose.

- A pipeline can have one pull request step, and an agent step has to stand before it.
- Steps may follow it. What they change is not added to the pull request.
- Without changes the step is skipped, and the task goes on.
- **Without an approval before it, the branch is pushed without asking you.** The same is true for changes that an agent makes after your last approval. The editor and New task [warn you](#warnings) in both cases.

## The text of a pull request {#pr-text}

The server writes the title, the description and the commit message. No extra model is used. They are made like this:

- **Title:** the title of the agent's report, or the title of the task when there is no report file.
- **Description:** the task (its title, text and "Done when"), the **Summary** of the report, and a line that says the farm made it. Decisions, checks, the rest of the report and the address of the farm are not included.
- **Commit message:** the title, an empty line and the description.

Before the text is used, the farm takes out what must not be public: the values of the project's secrets and services, access tokens and passwords, private keys, logins, private addresses and IP addresses, and email addresses. They are replaced by `[removed]`. This is best effort, not a guarantee. Read the text.

While the task waits for approval, the card **Pull request** on the page of the task shows the text. You can change it and press **Save**, or press **Approve**, which saves it first. A text that holds something the farm would remove is refused, and the message names the kind (for example "email"), never the value. **Reset** brings the written text back.

You can change the text until the pull request step starts. If that step failed, you can change it before **[Retry](#retry)**. **Send back** drops your text, because the changes will be made again; the chosen author stays.

A pipeline without an approval before the pull request step gives you no chance to change the text. For a plain git repository there is no pull request, so the card shows only the commit message and the author.

## Commit authors {#commit-authors}

Without a choice, commits are made as the farm's own author (`COMMIT_AUTHOR_NAME` and `COMMIT_AUTHOR_EMAIL` in the server settings). On **Connections**, under **Commit authors**, you can add names and emails, for example your own. The email is public in the git history of the repository. On GitHub you can use your noreply address, which you find in your email settings.

On **New task** the select **Commit author** shows when the pipeline has a pull request step and there is at least one author. You can change it on the card **Pull request** until the step starts. Deleting an author does not change commits that were pushed; tasks that used it go back to the farm's own author.

This is only the author of the commit. The pull request itself is opened under the account that owns the access token, so on GitHub it shows that account as its creator.

## Going back {#loops}

```diagram
loops
```

A check or a review can send the task back to an earlier agent step: `on_fail: {goto: code, max: 3}` in a check, `on_reject` in a review. The agent gets the end of the output, or the remarks. Then all steps in between run again. Once the check or review has passed, no step gets its old remarks any more.

`max` is 1 to 10 and counts the **returns**. A check with `max: 3` runs at most 4 times: once, and once after each return.

When the limit is reached, or when the step has no way back, the task fails. You can send it back with a note of your own, or [retry](#retry) it with a message: the rounds start from zero again.

If no agent or plan step stands before the check, there is nothing to send the task back to. Send back is not offered. You can [retry](#retry) the check itself, or start a new task when the cause is fixed.

A step after the pull request cannot send the task back to a step before it.

## Slots {#slots}

A slot is a share of a worker: 2 processors and at least 4 GB of memory, unless the server is set up with other values (`SLOT_CPUS` and `SLOT_MEMORY_MB`). A container gets as much as its step has slots, and not more.

**Memory.** A worker with more memory than its slots need shares all of it between them. One eighth, at least 1 GB, stays for the system, and the [services](#services) of a step come out of its share. A worker with 12 GB and one slot gives a step about 10 GB, with two slots about 5 GB each. So fewer slots mean more memory for each step.

**"The step ran out of memory"** means the step reached its own limit, not that the machine was full. The message names the limit. Lower the slots of the worker or use a machine with more memory, then retry. When only one program in the step was stopped, such as a test or a browser tab, and the step still ended well, its result counts and the log has a line about it.

- **A worker** has 1 to 64 slots. You set the number on its page. The page also says how many the machine has room for.
- **A step** takes 1 slot unless the pipeline says more. `all` means the whole worker: the step waits until the machine is free and then runs alone.

A step waits until one worker has enough free slots. A step that asks for more slots than any worker has would wait forever; the farm says so before you start the task.

```diagram
slots
```

## A worker for a step {#step-worker}

Each step can run on its own worker: choose **Worker for this step** in its settings, or write `worker: macbook`. Without it the step runs on the worker of the task, or on any suitable one. The step waits until that worker is online, has the program and has free slots. The task start refuses a name that no worker has, or a worker the project may not use.

An example that plans on one machine and codes on another:

```
steps:
  - {id: plan, type: plan, worker: macbook, profile: claude}
  - {id: code, type: agent, worker: office-pc, profile: claude}
```

## If a worker disappears {#worker-disappears}

```diagram
worker-lost
```

A laptop sleeps, a machine restarts. When the farm has not heard from a worker for 60 seconds, its step counts as lost. Then:

| Setting | What happens |
|---|---|
| `ask` | The task waits for you: wait for the worker, or start the step again on another one |
| `wait` | The step waits until this worker is back |
| `retry` | The step starts over at once on any suitable worker. What the lost worker did is not kept |

If the worker comes back while the step still waits for it, the work goes on where it was. A worker that you **removed** never comes back, so the farm does not wait for it: the task asks you instead, and the only choice is to start the step again on another worker (this also holds for `wait`). A step that has its own `worker` waits for that worker also with `retry`: it does not start on another one.

The setting of the task counts first, then that of the pipeline, then that of the project.

## Every key of the YAML {#pipeline-yaml}

A pipeline is a YAML file. The form writes this file for you and keeps your comments.

```yaml
name: Shop
description: Plan, code, tests, a look at the site, review, approval, pull request.
on_node_lost: ask
steps:
  - id: plan
    type: plan
    profile: claude
    subagents: [researcher, adviser]
  - id: code
    type: agent
    component: coder-2
    profile: claude
    model: claude-opus-5-6
    effort: high
    skills: [go-style]
    secrets: [STRIPE_TEST_KEY]
    prompt: Keep the public API as it is.
  - id: test
    type: check
    run: |
      make build
      make test
    slots: 2
    on_fail: {goto: code, max: 3}
  - id: look
    type: check
    name: Look at the site
    profile: claude
    run: ./scripts/start.sh
    prompt: Open http://127.0.0.1:3000 and buy something with a test card.
    needs: [browser]
    blocking: false
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
```

| Key of a pipeline | Meaning |
|---|---|
| `name` | The name in the list, at most 60 characters. It has to be there |
| `description` | One line that says what the pipeline does, at most 200 characters |
| `on_node_lost` | `ask`, `wait` or `retry`: [if a worker disappears](#worker-disappears) |
| `steps` | The list of steps, 1 to 40 |

| Key of a step | Where | Meaning |
|---|---|---|
| `id` | every step | A short name of its own: small letters, digits, `-` and `_`. `goto` uses it |
| `type` | every step | `plan`, `agent`, `check`, `reviewer`, `approval` or `pull_request` |
| `name` | every step | The name on the pages. Without it: Plan, Code, Tests, Review, Approve or Pull request |
| `profile` | steps with an agent, needed there | The program that runs the agent, as the worker calls it: `claude` or `codex`. With `machine`: `opencode` (without it too), `claude` or `codex` |
| `worker` | every step | The name of the worker that runs this step. Without it the step runs on the worker of the task ([a worker for a step](#step-worker)) |
| `machine` | steps with an agent | The name of a [model machine](#model-machine). The step then needs a `model` from the list of that machine, and has no `subagents` |
| `component` | steps with an agent | The agent that runs the step. Without it: Planner, Coder, Tester or Reviewer, by type |
| `model`, `effort` | steps with an agent | Instead of [the component's own](#models). Effort is `low`, `medium`, `high`, `xhigh` or `max`. With `machine`, `model` is the name of a model of the machine, and `effort` is one of the levels that model lists there (see [Model machine](#model-machine)); without it the server chooses |
| `asks` | plan and agent steps | `never`, `once` or `unless_planned`: whether the step may stop once with a question ([Needs you](#needs-you)). Without it the component's value counts, and the built-in components never ask |
| `prompt` | steps with an agent | Extra instructions for this step. In a check: what to test |
| `skills` | steps with an agent | [Skills](#skills) of the project the agent reads first, at most 10 |
| `subagents` | steps with an agent | [Helpers](#helpers) the component may call, at most 10 |
| `run` | check | The script, run with bash, at most 32 KB |
| `blocking` | check | `false`: the step only reports, the task goes on |
| `on_fail` | check | Where to go back: `{goto: code, max: 3}` |
| `on_reject` | reviewer | The same for a review |
| `slots` | steps that run something | 1 to 64, or `all` for the whole worker. Without it: 1 |
| `secrets` | steps that run something | Names of [secrets](#secrets) of the project. Only this step gets their values. Services have no key: every agent and check step gets the [services](#services) of its project, and a secret and a service must not use the same variable name |
| `needs` | not in an approval | What the worker must have: `browser`, `docker` or `local_repos` |
| `browser` | steps that run an agent | `false` = the step never gets the browser. Without the line it gets the [browser](#browser) of its worker when there is one. `true` is the same as no line; `false` together with `needs: [browser]` is an error |

A key the farm does not know is an error that names its line, so a typing mistake never passes silently.

## Warnings {#warnings}

A warning says that something is allowed but maybe not meant. It never stops you from saving a pipeline or starting a task. The pages Pipelines and Files look at the agents of the farm; New task also looks at the versions of the project.

| Case | Why it matters |
|---|---|
| A pull request without an approval before it | The branch is pushed without asking you |
| An agent changes files between your last approval and the pull request | Those changes are pushed without asking you again |
| A pull request, but no step before it changes files | The step will be skipped |
| An agent changes files after the pull request | Those changes are not in the pull request |
| An approval as the first step | There is nothing to approve yet |
| A review with no plan or agent step before it | There is nothing to read |
