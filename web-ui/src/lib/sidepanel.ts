import type { EligibilityCode, PreviewResponse } from '../api/types'
import type { Tone } from './status'

export interface SidePanel {
  key: 'pipeline' | 'problems' | 'describe' | 'repo' | 'blocked' | 'starts_now' | 'will_queue' | 'checking' | 'unknown'
  tone: Tone
  title: string
  text: string
  button: string
  /** the button cannot be used yet */
  needsInput: boolean
}

/** The New task side panel: the first matching condition wins (ui-mockup section 5). */
export function sidePanel(input: { description: string; hasRepo: boolean; hasPipeline: boolean; preview: PreviewResponse | undefined; loading: boolean; failed: boolean; failure?: string; problems?: number }): SidePanel {
  if (!input.hasPipeline)
    return {
      key: 'pipeline',
      tone: 'neutral',
      title: 'Choose a pipeline',
      text: 'The task cannot be created until a pipeline is chosen, because the pipeline decides which steps it goes through.',
      button: 'Start task',
      needsInput: true,
    }
  if (input.problems)
    return {
      key: 'problems',
      tone: 'error',
      title: `Fix ${input.problems === 1 ? '1 problem' : `${input.problems} problems`} to start`,
      text: 'They are marked in the pipeline.',
      button: 'Start task',
      needsInput: true,
    }
  if (!input.description.trim())
    return { key: 'describe', tone: 'neutral', title: 'Describe the task', text: 'One sentence is enough to start.', button: 'Start task', needsInput: true }
  if (!input.hasRepo)
    return { key: 'repo', tone: 'neutral', title: 'Pick a repository', text: 'The agent needs one to work in.', button: 'Start task', needsInput: true }
  const p = input.preview
  if (!p) {
    return {
      key: input.failed ? 'unknown' : 'checking',
      tone: 'neutral',
      title: input.failed ? 'Could not check the workers' : 'Checking workers...',
      text: input.failed ? `${input.failure ? `${input.failure} ` : ''}You can still start the task. It runs when a worker can take it.` : 'This takes a moment.',
      button: 'Start task',
      needsInput: false,
    }
  }
  if (p.state === 'blocked') {
    const first = p.blocked_steps[0]
    return {
      key: 'blocked',
      tone: 'error',
      title: first?.text ?? 'No worker can run this task',
      text: 'Change that step or the worker. Otherwise the task will wait there.',
      button: 'Add to queue anyway',
      needsInput: false,
    }
  }
  if (p.state === 'starts_now')
    return { key: 'starts_now', tone: 'success', title: 'Starts right away', text: p.text, button: 'Start task', needsInput: false }
  return { key: 'will_queue', tone: 'warning', title: 'Goes to the queue', text: p.text, button: 'Add to queue', needsInput: false }
}

export function eligibilityTone(code: EligibilityCode): Tone {
  switch (code) {
    case 'ok':
      return 'success'
    case 'busy':
    case 'machine_busy':
    case 'model_loading':
    case 'model_unavailable':
    case 'missing_service':
    case 'reserved':
    case 'project_limit':
    case 'profile_busy':
    case 'limit_reached':
    case 'unreachable':
    case 'model_missing':
    case 'sign_in_required':
      return 'warning'
    case 'needs_attention':
      return 'error'
    default:
      return 'neutral'
  }
}
