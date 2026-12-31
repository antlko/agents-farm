import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { ChevronLeft, ChevronRight, Search } from 'lucide-react'
import type { Project, TaskListQuery, TaskRow, Worker } from '../api/types'
import { useTasks } from '../api/hooks'
import { Button, Card, CardHeader, Empty, ErrorState, HelpTip, Loading, LinkButton, ProjectMarker, Segments, StatusMarker } from '../ui'
import { rowAction, STATUS_FILTERS, taskStatus } from '../lib/status'
import { ago, duration, fullDateTime, relativeTime } from '../lib/format'
import { useNow } from '../lib/useNow'

export type StatusKey = (typeof STATUS_FILTERS)[number]['key']
export interface TaskFilters {
  status: StatusKey
  projectId: number | 0
  workerId: number | 0
  q: string
  sort: 'newest' | 'oldest'
}
export const NO_FILTERS: TaskFilters = { status: 'all', projectId: 0, workerId: 0, q: '', sort: 'newest' }
const PAGE = 10
const PROJECT_PAGE = 20

/** `page` counts from 0 */
export function toQuery(f: TaskFilters, size: number, page = 0): TaskListQuery {
  const q: TaskListQuery = { sort: f.sort, limit: size, offset: page * size }
  if (f.status !== 'all') q.status = f.status
  if (f.projectId) q.project_id = f.projectId
  if (f.workerId) q.worker_id = f.workerId
  if (f.q) q.q = f.q
  return q
}

interface Props {
  filters: TaskFilters
  setFilters: (f: TaskFilters) => void
  projects: Project[]
  workers: Worker[]
  now: Date
  hasProjects: boolean
  /** a project's own page: no project filter or column, 20 rows on a page, and "New task" keeps the project */
  inProject?: number
  /** under the table, for example a link to the whole list */
  footer?: ReactNode
}

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

/** The time the agents worked, which goes on ticking while the task runs: what the server said plus the time since it said it. */
export function WorkTime({ task, receivedAt }: { task: TaskRow; receivedAt: number }) {
  const running = task.status === 'running'
  const now = useNow(running ? 1000 : 3_600_000)
  const secs = task.run_time_s + (running && receivedAt > 0 ? Math.max(0, (now.getTime() - receivedAt) / 1000) : 0)
  if (!running && task.run_time_s <= 0) return null
  return <span className="sub work-time">worked {duration(secs) || '0 s'}</span>
}

export function TasksCard({ filters, setFilters, projects, workers, now, hasProjects, inProject, footer }: Props) {
  const nav = useNavigate()
  const size = inProject ? PROJECT_PAGE : PAGE
  // the page belongs to the filters it was opened with: other filters start at the first one
  const filterKey = JSON.stringify(filters)
  const [at, setAt] = useState({ key: filterKey, page: 0 })
  if (at.key !== filterKey) setAt({ key: filterKey, page: 0 })
  const page = at.key === filterKey ? at.page : 0
  const [search, setSearch] = useState(filters.q)
  const debounced = useDebounced(search, 250)
  const [focus, setFocus] = useState(-1)
  const tbody = useRef<HTMLTableSectionElement>(null)

  // the search box and the filter state stay in step (Clear filters resets both)
  useEffect(() => setSearch(filters.q), [filters.q])
  useEffect(() => {
    if (debounced !== filters.q) setFilters({ ...filters, q: debounced })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [debounced])

  const query = useTasks(toQuery(filters, size, page))
  const items = useMemo(() => query.data?.items ?? [], [query.data])

  const total = query.data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / size))
  const goTo = (n: number) => {
    setAt({ key: filterKey, page: n })
    setFocus(-1)
  }
  function turn(n: number) {
    goTo(n)
    // the next page is read from its top
    const card = tbody.current?.closest('.card')
    if (card && card.getBoundingClientRect().top < 0) card.scrollIntoView?.({ block: 'start' })
  }
  // tasks left the list while its last page was open
  const beyond = !!query.data && !query.isPlaceholderData && page > pages - 1
  useEffect(() => {
    if (beyond) goTo(pages - 1)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [beyond, pages])

  // J / K / Enter
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      const t = e.target as HTMLElement
      if (t.closest('input,textarea,select,[contenteditable],[role="dialog"]') || e.metaKey || e.ctrlKey || e.altKey) return
      if (e.key === 'j' || e.key === 'k') {
        setFocus((i) => Math.min(Math.max(i + (e.key === 'j' ? 1 : -1), 0), Math.max(items.length - 1, 0)))
      } else if (e.key === 'Enter' && focus >= 0 && items[focus]) {
        if (t.closest('a,button')) return
        nav(`/tasks/${items[focus]!.id}`)
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [items, focus, nav])
  useEffect(() => {
    tbody.current?.querySelector('tr.row-focus')?.scrollIntoView?.({ block: 'nearest' })
  }, [focus])

  const counts = query.data?.status_counts
  const filtered = filters.status !== 'all' || (!inProject && filters.projectId) || filters.workerId || filters.q

  return (
    <Card className="tasks-card">
      <CardHeader title="Tasks" help="tasks.keys" />
      <div className="toolbar">
        <label className="search">
          <Search size={15} aria-hidden="true" />
          <input type="search" placeholder="Search tasks" aria-label="Search tasks" value={search} onChange={(e) => setSearch(e.target.value)} />
        </label>
        {!inProject && (
          <select aria-label="Project" value={filters.projectId} onChange={(e) => setFilters({ ...filters, projectId: Number(e.target.value) })}>
            <option value={0}>All projects</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        )}
        <select aria-label="Worker" value={filters.workerId} onChange={(e) => setFilters({ ...filters, workerId: Number(e.target.value) })}>
          <option value={0}>All workers</option>
          {workers.map((w) => (
            <option key={w.id} value={w.id}>
              {w.name}
            </option>
          ))}
        </select>
        <select aria-label="Sort" value={filters.sort} onChange={(e) => setFilters({ ...filters, sort: e.target.value as 'newest' | 'oldest' })}>
          <option value="newest">Newest first</option>
          <option value="oldest">Oldest first</option>
        </select>
      </div>
      <div className="chips" role="group" aria-label="Status">
        {STATUS_FILTERS.map((c) => (
          <button key={c.key} type="button" className="chip" aria-pressed={filters.status === c.key} onClick={() => setFilters({ ...filters, status: c.key })}>
            {c.label}
            {counts && <span className="chip-count">{counts[c.key]}</span>}
          </button>
        ))}
      </div>

      {query.isPending || beyond ? (
        <Loading label="Loading tasks..." />
      ) : query.isError ? (
        <ErrorState error={query.error} onRetry={() => void query.refetch()} />
      ) : items.length === 0 ? (
        filtered ? (
          <Empty title="No tasks match these filters." action={<Button onClick={() => { setSearch(''); setFilters({ ...NO_FILTERS, projectId: inProject ?? 0 }) }}>Clear filters</Button>} />
        ) : hasProjects ? (
          <Empty title="No tasks yet" action={<LinkButton to={inProject ? `/tasks/new?project=${inProject}` : '/tasks/new'} variant="primary">New task</LinkButton>}>
            Describe a change, pick a repository, and an agent will work on it.
          </Empty>
        ) : (
          <Empty title="No tasks yet" action={<LinkButton to="/projects/new" variant="primary">New project</LinkButton>}>
            Create a project first: it tells the farm which repositories to work in.
          </Empty>
        )
      ) : (
        <>
          <div className="table-scroll">
            <table className="table tasks-table">
              <thead>
                <tr>
                  <th>Task</th>
                  {!inProject && <th>Project</th>}
                  <th>Status</th>
                  <th>Pipeline</th>
                  <th>Changes</th>
                  <th>Worker</th>
                  <th>
                    <span className="th-help">
                      Started <HelpTip id="tasks.started" />
                    </span>
                  </th>
                  <th>Updated</th>
                  <th>
                    <span className="visually-hidden">Action</span>
                  </th>
                </tr>
              </thead>
              <tbody ref={tbody}>
                {items.map((t, i) => {
                  const st = taskStatus(t)
                  const act = rowAction(t)
                  return (
                    <tr key={t.id} className={focus === i ? 'row-focus' : ''}>
                      <td className="cell-task">
                        <Link to={`/tasks/${t.id}`} className="task-title">
                          {t.title}
                        </Link>
                        <span className="sub">{t.subtitle}</span>
                      </td>
                      {!inProject && (
                        <td data-label="Project">
                          <ProjectMarker name={t.project.name} color={t.project.color} />
                        </td>
                      )}
                      <td data-label="Status">
                        <StatusMarker label={st.label} tone={st.tone} />
                      </td>
                      <td data-label="Pipeline" className="cell-pipeline">
                        <span className="stage">{t.stage_label}</span>
                        <Segments segments={t.segments} />
                      </td>
                      <td data-label="Changes" className="cell-changes">
                        {t.additions > 0 && <span className="add">+{t.additions}</span>}
                        {t.deletions > 0 && <span className="del">{'\u2212'}{t.deletions}</span>}
                      </td>
                      <td data-label="Worker">{t.worker?.name ?? <span className="muted">None yet</span>}</td>
                      <td data-label="Started" className="cell-started">
                        {t.started_at ? (
                          <>
                            <span title={fullDateTime(t.started_at)}>{ago(t.started_at, now)}</span>
                            <WorkTime task={t} receivedAt={query.dataUpdatedAt} />
                          </>
                        ) : (
                          <span className="muted">Not started</span>
                        )}
                      </td>
                      <td data-label="Updated" className="muted">
                        {relativeTime(t.updated_at, now)}
                      </td>
                      <td className="cell-action">
                        {act.external ? (
                          <a className="btn btn-secondary btn-small" href={act.to} target="_blank" rel="noreferrer">
                            {act.label}
                          </a>
                        ) : (
                          <Link className="btn btn-secondary btn-small" to={act.to}>
                            {act.label}
                          </Link>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
          {total > size && (
            <nav className="pager" aria-label="Pages of tasks">
              <span className="muted" role="status">
                {page * size + 1}-{Math.min((page + 1) * size, total)} of {total}
              </span>
              <span className="row-gap">
                <Button small disabled={page === 0} onClick={() => turn(page - 1)}>
                  <ChevronLeft size={16} aria-hidden="true" /> Previous
                </Button>
                <Button small disabled={page >= pages - 1} onClick={() => turn(page + 1)}>
                  Next <ChevronRight size={16} aria-hidden="true" />
                </Button>
              </span>
            </nav>
          )}
        </>
      )}
      {footer && <div className="card-footer">{footer}</div>}
    </Card>
  )
}
