import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties } from 'react'
import { CircleHelp } from 'lucide-react'
import { help, type HelpEntry, type HelpId } from '../help'

const HOVER_MS = 300
/** the pointer may cross the gap between the button and the bubble */
const LEAVE_MS = 150
const EDGE = 8
const GAP = 6

/** closes the tip that is open now: only one is open at a time */
let closeOpen: (() => void) | null = null

/** the top layer, so no scrolling or transformed parent cuts the bubble; a browser without it uses the z-index */
const TOP_LAYER = typeof HTMLElement !== 'undefined' && 'showPopover' in HTMLElement.prototype

/**
 * A "?" button after a label or a title. Its bubble holds the text of the help registry and "Read more", which opens the
 * FAQ section in a new tab. A click, Enter, Space or touch opens it until Escape, a click outside, a second click or
 * Tab out of it; a mouse also opens it by resting on the button. Never put it inside a <label>.
 */
export function HelpTip({ id }: { id: HelpId }) {
  const entry: HelpEntry = help[id]
  const [open, setOpen] = useState<'hover' | 'pinned' | null>(null)
  const [place, setPlace] = useState<CSSProperties>({ visibility: 'hidden' })
  const root = useRef<HTMLSpanElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const bubble = useRef<HTMLSpanElement>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const bubbleId = useId()

  const close = useRef(() => {
    clearTimeout(timer.current)
    setOpen(null)
  }).current
  function show(how: 'hover' | 'pinned') {
    clearTimeout(timer.current)
    if (closeOpen !== close) closeOpen?.()
    closeOpen = close
    setOpen(how)
  }
  useEffect(
    () => () => {
      clearTimeout(timer.current)
      if (closeOpen === close) closeOpen = null
    },
    [close],
  )

  // under the button; above it when there is no room, and never over the edge of the window
  const shown = open !== null
  useLayoutEffect(() => {
    const b = button.current
    const el = bubble.current
    if (!shown || !b || !el) return
    if (TOP_LAYER && !el.matches(':popover-open')) el.showPopover()
    const at = b.getBoundingClientRect()
    const size = el.getBoundingClientRect()
    const below = at.bottom + GAP
    const above = at.top - GAP - size.height
    const top = below + size.height > window.innerHeight - EDGE && above >= EDGE ? above : below
    setPlace({ top, left: Math.max(EDGE, Math.min(at.left - EDGE, window.innerWidth - size.width - EDGE)) })
    return () => setPlace({ visibility: 'hidden' })
  }, [shown])

  useEffect(() => {
    if (!shown) return
    const inside = (t: EventTarget | null) => t instanceof Node && !!root.current?.contains(t)
    // in the capture phase, so that Escape closes the tip and not the dialog around it
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      e.preventDefault()
      e.stopPropagation()
      if (inside(document.activeElement)) button.current?.focus()
      close()
    }
    const onDown = (e: Event) => !inside(e.target) && close()
    const onScroll = (e: Event) => !inside(e.target) && close()
    document.addEventListener('keydown', onKey, true)
    document.addEventListener('mousedown', onDown, true)
    document.addEventListener('touchstart', onDown, true)
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', close)
    return () => {
      document.removeEventListener('keydown', onKey, true)
      document.removeEventListener('mousedown', onDown, true)
      document.removeEventListener('touchstart', onDown, true)
      window.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', close)
    }
  }, [shown, close])

  return (
    <span
      className="help-tip"
      ref={root}
      onPointerEnter={(e) => {
        if (e.pointerType !== 'mouse') return
        clearTimeout(timer.current)
        if (!open) timer.current = setTimeout(() => show('hover'), HOVER_MS)
      }}
      onPointerLeave={(e) => {
        if (e.pointerType !== 'mouse') return
        clearTimeout(timer.current)
        if (open === 'hover') timer.current = setTimeout(close, LEAVE_MS)
      }}
      onBlur={(e) => {
        // Tab went somewhere else; a click on the text of the bubble has no new focus and does not close it
        if (e.relatedTarget && !root.current?.contains(e.relatedTarget)) close()
      }}
    >
      <button
        ref={button}
        type="button"
        className="help-button"
        aria-label={`Help: ${entry.label}`}
        aria-expanded={shown}
        aria-controls={bubbleId}
        onClick={() => (open === 'pinned' ? close() : show('pinned'))}
      >
        <CircleHelp size={16} aria-hidden="true" />
      </button>
      {shown && (
        <span ref={bubble} id={bubbleId} className="help-bubble" role="dialog" aria-label={entry.label} popover={TOP_LAYER ? 'manual' : undefined} style={place}>
          <span className="help-text">{entry.text}</span>
          <a href={`/faq#${entry.faq}`} target="_blank" rel="noreferrer">
            Read more<span className="visually-hidden"> (opens in a new tab)</span>
          </a>
        </span>
      )}
    </span>
  )
}
