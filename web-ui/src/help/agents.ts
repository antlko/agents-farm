// Help tips of the Agents pages, the shared texts and the farm files. The rules are those of pipelines.ts.
import type { HelpEntry } from '.'

export const agentsHelp = {
  'agents.page': { label: 'Agents', text: 'Changes count for steps that start from now on. A project can change an agent for itself or switch it off.', faq: 'tab-agents' },
  'agents.components': { label: 'Components', text: 'A component runs a step of a pipeline: one for each step. Add your own and choose it in the step.', faq: 'components' },
  'agents.helpers': { label: 'Helpers', text: 'A component can call a helper to save its own context. A helper can never do more than the step that calls it.', faq: 'helpers' },
  'agent.name': { label: 'Name', text: 'Pipelines and files use this name. It stays the same later; the title can change.', faq: 'agent-file' },
  'agent.component_description': { label: 'Description', text: 'One sentence for you: it is shown in the lists. It is not part of the prompt.', faq: 'components' },
  'agent.helper_description': { label: 'When to call it', text: 'The component reads this sentence to decide when to call the helper.', faq: 'helpers' },
  'agent.models': { label: 'Models', text: 'The program that runs the step decides which of the two models is used. A step can name another model for itself.', faq: 'models' },
  'agent.may_do': { label: 'What it may do', text: 'The farm enforces each of these settings, whatever the instructions say.', faq: 'what-it-may-do' },
  'agent.step_type': { label: 'Works as', text: 'What the step ends with, and so what can follow it. It is fixed once the component exists: use Copy to make one that works differently.', faq: 'what-it-may-do' },
  'agent.files': { label: 'Files', text: 'Without the right to change files the project folder is read-only, and the setup script and its secrets are left out.', faq: 'what-it-may-do' },
  'agent.receives': { label: 'Receives', text: "What the farm writes into the prompt. The task, the step's own instructions and its skills are always there.", faq: 'what-it-may-do' },
  'agent.asks': { label: 'Can ask', text: 'Whether a step with this component may stop once and ask you before it works. Only a plan or an agent can. A step can say otherwise in its own settings.', faq: 'needs-you' },
  'agent.runs': { label: 'When it runs', text: 'The order of the steps in a pipeline decides this. Choose the component in a step to use it.', faq: 'pipelines' },
  'agent.instructions': { label: 'Instructions', text: 'For a component this text goes into the prompt of its steps, for a helper it is the whole of its instructions.', faq: 'prompt-order' },
  'agent.file': { label: 'File', text: 'The form and this file are the same agent: a change in one shows in the other. The format is that of a Claude Code subagent; the settings of the farm stand under farm.', faq: 'agent-file' },
  'agent.component_file': { label: 'File', text: 'The form and this file are the same agent: a change in one shows in the other. A component is not a file for the program: its text goes into the prompt, its model and effort into the command.', faq: 'agent-file' },
  'agent.claude': { label: 'What Claude Code receives', text: 'The server writes this and the worker passes it on with --agents. That way it wins over a file of the same name in the repository.', faq: 'claude-codex-files' },
  'agent.codex': { label: 'As a Codex file', text: 'The same helper in the format of Codex, for you to look at or copy.', faq: 'claude-codex-files' },
  'agent.farm_adds': { label: 'What the farm adds', text: 'Texts every component of this kind gets around its own. Each one is edited in one place, for the whole farm. Skills, helpers, scripts and browsers in a step add a few more.', faq: 'shared-texts' },
  'prompt.preview': { label: 'Prompt', text: 'Exactly the text the step gets, in this order. Grey lines in round brackets are filled in when the task runs.', faq: 'prompt-order' },
  'texts.page': { label: 'Shared texts', text: 'The farm adds these texts to the prompts of every project. A change counts for steps that start from now on.', faq: 'shared-texts' },
  'texts.must': { label: 'What must stay', text: 'The farm looks for these words in the text or in what the agent writes. Without them it could not read the result, so the text cannot be saved.', faq: 'shared-texts' },
  'files.page': { label: 'Files', text: 'Everything on the Pipelines and Agents pages as files you can keep in a repository. They hold names of secrets, never values.', faq: 'farm-files' },
  'files.load': { label: 'Load', text: 'The farm compares the files with what it has now and shows every difference. Nothing changes until you apply it.', faq: 'files-load' },
  'files.folder': { label: 'Folder', text: 'The folder of the repository that holds pipelines, agents and texts. Leave it empty when they are at the top.', faq: 'files-layout' },
} satisfies Record<string, HelpEntry>

/** Files whose visible hints may be longer than 60 characters (app/help.test.ts). */
export const agentsHintsStay: string[] = []
