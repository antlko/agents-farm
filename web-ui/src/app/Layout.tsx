import { useEffect, useRef, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router'
import { Menu, X } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api, errorText } from '../api/client'
import { keys, useOverview } from '../api/hooks'
import type { SessionResponse } from '../api/types'
import { Button, Dialog, Field, Notice } from '../ui'
import { initials } from '../lib/format'
import { setNeedsCount } from '../lib/title'
import { ConnectWorkerProvider } from './ConnectWorker'
import { useLive } from './live'

function Logo() {
  return (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="var(--header-accent)" strokeWidth="1.6" strokeLinejoin="round" aria-hidden="true">
      <path d="M12 2.5 20.5 7v10L12 21.5 3.5 17V7z" />
      <path d="M3.5 7 12 11.5 20.5 7M12 11.5v10" />
    </svg>
  )
}

function ChangePassword({ onClose }: { onClose: () => void }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const m = useMutation({ mutationFn: () => api.post('/api/account/password', { current, new: next }), onSuccess: onClose })
  const short = next.length > 0 && next.length < 10
  return (
    <Dialog title="Change password" onClose={onClose}>
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault()
          if (next.length >= 10) m.mutate()
        }}
      >
        <Field label="Current password" htmlFor="pw-cur">
          <input id="pw-cur" type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} required />
        </Field>
        <Field label="New password" htmlFor="pw-new" hint="At least 10 characters. Other sessions are signed out." error={short ? 'Use at least 10 characters.' : undefined}>
          <input id="pw-new" type="password" autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} required />
        </Field>
        {m.isError && <Notice tone="error" role="alert">{errorText(m.error)}</Notice>}
        <div className="row-end">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" busy={m.isPending} disabled={next.length < 10 || !current}>
            Change password
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

function AccountMenu({ session }: { session: SessionResponse }) {
  const [open, setOpen] = useState(false)
  const [pw, setPw] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const qc = useQueryClient()
  const nav = useNavigate()
  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false)
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('mousedown', close)
      document.removeEventListener('keydown', esc)
    }
  }, [open])
  const logout = useMutation({
    mutationFn: () => api.post('/api/logout'),
    onSettled: () => {
      qc.clear()
      void qc.invalidateQueries({ queryKey: keys.session })
      nav('/login')
    },
  })
  const name = session.user?.name || session.user?.email || ''
  return (
    <div className="account" ref={ref}>
      <button type="button" className="avatar" aria-label="Account" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        {initials(name)}
      </button>
      {open && (
        <div className="menu" role="menu">
          <div className="menu-head">
            <strong>{session.user?.name}</strong>
            <span>{session.user?.email}</span>
          </div>
          <button type="button" role="menuitem" onClick={() => { setOpen(false); setPw(true) }}>
            Change password
          </button>
          <button type="button" role="menuitem" onClick={() => logout.mutate()}>
            Sign out
          </button>
        </div>
      )}
      {pw && <ChangePassword onClose={() => setPw(false)} />}
    </div>
  )
}

export function Layout({ session }: { session: SessionResponse }) {
  const banner = useLive(true)
  const overview = useOverview()
  const needs = overview.data?.counters.needs_human.count ?? 0
  const here = useLocation().pathname
  // on a phone the same links are a list under the header, opened by a button
  const [menu, setMenu] = useState(false)
  const header = useRef<HTMLElement>(null)
  const menuButton = useRef<HTMLButtonElement>(null)
  useEffect(() => setMenu(false), [here])
  useEffect(() => {
    if (!menu) return
    const outside = (e: MouseEvent) => !header.current?.contains(e.target as Node) && setMenu(false)
    const esc = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      setMenu(false)
      menuButton.current?.focus()
    }
    document.addEventListener('mousedown', outside)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('mousedown', outside)
      document.removeEventListener('keydown', esc)
    }
  }, [menu])
  const [scrolled, setScrolled] = useState(false)
  useEffect(() => {
    const on = () => setScrolled(window.scrollY > 8)
    on()
    window.addEventListener('scroll', on, { passive: true })
    return () => window.removeEventListener('scroll', on)
  }, [])
  useEffect(() => {
    setNeedsCount(needs)
  }, [needs])
  return (
    <ConnectWorkerProvider>
      <a href="#main" className="skip-link">Skip to content</a>
      <header ref={header} className={`app-header${scrolled ? ' is-scrolled' : ''}`}>
        <div className="app-header-inner">
          <button ref={menuButton} type="button" className="nav-toggle" aria-label="Menu" aria-expanded={menu} aria-controls="main-nav" onClick={() => setMenu(!menu)}>
            {menu ? <X size={22} aria-hidden="true" /> : <Menu size={22} aria-hidden="true" />}
          </button>
          <NavLink to="/" className="brand" aria-label="Farm, home">
            <Logo />
            <span>Farm</span>
          </NavLink>
          {/* a click on the link of the open page changes no address, so the list closes here too */}
          <nav id="main-nav" aria-label="Main" className={menu ? 'is-open' : undefined} onClick={(e) => (e.target as HTMLElement).closest('a') && setMenu(false)}>
            <NavLink to="/" end>Control room</NavLink>
            <NavLink to="/projects">Projects</NavLink>
            <NavLink to="/pipelines">Pipelines</NavLink>
            <NavLink to="/agents">Agents</NavLink>
            <NavLink to="/connections">Connections</NavLink>
            <NavLink to="/faq">FAQ</NavLink>
          </nav>
          <AccountMenu session={session} />
        </div>
      </header>
      {banner && (
        <div className="stale-banner" role="status">
          {banner}
        </div>
      )}
      <main id="main" className="page">
        <Outlet />
      </main>
    </ConnectWorkerProvider>
  )
}
