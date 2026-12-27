# Project functions

## What they are {#project-functions}

A project function is a task that the farm has prepared for you. You start it on the Overview tab of a project. There are two: Set up project and Analyse project.

- **It only reads.** The repository is mounted read-only. Nothing is changed, committed or pushed.
- **It gets no secrets** of the project and no [services](#services), and the setup script does not run.
- **It uses tokens** of your agent, like any task.
- **It cannot ask you anything.**
- It gets the rules of the project and a list of what the farm already has, but not the facts and summaries.
- Only one task of the same function can be active in a project.

**Which worker runs it?** With "Any free worker" the first suitable one that asks for work takes it. You can also choose one from the list. Then the task waits for exactly this worker, also when it is busy or offline. The list shows only workers this project may use. See [how a step finds a worker](#worker-choice).

You also choose the program, the model, the effort, and the repository if there are several. "Anything to add?" goes into the task.

## Set up project {#set-up-project}

**What it does.** An agent looks for rules files, skills and helpers in the repository, reads the README, the build files and the layout, and suggests what is missing:

- rules for the project,
- a setup script that installs what the checks need,
- skills for procedures that are repeated,
- helpers, usually none,
- copies of the files that are there already.

**What stays.** Every item is a suggestion. You read it, change it if you want, and approve or reject it. What you approve becomes part of the project: its rules, skills, helpers or setup script. Unchanged copies of files can be imported together with one button.

A short summary of the run appears under Memory, Finished tasks. Agents do not receive the summary.

**You can run it again.** The agent is told what the project has, so that it suggests only what is new.

Read a setup script and a helper with care before you approve them: they run in later steps.

## Analyse project {#analyse-project}

**What it does.** An agent studies the code, the tests, the configuration and the recent history. It writes a report with at most 7 findings: risks and useful next improvements. For each one it says how sure it is, and gives a task you could start.

**What stays.** The report stays with its task. A short summary appears under Memory, Finished tasks.

**Agents receive neither the report nor the summary.** Nobody has approved them, and a finding may be wrong. The function suggests nothing for the memory.

To keep a finding for the agents, add it as a note on the Memory tab. To have it fixed, start a task with it.
