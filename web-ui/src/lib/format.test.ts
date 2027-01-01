import { plainMarkdown, ago, duration, hours, inFuture, initials, megabytes, memoryLine, relativeTime } from './format'

const now = new Date('2026-12-22T12:00:00Z')
const at = (secondsAgo: number) => new Date(now.getTime() - secondsAgo * 1000).toISOString()

describe('relative times', () => {
  it('uses the compact table form', () => {
    expect(relativeTime(at(10), now)).toBe('now')
    expect(relativeTime(at(120), now)).toBe('2 min')
    expect(relativeTime(at(3600), now)).toBe('1 h')
    expect(relativeTime(at(2 * 86400), now)).toBe('2 d')
    expect(relativeTime(null, now)).toBe('')
  })
  it('reads as a sentence', () => {
    expect(ago(at(40 * 60), now)).toBe('40 min ago')
    expect(ago(at(5), now)).toBe('just now')
  })
  it('counts forward for resets', () => {
    expect(inFuture(new Date(now.getTime() + 2 * 3600e3).toISOString(), now)).toBe('in 2 h')
    expect(inFuture(new Date(now.getTime() - 5000).toISOString(), now)).toBe('now')
  })
})

describe('durations and sizes', () => {
  it('formats durations', () => {
    expect(duration(45)).toBe('45 s')
    expect(duration(300)).toBe('5 min')
    expect(duration(4320)).toBe('1 h 12 min')
    expect(duration(7200)).toBe('2 h')
    expect(duration(7170)).toBe('2 h')
    expect(duration(7199)).toBe('2 h')
    expect(duration(3599)).toBe('1 h')
    expect(duration(3569)).toBe('59 min')
    expect(hours(7200)).toBe('2 hours')
    expect(hours(3600)).toBe('1 hour')
  })
  it('formats memory', () => {
    expect(megabytes(512)).toBe('512 MB')
    expect(megabytes(6000)).toBe('5.9 GB')
    expect(megabytes(null)).toBe('unknown')
  })
  it('makes initials', () => {
    expect(initials('Alex Admin')).toBe('AA')
    expect(initials('alex')).toBe('AL')
  })
})

describe('plainMarkdown', () => {
  it('removes inline markdown from a remark', () => {
    expect(plainMarkdown('**minor**: use `Foo` and [docs](http://x.y)')).toBe('minor: use Foo and docs')
    expect(plainMarkdown('## Testing\n- run it')).toBe('Testing run it')
    expect(plainMarkdown('a_b_c and 2 * 3')).toBe('a_b_c and 2 * 3')
    expect(plainMarkdown('*note* and _this_ and __init__')).toBe('note and this and __init__')
  })
  it('shows a fenced code block as its code on one line', () => {
    expect(plainMarkdown('Use:\n```js\nconst a = 1\nrun(a)\n```\nplease')).toBe('Use: const a = 1 run(a) please')
  })
  it('keeps links with brackets in the address and nested emphasis right', () => {
    expect(plainMarkdown('see [wiki](http://x.y/A_(b)) now')).toBe('see wiki now')
    expect(plainMarkdown('**bold *it***')).toBe('bold it')
  })
  it.each(['[', '[a](', ' **a', '![', '[a](('])('stays fast on many unclosed "%s"', (part) => {
    const start = performance.now()
    plainMarkdown(part.repeat(60_000))
    expect(performance.now() - start).toBeLessThan(1000)
  })
  it('leaves text that is not emphasis alone', () => {
    expect(plainMarkdown('see __init__.py')).toBe('see __init__.py')
    expect(plainMarkdown('2 * 3 * 4')).toBe('2 * 3 * 4')
    for (const t of ['/tmp/__pycache__/x', 'def __init__(self)', 'rename __init__ and __main__ now', 'src/*.ts and lib/*.ts', '2**3**4']) expect(plainMarkdown(t)).toBe(t)
    expect(plainMarkdown('use `**kw` and `__x__`')).toBe('use **kw and __x__')
  })
})

describe('memoryLine', () => {
  it('says used, the file cache when known, and the total', () => {
    expect(memoryLine(11674, 10240, 5734)).toBe('1.4 GB used, 5.6 GB file cache, of 11.4 GB')
    expect(memoryLine(11674, 10240, null)).toBe('1.4 GB used of 11.4 GB')
    expect(memoryLine(11674, 10240, undefined)).toBe('1.4 GB used of 11.4 GB')
  })
  it('a cache of 0 is a value, not an absent one', () => {
    expect(memoryLine(2048, 1024, 0)).toBe('1.0 GB used, 0 MB file cache, of 2.0 GB')
  })
  it('an unknown free memory stays unknown, and used is never negative', () => {
    expect(memoryLine(8192, null, null)).toBe('unknown of 8.0 GB')
    expect(memoryLine(500, 900, 0)).toBe('0 MB used, 0 MB file cache, of 500 MB')
  })
})
