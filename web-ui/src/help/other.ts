// Help tips of every other page. The rules are those of pipelines.ts.
import type { HelpEntry } from '.'

export const otherHelp = {
  // Control room, alerts, workers
  'control.alerts': { label: 'Alerts', text: 'Problems of workers and of the farm that you can fix. Each one says what to do and goes away by itself when it is solved. Mark as read hides one you know about.', faq: 'alerts' },
  'control.workers': { label: 'Workers', text: 'The machines that run the agents. Claude and Codex show whether the worker is signed in to that program, Local the models it runs itself. A Claude subscription also shows how much of its limit the runs used.', faq: 'workers' },
  'tasks.keys': { label: 'Keys', text: 'J and K move through the list, Enter opens the task.', faq: 'tab-control-room' },
  'worker.slots': { label: 'Slots', text: 'How much this worker does at the same time, 1 to 64. A step takes one slot unless its pipeline says more. Lowering the number stops nothing that runs already.', faq: 'slots' },
  'worker.limits': { label: 'Usage limits', text: 'Seen in the runs of this farm only: nothing is asked of the provider, so the numbers are as old as the last run. Claude may leave some out.', faq: 'usage-limits' },
  'worker.services': { label: 'Services', text: 'An existing service is one that already runs somewhere; the farm only passes its address and login. A started service is created by this worker for each step and removed after it. A project uses a worker service only when its settings switch the name on.', faq: 'services' },
  'service.variable': { label: 'Variable', text: 'The name the step reads the value by, for example CRM_DB_HOST. It is suggested from the service name and the label. Names that start with ANTHROPIC_, CLAUDE_, CODEX_, OPENAI_ or OPENCODE_ are refused: use APP_ instead.', faq: 'services-add' },
  'service.agent_gets': { label: 'What the agent gets', text: 'The host, which is the name of the service, and these variables. They stand under x-farm-env in the text; environment is for the service itself. Tick Secret for a password or a key: its value is saved as a secret of the project, and the text gets only the name.', faq: 'services-connect' },
  'service.compose': { label: 'Compose text', text: 'A small part of Docker Compose: image, command, environment, healthcheck, tmpfs and a few more. Volumes and ports are refused on purpose. Write ${FARM_PASSWORD} for a password made for each step, or ${NAME} for a secret of the project.', faq: 'services-compose' },
  'worker.local': { label: 'Local model', text: 'A model that runs on a server you own (Ollama, LM Studio, llama.cpp, vLLM, Strata, Basalt and others), instead of a subscription or an API key. The worker reaches it from its containers, so use the address a container sees. It has no usage limits and costs nothing.', faq: 'local-model' },
  'control.llm': { label: 'Model machines', text: 'A machine that only serves a model: Strata, Ollama or any OpenAI-compatible server (LM Studio, llama.cpp, vLLM, Basalt). The farm shows its models; only Strata and Ollama can be loaded and unloaded from here, and only Strata reports memory. A worker on another machine uses them.', faq: 'model-machine' },
  'llm.models': { label: 'Models', text: 'Every model this machine has: loaded, installed and the names you add. A pipeline step can use any of them, and the farm loads it when the step needs it. Several can be loaded at once if they fit in video memory; Install to worker gives a worker the model as its own.', faq: 'model-machine' },
  'llm.pipelines': { label: 'Add by name', text: 'For a model the server does not list, for example one that is not installed yet. The name stays in the list; a step on it waits until the model is installed.', faq: 'model-machine' },
  'llm.use': { label: 'In use', text: 'While a task has this machine in its pipeline, other tasks wait for it so that models are not switched under it. It is let go when the task ends, when the task waits for your approval, after 30 minutes with no step running, or when you press Release.', faq: 'model-machine' },
  'llm.context': { label: 'Context', text: 'How much text the model keeps in mind at once, in tokens. A longer context needs more video memory, and the server may load less than you ask. On Ollama the farm makes a copy of the model entry named -farmctx plus the number; it takes no extra disk.', faq: 'model-machine' },
  'llm.size': { label: 'Size', text: 'The size on disk as the model server reports it. It may be wrong: Strata gives some models (Qwen) only a part of the download. It is not the video memory the model needs.', faq: 'model-machine' },
  'llm.sharing': { label: 'Sharing', text: 'The model server offers its model to other machines on the network. Anyone on the network can reach the shared port unless the server asks for a key, so share only on a network you trust.', faq: 'local-model' },
  'task.tokens': { label: 'Tokens', text: 'Input is what the model read fresh; cache read and write are the parts taken from or stored in its cache. Output includes the reasoning. The cost is at API prices, which a subscription is not billed at; a run from an older worker has only its input sum, cached part included.', faq: 'task-tokens' },
  'worker.memory': { label: 'Memory', text: 'Used is the total minus what programs can get. The file cache is given back when a program needs it, but a hypervisor such as Proxmox counts it as used, so its number is about used plus file cache. The total is a little below the size of the VM, because the kernel keeps some.', faq: 'worker-memory' },
  'worker.disk': { label: 'Disk', text: 'What takes space on this machine. Clear removes it; what is needed again is made again, and what runs or is in use is left. The Docker build cache belongs to the whole machine, not only to the farm.', faq: 'worker-disk' },
  'worker.abilities': { label: 'Abilities', text: 'What this machine can do beyond running agents. A step can ask for one of them under "needs", for example a browser.', faq: 'browser' },

  // New task and the task page
  'newtask.project': { label: 'Values from the project', text: 'The pipeline, the time limit and the other values start as the project has them. What you change here counts for this task only.', faq: 'new-task' },
  'newtask.no_questions': { label: 'Do not ask me questions', text: 'The task does not stop to wait for an answer. The agents look up what is unclear, decide themselves and write in the plan or the report what they assumed. A step Approve still waits for you.', faq: 'needs-you' },
  'newtask.repository': { label: 'Repository', text: 'The agents work in a copy of this one repository.', faq: 'new-task' },
  'newtask.pipeline': { label: 'Pipeline', text: 'Choose a step to see and change its settings. Changes count for this task only; the saved pipeline stays as it is.', faq: 'new-task' },
  'task.time_limit': { label: 'Time limit', text: 'Counts only the time steps run, not the time they wait. When it is over, the task fails.', faq: 'task-states' },
  'task.branch': { label: 'Branch', text: 'The work starts from this branch, and a pull request goes into it. The farm never pushes to it directly.', faq: 'pull-request' },
  'retry.from': { label: 'Start from', text: 'The steps after it run again; the ones before it are not repeated. You can choose any step from the last pull request on to the one the task stands at.', faq: 'retry' },
  'retry.text': { label: 'Message', text: 'The agents read it as an addition to the task, in this step and in every later one. It stays in the task, and you can read it under Details.', faq: 'retry' },
  'retry.steps': { label: 'Steps that run again', text: 'What you set here counts for this task only; the saved pipeline stays as it is. A step that does not run again is not shown.', faq: 'retry' },
  'retry.keep': { label: 'Keep what was done', text: 'The agent finds the changes and reports made so far and builds on them. Without the tick a new task starts from the beginning, and this one stays as it is.', faq: 'retry' },
  'retry.limit': { label: 'Time limit', text: 'The task used all of its time. Choose a larger limit to go on. Only the time steps run counts, not the waiting.', faq: 'task-states' },
  'tasks.started': { label: 'Started', text: 'When the first step began, and below it the time the agents worked in all. Waiting for a worker or for you is not counted.', faq: 'tab-control-room' },
  'newtask.choose_project': { label: 'Project', text: 'The project decides the repositories, the pipeline, the workers and the time limit the task starts with. You can change them in the next step.', faq: 'new-task' },
  'task.send_back': { label: 'Send back', text: 'The agent works again. It gets your note and the work done so far.', faq: 'approval' },
  'task.report': { label: 'Written by the agent', text: 'These are the words of the agent. What the farm measured itself stands under Checks.', faq: 'task-page' },
  'task.checks': { label: 'Checks', text: 'The farm measured these results itself. The remarks are written by the tester or the reviewer.', faq: 'task-page' },
  'task.screenshots': { label: 'Screenshots', text: 'Pictures the agent took while it worked, at most 10 for each run.', faq: 'task-page' },

  'task.pr_text': { label: 'Pull request text', text: 'The farm writes this from the task and the report of the agent. You can change it until you approve. Secrets, addresses and emails are taken out.', faq: 'pr-text' },
  'task.commit_author': { label: 'Commit author', text: 'The name and email on the commit. The pull request itself is opened by the account that owns the access token.', faq: 'commit-authors' },
  'newtask.commit_author': { label: 'Commit author', text: 'The name and email on the commit. You can change it before you approve.', faq: 'commit-authors' },

  // project functions and agents
  'project.functions': { label: 'Project functions', text: 'Things the farm does with a whole project. Each one runs as a task on a worker, reads the repository and changes nothing in it.', faq: 'project-functions' },
  'project.setup': { label: 'Set up project', text: 'An agent studies the repository and suggests what is missing: rules, skills, helpers, a setup script. Rules files and skills that are there already are offered as copies. You approve each item.', faq: 'set-up-project' },
  'project.analyse': { label: 'Analyse project', text: 'An agent studies the code, the tests and the history and writes a report. It suggests nothing for the memory.', faq: 'analyse-project' },
  'project.function_worker': { label: 'Worker', text: 'Only workers this project may use are listed. If the one you choose is busy or offline, the task waits for it.', faq: 'project-functions' },
  'project.agents': { label: 'Agents of this project', text: 'What you do not change follows the farm. An agent that is switched off here is not used in new tasks of this project.', faq: 'project-agents' },

  // memory and skills
  'memory.search': { label: 'Who reads this', text: 'Agents receive the rules in every step. Up to 5 facts and finished tasks that match a task are added when a step starts: by default for the Planner, Coder, Analyst and Tester, unless their Receives says otherwise.', faq: 'memory-readers' },
  'memory.rules': { label: 'Rules', text: 'Written into the prompt of every step whose component receives rules, by default all of them. Agents also read AGENTS.md in the repository by themselves.', faq: 'rules' },
  'memory.facts': { label: 'Facts and notes', text: 'Short things worth knowing. The farm adds the ones that match a task to its prompt, at most 5 records together with finished tasks.', faq: 'memory-choice' },
  'memory.tasks': { label: 'Finished tasks', text: 'What each completed task did. The farm adds at most 2 that match a new task, and only results you approved.', faq: 'memory-choice' },
  'memory.files': { label: 'Rules in the repository', text: 'Agents read these files in the repository themselves. This is a copy for you and is not added to prompts.', faq: 'repository-files' },
  'memory.suggest': { label: 'Suggested facts', text: 'The last agent of a task may suggest up to 3 facts worth remembering. Nothing is saved until you approve it. New tasks start with the setting of the project.', faq: 'memory-write' },
  'suggestions.rules': { label: 'Suggested rules', text: 'If you approve, the text is added at the end of the rules of the project.', faq: 'rules' },
  'suggestions.files': { label: 'Files from the repository', text: 'The farm keeps a copy of each file as it is. Nothing is written to the repository. Open a file to read it.', faq: 'repository-files' },
  'project.skills': { label: 'Skills', text: 'A skill is a text with instructions, such as how to add a migration. A step that lists it reads it before it starts. An offered skill is shown to every step by name and description, and the agent reads it when it fits.', faq: 'skills' },
  'project.skill_name': { label: 'Skill name', text: 'Lowercase letters, digits and dashes. Pipelines refer to the skill by this name.', faq: 'skills' },
  'project.skill_text': { label: 'Skill text', text: 'One markdown text. A "description:" line in the header at the top becomes the summary; without it the first line is used.', faq: 'skills' },

  // project settings
  'project.repositories': { label: 'Repositories', text: 'The code the agents work in. Every task uses one of them.', faq: 'tab-projects' },
  'project.workers': { label: 'Workers', text: 'Only these workers run tasks of this project.', faq: 'worker-choice' },
  'project.cache': { label: 'Cache', text: 'A copy of the repository on each worker, so it is not downloaded again, and the folders of failed steps, kept for a day. Libraries are not cached: every step installs them again.', faq: 'worker-cache' },
  'project.services': { label: 'Services', text: 'Databases and other services the agent may use. Your own are listed first. Under "From your workers" you switch on the ones a worker has, by name.', faq: 'services' },
  'project.setup_script': { label: 'Setup script', text: 'Runs with bash before steps that may change files, for example to install packages. The agent runs in the same container, so it can read the secrets you give the script.', faq: 'secrets' },
  'project.max_tasks': { label: 'Tasks at the same time', text: 'How many started tasks of this project may be queued or running at once. More of them wait. A task that waits for you does not count.', faq: 'worker-choice' },
  'project.default_pipeline': { label: 'Default pipeline', text: 'New tasks of this project start with it. With None you choose a pipeline for every task.', faq: 'new-task' },
  'project.git_account': { label: 'Git account', text: 'The token of the account is used for this repository, unless the repository has a token of its own.', faq: 'git-accounts' },
  'project.token': { label: 'Access token', text: 'A token for this repository only; on GitLab it needs the scope api, and on GitHub also Workflows if tasks change .github/workflows. It is stored encrypted and never shown again. One token for many repositories belongs on the Connections page.', faq: 'git-accounts' },
  'project.secrets': { label: 'Secrets', text: 'A name and a value. Only the steps that name a secret get its value, and the setup script the ones you choose for it.', faq: 'secrets' },
  'project.secrets_log': { label: 'Access log', text: 'Every time a worker fetches secrets for a step it is recorded here. The newest 200 entries are shown.', faq: 'secrets' },

  // connections
  'connections.page': { label: 'Connections', text: 'Services the farm uses on your behalf.', faq: 'tab-connections' },
  'connections.accounts': { label: 'Git accounts', text: 'Connect GitHub or GitLab once, then choose repositories from a list in every project. The farm uses the token to read repositories, push branches and open pull requests.', faq: 'git-accounts' },
  'connections.name': { label: 'Name', text: 'Shown where you choose an account.', faq: 'git-accounts' },
  'connections.address': { label: 'GitLab address', text: 'https://gitlab.com, or the address of your own GitLab. An address with http:// works only for a private host.', faq: 'git-accounts' },
  'connections.token': { label: 'Access token', text: 'The farm checks the token before it saves it. It is stored encrypted and never shown again. A fine-grained token covers one organisation; for several use one account each, or a classic token.', faq: 'git-accounts' },
  'connections.authors': { label: 'Commit authors', text: 'Names and emails the farm can put on a commit. The email is public in the git history. On GitHub you can use your noreply address.', faq: 'commit-authors' },
} satisfies Record<string, HelpEntry>

/** Files whose visible hints may be longer than 60 characters (app/help.test.ts). */
export const otherHintsStay: string[] = ['pages/Auth.tsx']
