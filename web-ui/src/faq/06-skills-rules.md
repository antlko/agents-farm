# Rules and skills

## Rules {#rules}

Rules are what every agent must know about a project: how to check the work, what not to touch, which language to write in. You edit them on the Memory tab.

They stand at the very start of the prompt of every step whose component receives rules, by default also of the Reviewer and the Tester. Project functions get them too. Helpers do not.

Keep them short. They cost tokens in every step. Put a long procedure into a skill instead.

## Skills {#skills}

A skill is a markdown text with instructions for one kind of work, for example how to add a migration. A project can have 50 skills of 64 KB each. You write one on the Skills tab or upload a `.md` file.

An agent gets a skill in one of two ways:

| Way | How | What the prompt says |
|---|---|---|
| Listed in a step | `skills:` in the pipeline, or under More in the step settings | "Read these files before you start and follow them" |
| Offered | The box **Offer to agents** at the skill. A new skill starts with it on | The name and the description only. The agent reads the file if it fits the task |

In both cases the text is a file in the container, not a part of the prompt. An offered skill costs only the tokens of its description until the agent reads it.

The description is the line `description:` in the header of the file. Without it, the first line of the text is used.

If a task needs a skill that the project does not have, New task says so before you start. If the skill is deleted while the task runs, the step fails and tells you its name.

## Files in the repository {#repository-files}

`AGENTS.md` and `CLAUDE.md` in the repository work as always. The farm tells every agent to read them first.

[Set up project](#set-up-project) can import such files. Then the farm keeps a copy:

- **Rules files** (`AGENTS.md`, `CLAUDE.md`, `docs/agents/*.md`): the copy is for you, to read on the Memory tab. It is not pasted into prompts, because the agents read the file itself.
- **Skills** (`.claude/skills`, `.agents/skills`): Claude Code finds the first folder by itself and Codex the second. The farm offers a copy only to the program that does not read its folder.
- **Helpers** (`.claude/agents`): Claude Code finds them by itself. The farm sends its copy only after you have edited it.

The farm never writes to these files. If you edit an imported skill or helper in the farm, your version becomes the farm's own text, and the page says so.
