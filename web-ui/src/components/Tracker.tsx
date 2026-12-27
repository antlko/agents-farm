import { Check, ExternalLink, Minus, Pause, RotateCcw, TriangleAlert, X } from 'lucide-react'
import type { SegmentState, StepDetail, TaskDetail } from '../api/types'
import { duration } from '../lib/format'
import { pushOnly } from '../lib/status'

const PHASE: Record<string, string> = { prepare: 'Preparing', agent: 'Running', check: 'Running', upload: 'Saving the work', open_pr: 'Opening the pull request' }

interface Info {
  /** the word that goes with the circle */
  word: string
  /** second line: round, attempts, time */
  extra: string[]
}

export function roundText(step: StepDetail, task: Pick<TaskDetail, 'pipeline'>): string {
  if (step.type === 'approval' || step.loops_used <= 0) return ''
  const max = task.pipeline.steps.find((s) => s.id === step.key)?.on_fail?.max
  return max ? `Round ${step.loops_used + 1} of ${max + 1}` : `Round ${step.loops_used + 1}`
}

/** A check that only reports and found something: its step is "passed" because the task went on (from the server's found_problems). */
const foundProblems = (step: StepDetail, seg: SegmentState): boolean => seg === 'passed' && step.type === 'check' && step.found_problems === true

function describe(step: StepDetail, seg: SegmentState, task: TaskDetail): Info {
  const extra: string[] = []
  const round = roundText(step, task)
  if (round) extra.push(round)
  if (step.runs.length > 1) extra.push(`${step.runs.length} attempts`)
  const last = step.runs[step.runs.length - 1]
  switch (seg) {
    case 'passed': {
      if (last?.duration_s != null && last.duration_s > 0) extra.unshift(duration(last.duration_s))
      return { word: foundProblems(step, seg) ? 'Found problems' : 'Passed', extra }
    }
    case 'running':
      return { word: (step.phase && PHASE[step.phase]) || 'Running', extra }
    case 'waiting':
      return { word: 'Needs you', extra }
    case 'failed':
      return { word: 'Failed', extra }
    case 'skipped':
      return { word: 'Skipped', extra: [] }
    default: {
      if (task.status === 'canceled') return { word: 'Canceled', extra: [] }
      // a fix loop sent the work back: this step ran before and will run again
      if (step.runs.length > 0) {
        if (task.status === 'failed' || task.status === 'completed') return { word: 'Did not run again', extra }
        const bad = last && (last.status === 'rejected' || last.status === 'error')
        return { word: bad ? 'Failed, runs again' : 'Runs again', extra }
      }
      return { word: 'Not started', extra: [] }
    }
  }
}

function Glyph({ seg, n, again, warn }: { seg: SegmentState; n: number; again?: boolean; warn?: boolean }) {
  const p = { size: 16, 'aria-hidden': true, strokeWidth: 3 } as const
  switch (seg) {
    case 'passed':
      return warn ? <TriangleAlert {...p} strokeWidth={2.5} /> : <Check {...p} />
    case 'failed':
      return <X {...p} />
    case 'waiting':
      return <Pause {...p} />
    case 'skipped':
      return <Minus {...p} />
    case 'running':
      return <span className="node-dot" aria-hidden="true" />
    default:
      return again ? <RotateCcw {...p} strokeWidth={2.5} /> : <span aria-hidden="true">{n}</span>
  }
}

/** One line of circles, one per step. A step with runs opens its log; the one waiting for approval opens the result. */
export function Tracker({
  task,
  selected,
  onOpenLog,
  onOpenResult,
}: {
  task: TaskDetail
  /** the step whose log is open */
  selected: string | null
  onOpenLog: (key: string) => void
  onOpenResult: () => void
}) {
  const current = task.steps.findIndex((_, i) => ['running', 'waiting', 'failed'].includes(task.segments[i] ?? 'pending'))
  return (
    <ol className="tracker" aria-label="Pipeline progress">
      {task.steps.map((s, i) => {
        const seg: SegmentState = task.status === 'canceled' && task.segments[i] === 'pending' ? 'pending' : (task.segments[i] ?? 'pending')
        const info = describe(s, seg, task)
        const name = s.type === 'pull_request' && pushOnly(task.repository.provider) ? 'Push branch' : s.name
        const prLink = s.type === 'pull_request' && task.pr_url
        const approve = s.type === 'approval' && seg === 'waiting' && !task.question
        const opens = s.runs.length > 0 ? 'log' : approve ? 'result' : null
        const warn = foundProblems(s, seg)
        const detail = [info.word, ...info.extra].join(', ')
        const circle = (
          <span className={`node node-${seg}${warn ? ' node-warn' : ''}`}>
            <Glyph seg={seg} warn={warn} n={i + 1} again={seg === 'pending' && s.runs.length > 0 && !['canceled', 'failed', 'completed'].includes(task.status)} />
          </span>
        )
        const label = (
          <span className="node-text">
            <span className="node-name">
              {name}
              {prLink && <ExternalLink size={12} aria-hidden="true" className="node-ext" />}
            </span>
            <span className="node-state">{info.word}</span>
            {info.extra.map((x) => (
              <span key={x} className="node-extra">
                {x}
              </span>
            ))}
          </span>
        )
        const cls = `tracker-step tracker-${seg}${warn ? ' tracker-warn' : ''}${selected === s.key ? ' tracker-selected' : ''}`
        return (
          <li key={s.id} className={cls} aria-current={i === current ? 'step' : undefined}>
            {prLink ? (
              <a className="tracker-hit" href={task.pr_url!} target="_blank" rel="noopener noreferrer" aria-label={`${name}, ${detail}. Opens the pull request`}>
                {circle}
                {label}
              </a>
            ) : opens ? (
              <button
                type="button"
                className="tracker-hit"
                aria-pressed={opens === 'log' ? selected === s.key : undefined}
                aria-label={`${name}, ${detail}. ${opens === 'log' ? 'Show log' : 'Show the result'}`}
                onClick={() => (opens === 'log' ? onOpenLog(s.key) : onOpenResult())}
              >
                {circle}
                {label}
              </button>
            ) : (
              <div className="tracker-hit tracker-plain" role="group" aria-label={`${name}, ${detail}`}>
                {circle}
                {label}
              </div>
            )}
          </li>
        )
      })}
    </ol>
  )
}
