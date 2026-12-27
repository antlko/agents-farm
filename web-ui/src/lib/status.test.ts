import type { Provider, TaskDetail, TaskRow, Worker } from '../api/types'
import { actionLabel, approvedText, orderedActions, profileCell, programOf, harnessLabel, rowAction, segmentTone, taskStatus, workerStatus } from './status'

const row = (over: Partial<TaskRow>): TaskRow => ({
  id: 7, title: 't', subtitle: '', project: { id: 1, name: 'p', color: '#000' }, status: 'running', human_reason: null, failure_code: null,
  stage_label: '', segments: [], additions: 0, deletions: 0, worker: null, pr_url: null, branch: null, updated_at: '', ...over,
})

describe('status words', () => {
  it('always names the status', () => {
    expect(taskStatus({ status: 'needs_human', human_reason: 'approval' }).label).toBe('Needs you')
    expect(taskStatus({ status: 'completed', human_reason: null }).label).toBe('Done')
    expect(taskStatus({ status: 'failed', human_reason: null }).tone).toBe('error')
    expect(workerStatus('needs_attention').label).toBe('Needs attention')
    expect(workerStatus('paused').label).toBe('Paused')
  })
  it('maps segments to tones', () => {
    expect(segmentTone('passed')).toBe('success')
    expect(segmentTone('waiting')).toBe('warning')
    expect(segmentTone('failed')).toBe('error')
    expect(segmentTone('running')).toBe('primary')
    expect(segmentTone('pending')).toBe('pending')
  })
})

describe('row action by state', () => {
  it('follows the spec', () => {
    expect(rowAction(row({ status: 'needs_human', human_reason: 'approval' })).label).toBe('Review result')
    expect(rowAction(row({ status: 'needs_human', human_reason: 'question' })).label).toBe('Answer')
    expect(rowAction(row({ status: 'needs_human', human_reason: 'worker_lost' })).label).toBe('Decide')
    expect(rowAction(row({ status: 'failed' })).label).toBe('Open log')
    expect(rowAction(row({ status: 'running' })).label).toBe('Watch')
    expect(rowAction(row({ status: 'queued' })).label).toBe('Open')
    expect(rowAction(row({ status: 'completed', pr_url: 'https://x/pull/1' }))).toMatchObject({ label: 'Open PR', external: true })
    expect(rowAction(row({ status: 'completed' })).label).toBe('Open')
  })
  it('never offers Edit for queued tasks (deferred)', () => {
    expect(rowAction(row({ status: 'queued' })).label).not.toBe('Edit')
  })
})

describe('task actions', () => {
  type T = Pick<TaskDetail, 'repository' | 'steps' | 'patch_sha256'>
  /** the task waits at the approval, and `after` are the types of the steps that follow it */
  const t = (provider: Provider, after = ['pull_request'], patch_sha256: string | null = 'x') =>
    ({ repository: { provider }, patch_sha256, steps: [{ type: 'agent', name: 'Code', status: 'passed' }, { type: 'approval', name: 'Approve', status: 'running' }, ...after.map((type) => ({ type, name: type === 'agent' ? 'Deploy' : type, status: 'pending' }))] }) as unknown as T
  it('names the primary button by its effect', () => {
    expect(actionLabel('approve', t('github'))).toBe('Create PR')
    expect(actionLabel('approve', t('gitlab'))).toBe('Create PR')
    expect(actionLabel('approve', t('git'))).toBe('Push branch')
    expect(actionLabel('approve', t('local'))).toBe('Push branch')
    expect(actionLabel('retry_elsewhere', t('github'))).toBe('Retry on another worker')
  })
  it('says Approve when no pull request comes next, and what starts then', () => {
    expect([actionLabel('approve', t('github')), approvedText(t('github'))]).toEqual(['Create PR', 'Creating PR'])
    expect([actionLabel('approve', t('git')), approvedText(t('git'))]).toEqual(['Push branch', 'Pushing branch'])
    expect([actionLabel('approve', t('github', ['agent', 'pull_request'])), approvedText(t('github', ['agent', 'pull_request']))]).toEqual(['Approve', 'Starting Deploy'])
    expect([actionLabel('approve', t('github', [])), approvedText(t('github', []))]).toEqual(['Approve', 'Finishing'])
    // without changes the pull request is skipped
    expect([actionLabel('approve', t('github', ['pull_request'], null)), approvedText(t('github', ['pull_request'], null))]).toEqual(['Approve', 'Finishing'])
    expect(approvedText(t('github', ['pull_request', 'agent'], null))).toBe('Starting Deploy')
  })
  it('orders approve first and cancel last, and only what the server sent', () => {
    expect(orderedActions(['cancel', 'send_back', 'approve'])).toEqual(['approve', 'send_back', 'cancel'])
    expect(orderedActions(['cancel'])).toEqual(['cancel'])
  })
})

describe('agent columns', () => {
  const w = (profiles: Worker['profiles']) => ({ profiles })
  const p = (over: Partial<Worker['profiles'][number]>): Worker['profiles'][number] => ({ name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '', auth: 'api_key', status: 'ready', available_at: null, limits: null, ...over })
  const now = new Date('2026-12-22T12:00:00Z')
  it('shows real sign-in state', () => {
    expect(profileCell(w([]), 'claude', now).text).toBe('Not used')
    expect(profileCell(w([p({})]), 'claude', now).text).toBe('Ready')
    expect(profileCell(w([p({ status: 'sign_in_required' })]), 'claude', now)).toMatchObject({ text: 'Sign-in required', fix: 'farm-node login claude' })
    expect(profileCell(w([p({ status: 'limit_reached', available_at: new Date(now.getTime() + 2 * 3600e3).toISOString() })]), 'claude', now).text).toBe('Limit reached, resets in 2 h')
  })
  it('keeps a local claude profile out of the Claude column', () => {
    expect(profileCell(w([p({ name: 'local', local: true })]), 'claude', now).text).toBe('Not used')
    expect(profileCell(w([p({ name: 'local', local: true }), p({})]), 'claude', now).text).toBe('Ready')
  })
  it('names the program of a profile for the pickers', () => {
    expect(programOf(p({ local: true }))).toBe('local')
    expect(programOf(p({ harness: 'codex' }))).toBe('codex')
    expect(harnessLabel('opencode')).toBe('OpenCode')
  })
})
