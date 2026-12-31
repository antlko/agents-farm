import { useEffect, useRef } from 'react'
import { Link, useParams, useSearchParams } from 'react-router'
import { ArrowLeft, Download, ExternalLink } from 'lucide-react'
import { ApiError, errorText } from '../api/client'
import { useActions, useDownloadPatch, useTask, useTryAgain } from '../api/hooks'
import type { TaskDetail } from '../api/types'
import { Button, CopyCommand, Empty, ErrorState, LinkButton, Loading, Notice, ProjectMarker, StatusMarker } from '../ui'
import { failureHint, taskStatus } from '../lib/status'
import { ago } from '../lib/format'
import { TaskActions } from '../components/TaskActions'
import { LogView } from '../components/LogView'
import { PRTextCard, type PRTextHandle } from '../components/PRTextCard'
import { QuestionCard } from '../components/QuestionCard'
import { ResultTab } from '../components/ResultTab'
import { Tracker } from '../components/Tracker'
import { TaskDetails } from '../components/TaskDetails'
import { useNow } from '../lib/useNow'
import { setPageTitle } from '../lib/title'

type Tab = 'result' | 'log' | 'details'
const TABS: { key: Tab; label: string }[] = [
  { key: 'details', label: 'Details' },
  { key: 'result', label: 'Result' },
  { key: 'log', label: 'Log' },
]

const NOT_PUSHED = 'Changes ready, not pushed'

/** The reason a task waits. A web address in brackets, such as the provider's usage page, becomes a link. */
export function QueueReason({ text }: { text: string }) {
  const m = /^(.*?)\s*\((https:\/\/[^\s)]+)\)(.*)$/s.exec(text)
  if (!m) return <>{text}</>
  return (
    <>
      {m[1]}:{' '}
      <a href={m[2]} target="_blank" rel="noreferrer">
        {m[2]} <ExternalLink size={12} aria-hidden="true" />
      </a>
      {m[3]}
    </>
  )
}

/** Whether a queue text is about a usage limit (the farm writes "reached its ... limit"). */
export const waitsForUsageLimit = (text: string | null): boolean => !!text && /reached its [^.]*limit\./.test(text)

/** "Try again now": the workers forget the limit they hold and try the step again, for instance after usage credits were turned on. */
function TryAgain({ id }: { id: number }) {
  const m = useTryAgain(id)
  const err = m.error instanceof ApiError ? m.error.message : m.isError ? 'Could not send the request. Try again.' : null
  return (
    <div className="stack">
      <div className="row-gap">
        <Button small busy={m.isPending} onClick={() => m.mutate()}>
          Try again now
        </Button>
      </div>
      {m.data && m.data.asked.length > 0 && <p className="muted">Told {m.data.asked.join(', ')} to try again.</p>}
      {m.data && m.data.need_update.length > 0 && <p className="muted">Update farm-node on {m.data.need_update.join(', ')} first: it cannot be told, and waits for the reset.</p>}
      {err && (
        <p className="field-error" role="alert">
          {err}
        </p>
      )}
    </div>
  )
}

/** The one-line summary under the title, unless a callout below already says the same thing. */
export function visibleSubtitle(t: Pick<TaskDetail, 'subtitle' | 'question' | 'queue_reason' | 'failure_message' | 'branch' | 'pr_url' | 'status'> & { action?: string }): string {
  let s = (t.subtitle ?? '').trim()
  if (!s) return ''
  // a project function only reads: it never writes code
  if (t.action && /^Agent is writing code$| is working$/.test(s)) s = 'Agent is reading the project'
  // the callout "The changes are ready" says it
  if (s === NOT_PUSHED && t.status === 'completed' && !t.branch && !t.pr_url) return ''
  const shown = [t.question, t.queue_reason, t.failure_message, t.status === 'completed' && t.branch && !t.pr_url ? 'Branch pushed' : null, t.status === 'completed' && t.pr_url ? 'Done' : null]
  const lower = s.toLowerCase()
  const dup = shown.some((x) => {
    const y = (x ?? '').trim().toLowerCase()
    return y !== '' && (y.includes(lower) || lower.includes(y))
  })
  return dup ? '' : s
}

export function defaultTab(t: Pick<TaskDetail, 'status' | 'human_reason'> & Partial<Pick<TaskDetail, 'steps'>>): Tab {
  if (t.status === 'running' || t.status === 'failed') return 'log'
  if (t.status === 'queued' && !t.steps?.some((s) => s.runs.length > 0)) return 'details' // nothing has run, so there is no result yet
  return 'result'
}

/** `?tab=diff` is the old name of the Result tab. */
export function tabOf(requested: string | null, t: Pick<TaskDetail, 'status' | 'human_reason'> & Partial<Pick<TaskDetail, 'steps'>>): Tab {
  if (requested === 'diff') return 'result'
  return TABS.find((x) => x.key === requested)?.key ?? defaultTab(t)
}

/** The mark of a project function's task ("Set up project"); a normal task has none. */
function ActionMark({ task }: { task: TaskDetail }) {
  const actions = useActions(task.project.id)
  if (!task.action) return null
  const a = actions.data?.find((x) => x.id === task.action)
  return <span className="tag action-mark">{a?.title ?? task.title}</span>
}

/** The task changed files and its pipeline has no pull request: the patch is the result. */
function ChangesReady({ task }: { task: TaskDetail }) {
  const m = useDownloadPatch(task.id)
  return (
    <Notice tone="success" title="The changes are ready" role="status">
      <p>
        This pipeline has no pull request. The changes were made on <code>{task.repository.base_branch}</code>
        {task.base_sha && (
          <>
            {' '}at <code>{task.base_sha.slice(0, 7)}</code>
          </>
        )}
        . Download the patch and apply it with:
      </p>
      <CopyCommand command={`git apply --3way task-${task.id}.patch`} />
      <div className="notice-action">
        <Button busy={m.isPending} onClick={() => m.mutate()}>
          <Download size={14} aria-hidden="true" /> Download patch
        </Button>
      </div>
      {m.isError && (
        <p className="field-error" role="alert">
          {errorText(m.error)}
        </p>
      )}
    </Notice>
  )
}

function Callouts({ task }: { task: TaskDetail }) {
  if (task.status === 'needs_human' && task.human_reason === 'worker_lost')
    return (
      <Notice tone="warning" title="The worker went away while this step was running" role="status">
        <b>Keep waiting</b> continues when the worker comes back. <b>Retry on another worker</b> starts the step again on another worker. What the lost worker did is not kept. Check the worker on its{' '}
        {task.worker ? <Link to={`/workers/${task.worker.id}`}>page</Link> : 'page'}.
      </Notice>
    )
  if (task.status === 'failed' && task.failure_code === 'blocked' && task.questions.length > 0)
    // the question card above already shows what the agent asked
    return (
      <Notice tone="error" title="The task is blocked" role="status">
        {failureHint(task.failure_code)}
      </Notice>
    )
  if (task.status === 'failed')
    return (
      <Notice tone="error" title={task.failure_message ?? 'The task failed'} role="status">
        {failureHint(task.failure_code)}
      </Notice>
    )
  if (task.status === 'queued' && task.queue_reason)
    return (
      <Notice tone="neutral" title="Waiting in the queue" role="status">
        <QueueReason text={task.queue_reason} />
        {waitsForUsageLimit(task.queue_reason) && <TryAgain id={task.id} />}
      </Notice>
    )
  if (task.status === 'completed' && task.pr_url)
    return (
      <Notice tone="success" title="Done" role="status">
        <a href={task.pr_url} target="_blank" rel="noreferrer">
          Open the pull request <ExternalLink size={12} aria-hidden="true" />
        </a>
      </Notice>
    )
  if (task.status === 'completed' && task.branch)
    return (
      <Notice tone="success" title="Branch pushed" role="status">
        <p>
          This branch is in the repository. Open a pull request from it on your git server if you want one.
        </p>
        <CopyCommand command={task.branch} label="Copy branch name" />
      </Notice>
    )
  if (task.status === 'completed' && !task.action && task.patch_sha256) return <ChangesReady task={task} />
  return null
}

export function TaskPage() {
  const id = Number(useParams().id)
  const [params, setParams] = useSearchParams()
  const q = useTask(id)
  const now = useNow()
  const prText = useRef<PRTextHandle>(null)

  useEffect(() => {
    if (q.data) setPageTitle(`#${q.data.id} ${q.data.title}`)
  }, [q.data])
  useEffect(() => () => setPageTitle(null), [])

  if (!Number.isFinite(id)) return <Empty title="This task does not exist" action={<LinkButton to="/">Back to the Control room</LinkButton>} />
  if (q.isPending) return <Loading label="Loading the task..." />
  if (q.isError) {
    if (q.error instanceof ApiError && q.error.status === 404)
      return <Empty title="This task does not exist" action={<LinkButton to="/">Back to the Control room</LinkButton>}>It may have been removed. Check the number in the address.</Empty>
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  }
  const t = q.data
  const st = taskStatus(t)
  const subtitle = visibleSubtitle(t)
  const tab = tabOf(params.get('tab'), t)
  const attemptParam = Number(params.get('attempt'))
  const openLog = (step: string, attempt: number | null) => {
    const next: Record<string, string> = { tab: 'log', step }
    if (attempt !== null) next.attempt = String(attempt)
    setParams(next)
  }

  return (
    <div className="task-page">
      <Link to="/" className="back-link">
        <ArrowLeft size={14} aria-hidden="true" /> Control room
      </Link>
      <header className="task-head">
        <div className="task-head-main">
          <h1>
            <span className="task-no">#{t.id}</span> {t.title}
          </h1>
          <div className="task-meta">
            <ActionMark task={t} />
            <StatusMarker label={st.label} tone={st.tone} />
            <ProjectMarker name={t.project.name} color={t.project.color} />
            <span className="muted">
              {t.repository.name}, from {t.repository.base_branch}
            </span>
            {t.worker && (
              <span className="muted">
                on <Link to={`/workers/${t.worker.id}`}>{t.worker.name}</Link>
              </span>
            )}
            <span className="muted">updated {ago(t.updated_at, now)}</span>
            {subtitle && <span className="muted task-sub">{subtitle}</span>}
          </div>
        </div>
        <TaskActions task={t} beforeApprove={() => (prText.current?.dirty() ? prText.current.save() : Promise.resolve(true))} />
      </header>

      {(t.actions.includes('answer') || (t.failure_code === 'blocked' && t.questions.length > 0)) && <QuestionCard task={t} />}
      <Callouts task={t} />
      <PRTextCard task={t} handleRef={prText} />
      <Tracker task={t} selected={tab === 'log' ? params.get('step') : null} onOpenLog={(key) => openLog(key, null)} onOpenResult={() => setParams({ tab: 'result' })} />
      <p className="visually-hidden" role="status">
        {t.stage_label}
      </p>

      <div role="tablist" aria-label="Task sections" className="tabs">
        {TABS.map((x) => (
          <button
            key={x.key}
            role="tab"
            type="button"
            aria-selected={tab === x.key}
            className={`tab${tab === x.key ? ' tab-active' : ''}`}
            onClick={() => setParams({ tab: x.key }, { replace: true })}
          >
            {x.label}
          </button>
        ))}
      </div>
      <div role="tabpanel">
        {tab === 'result' && <ResultTab task={t} />}
        {tab === 'log' && (
          <LogView task={t} step={params.get('step')} attempt={Number.isInteger(attemptParam) && attemptParam > 0 ? attemptParam : null} onSelect={(step, attempt) => openLog(step, attempt)} />
        )}
        {tab === 'details' && <TaskDetails task={t} />}
      </div>
    </div>
  )
}
