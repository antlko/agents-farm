import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { Check, ChevronLeft, ChevronRight, CircleAlert, TriangleAlert, X } from 'lucide-react'
import { artifactUrl } from '../api/hooks'
import type { Artifact, Report, Review, StepDetail, StepRun, TaskDetail } from '../api/types'
import { Button, Card, CardHeader, Dialog, Notice, StatusMarker } from '../ui'
import { duration, plainMarkdown } from '../lib/format'
import { DiffView } from './DiffView'
import { Markdown } from './Markdown'
import { Suggestions } from './Suggestions'

export interface CheckRow {
  key: string
  step: StepDetail
  run: StepRun
  ok: boolean | null
  text: string
  /** a check that only reports and found something: amber, the task went on (from the server's found_problems) */
  problems: boolean
  /** the tester's remarks, shown under the row as markdown */
  remarks: string
}

/** What the farm itself saw: check and review steps, from their runs. The remarks are the tester's or reviewer's. */
export function checkRows(task: Pick<TaskDetail, 'steps'>): CheckRow[] {
  const rows: CheckRow[] = []
  for (const s of task.steps) {
    if (s.type !== 'check' && s.type !== 'reviewer') continue
    const run = s.runs[s.runs.length - 1]
    if (!run) continue
    const parts: string[] = []
    let ok: boolean | null = run.status === 'passed' ? true : run.status === 'running' ? null : false
    const problems = s.type === 'check' && s.found_problems
    let remarks = ''
    if (s.type === 'check') {
      if (problems) {
        // the step status is "passed" because the task went on; the run holds the truth
        ok = null
        parts.push('Found problems (only reports)')
      } else if (run.review) {
        ok = run.review.verdict === 'ok'
        parts.push(run.review.verdict === 'ok' ? 'Passed' : 'Found problems')
      } else parts.push(run.status === 'passed' ? 'Passed' : run.status === 'running' ? 'Running' : run.status === 'rejected' ? 'Failed' : 'Error')
      if (run.review && run.review.remarks.trim()) remarks = run.review.remarks
      if (run.exit_code !== null) parts.push(`exit ${run.exit_code}`)
    } else if (run.review) {
      ok = run.review.verdict === 'ok'
      parts.push(run.review.verdict === 'ok' ? 'Approved' : 'Asked for changes')
      if (run.review.remarks) parts.push(`"${plainMarkdown(run.review.remarks)}"`)
    } else parts.push(run.status === 'running' ? 'Running' : run.status === 'passed' ? 'Passed' : 'No verdict')
    if (run.duration_s != null && run.duration_s > 0) parts.push(duration(run.duration_s))
    if (s.loops_used > 0) parts.push(`${s.loops_used + 1} rounds`)
    rows.push({ key: s.key, step: s, run, ok, text: parts.join(', '), problems, remarks })
  }
  return rows
}

/** `verdict`: the step whose remarks stand in a card of their own already. */
function Checks({ task, verdict }: { task: TaskDetail; verdict: string }) {
  const rows = checkRows(task).map((r) => (r.key === verdict ? { ...r, remarks: '' } : r))
  if (rows.length === 0) return null
  return (
    <Card>
      <CardHeader title="Checks" help="task.checks" />
      <ul className="checks">
        {rows.map((r) => (
          <li key={r.key} className={r.remarks ? 'has-remarks' : undefined}>
            <span className={`check-mark ${r.problems ? 'warn' : r.ok === true ? 'ok' : r.ok === false ? 'bad' : 'wait'}`} aria-hidden="true">
              {r.problems ? <TriangleAlert size={14} /> : r.ok === true ? <Check size={14} /> : r.ok === false ? <X size={14} /> : <CircleAlert size={14} />}
            </span>
            <span className="check-name">{r.step.name}</span>
            <span className="check-text">{r.text}</span>
            <Link to={`?tab=log&step=${encodeURIComponent(r.step.key)}&attempt=${r.run.attempt}`} className="check-log" aria-label={`Log of ${r.step.name}`}>
              log
            </Link>
            {r.remarks && (
              <div className="check-remarks">
                <Markdown text={r.remarks} />
              </div>
            )}
          </li>
        ))}
      </ul>
    </Card>
  )
}

function Screenshots({ taskId, items, steps }: { taskId: number; items: Artifact[]; steps: StepDetail[] }) {
  const [open, setOpen] = useState<number | null>(null)
  if (items.length === 0) return null
  // by step when more than one step has pictures, in the order of the pipeline
  const order = steps.map((s) => s.key)
  const keys = [...new Set(items.map((a) => a.step_key))].sort((x, y) => order.indexOf(x) - order.indexOf(y))
  const grouped = keys.length > 1
  const flat = grouped ? keys.flatMap((k) => items.filter((a) => a.step_key === k)) : items
  const cur = open !== null ? flat[open] : undefined
  const button = (a: Artifact) => (
    <li key={a.id}>
      <button type="button" className="shot" onClick={() => setOpen(flat.indexOf(a))}>
        <img src={artifactUrl(taskId, a.id)} alt={a.name} loading="lazy" />
        <span>{a.name}</span>
      </button>
    </li>
  )
  return (
    <Card>
      <CardHeader title={`Screenshots (${items.length})`} help="task.screenshots" note="Secrets are not hidden in pictures." />
      {grouped ? (
        keys.map((k) => (
          <section key={k} className="shots-group" aria-label={`Screenshots of ${steps.find((s) => s.key === k)?.name ?? k}`}>
            <h3 className="shots-title">{steps.find((s) => s.key === k)?.name ?? k}</h3>
            <ul className="shots">{items.filter((a) => a.step_key === k).map(button)}</ul>
          </section>
        ))
      ) : (
        <ul className="shots">{items.map(button)}</ul>
      )}
      {cur && open !== null && (
        <PictureViewer
          name={cur.name}
          src={artifactUrl(taskId, cur.id)}
          index={open}
          count={flat.length}
          onIndex={setOpen}
          onClose={() => setOpen(null)}
        />
      )}
    </Card>
  )
}

/** One picture over the whole window: fitted to it, or at its own size after a click. Arrow keys move between pictures. */
function PictureViewer({ name, src, index, count, onIndex, onClose }: { name: string; src: string; index: number; count: number; onIndex: (i: number) => void; onClose: () => void }) {
  const [actual, setActual] = useState(false)
  useEffect(() => setActual(false), [src])
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // at full size the arrows scroll the picture
      if (actual) return
      if (e.key === 'ArrowLeft' && index > 0) onIndex(index - 1)
      if (e.key === 'ArrowRight' && index < count - 1) onIndex(index + 1)
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [actual, index, count, onIndex])
  return (
    <Dialog
      title={name}
      onClose={onClose}
      full
      extra={
        <a href={src} target="_blank" rel="noreferrer">
          Open in a new tab
        </a>
      }
    >
      <div className="picture">
        <div className={actual ? 'picture-view is-actual' : 'picture-view'}>
          <button type="button" className="picture-zoom" onClick={() => setActual(!actual)} aria-label={actual ? 'Fit to the window' : 'Show at full size'}>
            <img src={src} alt={name} />
          </button>
        </div>
        {count > 1 && (
          <div className="row-end">
            <Button disabled={index === 0} onClick={() => onIndex(index - 1)} aria-label="Previous screenshot">
              <ChevronLeft size={16} aria-hidden="true" /> Previous
            </Button>
            <Button disabled={index >= count - 1} onClick={() => onIndex(index + 1)} aria-label="Next screenshot">
              Next <ChevronRight size={16} aria-hidden="true" />
            </Button>
          </div>
        )}
      </div>
    </Dialog>
  )
}

function CodeChanges({ task }: { task: TaskDetail }) {
  const [opened, setOpened] = useState(false)
  const has = task.additions > 0 || task.deletions > 0 || !!task.patch_sha256
  if (!has) return null
  return (
    <details className="fold code-fold" onToggle={(e) => e.currentTarget.open && setOpened(true)}>
      <summary>
        Code changes
        <span className="diff-counts">
          <span className="add">+{task.additions}</span>
          <span className="del">{'\u2212'}{task.deletions}</span>
        </span>
      </summary>
      {opened && <DiffView taskId={task.id} testsChanged={false} />}
    </details>
  )
}

/** Nothing was changed: the text is the result, so all of it is open. */
const textOnly = (task: TaskDetail) => !task.patch_sha256 && task.additions === 0 && task.deletions === 0

const stepTitle = (task: TaskDetail, r: Report) => task.steps.find((s) => s.key === r.step_key)?.name ?? r.step_key

function ReportBody({ r, open }: { r: Report; open: boolean }) {
  const fromFile = r.source === 'file'
  return (
    <div className="report">
      {!fromFile && <p className="muted report-note">The agent did not write a report. This is its last message.</p>}
      {fromFile && <h3 className="report-title">{r.title}</h3>}
      <Markdown text={r.body} />
      {r.details.trim() && (
        <details className="fold" open={open || undefined}>
          <summary>Details</summary>
          <Markdown text={r.details} />
        </details>
      )}
    </div>
  )
}

function ReportCard({ task }: { task: TaskDetail }) {
  const r = task.report
  // an agent step that stopped to ask: its interim notes are not a report, and coding has not started
  const asking = task.question !== null || task.questions.length > 0 || task.actions.includes('answer')
  if (asking && (!r || r.source !== 'file')) return null
  const ranAgent = task.steps.some((s) => (s.type === 'agent' || s.type === 'plan') && s.runs.length > 0)
  if (!r) {
    if (!ranAgent) return null
    const live = task.status === 'running' || task.status === 'queued'
    return (
      <Card>
        <CardHeader title="What was done" />
        <p className="pad muted">{live ? 'The report appears when the agent finishes its step.' : 'The agent did not write a report.'}</p>
      </Card>
    )
  }
  return (
    <Card>
      <CardHeader title={textOnly(task) ? 'Report' : 'What was done'} help="task.report" note={`${stepTitle(task, r)}, attempt ${r.attempt}`} />
      <ReportBody r={r} open={textOnly(task)} />
    </Card>
  )
}

function PlanBody({ plan }: { plan: Report }) {
  return (
    <div className="report">
      {plan.source === 'file' && plan.title && <h3 className="report-title">{plan.title}</h3>}
      <Markdown text={plan.body} />
      {plan.details.trim() && <Markdown text={plan.details} />}
    </div>
  )
}

/** What the agents of the steps before the last one wrote. */
function EarlierReports({ task }: { task: TaskDetail }) {
  if (task.earlier_reports.length === 0) return null
  return (
    <details className="fold">
      <summary>
        Reports of earlier steps <span className="muted">{task.earlier_reports.length}</span>
      </summary>
      <ul className="earlier-reports">
        {task.earlier_reports.map((r) => (
          <li key={r.step_key}>
            <details className="fold fold-flat">
              <summary>
                {stepTitle(task, r)} <span className="muted">{r.title}</span>
              </summary>
              <ReportBody r={r} open={false} />
            </details>
          </li>
        ))}
      </ul>
    </details>
  )
}

/** Only checks ran: the newest verdict with its remarks is the result of the task. */
export function newestVerdict(task: Pick<TaskDetail, 'steps' | 'report' | 'plan'>): { step: StepDetail; review: Review } | null {
  if (task.report || task.plan || task.steps.some((s) => (s.type === 'agent' || s.type === 'plan') && s.runs.length > 0)) return null
  for (const step of [...task.steps].reverse()) {
    const review = step.runs[step.runs.length - 1]?.review
    if (review) return { step, review }
  }
  return null
}

function VerdictCard({ step, review }: { step: StepDetail; review: Review }) {
  const ok = review.verdict === 'ok'
  return (
    <Card>
      <CardHeader title={step.name} note={<StatusMarker label={ok ? 'Passed' : 'Found problems'} tone={ok ? 'success' : 'warning'} />} />
      <div className="report">{review.remarks.trim() ? <Markdown text={review.remarks} /> : <p className="muted">There are no remarks.</p>}</div>
    </Card>
  )
}

/** Suggestions can be decided once the task is completed or waits for approval (the server refuses earlier). */
export function canDecide(t: Pick<TaskDetail, 'status' | 'human_reason'>): boolean {
  return t.status === 'completed' || (t.status === 'needs_human' && t.human_reason === 'approval')
}

/** The first tab: what was done, what the farm measured, screenshots, then the code. */
export function ResultTab({ task }: { task: TaskDetail }) {
  const nothing =
    !task.tests_changed &&
    !task.report &&
    !task.plan &&
    task.proposals.length === 0 &&
    task.artifacts.length === 0 &&
    task.additions === 0 &&
    task.deletions === 0 &&
    !task.patch_sha256 &&
    checkRows(task).length === 0 &&
    !task.steps.some((s) => (s.type === 'agent' || s.type === 'plan') && s.runs.length > 0)
  if (nothing) return <p className="muted">No result yet.</p>
  const verdict = newestVerdict(task)
  // nothing but the plan so far: it is what you approve, so it is open
  const planFirst = task.plan !== null && !task.report && !task.steps.some((s) => s.type === 'agent' && s.runs.length > 0)
  return (
    <div className="result">
      {task.tests_changed && (
        <Notice tone="warning" title="Tests were changed">
          Passing checks may mean the tests were edited to pass. Look at the changed tests under Code changes.
        </Notice>
      )}
      {verdict && <VerdictCard step={verdict.step} review={verdict.review} />}
      {planFirst ? (
        <Card>
          <CardHeader title="The plan" help="task.report" />
          <PlanBody plan={task.plan!} />
        </Card>
      ) : (
        <ReportCard task={task} />
      )}
      <EarlierReports task={task} />
      {task.plan && !planFirst && (
        <details className="fold">
          <summary>The plan</summary>
          <PlanBody plan={task.plan} />
        </details>
      )}
      {task.proposals.length > 0 && <Suggestions items={task.proposals} projectId={task.project.id} canDecide={canDecide(task)} />}
      <Checks task={task} verdict={verdict?.step.key ?? ''} />
      <Screenshots taskId={task.id} items={task.artifacts} steps={task.steps} />
      <CodeChanges task={task} />
    </div>
  )
}
