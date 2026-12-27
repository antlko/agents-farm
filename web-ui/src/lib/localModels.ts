import type { ProfileInfo, Worker, WorkerInstruction } from '../api/types'
import { localCell } from './status'
import type { Tone } from './status'

/** More local models than this: a search box, and the list scrolls. */
export const LIST_SEARCH_FROM = 8

/** The local models of a worker (profiles that run on a model served on a URL). */
export const localProfiles = (w: Pick<Worker, 'profiles'>): ProfileInfo[] => w.profiles.filter((p) => p.local)

const open = (i: WorkerInstruction) => i.state === 'pending' || i.state === 'sent'

/** How long a failed request stays on the page. */
const FAILED_SHOWN_MS = 24 * 3600 * 1000

const HINT: Partial<Record<ProfileInfo['status'], string>> = {
  unreachable: 'The model machine does not answer.',
  model_missing: 'Not loaded on the model machine.',
}

/** A line of the list of local models: a profile the worker has, or a request that is not done yet. */
export interface LocalRow {
  /** the worker's profile name */
  name: string
  model: string
  /** the model machine, '' when not known */
  machine: string
  text: string
  tone: Tone
  /** a longer line under the row: why a request failed */
  detail: string
  /** a line of advice under the row, when the model is not usable */
  hint: string
  /** the profile exists on the worker and the farm may remove it */
  removable: boolean
  /** the open request of this row, so it can be cancelled */
  request: WorkerInstruction | null
}

/** The words for a request that has not ended. */
export function requestText(i: WorkerInstruction, offline: boolean): string {
  const add = i.kind === 'add_local'
  if (i.state === 'pending') return offline ? 'Waiting for the worker to come back' : add ? 'Waiting for the worker' : 'Waiting to remove'
  return add ? 'Adding...' : 'Removing...'
}

/** The rows of the Local models card and the Local column dialog: the worker's local profiles, then the requests that add one and are not done. */
export function localRows(w: Pick<Worker, 'profiles' | 'instructions' | 'can_install' | 'status'>, now: Date): LocalRow[] {
  const offline = w.status === 'offline'
  const newest = (name: string) => w.instructions.find((i) => i.profile === name)
  const rows: LocalRow[] = localProfiles(w).map((p) => {
    const i = newest(p.name)
    const c = localCell(p)
    const row: LocalRow = { name: p.name, model: p.model, machine: p.machine, text: c.text, tone: c.tone, detail: '', hint: p.status === 'sign_in_required' ? `The model machine asks for a key: run farm-node login ${p.name} on the worker.` : (HINT[p.status] ?? ''), removable: w.can_install && p.harness === 'opencode', request: null }
    if (i && i.kind === 'remove_local' && open(i)) Object.assign(row, { text: requestText(i, offline), tone: 'neutral' as Tone, request: i })
    else if (i && i.kind === 'remove_local' && i.state === 'failed' && i.finished_at && now.getTime() - new Date(i.finished_at).getTime() < FAILED_SHOWN_MS)
      row.detail = `Could not remove it: ${i.message || 'the worker gave no reason.'}`
    return row
  })
  const have = new Set(rows.map((r) => r.name))
  const seen = new Set<string>()
  for (const i of w.instructions) {
    if (i.kind !== 'add_local' || have.has(i.profile) || seen.has(i.profile)) continue
    seen.add(i.profile) // the newest request of a profile decides
    if (open(i)) rows.push({ name: i.profile, model: i.model, machine: i.machine, text: requestText(i, offline), tone: 'neutral', detail: '', hint: '', removable: false, request: i })
    else if (i.state === 'failed' && i.finished_at && now.getTime() - new Date(i.finished_at).getTime() < FAILED_SHOWN_MS)
      rows.push({ name: i.profile, model: i.model, machine: i.machine, text: 'Could not add', tone: 'error', detail: i.message || 'The worker gave no reason.', hint: '', removable: false, request: null })
  }
  return rows
}

/** The short status of the Local column: "Online", "1 of 2 online", "Offline", or "Key needed". */
export function localSummary(w: Pick<Worker, 'profiles' | 'instructions' | 'status' | 'can_install'>, now: Date): { text: string; tone: Tone } {
  const mine = localProfiles(w)
  const rows = localRows(w, now)
  if (mine.length === 0) {
    const r = rows[0]
    return r ? { text: r.text, tone: r.tone } : { text: 'None yet', tone: 'neutral' }
  }
  const online = mine.filter((p) => localCell(p).text === 'Online').length
  const key = mine.filter((p) => localCell(p).text === 'Key needed').length
  if (key === mine.length) return { text: 'Key needed', tone: 'warning' }
  if (key > 0) return { text: `${online} of ${mine.length} online, key needed`, tone: 'warning' }
  if (online === mine.length) return { text: 'Online', tone: 'success' }
  if (online === 0) return { text: 'Offline', tone: 'neutral' }
  return { text: `${online} of ${mine.length} online`, tone: 'success' }
}

/** Match a search against what a row shows. */
export const matches = (q: string, ...parts: string[]): boolean => {
  const t = q.trim().toLowerCase()
  return t === '' || parts.some((p) => p.toLowerCase().includes(t))
}
