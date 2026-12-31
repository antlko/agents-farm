// Times of a step log. The server tells, for byte offsets of the stored log, when those bytes were written
// (GET .../log-times). The page reads the log in pieces of at most about 2 MB and counts the lines while the bytes pass,
// so a time belongs to a line number and not to a byte: the first line that BEGINS at or after the offset gets it (a line
// that began before the offset keeps the earlier time). Everything is linear in the bytes read; the lists of times are
// sparse (one entry per change of the second), so looking up a line is a binary search.
//
// A line break here is "\n", or a "\r" that is not followed by "\n" (a progress bar: stripAnsi turns it into a break).

/** Where the times begin: line numbers (ascending) and unix seconds, as long lists. They grow in place. */
export interface LineTimes {
  lines: number[]
  secs: number[]
}
export const emptyTimes = (): LineTimes => ({ lines: [], secs: [] })

/** How far the bytes have been counted: the lines passed, whether the next byte begins a line, and a "\r" not decided yet. */
export interface LineScan {
  line: number
  atStart: boolean
  cr: boolean
}
export const newScan = (): LineScan => ({ line: 0, atStart: true, cr: false })

function record(out: LineTimes, line: number, secs: number) {
  const last = out.lines.length - 1
  // a pair that comes again with the next piece must not be entered twice
  if (last >= 0 && (out.lines[last]! >= line || out.secs[last] === secs)) return
  out.lines.push(line)
  out.secs.push(secs)
}

/**
 * Counts the lines of `bytes` (which start at byte `start` of the log) and enters the times of `pairs` ([byte offset, unix
 * seconds], ascending; the first may lie before `start`) at the lines that begin at or after them. Pairs at or after
 * the end of the piece are left to the next piece: the server sends the one in force at its start again.
 */
export function scanBytes(scan: LineScan, bytes: Uint8Array, start: number, pairs: readonly (readonly [number, number])[], out: LineTimes): void {
  let p = 0
  let pending = -1
  let nextAt = pairs.length > 0 ? Math.max(pairs[0]![0], start) : Infinity
  for (let i = 0; i < bytes.length; i++) {
    const abs = start + i
    while (abs >= nextAt) {
      pending = pairs[p]![1]
      p++
      nextAt = p < pairs.length ? Math.max(pairs[p]![0], start) : Infinity
    }
    const b = bytes[i]!
    if (scan.cr && b !== 10) {
      scan.line++ // the "\r" was a break of its own
      scan.atStart = true
      scan.cr = false
    }
    if (scan.atStart && pending >= 0) {
      record(out, scan.line, pending)
      pending = -1
    }
    if (b === 10) {
      scan.line++
      scan.atStart = true
      scan.cr = false
    } else if (b === 13) {
      scan.cr = true
      scan.atStart = false
    } else scan.atStart = false
  }
}

/** The number of line breaks in a text, counted as `scanBytes` counts them. */
export function countBreaks(s: string, from = 0, to = s.length): number {
  let n = 0
  for (let i = from; i < to; i++) {
    const c = s.charCodeAt(i)
    if (c === 10 || (c === 13 && s.charCodeAt(i + 1) !== 10)) n++
  }
  return n
}

/** The time (unix seconds) in force at `line`: that of the last entry at or before it; null before the first. */
export function timeAt(t: LineTimes, line: number): number | null {
  let lo = 0
  let hi = t.lines.length - 1
  let at = -1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (t.lines[mid]! <= line) {
      at = mid
      lo = mid + 1
    } else hi = mid - 1
  }
  return at < 0 ? null : t.secs[at]!
}

const two = (n: number) => String(n).padStart(2, '0')
/** "14:03:07", local time, 24 hours. */
export function clock(secs: number): string {
  const d = new Date(secs * 1000)
  return `${two(d.getHours())}:${two(d.getMinutes())}:${two(d.getSeconds())}`
}
/** "2026-12-31", the local day. */
export function day(secs: number): string {
  const d = new Date(secs * 1000)
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
}
/** "2026-12-31 14:03:07": the full time, for a tooltip. */
export function fullTime(secs: number): string {
  return `${day(secs)} ${clock(secs)}`
}

const GAP = ' '.repeat(10)
/**
 * The text with the time before the lines where the second changes ("14:03:07  "), the other lines indented by the same
 * width, and the day on a line of its own where it changes (and before the first). A text without times is returned as it is.
 */
export function withTimes(text: string, t: LineTimes): string {
  if (t.lines.length === 0) return text
  const out: string[] = []
  let k = 0 // the next entry of `t`
  let line = 0
  let lastDay = ''
  let pos = 0
  const re = /\r\n|\n|\r/g
  for (;;) {
    const m = re.exec(text)
    if (m === null && pos >= text.length) break // nothing after the last break
    const end = m ? m.index + m[0].length : text.length
    while (k < t.lines.length && t.lines[k]! < line) k++
    if (k < t.lines.length && t.lines[k] === line) {
      const secs = t.secs[k]!
      const d = day(secs)
      if (d !== lastDay) {
        out.push(`${d}\n`)
        lastDay = d
      }
      out.push(clock(secs), '  ')
      k++
    } else out.push(GAP)
    out.push(text.slice(pos, end))
    pos = end
    line++
    if (m === null) break
  }
  return out.join('')
}
