// Step log parser. Agent-step logs written by a round 1 worker carry record markers (U+001E + kind +
// space + text, see backend/internal/protocol/logfmt.go): they are parsed exactly. Older logs have no
// markers: they are read with heuristics, and JSON event lines are hidden behind "Other events".
// Check and pull request logs are plain text: use `plainLog`.

import { countBreaks } from './logTimes'

export const MARK = '\u001e'

export type EntryKind = 'message' | 'tool' | 'error' | 'note' | 'status' | 'plain' | 'other'

export interface LogEntry {
  /** stable while the log grows: the position of the entry */
  id: number
  kind: EntryKind
  /** message markdown, tool call line, note or status text */
  text: string
  /** tool: its output (empty when none came) */
  output: string
  /** tool: the output is an error */
  failed: boolean
  /** tool: made by a subagent */
  sub: boolean
  /** other: how many raw event lines were folded */
  count: number
  /** the line of the log where the entry begins (see lib/logTimes), to find its time */
  line: number
}

const KINDS = 'mtoesfx'

function entry(id: number, kind: EntryKind, text: string, extra: Partial<LogEntry> = {}): LogEntry {
  return { id, kind, text, output: '', failed: false, sub: false, count: 1, line: 0, ...extra }
}

const ANSI = /\u001b\[[0-?]*[ -/]*[@-~]|\u001b\][^\u0007\u001b]*(?:\u0007|\u001b\\)|\u001b[@-Z\\-_]/g

/** Removes terminal colour and cursor codes, and lone carriage returns from progress bars. */
export function stripAnsi(s: string): string {
  return s.replace(ANSI, '').replace(/\r(?!\n)/g, '\n')
}

/** The text of a check or pull request log: plain, no codes, no markers. */
export function plainLog(s: string): string {
  return stripAnsi(s).replaceAll(MARK, '')
}

/** The log as plain text for the Raw view and Copy: markers replaced by a visible kind label. */
export function rawLog(s: string): string {
  return s.replace(/\u001e([mtoesfx]) /g, (_m, k: string) => `[${k}] `).replaceAll(MARK, '')
}

export function hasMarkers(s: string): boolean {
  return s.includes(MARK)
}

export interface ParsedLog {
  entries: LogEntry[]
  marked: boolean
}

export function parseLog(text: string): ParsedLog {
  if (hasMarkers(text)) return { entries: parseMarked(text), marked: true }
  return { entries: parseLegacy(text), marked: false }
}

// ---- marked logs ----

function parseMarked(s: string): LogEntry[] {
  const out: LogEntry[] = []
  const first = s.indexOf(MARK)
  const lead = stripAnsi(s.slice(0, first))
  if (lead.trim()) out.push(entry(out.length, 'plain', lead.replace(/\n$/, '')))
  // the line of the mark that begins each record: the breaks before it, counted as the records pass
  let line = countBreaks(s, 0, first)
  for (const chunk of s.slice(first + 1).split(MARK)) {
    const at = line
    line += countBreaks(chunk)
    let kind = 'x'
    let text = chunk
    if (chunk.length >= 2 && chunk[1] === ' ' && KINDS.includes(chunk[0]!)) {
      kind = chunk[0]!
      text = chunk.slice(2)
    }
    text = text.replace(/\n$/, '')
    const last = out[out.length - 1]
    switch (kind) {
      case 'm':
        out.push(entry(out.length, 'message', text, { line: at }))
        break
      case 't': {
        const sub = text.startsWith('@ ')
        out.push(entry(out.length, 'tool', sub ? text.slice(2) : text, { sub, line: at }))
        break
      }
      case 'o':
      case 'e':
        // output and errors belong to the call before them
        if (last && last.kind === 'tool' && (kind === 'e' || last.output === '')) {
          last.output = last.output === '' ? text : last.output + '\n' + text
          if (kind === 'e') last.failed = true
        } else out.push(kind === 'e' ? entry(out.length, 'error', text, { line: at }) : entry(out.length, 'tool', '(output)', { output: text, line: at }))
        break
      case 's':
        out.push(entry(out.length, 'status', text, { line: at }))
        break
      case 'f':
        out.push(entry(out.length, 'note', text, { line: at }))
        break
      default: {
        // setup output arrives line by line: one block, not one box per line
        const t = stripAnsi(text)
        if (last && last.kind === 'plain') last.text += '\n' + t
        else out.push(entry(out.length, 'plain', t, { line: at }))
      }
    }
  }
  return out
}

// ---- logs without markers ----

const CLAUDE_TOOLS = new Set([
  'Bash', 'Read', 'Edit', 'MultiEdit', 'Write', 'Glob', 'Grep', 'LS', 'Task', 'Agent', 'TodoWrite',
  'WebFetch', 'WebSearch', 'NotebookEdit', 'NotebookRead', 'Skill', 'ExitPlanMode', 'KillShell', 'BashOutput',
])

function isJsonEvent(line: string): boolean {
  return line.startsWith('{') && (line.endsWith('}') || line.length > 200)
}

function parseLegacy(s: string): LogEntry[] {
  const lines = stripAnsi(s).split('\n')
  if (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
  const codex = lines.some((l) => l.startsWith('[codex]'))
  const out: LogEntry[] = []
  let para: string[] = []
  let paraAt = 0
  const flush = () => {
    if (para.length === 0) return
    const text = para.join('\n').replace(/^\n+|\n+$/g, '')
    if (text) out.push(entry(out.length, 'message', text, { line: paraAt }))
    para = []
  }
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!
    if (line.startsWith('[farm]')) {
      flush()
      out.push(entry(out.length, 'note', line, { line: i }))
    } else if (line.startsWith('[claude]') || line.startsWith('[codex]')) {
      flush()
      out.push(entry(out.length, 'status', line, { line: i }))
    } else if (isJsonEvent(line)) {
      flush()
      const last = out[out.length - 1]
      if (last && last.kind === 'other') {
        last.text += '\n' + line
        last.count++
      } else out.push(entry(out.length, 'other', line, { line: i }))
    } else if (line.startsWith('> ') && (codex || CLAUDE_TOOLS.has(line.slice(2).split(' ')[0]!))) {
      flush()
      const t = entry(out.length, 'tool', line.slice(2), { line: i })
      const body: string[] = []
      while (i + 1 < lines.length && lines[i + 1]!.startsWith('  ')) body.push(lines[++i]!.slice(2))
      t.output = body.join('\n')
      t.failed = body.some((b) => b.startsWith('error:') || /^exit code [1-9]/.test(b))
      out.push(t)
    } else {
      if (para.length === 0) paraAt = i
      para.push(line)
    }
  }
  flush()
  return out
}

// ---- filters and search ----

export type LogFilter = 'all' | 'messages' | 'commands' | 'errors'

export function isError(e: LogEntry): boolean {
  return e.kind === 'error' || (e.kind === 'tool' && e.failed)
}

export function filterEntries(entries: LogEntry[], filter: LogFilter, query: string): LogEntry[] {
  const q = query.trim().toLowerCase()
  return entries.filter((e) => {
    if (filter === 'messages' && e.kind !== 'message') return false
    if (filter === 'commands' && e.kind !== 'tool') return false
    if (filter === 'errors' && !isError(e)) return false
    if (q && !(e.text.toLowerCase().includes(q) || e.output.toLowerCase().includes(q))) return false
    return true
  })
}
