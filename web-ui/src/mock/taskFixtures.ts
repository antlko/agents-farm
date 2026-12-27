// Fixtures for the round 1 task data (questions, reports, plan, screenshots, cost). The mock server
// uses them for its seeded tasks; component tests can import them to build a TaskDetail.
import type { Artifact, Question, Report, TaskDetail } from '../api/types'

/** The empty values of the round 1 task fields: what a task without any of them returns. */
export function detailExtras(): Pick<TaskDetail, 'questions' | 'report' | 'plan' | 'artifacts'> {
  return { questions: [], report: null, plan: null, artifacts: [] }
}

export const QUESTION_ONE: Question = {
  title: 'How long should rate-limit counters be kept?',
  details: 'I checked the config and the existing limiter. Nothing says how long counters live.',
  options: ['1 hour', '24 hours'],
  recommended: 0,
}

export const QUESTIONS_TWO: Question[] = [
  QUESTION_ONE,
  {
    title: 'Should locked-out users get an email?',
    details: '',
    options: [],
    recommended: null,
  },
]

export const REPORT_FILE: Report = {
  title: 'Rate limiting added to the login route',
  body: '## Summary\nLogin attempts are limited to 5 per minute per address.\n\n## Decisions\n- Counters live for 1 hour.\n\n## Checks run\n- `go test ./...`: passed\n\n## Not done\nNothing',
  details: 'The limiter is in `internal/auth/limit.go`. It reuses the existing in-memory store.',
  source: 'file',
  step_key: 'code',
  attempt: 1,
  at: '2026-12-22T14:32:00Z',
}

export const REPORT_FINAL_MESSAGE: Report = {
  title: 'Investigation of the slow refund query',
  body: 'The query scans the whole refunds table because there is no index on card_id.',
  details: '',
  source: 'final_message',
  step_key: 'code',
  attempt: 1,
  at: '2026-12-22T14:32:00Z',
}

export const PLAN: Report = {
  title: 'Plan: rate limiting',
  body: '## Summary\nAdd a limiter in the auth package.\n\n## Steps\n1. Add `limit.go`.\n2. Call it from the login handler.\n\n## Checks\n`go test ./internal/auth`\n\n## Assumptions\nCounters live for 1 hour.',
  details: '',
  source: 'file',
  step_key: 'plan',
  attempt: 1,
  at: '2026-12-22T14:10:00Z',
}

export const ARTIFACT_PNG: Artifact = {
  id: 7,
  name: 'login-page.png',
  content_type: 'image/png',
  size: 20480,
  step_key: 'code',
  attempt: 1,
}

/** A copy of the task with an open set of questions (needs_human / question). */
export function withQuestions(t: TaskDetail, questions: Question[] = QUESTIONS_TWO): TaskDetail {
  return { ...t, questions }
}

/** A copy of the task with an agent report and, optionally, screenshots. */
export function withReport(t: TaskDetail, report: Report = REPORT_FILE, artifacts: Artifact[] = []): TaskDetail {
  return { ...t, report, artifacts }
}

/** Where a screenshot is downloaded from (the same path as `artifactUrl` in api/hooks.ts). */
export const artifactPath = (taskId: number, artifactId: number) => `/api/tasks/${taskId}/artifacts/${artifactId}`
