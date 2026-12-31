import type { PipelineStep, Spec } from '../api/types'

/** What the Retry window hands to the New task page when the work is not kept (router state of /tasks/new?from=<id>). */
export interface FromRetry {
  /** the message typed in the window, '' = none */
  message: string
  /** the task's own copy with the steps changed in the window; null = not changed */
  pipeline: Spec | null
}

/**
 * The Browser box of a step: on = the field is absent; off = browser: false and no "browser" among the things it needs.
 * `original` is the step as the task has it: ticking the box again brings back what it needed.
 */
export function browserPatch(on: boolean, step: PipelineStep, original?: PipelineStep): Partial<PipelineStep> {
  return on ? { browser: undefined, ...(original?.needs.includes('browser') ? { needs: original.needs } : {}) } : { browser: false, needs: step.needs.filter((n) => n !== 'browser') }
}

/** The longest message a retry takes, in characters. */
export const RETRY_TEXT_MAX = 20000
