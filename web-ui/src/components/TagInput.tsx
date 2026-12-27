import { useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { AlertTriangle, X } from 'lucide-react'
import { Field, type HelpId } from '../ui'
import type { Draft } from './SlotsInput'

export interface TagOption {
  name: string
  /** beside the name in the list: a description, or the projects that have it */
  note?: string
}
/** What is worth saying about a chosen name: `error` for a name that will be refused, `warning` for one that is only not there yet. */
export interface TagMark {
  tone: 'error' | 'warning'
  text: string
}

export interface TagInputProps {
  id: string
  label: string
  help: HelpId
  value: string[]
  onChange: (names: string[]) => void
  options: TagOption[]
  /** what the open list says when there is nothing to choose */
  empty: string
  /** the name may be a new one, not only one of the list */
  allowNew?: boolean
  /** why this text cannot be a name; null = it can. Names of the list are not asked about */
  problem: (text: string) => string | null
  /** changes the text while it is typed; it must keep the length */
  clean?: (text: string) => string
  mark?: (name: string) => TagMark | null
  draft: Draft | undefined
  onDraft: (d: Draft | null) => void
  error?: string
  children?: ReactNode
}

/**
 * Names as tags, with a list to choose from (an ARIA combobox). A text that cannot be a name never becomes a tag and is
 * never thrown away: it stays in the field with the reason below.
 */
export function TagInput({ id, label, help, value, onChange, options, empty, allowNew = false, problem, clean = (t) => t, mark, draft, onDraft, error, children }: TagInputProps) {
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const input = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLUListElement>(null)
  const caret = useRef<number | null>(null)
  /** the marked entry was chosen with an arrow, not by typing */
  const moved = useRef(false)
  const uid = useId()
  const typed = draft?.text ?? ''
  const text = typed.trim()

  const known = (t: string) => options.some((o) => o.name === t)
  const free = options.filter((o) => !value.includes(o.name))
  const matching = (t: string) => free.filter((o) => o.name.toLowerCase().includes(t.toLowerCase()))
  const shown = matching(text)
  const canAdd = (t: string) => t !== '' && !value.includes(t) && (known(t) || (allowNew && problem(t) === null))
  const items: { name: string; note?: string; isNew?: boolean }[] = [...shown, ...(allowNew && canAdd(text) && !known(text) ? [{ name: text, isNew: true }] : [])]
  const at = active >= 0 && active < items.length ? active : -1

  // capitals replace what was typed, which would move the caret to the end
  useLayoutEffect(() => {
    const el = input.current
    if (caret.current !== null && el && document.activeElement === el) el.setSelectionRange(caret.current, caret.current)
    caret.current = null
  }, [typed])
  useLayoutEffect(() => {
    // the entry for a new name stands last: while typing, the matches above it stay in view
    if (at >= 0 && (moved.current || !items[at]?.isNew)) listRef.current?.children[at]?.scrollIntoView?.({ block: 'nearest' })
  }, [at])

  /** what is wrong with a text; `left` = the person went on without adding it */
  function reason(t: string, left: boolean): string {
    if (t === '') return ''
    if (value.includes(t)) return `${t} is already chosen.`
    if (known(t)) return ''
    const why = problem(t)
    if (why) return left || matching(t).length === 0 ? why : ''
    return left ? `Press Enter to add ${t}, or clear the field.` : ''
  }
  /**
   * What Enter takes while a text is typed: the name itself when it is in the list. Where new names are allowed the typed
   * one comes next, and a name that only contains the text has to be chosen; else the first that fits.
   */
  function marked(t: string): number {
    if (t === '') return -1
    const fits = matching(t)
    const exact = fits.findIndex((o) => o.name === t)
    if (exact >= 0 || !allowNew) return Math.max(0, exact)
    return canAdd(t) ? fits.length : -1
  }
  function type(next: string, position: number | null) {
    const t = clean(next)
    caret.current = t === next ? null : position
    onDraft(t === '' ? null : { text: t, message: reason(t.trim(), false) })
    setOpen(true)
    moved.current = false
    setActive(marked(t.trim()))
  }
  function add(name: string) {
    onDraft(null)
    setActive(-1)
    onChange([...value, name])
  }
  function key(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!open) return setOpen(true)
      moved.current = true
      if (items.length) setActive(e.key === 'ArrowDown' ? (at + 1) % items.length : (at <= 0 ? items.length : at) - 1)
    } else if (e.key === 'Enter') {
      e.preventDefault() // never sends the form around it
      if (open && at >= 0) add(items[at]!.name)
      else if (canAdd(text)) add(text)
      else if (text) onDraft({ text: typed, message: reason(text, true) })
    } else if (e.key === 'Escape' && open) {
      e.preventDefault()
      e.stopPropagation()
      setOpen(false)
    } else if (e.key === 'Backspace' && typed === '' && value.length > 0) {
      e.preventDefault()
      document.getElementById(`${id}-tag-${value.length - 1}`)?.focus()
    }
  }
  function leave() {
    setOpen(false)
    setActive(-1)
    if (text === '') onDraft(null)
    else if (known(text) && !value.includes(text)) add(text)
    else onDraft({ text: typed, message: reason(text, true) })
  }
  function drop(i: number) {
    onChange(value.filter((_, j) => j !== i))
    input.current?.focus()
  }

  const marks = value.map((n) => mark?.(n) ?? null)
  const said = (tone: TagMark['tone']) => [...new Set(marks.filter((m) => m?.tone === tone).map((m) => m!.text))].join(' ')
  // the server's own words about a name are enough
  const errors = [draft?.message, error || said('error')].filter(Boolean).join(' ')
  const expanded = open && (items.length > 0 || typed === '')
  return (
    <Field label={label} help={help} htmlFor={id} error={errors || undefined} warning={said('warning') || undefined}>
      <div className="tag-field">
        <div className={`tag-box${errors ? ' is-bad' : ''}`} onMouseDown={(e) => e.target === e.currentTarget && (e.preventDefault(), input.current?.focus(), setOpen(true))}>
          {value.map((n, i) => (
            <span key={`${n}-${i}`} className={`tag${marks[i] ? ` is-${marks[i]!.tone}` : ''}`} title={marks[i]?.text}>
              {marks[i] && <AlertTriangle size={12} aria-hidden="true" />}
              <span className="mono">{n}</span>
              <button
                id={`${id}-tag-${i}`}
                type="button"
                aria-label={`Remove ${n}`}
                onClick={() => drop(i)}
                onKeyDown={(e) => {
                  if (e.key !== 'Backspace' && e.key !== 'Delete') return
                  e.preventDefault()
                  drop(i)
                }}
              >
                <X size={12} aria-hidden="true" />
              </button>
            </span>
          ))}
          <input
            ref={input}
            id={id}
            className="mono"
            role="combobox"
            aria-expanded={expanded}
            aria-controls={`${uid}-list`}
            aria-autocomplete="list"
            aria-activedescendant={expanded && at >= 0 ? `${uid}-${at}` : undefined}
            aria-invalid={errors ? true : undefined}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            placeholder={value.length ? undefined : allowNew ? 'Type or choose' : 'Choose'}
            value={typed}
            onChange={(e) => type(e.target.value, e.target.selectionStart)}
            onFocus={() => setOpen(true)}
            onClick={() => setOpen(true)}
            onKeyDown={key}
            onBlur={leave}
          />
        </div>
        {expanded && (
          <div className="tag-menu" onMouseDown={(e) => e.preventDefault()}>
            <ul id={`${uid}-list`} role="listbox" aria-label={`${label} to choose from`} ref={listRef}>
              {items.map((o, i) => (
                <li key={o.name} id={`${uid}-${i}`} role="option" aria-selected={i === at} className={i === at ? 'is-active' : ''} onClick={() => add(o.name)}>
                  {o.isNew ? (
                    <span>
                      Use a new name: <span className="mono">{o.name}</span>
                    </span>
                  ) : (
                    <>
                      <span className="mono">{o.name}</span>
                      {o.note && <span className="sub">{o.note}</span>}
                    </>
                  )}
                </li>
              ))}
            </ul>
            {items.length === 0 && <p className="sub">{value.length && options.length ? 'Everything in the list is chosen.' : empty}</p>}
          </div>
        )}
      </div>
      {children}
    </Field>
  )
}
