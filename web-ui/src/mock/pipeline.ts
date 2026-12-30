// The mock's version of the Go package pipeline: reads a pipeline text, checks every rule of the specification with the
// server's words, lists the warnings, finds the lines of each step and writes a wanted spec into a text. When the two
// differ, the server is right.
import type { Agent, AgentAsks, AgentFiles, Effort, NodeLostPolicy, PipelineError, PipelineStep, PipelineWarning, PipelineWarningCode, Spec, StepRange, StepType, ValidateResponse } from '../api/types'
import { LIMITS } from '../api/types'
import { componentFor } from '../api/models'
import { parseYaml, tagOf, writeScalar, YamlError, type YEntry, type YMap, type YNode } from './yaml'

const TYPES: StepType[] = ['plan', 'agent', 'check', 'reviewer', 'approval', 'pull_request']
const EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max']
const ASKS = ['never', 'once', 'unless_planned']
const NAME: Record<StepType, string> = { plan: 'Plan', agent: 'Code', check: 'Tests', reviewer: 'Review', approval: 'Approve', pull_request: 'Pull request' }
const STEP_KEYS = ['id', 'type', 'component', 'name', 'profile', 'worker', 'machine', 'prompt', 'run', 'slots', 'needs', 'secrets', 'model', 'effort', 'asks', 'skills', 'subagents', 'blocking', 'browser', 'on_fail', 'on_reject']
const NAME_RE = /^[a-z][a-z0-9-]{0,63}$/
export const CANNOT_EDIT = 'This YAML cannot be edited from the form. Edit the text instead.'

export const stepRunsAgent = (s: Pick<PipelineStep, 'type' | 'prompt'>): boolean => s.type === 'plan' || s.type === 'agent' || s.type === 'reviewer' || (s.type === 'check' && s.prompt.trim() !== '')

/** A step with every field, as the server normalises it. */
export function makeStep(id: string, type: StepType, extra: Partial<PipelineStep> = {}): PipelineStep {
  return { id, type, component: '', name: NAME[type] ?? type, profile: '', worker: '', machine: '', prompt: '', run: '', slots: 1, needs: [], secrets: [], on_fail: null, model: '', effort: '', asks: '', skills: [], subagents: [], blocking: true, ...extra }
}

// ---- where things are ----
interface Positions {
  top: Record<string, number>
  steps: { line: number; fields: Record<string, number> }[]
}
const topLine = (p: Positions | null, k: string) => (p ? (p.top[k] ?? p.top.steps ?? 0) : 0)
const stepLine = (p: Positions | null, i: number, k: string) => (p?.steps[i] ? (p.steps[i].fields[k] ?? p.steps[i].line) : 0)
const wrote = (p: Positions | null, i: number, k: string) => p?.steps[i]?.fields[k] !== undefined

const byLine = <T extends { line: number }>(l: T[]): T[] => l.map((e, i) => [e, i] as const).sort((a, b) => a[0].line - b[0].line || a[1] - b[1]).map(([e]) => e)

// ---- reading ----
interface Read {
  spec: Spec | null
  pos: Positions
  errors: PipelineError[]
}

export function readPipeline(src: string): Read {
  const pos: Positions = { top: {}, steps: [] }
  const errors: PipelineError[] = []
  let step = ''
  let field = ''
  const add = (line: number, message: string) => errors.push({ line, step, field, message })
  let root: YNode | null
  try {
    root = parseYaml(src)
  } catch (e) {
    if (!(e instanceof YamlError)) throw e
    const message = e.message === 'more than one document' ? "Only one YAML document is allowed. Remove the extra '---' section." : `Invalid YAML: ${e.message}`
    return { spec: null, pos, errors: [{ line: e.line, step: '', field: '', message }] }
  }
  if (!root) return { spec: null, pos, errors: [{ line: 1, step: '', field: '', message: 'The pipeline is empty. Start from the Default pipeline.' }] }

  const entries = (n: YNode, where: string): YEntry[] => {
    if (n.kind === 'scalar' && n.alias) {
      add(n.line, 'Anchors and aliases are not supported in a pipeline.')
      return []
    }
    if (n.kind !== 'map') {
      add(n.line, `${where} must be a mapping of 'key: value' lines.`)
      return []
    }
    const seen = new Set<string>()
    return n.entries.filter((e) => {
      if (seen.has(e.key)) add(e.line, `The key '${e.key}' appears twice. Keep one.`)
      return !seen.has(e.key) && !!seen.add(e.key)
    })
  }
  const text = (n: YNode, key: string, empty: boolean): string => {
    if (n.kind !== 'scalar') {
      add(n.line, `'${key}' must be text.`)
      return ''
    }
    if (tagOf(n) !== 'null') return n.text
    if (!empty) add(n.line, `'${key}' is empty. Give it a value.`)
    return ''
  }
  const list = (n: YNode, key: string): string[] => {
    if (n.kind === 'scalar' && tagOf(n) === 'null') return []
    if (n.kind !== 'seq') {
      add(n.line, `'${key}' must be a list, for example: ${key}: [A, B]`)
      return []
    }
    return n.items.map((x) => text(x, key, false)).filter(Boolean)
  }
  const unknown = (e: YEntry, allowed: string[]) => {
    if (e.key === 'skill') return add(e.line, '"skill" is not a field. Use skills: [name].')
    const why: Record<string, string> = {
      visual_test: "'visual_test' is not supported in this version.",
      output: "'output' is not supported in this version.",
      when: "'when' (conditional steps) is not supported in this version.",
      project: "'project' is not set in the pipeline. Choose the project when you create a task.",
      nodes: "'nodes' is not set in the pipeline. Choose workers in the project settings, or pick one worker when you create a task.",
    }
    add(e.line, why[e.key] ?? `Unknown key '${e.key}'. Allowed here: ${allowed.join(', ')}.`)
  }

  const readStep = (n: YNode, line: number): PipelineStep => {
    const fields: Record<string, number> = {}
    pos.steps.push({ line, fields })
    const idNode = n.kind === 'map' ? n.entries.find((e) => e.key === 'id')?.value : undefined
    step = idNode?.kind === 'scalar' ? idNode.text : ''
    const st = makeStep('', '' as StepType, { name: '' })
    for (const e of entries(n, 'A step')) {
      fields[e.key] = e.line
      field = e.key
      switch (e.key) {
        case 'id': st.id = text(e.value, 'id', false); break
        case 'type': st.type = text(e.value, 'type', true) as StepType; break
        case 'component': case 'name': case 'profile': case 'worker': case 'machine': case 'prompt': case 'run': case 'model':
          st[e.key] = text(e.value, e.key, true)
          break
        case 'effort': st.effort = text(e.value, 'effort', true) as Effort | ''; break
        case 'asks': st.asks = text(e.value, 'asks', true) as AgentAsks | ''; break
        case 'needs': case 'secrets': case 'skills': case 'subagents':
          st[e.key] = list(e.value, e.key)
          break
        case 'slots':
          if (e.value.kind === 'scalar' && tagOf(e.value) === 'int') st.slots = Number(e.value.text) < 1 ? -2 : Number(e.value.text)
          else if (e.value.kind === 'scalar' && e.value.text === 'all') st.slots = -1
          else add(e.value.line, `slots must be a whole number from 1 to ${LIMITS.slots}, or 'all' for the whole worker.`)
          break
        case 'blocking':
          if (e.value.kind === 'scalar' && tagOf(e.value) === 'bool') st.blocking = /^t/i.test(e.value.text)
          else add(e.value.line, "'blocking' must be true or false.")
          break
        case 'browser':
          if (e.value.kind === 'scalar' && tagOf(e.value) === 'bool') {
            if (/^t/i.test(e.value.text)) delete st.browser
            else st.browser = false
          } else add(e.value.line, "'browser' must be true or false.")
          break
        case 'on_fail': case 'on_reject': {
          if (st.on_fail) {
            add(e.line, "Use either 'on_fail' (check) or 'on_reject' (review), not both.")
            break
          }
          const of = { goto: '', max: 0 }
          for (const x of entries(e.value, `'${e.key}'`)) {
            fields[`${e.key}.${x.key}`] = x.line
            if (x.key === 'goto') of.goto = text(x.value, 'goto', true)
            else if (x.key === 'max') {
              if (x.value.kind === 'scalar' && tagOf(x.value) === 'int') of.max = Number(x.value.text)
              else add(x.value.line, "'max' must be a whole number from 1 to 10.")
            } else unknown(x, ['goto', 'max'])
          }
          st.on_fail = of
          break
        }
        default: unknown(e, STEP_KEYS)
      }
    }
    step = ''
    field = ''
    return st
  }

  const spec: Spec = { name: '', description: '', on_node_lost: '', steps: [] }
  for (const e of entries(root, 'The pipeline')) {
    pos.top[e.key] = e.line
    field = e.key === 'steps' ? '' : e.key
    if (e.key === 'name') spec.name = text(e.value, 'name', true)
    else if (e.key === 'description') spec.description = text(e.value, 'description', true)
    else if (e.key === 'on_node_lost') spec.on_node_lost = text(e.value, 'on_node_lost', true) as NodeLostPolicy | ''
    else if (e.key === 'steps') {
      const v = e.value
      if (v.kind === 'scalar' && tagOf(v) === 'null') spec.steps = [] // `steps:` with nothing after it
      else if (v.kind !== 'seq') add(v.line, "'steps' must be a list. Start each step with '- '.")
      else spec.steps = v.items.map((n, i) => readStep(n, v.starts[i] ?? n.line))
    } else {
      field = ''
      unknown(e, ['name', 'description', 'on_node_lost', 'steps'])
    }
  }
  field = ''
  if (pos.top.steps === undefined && errors.length === 0) add(root.line, "The pipeline has no 'steps:' list.")
  if (errors.length > 0) return { spec: null, pos, errors: byLine(errors) }
  for (const s of spec.steps) s.name ||= NAME[s.type] ?? s.type
  const found = checkSpec(spec, pos)
  const ids = spec.steps.map((s) => s.id)
  if (ids.includes('') || new Set(ids).size < ids.length) return { spec: null, pos, errors: found }
  for (const s of spec.steps) if (s.slots === -2) s.slots = 0 // a number below 1: the text keeps it until the form sets another
  return { spec, pos, errors: found }
}

// ---- rules ----
export function checkSpec(s: Spec, p: Positions | null = null): PipelineError[] {
  const out: PipelineError[] = []
  const whole = (field: string, message: string) => out.push({ line: topLine(p, field || 'steps'), step: '', field, message })
  if (!s.name.trim()) whole('name', 'The pipeline needs a name. Add a line like: name: My pipeline')
  else if ([...s.name].length > LIMITS.pipelineName) whole('name', `The pipeline name is too long (at most ${LIMITS.pipelineName} characters).`)
  if (s.on_node_lost && !['ask', 'wait', 'retry'].includes(s.on_node_lost)) whole('on_node_lost', `on_node_lost must be one of: ask, wait, retry (not '${s.on_node_lost}').`)
  if ([...s.description].length > LIMITS.pipelineDescription || /[\r\n]/.test(s.description)) whole('description', `The description must be one line of at most ${LIMITS.pipelineDescription} characters.`)
  if (s.steps.length === 0) {
    whole('', "The pipeline has no steps. Add a step under 'steps:'.")
    return byLine(out)
  }
  if (s.steps.length > LIMITS.pipelineSteps) whole('', `Too many steps (at most ${LIMITS.pipelineSteps}).`)

  const seen = new Map<string, number>()
  let agentBefore = false
  let works = false
  let unknown = false
  let pr = -1
  s.steps.forEach((st, i) => {
    const id = st.id
    const add = (field: string, message: string, at = field) => out.push({ line: stepLine(p, i, at), step: id, field, message })
    if (!id) add('id', `Step ${i + 1} has no id. Add: id: code`)
    else if (!/^[a-z][a-z0-9_-]{0,31}$/.test(id)) add('id', `The step id '${id}' is not valid. Use lowercase letters, digits, '-' or '_', starting with a letter (at most 32 characters).`)
    else if (seen.has(id)) add('id', `The step id '${id}' is already used by step ${seen.get(id)! + 1}. Ids must be unique.`)
    else seen.set(id, i)
    if ([...st.name].length > LIMITS.pipelineName) add('name', `The step name is too long (at most ${LIMITS.pipelineName} characters).`)

    if (!TYPES.includes(st.type)) {
      const t = st.type as string
      unknown = true
      if (t === 'visual_test') add('type', "'visual_test' is not a step type. Use type: check with a prompt and needs: [browser].")
      else if (!t) add('type', `Step '${id}' has no type. Use one of: ${TYPES.join(', ')}.`)
      else add('type', `Unknown step type '${t}'. Use one of: ${TYPES.join(', ')}.`)
      return
    }
    if (st.type === 'agent') agentBefore = true
    if (st.type !== 'approval' && st.type !== 'pull_request') works = true
    if (st.type === 'pull_request') {
      if (pr >= 0) add('type', 'Only one pull_request step is allowed.')
      else if (!agentBefore) add('type', `There is no agent step before '${st.name}'. Add one or remove the pull request.`)
      if (pr < 0) pr = i
    }

    const runs = stepRunsAgent(st)
    const check = st.type === 'check'
    if (runs && !st.profile && !st.machine) {
      if (check) add('profile', `The check step '${id}' has a prompt, so it needs a profile, for example: profile: claude`, 'prompt')
      else add('profile', `The ${st.type} step '${id}' needs a profile, for example: profile: claude`)
    }
    if (st.component) {
      if (check && !runs) add('component', `'component' is used only with a 'prompt'; the check step '${id}' has none.`)
      else if (!runs) add('component', `'component' is only for steps that run an agent; step '${id}' is a ${st.type} step.`)
      else if (!NAME_RE.test(st.component)) add('component', `'${st.component}' is not a valid component name. Use lowercase letters, digits and '-', starting with a letter.`)
    }
    const agentOnly = { profile: st.profile !== '', prompt: !check && st.prompt !== '', model: st.model !== '', effort: st.effort !== '', skills: st.skills.length > 0, subagents: st.subagents.length > 0 }
    if (!runs) {
      for (const [k, set] of Object.entries(agentOnly)) {
        if (set) add(k, check ? `'${k}' is used only with a 'prompt'; the check step '${id}' has none.` : `'${k}' is only for plan, agent and reviewer steps; step '${id}' is a ${st.type} step.`)
      }
    }
    if (!check && st.run) add('run', `'run' is only for check steps; step '${id}' is a ${st.type} step. Agents and reviewers take a 'prompt'.`)
    if (!check && (!st.blocking || wrote(p, i, 'blocking'))) add('blocking', `'blocking' is only for check steps; step '${id}' is a ${st.type} step.`)
    if (st.browser === false || wrote(p, i, 'browser')) {
      if (!runs) add('browser', `'browser' is only for steps that run an agent; step '${id}' is a ${st.type} step.`)
      else if (st.browser === false && st.needs.includes('browser')) add('browser', `'browser: false' and 'needs: [browser]' cannot be used together on step '${id}'. Remove one of them.`)
    }
    if (check && !st.blocking && st.on_fail) add('on_fail', `The step '${id}' only reports (blocking: false), so 'on_fail' has no effect. Remove one of them.`)
    if (st.machine) {
      if (!runs) add('machine', check ? `'machine' is used only with a 'prompt'; the check step '${id}' has none.` : `'machine' is only for steps that run an agent; step '${id}' is a ${st.type} step.`)
      else {
        if (!st.model) add('model', `The step '${id}' runs on the model machine '${st.machine}', so it needs a model.`)
        else if (!/^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$/.test(st.model)) add('model', `'${st.model}' is not a valid model name. Use letters, digits and . _ : / @ + - (at most 128 characters).`)
        if (st.profile && !['opencode', 'claude', 'codex'].includes(st.profile)) add('profile', `A step on a model machine runs with opencode, claude or codex (not '${st.profile}').`)
        if (st.subagents.length > 0) add('subagents', `A step on a model machine takes no helpers.`)
      }
    } else if (st.model && !/^[A-Za-z0-9][A-Za-z0-9._:/[\]-]{0,99}$/.test(st.model)) add('model', `'${st.model}' is not a valid model name. Use letters, digits and . _ : / [ ] - (at most 100 characters), or remove the line to use the component's model.`)
    if (st.asks) {
      if (!ASKS.includes(st.asks)) add('asks', `asks must be one of: ${ASKS.join(', ')} (not '${st.asks}').`)
      else if (st.type !== 'plan' && st.type !== 'agent') add('asks', `'asks' is only for plan and agent steps; step '${id}' is a ${st.type} step.`)
    }
    if (st.effort && !EFFORTS.includes(st.effort)) add('effort', `effort must be one of: ${EFFORTS.join(', ')} (not '${st.effort}').`)
    for (const [k, word] of [['skills', 'skill'], ['subagents', 'helper']] as const) {
      if (st[k].length > 10) add(k, `At most 10 ${word}s per step.`)
      st[k].forEach((n, j) => {
        if (!NAME_RE.test(n)) add(k, `'${n}' is not a valid ${word} name. Use lowercase letters, digits and '-', starting with a letter.`)
        else if (st[k].indexOf(n) < j) add(k, `The ${word} '${n}' is listed twice.`)
      })
    }
    const worker = st.type !== 'approval' && st.type !== 'pull_request'
    if (st.slots === -2) add('slots', "slots must be 1 or more, or 'all' for the whole worker.")
    else if (st.slots !== -1 && (!Number.isInteger(st.slots) || st.slots < 1 || st.slots > LIMITS.slots)) add('slots', `slots must be a whole number from 1 to ${LIMITS.slots}, or 'all' for the whole worker.`)
    else if (!worker && st.slots !== 1) add('slots', `'slots' cannot be set on a ${st.type} step.`)
    if (st.secrets.length > 0 && !worker) add('secrets', `'secrets' cannot be set on a ${st.type} step.`)
    if (st.needs.length > 0 && st.type === 'approval') add('needs', "'needs' cannot be set on an approval step.")
    for (const n of st.secrets) if (!/^[A-Z][A-Z0-9_]{0,63}$/.test(n)) add('secrets', `'${n}' is not a valid secret name. Use capital letters, digits and '_' (for example: STRIPE_TEST_KEY).`)

    if (st.on_fail) {
      const key = st.type === 'reviewer' ? 'on_reject' : 'on_fail'
      if (!check && st.type !== 'reviewer') add('on_fail', "'on_fail' is only for check steps (and 'on_reject' for review steps).")
      else {
        const other = key === 'on_fail' ? 'on_reject' : 'on_fail'
        if (wrote(p, i, other)) add(other, check ? "'on_reject' is for review steps. A check step uses 'on_fail'." : "'on_fail' is for check steps. A review step uses 'on_reject'.")
        const { goto, max } = st.on_fail
        const j = s.steps.findIndex((x) => x.id === goto)
        if (!goto) add(key, `'${key}' needs a 'goto' naming an earlier agent step, for example: {goto: code, max: 3}`)
        else if (j < 0) add(key, `'goto: ${goto}' does not match any step id.`, `${key}.goto`)
        else if (j >= i) add(key, `'goto: ${goto}' must name an earlier step; step '${id}' comes first.`, `${key}.goto`)
        else if (s.steps[j]!.type !== 'agent') add(key, `'goto: ${goto}' names a ${s.steps[j]!.type} step; it must name an agent step.`, `${key}.goto`)
        else if (j < pr) add(key, `'goto: ${goto}' is before the pull request. A step after the pull request cannot send the task back across it.`, `${key}.goto`)
        if (!Number.isInteger(max) || max < 1 || max > 10) add(key, "'max' must be a whole number from 1 to 10.", `${key}.max`)
      }
    }
  })
  if (!works && !unknown) whole('', 'The pipeline needs at least one step that does work: plan, agent, check or reviewer.')
  return byLine(out)
}

/** The component and helper names of a spec against a resolved list (the server's flow.AgentProblems). */
export function agentProblems(s: Spec, agents: Agent[], project: boolean): PipelineError[] {
  const out: PipelineError[] = []
  const article = (t: string) => (t === 'agent' ? 'an agent' : `a ${t}`)
  for (const st of s.steps) {
    if (!stepRunsAgent(st)) continue
    const add = (field: string, message: string) => out.push({ line: 0, step: st.id, field, message })
    const name = st.component || componentFor(st.type)
    const a = agents.find((x) => x.name === name)
    if (NAME_RE.test(name)) {
      if (!a) add('component', `The component ${name} does not exist. Add it on the Agents page or choose another one for the step ${st.name}.`)
      else if (a.kind !== 'component') add('component', `${name} is a helper, not a component. Choose a component for the step ${st.name}.`)
      else if (a.step_type !== st.type) add('component', `The component ${name} works as ${article(a.step_type)}, so the step ${st.name} must have type: ${a.step_type}.`)
      else if (project && !a.enabled) add('component', `${a.title} is switched off in this project. Switch it on (project, Agents) or choose another component for the step ${st.name}.`)
    }
    for (const n of st.subagents) {
      if (!NAME_RE.test(n) || agents.some((x) => x.name === n && x.kind === 'helper')) continue
      add('subagents', project ? `The helper ${n} does not exist in this project. Add it on the Agents tab or remove it from the step ${st.name}.` : `The helper ${n} does not exist. Add it on the Agents page or remove it from the step ${st.name}.`)
    }
  }
  return out
}

/** The file rights of a step's component, else the usual value of the step type. */
export function filesOf(agents: Agent[]): (s: PipelineStep) => AgentFiles | '' {
  const usual: Partial<Record<StepType, AgentFiles>> = { plan: 'read', agent: 'keep', reviewer: 'read', check: 'scratch' }
  return (s) => {
    const a = agents.find((x) => x.name === (s.component || componentFor(s.type)) && x.kind === 'component' && x.step_type === s.type)
    return stepRunsAgent(s) && a ? a.files : (usual[s.type] ?? '')
  }
}

export function pipelineWarnings(s: Spec, p: Positions | null, files: (s: PipelineStep) => string): PipelineWarning[] {
  const out: PipelineWarning[] = []
  const add = (i: number, code: PipelineWarningCode, message: string) => out.push({ line: stepLine(p, i, 'type'), step: s.steps[i]!.id, field: 'type', code, message })
  const changes = (st: PipelineStep) => st.type === 'agent' && files(st) === 'keep'
  const push = s.steps.findIndex((x) => x.type === 'pull_request')
  s.steps.forEach((st, i) => {
    const before = s.steps.slice(0, i)
    if (st.type === 'approval' && i === 0) add(i, 'nothing_to_approve', `'${st.name}' is the first step, so there is nothing to approve yet.`)
    if (st.type === 'reviewer' && !before.some((b) => b.type === 'plan' || b.type === 'agent')) add(i, 'nothing_to_review', `There is nothing before '${st.name}' for it to read.`)
    if (push >= 0 && i > push && changes(st)) add(i, 'after_push', `Files that '${st.name}' changes are not added to the pull request, because it runs after it.`)
    if (i !== push) return
    const approval = before.map((b) => b.type).lastIndexOf('approval')
    const late = before.find((b, j) => j > approval && changes(b))
    if (approval < 0) add(i, 'push_without_approval', `'${st.name}' runs without your approval: the branch is pushed as soon as the steps before it pass.`)
    else if (late) add(i, 'push_after_approval', `'${st.name}' pushes changes made after your last approval: '${late.name}' runs after '${before[approval]!.name}'.`)
    if (!before.some(changes)) add(i, 'nothing_to_push', `No step before '${st.name}' changes files, so it will be skipped.`)
  })
  return out
}

// ---- lines ----
/** The lines of every step, 1-based and inclusive; [] when the text has no readable list of steps. */
export function yamlRanges(src: string): StepRange[] {
  let root: YNode | null = null
  try {
    root = parseYaml(src)
  } catch {
    return []
  }
  const steps = root?.kind === 'map' ? root.entries.find((e) => e.key === 'steps')?.value : undefined
  if (steps?.kind !== 'seq' || steps.items.some((n) => n.kind !== 'map')) return []
  return steps.items.map((n, index) => {
    const id = (n as YMap).entries.find((e) => e.key === 'id')?.value
    return { id: id?.kind === 'scalar' ? id.text : '', index, start: steps.starts[index]!, end: n.end }
  })
}

/** What POST /api/pipelines/validate answers: the rules, the names the farm does not have and the warnings. */
export function validatePipelineText(src: string, agents: Agent[]): ValidateResponse {
  const { spec, pos, errors } = readPipeline(src)
  const ranges = yamlRanges(src)
  if (!spec) return { ok: false, errors, spec, ranges, warnings: [] }
  const names = agentProblems(spec, agents, false).map((e) => ({ ...e, line: stepLine(pos, spec.steps.findIndex((s) => s.id === e.step), e.field) }))
  const all = byLine([...errors, ...names])
  return { ok: all.length === 0, errors: all, spec, ranges, warnings: pipelineWarnings(spec, pos, filesOf(agents)) }
}

// ---- writing ----
/** Whether a text is written as a `|` block; blank lines at its end and a tab at its start need double quotes. */
const inBlock = (v: string) => v.includes('\n') && !/^\n?$|\n\n$|^\t|\r/.test(v)
/** `|-` when the text does not end with a line break, so that reading it gives the same text */
interface Block {
  chomp: '' | '-'
  lines: string[]
}
function stepKeys(st: PipelineStep, flow: boolean): [string, string | Block][] {
  const kv: [string, string | Block][] = [['id', st.id], ['type', st.type]]
  const put = (k: string, v: string) => v !== '' && kv.push([k, inBlock(v) ? { chomp: v.endsWith('\n') ? '' : '-', lines: v.replace(/\n$/, '').split('\n') } : writeScalar(v, flow)])
  const list = (k: string, v: string[]) => v.length > 0 && kv.push([k, `[${v.map((x) => writeScalar(x, true)).join(', ')}]`])
  put('component', st.component)
  if (st.name !== NAME[st.type]) put('name', st.name)
  put('profile', st.profile)
  put('worker', st.worker)
  put('machine', st.machine)
  put('prompt', st.prompt)
  put('run', st.run)
  if (st.slots !== 1) kv.push(['slots', st.slots === -1 ? 'all' : String(st.slots)])
  list('needs', st.needs)
  list('secrets', st.secrets)
  put('model', st.model)
  put('effort', st.effort)
  put('asks', st.asks)
  list('skills', st.skills)
  list('subagents', st.subagents)
  if (!st.blocking) kv.push(['blocking', 'false'])
  if (st.browser === false) kv.push(['browser', 'false'])
  if (st.on_fail) kv.push([st.type === 'reviewer' ? 'on_reject' : 'on_fail', `{goto: ${st.on_fail.goto || '""'}, max: ${st.on_fail.max}}`])
  return kv
}

function stepLines(st: PipelineStep, flow: boolean, prefix: string): string[] {
  const kv = stepKeys(st, flow)
  if (flow && kv.every(([, v]) => typeof v === 'string')) return [`${prefix}- {${kv.map(([k, v]) => `${k}: ${v as string}`).join(', ')}}`]
  const out: string[] = []
  kv.forEach(([k, v], i) => {
    const lead = `${prefix}${i === 0 ? '- ' : '  '}`
    if (typeof v === 'string') out.push(`${lead}${k}: ${v}`)
    // text that starts with a space needs its indentation in the header
    else out.push(`${lead}${k}: |${/^\s/.test(v.lines[0] ?? '') ? 2 : ''}${v.chomp}`, ...v.lines.map((l) => (l ? `${prefix}    ${l}` : '')))
  })
  return out
}

/** A whole pipeline text for a spec. */
export function specToYaml(spec: Spec): string {
  const out = [`name: ${writeScalar(spec.name)}`]
  if (spec.description) out.push(`description: ${writeScalar(spec.description)}`)
  if (spec.on_node_lost) out.push(`on_node_lost: ${spec.on_node_lost}`)
  out.push('steps:')
  for (const st of spec.steps) out.push(...stepLines(st, false, '  '))
  return `${out.join('\n')}\n`
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
/** A step without a name has the usual one of its type. */
const norm = (s: Spec): Spec => ({ ...s, steps: s.steps.map((x) => ({ ...x, name: x.name || NAME[x.type] || x.type })) })

/**
 * Changes a text so that it means the wanted spec. Lines of steps that did not change stay as they are, with the
 * comments directly above them; a changed or new step is written anew. null = the form cannot edit this text.
 */
export function applySpec(src: string, want: Spec): { yaml: string; read: Read } | null {
  const cur = readPipeline(src)
  if (!cur.spec) return { yaml: src, read: cur }
  if (same(cur.spec, want)) return { yaml: src, read: cur }
  const ranges = yamlRanges(src)
  const lines = src.split('\n')
  if (ranges.some((r, i) => i > 0 && r.start <= ranges[i - 1]!.end) || (ranges[0] && ranges[0].start <= (cur.pos.top.steps ?? 0))) return null
  const comment = (l: string | undefined) => !!l && l.trim().startsWith('#')
  const blocks = ranges.map((r, i) => {
    let head = r.start
    const floor = i > 0 ? ranges[i - 1]!.end : (cur.pos.top.steps ?? 0)
    while (head - 1 > floor && comment(lines[head - 2])) head--
    return { head, start: r.start, end: r.end }
  })
  if (ranges.length === 0) {
    // the first steps go below `steps:` or `steps: []`
    const at = (cur.pos.top.steps ?? 0) - 1
    const m = /^steps:\s*(?:\[\])?\s*(#.*)?$/.exec(lines[at] ?? '')
    if (!m) return null
    const top = lines.slice(0, at + 1)
    if (want.steps.length > 0) top[at] = m[1] ? `steps: ${m[1]}` : 'steps:'
    return finish(cur.spec, want, top, want.steps.flatMap((st) => stepLines(st, false, '  ')), lines.slice(at + 1))
  }
  const first = lines[blocks[0]!.start - 1]!
  const prefix = first.slice(0, first.indexOf('-'))
  const body: string[] = []
  for (const st of want.steps) {
    const i = cur.spec.steps.findIndex((s) => s.id === st.id)
    const b = i >= 0 ? blocks[i]! : null
    if (b) body.push(...lines.slice(b.head - 1, b.start - 1))
    if (b && same(cur.spec.steps[i], st)) body.push(...lines.slice(b.start - 1, b.end))
    else body.push(...stepLines(st, (b ? lines[b.start - 1]! : first).trimStart().startsWith('- {'), prefix))
    if (b) for (let k = b.end; k < (blocks[i + 1]?.head ?? lines.length) - 1 && lines[k]!.trim() === ''; k++) body.push('')
  }
  const last = blocks[blocks.length - 1]!
  let tail = last.end
  while (tail < lines.length - 1 && lines[tail]!.trim() === '') tail++
  let top = lines.slice(0, blocks[0]!.head - 1)
  if (want.steps.length === 0) top = top.map((l) => (/^steps:\s*(#.*)?$/.test(l) ? 'steps: []' : l))
  return finish(cur.spec, want, top, body, lines.slice(tail))
}

/** Changes the one-line keys at the top, joins the parts and reads the result back. */
function finish(cur: Spec, want: Spec, top: string[], body: string[], rest: string[]): { yaml: string; read: Read } | null {
  for (const [key, old, value] of [['name', cur.name, want.name], ['description', cur.description, want.description], ['on_node_lost', cur.on_node_lost, want.on_node_lost]] as const) {
    if (old === value) continue
    const at = top.findIndex((l) => l.startsWith(`${key}:`))
    // a name is always written, also an empty one: the line is what the error points at
    if (value === '' && key !== 'name') top = top.filter((_, i) => i !== at)
    else if (at >= 0) top[at] = `${key}: ${writeScalar(value)}`
    else top.splice(key === 'on_node_lost' && top[1]?.startsWith('description:') ? 2 : 1, 0, `${key}: ${writeScalar(value)}`)
  }
  const yaml = [...top, ...body, ...rest].join('\n').replace(/\n*$/, '\n')
  const read = readPipeline(yaml)
  return read.spec && same(norm(read.spec), norm(want)) ? { yaml, read } : null
}
