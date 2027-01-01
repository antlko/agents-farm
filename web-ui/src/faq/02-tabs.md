# The pages

## Control room {#tab-control-room}

The start page answers three questions: what waits for you, what runs now, and why the rest does not.

- **The tiles** count tasks that need you, failed, run, or wait. A click on one filters the list of tasks below. The fifth tile counts the [alerts](#alerts) and opens their page.
- **Workers** shows each machine, its free slots, and whether it is signed in to Claude and Codex. A Local column (when a worker has local models) says Online, "2 of 3 online", Offline or Key needed; a click opens the list with Add model ([Local model](#local-model)).
- **Model machines** (shown when there is one) lists each machine, whether it is free or in use by a task, and how many tasks wait for it. A click opens its page ([Model machine](#model-machine)).
- **Tasks** lists the tasks of all projects, with search and filters, 10 on a page (20 on the page of a project). The column **Started** says when the first step began and, under it, how long the agents worked in all. Waiting for a worker or for you is not counted. The time goes on counting while the task runs. The filter **Canceled** finds a task you stopped, for example to [retry](#retry) it. **Previous** and **Next** turn the pages. The keys J and K move through the list, Enter opens a task.
- **Connect worker** shows the command that adds a machine. It works once, for one hour.

The page updates by itself.

On a phone the pages are in the menu at the top left, and a touch anywhere on a worker, a model machine, a task, a project or a pipeline opens it.

## Projects {#tab-projects}

Every task belongs to one project. Memory, skills, secrets and repositories of a project are never used in another one. Workers, pipelines, agents and shared texts belong to the whole farm. When you create a project, its Overview opens.

| Tab | What is there | What it changes |
|---|---|---|
| Overview | What needs you in this project, its tasks, and the [project functions](#project-functions) | Starts tasks |
| Memory | [Rules, facts and finished tasks](#memory) | The prompts of all steps that start from now on |
| Agents | The agents as this project uses them | A version for this project only, or a [switch to turn an agent off](#project-agents) |
| Skills | [Skills](#skills): texts with instructions | What a step can read before it starts |
| Settings | Repositories, workers, setup script, limits, secrets, [services](#services), cache | How and where the tasks of this project run |

## Pipelines {#tab-pipelines}

The saved [pipelines](#pipelines). A new task starts with a copy of one, so a change here counts only for tasks you start afterwards. You edit the steps in a form or as YAML; both always show the same.

**Files** downloads all pipelines, agents and shared texts, or loads them from a ZIP file or a repository. See [the farm as files](#farm-files).

## Agents {#tab-agents}

- **Agents** lists the [components](#components), which run the steps, and the [helpers](#helpers) they can call. Each agent can be edited as a form or as a file.
- **Shared texts** lists the [texts the farm adds](#shared-texts) to prompts, for example how to finish a step.

A change counts for every step that starts from now on, in all projects that have no version of their own.

## Connections {#tab-connections}

Your [accounts](#git-accounts) at GitHub and GitLab. With a connected account you choose repositories from a list when you set up a project, and one access token serves all of them.

**Commit authors** are names and emails the farm can put on the commits of a task, for example your own ([Commit authors](#commit-authors)).

Databases and other services are not here. They are under **Services** in the settings of a project and on the page of a worker ([Services](#services)).

## FAQ {#tab-faq}

This page. The round "?" buttons on the other pages open a short explanation, and **Read more** leads to a section here. Each heading has a button that copies a link to it.

## Alerts {#alerts}

An alert is a problem that you can fix. It goes away by itself when the problem is gone. **Mark as read** on a row, or **Mark all as read**, takes it off the lists and the Control room count; it moves to the **Read** chip. The same problem stays read while it lasts; if it goes away and comes back, it is unread again. A local model that does not answer is not an alert: it shows as Offline.

- **From a worker:** Docker is not running, the disk is almost full, the runner image is not built, an agent needs signing in, a usage limit is reached, the worker is offline or needs an update.
- **From the farm:** a [shared text](#shared-texts) you changed lacks something the farm needs.

Alerts are grouped by worker. A red one is an error: with it a worker takes no tasks. An amber one is a warning.

## New task {#new-task}

**New task** first asks for the **project**: a list with the number of repositories (with more than 8 projects there is a search box). With only one project the form opens at once. The project stays in the address, so Back returns to the list. Then:

1. Check the **project**. The pipeline, the time limit and the other values start as the project has them. Another project changes the repository and the pipeline, and keeps your text.
2. Describe **what should be done, and why**. One sentence is enough to start. "Done when" tells the agents how to know that it works. With **Do not ask me questions** ticked the task never waits for an answer: a plan comes with the research and the assumptions of the agent instead. It is ticked when no step of the pipeline may ask. An Approve step still waits for you ([when a task needs you](#needs-you)).
3. Choose the **repository** and the branch to start from.
4. Choose the **pipeline**. You can change its steps for this one task; the saved pipeline stays as it is.
5. Choose a **worker**, or leave it to the farm.

The box on the right says whether the task can start now, which workers can take its first step, which steps get secrets, and what your part will be. When the project uses a [service](#services) that a worker does not have, that worker is named with the reason. If a step cannot run anywhere, the reason stands at the field you have to change.

## The page of a task {#task-page}

- **The line of steps** on top shows where the task is. A click on a step opens its log.
- **Result**: the report, the plan, the results of the checks, screenshots, the changes, and facts the agent suggests. A click on a screenshot opens it over the whole window; another click shows it at its own size, and the arrow keys move to the next one.
- **Log**: what the agent or the script wrote, live. Each entry of an agent has the time it was written (hours, minutes and seconds, in your time zone; the full date is in the tooltip, and the day stands once where it changes). In the log of a check or a pull request the time stands at the lines where the second changes. Raw and Copy have the time too. A log written before this existed has no times.
- **Details**: the task as you wrote it (a text of more than about 8 lines is cut, with **Show more**), the messages you added on [retry](#retry), the **Tokens** of the task by model (see [Tokens of a task](#task-tokens)), every run with its model and time, and the timeline.

The report is written by the agent. The results under **Checks** are measured by the farm; only the remarks there come from an agent.

You see only the buttons that are possible now:

| Button | What happens |
|---|---|
| Create PR, Push branch, Approve | The next step starts at once |
| Send back | An earlier agent or plan step works again, with your note. Also offered when the push was refused |
| Send answer | The agent gets your answer and goes on |
| Retry | Opens the window of [Retry](#retry): where to start from, a message, the model and browser of the steps, and whether to keep the work. Offered for a failed or canceled task. Not offered in an archived project, and neither is Send back |
| Keep waiting, Retry on another worker | Your decision when a worker is gone. Retry on another worker opens the same window. Keep waiting is not offered when you removed that worker |
| Download patch | The changes as a file, when the pipeline has no pull request |
| Cancel task | The step stops. The work done so far is kept, and you can [retry](#retry) the task later. A branch or a pull request that exists already stays |

## Tokens of a task {#task-tokens}

**Details, Tokens** has one row for each model the task used, with the kinds of tokens apart, and a **Total** row when there are two or more models. It adds up every run of the task, retries included, and the biggest model is first.

- **Input** is the prompt the model read fresh. **Cache read** is the part it took from its cache, and **Cache write** the part it stored for later. The three together are the whole prompt. **Output** is what the model wrote; when the agent tells how much of it was reasoning, that stands below it.
- **Cost** is shown only when an agent reports one. It is at API prices. A subscription is not billed that way, so it is not a bill. A model on a worker's own machine costs nothing.
- **Several models in one run.** Claude Code names every model a run used, helpers and subagents included, so they have their own rows. Codex and OpenCode do not name the model in their output: the row carries the model the step asked for, or the one of the worker's profile (on a model machine, that model).
- **"Cached part not recorded"** is a run from before this version or from a worker that is not updated. It has only its sum: the input counts the cached part too, and the cache columns stay empty. The same model can therefore have two rows, and the Total adds the columns as shown.
- **Not the same as the sums an agent reports.** Claude Code reports a total for the run and a list by model. The farm shows the list, and it may be larger than the total when the total leaves out subagents. The two are not forced to agree.
- **Reasoning** is a part of Output. Claude does not report it. For Codex it is read from its events. OpenCode reports a reasoning count, but it is **not verified** whether that count is inside Output, so it is left out.
- A worker needs revision 13 to report the split.

## Retry {#retry}

**Retry** is offered for a failed task (every cause, also when the round limit or the time limit is reached), for a canceled task, and for a step whose worker is lost (**Retry on another worker**). It opens a window:

- **Start from**: the step that runs first. You can choose any step from after the last pull request on to the one the task stands at, never a later one, so nothing jumps over an approval. It shows only when there is a choice. The steps after it run again, and the rounds of every step start from zero.
- **Anything to add? (optional)**: a message for the agents, up to 20000 characters, for example one more criterion. It is added to the task in the prompt of every step, also of the reviewer and the testers, and stays on the page of the task under **Details, Added on retry**.
- **Steps**: where the model runs, the program, the model, the effort and the **Browser** box of every step that runs again and uses an agent. A step on a model machine can go on with Claude or Codex: choose **Cloud or the worker's own model** under **Model runs on**, then the program and the model. They count for this task only; the saved pipeline stays as it is. A project function has no such part.
- **Time limit**: shown only when the time of the task is used up. Choose a larger one. When none is large enough, only a new task helps.
- **Keep what was done so far**: ticked at first.

**What is kept.** The changes and the reports made so far stay in the task. The agent that runs again is told that the workspace already holds them, and builds on them (the shared text "Work already done", under [Shared texts](#shared-texts)). When a step was canceled or failed, the unfinished changes of that step are kept too, if the worker runs the new `farm-node`; an older worker keeps nothing of a canceled step (the page of the worker says when it needs an update). What a worker that disappeared did is not kept. When you start from an earlier step, the pull request text is written again if an agent step lies between.

**Start from zero.** Untick the box. The window then starts nothing; its button is **Open new task form**. The form is filled in as the original task was: project, repository, branch, text, "Done when", the pipeline of the task (the saved pipeline of the same name is chosen when it exists), worker, time limit, facts and commit author. Your message is added to the text after an empty line, and so are the messages of earlier retries. The steps you changed in the window replace the pipeline. This task stays as it is. What no longer exists, such as a repository or a worker, is replaced by the usual choice.

Right after **Cancel** the worker may still be saving the work of the stopped step. Then Retry says "Try again in a few seconds".
