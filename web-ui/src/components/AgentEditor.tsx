import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, ChevronDown } from 'lucide-react'
import { errorText } from '../api/client'
import { keys, useAgent, useAgentMutations, useAgents, useTexts } from '../api/hooks'
import { LIMITS, RECEIVE_KEYS, type Agent, type AgentAsks, type AgentField, type AgentFile, type AgentFiles, type ComponentType, type ReceiveKey } from '../api/types'
import { fieldsOf, hasBelow, inputOf, missingValues, nameFor, USUAL, useAgentSync, type AgentValues } from '../lib/agentSync'
import { listed } from '../lib/format'
import { agentMark } from '../lib/labels'
import { useLeaveGuard } from '../lib/leaveGuard'
import { samplePipeline } from '../lib/pipelineEdit'
import { useMedia } from '../lib/useMedia'
import { tokenizeMd } from '../lib/yamlTokens'
import { useUnsaved } from '../pages/Project'
import { Button, Card, ConfirmDialog, Empty, ErrorState, Field, HelpTip, LinkButton, Loading, Notice, PageTitle } from '../ui'
import { ModelPicker } from './ModelPicker'
import { PromptPreview } from './PromptPreview'
import { TextEditor } from './TextEditor'

export function agentPath(projectId: number | null, name: string): string {
  return projectId === null ? `/agents/${name}` : `/projects/${projectId}/agents/${name}`
}

// ---- words ----
export const WORKS_AS: Record<ComponentType, string> = {
  plan: 'Plan: ends with a plan',
  agent: 'Agent: ends with a report (its changes are kept if Files allows it)',
  reviewer: 'Reviewer: ends with ok or changes',
  check: 'Tester: uses the result, ends with ok or changes',
}
const FILES: Record<AgentFiles, string> = { read: 'Cannot change files', scratch: 'May change files, nothing is kept', keep: 'Its changes are kept' }
const ASKS: Record<AgentAsks, string> = { never: 'Never asks', once: 'May ask once', unless_planned: 'May ask once, unless a plan ran before' }
const RECEIVES: Record<ReceiveKey, string> = { rules: 'Project rules', memory: 'Project memory', plan: 'The plan', reports: 'Reports of earlier steps', diff: 'The changes', checks: 'Check results' }
const FIELD_NAME: Record<AgentField, string> = {
  title: 'title', description: 'description', model: 'Claude model', effort: 'Claude effort', codex_model: 'Codex model', codex_effort: 'Codex effort', tools: 'tools', files: 'files', receives: 'what it receives', asks: 'questions', instructions: 'instructions',
}
const canAsk = (type: string) => type === 'plan' || type === 'agent'

/** The shared texts every step of such a component gets, in the order of the prompt. What depends on the step is left out. */
export function textsAround(v: Pick<AgentValues, 'step_type' | 'files' | 'receives' | 'asks'>): string[] {
  const out = ['start']
  if (v.receives.includes('memory')) out.push('memory')
  if (v.receives.includes('reports')) out.push('reports-note')
  out.push(`files-${v.files}`)
  if (canAsk(v.step_type)) {
    if (v.asks !== 'never') out.push(v.step_type === 'plan' ? 'ask-plan' : 'ask')
    if (v.asks !== 'once') out.push('cannot-ask')
  }
  if (v.step_type === 'check') out.push('test-rules', 'verdict-test')
  if (v.step_type === 'reviewer') out.push('verdict-review')
  if (v.step_type === 'plan') out.push('finish-plan')
  if (v.step_type === 'agent') out.push(v.files === 'keep' ? 'finish' : 'finish-text', 'facts', 'facts-format')
  return out
}

// ---- small parts ----
/** Tabs that swap a view on the page itself; the arrow keys move between them. */
function Tabs<K extends string>({ label, tabs, value, onChange, idPrefix }: { label: string; tabs: { key: K; label: string }[]; value: K; onChange: (k: K) => void; idPrefix: string }) {
  function key(e: KeyboardEvent<HTMLDivElement>) {
    const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
    if (!step) return
    e.preventDefault()
    const at = tabs.findIndex((t) => t.key === value)
    const next = tabs[(at + step + tabs.length) % tabs.length]!
    onChange(next.key)
    document.getElementById(`${idPrefix}-tab-${next.key}`)?.focus()
  }
  return (
    <div role="tablist" aria-label={label} className="tabs" onKeyDown={key}>
      {tabs.map((t) => (
        <button
          key={t.key}
          id={`${idPrefix}-tab-${t.key}`}
          type="button"
          role="tab"
          aria-selected={t.key === value}
          aria-controls={`${idPrefix}-panel-${t.key}`}
          tabIndex={t.key === value ? 0 : -1}
          className={`tab${t.key === value ? ' tab-active' : ''}`}
          onClick={() => onChange(t.key)}
        >
          {t.label}
        </button>
      ))}
    </div>
  )
}

/** "Copy": the new agent opens in its own page. A component is always added to the farm, a helper stays where the original is. */
function CopyMenu({ name, projectId }: { name: string; projectId: number | null }) {
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!open) return
    const down = (e: Event) => !root.current?.contains(e.target as Node) && setOpen(false)
    const key = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape') return
      setOpen(false)
      button.current?.focus()
    }
    document.addEventListener('mousedown', down)
    document.addEventListener('keydown', key)
    return () => {
      document.removeEventListener('mousedown', down)
      document.removeEventListener('keydown', key)
    }
  }, [open])
  const to = (kind: string) => `/agents/new?kind=${kind}&from=${name}${projectId === null ? '' : `&project=${projectId}`}`
  return (
    <div
      className="copy-menu"
      ref={root}
      onBlur={(e) => {
        if (e.relatedTarget && !root.current?.contains(e.relatedTarget)) setOpen(false)
      }}
    >
      <button ref={button} type="button" className="btn btn-secondary" aria-expanded={open} onClick={() => setOpen(!open)}>
        Copy
        <ChevronDown size={14} aria-hidden="true" />
      </button>
      {open && (
        <ul className="copy-menu-list">
          <li>
            <Link to={to('component')}>Copy as component</Link>
          </li>
          <li>
            <Link to={to('helper')}>Copy as helper</Link>
          </li>
        </ul>
      )}
    </div>
  )
}

/** A text that is only shown: a grey box, so that it does not look like the editor beside it. */
function ProgramFile({ file, label, outdated }: { file: AgentFile | null; label: string; outdated: boolean }) {
  if (!file) return <p className="pad muted">{outdated ? 'Shown when nothing is missing or wrong any more.' : 'Loading...'}</p>
  return (
    <div className="pad stack program-file">
      {outdated && <p className="text-amber">This is the last version without a mistake.</p>}
      {file.notes.map((n) => (
        <p key={n}>{n}</p>
      ))}
      <p className="sub mono">{file.path}</p>
      <pre className="program-text" aria-label={label} tabIndex={0}>
        {file.body}
      </pre>
    </div>
  )
}

type Pane = 'form' | 'file'
type FileView = 'file' | 'claude' | 'codex'

interface EditorProps {
  /** null = a new one */
  agent: Agent | null
  projectId: number | null
  start: AgentValues
  taken: string[]
  /** the page of the project is around this one: it has the title and asks before leaving */
  nested: boolean
  onSaved?: (a: Agent) => void
}

/** The form of an agent and its file side by side, both editable (spec 8.5). */
export function AgentWorkbench({ agent, projectId, start, taken, nested, onSaved }: EditorProps) {
  const isNew = agent === null
  const sync = useAgentSync({ agent, projectId, start, taken })
  const { form, fileErrors, setForm } = sync
  const texts = useTexts()
  const m = useAgentMutations(projectId)
  const nav = useNavigate()
  const wide = useMedia('(min-width: 1100px)')
  const id = useId()

  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set())
  const [tried, setTried] = useState(false)
  const [nameTyped, setNameTyped] = useState(start.name !== '')
  const [pane, setPane] = useState<Pane>('form')
  const [view, setView] = useState<FileView>('file')
  const [saving, setSaving] = useState(false)
  const [done, setDone] = useState(false)
  const [problem, setProblem] = useState('')
  const [confirm, setConfirm] = useState<'reset' | 'delete' | null>(null)
  const [preview, setPreview] = useState<'draft' | 'saved' | null>(null)
  const [elsewhere, setElsewhere] = useState(false)

  useLeaveGuard(sync.dirty && !nested)
  useUnsaved(`agent:${agent?.name ?? 'new'}`, sync.dirty && nested)

  // the stored agent changed: after a reset, or somewhere else. What was typed here is not replaced without asking.
  const shown = useRef(agent?.md ?? '')
  const takeNext = useRef(false)
  const md = agent?.md ?? ''
  useEffect(() => {
    if (!agent || md === shown.current) return
    shown.current = md
    if (!sync.dirty || takeNext.current) {
      takeNext.current = false
      sync.load(agent)
      setElsewhere(false)
    } else setElsewhere(true)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [md])

  const component = form.kind === 'component'
  const type = form.step_type || 'agent'
  const locked = fileErrors.length > 0
  // the new agent opens in its own page, which knows only what was sent: nothing can be typed until then
  const creating = isNew && saving
  const inherits = agent !== null && hasBelow(agent, projectId)
  const emptyMeans = !inherits || form.instructions.trim() ? undefined : projectId === null ? 'Empty: the built-in text is used.' : "Empty: the farm's text is used."

  function change(patch: Partial<AgentValues>) {
    takeNext.current = false
    setTouched((t) => new Set([...t, ...Object.keys(patch)]))
    setDone(false)
    setProblem('')
    setForm(patch)
  }
  // a name that did not come from the title was typed in the file: it stays, like one typed in its field
  const given = useRef(start.name)
  useEffect(() => {
    if (form.name === given.current) return
    given.current = form.name
    setNameTyped(form.name !== '')
  }, [form.name])
  function changeTitle(title: string) {
    // the name follows the title until it is typed
    if (!isNew || nameTyped) return change({ title })
    given.current = nameFor(title)
    change({ title, name: given.current })
  }
  function changeType(next: ComponentType) {
    const before = USUAL[type]
    const usual = USUAL[next]
    const patch: Partial<AgentValues> = { step_type: next }
    // what was still the usual setting becomes the usual one of the new kind; so does what is not allowed there
    if (form.files === before.files || (form.files === 'keep' && next !== 'agent')) patch.files = usual.files
    if (JSON.stringify(form.receives) === JSON.stringify(before.receives)) patch.receives = usual.receives
    if (form.asks === before.asks || !canAsk(next)) patch.asks = usual.asks
    change(patch)
  }

  const missing = inherits ? {} : missingValues(form)
  const error = (k: string): string | undefined => {
    if (locked) return undefined // the list under the file says it, with the line
    const lacks = missing[k]
    if (lacks) return tried || !isNew || touched.has(k) ? lacks : undefined
    return sync.formErrors[k]
  }
  const hasField = (k: string) => ['title', 'description', 'instructions', 'model', 'effort', 'codex_model', 'codex_effort'].includes(k) || (k === 'name' && isNew) || (component && ['step_type', 'files', 'receives', 'asks'].includes(k))
  // what no field shows stands beside the buttons
  const loose = locked ? [] : Object.entries(sync.formErrors).filter(([k]) => !hasField(k)).map(([, message]) => message)

  function toProblem() {
    setPane(sync.current().fileErrors.length > 0 ? 'file' : 'form')
    setTimeout(() => document.querySelector<HTMLElement>('.agent-work [aria-invalid="true"]')?.focus(), 0)
  }

  async function save() {
    setTried(true)
    setDone(false)
    setProblem('')
    setSaving(true)
    const r = await sync.ready()
    if (!r) {
      setSaving(false)
      toProblem()
      return
    }
    m.put.mutate(
      { name: r.values.name.trim(), input: inputOf(r.values) },
      {
        onSuccess: (a) => {
          shown.current = a.md
          setElsewhere(false)
          sync.stored(a, r.round)
          setDone(true)
          setTried(false)
          onSaved?.(a)
        },
        onError: (e) => {
          const fields = fieldsOf(e)
          if (!fields) return setProblem(errorText(e))
          sync.setFormErrors(fields)
          toProblem()
        },
        // a new one stays locked until its own page has opened
        onSettled: (_a, e) => (!isNew || e) && setSaving(false),
      },
    )
  }
  async function showPrompt() {
    setProblem('')
    // the text and the settings count; what a new component still lacks does not matter for its prompt
    await sync.ready()
    if (sync.current().fileErrors.length > 0) {
      setProblem('Fix the file to see its prompt.')
      toProblem()
    } else setPreview(isNew || sync.dirty ? 'draft' : 'saved')
  }

  const reset = agent && agent.replaces !== '' && agent.source === (projectId === null ? 'farm' : 'project') ? (projectId === null ? 'Reset to built-in' : "Reset to the farm's version") : null
  const canDelete = !!agent && agent.replaces === '' && agent.source === (projectId === null ? 'farm' : 'project')

  const actions = (
    <>
      {agent && <CopyMenu name={agent.name} projectId={projectId} />}
      {reset && (
        <Button variant="danger-text" onClick={() => setConfirm('reset')}>
          {reset}
        </Button>
      )}
      {canDelete && (
        <Button variant="danger-text" onClick={() => setConfirm('delete')}>
          Delete
        </Button>
      )}
      {component && <Button onClick={() => void showPrompt()}>Preview prompt</Button>}
      <Button variant="primary" busy={saving} disabled={!isNew && !sync.dirty} onClick={() => void save()}>
        {isNew ? (component ? 'Add component' : 'Add helper') : 'Save'}
      </Button>
    </>
  )
  const ownHere = agent?.source === (projectId === null ? 'farm' : 'project')
  const state = (
    <span className="row-gap agent-state">
      {agent ? <span className={`tag${ownHere ? ' tag-changed' : ''}`}>{projectId !== null && !ownHere ? 'Same as the farm' : agentMark(agent)}</span> : <span>{projectId !== null && !component ? 'For this project' : 'For the whole farm'}</span>}
      {agent && !agent.enabled && <span className="tag">Off in this project</span>}
      <span role="status">{done && !sync.dirty && !isNew ? <span className="text-green">Saved</span> : sync.dirty && !isNew ? <span className="muted">Not saved</span> : null}</span>
    </span>
  )
  const title = agent?.title ?? (component ? 'New component' : 'New helper')
  const back = projectId === null ? '/agents' : `/projects/${projectId}/agents`

  const describe = (k: string, more?: string) => ({ 'aria-invalid': error(k) ? true : undefined, 'aria-describedby': more })
  const formPane = (
    <Card>
      {wide && <PaneHead title="Form" />}
      {locked && (
        <p className="pad form-locked" role="status">
          <AlertTriangle size={16} aria-hidden="true" /> Fix the file to change this here.
        </p>
      )}
      <fieldset className="agent-form pad stack" disabled={locked || creating} aria-label="Form">
        <Field label="Title" htmlFor={`${id}-title`} error={error('title')}>
          <input id={`${id}-title`} value={form.title} maxLength={LIMITS.agentTitle} placeholder={isNew ? 'For example: Coder 2.0' : agent.title} onChange={(e) => changeTitle(e.target.value)} {...describe('title')} />
        </Field>
        {isNew && (
          <Field label="Name" htmlFor={`${id}-name`} help="agent.name" error={error('name')}>
            <input
              id={`${id}-name`}
              className="mono"
              spellCheck={false}
              autoCapitalize="none"
              value={form.name}
              onChange={(e) => {
                setNameTyped(e.target.value !== '')
                given.current = e.target.value
                change({ name: e.target.value })
              }}
              {...describe('name')}
            />
          </Field>
        )}
        <Field
          label={component ? 'Description' : 'When should it be called?'}
          htmlFor={`${id}-description`}
          help={component ? 'agent.component_description' : 'agent.helper_description'}
          error={error('description')}
        >
          <textarea id={`${id}-description`} rows={2} value={form.description} maxLength={LIMITS.agentDescription} placeholder={isNew ? '' : agent.description} onChange={(e) => change({ description: e.target.value })} {...describe('description')} />
        </Field>

        <div className="agent-models" role="group" aria-label="Models">
          <div className="label-row">
            <h3>Models</h3>
            <HelpTip id="agent.models" />
          </div>
          <ModelPicker
            idPrefix={`${id}-claude`}
            harness="claude"
            labels={{ model: 'Claude model', effort: 'Claude effort' }}
            value={{ model: form.model, effort: form.effort }}
            base={NO_MODEL}
            baseTitle=""
            disabled={locked || creating}
            errors={{ model: error('model'), effort: error('effort') }}
            onChange={(v) => change({ model: v.model, effort: v.effort })}
          />
          <ModelPicker
            idPrefix={`${id}-codex`}
            harness="codex"
            labels={{ model: 'Codex model', effort: 'Codex effort' }}
            value={{ model: form.codex_model, effort: form.codex_effort }}
            base={NO_MODEL}
            baseTitle=""
            disabled={locked || creating}
            errors={{ model: error('codex_model'), effort: error('codex_effort') }}
            onChange={(v) => change({ codex_model: v.model, codex_effort: v.effort })}
          />
        </div>

        {component && (
          <div className="agent-rights stack" role="group" aria-label="What it may do">
            <div className="label-row">
              <h3>What it may do</h3>
              <HelpTip id="agent.may_do" />
            </div>
            {isNew ? (
              <Field label="Works as" htmlFor={`${id}-type`} help="agent.step_type" error={error('step_type')}>
                <select id={`${id}-type`} value={type} onChange={(e) => changeType(e.target.value as ComponentType)}>
                  {(Object.keys(WORKS_AS) as ComponentType[]).map((t) => (
                    <option key={t} value={t}>
                      {WORKS_AS[t]}
                    </option>
                  ))}
                </select>
              </Field>
            ) : (
              <Fixed label="Works as" help="agent.step_type">
                {WORKS_AS[type]}
              </Fixed>
            )}
            <Field
              label="Files"
              htmlFor={`${id}-files`}
              help="agent.files"
              error={error('files')}
              warning={form.files === 'scratch' && (type === 'plan' || type === 'reviewer') ? "The author's code runs in this step's container." : undefined}
            >
              <select id={`${id}-files`} value={form.files} onChange={(e) => change({ files: e.target.value as AgentFiles })}>
                {(['read', 'scratch', 'keep'] as const)
                  .filter((f) => f !== 'keep' || type === 'agent')
                  .map((f) => (
                    <option key={f} value={f}>
                      {FILES[f]}
                    </option>
                  ))}
              </select>
            </Field>
            <div className="field" role="group" aria-label="Receives">
              <div className="label-row">
                <span className="field-label">Receives</span>
                <HelpTip id="agent.receives" />
              </div>
              <div className="receives">
                {RECEIVE_KEYS.map((k) => (
                  <label key={k} className="check-row">
                    <input
                      type="checkbox"
                      checked={form.receives.includes(k)}
                      onChange={(e) => change({ receives: RECEIVE_KEYS.filter((x) => (x === k ? e.target.checked : form.receives.includes(x))) })}
                    />
                    <span>{k === 'diff' && type === 'check' ? 'The list of changed files' : RECEIVES[k]}</span>
                  </label>
                ))}
              </div>
              <FieldErrors messages={[error('receives')]} />
            </div>
            {canAsk(type) ? (
              <Field label="Can ask" htmlFor={`${id}-asks`} help="agent.asks" error={error('asks')}>
                <select id={`${id}-asks`} value={form.asks} onChange={(e) => change({ asks: e.target.value as AgentAsks })}>
                  {(Object.keys(ASKS) as AgentAsks[]).map((a) => (
                    <option key={a} value={a}>
                      {ASKS[a]}
                    </option>
                  ))}
                </select>
              </Field>
            ) : (
              <Fixed label="Can ask" help="agent.asks">
                {ASKS.never}
                <FieldErrors messages={[error('asks')]} />
              </Fixed>
            )}
            <Fixed label="When it runs" help="agent.runs">
              Where a pipeline puts it.{agent && agent.used_by.length > 0 && ` Used in: ${agent.used_by.join(', ')}.`}
            </Fixed>
          </div>
        )}
        {!component && form.tools.length > 0 && (
          <div className="row-gap">
            <span>May use only {form.tools.join(', ')}.</span>
            <Button small onClick={() => change({ tools: [] })}>
              Allow every tool
            </Button>
          </div>
        )}
        {!component && agent && agent.used_by.length > 0 && <p className="sub">Used in: {agent.used_by.join(', ')}.</p>}

        <Field label="Instructions" htmlFor={`${id}-instructions`} help="agent.instructions" error={error('instructions')} hint={emptyMeans}>
          <textarea id={`${id}-instructions`} className="agent-text" rows={14} value={form.instructions} onChange={(e) => change({ instructions: e.target.value })} {...describe('instructions')} />
        </Field>
      </fieldset>
    </Card>
  )

  const views: { key: FileView; label: string }[] = [
    { key: 'file', label: 'File' },
    { key: 'claude', label: 'What Claude Code receives' },
    { key: 'codex', label: 'As a Codex file' },
  ]
  const fileName = `${form.name.trim() || 'name'}.md`
  const current = component ? 'file' : view
  const outdated = locked || sync.fileAhead || Object.keys(sync.formErrors).length > 0 || Object.keys(missing).length > 0
  const filePane = (
    <Card className="agent-file">
      {component ? (
        wide && <PaneHead title="File" help="agent.component_file" note={fileName} />
      ) : (
        <div className="file-tabs">
          <Tabs label="File of the helper" tabs={views} value={view} onChange={setView} idPrefix={`${id}-view`} />
          <HelpTip key={view} id={view === 'file' ? 'agent.file' : view === 'claude' ? 'agent.claude' : 'agent.codex'} />
        </div>
      )}
      <div {...(component ? {} : { role: 'tabpanel', id: `${id}-view-panel-${current}`, 'aria-labelledby': `${id}-view-tab-${current}` })}>
        {current === 'file' ? (
          <>
            {!(wide && component) && <p className="pad sub mono file-name">{fileName}</p>}
            <TextEditor
              label={`File ${fileName}`}
              value={sync.file}
              readOnly={creating}
              onChange={(v) => {
                takeNext.current = false
                setDone(false)
                setProblem('')
                sync.setFile(v)
              }}
              tokenize={tokenizeMd}
              errors={fileErrors}
              describedBy={locked ? `${id}-errors` : undefined}
              wrap
            />
            {locked && (
              <ul className="yaml-errors" id={`${id}-errors`} role="alert">
                {fileErrors.map((e, i) => (
                  <li key={i}>
                    {e.line > 0 && `Line ${e.line}: `}
                    {e.message}
                  </li>
                ))}
              </ul>
            )}
            {sync.notes.length > 0 && (
              <ul className="file-notes muted">
                {sync.notes.map((n) => (
                  <li key={n}>{n}</li>
                ))}
              </ul>
            )}
          </>
        ) : current === 'claude' ? (
          <ProgramFile file={sync.claude} label="What Claude Code receives" outdated={outdated} />
        ) : (
          <ProgramFile file={sync.codex} label="As a Codex file" outdated={outdated} />
        )}
      </div>
    </Card>
  )

  const byKey = new Map((texts.data ?? []).map((t) => [t.key, t]))
  const around = component ? textsAround(form).flatMap((k) => byKey.get(k) ?? []) : []

  return (
    <>
      <div className="agent-page page-wide">
        <p className="back-link">
          <Link to={back}>All agents</Link>
        </p>
        <div className="agent-head">
          {nested ? (
            <div className="page-title">
              <div>
                <h2 className="agent-heading">{title}</h2>
                <div className="page-sub">{state}</div>
              </div>
              <div className="page-actions">{actions}</div>
            </div>
          ) : (
            <PageTitle title={title} sub={state}>
              {actions}
            </PageTitle>
          )}
          {(problem || loose.length > 0) && (
            <Notice tone="error" role="alert">
              {[problem, ...loose].filter(Boolean).join(' ')}
            </Notice>
          )}
          {sync.failed && (
            <Notice tone="error" role="alert">
              {sync.failed}{' '}
              <Button small onClick={() => void sync.ready()}>
                Try again
              </Button>
            </Notice>
          )}
          {elsewhere && agent && (
            <Notice tone="warning" role="status">
              This agent was changed somewhere else. Saving replaces that version.{' '}
              <Button
                small
                onClick={() => {
                  setElsewhere(false)
                  sync.load(agent)
                }}
              >
                Drop my changes and load it
              </Button>
            </Notice>
          )}
        </div>

        {wide ? (
          <div className="agent-work">
            {formPane}
            {filePane}
          </div>
        ) : (
          <div className="agent-work">
            <Tabs
              label="Form or file"
              tabs={[
                { key: 'form', label: 'Form' },
                { key: 'file', label: locked ? `File (${fileErrors.length} ${fileErrors.length === 1 ? 'error' : 'errors'})` : 'File' },
              ]}
              value={pane}
              onChange={setPane}
              idPrefix={`${id}-pane`}
            />
            {/* both stay on the page, so an unfinished "Other model" or the cursor's place survive the switch */}
            <div role="tabpanel" id={`${id}-pane-panel-form`} aria-labelledby={`${id}-pane-tab-form`} hidden={pane !== 'form'}>
              {formPane}
            </div>
            <div role="tabpanel" id={`${id}-pane-panel-file`} aria-labelledby={`${id}-pane-tab-file`} hidden={pane !== 'file'}>
              {filePane}
            </div>
          </div>
        )}

        {component && (
          <div className="farm-texts">
            <span>The farm also adds:</span>
            <ul aria-label="Texts the farm adds">
              {around.map((t) => (
                <li key={t.key}>
                  <Link to={`/agents/texts#${t.key}`}>{t.title}</Link>
                </li>
              ))}
            </ul>
            <HelpTip id="agent.farm_adds" />
          </div>
        )}
      </div>

      {preview && (
        <PromptPreview
          projectId={projectId}
          spec={{ ...samplePipeline(type, form.name.trim()), steps: samplePipeline(type, form.name.trim()).steps.map((s) => ({ ...s, name: form.title.trim() || title })) }}
          stepId="step"
          draft={preview === 'draft' ? inputOf(form) : null}
          onEditStep={null}
          onClose={() => setPreview(null)}
        />
      )}
      {confirm && agent && (
        <ConfirmDialog
          title={confirm === 'delete' ? `Delete ${agent.title}?` : `${reset ?? 'Reset'}?`}
          body={confirm === 'delete' ? deleteText(agent, projectId) : resetText(agent, projectId)}
          confirmLabel={confirm === 'delete' ? 'Delete' : (reset ?? 'Reset')}
          busy={m.remove.isPending}
          error={m.remove.error}
          onClose={() => {
            setConfirm(null)
            m.remove.reset()
          }}
          onConfirm={() => {
            // the answer has no text: the next version of the list replaces what is shown here
            takeNext.current = confirm === 'reset'
            m.remove.mutate(agent.name, {
              onSuccess: () => {
                if (confirm === 'delete') return nav(back, { replace: true })
                setConfirm(null)
                setDone(false)
                setTried(false)
              },
              onError: () => {
                takeNext.current = false
              },
            })
          }}
        />
      )}
    </>
  )
}

const NO_MODEL = { model: '', effort: '' as const }

function PaneHead({ title, help, note }: { title: string; help?: 'agent.component_file'; note?: string }) {
  return (
    <header className="card-header">
      <h2>{title}</h2>
      {help && <HelpTip id={help} />}
      {note && <span className="card-note mono">{note}</span>}
    </header>
  )
}

/** A value that cannot be changed: plain text, not a disabled field. */
function Fixed({ label, help, children }: { label: string; help: 'agent.step_type' | 'agent.asks' | 'agent.runs'; children: ReactNode }) {
  return (
    <div className="field">
      <div className="label-row">
        <span className="field-label">{label}</span>
        <HelpTip id={help} />
      </div>
      <div>{children}</div>
    </div>
  )
}

function FieldErrors({ messages }: { messages: (string | undefined)[] }) {
  const all = messages.filter((x) => x !== undefined)
  if (all.length === 0) return null
  return (
    <div className="field-error" role="alert">
      {all.join(' ')}
    </div>
  )
}

function deleteText(a: Agent, projectId: number | null): string {
  if (projectId !== null) return `${a.title} is deleted for this project.`
  const n = a.changed_in.length
  const versions = n === 0 ? '' : n === 1 ? ` The project ${a.changed_in[0]!} changed it or switched it off; that is deleted too.` : ` The projects ${listed(a.changed_in)} changed it or switched it off; that is deleted too.`
  return `${a.title} is deleted for the whole farm.${versions}`
}
function resetText(a: Agent, projectId: number | null): string {
  const what = a.changed.length > 0 ? `: ${a.changed.map((f) => FIELD_NAME[f]).join(', ')}` : ''
  return projectId === null ? `Your changes are lost${what}.` : `This project follows the farm again. Its own changes are lost${what}.`
}

/** The page of one agent. `projectId` null: the farm's; else as one project uses it, where the first save makes the project's own version. */
export function AgentEditor({ name, projectId }: { name: string; projectId: number | null }) {
  const q = useAgent(name, projectId)
  const back = projectId === null ? '/agents' : `/projects/${projectId}/agents`
  const start = useMemo(() => ({ name }) as AgentValues, [name])
  if (q.isPending) return <Loading label="Loading the agent..." />
  if (q.isError && !q.data) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  if (!q.data) {
    return (
      <Empty title="This agent does not exist" action={<LinkButton to={back}>All agents</LinkButton>}>
        It may have been deleted.
      </Empty>
    )
  }
  return <AgentWorkbench key={`${projectId ?? 'farm'}/${name}`} agent={q.data} projectId={projectId} start={start} taken={[]} nested={projectId !== null} />
}

/** The page of a new agent. `start` is empty or a copy. Saved, it opens as an agent like any other. */
export function NewAgentEditor({ start, projectId }: { start: AgentValues; projectId: number | null }) {
  const list = useAgents(projectId).data
  const nav = useNavigate()
  const qc = useQueryClient()
  const taken = useMemo(() => (list ?? []).map((a) => a.name), [list])
  return (
    <AgentWorkbench
      agent={null}
      projectId={projectId}
      start={start}
      taken={taken}
      nested={false}
      onSaved={(a) => {
        // its page reads the list, which is only being asked for again
        qc.setQueryData<Agent[]>(keys.agents(projectId), (l) => (l && !l.some((x) => x.name === a.name) ? [...l, a] : l))
        nav(agentPath(projectId, a.name), { replace: true })
      }}
    />
  )
}
