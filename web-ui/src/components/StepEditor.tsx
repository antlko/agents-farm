import { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEvent, type ReactNode } from 'react'
import { AlertTriangle } from 'lucide-react'
import type { StepIssue } from '../api/client'
import { useAgents } from '../api/hooks'
import type { PipelineStep, PipelineWarning, Project, Spec } from '../api/types'
import { runsAgent } from '../lib/pipelineEdit'
import { useStepInfo } from '../lib/stepInfo'
import type { Draft } from './SlotsInput'
import { PIPELINE_ROW, StepList } from './StepList'
import { StepSettings, type DraftField } from './StepSettings'

export { PIPELINE_ROW } from './StepList'

/** Whether the window is at least this wide; follows it. */
export function useMinWidth(px: number): boolean {
  const query = `(min-width: ${px}px)`
  return useSyncExternalStore(
    (changed) => {
      const media = window.matchMedia?.(query)
      if (media) media.addEventListener('change', changed)
      else window.addEventListener('resize', changed)
      return () => {
        if (media) media.removeEventListener('change', changed)
        else window.removeEventListener('resize', changed)
      }
    },
    () => window.matchMedia?.(query).matches ?? window.innerWidth >= px,
  )
}

export interface StepEditorProps {
  spec: Spec
  onChange: (s: Spec) => void
  selected: string
  onSelect: (id: string) => void
  /** null: no project (the Pipelines page); skills and secrets are then those of all projects */
  project: Project | null
  profiles: string[]
  /** profile name to harness ('claude' or 'codex'); names that are not listed are guessed from the name */
  harnesses?: Record<string, string>
  /** why a step cannot run here (`preview.blocked_steps`), shown at its field */
  blocked: StepIssue[]
  /** rules the pipeline breaks (the errors of the YAML, or `stepIssues` of a refused request), shown at their field */
  errors: StepIssue[]
  /** never stop anything */
  warnings: PipelineWarning[]
  /** the fields of the pipeline itself: they get the first row of the list, and the editor fills the page (list and settings as cards) */
  pipelineSettings?: ReactNode
  /** a third column: the YAML */
  side?: ReactNode
  /** the form is locked: everything can be looked at, nothing changed */
  readOnly?: boolean
  /** texts that stand in a field and cannot be its value, whenever they change: with one of them the form is not finished */
  onUnfinished?: (issues: StepIssue[]) => void
  /** another number: the page has put the saved steps back, so the texts kept here are dropped too */
  undone?: number
}

type Drafts = Record<string, Partial<Record<DraftField, Draft>>>

/** The kept texts that still count: their step and their field are there, and a number was not changed elsewhere meanwhile. */
function unfinished(drafts: Drafts, steps: PipelineStep[]): StepIssue[] {
  const out: StepIssue[] = []
  for (const s of steps) {
    const d = drafts[s.id]
    if (!d) continue
    const works = s.type !== 'approval' && s.type !== 'pull_request'
    const counts: Record<DraftField, boolean> = {
      slots: works && d.slots?.over === s.slots,
      times: s.on_fail !== null && s.blocking && d.times?.over === s.on_fail.max,
      skills: runsAgent(s),
      secrets: works,
    }
    for (const [field, draft] of Object.entries(d) as [DraftField, Draft][]) if (counts[field] && draft.message) out.push({ step: s.id, field, message: draft.message })
  }
  return out
}

/** The steps and the settings of the selected one. New task uses it as it is; the pipeline page adds its own row and the YAML. */
export function StepEditor({ spec, onChange, selected, onSelect, project, profiles, harnesses, blocked, errors, warnings, pipelineSettings, side, readOnly = false, onUnfinished, undone = 0 }: StepEditorProps) {
  const projectId = project?.id ?? null
  const info = useStepInfo(projectId, harnesses)
  const agents = useAgents(projectId)
  const wide = useMinWidth(760)
  const [drafts, setDrafts] = useState<Drafts>({})
  const [draftsOf, setDraftsOf] = useState(undone)
  if (draftsOf !== undone) {
    setDraftsOf(undone)
    setDrafts({})
  }
  const [more, setMore] = useState(false)
  const [enter, setEnter] = useState(0)
  const pane = useId()
  const page = pipelineSettings !== undefined

  const step = page && selected === PIPELINE_ROW ? undefined : (spec.steps.find((s) => s.id === selected) ?? spec.steps[0])
  const chosen = step?.id ?? PIPELINE_ROW

  const waiting = useMemo(() => unfinished(drafts, spec.steps), [drafts, spec.steps])
  const tell = useRef(onUnfinished)
  tell.current = onUnfinished
  useEffect(() => tell.current?.(waiting), [waiting])

  const problems = [...errors, ...blocked]
  const mine = (id: string) => problems.filter((p) => p.step === id)
  // a problem of the pipeline itself: at its field when the page has one, else above the list
  const ofPipeline = (p: StepIssue) => page && !p.step && p.field !== ''
  const loose = [...new Set(problems.filter((p) => !ofPipeline(p) && !spec.steps.some((s) => s.id === p.step)).map((p) => p.message))]
  const counts = new Map<string, number>()
  const seen = new Set<string>()
  for (const p of [...problems, ...waiting]) {
    const id = ofPipeline(p) ? PIPELINE_ROW : p.step
    const key = JSON.stringify([id, p.field, p.message])
    if (!id || seen.has(key)) continue
    seen.add(key)
    counts.set(id, (counts.get(id) ?? 0) + 1)
  }

  useEffect(() => {
    if (enter > 0) document.getElementById(pane)?.querySelector<HTMLElement>('input, select, textarea, button')?.focus()
  }, [enter, pane])

  const settings = (
    <div id={pane} className="step-pane-body">
      {step ? (
        <StepSettings
          key={`${step.id}:${undone}`}
          spec={spec}
          step={step}
          onChange={onChange}
          project={project}
          profiles={profiles}
          harnesses={harnesses}
          info={info}
          issues={mine(step.id)}
          drafts={drafts[step.id] ?? {}}
          onDraft={(field, d) =>
            setDrafts((all) => {
              const { [field]: _, ...rest } = all[step.id] ?? {}
              return { ...all, [step.id]: d ? { ...rest, [field]: d } : rest }
            })
          }
          more={more}
          onMore={setMore}
          readOnly={readOnly}
        />
      ) : (
        <div role="group" aria-label="Pipeline settings">
          <fieldset className="settings-fields" disabled={readOnly}>
            {pipelineSettings}
          </fieldset>
        </div>
      )}
    </div>
  )
  const notes = warnings.length > 0 && (
    <section className="step-warnings" aria-label="Warnings">
      <p className="strong">{warnings.length === 1 ? '1 warning' : `${warnings.length} warnings`}</p>
      {warnings.map((w) => (
        <p key={`${w.step}-${w.code}`} className="field-warning">
          <AlertTriangle size={14} aria-hidden="true" />
          <span>{w.message}</span>
        </p>
      ))}
    </section>
  )
  const card = page ? ' card' : ''

  // Enter in a field must not send the form of New task around the editor
  function key(e: KeyboardEvent) {
    if (e.key === 'Enter' && e.target instanceof HTMLInputElement) e.preventDefault()
  }
  return (
    <div className={`step-editor${page ? ' is-page' : ''}${side ? ' has-side' : ''}`} onKeyDown={key}>
      <div className="step-main">
        <div className={`step-list-pane${card}`}>
          {loose.map((m) => (
            <p key={m} className="field-error step-loose" role="alert">
              {m}
            </p>
          ))}
          <StepList
            spec={spec}
            onChange={onChange}
            selected={chosen}
            onSelect={onSelect}
            info={info}
            agents={agents.data}
            profiles={profiles}
            problems={counts}
            pipelineRow={page}
            readOnly={readOnly}
            settings={wide ? null : settings}
            // a text left in a removed step belongs to that one; Undo of the removal still finds it
            onAdded={(id) => setDrafts(({ [id]: _, ...rest }) => rest)}
            onEnter={() => setEnter((n) => n + 1)}
          />
          {!wide && notes}
        </div>
        {wide && (
          <div className={`step-pane${card}`}>
            {settings}
            {notes}
          </div>
        )}
      </div>
      {side}
    </div>
  )
}
