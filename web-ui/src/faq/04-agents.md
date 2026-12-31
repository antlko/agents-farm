# Agents

## Components {#components}

A component is the agent that runs a step: its instructions, its models, and what it may do.

| Built in | Works as | What it does |
|---|---|---|
| Planner | plan | Studies the task and writes a plan |
| Coder | agent | Changes the code and writes the report |
| Reviewer | reviewer | Reads the changes and says "ok" or "changes" |
| Tester | check | Uses the result like a person would |
| Analyst | agent | Answers a question with a written report |

You can change each of them and go back to the built-in version. Only what you changed stays yours. Everything else follows the built-in version, also after an update of the farm.

You can add your own components, for example "Coder 2.0" or "Deployer", and choose one in a step. **Copy** is the quickest way to start. The names of the built-in components cannot be used again.

A component that a saved pipeline uses cannot be deleted. Change the pipeline first.

## What a component may do {#what-it-may-do}

| Setting | Values | Where it is enforced |
|---|---|---|
| Works as | Plan, agent, reviewer or check. It decides what the step ends with. Fixed once the component exists; make a copy to change it | The server refuses a pipeline in which step and component do not match |
| Files | **Cannot change files**; **may change files, nothing is kept**; or **its changes are kept** (only for a component that works as an agent) | The worker mounts the repository read-only for the first. For the first two the server accepts no changes from the step |
| Receives | Project rules, project memory, the plan, reports of earlier steps, the changes, results of the checks | The server leaves the rest out of the prompt |
| Can ask | **Never asks**, **May ask once**, or **May ask once, unless a plan ran before it**. Only for plan and agent. A step can set its own value (**Questions** in its settings), which wins | The prompt allows or forbids it. A question that was not allowed stops the task as blocked. When it asks, the task says [Needs you](#needs-you) |

Without your changes the components have these values (a component you saved with its own value keeps it):

| | Planner | Coder | Analyst | Reviewer | Tester |
|---|---|---|---|---|---|
| Files | cannot change | kept | cannot change | cannot change | nothing is kept |
| Rules | yes | yes | yes | yes | yes |
| Memory | yes | yes | yes | no | yes |
| Plan | no | yes | yes | no | no |
| Earlier reports | yes | yes | yes | yes | no |
| The changes | no | no | no | yes | only the names of the files |
| Results of checks | no | no | no | yes | no |
| Can ask | never | never | never | never | never |

Every component always gets the task, the extra instructions of its step and its skills. A plan or agent step also always gets your answers and what was sent back to it.

**An honest limit of "Receives":** the changes made so far are in the files of the container. A component that does not receive the changes in its prompt can still look at them with `git diff`.

**Setup script and secrets:** a component that may change files also runs the [setup script](#secrets) of the project and gets its secrets. If you allow this for a reviewer or a planner, code of the author runs in their container.

## Helpers {#helpers}

A helper is an agent that a component calls while it works, to read a lot or to get a second opinion without filling its own context. **Researcher** and **Adviser** are built in. You can add any others, also a tester or a reviewer of your own.

- A step names its helpers under `subagents`. Only then does it have any.
- A helper you add to one project goes to every plan and agent step of this project that names at least one helper.
- A helper knows only what the component writes to it. It does not get the rules, the memory or the task by itself.
- A helper may use every tool of the step that calls it, and it can never do more than that step. In a step that cannot change files, no helper can.
- A helper can be limited to a list of tools with `tools:` in its file.
- Every call costs extra tokens. The component decides when to call one.

Steps that run in Codex work [without helpers](#claude-codex-files).

## Which model runs {#models}

Every component has a model and an effort for Claude and another pair for Codex. The program of the step decides which pair counts.

1. **The model:** the one named in the step, else the component's.
2. **The effort:** the one named in the step, else the component's if the model has this level, else the model's own.

The pages always show a real name, such as "Sonnet 5.6, medium". The farm sends the full ID of the model, so a new model never replaces yours by itself. The list of models is part of the farm and changes with an update. **Other model...** takes any ID.

| Built in | Claude | Codex |
|---|---|---|
| Planner | Opus 5.6, high | GPT-6.2 Sol, high |
| Coder | Sonnet 5.6, medium | GPT-6.2 Sol, medium |
| Reviewer | Sonnet 5.6, high | GPT-6.2 Sol, high |
| Tester | Sonnet 5.6, medium | GPT-6.2 Sol, medium |
| Analyst | Sonnet 5.6, high | GPT-6.2 Sol, high |
| Researcher (helper) | Haiku 5.5, medium | GPT-6 Luna, medium |
| Adviser (helper) | Opus 5.6, high | GPT-6.2 Sol, high |

A `model:` in the `config.yaml` of a worker has no effect on steps that run in Claude or Codex.

## The file of an agent {#agent-file}

Every agent is also a file: a header between two lines `---`, then the instructions. The page of an agent shows the form and the file side by side. You can edit either one.

The format is that of a Claude Code subagent. The settings of the farm stand under one extra key, `farm`, which Claude Code ignores.

```markdown
---
name: coder-2
description: Writes the change with the tests first.
model: claude-sonnet-5-6
effort: medium
farm:
  title: Coder 2.0
  component: agent
  files: keep
  receives: [rules, memory, plan, reports]
  asks: unless_planned
  codex: {model: gpt-6.2-sol, effort: medium}
---

You are the author of this change.
- Write the failing test first.
```

| Key | Meaning |
|---|---|
| `name` | The name that pipelines use: small letters, digits and `-` |
| `description` | One sentence. For a helper it says when to call it |
| `model`, `effort` | For Claude |
| `tools` | Only for a helper: the tools it is limited to. Without the line it may use all |
| `farm.title` | The name on the pages |
| `farm.component` | Only for a component, what it works as: `plan`, `agent`, `reviewer` or `check`. A file without this key is a helper |
| `farm.files` | `read`, `scratch` (nothing is kept) or `keep` |
| `farm.receives` | Any of `rules`, `memory`, `plan`, `reports`, `diff`, `checks` |
| `farm.asks` | `never`, `once` or `unless_planned` |
| `farm.codex` | Model and effort for Codex |

A file made by Claude Code can be pasted as it is. The farm says which of its keys it does not use. Keys that would change what the agent does, such as `hooks`, are refused.

The instructions can have 16 KB.

## What Claude Code and Codex receive {#claude-codex-files}

**A component** is not a file for the program. Its text is one part of the prompt, and its model and effort go into the command that starts the program. **Preview prompt** shows the whole text.

**Helpers in Claude Code** arrive as one JSON file, given with the option `--agents`. The server writes it. The page of a helper shows its part of this file. The farm uses JSON and not markdown files for one reason: a markdown file in the container would lose against a file of the same name in your repository, while `--agents` wins.

**Helpers in Codex** would each be a TOML file, and the page shows it. But the farm does not send these files yet: nobody has confirmed that Codex starts helpers when it runs without a person. So Codex steps run without helpers, and their prompts do not mention any.

## Shared texts {#shared-texts}

The farm adds texts of its own to a prompt: how to start, what to do with files, how to ask, how to finish, which facts to suggest. There are 27 of them, under Agents, Shared texts. All agents share them.

You can change each one and reset it to the built-in text.

- **Some words must stay.** The farm reads the report from `/farm/out/report.md`, for example. A text without this name would break the step, so it cannot be saved. The page lists these words with the reason.
- **After an update** a text you changed may lack something new. Then the farm uses the built-in text and shows an [alert](#alerts).
- **Three texts also protect the agent** from orders hidden in notes, pages and files: the one above the notes, the rules of a test, and the start of a project function. Keep that part when you change them.
- A project can have its own text about which facts to suggest. It is on the Memory tab.

## The order of a prompt {#prompt-order}

1. The rules of the project.
2. How to start: read `AGENTS.md` or `CLAUDE.md`.
3. The task, "Done when", and the messages added on [retry](#retry).
4. Notes from the [memory](#memory) that fit the task.
5. Skills.
6. The [services](#services) of the step, with the names of their variables. Secret values are not in the list.
7. The extra instructions of the step. In a check: what to test.
8. What earlier steps left: the plan, reports, feedback, results of checks, the changes. In a task that was started again, a plan or agent step also gets "Work already done in this task": the files changed so far and the newest reports.
9. The text of the component.
10. What the farm says about files, questions, tests and helpers.
11. How to finish, and the request for facts.

A part appears only if the component receives it and there is something to show. For a reviewer, parts 9 and 10 stand before part 8.

Long parts are cut: the changes at 200 KB, the plan at 16 KB, each report at 8 KB, all reports together at 24 KB.

**Preview prompt** in the pipeline editor and on the page of a component shows this text with an Edit link at each part you can change.

## Agents of a project {#project-agents}

A project uses the agents of the farm. On its Agents tab you can:

- **Change an agent for this project only.** What you do not change still follows the farm. Reset removes your version.
- **Switch an agent off.** New tasks that need a component that is off are refused. A helper that is off is left out, and the step runs without it. Tasks that run already are not affected by a component you switch off.
- **Add a helper** that only this project has.

A new component is added on the Agents page, for the whole farm, because pipelines belong to the whole farm too.
