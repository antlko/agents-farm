// Editing the steps of a pipeline, saved or for one task. Pure functions on the Spec; the server checks the rules.
import type { AgentAsks, OnFail, PipelineStep, Spec, StepType } from '../api/types'
import { LIMITS } from '../api/types'
import { componentFor } from '../api/models'

export function defaultStepName(type: StepType): string {
  switch (type) {
    case 'plan':
      return 'Plan'
    case 'agent':
      return 'Code'
    case 'check':
      return 'Tests'
    case 'reviewer':
      return 'Review'
    case 'approval':
      return 'Approve'
    case 'pull_request':
      return 'Pull request'
  }
}

export function stepName(s: PipelineStep): string {
  return s.name || defaultStepName(s.type)
}

function idx(spec: Spec, id: string): number {
  return spec.steps.findIndex((s) => s.id === id)
}

function uniqueId(spec: Spec, base: string): string {
  const ids = new Set(spec.steps.map((s) => s.id))
  if (!ids.has(base)) return base
  let n = 2
  while (ids.has(`${base}${n}`)) n++
  return `${base}${n}`
}

function uniqueName(spec: Spec, base: string): string {
  const names = new Set(spec.steps.map(stepName))
  if (!names.has(base)) return base
  let n = 2
  while (names.has(`${base} ${n}`)) n++
  return `${base} ${n}`
}

/** The agent steps a check or a review may send the task back to: earlier ones, and none across a pull request. */
export function backTargets(spec: Spec, id: string): PipelineStep[] {
  const before = spec.steps.slice(0, Math.max(0, idx(spec, id)))
  const push = before.findIndex((s) => s.type === 'pull_request')
  return before.slice(push + 1).filter((s) => s.type === 'agent')
}

/** What a change of the list did. `spec` is the one that came in when nothing was changed; `note` says what happened. */
export interface StepChange {
  spec: Spec
  note: string
}

/**
 * Repairs every way back that the change from `before` to `after` broke: it goes to the nearest earlier agent step, or
 * nowhere when there is none. One that was wrong already stays as it is: its error is shown at its field.
 */
function repairBacks(before: Spec, after: Spec): StepChange {
  const notes: string[] = []
  const works = (spec: Spec, s: PipelineStep) => backTargets(spec, s.id).some((t) => t.id === s.on_fail?.goto)
  const steps = after.steps.map((s) => {
    if (!s.on_fail || works(after, s) || !works(before, s)) return s
    const near = backTargets(after, s.id).at(-1)
    notes.push(near ? `${stepName(s)} now goes back to ${stepName(near)}.` : `${stepName(s)} no longer goes back.`)
    return { ...s, on_fail: near ? { ...s.on_fail, goto: near.id } : null }
  })
  return { spec: notes.length ? { ...after, steps } : after, note: notes.join(' ') }
}
const sentences = (...parts: string[]) => parts.filter(Boolean).join(' ')

/** What a new step is: a component (it brings the type), or one of the steps without an agent. */
export type NewStep = { component: { name: string; title: string; step_type: StepType } } | { type: 'check' | 'approval' | 'pull_request' }

export const TESTER_PROMPT = 'Use the result and check that it does what the task asks.'
const NEW_ID: Record<StepType, string> = { plan: 'plan', agent: 'code', check: 'test', reviewer: 'review', approval: 'approve', pull_request: 'pr' }

/** How often a check or a review sends the task back when nothing else is chosen. */
export const usualReturns = (type: StepType): number => (type === 'reviewer' ? 2 : 3)

/** The profile of the nearest step before `at` that runs an agent, else of the nearest one after it. */
function nearestProfile(spec: Spec, at: number): string {
  const near = [...spec.steps.slice(0, at).reverse(), ...spec.steps.slice(at)]
  return near.find((s) => s.profile)?.profile ?? ''
}

/**
 * Adds a step after `afterId` (null = as the first one). Never refused: what is wrong afterwards is shown as an error.
 * `helpers` gives the helpers a plan or agent step of this profile starts with.
 */
export function addStep(spec: Spec, afterId: string | null, what: NewStep, firstProfile: string, helpers: (profile: string) => string[] = () => []): StepChange & { id: string } {
  const at = afterId === null ? 0 : idx(spec, afterId) < 0 ? spec.steps.length : idx(spec, afterId) + 1
  const component = 'component' in what ? what.component : null
  const type = 'component' in what ? what.component.step_type : what.type
  const id = uniqueId(spec, NEW_ID[type])
  const profile = component ? nearestProfile(spec, at) || firstProfile : ''
  const step: PipelineStep = {
    id,
    type,
    component: component && component.name !== componentFor(type) ? component.name : '',
    name: uniqueName(spec, component?.title || defaultStepName(type)),
    profile,
    worker: '',
    machine: '',
    prompt: component && type === 'check' ? TESTER_PROMPT : '',
    run: '',
    slots: 1,
    needs: [],
    secrets: [],
    on_fail: null,
    model: '',
    effort: '',
    asks: '',
    skills: [],
    subagents: component && (type === 'plan' || type === 'agent') ? helpers(profile) : [],
    blocking: true,
  }
  const added: Spec = { ...spec, steps: [...spec.steps.slice(0, at), step, ...spec.steps.slice(at)] }
  const target = type === 'check' || type === 'reviewer' ? backTargets(added, id).at(-1) : undefined
  if (target) step.on_fail = { goto: target.id, max: usualReturns(type) }
  const r = repairBacks(spec, added) // a pull request between a check and its agent step cuts the way back
  return { spec: r.spec, note: sentences(`${stepName(step)} added.`, r.note), id }
}

const works = (s: PipelineStep) => s.type !== 'approval' && s.type !== 'pull_request'

/** Removes a step. Only the last step that does work stays. */
export function removeStep(spec: Spec, id: string): StepChange {
  const s = spec.steps[idx(spec, id)]
  if (!s) return { spec, note: '' }
  if (works(s) && spec.steps.filter(works).length === 1) return { spec, note: 'A pipeline needs at least one step that does work.' }
  const r = repairBacks(spec, { ...spec, steps: spec.steps.filter((x) => x.id !== id) })
  return { spec: r.spec, note: sentences(`${stepName(s)} removed.`, r.note) }
}

/** Moves a step so that it ends up at `index`. Dragging and Alt with an arrow both call this. */
export function moveStepTo(spec: Spec, id: string, index: number): StepChange {
  const from = idx(spec, id)
  const s = spec.steps[from]
  if (!s || index === from) return { spec, note: '' }
  if (index < 0) return { spec, note: `${stepName(s)} is already the first step.` }
  if (index >= spec.steps.length) return { spec, note: `${stepName(s)} is already the last step.` }
  const steps = [...spec.steps]
  steps.splice(from, 1)
  steps.splice(index, 0, s)
  const r = repairBacks(spec, { ...spec, steps })
  return { spec: r.spec, note: sentences(`${stepName(s)} moved to position ${index + 1} of ${steps.length}.`, r.note) }
}

export function updateStep(spec: Spec, id: string, patch: Partial<PipelineStep>): Spec {
  return { ...spec, steps: spec.steps.map((s) => (s.id === id ? { ...s, ...patch } : s)) }
}

/** Whether a step may stop once and wait for an answer. `usual` is what its component says ('' = never). */
function mayAsk(spec: Spec, i: number, usual: (s: PipelineStep) => AgentAsks | ''): boolean {
  const s = spec.steps[i]!
  if (s.type !== 'plan' && s.type !== 'agent') return false
  const asks = s.asks || usual(s) || 'never'
  return asks === 'once' || (asks === 'unless_planned' && !spec.steps.slice(0, i).some((x) => x.type === 'plan'))
}

/** True when a plan or agent step of the pipeline may stop with a question. */
export function pipelineAsks(spec: Spec, usual: (s: PipelineStep) => AgentAsks | ''): boolean {
  return spec.steps.some((_, i) => mayAsk(spec, i, usual))
}

/**
 * Turns the questions of a whole pipeline off or on. Off: no step may ask. On: every step is as in `saved` again; when
 * none asks there either, the plan, else the first agent step, may ask once.
 */
export function setPipelineAsks(spec: Spec, on: boolean, saved: Spec | null, usual: (s: PipelineStep) => AgentAsks | ''): Spec {
  const value = (s: PipelineStep, asks: AgentAsks): PipelineStep => ({ ...s, asks: (usual(s) || 'never') === asks ? '' : asks })
  if (!on) return { ...spec, steps: spec.steps.map((s, i) => (mayAsk(spec, i, usual) ? value(s, 'never') : s)) }
  const back = { ...spec, steps: spec.steps.map((s) => ({ ...s, asks: saved?.steps.find((x) => x.id === s.id && x.type === s.type)?.asks ?? s.asks })) }
  if (pipelineAsks(back, usual)) return back
  const first = back.steps.find((s) => s.type === 'plan') ?? back.steps.find((s) => s.type === 'agent')
  return { ...back, steps: back.steps.map((s) => (s === first ? value(s, 'once') : s)) }
}

export function specChanged(a: Spec, b: Spec): boolean {
  return JSON.stringify(a.steps) !== JSON.stringify(b.steps)
}

/** True for the steps that start an agent: plan, agent, reviewer, and a check whose prompt is not blank (spec 4.1). */
export function runsAgent(s: PipelineStep): boolean {
  return s.type === 'plan' || s.type === 'agent' || s.type === 'reviewer' || (s.type === 'check' && s.prompt.trim() !== '')
}

/** A check without a prompt cannot have an agent's settings: the parser refuses them alone (spec 8.6). */
export function clearAgentSettings(s: PipelineStep): PipelineStep {
  const { browser: _browser, ...rest } = s
  return { ...rest, component: '', profile: '', machine: '', model: '', effort: '', asks: '', skills: [], subagents: [], needs: s.needs.filter((n) => n !== 'browser') }
}

/** The text of a check's prompt changed. Going from none to some gives it a profile; clearing it clears the rest. */
export function setPrompt(spec: Spec, id: string, prompt: string, defaultProfile: string): Spec {
  const s = spec.steps.find((x) => x.id === id)
  if (!s) return spec
  if (s.type !== 'check') return updateStep(spec, id, { prompt })
  if (prompt.trim() === '') return updateStep(spec, id, { ...clearAgentSettings(s), prompt })
  return updateStep(spec, id, { prompt, profile: s.profile || defaultProfile })
}

/** What a check or a review does when it finds problems. */
export type Outcome = 'back' | 'stop' | 'report'
export function outcomeOf(s: PipelineStep): Outcome {
  if (!s.blocking) return 'report'
  return s.on_fail ? 'back' : 'stop'
}

/** Sets it. Without a target `back` keeps the one the step has, else it takes the nearest earlier agent step. */
export function setOutcome(spec: Spec, id: string, outcome: Outcome, to: Partial<OnFail> = {}): Spec {
  const s = spec.steps[idx(spec, id)]
  if (!s || (s.type !== 'check' && s.type !== 'reviewer')) return spec
  if (outcome === 'report') return s.type === 'check' ? updateStep(spec, id, { blocking: false, on_fail: null }) : spec
  if (outcome === 'stop') return updateStep(spec, id, { blocking: true, on_fail: null })
  const goto = to.goto || s.on_fail?.goto || backTargets(spec, id).at(-1)?.id
  if (!goto) return spec
  return updateStep(spec, id, { blocking: true, on_fail: { goto, max: to.max ?? s.on_fail?.max ?? usualReturns(s.type) } })
}

/** Small marks in the row of a step: the way back, "only reports", "browser". */
export function stepChips(s: PipelineStep, spec: Spec): string[] {
  const chips: string[] = []
  if (s.on_fail && s.blocking) {
    const target = spec.steps.find((x) => x.id === s.on_fail!.goto)
    chips.push(`back to ${target ? stepName(target) : s.on_fail.goto || '?'}, ${s.on_fail.max}x`)
  }
  if (s.type === 'check' && !s.blocking) chips.push('only reports')
  if (s.needs.includes('browser')) chips.push('browser')
  return chips
}

/** What runs a step, one line for its row. `agent` is the text for the agent ("Coder, Opus 5.6, high"), used when the step runs one. */
export function stepRuns(s: PipelineStep, agent: string): string {
  switch (s.type) {
    case 'plan':
    case 'agent':
    case 'reviewer':
      return agent
    case 'check': {
      const script = s.run.split('\n').find((l) => l.trim())
      if (s.prompt.trim()) return script ? `Script, then ${agent}` : agent
      return script ?? 'Add a script or a prompt'
    }
    case 'approval':
      return 'You'
    case 'pull_request':
      return 'To base branch'
  }
}

/** A one-step pipeline that runs a component, to ask the preview endpoint what its prompt looks like. */
export function samplePipeline(type: StepType, component = '', profile = 'claude'): Spec {
  const step: PipelineStep = {
    id: 'step',
    type,
    component,
    name: defaultStepName(type),
    profile,
    worker: '',
    machine: '',
    prompt: type === 'check' ? '(what to test)' : '',
    run: '',
    slots: 1,
    needs: [],
    secrets: [],
    on_fail: null,
    model: '',
    effort: '',
    asks: '',
    skills: [],
    subagents: [],
    blocking: true,
  }
  return { name: 'Preview', description: '', on_node_lost: '', steps: [step] }
}

const same = (a: unknown, b: unknown): boolean => JSON.stringify(a) === JSON.stringify(b)

/** Two specs that mean the same: a step without a name has the usual one. */
export function sameSpec(a: Spec, b: Spec): boolean {
  const norm = (s: Spec) => ({ ...s, steps: s.steps.map((x) => ({ ...x, name: stepName(x) })) })
  return a === b || same(norm(a), norm(b))
}

/** The fields of `mine`, where the form changed them, over those of `theirs`. */
function mergeFields<T extends object>(base: T, mine: T, theirs: T): T {
  const out = { ...theirs }
  for (const k of Object.keys(mine) as (keyof T)[]) if (!same(mine[k], base[k])) out[k] = mine[k]
  return out
}

/**
 * A form change took `base` to `mine`; meanwhile the text was edited and now means `theirs`. Carries the form's change
 * onto the new text: when the text change did not alter the steps, `mine` is right as it is; when the same steps are
 * there, a field the form changed keeps the form's value and every other field the text's, also inside a step; otherwise
 * null (the change cannot be carried over safely). `changedTwice` names the fields that both sides changed.
 */
export function rebaseSpec(base: Spec, mine: Spec, theirs: Spec): Spec | null {
  if (same(theirs, base)) return mine
  const ids = (s: Spec) => s.steps.map((x) => x.id).join('\n')
  if (ids(base) !== ids(mine) || ids(base) !== ids(theirs)) return null
  const { steps, ...top } = theirs
  return { ...mergeFields({ ...base, steps: [] }, { ...mine, steps: [] }, { ...top, steps: [] }), steps: steps.map((t, i) => mergeFields(base.steps[i]!, mine.steps[i]!, t)) }
}

/** The names of the fields on the page. */
const TOP_FIELD: Record<Exclude<keyof Spec, 'steps'>, string> = { name: 'Name', description: 'What it does', on_node_lost: 'If a worker disappears' }
function stepField(k: keyof PipelineStep, type: StepType): string {
  switch (k) {
    case 'name':
      return 'Step name'
    case 'component':
      return 'Component'
    case 'profile':
      return 'Runs with'
    case 'worker':
      return 'Worker for this step'
    case 'machine':
      return 'Model machine'
    case 'model':
      return 'Model'
    case 'effort':
      return 'Effort'
    case 'asks':
      return 'Questions'
    case 'prompt':
      return type === 'check' ? 'What to test' : 'Extra instructions'
    case 'run':
      return 'Script'
    case 'needs':
    case 'browser':
      return 'Tools'
    case 'on_fail':
    case 'blocking':
      return type === 'check' ? 'If it finds problems' : 'If it asks for changes'
    case 'skills':
      return 'Skills'
    case 'subagents':
      return 'Helpers'
    case 'slots':
      return 'Slots'
    case 'secrets':
      return 'Secrets'
    case 'id':
    case 'type':
      return k
  }
}

/** The fields that form and text changed to different values since `base`: `rebaseSpec` keeps the form's. "Model of Code" */
export function changedTwice(base: Spec, mine: Spec, theirs: Spec): string[] {
  const both = <T extends object>(b: T, m: T, t: T) => (Object.keys(m) as (keyof T)[]).filter((k) => !same(m[k], b[k]) && !same(t[k], b[k]) && !same(m[k], t[k]))
  const out = both(base, mine, theirs).flatMap((k) => (k === 'steps' ? [] : [TOP_FIELD[k]]))
  theirs.steps.forEach((t, i) => {
    const b = base.steps[i]
    const m = mine.steps[i]
    if (b && m) out.push(...both(b, m, t).map((k) => `${stepField(k, t.type)} of ${stepName(t)}`))
  })
  return [...new Set(out)]
}

/** The first free name after this one: Default, Default 2, Default 3 ... The server does not tell capitals from small letters. */
export function copyName(name: string, taken: string[]): string {
  const used = new Set(taken.map((t) => t.toLowerCase()))
  const root = name.replace(/ \d+$/, '')
  for (let n = 2; ; n++) {
    const end = ` ${n}`
    const next = `${root.slice(0, LIMITS.pipelineName - end.length).trimEnd()}${end}`
    if (!used.has(next.toLowerCase())) return next
  }
}

// ---- what may be typed into a field ----

export const problemsText = (n: number): string => (n === 1 ? '1 problem' : `${n} problems`)

/** The number a text means, or null when it cannot be one here. A number above `max` is one: the rules answer for it. */
export function wholeNumber(text: string, min: number): number | null {
  const t = text.trim()
  return /^\d{1,6}$/.test(t) && Number(t) >= min ? Number(t) : null
}
export const numberProblem = (min: number, max: number): string => `Use a whole number from ${min} to ${max}.`
export const MAX_SLOTS = LIMITS.slots
export const MAX_RETURNS = 10

/** The server's rule for a secret name. */
const SECRET_NAME = /^[A-Z][A-Z0-9_]{0,63}$/
/** Small Latin letters become capitals; every other letter stays, so that a wrong one can be named. */
export const secretText = (text: string): string => text.replace(/[a-z]/g, (c) => c.toUpperCase())

/** Why a text cannot be the name of a secret, or null. */
export function secretProblem(text: string): string | null {
  if (SECRET_NAME.test(text)) return null
  if (/^[A-Z][A-Z0-9_]*$/.test(text)) return 'A name has at most 64 characters.'
  const rule = 'Use capital letters, digits and "_", starting with a letter, for example STRIPE_KEY.'
  // a letter of another alphabet can look exactly like a Latin one
  const at = [...text].findIndex((c) => /\p{L}/u.test(c) && !/[A-Za-z]/.test(c))
  if (at < 0) return rule
  return `${rule} ${at === 0 ? 'The first character' : `Character ${at + 1}`} is not a Latin letter.`
}
