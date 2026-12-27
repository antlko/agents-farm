import type { Agent, NodeLostPolicy, ProposalKind, StepDetail, StepRun, StepStatus } from '../api/types'

export const POLICY_LABEL: Record<NodeLostPolicy, string> = {
  ask: 'Ask me',
  wait: 'Wait for it',
  retry: 'Start over on another worker',
}

export function stepStatusLabel(s: StepStatus): string {
  switch (s) {
    case 'pending':
      return 'Not started'
    case 'queued':
      return 'Queued'
    case 'running':
      return 'Running'
    case 'passed':
      return 'Passed'
    case 'rejected':
      return 'Sent back'
    case 'error':
      return 'Failed'
    case 'lost':
      return 'Worker lost'
    case 'skipped':
      return 'Skipped'
  }
}

export const TIME_LIMITS = [3600, 7200, 14400, 28800, 86400, 259200]

/** The name of a suggestion's kind (spec 8.3). */
export const PROPOSAL_KIND_LABEL: Record<ProposalKind, string> = {
  fact: 'Fact',
  rules: 'Rules',
  repo_rules: 'Repository rules',
  skill: 'Skill',
  agent: 'Agent',
  setup_script: 'Setup script',
}

/** The mark on an agent's row (spec 8.5). */
export function agentMark(a: Pick<Agent, 'source' | 'replaces'>): string {
  if (a.source === 'project') return a.replaces === '' ? 'Added for this project' : 'Changed for this project'
  if (a.source === 'farm') return a.replaces === '' ? 'Added by you' : 'Changed'
  return 'Built in'
}

/**
 * The result of one run, in the words of the Checks card: a rejected check "found problems" only when the tester
 * wrote a review, otherwise (a script that failed) it "failed"; a rejected review "asked for changes".
 */
export function runWord(step: Pick<StepDetail, 'type'>, run: Pick<StepRun, 'status' | 'review'>): string {
  if (run.status !== 'rejected') return run.status
  if (step.type === 'check') return run.review ? 'Found problems' : 'Failed'
  return step.type === 'reviewer' ? 'Asked for changes' : 'Sent back'
}
