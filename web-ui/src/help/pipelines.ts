// Help tips of the pipeline pages and of the steps in New task. A text has at most 3 sentences; `faq` is an anchor of
// src/faq (app/faq.test.ts checks that it exists).
import type { HelpEntry } from '.'

export const pipelinesHelp = {
  'pipelines.list': { label: 'Pipelines', text: 'A pipeline is the list of steps a task goes through. You choose one for each new task.', faq: 'pipelines' },
  'pipeline.copies': { label: 'Changing a pipeline', text: 'Tasks that already started keep their own copy. A change counts for tasks you start from now on.', faq: 'pipelines' },
  'pipeline.description': { label: 'What it does', text: 'One line. It is shown in the list of pipelines and in the index of the farm files.', faq: 'pipeline-yaml' },
  'pipeline.lost': { label: 'If a worker disappears', text: 'What happens when a worker stops answering in the middle of a step. The farm can ask you, wait until it is back, or start the step over on another worker.', faq: 'worker-disappears' },
  'pipeline.yaml': { label: 'YAML', text: 'The form and this text are the same pipeline: a change in one shows in the other. The lines of the chosen step are marked.', faq: 'pipeline-yaml' },
  'step.list': { label: 'Steps', text: 'Drag a step by its handle to move it. With the keyboard, Up and Down choose a step, Enter opens its settings, Alt with an arrow moves it and Delete removes it.', faq: 'pipelines' },
  'step.component': { label: 'Component', text: 'The agent that runs this step: its instructions, its model and what it may do. Components are edited on the Agents page.', faq: 'components' },
  'step.profile': { label: 'Runs with', text: 'The program that runs the agent. A worker takes the step only if it has this program and is signed in to it.', faq: 'sign-in' },
  'step.worker': { label: 'Worker', text: 'The worker that runs this step. Without one, the step runs on the worker chosen for the task. A step with a worker waits for that worker.', faq: 'step-worker' },
  'step.machine': { label: 'Model runs on', text: 'Choose a model machine to run the step on a model it serves, with the program you pick. Nothing has to be set up on the worker. The machine is held for the task while its pipeline runs, so other tasks wait for it.', faq: 'model-machine' },
  'step.machine_model': { label: 'Model', text: "Every model the machine has: loaded or installed. The farm loads it on the machine before the step starts.", faq: 'model-machine' },
  'step.machine_effort': { label: 'Effort', text: "How hard the model thinks. Only the levels this model lists on the machine are offered. \"Server's choice\" sends none.", faq: 'model-machine' },
  'step.local_effort': { label: 'Effort', text: "How hard the local model thinks; a model without levels may ignore it. \"Server's choice\" sends none. With a level the step needs an up-to-date farm-node on the worker.", faq: 'local-model' },
  'step.machine_effort_strata': { label: 'Effort', text: "How hard the model thinks. Strata takes these three levels but does not say which models use them, so a model may ignore the choice. \"Server's choice\" sends none.", faq: 'model-machine' },
  'step.asks': { label: 'Questions', text: 'Whether this step may stop once with a question before it works. Then the task says Needs you until you answer. Other causes of Needs you: an Approve step, and a lost worker when the project says Ask me.', faq: 'needs-you' },
  'step.model': { label: 'Model', text: 'Every component has its own model and effort. What you choose here counts for this step only.', faq: 'models' },
  'step.script': { label: 'Script', text: 'Runs first, with bash. Use it to build, start or deploy. If a line fails, the step stops there.', faq: 'step-types' },
  'step.test': { label: 'What to test', text: 'After the script an agent uses the result and compares it with this text. Leave it empty when the script alone is the check.', faq: 'step-types' },
  'step.browser': { label: 'Browser', text: 'The agent can open pages and take screenshots when its worker has a browser. Untick it for a step that never needs one. To add a browser to a worker, run farm-node setup --browser on that machine.', faq: 'browser' },
  'step.browser_only': { label: 'Only on a worker with a browser', text: 'Without this, any worker can take the step, and it uses the browser only when it has one. With it, the step waits for a worker that has a browser.', faq: 'browser' },
  'step.back': { label: 'If it finds problems', text: 'The task can go back to an earlier agent step with the remarks. The number counts the returns, so a check that may go back 3 times runs at most 4 times.', faq: 'loops' },
  'step.prompt': { label: 'Extra instructions', text: "Added to this step's prompt after the task. The rules of the project are added by themselves.", faq: 'prompt-order' },
  'step.skills': { label: 'Skills', text: 'The agent is told to read each of these before it starts. Skills are written in the project.', faq: 'skills' },
  'step.helpers': { label: 'Helpers', text: 'Agents the component can call to save its own context. A helper knows only what its caller writes to it.', faq: 'helpers' },
  'step.slots': { label: 'Slots', text: 'A slot is a share of a worker. The step waits until one worker has that many free. "Whole worker" waits until the machine is free and runs alone.', faq: 'slots' },
  'step.secrets': { label: 'Secrets', text: 'Only this step gets these values. The value is entered in Project, Settings, Secrets. Here you choose the name.', faq: 'secrets' },
  'step.approval': { label: 'Approval', text: 'The task waits here for you. You see the changes and the results of the checks, then approve or send the work back.', faq: 'approval' },
  'step.pull_request': { label: 'Pull request', text: 'Pushes the changes to a new branch and opens one pull request; on other git servers it only pushes the branch. Nothing is pushed to the base branch.', faq: 'pull-request' },
} satisfies Record<string, HelpEntry>

/** Files whose visible hints may be longer than 60 characters (app/help.test.ts). */
export const pipelinesHintsStay: string[] = []
