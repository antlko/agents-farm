import type { PreviewResponse } from '../api/types'
import { eligibilityTone, sidePanel } from './sidepanel'

const base = { description: 'Fix it', hasRepo: true, hasPipeline: true, loading: false, failed: false }
const pv = (over: Partial<PreviewResponse>): PreviewResponse => ({ state: 'starts_now', text: 'First step runs on pve-vm.', blocked_steps: [], workers: [], warnings: [], ...over })

describe('New task side panel', () => {
  it('says why Create is disabled when no pipeline is chosen', () => {
    const p = sidePanel({ ...base, hasPipeline: false, preview: undefined })
    expect(p).toMatchObject({ key: 'pipeline', title: 'Choose a pipeline', needsInput: true })
    expect(p.text).toMatch(/cannot be created until a pipeline is chosen/)
  })
  it('asks for a description first', () => {
    expect(sidePanel({ ...base, description: '  ', preview: undefined })).toMatchObject({ key: 'describe', title: 'Describe the task', needsInput: true })
  })
  it('then for a repository', () => {
    expect(sidePanel({ ...base, hasRepo: false, preview: undefined })).toMatchObject({ key: 'repo', title: 'Pick a repository', needsInput: true })
  })
  it('shows a red block with the step name', () => {
    const p = sidePanel({ ...base, preview: pv({ state: 'blocked', blocked_steps: [{ step_id: 'review', field: '', text: 'No worker can run Review' }] }) })
    expect(p).toMatchObject({ key: 'blocked', tone: 'error', title: 'No worker can run Review', button: 'Add to queue anyway', needsInput: false })
  })
  it('starts right away when a worker is free', () => {
    expect(sidePanel({ ...base, preview: pv({}) })).toMatchObject({ key: 'starts_now', tone: 'success', title: 'Starts right away', text: 'First step runs on pve-vm.', button: 'Start task' })
  })
  it('goes to the queue otherwise', () => {
    expect(sidePanel({ ...base, preview: pv({ state: 'will_queue', text: 'Starts when macbook has a free slot.' }) })).toMatchObject({ key: 'will_queue', tone: 'warning', button: 'Add to queue' })
  })
  it('does not block the user while checking or if the check fails', () => {
    expect(sidePanel({ ...base, preview: undefined, loading: true })).toMatchObject({ key: 'checking', needsInput: false })
    expect(sidePanel({ ...base, preview: undefined, loading: false })).toMatchObject({ key: 'checking' })
    expect(sidePanel({ ...base, preview: undefined, failed: true })).toMatchObject({ key: 'unknown', title: 'Could not check the workers' })
    expect(sidePanel({ ...base, preview: undefined, failed: true }).needsInput).toBe(false)
    // a real failure keeps its words
    expect(sidePanel({ ...base, preview: undefined, failed: true, failure: 'The server is not answering.' }).text).toBe('The server is not answering. You can still start the task. It runs when a worker can take it.')
  })
  it('problems of the pipeline come first and stop the start', () => {
    expect(sidePanel({ ...base, description: '', preview: undefined, failed: true, problems: 1 })).toMatchObject({ key: 'problems', tone: 'error', title: 'Fix 1 problem to start', needsInput: true })
    expect(sidePanel({ ...base, preview: undefined, failed: true, problems: 2 }).title).toBe('Fix 2 problems to start')
  })
  it('colours worker fitness', () => {
    expect(eligibilityTone('ok')).toBe('success')
    expect(eligibilityTone('busy')).toBe('warning')
    expect(eligibilityTone('needs_attention')).toBe('error')
    expect(eligibilityTone('offline')).toBe('neutral')
  })
})
