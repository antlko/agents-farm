import { useEffect, useId, useRef, useState, type ButtonHTMLAttributes, type ReactNode, type Ref } from 'react'
import { Link, type LinkProps } from 'react-router'
import { AlertTriangle, Check, Copy, Info, X } from 'lucide-react'
import type { UseQueryResult } from '@tanstack/react-query'
import type { SegmentState } from '../api/types'
import { errorText } from '../api/client'
import { copyText } from '../lib/clipboard'
import { isCommand } from '../lib/fix'
import { segmentTone, type Tone } from '../lib/status'
import type { HelpId } from '../help'
import { HelpTip } from './HelpTip'

export { HelpTip } from './HelpTip'
export type { HelpId } from '../help'

// ---- buttons ----
type Variant = 'primary' | 'secondary' | 'text' | 'danger-text'
interface BtnProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: Variant
  small?: boolean
  busy?: boolean
  ref?: Ref<HTMLButtonElement>
}
export function Button({ variant = 'secondary', small, busy, className = '', children, disabled, type = 'button', ...rest }: BtnProps) {
  return (
    <button
      type={type}
      className={`btn btn-${variant}${small ? ' btn-small' : ''} ${className}`}
      disabled={disabled || busy}
      aria-busy={busy || undefined}
      {...rest}
    >
      {children}
    </button>
  )
}
export function LinkButton({
  variant = 'secondary',
  small,
  className = '',
  ...rest
}: LinkProps & { variant?: Variant; small?: boolean; ref?: Ref<HTMLAnchorElement> }) {
  return <Link className={`btn btn-${variant}${small ? ' btn-small' : ''} ${className}`} {...rest} />
}

// ---- markers ----
export function Dot({ tone }: { tone: Tone }) {
  return <span className={`dot dot-${tone}`} aria-hidden="true" />
}
export function StatusMarker({ label, tone }: { label: string; tone: Tone }) {
  return (
    <span className="status-marker">
      <Dot tone={tone} />
      <span>{label}</span>
    </span>
  )
}
export function ProjectMarker({ name, color }: { name: string; color: string }) {
  return (
    <span className="project-marker">
      <span className="project-square" style={{ background: color }} aria-hidden="true" />
      <span>{name}</span>
    </span>
  )
}

export function Segments({ segments }: { segments: SegmentState[] }) {
  return (
    <span className="segments" aria-hidden="true">
      {segments.map((s, i) => (
        <span key={i} className={`segment seg-${segmentTone(s)}`} />
      ))}
    </span>
  )
}

export function Pips({ used, total }: { used: number; total: number }) {
  return (
    <span className="pips" aria-hidden="true">
      {Array.from({ length: Math.max(total, 0) }, (_, i) => (
        <span key={i} className={`pip${i < used ? ' pip-used' : ''}`} />
      ))}
    </span>
  )
}

export function Sparkline({ series, tone }: { series: number[]; tone: Tone }) {
  const max = Math.max(...series, 1)
  const color = `var(--${tone === 'primary' ? 'primary' : tone === 'warning' ? 'warning' : tone === 'error' ? 'error' : tone === 'success' ? 'success' : 'neutral'})`
  return (
    <svg className="sparkline" width="92" height="34" viewBox="0 0 92 34" role="img" aria-label="Last 12 hours">
      {series.map((v, i) => {
        const h = Math.max(1.5, (v / max) * 30)
        return (
          <rect key={i} x={i * 7.6} y={32 - h} width="5" height={h} rx="1" fill={color} opacity={i === series.length - 1 ? 1 : 0.32} />
        )
      })}
    </svg>
  )
}

// ---- cards and states ----
export function Card({ children, className = '' }: { children: ReactNode; className?: string }) {
  return <section className={`card ${className}`}>{children}</section>
}
/** `help` puts a "?" button after the title. */
export function CardHeader({ title, note, help, children }: { title: string; note?: ReactNode; help?: HelpId; children?: ReactNode }) {
  return (
    <header className="card-header">
      <h2>{title}</h2>
      {help && <HelpTip id={help} />}
      {note && <span className="card-note">{note}</span>}
      {children}
    </header>
  )
}

export function Loading({ label = 'Loading...' }: { label?: string }) {
  return (
    <div className="state state-loading" role="status">
      <span className="spinner" aria-hidden="true" />
      <span>{label}</span>
    </div>
  )
}

export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  return (
    <div className="state state-error" role="alert">
      <AlertTriangle size={18} aria-hidden="true" />
      <p className="state-title">Could not load this</p>
      <p className="state-text">{errorText(error)}</p>
      {onRetry && (
        <Button onClick={onRetry} small>
          Try again
        </Button>
      )}
    </div>
  )
}

export function Empty({ title, children, action }: { title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="state state-empty">
      <p className="state-title">{title}</p>
      {children && <div className="state-text">{children}</div>}
      {action && <div className="state-action">{action}</div>}
    </div>
  )
}

/** Handles loading and error for a query; the caller handles empty and populated. */
export function Async<T>({ query, children, loading }: { query: UseQueryResult<T>; children: (data: T) => ReactNode; loading?: string }) {
  if (query.isPending) return <Loading label={loading} />
  if (query.isError) return <ErrorState error={query.error} onRetry={() => void query.refetch()} />
  return <>{children(query.data)}</>
}

export function Notice({ tone = 'neutral', title, children, role, onClose }: { tone?: Tone; title?: string; children?: ReactNode; role?: string; onClose?: () => void }) {
  return (
    <div className={`notice notice-${tone}`} role={role}>
      <span className="notice-icon" aria-hidden="true">
        {tone === 'error' || tone === 'warning' ? <AlertTriangle size={16} /> : <Info size={16} />}
      </span>
      <div>
        {title && <p className="notice-title">{title}</p>}
        {children && <div className="notice-text">{children}</div>}
      </div>
      {onClose && (
        <button type="button" className="icon-button notice-close" aria-label="Dismiss" onClick={onClose}>
          <X size={16} aria-hidden="true" />
        </button>
      )}
    </div>
  )
}

export function PageTitle({ title, children, sub, help }: { title: string; children?: ReactNode; sub?: ReactNode; help?: HelpId }) {
  return (
    <div className="page-title">
      <div>
        {help ? (
          <div className="title-row">
            <h1>{title}</h1>
            <HelpTip id={help} />
          </div>
        ) : (
          <h1>{title}</h1>
        )}
        {sub && <div className="page-sub">{sub}</div>}
      </div>
      {children && <div className="page-actions">{children}</div>}
    </div>
  )
}

// ---- copyable command ----
export function CopyCommand({ command, label = 'Copy' }: { command: string; label?: string }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle')
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => void (timer.current && clearTimeout(timer.current)), [])
  async function copy() {
    const ok = await copyText(command)
    setState(ok ? 'copied' : 'failed')
    if (timer.current) clearTimeout(timer.current)
    timer.current = setTimeout(() => setState('idle'), 2000)
  }
  return (
    <div className="copy-command">
      <code tabIndex={0}>{command}</code>
      <button type="button" className="btn btn-secondary btn-small" onClick={() => void copy()}>
        {state === 'copied' ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
        <span>{state === 'copied' ? 'Copied' : state === 'failed' ? 'Select and copy' : label}</span>
      </button>
    </div>
  )
}

/** A fix hint: a copy box for commands, wrapping text for everything else. */
export function FixHint({ fix }: { fix: string }) {
  return isCommand(fix) ? <CopyCommand command={fix} /> : <p className="fix-text">{fix}</p>
}

// ---- dialog ----
/** `full` takes 95% of the window (all of it on a phone) and its body scrolls inside; `extra` stands before the Close button. */
export function Dialog({ title, onClose, children, wide, full, extra }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean; full?: boolean; extra?: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null)
  const titleId = useId()
  // the effect below runs once: a new onClose of a parent that renders again must not move the focus
  const latest = useRef(onClose)
  latest.current = onClose
  useEffect(() => {
    const prev = document.activeElement as HTMLElement | null
    ref.current?.focus()
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') latest.current()
      if (e.key === 'Tab' && ref.current) {
        const els = ref.current.querySelectorAll<HTMLElement>('a[href],button:not([disabled]),input,select,textarea,[tabindex="0"]')
        if (els.length === 0) return
        const first = els[0]!
        const last = els[els.length - 1]!
        if (e.shiftKey && document.activeElement === first) {
          e.preventDefault()
          last.focus()
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault()
          first.focus()
        }
      }
    }
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('keydown', onKey)
      prev?.focus?.()
    }
  }, [])
  return (
    <div className="overlay" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className={`dialog${wide ? ' dialog-wide' : ''}${full ? ' dialog-full' : ''}`} role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1} ref={ref}>
        <header className="dialog-header">
          <h2 id={titleId}>{title}</h2>
          <span className="dialog-tools">
            {extra}
            <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
              <X size={18} aria-hidden="true" />
            </button>
          </span>
        </header>
        <div className="dialog-body">{children}</div>
      </div>
    </div>
  )
}

/** Confirmation, used only for deletion. */
export function ConfirmDialog({
  title,
  body,
  confirmLabel,
  onConfirm,
  onClose,
  busy,
  error,
}: {
  title: string
  body: ReactNode
  confirmLabel: string
  onConfirm: () => void
  onClose: () => void
  busy?: boolean
  error?: unknown
}) {
  return (
    <Dialog title={title} onClose={onClose}>
      <div className="stack">
        <div>{body}</div>
        {error != null && <Notice tone="error" role="alert">{errorText(error)}</Notice>}
        <div className="row-end">
          <Button onClick={onClose}>Keep it</Button>
          <Button variant="primary" busy={busy} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </div>
      </div>
    </Dialog>
  )
}

// ---- form field ----
/** `help` puts a "?" button after the label. `warning` is amber and, unlike `error`, stops nothing. */
export function Field({
  label,
  hint,
  error,
  warning,
  help,
  children,
  htmlFor,
}: {
  label: string
  hint?: ReactNode
  error?: string
  warning?: ReactNode
  help?: HelpId
  children: ReactNode
  htmlFor?: string
}) {
  const name = (
    <label className="field-label" htmlFor={htmlFor}>
      {label}
    </label>
  )
  return (
    <div className="field">
      {help ? (
        <div className="label-row">
          {name}
          <HelpTip id={help} />
        </div>
      ) : (
        name
      )}
      {children}
      {hint && <div className="field-hint">{hint}</div>}
      {warning && (
        <div className="field-warning">
          <AlertTriangle size={14} aria-hidden="true" />
          <span>{warning}</span>
        </div>
      )}
      {error && (
        <div className="field-error" role="alert">
          {error}
        </div>
      )}
    </div>
  )
}
