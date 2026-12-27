import type { DiffFile } from '../api/types'

export type DiffLineKind = 'hunk' | 'add' | 'del' | 'ctx' | 'meta'
export interface DiffLine {
  kind: DiffLineKind
  text: string
  oldNo: number | null
  newNo: number | null
}

/** Turn one file's unified patch into numbered lines. Header lines before the first hunk are dropped. */
export function parsePatch(patch: string): DiffLine[] {
  const out: DiffLine[] = []
  let oldNo = 0
  let newNo = 0
  let inHunk = false
  const lines = patch.split('\n')
  if (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
  for (const line of lines) {
    const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line)
    if (m) {
      inHunk = true
      oldNo = Number(m[1])
      newNo = Number(m[2])
      out.push({ kind: 'hunk', text: line, oldNo: null, newNo: null })
      continue
    }
    if (!inHunk) continue
    if (line.startsWith('\\')) {
      out.push({ kind: 'meta', text: line, oldNo: null, newNo: null })
    } else if (line.startsWith('+')) {
      out.push({ kind: 'add', text: line.slice(1), oldNo: null, newNo: newNo++ })
    } else if (line.startsWith('-')) {
      out.push({ kind: 'del', text: line.slice(1), oldNo: oldNo++, newNo: null })
    } else {
      out.push({ kind: 'ctx', text: line.startsWith(' ') ? line.slice(1) : line, oldNo: oldNo++, newNo: newNo++ })
    }
  }
  return out
}

/** Tests are listed separately from code so changed tests are never missed. */
export function splitFiles(files: DiffFile[]): { code: DiffFile[]; tests: DiffFile[] } {
  return { code: files.filter((f) => !f.is_test), tests: files.filter((f) => f.is_test) }
}

export function totals(files: DiffFile[]): { additions: number; deletions: number } {
  return files.reduce((a, f) => ({ additions: a.additions + f.additions, deletions: a.deletions + f.deletions }), {
    additions: 0,
    deletions: 0,
  })
}

export function fileLabel(f: DiffFile): string {
  if (f.status === 'renamed' && f.old_path) return `${f.old_path} -> ${f.path}`
  return f.path
}

export interface DiffRow {
  kind: 'same' | 'add' | 'del'
  text: string
}

/** A line diff (longest common subsequence). Past a size where that gets slow, all old lines then all new ones. */
export function lineDiff(before: string, after: string): DiffRow[] {
  const oldLines = before.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n')
  const newLines = after.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n')
  // equal lines at both ends need no table: most changes touch a few lines of a long text
  let head = 0
  while (head < oldLines.length && head < newLines.length && oldLines[head] === newLines[head]) head++
  let tail = 0
  while (tail < oldLines.length - head && tail < newLines.length - head && oldLines[oldLines.length - 1 - tail] === newLines[newLines.length - 1 - tail]) tail++
  const same = (text: string): DiffRow => ({ kind: 'same', text })
  const a = oldLines.slice(head, oldLines.length - tail)
  const b = newLines.slice(head, newLines.length - tail)
  return [...oldLines.slice(0, head).map(same), ...diffMiddle(a, b), ...oldLines.slice(oldLines.length - tail).map(same)]
}

function diffMiddle(a: string[], b: string[]): DiffRow[] {
  if (a.length * b.length > 250_000) return [...a.map((text): DiffRow => ({ kind: 'del', text })), ...b.map((text): DiffRow => ({ kind: 'add', text }))]
  const n = a.length
  const m = b.length
  const t: number[][] = Array.from({ length: n + 1 }, () => new Array<number>(m + 1).fill(0))
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) t[i]![j] = a[i] === b[j] ? t[i + 1]![j + 1]! + 1 : Math.max(t[i + 1]![j]!, t[i]![j + 1]!)
  const out: DiffRow[] = []
  let i = 0
  let j = 0
  while (i < n && j < m) {
    if (a[i] === b[j]) {
      out.push({ kind: 'same', text: a[i]! })
      i++
      j++
    } else if (t[i + 1]![j]! >= t[i]![j + 1]!) out.push({ kind: 'del', text: a[i++]! })
    else out.push({ kind: 'add', text: b[j++]! })
  }
  while (i < n) out.push({ kind: 'del', text: a[i++]! })
  while (j < m) out.push({ kind: 'add', text: b[j++]! })
  return out
}

/** `skipped` equal lines stand here in the full diff. */
export interface DiffGap {
  kind: 'gap'
  skipped: number
}

/** Leaves out equal lines that are more than `context` lines away from a change. A changed line is never left out. */
export function foldSame(rows: DiffRow[], context = 3): (DiffRow | DiffGap)[] {
  const keep = new Array<boolean>(rows.length).fill(false)
  rows.forEach((r, i) => {
    if (r.kind !== 'same') for (let k = Math.max(0, i - context); k <= Math.min(rows.length - 1, i + context); k++) keep[k] = true
  })
  const out: (DiffRow | DiffGap)[] = []
  for (let i = 0; i < rows.length; ) {
    if (keep[i]) {
      out.push(rows[i++]!)
      continue
    }
    const from = i
    while (i < rows.length && !keep[i]) i++
    // a gap takes a line itself, so a single line is shown instead
    if (i - from === 1) out.push(rows[from]!)
    else out.push({ kind: 'gap', skipped: i - from })
  }
  return out
}
