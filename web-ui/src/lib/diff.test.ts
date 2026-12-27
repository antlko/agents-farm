import type { DiffFile } from '../api/types'
import { fileLabel, foldSame, lineDiff, parsePatch, splitFiles, totals, type DiffRow } from './diff'

const patch = `diff --git a/x.go b/x.go
index 1..2 100644
--- a/x.go
+++ b/x.go
@@ -10,4 +10,5 @@ func f() {
 keep
-old
+new
+extra
 end
\\ No newline at end of file
`

describe('parsePatch', () => {
  it('drops headers and numbers lines', () => {
    const lines = parsePatch(patch)
    expect(lines.map((l) => l.kind)).toEqual(['hunk', 'ctx', 'del', 'add', 'add', 'ctx', 'meta'])
    expect(lines[1]).toMatchObject({ oldNo: 10, newNo: 10, text: 'keep' })
    expect(lines[2]).toMatchObject({ oldNo: 11, newNo: null, text: 'old' })
    expect(lines[3]).toMatchObject({ oldNo: null, newNo: 11, text: 'new' })
    expect(lines[5]).toMatchObject({ oldNo: 12, newNo: 13 })
  })
  it('handles an empty patch', () => {
    expect(parsePatch('')).toEqual([])
  })
})

describe('file grouping', () => {
  const f = (path: string, is_test: boolean, a = 1, d = 0): DiffFile => ({ path, old_path: null, status: 'modified', additions: a, deletions: d, is_test, binary: false, patch: '', truncated: false })
  it('lists tests separately from code', () => {
    const { code, tests } = splitFiles([f('a.go', false), f('a_test.go', true), f('b.go', false)])
    expect(code.map((x) => x.path)).toEqual(['a.go', 'b.go'])
    expect(tests.map((x) => x.path)).toEqual(['a_test.go'])
  })
  it('totals and labels', () => {
    expect(totals([f('a', false, 2, 1), f('b', true, 3, 4)])).toEqual({ additions: 5, deletions: 5 })
    expect(fileLabel({ ...f('new.go', false), status: 'renamed', old_path: 'old.go' })).toBe('old.go -> new.go')
  })
})

describe('lineDiff', () => {
  const show = (rows: DiffRow[]) => rows.map((r) => `${r.kind === 'add' ? '+' : r.kind === 'del' ? '-' : ' '}${r.text}`)
  it('finds changes at the start, in the middle and at the end', () => {
    expect(show(lineDiff('a\nb\nc', 'a\nB\nc\nd'))).toEqual([' a', '-b', '+B', ' c', '+d'])
    expect(show(lineDiff('a\nb', 'x\na\nb'))).toEqual(['+x', ' a', ' b'])
    expect(show(lineDiff('a\na\na', 'a\na'))).toEqual([' a', ' a', '-a'])
    expect(show(lineDiff('same\n', 'same'))).toEqual([' same'])
  })
  it('both texts can be read back from the rows, also for a large text', () => {
    const lines = (n: number, f: (i: number) => string) => Array.from({ length: n }, (_, i) => f(i)).join('\n')
    for (const [a, b] of [
      ['a\nb\nc\nd', 'b\nx\nd\na'],
      [lines(900, (i) => `old ${i}`), lines(900, (i) => (i % 7 ? `old ${i}` : `new ${i}`))],
      ['', 'x\ny'],
    ] as const) {
      const rows = lineDiff(a, b)
      expect(rows.filter((r) => r.kind !== 'add').map((r) => r.text).join('\n')).toBe(a)
      expect(rows.filter((r) => r.kind !== 'del').map((r) => r.text).join('\n')).toBe(b)
    }
  })
})

describe('foldSame', () => {
  const rows = (s: string): DiffRow[] => [...s].map((c, i) => ({ kind: c === '+' ? 'add' : c === '-' ? 'del' : 'same', text: String(i) }))
  const show = (s: string, context: number) => foldSame(rows(s), context).map((r) => (r.kind === 'gap' ? `(${r.skipped})` : r.text)).join(' ')
  it('keeps every change with the lines around it and counts what it leaves out', () => {
    expect(show('.....+.....', 2)).toBe('(3) 3 4 5 6 7 (3)')
    expect(show('-......+', 2)).toBe('0 1 2 (2) 5 6 7')
  })
  it('one equal line is shown instead of a gap of one, and nothing is left out without need', () => {
    expect(show('+...+', 1)).toBe('0 1 2 3 4')
    expect(show('++--', 0)).toBe('0 1 2 3')
  })
})
