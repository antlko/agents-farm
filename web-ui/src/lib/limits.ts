// Usage limits of an agent sign-in, as the farm saw them in its own runs. Pure helpers: no clock inside, nothing made up.
import type { LimitStatus, LimitWindow, ProfileInfo, ProfileLimits } from '../api/types'
import { inFuture } from './format'

export type BarTone = 'ok' | 'warn' | 'high'

/** grey below 60%, amber below 80%, red from 80% */
export function barTone(percent: number): BarTone {
  if (percent < 60) return 'ok'
  if (percent < 80) return 'warn'
  return 'high'
}

export function percentText(p: number): string {
  return `${p < 10 && !Number.isInteger(p) ? p.toFixed(1) : Math.round(p)}%`
}

export function windowName(w: Pick<LimitWindow, 'kind' | 'label'>): string {
  switch (w.kind) {
    case 'session':
      return 'Session'
    case 'weekly':
      return 'Week, all models'
    case 'weekly_model':
      return w.label ? `Week, ${w.label}` : 'Week, one model'
    default:
      return w.label || 'Other'
  }
}

/** the short name for the cell */
export function shortName(kind: LimitWindow['kind']): string {
  return kind === 'session' ? 'Session' : 'Week'
}

export interface CellBar {
  name: string
  percent: number
}

/**
 * Whether the window has reset since it was reported. The worker only reports when something changes, so an old
 * percent can stand here long after it stopped being true.
 */
export function hasReset(w: Pick<LimitWindow, 'resets_at'>, now: Date): boolean {
  return !!w.resets_at && new Date(w.resets_at).getTime() <= now.getTime()
}

/** The numbers the table cell shows: the session window and the weekly one, only those with a percent that still holds. */
export function cellBars(l: ProfileLimits | null | undefined, now: Date): CellBar[] {
  if (!l) return []
  const out: CellBar[] = []
  for (const kind of ['session', 'weekly'] as const) {
    const w = l.windows.find((x) => x.kind === kind && x.percent != null && !hasReset(x, now))
    if (w) out.push({ name: shortName(kind), percent: w.percent! })
  }
  return out
}

export interface CellNote {
  name: string
  text: string
}

/**
 * For a session or week window that came with no percent: when it resets, so the cell says more than "Ready". Claude
 * often sends the number only close to a limit.
 */
export function cellNotes(l: ProfileLimits | null | undefined, now: Date): CellNote[] {
  if (!l) return []
  const out: CellNote[] = []
  for (const kind of ['session', 'weekly'] as const) {
    const w = l.windows.find((x) => x.kind === kind)
    if (!w || w.percent != null || !w.resets_at || hasReset(w, now)) continue
    out.push({ name: shortName(kind), text: `resets ${inFuture(w.resets_at, now)}` })
  }
  return out
}

export function cellLabel(bars: CellBar[]): string {
  return bars.map((b) => `${b.name} ${percentText(b.percent)}`).join(', ')
}

export function statusText(s: LimitStatus): string {
  switch (s) {
    case 'warning':
      return 'Close to the limit'
    case 'rejected':
      return 'Limit reached'
    default:
      return ''
  }
}

/** "in 2 h, Sat 14:00": relative first, the exact moment after it */
export function resetText(iso: string | null, now: Date): string {
  if (!iso) return 'Reset time not reported'
  const rel = inFuture(iso, now)
  const d = new Date(iso)
  const abs = d.toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' })
  return rel === 'now' ? `Resets now (${abs})` : `Resets ${rel}, ${abs}`
}

/** Minor units in the currency the agent gave (USD when it gave none). */
export function money(cents: number, currency: string): string {
  try {
    return new Intl.NumberFormat(undefined, { style: 'currency', currency: currency || 'USD' }).format(cents / 100)
  } catch {
    return `${(cents / 100).toFixed(2)} ${currency}`
  }
}

export function usdText(n: number): string {
  return new Intl.NumberFormat(undefined, { style: 'currency', currency: 'USD' }).format(n)
}

/** Credits are worth a line when they are paying now or something was spent this month. */
export function creditsUsed(e: ProfileLimits['extra']): boolean {
  return !!e && (e.in_use || (e.used_cents ?? 0) > 0)
}

/** The credits line: spent of the monthly cap, or "no cap reported". */
export function creditsText(e: NonNullable<ProfileLimits['extra']>): string {
  const cur = e.currency
  if (e.used_cents == null && e.limit_cents == null) return 'On, amounts not reported'
  const used = e.used_cents == null ? 'Spent amount not reported' : `${money(e.used_cents, cur)} spent`
  return e.limit_cents == null ? `${used}, no cap reported` : `${used} of ${money(e.limit_cents, cur)} a month`
}

/** One plain sentence for a profile with no limit data. */
export function noLimitsText(p: Pick<ProfileInfo, 'harness' | 'auth'>): string {
  if (p.auth === 'api_key') return 'An API key is billed per use and has no plan limit. The farm estimate below is what its runs would cost.'
  if (p.harness === 'codex') return 'Codex does not tell the farm how much of its limit is used.'
  return 'Claude reports its limits while it works. Nothing was reported yet; it appears after the next run on this worker.'
}
