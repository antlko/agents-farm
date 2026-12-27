import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { filterEntries, isError, parseLog, plainLog, rawLog, stripAnsi } from './log'

// The same file the worker's renderer is tested against (backend/internal/protocol/logfmt_test.go).
const golden = readFileSync(resolve(process.cwd(), '../backend/internal/protocol/testdata/agent.log'), 'utf8')
const M = '\u001e'

describe('log parser, logs with markers', () => {
  const { entries, marked } = parseLog(golden)

  it('reads the golden log exactly', () => {
    expect(marked).toBe(true)
    const kinds = entries.map((e) => e.kind)
    expect(kinds[0]).toBe('note')
    expect(entries[0]!.text).toBe('[farm] Container started (2 slots).')
    expect(kinds.at(-1)).toBe('note')
    expect(entries.at(-1)!.text).toBe('[farm] The agent finished with exit code 0.')
    expect(entries.filter((e) => e.kind === 'plain').map((e) => e.text)).toEqual(['Installing dependencies...\nadded 120 packages in 3s'])
  })

  it('keeps a message with blank lines in one entry', () => {
    const m = entries.find((e) => e.kind === 'message' && e.text.startsWith('I will start'))!
    expect(m.text).toContain('The plan:\n- read AGENTS.md')
  })

  it('attaches tool output to its call and marks errors and subagent calls', () => {
    const npm = entries.find((e) => e.text === 'Bash npm test')!
    expect(npm.output).toContain('... 57 more lines')
    expect(npm.failed).toBe(true) // the error record came right after it
    expect(npm.output).toContain('Missing script')
    const sub = entries.find((e) => e.text === 'Read src/app.ts')!
    expect(sub.sub).toBe(true)
    expect(entries.filter(isError)).toHaveLength(1)
  })

  it('does not treat a [farm] line inside an agent message as a farm line', () => {
    const m = entries.find((e) => e.text.startsWith('[farm] This is an agent message'))!
    expect(m.kind).toBe('message')
    expect(m.text).toContain('## Not a heading of the log')
  })

  it('keeps non-ASCII text', () => {
    expect(entries.some((e) => e.kind === 'message' && /é/.test(e.text))).toBe(true)
  })

  it('shows the too-large event as a status line and never any JSON', () => {
    expect(entries.some((e) => e.kind === 'status' && e.text.startsWith('An event was too large'))).toBe(true)
    expect(entries.some((e) => e.text.trim().startsWith('{'))).toBe(false)
  })

  it('merges consecutive plain records into one block, and keeps blocks apart when something else sits between', () => {
    const r = parseLog(`${M}x a\n${M}x b\n${M}x c\n${M}m hi\n${M}x d\n`)
    expect(r.entries.map((e) => [e.kind, e.text])).toEqual([['plain', 'a\nb\nc'], ['message', 'hi'], ['plain', 'd']])
  })
  it('treats a record with no kind as plain text, and text before the first marker as plain', () => {
    const r = parseLog(`early\n${M}zz what\n${M}m ok\n`)
    expect(r.entries.map((e) => [e.kind, e.text])).toEqual([['plain', 'early\nzz what'], ['message', 'ok']])
  })

  it('a forged marker in agent text cannot appear: the writer removes it, the parser starts a plain record', () => {
    const r = parseLog(`${M}m before\n${M}x after\n`)
    expect(r.entries.map((e) => e.kind)).toEqual(['message', 'plain'])
  })

  it('works on a log cut in the middle of a record', () => {
    const r = parseLog(`${M}t Bash ls\n${M}o a\nb`)
    expect(r.entries).toHaveLength(1)
    expect(r.entries[0]!.output).toBe('a\nb')
  })
})

describe('log parser, logs without markers (before round 1)', () => {
  const claude = [
    '[farm] Container started.',
    '[claude] started, model claude-opus-4-7',
    '{"type":"system","subtype":"hook_started","hook":"x"}',
    '{"type":"rate_limit_event","rate_limit":{"status":"allowed"}}',
    "I'll look at the handler first.",
    '> Read /workspace/handler.go',
    '  package refunds',
    '> Bash go test ./...',
    '  error: exit status 1',
    '> quoted text from the agent that is not a tool',
    'Done.',
    '[claude] result: success',
  ].join('\n')

  it('hides JSON event lines in one "other" entry and keeps the rest readable', () => {
    const { entries, marked } = parseLog(claude)
    expect(marked).toBe(false)
    const other = entries.filter((e) => e.kind === 'other')
    expect(other).toHaveLength(1)
    expect(other[0]!.count).toBe(2)
    expect(entries.filter((e) => e.kind === 'tool').map((e) => e.text)).toEqual(['Read /workspace/handler.go', 'Bash go test ./...'])
    expect(entries.find((e) => e.text === 'Bash go test ./...')!.failed).toBe(true)
    expect(entries.some((e) => e.kind === 'message' && e.text.includes('> quoted text'))).toBe(true)
    expect(entries[0]!.kind).toBe('note')
    expect(entries[1]!.kind).toBe('status')
  })

  it('reads Codex commands as tools', () => {
    const { entries } = parseLog('[codex] started\n> npm test\n  exit code 1\nAll good.')
    expect(entries.map((e) => e.kind)).toEqual(['status', 'tool', 'message'])
    expect(entries[1]!.failed).toBe(true)
  })

  it('shows no JSON outside "other"', () => {
    const { entries } = parseLog(claude)
    expect(entries.filter((e) => e.kind !== 'other').some((e) => e.text.includes('"type"'))).toBe(false)
  })

  it('shows a plain text log as messages', () => {
    const { entries } = parseLog('$ Code step started\n[001] working on x: step 1 ok\nCode finished\n')
    expect(entries).toHaveLength(1)
    expect(entries[0]!.kind).toBe('message')
  })
})

describe('filters, search, plain logs', () => {
  const { entries } = parseLog(golden)
  it('filters by kind and by text', () => {
    expect(filterEntries(entries, 'messages', '').every((e) => e.kind === 'message')).toBe(true)
    expect(filterEntries(entries, 'commands', '').every((e) => e.kind === 'tool')).toBe(true)
    expect(filterEntries(entries, 'errors', '')).toHaveLength(1)
    expect(filterEntries(entries, 'all', 'agents.md').length).toBeGreaterThan(0)
    expect(filterEntries(entries, 'all', 'zzzz')).toHaveLength(0)
  })
  it('strips terminal codes from check logs', () => {
    expect(stripAnsi('\u001b[31mFAIL\u001b[0m ok\u001b[2K')).toBe('FAIL ok')
    expect(plainLog('a\u001e\u001b[1mb\u001b[0m\r\nc')).toBe('ab\r\nc')
  })
  it('the raw view names each record kind', () => {
    expect(rawLog(`${M}m hi\n`)).toBe('[m] hi\n')
  })
})
