// The alerts of the farm in groups: one for each worker, and "The farm" for the rest.
import type { Alert, Worker } from '../api/types'

/** all, error and warning show the unread alerts; read shows the others */
export type AlertFilter = 'all' | 'error' | 'warning' | 'read'

export interface AlertGroup {
  /** null = the farm itself */
  workerId: number | null
  name: string
  alerts: Alert[]
  hasError: boolean
}

export const FARM_GROUP = 'The farm'

/** The worker's name stands above its alerts; the server also starts every detail with it. */
export function alertDetail(a: Alert, workerName: string): string {
  if (a.worker_id === null || !a.detail.startsWith(workerName)) return a.detail
  const rest = a.detail.slice(workerName.length)
  // "pve-2 is full" is not about "pve"
  if (rest !== '' && !/^[\s,]/.test(rest)) return a.detail
  const text = rest.replace(/^[\s,]+/, '')
  return text.charAt(0).toUpperCase() + text.slice(1)
}

/** Errors first, in a group and among the groups, then by name; "The farm" after the workers of the same kind. Every word of `find` must occur in name, title or detail. */
export function alertGroups(alerts: Alert[], workers: Pick<Worker, 'id' | 'name'>[], filter: AlertFilter, find: string): AlertGroup[] {
  const words = find.toLowerCase().split(/\s+/).filter(Boolean)
  const names = new Map(workers.map((w) => [w.id, w.name]))
  const groups = new Map<number | null, AlertGroup>()
  for (const a of alerts) {
    if (a.read !== (filter === 'read')) continue
    if (filter !== 'all' && filter !== 'read' && a.severity !== filter) continue
    const name = a.worker_id === null ? FARM_GROUP : (names.get(a.worker_id) ?? `Worker ${a.worker_id}`)
    const text = `${name} ${a.title} ${a.detail}`.toLowerCase()
    if (!words.every((w) => text.includes(w))) continue
    const g = groups.get(a.worker_id) ?? { workerId: a.worker_id, name, alerts: [], hasError: false }
    g.alerts.push(a)
    g.hasError ||= a.severity === 'error'
    groups.set(a.worker_id, g)
  }
  for (const g of groups.values()) g.alerts.sort((a, b) => Number(b.severity === 'error') - Number(a.severity === 'error'))
  return [...groups.values()].sort(
    (a, b) => Number(b.hasError) - Number(a.hasError) || Number(a.workerId === null) - Number(b.workerId === null) || a.name.localeCompare(b.name, undefined, { numeric: true }),
  )
}
