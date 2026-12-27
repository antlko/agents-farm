# The farm as files

## What the files are for {#farm-files}

Pipelines, agents and shared texts can be files in a folder. Keep the folder in a git repository, and you have a history, reviews, and a way to set up a second farm in the same way.

Open Pipelines, **Files**. There you download everything as a ZIP file, or load files from a ZIP or a repository.

The farm works from its database, not from the folder. The dashboard is one way to change it, the files are another. Nothing goes from the folder to the farm by itself, and the farm does not write to your repository.

## The folders {#files-layout}

```
README.md               what this folder is
pipelines/README.md     a list of all pipelines with links
pipelines/default.yaml  one pipeline
agents/coder.md         one component or helper
agents/researcher.md
texts/finish.md         one shared text
```

- **Pipelines** are the same YAML as in the editor, with your comments. See [every key](#pipeline-yaml). The farm finds a pipeline by its `name:`, not by the name of the file.
- **Agents** are markdown files with a header. See [the file of an agent](#agent-file).
- **Texts** contain only the text. The name of the file says which one it is.
- **The two README files** are written for people. The farm does not read them. The list in `pipelines/README.md` takes its texts from the `description:` lines.

The download contains everything, also what you never changed, so that the folder describes the whole farm.

## Loading files {#files-load}

1. Choose a ZIP file, or a repository of an account under [Connections](#tab-connections) with a branch and a folder.
2. Press **Compare**. The farm reads the files and shows every difference. Nothing has changed yet.
3. Look at the differences. **Show** opens them line by line.
4. Choose what you want and press **Apply**.

**Additions and changes are chosen for you, removals are not.** Something is offered for removal when the farm has it and the folder does not. For a built-in agent or a shared text, "remove" means back to the built-in version. If a whole folder is missing, for example `texts`, nothing of that kind is offered for removal.

**Errors:** with one error in any file nothing can be applied. The page lists all of them with file and line.

**Warnings** show what gets more rights: a script that runs on your workers, a new secret, a push without your approval, an agent that can now change files or use more tools.

**What cannot be applied:** a pipeline that is the default of a project cannot be removed, and an agent cannot change what it works as. The same goes for a pipeline whose component or helper is not in the farm and was not chosen with it. The page says why.

All chosen changes are applied together or not at all. If somebody changed the farm after your comparison, you have to compare again.

**Limits:** a ZIP of 2 MB with 500 entries and 8 MB unpacked; 64 KB for a pipeline, 32 KB for an agent, 16 KB for a text. Other files are left out and counted.

**Links** (symbolic links) are refused. In a ZIP this counts for the whole archive, so a repository with a link anywhere cannot be loaded as a ZIP. Choose the repository itself instead: then the farm looks only into the three folders.

From a repository the farm only reads, and only when you press Compare. If the list of files cannot be read to its end, the comparison stops with an error, so that nothing is offered for removal by mistake.

## What is not in the files {#files-not-included}

- **Values of secrets.** A pipeline contains only their names. Enter the values in each project again.
- **Services.** Their addresses, logins and Compose texts stay in the farm, so a file never carries a password or opens a way to a machine. Add them again in the settings of a project or on a worker.
- **Everything that belongs to one project:** its rules, facts, skills, settings, and its own versions of agents. Facts may quote private code.
- **Workers, git accounts, tasks and their history.** To move or save the whole farm, back up its database.
