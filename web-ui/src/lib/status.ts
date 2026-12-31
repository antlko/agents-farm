// Mapping of server states to words, tones and actions. The word is always shown, never colour alone.
import type {
  ProfileInfo,
  Provider,
  SegmentState,
  StepDetail,
  TaskAction,
  TaskDetail,
  TaskRow,
  TaskStatus,
  Worker,
  WorkerStatus,
} from '../api/types'
import { inFuture } from './format'

export type Tone = 'primary' | 'warning' | 'error' | 'success' | 'neutral'

export function taskStatus(row: Pick<TaskRow, 'status' | 'human_reason'>): { label: string; tone: Tone } {
  switch (row.status) {
    case 'needs_human':
      return { label: 'Needs you', tone: 'warning' }
    case 'failed':
      return { label: 'Failed', tone: 'error' }
    case 'running':
      return { label: 'Running', tone: 'primary' }
    case 'queued':
      return { label: 'Queued', tone: 'neutral' }
    case 'completed':
      return { label: 'Done', tone: 'success' }
    case 'canceled':
      return { label: 'Canceled', tone: 'neutral' }
  }
}

export function segmentTone(s: SegmentState): Tone | 'pending' {
  switch (s) {
    case 'passed':
      return 'success'
    case 'running':
      return 'primary'
    case 'waiting':
      return 'warning'
    case 'failed':
      return 'error'
    case 'pending':
    case 'skipped':
      return 'pending'
  }
}

export interface RowAction {
  label: string
  /** route inside the SPA, or an external URL when `external` is set */
  to: string
  external?: boolean
}

/** The one button at the end of a task row. */
export function rowAction(row: TaskRow): RowAction {
  const to = `/tasks/${row.id}`
  switch (row.status) {
    case 'needs_human':
      if (row.human_reason === 'question') return { label: 'Answer', to }
      if (row.human_reason === 'worker_lost') return { label: 'Decide', to }
      return { label: 'Review result', to }
    case 'failed':
      return { label: 'Open log', to: `${to}?tab=log` }
    case 'running':
      return { label: 'Watch', to: `${to}?tab=log` }
    case 'queued':
      return { label: 'Open', to }
    case 'completed':
      return row.pr_url ? { label: 'Open PR', to: row.pr_url, external: true } : { label: 'Open', to }
    case 'canceled':
      return { label: 'Open', to }
  }
}

export const STATUS_FILTERS: { key: 'all' | 'needs_human' | 'failed' | 'running' | 'queued' | 'completed' | 'canceled'; label: string }[] = [
  { key: 'all', label: 'All' },
  { key: 'needs_human', label: 'Needs you' },
  { key: 'failed', label: 'Failed' },
  { key: 'running', label: 'Running' },
  { key: 'queued', label: 'Queued' },
  { key: 'completed', label: 'Done' },
  { key: 'canceled', label: 'Canceled' },
]

export function workerStatus(status: WorkerStatus): { label: string; tone: Tone } {
  switch (status) {
    case 'working':
      return { label: 'Working', tone: 'primary' }
    case 'idle':
      return { label: 'Idle', tone: 'success' }
    case 'paused':
      return { label: 'Paused', tone: 'neutral' }
    case 'needs_attention':
      return { label: 'Needs attention', tone: 'error' }
    case 'offline':
      return { label: 'Offline', tone: 'neutral' }
  }
}

export interface ProfileCell {
  text: string
  tone: Tone
  /** command to fix it, if any */
  fix?: string
}

/** The Claude / Codex columns: real sign-in state, never a made-up limit percentage. */
export function profileCell(worker: Pick<Worker, 'profiles'>, harness: 'claude' | 'codex', now: Date = new Date()): ProfileCell {
  const p: ProfileInfo | undefined = worker.profiles.find((x) => x.harness === harness && !x.local)
  if (!p) return { text: 'Not used', tone: 'neutral' }
  switch (p.status) {
    case 'ready':
      return { text: 'Ready', tone: 'success' }
    case 'sign_in_required':
      return { text: 'Sign-in required', tone: 'warning', fix: `farm-node login ${harness}` }
    case 'unreachable':
      return { text: 'Not answering', tone: 'warning', fix: 'farm-node doctor' }
    case 'model_missing':
      return { text: 'Model not loaded', tone: 'warning', fix: 'farm-node doctor' }
    case 'limit_reached': {
      const when = inFuture(p.available_at, now)
      return { text: when && when !== 'now' ? `Limit reached, resets ${when}` : 'Limit reached', tone: 'warning' }
    }
  }
}

/** The program a profile runs for the pickers: a local profile has its own model, so it is never a Claude or Codex one. */
export function programOf(p: Pick<ProfileInfo, 'harness' | 'local'>): string {
  return p.local ? 'local' : p.harness
}

/** What a local profile shows: it has no limits. The model machine holds one model at a time, so a model that does not answer is Offline, not a problem. */
export function localCell(p: Pick<ProfileInfo, 'status'>): { text: string; tone: Tone } {
  switch (p.status) {
    case 'unreachable':
    case 'model_missing':
      return { text: 'Offline', tone: 'neutral' }
    case 'sign_in_required':
      return { text: 'Key needed', tone: 'warning' }
    default:
      return { text: 'Online', tone: 'success' }
  }
}

export function harnessLabel(name: string): string {
  switch (name) {
    case 'claude':
      return 'Claude Code'
    case 'codex':
      return 'Codex'
    case 'script':
      return 'Script'
    case 'opencode':
      return 'OpenCode'
    case 'local':
      return 'Local model'
    default:
      return name
  }
}

/** The names of profiles for a list to choose from: the program, with the profile in brackets when two run the same one. */
export function profileLabels(profiles: string[], harnessOf: (profile: string) => string): string[] {
  const labels = profiles.map((p) => harnessLabel(harnessOf(p) || p))
  return labels.map((l, i) => (labels.filter((x) => x === l).length > 1 ? `${l} (${profiles[i]})` : l))
}

const actionLabels: Record<TaskAction, string> = {
  approve: 'Approve',
  send_back: 'Send back',
  answer: 'Answer',
  retry: 'Retry',
  wait_for_worker: 'Keep waiting',
  retry_elsewhere: 'Retry on another worker',
  cancel: 'Cancel task',
}

/** The farm opens a pull or merge request on GitHub and GitLab; other servers get the pushed branch only. */
export function pushOnly(provider: Provider): boolean {
  return provider === 'git' || provider === 'local'
}

const waitingApproval = (s: Pick<StepDetail, 'type' | 'status'>) => s.type === 'approval' && !['passed', 'skipped', 'pending'].includes(s.status)

/** The key of the approval the task waits at ('' = none): it goes with the click, so a second click cannot pass the next approval. */
export function approvalKey(task: Pick<TaskDetail, 'steps'>): string {
  return task.steps.find(waitingApproval)?.key ?? ''
}

/** The step that starts after the approval the task waits for; null = none, the task completes. A pull request without changes is skipped. */
export function nextStep(task: Pick<TaskDetail, 'steps' | 'patch_sha256'>): StepDetail | null {
  const at = task.steps.findIndex(waitingApproval)
  return task.steps.find((s, i) => i > at && s.status !== 'skipped' && !(s.type === 'pull_request' && !task.patch_sha256)) ?? null
}

/** The primary button is named by its effect: a pull request, only a branch push, or going on with the next step. */
export function actionLabel(action: TaskAction, task: Pick<TaskDetail, 'repository' | 'steps' | 'patch_sha256'>): string {
  if (action !== 'approve') return actionLabels[action]
  if (nextStep(task)?.type !== 'pull_request') return 'Approve'
  return pushOnly(task.repository.provider) ? 'Push branch' : 'Create PR'
}

/** Order buttons: approve first (primary), cancel last. */
const ACTION_ORDER: TaskAction[] = [
  'approve',
  'answer',
  'retry',
  'wait_for_worker',
  'retry_elsewhere',
  'send_back',
  'cancel',
]
export function orderedActions(actions: TaskAction[]): TaskAction[] {
  return ACTION_ORDER.filter((a) => actions.includes(a))
}

/** What to do next after a failure; the server message says what happened. */
export function failureHint(code: string | null): string {
  switch (code) {
    case 'no_changes':
      return 'Retry the step, or send the task back with clearer instructions.'
    case 'blocked':
      return 'The agent needs answers it could not ask for. Send the task back with your answers in the note, or retry it.'
    case 'no_plan':
      return 'Retry the plan step.'
    case 'component_missing':
      return 'Add it on the Agents page, then retry.'
    case 'skill_missing':
      return 'Add the skill again in the project settings, or remove it from the pipeline, then retry.'
    case 'round_limit':
      return 'You can send it back with your own notes, or retry it with a message.'
    case 'time_limit':
      return 'Retry it and choose a higher time limit, or split the work into smaller tasks.'
    case 'setup_failed':
      return 'Check the setup command in the project settings, then retry.'
    case 'service_failed':
      return 'A service did not start. Check its Compose text in the settings, then retry.'
    case 'out_of_memory':
      return 'Lower the slots of the worker, so that each step gets more memory, or use a worker with more, then retry.'
    case 'usage_limit':
    case 'sign_in_required':
      return 'Sign in again on the worker (farm-node login), then retry.'
    case 'clone_failed':
      return 'Check the repository address and access token in the project settings.'
    case 'push_failed':
      return 'Fix the cause named above, then retry: only this step runs again. If you replaced the token, save the new one on the Connections page or in the project settings.'
    case 'container_gone':
    case 'stopped_on_worker':
      return 'Run farm-node doctor on the worker, then retry.'
    default:
      return 'Open the log to see what happened, then retry.'
  }
}

export function isActiveStatus(s: TaskStatus): boolean {
  return s === 'queued' || s === 'running' || s === 'needs_human'
}
