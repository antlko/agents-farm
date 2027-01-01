// Formatting helpers: relative times, durations, sizes. Pure, no Date.now() inside unless `now` is omitted.

const MIN = 60
const HOUR = 3600
const DAY = 86400

export function secondsSince(iso: string, now: Date = new Date()): number {
  return Math.max(0, Math.round((now.getTime() - new Date(iso).getTime()) / 1000))
}

/** Compact age for tables: "now", "2 min", "1 h", "2 d". */
export function relativeTime(iso: string | null | undefined, now: Date = new Date()): string {
  if (!iso) return ''
  const s = secondsSince(iso, now)
  if (s < 45) return 'now'
  if (s < HOUR) return `${Math.max(1, Math.round(s / MIN))} min`
  if (s < DAY) return `${Math.round(s / HOUR)} h`
  return `${Math.round(s / DAY)} d`
}

/** Sentence form: "40 min ago", "just now". */
export function ago(iso: string | null | undefined, now: Date = new Date()): string {
  const r = relativeTime(iso, now)
  if (!r) return ''
  return r === 'now' ? 'just now' : `${r} ago`
}

/** Time left until a future moment: "in 2 h", "in 12 min", "now" when past. */
export function inFuture(iso: string | null | undefined, now: Date = new Date()): string {
  if (!iso) return ''
  const s = Math.round((new Date(iso).getTime() - now.getTime()) / 1000)
  if (s <= 30) return 'now'
  if (s < HOUR) return `in ${Math.max(1, Math.round(s / MIN))} min`
  if (s < DAY) return `in ${Math.round(s / HOUR)} h`
  return `in ${Math.round(s / DAY)} d`
}

/** Duration for people: "45 s", "5 min", "1 h 12 min". */
export function duration(totalSeconds: number | null | undefined): string {
  if (totalSeconds == null) return ''
  const s = Math.max(0, Math.round(totalSeconds))
  if (s < MIN) return `${s} s`
  const total = Math.round(s / MIN) // rounded before the hours are split off, so there is never "60 min"
  if (total < 60) return `${total} min`
  const h = Math.floor(total / 60)
  const m = total % 60
  return m === 0 ? `${h} h` : `${h} h ${m} min`
}

/** Time limit in hours: "2 hours". */
export function hours(seconds: number): string {
  const h = seconds / HOUR
  if (Number.isInteger(h)) return h === 1 ? '1 hour' : `${h} hours`
  return duration(seconds)
}

export function megabytes(mb: number | null | undefined): string {
  if (mb == null) return 'unknown'
  if (mb >= 1024) return `${(mb / 1024).toFixed(mb >= 10240 ? 0 : 1)} GB`
  return `${Math.round(mb)} MB`
}

/** Memory with one decimal, for the Memory row of a worker: 1.4 GB, 900 MB. */
function memoryGB(mb: number): string {
  return mb >= 1024 ? `${(mb / 1024).toFixed(1)} GB` : `${Math.round(mb)} MB`
}

/**
 * The Memory row of a worker. Free memory counts the file cache as free, a hypervisor counts it as used, so the row says
 * used (total minus free), the cache when it is known, and the total: "1.4 GB used, 5.6 GB file cache, of 11.4 GB".
 */
export function memoryLine(total: number, free: number | null | undefined, cache: number | null | undefined): string {
  if (free == null) return `unknown of ${memoryGB(total)}`
  const used = `${memoryGB(Math.max(0, total - free))} used`
  return cache == null ? `${used} of ${memoryGB(total)}` : `${used}, ${memoryGB(cache)} file cache, of ${memoryGB(total)}`
}

export function bytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

/** A size on disk: 950 MB, 1.4 GB. */
export function diskSize(n: number): string {
  const mb = n / (1024 * 1024)
  if (mb >= 1024) return `${(mb / 1024).toFixed(1)} GB`
  if (mb >= 1) return `${Math.round(mb)} MB`
  return n > 0 ? '< 1 MB' : '0 MB'
}

export function clockTime(d: Date): string {
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
}

/** The full date and time, with the year and the seconds, for a tooltip. */
export function fullDateTime(iso: string): string {
  return new Date(iso).toLocaleString([], { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
}

export function dateTime(iso: string): string {
  return new Date(iso).toLocaleString([], {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

export function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return '?'
  const first = parts[0] ?? ''
  const second = parts[1] ?? ''
  if (parts.length === 1) return first.slice(0, 2).toUpperCase()
  return (first.charAt(0) + second.charAt(0)).toUpperCase()
}

export function plural(n: number, one: string, many: string = one + 's'): string {
  return `${n} ${n === 1 ? one : many}`
}

/** Inline markdown made plain: for one-line places that show a remark written in markdown. */
export function plainMarkdown(s: string): string {
  // text inside backticks is kept as written: it is set aside while the rest is cleaned
  const code: string[] = []
  const keep = (c: string) => `\u0000${code.push(c) - 1}\u0000`
  // no pattern may run past the next opening mark, or a long remark takes quadratic time
  const out = s
    .replace(/```[^\n`]*\n([\s\S]*?)```/g, (_m, c: string) => keep(c.replace(/\s+/g, ' ').trim()))
    .replace(/`([^`]*)`/g, (_m, c: string) => keep(c))
    .replace(/!?\[([^[\]]*)\]\((?:[^()]|\([^()]*\))*\)/g, '$1')
    .replace(/(^|[\s(["'])\*\*(?=\S)((?:(?!\*\*(?!\*)).)+)(?<=\S)\*\*(?=$|[\s.,;:!?)\]"'])/g, '$1$2')
    .replace(/(^|[\s(["'])\*(?=[^\s*])([^*\n]*[^\s*])\*(?=$|[\s.,;:!?)\]"'])/g, '$1$2')
    .replace(/(^|[^\w])_(?=[^\s_])([^_\n]*[^\s_])_(?![\w])/g, '$1$2')
    .replace(/^\s{0,3}(#{1,6}|>|[-*+])\s+/gm, '')
    .replace(/\s+/g, ' ')
    .trim()
  return out.replace(/\u0000(\d+)\u0000/g, (_m, i: string) => code[Number(i)] ?? '')
}

/** "a", "a and b", "a, b and c" */
export const listed = (names: string[]): string => (names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]!}`)
