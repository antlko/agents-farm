# Project memory

## How memory works {#memory}

Every project has a memory of its own. It holds what you wrote, what you approved, and short summaries of finished tasks.

When a step starts, the farm picks the parts that fit the task and writes them into the prompt. The agent does not remember anything by itself: each step is a new session.

You see and change everything on the Memory tab of the project.

## What is stored {#memory-parts}

| Part | Where it comes from | Who uses it |
|---|---|---|
| Rules | You write them, or approve them after [Set up project](#set-up-project) | Agents, in every step |
| Facts and notes | Agents suggest facts and you approve them. You can also write notes yourself, at most 1000 characters each | Agents, when they fit the task |
| Summaries of finished tasks | The server makes one from the report of each completed task | Agents, when they fit the task and you approved the result |
| Copies of the rules files of the repository | Set up project finds them and you import them | Only you. Agents read [the files in the repository](#repository-files) themselves |

## Who reads it {#memory-readers}

**Rules** go to every component that receives rules. By default these are all of them.

**Facts and summaries** go to the components that receive memory. By default these are the Planner, the Coder, the Analyst and the Tester. The Reviewer does not receive them, so that it judges the change by the task and not by notes. You can change this for each component under "Receives".

**Project functions** receive the rules, not the notes.

**A helper** receives nothing by itself, only what its caller writes to it.

An agent cannot search the memory. The farm chooses for it.

## When it is read {#memory-when}

At the moment a worker takes the step. A change you make while a step runs reaches the next step.

## How the farm chooses {#memory-choice}

The farm compares words, without a model. It takes the title, the description and "Done when" of the task (the first 8 KB) and reduces the words to their stems, in Russian and in English. So "migrations" also finds "migration".

**Facts**

- With 5 or fewer facts in the project, all of them are given.
- With more, a fact needs 2 shared stems with the task. A very short fact needs all of its own.

**Summaries**

- A summary needs 3 shared stems.
- You approved the result of its task, and no agent or plan step ran after that approval.
- You did not remove it from the memory.

**Order and limits**

- Facts come first, then summaries. In each group the most shared stems win, then the better rank of the text search, then the newest.
- A prompt gets at most 5 records, of them at most 2 summaries. So a project with exactly 5 facts leaves no place for summaries.
- A record is cut at 600 characters, and all of them have 4 KB together. What does not fit is left out whole.

**Write facts in the language of your tasks.** A Russian task and an English fact share no stems. This matters above 5 facts, because up to 5 all are given anyway.

## How it is written {#memory-write}

**Facts.** If "Suggest facts" is on, the last agent step of a task suggests at most 3 facts when it ends. The project has a setting for this, and each new task has a box.

- You decide about each suggestion when the task is completed or waits for your approval. Nothing is saved before.
- A suggestion that is close to a fact you have is offered as an update of that fact.
- A suggestion that is close to one you rejected is not shown again.

**Summaries.** The server makes the summary of a completed task from the report: the summary, the decisions, and what was not done. Failed and canceled tasks get none.

If the pipeline has no approval, or an agent or plan step ran after the last one, the summary is only for you: you can find it, but agents do not get it. Nobody has approved that text. The page says so.

## What it costs {#memory-cost}

| Part | Tokens |
|---|---|
| Notes | at most 4 KB, about 1000 tokens, in each step that receives them |
| Rules | as long as you write them, in every step |
| The request for facts | about 300 tokens to read and 200 to write, once for each task |
| Choosing notes and making summaries | none, the server does it without a model |

## What it is not {#memory-not}

- **It is not shared.** The memory of one project is never used in another.
- **It is not sent anywhere,** except inside the prompts of this project.
- **It does not learn by itself.** Nothing an agent writes becomes a rule, a fact or a skill before you approve it.
- **It is not the history of tasks.** Reports, logs and changes stay on the page of each task.
