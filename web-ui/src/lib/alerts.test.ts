import type { Alert } from '../api/types'
import { alertDetail, alertGroups } from './alerts'

const a = (over: Partial<Alert>): Alert => ({ id: 'x', read: false, code: 'x', severity: 'warning', title: 'T', detail: '', fix: '', worker_id: 1, since: '2026-12-24T10:00:00Z', ...over })
const workers = [{ id: 1, name: 'pve' }, { id: 2, name: 'office' }, { id: 10, name: 'rack-10' }, { id: 9, name: 'rack-9' }]

describe('alert groups', () => {
  it('one group for each worker and one for the farm; those with an error first, then by name', () => {
    const list = [a({ worker_id: 10 }), a({ worker_id: 9 }), a({ worker_id: null, code: 'text_outdated' }), a({ worker_id: 1, severity: 'error' }), a({ worker_id: 1 }), a({ worker_id: 77 })]
    expect(alertGroups(list, workers, 'all', '').map((g) => [g.name, g.alerts.length, g.hasError])).toEqual([
      ['pve', 2, true], ['rack-9', 1, false], ['rack-10', 1, false], ['Worker 77', 1, false], ['The farm', 1, false],
    ])
  })
  it('errors come first in a group', () => {
    expect(alertGroups([a({ title: 'w' }), a({ title: 'e', severity: 'error' })], workers, 'all', '')[0]!.alerts.map((x) => x.title)).toEqual(['e', 'w'])
  })
  it('filters by kind and finds every word in the name, the title or the detail', () => {
    const list = [a({ title: 'Low disk space', detail: 'pve, 6 GB left', severity: 'error' }), a({ worker_id: 2, title: 'Low disk space', detail: 'office' }), a({ worker_id: 2, title: 'Docker is old' })]
    expect(alertGroups(list, workers, 'error', '').map((g) => g.name)).toEqual(['pve'])
    expect(alertGroups(list, workers, 'all', 'DISK low').map((g) => g.name)).toEqual(['pve', 'office'])
    expect(alertGroups(list, workers, 'all', 'office disk').map((g) => g.alerts.length)).toEqual([1])
    expect(alertGroups(list, workers, 'warning', '6 GB')).toEqual([])
  })
  it('does not repeat the name of the worker', () => {
    expect(alertDetail(a({ detail: 'pve' }), 'pve')).toBe('')
    expect(alertDetail(a({ detail: 'pve, 6 GB left' }), 'pve')).toBe('6 GB left')
    expect(alertDetail(a({ detail: 'pve runs an older farm-node.' }), 'pve')).toBe('Runs an older farm-node.')
    expect(alertDetail(a({ detail: 'pve-2 is full' }), 'pve')).toBe('pve-2 is full')
    expect(alertDetail(a({ detail: 'The farm uses the built-in text.', worker_id: null }), 'The farm')).toBe('The farm uses the built-in text.')
  })
})
