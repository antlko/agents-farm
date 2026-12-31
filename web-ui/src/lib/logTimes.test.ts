import { clock, countBreaks, day, emptyTimes, fullTime, newScan, scanBytes, timeAt, withTimes, type LineTimes } from './logTimes'
import { parseLog, MARK } from './log'

const enc = new TextEncoder()
/** the server's answer for `offset`: the pair in force at it, then every later one */
const answer = (all: [number, number][], offset: number) => [...all.filter(([o]) => o <= offset).slice(-1), ...all.filter(([o]) => o > offset)]

/** Reads `bytes` in pieces of `size` the way the page does: each piece asks for the times from its own start. */
function read(bytes: Uint8Array, all: [number, number][], size: number): LineTimes {
  const scan = newScan()
  const out = emptyTimes()
  for (let at = 0; at < bytes.length; at += size) scanBytes(scan, bytes.slice(at, at + size), at, answer(all, at), out)
  return out
}

describe('line times', () => {
  const text = 'one\ntwo\nthree\nfour\n'
  const bytes = enc.encode(text)

  it('gives a time to the first line that begins at or after its offset', () => {
    // offset 4 is the start of "two"; offset 10 is in the middle of "three" (starts at 8): "four" gets it
    const t = read(bytes, [[0, 100], [4, 101], [10, 105]], bytes.length)
    expect(t).toEqual({ lines: [0, 1, 3], secs: [100, 101, 105] })
    expect(timeAt(t, 0)).toBe(100)
    expect(timeAt(t, 2)).toBe(101) // "three" began before offset 10: it keeps the earlier time
    expect(timeAt(t, 3)).toBe(105)
    expect(timeAt(t, 99)).toBe(105)
  })

  it('has no time before the first entry, and none for a log without times', () => {
    expect(timeAt(read(bytes, [[8, 7]], 5), 0)).toBeNull()
    expect(read(bytes, [], 5)).toEqual(emptyTimes())
  })

  it('gives the same result whatever the size of the pieces, also when an offset lies in the middle of a line and of a piece', () => {
    const all: [number, number][] = [[0, 10], [2, 11], [9, 12], [15, 13]]
    const whole = read(bytes, all, bytes.length)
    for (const size of [1, 2, 3, 4, 5, 7, 8, 11, 19]) expect(read(bytes, all, size), `pieces of ${size}`).toEqual(whole)
  })

  it('counts bytes, so a multi-byte character cut between two pieces changes nothing', () => {
    const s = 'a€b\n€€€\nlast €\n'
    const b = enc.encode(s)
    const all: [number, number][] = [[0, 1], [6, 2], [16, 3]]
    const whole = read(b, all, b.length)
    expect(whole.lines).toEqual([0, 1, 2])
    for (const size of [1, 2, 3, 4, 5]) expect(read(b, all, size), `pieces of ${size}`).toEqual(whole)
  })

  it('counts a progress bar, "\\r" without "\\n", as a break, and "\\r\\n" as one, also when they are cut apart', () => {
    const s = 'start\nbar 10%\rbar 50%\rbar 100%\r\ndone\n'
    const b = enc.encode(s)
    expect(countBreaks(s)).toBe(5)
    // the third line (the 50% bar) starts at byte 20
    const all: [number, number][] = [[0, 1], [s.indexOf('bar 50%'), 2], [s.indexOf('done'), 3]]
    const whole = read(b, all, b.length)
    expect(whole).toEqual({ lines: [0, 2, 4], secs: [1, 2, 3] })
    for (const size of [1, 2, 3, 6, 7]) expect(read(b, all, size), `pieces of ${size}`).toEqual(whole)
  })

  it('keeps the entries sparse: a second that does not change adds nothing, and an offer again is not entered twice', () => {
    const t = read(bytes, [[0, 5], [4, 5], [8, 5]], 6)
    expect(t).toEqual({ lines: [0], secs: [5] })
  })

  it('stays linear: 50 MB in pieces of 2 MB are counted in well under a second or two', () => {
    const piece = new Uint8Array(2 * 1024 * 1024).fill(120)
    for (let i = 99; i < piece.length; i += 100) piece[i] = 10
    const scan = newScan()
    const out = emptyTimes()
    const started = performance.now()
    for (let k = 0; k < 25; k++) scanBytes(scan, piece, k * piece.length, [[k * piece.length, k]], out)
    expect(performance.now() - started).toBeLessThan(4000)
    expect(out.lines.length).toBe(25)
    expect(scan.line).toBe(25 * 20971)
  })
})

describe('times as text', () => {
  const at = (h: number, m: number, s: number, d = 31) => new Date(2026, 11, d, h, m, s).getTime() / 1000
  it('writes the clock of the local day with 24 hours, and the full time for a tooltip', () => {
    expect(clock(at(14, 3, 7))).toBe('14:03:07')
    expect(clock(at(0, 0, 0))).toBe('00:00:00')
    expect(day(at(14, 3, 7))).toBe('2026-12-31')
    expect(fullTime(at(14, 3, 7))).toBe('2026-12-31 14:03:07')
  })

  it('puts the time before the lines where it changes and spaces the others; the day stands where it changes', () => {
    const t: LineTimes = { lines: [0, 2, 3], secs: [at(23, 59, 58), at(23, 59, 59), at(0, 0, 1, 32)] }
    expect(withTimes('a\nb\nc\nd\n', t)).toBe('2026-12-31\n23:59:58  a\n          b\n23:59:59  c\n2027-01-01\n00:00:01  d\n')
  })

  it('leaves a text without times as it is, and handles a last line without a break and a progress bar', () => {
    expect(withTimes('a\nb', emptyTimes())).toBe('a\nb')
    const t: LineTimes = { lines: [1], secs: [at(1, 2, 3)] }
    expect(withTimes('x\ry', t)).toBe('          x\r2026-12-31\n01:02:03  y')
  })
})

describe('the line of each entry', () => {
  it('is the line where its mark stands, also for a message of several lines and after a progress bar', () => {
    const log = `setup\r\n${MARK}m first\nsecond\nthird\n${MARK}t Bash ls\n${MARK}o file\nfile2\n${MARK}s done\n`
    const entries = parseLog(log).entries
    expect(entries.map((e) => [e.kind, e.line])).toEqual([['plain', 0], ['message', 1], ['tool', 4], ['status', 7]])
  })

  it('gives a tool its own line, and a merged plain block the line of its first record', () => {
    const log = `${MARK}x a\n${MARK}x b\n${MARK}t Read x\n${MARK}o body\n${MARK}e oops\n`
    const entries = parseLog(log).entries
    expect(entries.map((e) => [e.kind, e.line])).toEqual([['plain', 0], ['tool', 2]])
    expect(entries[0]!.text).toBe('a\nb')
    expect(entries[1]).toMatchObject({ failed: true, output: 'body\noops' })
  })

  it('counts a "\\r" as a break in the lines of a log without marks', () => {
    const entries = parseLog('[farm] one\rtext\n> Bash ls\n  out\n').entries
    expect(entries.map((e) => [e.kind, e.line])).toEqual([['note', 0], ['message', 1], ['tool', 2]])
  })
})
