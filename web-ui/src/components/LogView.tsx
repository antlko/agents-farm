import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { fetchLog, fetchLogTimes } from '../api/client'
import { subscribeLog } from '../api/events'
import type { StepDetail, TaskDetail } from '../api/types'
import { Button, Empty, Notice } from '../ui'
import { duration } from '../lib/format'
import { runWord } from '../lib/labels'
import { copyText } from '../lib/clipboard'
import { filterEntries, isError, parseLog, plainLog, rawLog, type LogEntry, type LogFilter } from '../lib/log'
import { clock, day, emptyTimes, fullTime, newScan, scanBytes, timeAt, withTimes, type LineTimes } from '../lib/logTimes'
import { Markdown } from './Markdown'

interface LogState {
  text: string
  offset: number
  complete: boolean
  error: string | null
  /** when the lines were written; empty for a log without times. A new object with each reply (the lists inside grow). */
  times: LineTimes
}
const EMPTY: LogState = { text: '', offset: 0, complete: false, error: null, times: emptyTimes() }

/** Reads a step log from our own offset. Re-fetches on a `log` hint and every 3 s while live. */
export function useLog(taskId: number, stepId: number | null, attempt: number | null, live: boolean): LogState {
  const [state, setState] = useState<LogState>(EMPTY)
  const busy = useRef<string | null>(null) // the key whose reply is in flight
  const again = useRef(false)
  const offset = useRef(0)
  const done = useRef(false)
  // one decoder per log: a multi-byte character can be split between two replies
  const decoder = useRef(new TextDecoder('utf-8'))
  // the lines passed and the times found for them, counted as the bytes arrive
  const scan = useRef(newScan())
  const times = useRef(emptyTimes())
  const key = `${taskId}/${stepId}/${attempt}`
  const gen = useRef(0)
  const keyRef = useRef(`${key}#0`) // key plus a counter, so going A to B to A is a new load too

  const load = useCallback(async () => {
    if (stepId === null || attempt === null) return
    const myKey = keyRef.current
    if (busy.current === myKey) {
      again.current = true
      return
    }
    // a reply still in flight for another log is dropped by its own key check
    busy.current = myKey
    try {
      do {
        again.current = false
        const chunk = await fetchLog(taskId, stepId, attempt, offset.current)
        if (keyRef.current !== myKey) return
        if (chunk.received > 0) {
          // the times of the bytes that arrived; a log that has none, or a failed call, leaves the log without them
          const from = offset.current
          const pairs = await fetchLogTimes(taskId, stepId, attempt, from).catch(() => [])
          if (keyRef.current !== myKey) return
          scanBytes(scan.current, chunk.bytes, from, pairs, times.current)
          // advance by what we got: the server caps one reply (about 2 MB), the total size is only a hint
          offset.current += chunk.received
          const text = decoder.current.decode(chunk.bytes, { stream: true })
          const next = offset.current
          const t = times.current
          if (text) setState((s) => ({ ...s, text: s.text + text, offset: next, error: null, times: { lines: t.lines, secs: t.secs } }))
        }
        const caughtUp = offset.current >= chunk.size
        if (chunk.complete && caughtUp) {
          done.current = true
          setState((s) => ({ ...s, complete: true, error: null }))
        } else if (chunk.received > 0 && !caughtUp) again.current = true
      } while (again.current && !done.current)
    } catch (e) {
      if (keyRef.current === myKey) setState((s) => ({ ...s, error: e instanceof Error ? e.message : 'Could not load the log.' }))
    } finally {
      if (busy.current === myKey) busy.current = null
    }
  }, [taskId, stepId, attempt])

  useEffect(() => {
    keyRef.current = `${key}#${++gen.current}`
    offset.current = 0
    decoder.current = new TextDecoder('utf-8')
    scan.current = newScan()
    times.current = emptyTimes()
    done.current = false
    again.current = false
    setState(EMPTY)
    void load()
  }, [key, load])

  useEffect(() => {
    if (stepId === null) return
    return subscribeLog((e) => {
      if (e.task_id === taskId && e.step_id === stepId && e.attempt === attempt) void load()
    })
  }, [taskId, stepId, attempt, load])

  useEffect(() => {
    if (!live) return
    const t = setInterval(() => !done.current && void load(), 3000)
    return () => clearInterval(t)
  }, [live, load])

  return state
}

function stepsWithRuns(steps: StepDetail[]): StepDetail[] {
  return steps.filter((s) => s.runs.length > 0)
}

const PAGE = 500
const FILTERS: { key: LogFilter; label: string }[] = [
  { key: 'all', label: 'All' },
  { key: 'messages', label: 'Messages' },
  { key: 'commands', label: 'Commands' },
  { key: 'errors', label: 'Errors' },
]

function Entry({ e, forceOpen }: { e: LogEntry; forceOpen: boolean }) {
  switch (e.kind) {
    case 'message':
      return (
        <div className="le le-message">
          <Markdown text={e.text} />
        </div>
      )
    case 'note':
      return <div className="le le-note">{e.text}</div>
    case 'status':
      return <div className="le le-status">{e.text}</div>
    case 'error':
      return (
        <div className="le le-error" role="group" aria-label="Error">
          <pre>{e.text}</pre>
        </div>
      )
    case 'plain':
      return <pre className="le le-plain">{e.text}</pre>
    case 'other':
      return (
        <details className="le le-other">
          <summary>Other events ({e.count})</summary>
          <pre>{e.text}</pre>
        </details>
      )
    case 'tool': {
      const head = (
        <>
          <code className="le-cmd">{e.sub ? '(subagent) ' : ''}{e.text}</code>
          {e.output !== '' && e.failed && <span className="le-badge le-badge-bad">failed</span>}
        </>
      )
      if (e.output === '') return <div className="le le-tool">{head}</div>
      return (
        <details className={`le le-tool${e.failed ? ' le-failed' : ''}`} open={forceOpen || e.failed || undefined}>
          <summary>{head}</summary>
          <pre>{e.output}</pre>
        </details>
      )
    }
  }
}

export function LogView({
  task,
  step: stepParam,
  attempt: attemptParam,
  onSelect,
}: {
  task: TaskDetail
  /** step key and attempt from the address; the page keeps them in the URL */
  step?: string | null
  attempt?: number | null
  onSelect?: (step: string, attempt: number | null) => void
}) {
  const withRuns = stepsWithRuns(task.steps)
  const running = task.steps.find((s) => s.status === 'running' && s.runs.length > 0) ?? null
  const failed = task.status === 'failed' ? [...withRuns].reverse().find((s) => s.status === 'error' || s.status === 'rejected') : undefined
  const defaultStep = running || failed || withRuns[withRuns.length - 1] || null
  const [localStep, setLocalStep] = useState<string | null>(null)
  const [localAttempt, setLocalAttempt] = useState<number | null>(null)
  const stepKey = onSelect ? (stepParam ?? null) : localStep
  const attemptSel = onSelect ? (attemptParam ?? null) : localAttempt
  const step = (stepKey && withRuns.find((s) => s.key === stepKey)) || defaultStep
  const latest = step?.runs[step.runs.length - 1]?.attempt ?? null
  const attempt = attemptSel !== null && step?.runs.some((r) => r.attempt === attemptSel) ? attemptSel : latest
  const run = step?.runs.find((r) => r.attempt === attempt)
  const live = !!step && step.status === 'running' && attempt === latest
  const log = useLog(task.id, step && attempt !== null ? step.id : null, attempt, live)
  const box = useRef<HTMLDivElement>(null)
  const stick = useRef(true)
  const [filter, setFilter] = useState<LogFilter>('all')
  const [query, setQuery] = useState('')
  const [raw, setRaw] = useState(false)
  const [shown, setShown] = useState(PAGE)
  const [copied, setCopied] = useState(false)

  const agentLog = !!step && step.type !== 'check' && step.type !== 'pull_request'
  const parsed = useMemo(() => (agentLog ? parseLog(log.text) : null), [agentLog, log.text])
  const plain = useMemo(() => (agentLog ? '' : withTimes(plainLog(log.text), log.times)), [agentLog, log.text, log.times])
  const filtered = useMemo(() => (parsed ? filterEntries(parsed.entries, filter, query) : []), [parsed, filter, query])
  const errorCount = parsed ? parsed.entries.filter(isError).length : 0
  const visible = filtered.slice(Math.max(0, filtered.length - shown))
  const hidden = filtered.length - visible.length

  useEffect(() => {
    const el = box.current
    if (el && stick.current) el.scrollTop = el.scrollHeight
  }, [log.text, filter, query, raw, shown])

  if (!step || withRuns.length === 0) {
    return (
      <Empty title="No log yet">
        {task.status === 'queued' ? 'The log starts when a worker picks up the task.' : 'No step has started, so there is no output to show.'}
      </Empty>
    )
  }
  const idleMin = step.status === 'running' && step.idle_s !== null && step.idle_s >= 600 ? duration(step.idle_s) : null

  function pick(key: string, att: number | null) {
    stick.current = true
    setShown(PAGE)
    if (onSelect) onSelect(key, att)
    else {
      setLocalStep(key)
      setLocalAttempt(att)
    }
  }

  const empty = log.text === ''
  let lastDay = ''
  const emptyText = log.complete ? 'This step wrote no output.' : live ? 'Waiting for output...' : 'No output yet.'

  return (
    <div className="log">
      <div className="log-toolbar">
        {withRuns.length > 1 && (
          <label>
            <span className="visually-hidden">Step</span>
            <select value={step.key} onChange={(e) => pick(e.target.value, null)}>
              {withRuns.map((s) => (
                <option key={s.key} value={s.key}>
                  {s.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {withRuns.length === 1 && <strong>{step.name}</strong>}
        {step.runs.length > 1 && (
          <div className="seg-buttons" role="group" aria-label="Attempt">
            {step.runs.map((r) => (
              <button key={r.attempt} type="button" className="seg-btn" aria-pressed={r.attempt === attempt} onClick={() => pick(step.key, r.attempt)}>
                Attempt {r.attempt} <span className="muted">{runWord(step, r)}</span>
              </button>
            ))}
          </div>
        )}
        {run && (
          <span className="muted">
            {run.worker ? `on ${run.worker.name}` : ''}
            {run.duration_s != null ? `, ${duration(run.duration_s)}` : ''}
          </span>
        )}
        {live && <span className="live-tag">Live</span>}
      </div>
      {agentLog && (
        <div className="log-toolbar log-tools">
          <div className="seg-buttons" role="group" aria-label="Show">
            {FILTERS.map((f) => (
              <button key={f.key} type="button" className="seg-btn" aria-pressed={filter === f.key} onClick={() => setFilter(f.key)} disabled={raw}>
                {f.label}
                {f.key === 'errors' && errorCount > 0 && <span className="tab-count">{errorCount}</span>}
              </button>
            ))}
          </div>
          <label className="log-search">
            <span className="visually-hidden">Search the log</span>
            <input type="search" placeholder="Search the log" value={query} onChange={(e) => setQuery(e.target.value)} disabled={raw} />
          </label>
          <Button small aria-pressed={raw} onClick={() => setRaw(!raw)}>
            Raw
          </Button>
          <Button
            small
            onClick={() =>
              void copyText(withTimes(rawLog(log.text), log.times)).then((ok) => {
                setCopied(ok)
                setTimeout(() => setCopied(false), 2000)
              })
            }
          >
            {copied ? 'Copied' : 'Copy'}
          </Button>
        </div>
      )}
      {idleMin && (
        <Notice tone="warning" role="status">
          No output for {idleMin}. Long silent work is normal for builds; if this keeps going, cancel and retry.
        </Notice>
      )}
      {run?.log_truncated && <Notice tone="warning">This log was cut because it was very long. The start is kept.</Notice>}
      {log.error && <Notice tone="error" role="alert">{log.error}</Notice>}
      <div
        className={`log-box${agentLog && !raw ? ' log-entries' : ''}`}
        ref={box}
        role="log"
        aria-live="off"
        tabIndex={0}
        aria-label={`Log of ${step.name}, attempt ${attempt}`}
        onScroll={(e) => {
          const el = e.currentTarget
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40
        }}
      >
        {empty ? (
          <p className="muted">{emptyText}</p>
        ) : !agentLog ? (
          <pre className="log-pre">{plain}</pre>
        ) : raw ? (
          <pre className="log-pre">{withTimes(rawLog(log.text), log.times)}</pre>
        ) : (
          <>
            {hidden > 0 && (
              <button type="button" className="show-earlier" onClick={() => setShown(shown + PAGE)}>
                Show earlier ({hidden})
              </button>
            )}
            {visible.map((e) => {
              const secs = timeAt(log.times, e.line)
              if (secs === null) return <Entry key={e.id} e={e} forceOpen={query.trim() !== ''} />
              // the day stands once, before the first entry and where it changes
              const d = day(secs)
              const newDay = d !== lastDay
              lastDay = d
              return (
                <Fragment key={e.id}>
                  {newDay && <div className="le-day">{d}</div>}
                  <div className="le-row">
                    <time className="le-time" dateTime={new Date(secs * 1000).toISOString()} title={fullTime(secs)}>
                      {clock(secs)}
                    </time>
                    <Entry e={e} forceOpen={query.trim() !== ''} />
                  </div>
                </Fragment>
              )
            })}
            {filtered.length === 0 && <p className="muted">Nothing matches.</p>}
          </>
        )}
      </div>
    </div>
  )
}
