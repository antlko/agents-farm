import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from 'react'
import { closestCenter, DndContext, MeasuringStrategy, MouseSensor, TouchSensor, useSensor, useSensors, type DragEndEvent } from '@dnd-kit/core'
import { SortableContext, useSortable, verticalListSortingStrategy } from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { AlertTriangle, ChevronDown, ChevronRight, CodeXml, FlaskConical, GitPullRequest, GripVertical, ListTodo, Plus, ScanSearch, SlidersHorizontal, SquareTerminal, UserCheck, X, type LucideIcon } from 'lucide-react'
import type { Agent, PipelineStep, Spec, StepType } from '../api/types'
import { Button, HelpTip } from '../ui'
import { addStep, moveStepTo, problemsText, removeStep, runsAgent, sameSpec, stepChips, stepName, stepRuns, type NewStep, type StepChange } from '../lib/pipelineEdit'
import type { StepInfo } from '../lib/stepInfo'

/** The row "Pipeline settings" is chosen. No step can have this id. */
export const PIPELINE_ROW = ':pipeline'

const ICON: Record<StepType, LucideIcon> = { plan: ListTodo, agent: CodeXml, check: SquareTerminal, reviewer: ScanSearch, approval: UserCheck, pull_request: GitPullRequest }

/** The built-in helpers: a new plan or agent step in Claude starts with them. */
const USUAL_HELPERS = ['researcher', 'adviser']

// ---- "Add" ----

const OTHER_STEPS: { type: 'check' | 'approval' | 'pull_request'; title: string; text: string }[] = [
  { type: 'check', title: 'Script check', text: 'Runs your script. No tokens.' },
  { type: 'approval', title: 'Approval', text: 'The task waits for you.' },
  { type: 'pull_request', title: 'Pull request', text: 'Pushes a branch and opens a pull request.' },
]
/** With more components than this the menu gets a field to filter them. */
const FILTER_FROM = 9

interface AddItem {
  key: string
  type: StepType
  title: string
  text: string
  /** why it cannot be added */
  why?: string
  what: NewStep
}

function AddStep({ spec, components, loading, onPick, disabled }: { spec: Spec; components: Agent[]; loading: boolean; onPick: (what: NewStep) => void; disabled: boolean }) {
  const [open, setOpen] = useState(false)
  const [filter, setFilter] = useState('')
  const wrap = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  const uid = useId()
  const filtered = components.length >= FILTER_FROM

  const agents: AddItem[] = components.map((a) => ({ key: a.name, type: a.step_type as StepType, title: a.title, text: a.description, what: { component: { name: a.name, title: a.title, step_type: a.step_type as StepType } } }))
  const others: AddItem[] = OTHER_STEPS.map((o) => ({
    key: `:${o.type}`,
    type: o.type,
    title: o.title,
    text: o.text,
    what: { type: o.type },
    why: o.type === 'pull_request' && spec.steps.some((s) => s.type === 'pull_request') ? 'This pipeline already has one.' : undefined,
  }))
  const fits = (i: AddItem) => `${i.title} ${i.text}`.toLowerCase().includes(filter.trim().toLowerCase())
  const groups = [
    { title: 'Components', items: agents.filter(fits) },
    { title: 'Without an agent', items: others.filter(fits) },
  ].filter((g) => g.items.length > 0)

  const buttons = () => [...(menu.current?.querySelectorAll<HTMLButtonElement>('button') ?? [])]
  function close(focus: boolean) {
    setOpen(false)
    setFilter('')
    if (focus) button.current?.focus()
  }
  useEffect(() => {
    if (!open) return
    const first = menu.current?.querySelector<HTMLElement>('input, button')
    first?.focus()
    const away = (e: Event) => !wrap.current?.contains(e.target as Node) && close(false)
    document.addEventListener('mousedown', away)
    return () => document.removeEventListener('mousedown', away)
  }, [open])
  function pick(i: AddItem) {
    if (i.why) return
    close(false)
    onPick(i.what)
  }
  function key(e: KeyboardEvent) {
    const all = buttons()
    const at = all.indexOf(document.activeElement as HTMLButtonElement)
    const go = (i: number) => {
      e.preventDefault()
      all[(i + all.length) % all.length]?.focus()
    }
    if (e.key === 'ArrowDown') go(at + 1)
    else if (e.key === 'ArrowUp') go(at < 0 ? all.length - 1 : at - 1)
    else if (e.key === 'Home' && at >= 0) go(0)
    else if (e.key === 'End' && at >= 0) go(all.length - 1)
    else if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      close(true)
    } else if (e.key === 'Tab') close(false)
    else if (e.key === 'Enter' && at < 0) {
      e.preventDefault()
      const first = groups[0]?.items[0]
      if (first) pick(first)
    }
  }
  const role = filtered ? undefined : 'menuitem'
  return (
    <div className="step-add" ref={wrap}>
      <button ref={button} type="button" className="btn btn-secondary btn-small" aria-label="Add a step" aria-haspopup={filtered ? 'dialog' : 'menu'} aria-expanded={open} disabled={disabled} onClick={() => (open ? close(false) : setOpen(true))}>
        <Plus size={14} aria-hidden="true" /> Add
      </button>
      {open && (
        <div className="step-add-menu" ref={menu} role={filtered ? 'dialog' : 'menu'} aria-label="Add a step" onKeyDown={key}>
          {filtered && <input type="search" aria-label="Find a step to add" placeholder="Find" value={filter} onChange={(e) => setFilter(e.target.value)} />}
          {loading && <p className="sub">Loading the components...</p>}
          {groups.map((g, n) => (
            <div key={g.title} role="group" aria-labelledby={`${uid}-${n}`}>
              <p className="step-add-group" id={`${uid}-${n}`}>
                {g.title}
              </p>
              {g.items.map((i) => {
                const Icon = i.type === 'check' && 'component' in i.what ? FlaskConical : ICON[i.type]
                return (
                  <button key={i.key} type="button" role={role} aria-disabled={i.why ? true : undefined} onClick={() => pick(i)}>
                    <Icon size={16} aria-hidden="true" />
                    <span>
                      <span className="strong">{i.title}</span>
                      <span className="sub">{i.why ?? i.text}</span>
                    </span>
                  </button>
                )
              })}
            </div>
          ))}
          {groups.length === 0 && <p className="sub">Nothing found for '{filter.trim()}'.</p>}
        </div>
      )}
    </div>
  )
}

// ---- one row ----

interface RowProps {
  id: string
  name: string
  text: string
  icon: LucideIcon
  marks?: string[]
  problems: number
  selected: boolean
  /** the settings of the row stand under it (on a phone): they are open */
  expanded: boolean | undefined
  buttonRef: (el: HTMLButtonElement | null) => void
  onSelect: () => void
  onKey: (e: KeyboardEvent<HTMLButtonElement>) => void
  describedBy: string
}

function RowButton({ name, text, icon: Icon, marks = [], problems, selected, expanded, buttonRef, onSelect, onKey, describedBy }: RowProps) {
  const Chevron = expanded ? ChevronDown : ChevronRight
  return (
    <button ref={buttonRef} type="button" className="step-select" tabIndex={selected ? 0 : -1} aria-pressed={expanded === undefined ? selected : undefined} aria-expanded={expanded} aria-describedby={describedBy} onClick={onSelect} onKeyDown={onKey}>
      <Icon className="step-icon" size={16} aria-hidden="true" />
      <span className="step-row-text">
        <span className="step-name">{name}</span>
        <span className="sub step-runs" title={text}>{text}</span>
        {(marks.length > 0 || problems > 0) && (
          <span className="step-marks">
            {problems > 0 && (
              <span className="step-problem">
                <AlertTriangle size={12} aria-hidden="true" /> {problemsText(problems)}
              </span>
            )}
            {marks.map((m) => (
              <span key={m}>{m}</span>
            ))}
          </span>
        )}
      </span>
      {expanded !== undefined && <Chevron size={16} aria-hidden="true" />}
    </button>
  )
}

function StepRow({ step, index, row, isTarget, readOnly, onRemove, children }: { step: PipelineStep; index: number; row: RowProps; isTarget: boolean; readOnly: boolean; onRemove: () => void; children: ReactNode }) {
  const { listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging } = useSortable({ id: step.id, disabled: readOnly })
  const style: CSSProperties = { transform: CSS.Translate.toString(transform && { ...transform, x: 0 }), transition, zIndex: isDragging ? 2 : undefined }
  return (
    <li ref={setNodeRef} style={style} className={isDragging ? 'is-dragging' : undefined} data-step={step.id}>
      <div className={`step-row${row.selected ? ' is-selected' : ''}${isTarget ? ' is-target' : ''}${row.problems > 0 ? ' has-problem' : ''}`}>
        <span className="step-number" aria-hidden="true" onClick={row.onSelect}>
          {index + 1}
        </span>
        {/* for the mouse and the finger; the keyboard moves a step with Alt and the arrows */}
        <span ref={setActivatorNodeRef} className={`step-handle${readOnly ? ' is-off' : ''}`} aria-hidden="true" {...listeners}>
          <GripVertical size={16} />
        </span>
        <RowButton {...row} />
        {!readOnly && (
          <button type="button" className="step-remove" tabIndex={-1} aria-label={`Remove ${row.name}`} title={`Remove ${row.name}`} onClick={onRemove}>
            <X size={16} aria-hidden="true" />
          </button>
        )}
      </div>
      {children}
    </li>
  )
}

// ---- the list ----

export interface StepListProps {
  spec: Spec
  onChange: (s: Spec) => void
  /** the id of a step, or PIPELINE_ROW */
  selected: string
  onSelect: (id: string) => void
  info: StepInfo
  /** the components of the farm or the project, undefined while they load */
  agents: Agent[] | undefined
  profiles: string[]
  /** how many problems a row has, by id */
  problems: Map<string, number>
  /** the first row "Pipeline settings" */
  pipelineRow: boolean
  readOnly: boolean
  /** on a phone the settings stand under the chosen row; null: they are shown somewhere else */
  settings: ReactNode | null
  /** a new step got this id, which a removed one may have had */
  onAdded: (id: string) => void
  /** Enter on a row: go to its settings */
  onEnter: () => void
}

/**
 * The steps as a numbered list. One tab stop: Up, Down, Home and End choose, Enter goes to the settings, Alt with an arrow
 * moves the step, Delete removes it. What a change did is said below the list, with Undo.
 */
export function StepList({ spec, onChange, selected, onSelect, info, agents, profiles, problems, pipelineRow, readOnly, settings, onAdded, onEnter }: StepListProps) {
  const [last, setLast] = useState<{ note: string; before: Spec | null; after: Spec; selected: string } | null>(null)
  const [closed, setClosed] = useState(false)
  const [dragging, setDragging] = useState(false)
  const [focus, setFocus] = useState<{ id: string } | null>(null)
  const rows = useRef(new Map<string, HTMLButtonElement>())
  const scroller = useRef<HTMLDivElement>(null)
  const keysId = useId()
  const sensors = useSensors(useSensor(MouseSensor, { activationConstraint: { distance: 5 } }), useSensor(TouchSensor, { activationConstraint: { delay: 200, tolerance: 5 } }))
  const accordion = settings !== null
  const order = [...(pipelineRow ? [PIPELINE_ROW] : []), ...spec.steps.map((s) => s.id)]
  const step = spec.steps.find((s) => s.id === selected)
  const target = step?.blocking && step.on_fail ? step.on_fail.goto : ''
  // the note is about the last change of the list: after any other change it is out of date
  const news = last && sameSpec(last.after, spec) ? last : null

  useEffect(() => {
    if (focus) rows.current.get(focus.id)?.focus()
  }, [focus])

  // the chosen row is in view; beside the settings only the list scrolls, not the page
  const position = order.indexOf(selected)
  const shown = useRef(`${selected}:${position}`)
  useLayoutEffect(() => {
    const now = `${selected}:${position}`
    const moved = shown.current !== now
    shown.current = now
    const box = scroller.current
    const row = rows.current.get(selected)?.parentElement
    if (!box || !row) return
    if (accordion) {
      if (!moved) return // the page has just opened: it starts at its top
      // the settings that closed above it may have taken the row out of the window; its own ones must not start below it
      const at = row.getBoundingClientRect()
      if (at.top < 0 || at.bottom > window.innerHeight * 0.6) row.scrollIntoView?.({ block: 'start' })
      return
    }
    const top = row.getBoundingClientRect().top - box.getBoundingClientRect().top + box.scrollTop
    if (top < box.scrollTop) box.scrollTop = top
    else if (top + row.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTop = top + row.offsetHeight - box.clientHeight
  }, [selected, position, accordion])

  function choose(id: string) {
    setClosed(accordion && id === selected ? !closed : false)
    onSelect(id)
  }
  function apply(r: StepChange, next: string) {
    const changed = r.spec !== spec
    setLast(r.note ? { note: r.note, before: changed ? spec : null, after: r.spec, selected } : null)
    if (changed) onChange(r.spec)
    if (next !== selected) onSelect(next)
    setClosed(false)
    setFocus({ id: next })
  }
  const move = (id: string, index: number) => apply(moveStepTo(spec, id, index), id)
  function remove(id: string) {
    const r = removeStep(spec, id)
    const at = spec.steps.findIndex((s) => s.id === id)
    const next = r.spec === spec ? id : id !== selected ? selected : (r.spec.steps[Math.min(at, r.spec.steps.length - 1)]?.id ?? PIPELINE_ROW)
    apply(r, next)
  }
  function add(what: NewStep) {
    const usual = (agents ?? []).filter((a) => a.kind === 'helper' && a.enabled && USUAL_HELPERS.includes(a.name)).map((a) => a.name)
    const helpers = (profile: string) => (info.program(profile) === 'claude' ? usual : [])
    const r = addStep(spec, selected === PIPELINE_ROW ? null : selected, what, profiles[0] ?? 'claude', helpers)
    onAdded(r.id)
    apply(r, r.id)
  }
  function undo() {
    if (!news?.before) return
    onChange(news.before)
    onSelect(news.selected)
    setLast({ note: 'Undone.', before: null, after: news.before, selected: news.selected })
    setFocus({ id: news.selected })
  }
  function onDragEnd(e: DragEndEvent) {
    setDragging(false)
    if (!e.over || e.active.id === e.over.id) return
    const to = spec.steps.findIndex((s) => s.id === e.over!.id)
    if (to >= 0) move(String(e.active.id), to)
  }
  function key(e: KeyboardEvent<HTMLButtonElement>, id: string) {
    const at = order.indexOf(id)
    const go = (i: number) => {
      e.preventDefault()
      const next = order[Math.min(order.length - 1, Math.max(0, i))]!
      if (next === id) return
      setClosed(false)
      onSelect(next)
      rows.current.get(next)?.focus()
    }
    if (e.ctrlKey || e.metaKey || e.shiftKey) return
    const dir = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0
    if (dir && e.altKey) {
      e.preventDefault()
      if (!readOnly && id !== PIPELINE_ROW) move(id, spec.steps.findIndex((s) => s.id === id) + dir)
    } else if (dir) go(at + dir)
    else if (e.altKey) return
    else if (e.key === 'Home') go(0)
    else if (e.key === 'End') go(order.length - 1)
    else if (e.key === 'Enter') {
      e.preventDefault()
      setClosed(false)
      if (id !== selected) onSelect(id)
      onEnter()
    } else if (e.key === 'Delete' || e.key === 'Backspace') {
      // the key called "delete" on a Mac keyboard is Backspace
      e.preventDefault()
      if (!readOnly && id !== PIPELINE_ROW) remove(id)
    }
  }

  const row = (id: string, name: string, text: string, icon: LucideIcon, marks: string[] = []): RowProps => ({
    id,
    name,
    text,
    icon,
    marks,
    problems: problems.get(id) ?? 0,
    selected: id === selected,
    expanded: accordion ? id === selected && !closed : undefined,
    buttonRef: (el) => {
      if (el) rows.current.set(id, el)
      else rows.current.delete(id)
    },
    onSelect: () => choose(id),
    onKey: (e) => key(e, id),
    describedBy: keysId,
  })
  const runsText = (s: PipelineStep): string => {
    if (!runsAgent(s)) return stepRuns(s, '')
    return stepRuns(s, [info.component(s)?.title ?? s.component, info.text(s)].filter(Boolean).join(', '))
  }
  const under = (id: string) => (accordion && id === selected && !closed && !dragging ? <div className="step-under">{settings}</div> : null)

  return (
    <div className="step-list">
      <div className="step-list-head">
        <h2>Steps</h2>
        <HelpTip id="step.list" />
        <AddStep spec={spec} components={(agents ?? []).filter((a) => a.kind === 'component' && a.enabled)} loading={!agents} onPick={add} disabled={readOnly} />
      </div>
      <p className="visually-hidden" id={keysId}>
        Up and Down choose a step, Enter opens its settings, Alt with Up or Down moves it, Delete removes it.
      </p>
      <div className="step-scroll" ref={scroller}>
        {pipelineRow && (
          <div className="step-pipeline">
            <div className={`step-row${selected === PIPELINE_ROW ? ' is-selected' : ''}${problems.get(PIPELINE_ROW) ? ' has-problem' : ''}`}>
              <RowButton {...row(PIPELINE_ROW, 'Pipeline settings', spec.name || 'No name yet', SlidersHorizontal)} />
            </div>
            {under(PIPELINE_ROW)}
          </div>
        )}
        <DndContext
          sensors={sensors}
          collisionDetection={closestCenter}
          measuring={{ droppable: { strategy: MeasuringStrategy.Always } }}
          onDragStart={() => setDragging(true)}
          onDragCancel={() => setDragging(false)}
          onDragEnd={onDragEnd}
          // the note below says what happened, once
          accessibility={{ screenReaderInstructions: { draggable: '' }, announcements: { onDragStart: () => undefined, onDragOver: () => undefined, onDragEnd: () => undefined, onDragCancel: () => undefined } }}
        >
          <SortableContext items={spec.steps.map((s) => s.id)} strategy={verticalListSortingStrategy}>
            <ol className="step-rows" aria-label="Pipeline steps">
              {spec.steps.map((s, i) => (
                <StepRow key={s.id} step={s} index={i} row={row(s.id, stepName(s), runsText(s), s.type === 'check' && runsAgent(s) ? FlaskConical : (ICON[s.type] ?? CodeXml), stepChips(s, spec))} isTarget={s.id === target} readOnly={readOnly} onRemove={() => remove(s.id)}>
                  {under(s.id)}
                </StepRow>
              ))}
            </ol>
          </SortableContext>
        </DndContext>
      </div>
      <div className="step-note">
        <span role="status">{news?.note ?? ''}</span>
        {news?.before && !readOnly && (
          <Button small variant="text" onClick={undo}>
            Undo
          </Button>
        )}
      </div>
    </div>
  )
}
