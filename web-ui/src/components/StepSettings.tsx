import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { AlertTriangle, ChevronDown, ChevronRight } from 'lucide-react'
import type { StepIssue } from '../api/client'
import { useAgents, useLlmNodes, useProjects, useWorkers } from '../api/hooks'
import { agentModel, componentFor, EFFORT_LABEL } from '../api/models'
import type { AgentAsks, Effort, LlmNode, PipelineStep, Project, Spec, StepType, Worker } from '../api/types'
import { Button, Field, HelpTip, type HelpId } from '../ui'
import { MAX_RETURNS, backTargets, numberProblem, outcomeOf, runsAgent, secretProblem, secretText, setOutcome, setPrompt, stepName, updateStep, usualReturns, type Outcome } from '../lib/pipelineEdit'
import { listed } from '../lib/format'
import { harnessLabel, profileLabels } from '../lib/status'
import type { StepInfo } from '../lib/stepInfo'
import { ModelPicker } from './ModelPicker'
import { PromptPreview } from './PromptPreview'
import { NumberText, SlotsInput, type Draft } from './SlotsInput'
import { TagInput, type TagMark, type TagOption } from './TagInput'

const ASKS_LABEL: Record<AgentAsks, string> = { never: 'Never asks', once: 'May ask once', unless_planned: 'May ask once, unless a plan ran before' }

/** The fields that keep a text which cannot be a value ("times" is the number beside the way back). */
export type DraftField = 'slots' | 'times' | 'skills' | 'secrets'

export interface StepSettingsProps {
  spec: Spec
  step: PipelineStep
  onChange: (s: Spec) => void
  /** null on the Pipelines page: skills and secrets are then those of all projects */
  project: Project | null
  profiles: string[]
  harnesses?: Record<string, string>
  info: StepInfo
  /** what is wrong with this step, each shown at its field */
  issues: StepIssue[]
  drafts: Partial<Record<DraftField, Draft>>
  onDraft: (field: DraftField, d: Draft | null) => void
  /** "More" stays open or closed when another step is chosen */
  more: boolean
  onMore: (open: boolean) => void
  /** the form is locked: everything is shown, nothing can be changed */
  readOnly?: boolean
}

function agentPath(projectId: number | null, name: string): string {
  return projectId === null ? `/agents/${name}` : `/projects/${projectId}/agents/${name}`
}

/** A link that opens in a new tab, so a form being filled is not lost. */
function NewTabLink({ to, children, label }: { to: string; children: ReactNode; label?: string }) {
  return (
    <Link to={to} target="_blank" rel="noreferrer" aria-label={label && `${label} (opens in a new tab)`}>
      {children}
      {!label && <span className="visually-hidden"> (opens in a new tab)</span>}
    </Link>
  )
}

/** The name in the header of the settings. An empty one means the usual name of the type, which shows when the field is left. */
function StepName({ id, step, onName, error }: { id: string; step: PipelineStep; onName: (name: string) => void; error?: string }) {
  const [empty, setEmpty] = useState(false)
  return (
    <div className="field step-title">
      <input
        id={id}
        aria-label="Step name"
        aria-invalid={error ? true : undefined}
        autoComplete="off"
        value={empty ? '' : stepName(step)}
        onChange={(e) => {
          setEmpty(e.target.value === '')
          onName(e.target.value)
        }}
        onBlur={() => setEmpty(false)}
      />
      {error && (
        <div className="field-error" role="alert">
          {error}
        </div>
      )}
    </div>
  )
}

function HelpersField({ step, projectId, info, set, error }: { step: PipelineStep; projectId: number | null; info: StepInfo; set: (p: Partial<PipelineStep>) => void; error?: string }) {
  const agents = useAgents(projectId)
  const helpers = (agents.data ?? []).filter((a) => a.kind === 'helper')
  // a helper the project added is given to every plan and agent step that has helpers; a saved pipeline cannot name it
  const added = (a: { source: string; replaces: string }) => a.source === 'project' && a.replaces === ''
  const choosable = helpers.filter((a) => !added(a) && (a.enabled || step.subagents.includes(a.name)))
  const always = helpers.filter((a) => added(a) && a.enabled)
  const missing = agents.data ? step.subagents.filter((n) => !helpers.some((a) => a.name === n)) : []
  const toggle = (n: string, on: boolean) => set({ subagents: on ? [...step.subagents, n] : step.subagents.filter((x) => x !== n) })
  const legend = useId()
  return (
    <div className="field" role="group" aria-labelledby={legend}>
      <div className="label-row">
        <span className="field-label" id={legend}>
          Helpers
        </span>
        <HelpTip id="step.helpers" />
      </div>
      {choosable.map((a) => (
        <div key={a.name} className="helper-row">
          <label className="check-row">
            <input type="checkbox" checked={step.subagents.includes(a.name)} onChange={(e) => toggle(a.name, e.target.checked)} />
            <span>
              <span className="strong">{a.title}</span>
              {!a.enabled && <span className="text-red"> (switched off in this project)</span>}
              <span className="sub">{a.description}</span>
            </span>
          </label>
          <span className="sub helper-more">
            <span>{info.agent(a)}</span> · <NewTabLink to={agentPath(projectId, a.name)} label={`Open ${a.title}`}>Open</NewTabLink>
          </span>
        </div>
      ))}
      {missing.map((n) => (
        <label key={n} className="check-row">
          <input type="checkbox" checked onChange={() => toggle(n, false)} />
          <span>
            <code>{n}</code>
            <span className="text-red"> (does not exist)</span>
          </span>
        </label>
      ))}
      {always.length > 0 && step.subagents.length > 0 && (step.type === 'plan' || step.type === 'agent') && (
        <div className="field-hint">
          Added in this project, always available:
          <ul className="plain-list">
            {always.map((a) => (
              <li key={a.name}>
                <span className="strong">{a.title}</span> · <span>{info.agent(a)}</span> · <NewTabLink to={agentPath(projectId, a.name)} label={`Open ${a.title}`}>Open</NewTabLink>
              </li>
            ))}
          </ul>
        </div>
      )}
      {error && (
        <div className="field-error" role="alert">
          {error}
        </div>
      )}
      <p className="field-hint">
        Helpers use extra tokens. <NewTabLink to={projectId === null ? '/agents' : `/projects/${projectId}/agents`}>Add a helper</NewTabLink>
      </p>
    </div>
  )
}

/** Names of all projects, each with the projects that have it. */
function byName(projects: Project[], names: (p: Project) => string[]): TagOption[] {
  const found = new Map<string, string[]>()
  for (const p of projects) for (const n of names(p)) found.set(n, [...(found.get(n) ?? []), p.name])
  return [...found].sort(([a], [b]) => a.localeCompare(b)).map(([name, list]) => ({ name, note: list.join(', ') }))
}

const count = (n: number, word: string) => `${n === 0 ? 'no' : n} ${word}${n === 1 ? '' : 's'}`

/** The largest worker that is connected and, for a task, allowed in its project. */
function largestWorker(workers: Worker[], project: Project | null): Worker | null {
  const usable = workers.filter((w) => w.status !== 'offline' && (!project || project.all_workers || project.worker_ids.includes(w.id)))
  return usable.reduce<Worker | null>((best, w) => (best && best.slots_total >= w.slots_total ? best : w), null)
}

/** The programs a step on a model machine can run with. */
const toggled = (needs: string[], name: string, on: boolean): string[] => (on ? [...needs.filter((n) => n !== name), name] : needs.filter((n) => n !== name))

const USUAL_LEVELS: Effort[] = ['low', 'medium', 'high']

/** The effort of a step on a local model. "Server's choice" sends none; a saved level that is not offered stays visible. */
function LocalEffort({ id, help, value, levels, error, onChange }: { id: string; help: HelpId; value: string; levels: Effort[]; error?: string; onChange: (e: Effort | '') => void }) {
  return (
    <Field label="Effort" help={help} htmlFor={id} error={error}>
      <select id={id} value={value} onChange={(e) => onChange(e.target.value as Effort | '')}>
        <option value="">Server's choice</option>
        {value !== '' && !levels.includes(value as Effort) && <option value={value}>{EFFORT_LABEL[value as Effort] ?? value}</option>}
        {levels.map((l) => (
          <option key={l} value={l}>
            {EFFORT_LABEL[l]}
          </option>
        ))}
      </select>
    </Field>
  )
}

const MACHINE_PROGRAMS = ['opencode', 'claude', 'codex']

const BEFORE_APPROVAL = 'This runs before you approve the changes. Do not deploy to production here.'
const NO_APPROVAL = 'This runs without your approval. Do not deploy to production here.'
/** What a step without an agent and without a script does, in one line. */
const FIXED_TEXT: Partial<Record<StepType, string>> = { approval: 'The task waits for you.', pull_request: 'Pushes a branch and opens a pull request.' }

export function StepSettings({ spec, step, onChange, project, profiles, harnesses, info, issues, drafts, onDraft, more, onMore, readOnly = false }: StepSettingsProps) {
  const projectId = project?.id ?? null
  const agents = useAgents(projectId)
  const projects = useProjects()
  const workers = useWorkers()
  const machines = useLlmNodes().data ?? []
  const [preview, setPreview] = useState(false)
  const [modelGone, setModelGone] = useState('')
  const [effortGone, setEffortGone] = useState('')
  const root = useRef<HTMLDivElement>(null)
  const uid = useId()

  const set = (patch: Partial<PipelineStep>) => onChange(updateStep(spec, step.id, patch))
  /** a model belongs to one program: with another one the component's own is used, and a line says so */
  function chooseProfile(profile: string) {
    const other = info.program(profile) !== harness
    const had = step.model !== '' || step.effort !== ''
    setModelGone(other && had ? `This step had a model or effort for ${harnessLabel(harness)}. The component's own are used now.` : '')
    set(other ? { profile, model: '', effort: '' } : { profile })
  }
  /** a model of the machine: an effort it does not list is dropped, and a line says so */
  function chooseMachineModel(model: string) {
    const levels = machine?.models.find((m) => m.model === model)?.efforts ?? []
    const drop = step.effort !== '' && !levels.includes(step.effort)
    setEffortGone(drop ? `${model} has no ${EFFORT_LABEL[step.effort as Effort] ?? step.effort} level. The server's choice is used now.` : '')
    set(drop ? { model, effort: '' } : { model })
  }
  /** the model machine the step runs on; '' = the worker's own program */
  function chooseMachine(name: string) {
    setModelGone('')
    setEffortGone('')
    if (name === '') {
      set({ machine: '', model: '', profile: profiles[0] ?? '' })
      return
    }
    const m = machines.find((x) => x.name === name)
    // the model that is loaded is the natural start; nothing is chosen for the person when there is none
    const first = m?.models.find((e) => e.state === 'loaded') ?? m?.models.find((e) => e.state === 'installed') ?? m?.models[0]
    set({ machine: name, profile: step.machine !== '' && MACHINE_PROGRAMS.includes(step.profile) ? step.profile : 'opencode', model: first?.model ?? '', effort: '', subagents: [] })
  }
  const prefix = `step-${step.id}`
  const isCheck = step.type === 'check'
  const runs = runsAgent(step)
  const works = FIXED_TEXT[step.type] === undefined
  const viaMachine = step.machine !== ''
  const machine: LlmNode | undefined = machines.find((m) => m.name === step.machine)
  // the levels the machine reports for the chosen model; a saved level that is not among them stays visible, with an error
  const levels = machine?.models.find((m) => m.model === step.model)?.efforts ?? []
  const effortOff = step.effort !== '' && !!machine && !levels.includes(step.effort)
  const harness = viaMachine ? 'machine' : info.harness(step)
  // a worker's own local model: the levels its model machine reports, else the three that model servers usually take
  const ownModels = (workers.data ?? []).flatMap((w) => w.profiles).filter((p) => p.local && p.name === step.profile)
  const ownEntry = ownModels.map((p) => machines.find((m) => m.name === p.machine)?.models.find((m) => m.model === p.model)).find((e) => e !== undefined)
  const ownLevels = ownEntry ? ownEntry.efforts : USUAL_LEVELS
  const component = info.component(step)
  const hasScript = step.run.trim() !== ''

  // ---- which component ----
  const name = step.component || componentFor(step.type)
  const choices = (agents.data ?? []).filter((a) => a.kind === 'component' && a.step_type === step.type && (a.enabled || a.name === name))
  const unknown = !!agents.data && !choices.some((a) => a.name === name)

  // ---- which program: only a question when there is more than one ----
  const known = profiles.includes(step.profile)
  const profileOptions = [...new Set([...profiles, step.profile])].filter((p) => p !== '' || step.profile === '')
  const labels = profileLabels(profileOptions, (p) => harnesses?.[p] ?? p)
  const profileIssue = issues.some((i) => i.field === 'profile')
  // a worker's own local model: named by its model, and set apart from the agents
  const localModel = new Map<string, string>()
  for (const w of workers.data ?? []) for (const p of w.profiles) if (p.local && p.model && !localModel.has(p.name)) localModel.set(p.name, p.model)
  const isLocal = (p: string) => localModel.has(p) || harnesses?.[p] === 'local'
  const labelOf = (p: string, i: number) => (isLocal(p) ? `${localModel.get(p) ?? p} (on the worker)` : labels[i]!)
  const agentOptions = profileOptions.filter((p) => p !== '' && !isLocal(p))
  const localOptions = profileOptions.filter((p) => p !== '' && isLocal(p))

  // ---- the way back ----
  const goesBack = isCheck || step.type === 'reviewer'
  const outcome = outcomeOf(step)
  const targets = goesBack ? backTargets(spec, step.id) : []
  const goto = step.on_fail?.goto ?? ''
  const strange = outcome === 'back' && !targets.some((t) => t.id === goto)
  const failValue = outcome === 'back' ? `back:${goto}` : outcome
  const times = drafts.times && drafts.times.over === step.on_fail?.max ? drafts.times.message : ''

  // ---- skills, helpers, slots, secrets ----
  const hasHelpers = runs && !viaMachine && harness === 'claude'
  const unused = runs && harness === 'codex' ? step.subagents.map((n) => agents.data?.find((a) => a.name === n)?.title ?? n) : []
  const allProjects = projects.data ?? []
  const skillOptions: TagOption[] = project ? project.skills.map((s) => ({ name: s.name, note: s.description })) : byName(allProjects, (p) => p.skills.map((s) => s.name))
  const secretOptions: TagOption[] = project ? project.secrets.map((s) => ({ name: s.name })) : byName(allProjects, (p) => p.secrets.map((s) => s.name))
  const loaded = project !== null || projects.data !== undefined
  const skillMark = (n: string): TagMark | null => (!loaded || skillOptions.some((o) => o.name === n) ? null : { tone: 'error', text: project ? `This project has no skill ${n}.` : `No project has the skill ${n}.` })
  const secretMark = (n: string): TagMark | null => {
    if (!loaded || secretOptions.some((o) => o.name === n)) return null
    if (secretProblem(n)) return { tone: 'error', text: '' } // the rule itself is shown as the error of the field
    return project ? { tone: 'error', text: `${n} is not saved in this project.` } : { tone: 'warning', text: `${n} is not saved yet. Add it in Project, Settings, Secrets.` }
  }
  const largest = workers.data ? largestWorker(workers.data, project) : undefined
  const tooMany = !!largest && step.slots > largest.slots_total ? `No connected worker has ${step.slots} slots. The task would wait.` : undefined

  // ---- where each problem is shown ----
  const shown = new Set(['name'])
  const on = (yes: boolean, ...fields: string[]) => yes && fields.forEach((f) => shown.add(f))
  const showProfile = runs && !viaMachine && (profiles.length > 1 || !known || profileIssue)
  const showMachine = runs && (machines.length > 0 || viaMachine)
  // a worker is a choice only when there is one to choose
  const workerList = (workers.data ?? []).filter((w) => !project || project.all_workers || project.worker_ids.includes(w.id))
  const showWorker = (workerList.length > 0 && step.type !== 'approval') || step.worker !== ''
  const workerKnown = !workers.data || step.worker === '' || workerList.some((w) => w.name === step.worker)
  on(runs, 'component', 'model', 'effort', 'skills')
  const canAsk = step.type === 'plan' || step.type === 'agent'
  on(canAsk, 'asks')
  // the value that counts: the step's own, else its component's (a component with none never asks)
  const componentAsks: AgentAsks = component?.asks || 'never'
  const effectiveAsks: AgentAsks = step.asks || componentAsks
  on(showProfile || viaMachine, 'profile')
  on(showMachine, 'machine')
  on(showWorker, 'worker')
  // the tools a step may ask for: any step that runs an agent, and any step whose `needs` has a problem
  const showTools = runs || issues.some((i) => i.field === 'needs' || i.field === 'browser')
  on(isCheck, 'run', 'prompt', 'blocking')
  on(showTools, 'needs', 'browser')
  on(runs, 'prompt')
  on(goesBack, 'on_fail', 'on_reject')
  on(hasHelpers, 'subagents')
  on(works, 'slots', 'secrets')
  const errorOf = (...fields: string[]): string | undefined => {
    const list = [...new Set(issues.filter((i) => fields.includes(i.field)).map((i) => i.message))]
    return list.length ? list.join(' ') : undefined
  }
  const loose = [...new Set(issues.filter((i) => !shown.has(i.field)).map((i) => i.message))]

  // "More" opens by itself when something in it needs a look
  const inside = ['skills', 'subagents', 'slots', 'secrets'].filter((f) => shown.has(f))
  const needsLook =
    issues.some((i) => inside.includes(i.field)) ||
    !!drafts.slots?.message ||
    !!drafts.skills?.message ||
    !!drafts.secrets?.message ||
    !!tooMany ||
    (runs && step.skills.some((n) => skillMark(n))) ||
    (works && step.secrets.some((n) => secretMark(n)))
  const openMore = useRef(onMore)
  openMore.current = onMore
  useEffect(() => {
    if (needsLook) openMore.current(true)
  }, [needsLook, step.id])
  const summary = [
    runs && count(step.skills.length, 'skill'),
    hasHelpers && count(step.subagents.length, 'helper'),
    step.slots === -1 ? 'the whole worker' : count(step.slots, 'slot'),
    count(step.secrets.length, 'secret'),
  ]
    .filter(Boolean)
    .join(', ')

  // The first letter of "What to test" brings the fields of the agent, which stand above it, and clearing it takes them
  // away: the page scrolls by the same distance, so the text stays under the cursor.
  const promptTop = useRef<number | null>(null)
  const promptField = useRef<HTMLTextAreaElement>(null)
  useLayoutEffect(() => {
    const el = promptField.current
    if (promptTop.current !== null && el) {
      const moved = el.getBoundingClientRect().top - promptTop.current
      if (moved !== 0) window.scrollBy(0, moved)
    }
    promptTop.current = null
  }, [runs])

  const testKeys =
    step.secrets.length === 0
      ? ''
      : isCheck
        ? [runs ? "The agent can read this step's secrets and reach the internet. Use test accounts and test addresses." : '', hasScript ? 'This step runs code the agent wrote, so that code can read them. Use test keys only.' : ''].filter(Boolean).join(' ')
        : 'The agent in this step can read its secrets. Use test keys only.'
  const at = spec.steps.findIndex((s) => s.id === step.id)
  const approvedBefore = spec.steps.slice(0, at).some((s) => s.type === 'approval')
  const approvedLater = spec.steps.slice(at).some((s) => s.type === 'approval')

  return (
    <div className="step-settings" aria-label={`Settings of ${stepName(step)}`} role="group" ref={root}>
      <fieldset className="settings-fields" disabled={readOnly}>
        <StepName id={`${prefix}-name`} step={step} onName={(n) => set({ name: n })} error={errorOf('name')} />
        {loose.map((m) => (
          <p key={m} className="field-error" role="alert">
            {m}
          </p>
        ))}
        {!works && (
          <div className="label-row">
            <p>{FIXED_TEXT[step.type]}</p>
            <HelpTip id={step.type === 'approval' ? 'step.approval' : 'step.pull_request'} />
          </div>
        )}

        {runs && (
          <Field label="Component" help="step.component" htmlFor={`${prefix}-component`} error={errorOf('component')}>
            <div className="component-row">
              <select id={`${prefix}-component`} value={name} onChange={(e) => set({ component: e.target.value === componentFor(step.type) ? '' : e.target.value })}>
                {unknown && <option value={name}>{name} (does not exist)</option>}
                {!agents.data && <option value={name}>{agents.isPending ? 'Loading...' : name}</option>}
                {choices.map((a) => (
                  <option key={a.name} value={a.name}>
                    {a.enabled ? a.title : `${a.title} (switched off)`}
                  </option>
                ))}
              </select>
              <span className="component-links">
                {component && (
                  <NewTabLink to={agentPath(projectId, component.name)} label={`Open ${component.title}`}>
                    Open
                  </NewTabLink>
                )}
                <Button small onClick={() => setPreview(true)}>
                  Preview prompt
                </Button>
              </span>
            </div>
          </Field>
        )}
        {showWorker && (
          <Field
            label="Worker for this step"
            help="step.worker"
            htmlFor={`${prefix}-worker`}
            error={errorOf('worker')}
            warning={!workerKnown ? `No worker is called "${step.worker}". The task would wait.` : undefined}
          >
            <select id={`${prefix}-worker`} value={step.worker} onChange={(e) => set({ worker: e.target.value })}>
              <option value="">Task's choice</option>
              {!workerKnown && <option value={step.worker}>{step.worker}</option>}
              {workerList.map((w) => (
                <option key={w.id} value={w.name}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {showMachine && (
          <Field label="Model runs on" help="step.machine" htmlFor={`${prefix}-machine`} error={errorOf('machine')} warning={viaMachine && !machine && machines.length > 0 ? `There is no model machine called "${step.machine}".` : undefined}>
            <select id={`${prefix}-machine`} value={step.machine} onChange={(e) => chooseMachine(e.target.value)}>
              <option value="">Cloud or the worker's own model</option>
              {viaMachine && !machine && <option value={step.machine}>{step.machine}</option>}
              {machines.map((m) => (
                <option key={m.id} value={m.name}>
                  {m.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {runs && viaMachine && (
          <>
            <Field label="Runs with" help="step.profile" htmlFor={`${prefix}-profile`} error={errorOf('profile')}>
              <select id={`${prefix}-profile`} value={step.profile || 'opencode'} onChange={(e) => set({ profile: e.target.value })}>
                {MACHINE_PROGRAMS.map((p) => (
                  <option key={p} value={p}>
                    {harnessLabel(p)}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Model" help="step.machine_model" htmlFor={`${prefix}-model`} error={errorOf('model') ?? (step.model === '' ? 'Choose a model.' : undefined)}>
              <select id={`${prefix}-model`} value={step.model} onChange={(e) => chooseMachineModel(e.target.value)}>
                {step.model === '' && <option value="">Choose a model</option>}
                {step.model !== '' && machine && !machine.models.some((m) => m.model === step.model) && <option value={step.model}>{step.model} (not on this machine)</option>}
                {step.model !== '' && !machine && <option value={step.model}>{step.model}</option>}
                {(machine?.models ?? []).map((m) => (
                  <option key={m.model} value={m.model}>
                    {m.model}
                  </option>
                ))}
              </select>
              {machine && machine.models.length === 0 && (
                <span className="sub">
                  <NewTabLink to={`/llm-nodes/${machine.id}`}>Add models on the machine page</NewTabLink>
                </span>
              )}
            </Field>
            {(levels.length > 0 || step.effort !== '') && (
              <LocalEffort
                id={`${prefix}-effort`}
                help={machine?.host_kind === 'strata' ? 'step.machine_effort_strata' : 'step.machine_effort'}
                value={step.effort}
                levels={levels}
                error={errorOf('effort') ?? (effortOff ? `${step.model} does not list ${EFFORT_LABEL[step.effort as Effort] ?? step.effort} on ${step.machine}. Choose another level or the server's choice.` : undefined)}
                onChange={(effort) => {
                  setEffortGone('')
                  set({ effort })
                }}
              />
            )}
            {effortGone && (
              <span className="sub" role="status">
                {effortGone}
              </span>
            )}
          </>
        )}
        {showProfile && (
          <Field
            label="Runs with"
            help="step.profile"
            htmlFor={`${prefix}-profile`}
            error={errorOf('profile')}
            warning={!known && step.profile && (workers.data?.length ?? 0) > 0 ? `No worker has "${step.profile}". The task would wait.` : undefined}
          >
            <select id={`${prefix}-profile`} value={step.profile} onChange={(e) => chooseProfile(e.target.value)}>
              {step.profile === '' && <option value="">Choose a program</option>}
              {localOptions.length === 0
                ? profileOptions.map((p, i) =>
                    p === '' ? null : (
                      <option key={p} value={p}>
                        {labels[i]}
                      </option>
                    ),
                  )
                : (
                    <>
                      <optgroup label="Agents">
                        {agentOptions.map((p) => (
                          <option key={p} value={p}>
                            {labelOf(p, profileOptions.indexOf(p))}
                          </option>
                        ))}
                      </optgroup>
                      <optgroup label="Local models">
                        {localOptions.map((p) => (
                          <option key={p} value={p}>
                            {labelOf(p, profileOptions.indexOf(p))}
                          </option>
                        ))}
                      </optgroup>
                    </>
                  )}
            </select>
            {modelGone && (
              <span className="sub" role="status">
                {modelGone}
              </span>
            )}
          </Field>
        )}
        {/* which model runs is only known with the component */}
        {runs && !viaMachine && harness === 'local' && (ownLevels.length > 0 || step.effort !== '') && (
          <LocalEffort
            id={`${prefix}-effort`}
            help="step.local_effort"
            value={step.effort}
            levels={ownLevels}
            error={errorOf('effort') ?? (step.effort !== '' && !ownLevels.includes(step.effort) ? `This model does not list ${EFFORT_LABEL[step.effort] ?? step.effort}. Choose another level or the server's choice.` : undefined)}
            onChange={(effort) => set({ effort })}
          />
        )}
        {runs && !viaMachine && harness !== 'local' && !agents.isPending && (
          <ModelPicker
            key={`${step.id}-${harness}`}
            idPrefix={`${prefix}-model`}
            help="step.model"
            harness={harness}
            value={{ model: step.model, effort: step.effort }}
            base={component ? agentModel(component, harness) : { model: '', effort: '' }}
            baseTitle={component?.title ?? ''}
            errors={{ model: errorOf('model'), effort: errorOf('effort') }}
            onChange={(v) => {
              setModelGone('')
              set({ model: v.model, effort: v.effort })
            }}
          />
        )}

        {canAsk && (
          <Field label="Questions" help="step.asks" htmlFor={`${prefix}-asks`} error={errorOf('asks')}>
            <select id={`${prefix}-asks`} value={effectiveAsks} onChange={(e) => set({ asks: e.target.value === componentAsks ? '' : (e.target.value as AgentAsks) })}>
              {(Object.keys(ASKS_LABEL) as AgentAsks[]).map((a) => (
                <option key={a} value={a}>
                  {ASKS_LABEL[a]}
                </option>
              ))}
            </select>
          </Field>
        )}

        {isCheck && (
          <>
            <Field label="Script" help="step.script" htmlFor={`${prefix}-run`} error={errorOf('run')} warning={!hasScript && !runs && !errorOf('run') ? 'Write a script.' : undefined}>
              <textarea id={`${prefix}-run`} className="mono" rows={5} spellCheck={false} value={step.run} placeholder="make test" onChange={(e) => set({ run: e.target.value })} />
            </Field>
            {!approvedBefore && <p className="sub">{approvedLater ? BEFORE_APPROVAL : NO_APPROVAL}</p>}
            <Field label="What to test" help="step.test" htmlFor={`${prefix}-prompt`} error={errorOf('prompt')}>
              <textarea
                id={`${prefix}-prompt`}
                ref={promptField}
                rows={4}
                value={step.prompt}
                placeholder="Open http://127.0.0.1:3000, sign in as test@example.com, create a note, reload, check that it is still there."
                onChange={(e) => {
                  promptTop.current = e.target.getBoundingClientRect().top
                  onChange(setPrompt(spec, step.id, e.target.value, profiles[0] ?? 'claude'))
                }}
              />
            </Field>
          </>
        )}

        {showTools && (
          <div className="field" role="group" aria-label="Tools">
            <span className="field-label">Tools</span>
            <div className="label-row">
              <label className="check-row">
                <input
                  type="checkbox"
                  checked={step.browser !== false}
                  onChange={(e) => set(e.target.checked ? { browser: undefined } : { browser: false, needs: toggled(step.needs, 'browser', false) })}
                />
                <span>Browser</span>
              </label>
              <HelpTip id="step.browser" />
            </div>
            {step.browser !== false && (
              <div className="label-row">
                <label className="check-row">
                  <input type="checkbox" checked={step.needs.includes('browser')} onChange={(e) => set({ needs: toggled(step.needs, 'browser', e.target.checked) })} />
                  <span>Only on a worker with a browser</span>
                </label>
                <HelpTip id="step.browser_only" />
              </div>
            )}
            {errorOf('needs', 'browser') && (
              <div className="field-error" role="alert">
                {errorOf('needs', 'browser')}
              </div>
            )}
          </div>
        )}

        {goesBack && (
          <Field label={isCheck ? 'If it finds problems' : 'If it asks for changes'} help="step.back" htmlFor={`${prefix}-fail`} error={[times, errorOf('on_fail', 'on_reject', 'blocking')].filter(Boolean).join(' ') || undefined}>
            <div className="back-row">
              <select
                id={`${prefix}-fail`}
                value={failValue}
                onChange={(e) => {
                  const v = e.target.value
                  onChange(v.startsWith('back:') ? setOutcome(spec, step.id, 'back', { goto: v.slice(5) }) : setOutcome(spec, step.id, v as Outcome))
                }}
              >
                {strange && <option value={failValue}>Back to {goto ? stepNameOf(spec, goto) : '?'}</option>}
                {targets.map((t) => (
                  <option key={t.id} value={`back:${t.id}`}>
                    Back to {stepName(t)}
                  </option>
                ))}
                <option value="stop">Stop the task</option>
                {isCheck && <option value="report">Only report</option>}
              </select>
              {outcome === 'back' && (
                <span className="times">
                  <NumberText
                    id={`${prefix}-times`}
                    label="Times"
                    value={step.on_fail?.max ?? usualReturns(step.type)}
                    min={1}
                    max={MAX_RETURNS}
                    onChange={(max) => onChange(setOutcome(spec, step.id, 'back', { max }))}
                    draft={drafts.times && { ...drafts.times, message: numberProblem(1, MAX_RETURNS) }}
                    onDraft={(d) => onDraft('times', d)}
                  />
                  <span aria-hidden="true">{step.on_fail?.max === 1 ? 'time' : 'times'}</span>
                </span>
              )}
            </div>
          </Field>
        )}

        {runs && !isCheck && (
          <Field label="Extra instructions" help="step.prompt" htmlFor={`${prefix}-prompt`} error={errorOf('prompt')}>
            <textarea id={`${prefix}-prompt`} rows={3} value={step.prompt} onChange={(e) => set({ prompt: e.target.value })} />
          </Field>
        )}
      </fieldset>

      {works && (
        <div className="step-more">
          <button type="button" className="step-more-toggle" aria-expanded={more} aria-controls={`${uid}-more`} onClick={() => onMore(!more)}>
            {more ? <ChevronDown size={16} aria-hidden="true" /> : <ChevronRight size={16} aria-hidden="true" />}
            <span>
              <span className="strong">More</span>
              <span className="muted">: {summary}</span>
            </span>
          </button>
          {testKeys && (
            <p className="field-warning">
              <AlertTriangle size={14} aria-hidden="true" />
              <span>{testKeys}</span>
            </p>
          )}
          <fieldset id={`${uid}-more`} className="settings-fields" disabled={readOnly} hidden={!more}>
            {more && (
              <>
                {runs && (
                  <TagInput
                    id={`${prefix}-skills`}
                    label="Skills"
                    help="step.skills"
                    value={step.skills}
                    options={skillOptions}
                    empty={project ? 'This project has no skills yet.' : 'No project has a skill yet.'}
                    problem={(t) => (loaded && !skillOptions.some((o) => o.name === t) ? `There is no skill '${t}'. Choose one from the list.` : null)}
                    mark={skillMark}
                    draft={drafts.skills}
                    onDraft={(d) => onDraft('skills', d)}
                    error={errorOf('skills')}
                    onChange={(skills) => set({ skills })}
                  />
                )}
                {hasHelpers && <HelpersField step={step} projectId={projectId} info={info} set={set} error={errorOf('subagents')} />}
                {unused.length > 0 && (
                  <p className="sub">
                    Codex steps run without helpers. {listed(unused)} {unused.length === 1 ? 'is' : 'are'} not used here.
                  </p>
                )}
                <SlotsInput
                  id={`${prefix}-slots`}
                  value={step.slots}
                  onChange={(slots) => set({ slots })}
                  draft={drafts.slots}
                  onDraft={(d) => onDraft('slots', d)}
                  largest={largest === undefined ? null : largest === null ? 'No worker is connected.' : `Largest worker: ${count(largest.slots_total, 'slot')} (${largest.name})`}
                  warning={tooMany}
                  error={errorOf('slots')}
                />
                <TagInput
                  id={`${prefix}-secrets`}
                  label="Secrets"
                  help="step.secrets"
                  value={step.secrets}
                  options={secretOptions}
                  empty={project ? 'This project has no secrets yet. Type a name.' : 'No project has a secret yet. Type a name.'}
                  allowNew
                  problem={secretProblem}
                  clean={secretText}
                  mark={secretMark}
                  draft={drafts.secrets}
                  onDraft={(d) => onDraft('secrets', d)}
                  error={errorOf('secrets')}
                  onChange={(secrets) => set({ secrets })}
                >
                  {project && step.secrets.some((n) => secretMark(n)) && (
                    <span className="sub">
                      <NewTabLink to={`/projects/${project.id}/settings`}>Open the secrets of the project</NewTabLink>
                    </span>
                  )}
                </TagInput>
              </>
            )}
          </fieldset>
        </div>
      )}

      {preview && (
        <PromptPreview
          projectId={projectId}
          spec={spec}
          stepId={step.id}
          draft={null}
          onEditStep={() => {
            setPreview(false)
            // after the dialog has given the focus back
            setTimeout(() => document.getElementById(`${prefix}-prompt`)?.focus(), 0)
          }}
          onClose={() => setPreview(false)}
        />
      )}
    </div>
  )
}

function stepNameOf(spec: Spec, id: string): string {
  const s = spec.steps.find((x) => x.id === id)
  return s ? stepName(s) : id
}
