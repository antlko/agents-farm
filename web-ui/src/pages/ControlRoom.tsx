import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { AlertCircle, BellRing, CirclePlay, Clock, Eye } from 'lucide-react'
import { useLlmNodes, useOverview, useProjects, useTasks, useWorkers } from '../api/hooks'
import type { Alert, Counter, TaskStatus } from '../api/types'
import { Button, ErrorState, LinkButton, Loading, PageTitle, Sparkline } from '../ui'
import type { Tone } from '../lib/status'
import { ago, duration, secondsSince } from '../lib/format'
import { useNow } from '../lib/useNow'
import { useConnectWorker } from '../app/ConnectWorker'
import { GettingStarted } from '../components/GettingStarted'
import { WorkersCard } from '../components/WorkersCard'
import { LlmNodesCard } from '../components/LlmNodesCard'
import { NO_FILTERS, TasksCard, type StatusKey, type TaskFilters } from '../components/TasksCard'

interface CounterDef {
  key: 'needs_human' | 'failed' | 'running' | 'queued'
  label: string
  tone: Tone
  icon: typeof Eye
  sub: (c: Counter, now: Date) => string
}

export const COUNTERS: CounterDef[] = [
  {
    key: 'needs_human',
    label: 'Needs you',
    tone: 'warning',
    icon: Eye,
    sub: (c, now) => (c.count > 0 && c.since ? `Oldest ${ago(c.since, now).replace(/ ago$/, '')}` : 'Nothing needs you'),
  },
  {
    key: 'failed',
    label: 'Failed',
    tone: 'error',
    icon: AlertCircle,
    sub: (c, now) => (c.count > 0 && c.since ? `Latest ${ago(c.since, now)}` : 'No failures'),
  },
  {
    key: 'running',
    label: 'Running',
    tone: 'primary',
    icon: CirclePlay,
    sub: (c, now) => (c.count > 0 && c.since ? `Longest ${duration(secondsSince(c.since, now))}` : 'Nothing running'),
  },
  {
    key: 'queued',
    label: 'Queued',
    tone: 'neutral',
    icon: Clock,
    sub: (c) => (c.count > 0 ? 'Waiting for a worker' : 'The queue is empty'),
  },
]

/** The fifth tile is a link, not a filter: the alerts have a page of their own. */
function AlertsTile({ alerts: all }: { alerts: Alert[] }) {
  const alerts = all.filter((a) => !a.read)
  const n = alerts.length
  const tone: Tone = n === 0 ? 'neutral' : alerts.some((a) => a.severity === 'error') ? 'error' : 'warning'
  return (
    <Link to="/alerts" className={`counter tone-${tone}`}>
      <span className="counter-name">
        <BellRing size={16} aria-hidden="true" />
        Alerts
      </span>
      <span className="counter-value">{n}</span>
      <span className="counter-foot">
        <span className="sub">{n === 0 ? (all.length === 0 ? 'Nothing to fix' : 'Nothing new') : n === 1 ? '1 needs action' : `${n} need action`}</span>
      </span>
    </Link>
  )
}

export function ControlRoom() {
  const now = useNow()
  const connect = useConnectWorker()
  const overview = useOverview()
  const workers = useWorkers()
  const projects = useProjects()
  const llm = useLlmNodes()
  const anyTask = useTasks({ limit: 1 })
  // a project's page links here with ?project=<id>: that is only where the filter starts
  const [params] = useSearchParams()
  const [filters, setFilters] = useState<TaskFilters>(() => ({ ...NO_FILTERS, projectId: Number(params.get('project')) || 0 }))

  const ready = overview.data && workers.data && projects.data && anyTask.data
  const failed = overview.isError ? overview : workers.isError ? workers : projects.isError ? projects : anyTask.isError ? anyTask : null

  if (failed && !ready) {
    return (
      <>
        <PageTitle title="Control room" />
        <ErrorState error={failed.error} onRetry={() => void failed.refetch()} />
      </>
    )
  }
  if (!ready) {
    return (
      <>
        <PageTitle title="Control room" />
        <Loading />
      </>
    )
  }

  const c = overview.data!.counters
  const sub =
    c.needs_human.count === 0 && c.running.count > 0
      ? `Nothing needs you. ${c.running.count} ${c.running.count === 1 ? 'task' : 'tasks'} running`
      : undefined
  const firstRunIncomplete = workers.data!.length === 0 || projects.data!.length === 0 || anyTask.data!.total === 0

  function toggle(status: TaskStatus) {
    const key = status as StatusKey
    setFilters({ ...filters, status: filters.status === key ? 'all' : key })
  }

  return (
    <>
      <PageTitle title="Control room" sub={sub}>
        <Button onClick={connect}>Connect worker</Button>
        <LinkButton to="/tasks/new" variant="primary">
          New task
        </LinkButton>
      </PageTitle>

      {firstRunIncomplete && (
        <GettingStarted state={{ workers: workers.data!.length, projects: projects.data!.length, tasks: anyTask.data!.total }} />
      )}

      <div className="counters">
        {COUNTERS.map((d) => {
          const counter = c[d.key]
          const Icon = d.icon
          const selected = filters.status === d.key
          return (
            <button key={d.key} type="button" className={`counter tone-${d.tone}`} aria-pressed={selected} onClick={() => toggle(d.key)}>
              <span className="counter-name">
                <Icon size={16} aria-hidden="true" />
                {d.label}
              </span>
              <span className="counter-value">{counter.count}</span>
              <span className="counter-foot">
                <span className="sub">{d.sub(counter, now)}</span>
                <Sparkline series={counter.series} tone={d.tone} />
              </span>
            </button>
          )
        })}
        <AlertsTile alerts={overview.data!.alerts} />
      </div>

      <WorkersCard workers={workers.data!} now={now} />

      {llm.data && llm.data.length > 0 && <LlmNodesCard nodes={llm.data} now={now} />}

      <TasksCard
        filters={filters}
        setFilters={setFilters}
        projects={projects.data!}
        workers={workers.data!}
        now={now}
        hasProjects={projects.data!.length > 0}
      />
    </>
  )
}
