import { useState, type FormEvent, type ReactNode } from 'react'
import { Navigate, useNavigate } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api, ApiError, errorText } from '../api/client'
import { keys, useSession } from '../api/hooks'
import type { LoginRequest, SessionResponse, SetupRequest } from '../api/types'
import { Button, CopyCommand, ErrorState, Field, Loading, Notice } from '../ui'

function AuthShell({ title, lead, children }: { title: string; lead: ReactNode; children: ReactNode }) {
  return (
    <div className="auth-page">
      <div className="auth-card">
        <div className="auth-brand">
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="var(--primary)" strokeWidth="1.6" strokeLinejoin="round" aria-hidden="true">
            <path d="M12 2.5 20.5 7v10L12 21.5 3.5 17V7z" />
            <path d="M3.5 7 12 11.5 20.5 7M12 11.5v10" />
          </svg>
          <span>Farm</span>
        </div>
        <h1>{title}</h1>
        <p className="muted">{lead}</p>
        {children}
      </div>
    </div>
  )
}

export function SetupPage() {
  const session = useSession()
  const qc = useQueryClient()
  const nav = useNavigate()
  const [f, setF] = useState<SetupRequest>({ setup_code: '', email: '', name: '', password: '' })
  const m = useMutation({
    mutationFn: (b: SetupRequest) => api.post<SessionResponse>('/api/setup', b),
    onSuccess: (s) => {
      qc.setQueryData(keys.session, s)
      nav('/', { replace: true })
    },
  })
  if (session.isPending) return <div className="full-page"><Loading /></div>
  if (session.isError) return <div className="full-page"><ErrorState error={session.error} onRetry={() => void session.refetch()} /></div>
  if (session.data.state === 'signed_in') return <Navigate to="/" replace />
  if (session.data.state === 'signed_out') return <Navigate to="/login" replace />
  const fields = m.error instanceof ApiError ? m.error.fields : {}
  const shortPw = f.password.length > 0 && f.password.length < 10
  const set = (k: keyof SetupRequest) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!shortPw) m.mutate({ ...f, email: f.email.trim(), setup_code: f.setup_code.trim() })
  }
  return (
    <AuthShell title="Set up your farm" lead="Create the admin account. This screen appears once, on a new server.">
      <form className="stack" onSubmit={submit}>
        <Field
          label="Setup code"
          htmlFor="setup-code"
          error={fields.setup_code}
          hint={
            <>
              The server printed it when it started. On the server run:
              <CopyCommand command="docker compose logs server" />
              Or set <code>ADMIN_SETUP_TOKEN</code> in the server settings and restart.
            </>
          }
        >
          <input id="setup-code" autoComplete="off" value={f.setup_code} onChange={set('setup_code')} required />
        </Field>
        <Field label="Your name" htmlFor="setup-name" error={fields.name}>
          <input id="setup-name" autoComplete="name" value={f.name} onChange={set('name')} required />
        </Field>
        <Field label="Email" htmlFor="setup-email" error={fields.email}>
          <input id="setup-email" type="email" autoComplete="username" value={f.email} onChange={set('email')} required />
        </Field>
        <Field label="Password" htmlFor="setup-pw" hint="At least 10 characters. If you forget it, run the reset-password command on the server." error={shortPw ? 'Use at least 10 characters.' : fields.password}>
          <input id="setup-pw" type="password" autoComplete="new-password" value={f.password} onChange={set('password')} required />
        </Field>
        {m.isError && !Object.keys(fields).length && <Notice tone="error" role="alert">{errorText(m.error)}</Notice>}
        <Button variant="primary" type="submit" busy={m.isPending}>
          Create account
        </Button>
      </form>
    </AuthShell>
  )
}

export function LoginPage() {
  const session = useSession()
  const qc = useQueryClient()
  const nav = useNavigate()
  const [f, setF] = useState<LoginRequest>({ email: '', password: '' })
  const m = useMutation({
    mutationFn: (b: LoginRequest) => api.post<SessionResponse>('/api/login', b),
    onSuccess: (s) => {
      qc.setQueryData(keys.session, s)
      void qc.invalidateQueries({ queryKey: keys.session })
      nav('/', { replace: true })
    },
  })
  if (session.isPending) return <div className="full-page"><Loading /></div>
  if (session.isError) return <div className="full-page"><ErrorState error={session.error} onRetry={() => void session.refetch()} /></div>
  if (session.data.state === 'signed_in') return <Navigate to="/" replace />
  if (session.data.state === 'setup') return <Navigate to="/setup" replace />
  const limited = m.error instanceof ApiError && m.error.status === 429
  return (
    <AuthShell title="Sign in" lead="Sign in to your farm.">
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault()
          m.mutate({ email: f.email.trim(), password: f.password })
        }}
      >
        <Field label="Email" htmlFor="login-email">
          <input id="login-email" type="email" autoComplete="username" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} required />
        </Field>
        <Field label="Password" htmlFor="login-pw">
          <input id="login-pw" type="password" autoComplete="current-password" value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} required />
        </Field>
        {m.isError && (
          <Notice tone="error" role="alert" title={limited ? 'Too many attempts' : 'Could not sign in'}>
            {limited ? 'Wait a minute and try again.' : errorText(m.error)}
          </Notice>
        )}
        <Button variant="primary" type="submit" busy={m.isPending}>
          Sign in
        </Button>
        <details className="help">
          <summary>Forgot your password?</summary>
          <p>On the server run:</p>
          <CopyCommand command="docker compose exec server /server reset-password you@example.com" />
          <p className="muted">Use your own email address. It prints a new password.</p>
        </details>
      </form>
    </AuthShell>
  )
}
