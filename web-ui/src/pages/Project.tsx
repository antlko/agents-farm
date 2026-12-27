import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate, useParams } from 'react-router'
import { ApiError } from '../api/client'
import { useProject } from '../api/hooks'
import { Button, Dialog, Empty, ErrorState, LinkButton, Loading, PageTitle, ProjectMarker } from '../ui'

type SetUnsaved = (key: string, dirty: boolean) => void
const UnsavedContext = createContext<SetUnsaved>(() => {})

/**
 * Tells the project page that a tab holds text that is not saved. While any does, a click on a link anywhere asks
 * "Leave without saving?" first, and closing the tab asks too. (The app uses a plain router, so the browser's own
 * Back button cannot be intercepted.)
 */
export function useUnsaved(key: string, dirty: boolean) {
  const set = useContext(UnsavedContext)
  useEffect(() => {
    set(key, dirty)
    return () => set(key, false)
  }, [key, dirty, set])
}

function useLeaveGuard() {
  const nav = useNavigate()
  const here = useLocation()
  const keys = useRef(new Set<string>())
  const [any, setAny] = useState(false)
  const [leaving, setLeaving] = useState<string | null>(null)
  const set = useCallback<SetUnsaved>((key, dirty) => {
    if (dirty) keys.current.add(key)
    else keys.current.delete(key)
    setAny(keys.current.size > 0)
  }, [])
  const current = here.pathname + here.search
  useEffect(() => {
    if (!any) return
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
      const a = (e.target as HTMLElement | null)?.closest?.('a[href]') as HTMLAnchorElement | null
      if (!a || a.target === '_blank' || a.hasAttribute('download')) return
      const url = new URL(a.href, window.location.href)
      if (url.origin !== window.location.origin) return
      const to = url.pathname + url.search + url.hash
      if (url.pathname + url.search === current) return // the skip link and other jumps inside the page
      e.preventDefault()
      e.stopPropagation()
      setLeaving(to)
    }
    const onUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = ''
    }
    document.addEventListener('click', onClick, true)
    window.addEventListener('beforeunload', onUnload)
    return () => {
      document.removeEventListener('click', onClick, true)
      window.removeEventListener('beforeunload', onUnload)
    }
  }, [any, current])
  const dialog = leaving !== null && (
    <Dialog title="Leave without saving?" onClose={() => setLeaving(null)}>
      <div className="stack">
        <p>You changed some text on this page and did not save it. If you leave now, the changes are lost.</p>
        <div className="row-end">
          <Button onClick={() => setLeaving(null)}>Stay</Button>
          <Button
            variant="primary"
            onClick={() => {
              const to = leaving
              keys.current.clear()
              setAny(false)
              setLeaving(null)
              nav(to)
            }}
          >
            Leave without saving
          </Button>
        </div>
      </div>
    </Dialog>
  )
  return { set, dialog }
}

/**
 * The shell of a project's page (spec 8.2): name, colour, active tasks, New task and the five tabs. The tab's
 * content comes through the outlet. `/projects/:id` is Overview; `memory`, `agents`, `agents/:name`, `skills`
 * and `settings` are the other tabs (the Agents tab is contract U1's page).
 */
export function ProjectPage() {
  const id = Number(useParams().id)
  const q = useProject(id)
  const guard = useLeaveGuard()
  if (!Number.isFinite(id)) return <Empty title="This project does not exist" action={<LinkButton to="/projects">All projects</LinkButton>} />
  if (q.isPending) return <Loading label="Loading the project..." />
  if (q.isError) {
    if (q.error instanceof ApiError && q.error.status === 404)
      return <Empty title="This project does not exist" action={<LinkButton to="/projects">All projects</LinkButton>}>It may have been archived.</Empty>
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  }
  const p = q.data
  const base = `/projects/${p.id}`
  const tabs: { to: string; label: string; end?: boolean; count?: number }[] = [
    { to: base, label: 'Overview', end: true },
    { to: `${base}/memory`, label: 'Memory', count: p.open_proposals },
    { to: `${base}/agents`, label: 'Agents' },
    { to: `${base}/skills`, label: 'Skills' },
    { to: `${base}/settings`, label: 'Settings' },
  ]
  return (
    <div className="project-page">
      <PageTitle title={p.name} sub={<ProjectMarker name={`${p.active_tasks} active ${p.active_tasks === 1 ? 'task' : 'tasks'}`} color={p.color} />}>
        <LinkButton to={`/tasks/new?project=${p.id}`} variant="primary">
          New task
        </LinkButton>
      </PageTitle>
      <nav className="tabs project-tabs" aria-label="Project">
        {tabs.map((t) => (
          <NavLink key={t.to} to={t.to} end={t.end} className={({ isActive }) => `tab${isActive ? ' tab-active' : ''}`}>
            {t.label}
            {t.count ? (
              <>
                <span className="tab-count" aria-hidden="true">{t.count}</span>
                <span className="visually-hidden"> ({t.count} {t.count === 1 ? 'suggestion' : 'suggestions'})</span>
              </>
            ) : null}
          </NavLink>
        ))}
      </nav>
      <div className="project-body">
        <UnsavedContext.Provider value={guard.set}>
          <Outlet />
        </UnsavedContext.Provider>
      </div>
      {guard.dialog}
    </div>
  )
}
