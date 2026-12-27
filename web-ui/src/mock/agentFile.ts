// The mock's version of the Go package agents: the values of an agent, their rules, and the agent as a file (MD), as
// Claude Code receives it (JSON) and as Codex would (TOML). When the two differ, the server is right.
import type { AgentAsks, AgentFiles, AgentInput, AgentKind, ComponentType, Effort, FileError, ReceiveKey } from '../api/types'
import { HELPER_TOOLS, LIMITS, RECEIVE_KEYS, RESERVED_AGENT_NAMES } from '../api/types'
import { defaultEffortOf, defaultModel, effortsFor, findModel } from '../api/models'
import { EFFORTS, MODELS } from './models'
import { parseYaml, tagOf, writeScalar, YamlError, type YEntry, type YNode } from './yaml'

/** An agent's own values. Before `complete` an empty value (receives: null) means "as the level below". */
export interface AgentValues extends Omit<AgentInput, 'kind'> {
  name: string
  kind: AgentKind
}
export interface FullAgent extends AgentValues {
  receives: ReceiveKey[]
}

const NAME_RE = /^[a-z][a-z0-9-]{0,63}$/
const STEP_TYPES: ComponentType[] = ['plan', 'agent', 'reviewer', 'check']
const FILES: AgentFiles[] = ['read', 'scratch', 'keep']
const ASKS: AgentAsks[] = ['never', 'once', 'unless_planned']
export const usualFiles = (t: string): AgentFiles | '' => ({ plan: 'read', agent: 'keep', reviewer: 'read', check: 'scratch' })[t] as AgentFiles | undefined ?? ''
export const usualAsks = (t: string): AgentAsks | '' => ({ plan: 'never', agent: 'never', reviewer: 'never', check: 'never' })[t] as AgentAsks | undefined ?? ''
export function usualReceives(t: string): ReceiveKey[] {
  const by: Record<string, ReceiveKey[]> = { plan: ['rules', 'memory', 'reports'], agent: ['rules', 'memory', 'plan', 'reports'], reviewer: ['rules', 'reports', 'diff', 'checks'], check: ['rules', 'memory', 'diff'] }
  return [...(by[t] ?? [])]
}
const inOrder = (l: ReceiveKey[]): ReceiveKey[] => RECEIVE_KEYS.filter((k) => l.includes(k))

export const emptyValues = (name: string, kind: AgentKind = 'helper'): AgentValues => ({
  name, kind, title: '', step_type: '', description: '', model: '', effort: '', codex_model: '', codex_effort: '', tools: [], files: '', receives: null, asks: '', instructions: '',
})

/** An effort that is set, else the one below if the model has that level, else the model's own. */
export const effortOver = (model: string, effort: Effort | '', below: Effort | ''): Effort | '' => effort || (below === '' || effortsFor(MODELS, model).includes(below) ? below : defaultEffortOf(MODELS, model))

/** Fills every missing value from the level below, else from the usual values of the step type. */
export function complete(a: AgentValues, below: FullAgent | null): FullAgent {
  const b = below && below.kind === a.kind ? below : null
  const claude = defaultModel('claude')
  const codex = defaultModel('codex')
  const type = b ? b.step_type : a.step_type
  const model = a.model || b?.model || claude.model
  const codexModel = a.codex_model || b?.codex_model || codex.model
  const component = a.kind === 'component'
  return {
    name: a.name, kind: a.kind, step_type: component ? type : '',
    title: a.title || b?.title || a.name,
    description: a.description || b?.description || '',
    model, effort: effortOver(model, a.effort, b?.effort ?? claude.effort),
    codex_model: codexModel, codex_effort: effortOver(codexModel, a.codex_effort, b?.codex_effort ?? codex.effort),
    tools: component ? [] : [...a.tools],
    files: component ? a.files || b?.files || usualFiles(type) : '',
    receives: component ? inOrder(a.receives ?? b?.receives ?? usualReceives(type)) : [],
    asks: component ? a.asks || b?.asks || usualAsks(type) : '',
    instructions: a.instructions || b?.instructions || '',
  }
}

/** bidirectional marks, zero-width characters and other controls that a reader cannot see */
const HIDDEN = /[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f\u00ad\u061c\u200b\u200e\u200f\u2028-\u202e\u2060-\u2069\ufeff]/
const codePoint = (c: string) => `U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}`

/** The values that are not allowed, by field. Missing ones are not a problem. */
export function problems(a: AgentValues): { field: string; message: string }[] {
  const out: { field: string; message: string }[] = []
  const add = (field: string, message: string) => out.push({ field, message })
  for (const field of ['title', 'description', 'instructions'] as const) {
    const m = HIDDEN.exec(a[field])
    if (m) add(field, `There is a hidden character (${codePoint(m[0])}) in the ${field}. Remove it.`)
  }
  if (a.title.length > LIMITS.agentTitle) add('title', 'The title is too long (at most 60 characters).')
  if (a.description.length > LIMITS.agentDescription) add('description', 'The description is too long (at most 300 characters).')
  const model = (field: string, effortField: string, id: string, effort: string, harness: string, wrong: string) => {
    const known = id ? findModel(MODELS, id) : undefined
    const runs = known?.harness ?? (id.startsWith('claude-') ? 'claude' : /^(gpt-|codex-|o1|o3|o4)/.test(id) ? 'codex' : '')
    if (id && !/^[A-Za-z0-9][A-Za-z0-9._:/[\]-]{0,99}$/.test(id)) add(field, `'${id}' is not a valid model name.`)
    else if (id && runs && runs !== harness) add(field, wrong)
    if (effort && !EFFORTS.includes(effort as Effort)) add(effortField, `effort must be one of: ${EFFORTS.join(', ')} (not '${effort}').`)
    else if (effort && known && !known.efforts.includes(effort as Effort)) add(effortField, `The model ${id} has no effort '${effort}'. Use one of: ${known.efforts.join(', ')}.`)
  }
  model('model', 'effort', a.model, a.effort, 'claude', `'${a.model}' is a Codex model. Choose a Claude model here and set this one for Codex.`)
  model('codex_model', 'codex_effort', a.codex_model, a.codex_effort, 'codex', `'${a.codex_model}' is a Claude model. Choose a Codex model here.`)
  if (a.kind === 'component') {
    const known = STEP_TYPES.includes(a.step_type as ComponentType)
    if (!known) add('step_type', `component must be one of: ${STEP_TYPES.join(', ')} (not '${a.step_type}').`)
    if (a.files && !FILES.includes(a.files)) add('files', `files must be one of: ${FILES.join(', ')} (not '${a.files}').`)
    else if (a.files === 'keep' && known && a.step_type !== 'agent') add('files', "'keep' is only for a component that works as an agent.")
    const odd = (a.receives ?? []).find((k) => !RECEIVE_KEYS.includes(k))
    if (odd !== undefined) add('receives', `receives must be a list of: ${RECEIVE_KEYS.join(', ')} (not '${odd}').`)
    if (a.asks && !ASKS.includes(a.asks)) add('asks', `asks must be one of: ${ASKS.join(', ')} (not '${a.asks}').`)
    else if (a.asks && a.asks !== 'never' && known && a.step_type !== 'plan' && a.step_type !== 'agent') add('asks', 'Only a component that works as a plan or an agent can ask. Use never.')
  } else {
    const odd = a.tools.find((t) => !(HELPER_TOOLS as readonly string[]).includes(t))
    if (odd !== undefined) add('tools', `Unknown tool '${odd}'. Use Read, Grep, Glob, WebFetch, WebSearch, Bash, Edit, Write, or remove the line to allow every tool.`)
    else if (new Set(a.tools).size < a.tools.length) add('tools', `The tool '${a.tools.find((t, i) => a.tools.indexOf(t) < i)}' is listed twice.`)
  }
  if (new TextEncoder().encode(a.instructions).length > LIMITS.agentInstructions) add('instructions', 'The instructions are too long (at most 16 KB).')
  return out
}

// ---- the file ----
/** The file of a complete agent: keys in a fixed order, every value of the farm written out. */
export function renderAgent(a: FullAgent): string {
  const l = ['---', `name: ${a.name}`, `description: ${writeScalar(a.description)}`, `model: ${writeScalar(a.model)}`, `effort: ${a.effort}`]
  if (a.kind === 'helper' && a.tools.length > 0) l.push(`tools: [${a.tools.join(', ')}]`)
  l.push('farm:', `  title: ${writeScalar(a.title)}`)
  if (a.kind === 'component') l.push(`  component: ${a.step_type}`, `  files: ${a.files}`, `  receives: [${a.receives.join(', ')}]`, `  asks: ${a.asks}`)
  l.push(`  codex: {model: ${writeScalar(a.codex_model, true)}, effort: ${a.codex_effort}}`, '---', '', a.instructions.trim())
  return `${l.join('\n')}\n`
}

const NOT_USED = ['hooks', 'mcpServers', 'permissionMode', 'disallowedTools', 'skills', 'memory', 'maxTurns', 'autoCompactWindow', 'background', 'omitClaudeMd', 'isolation', 'initialPrompt', 'experimental']

export interface ParsedAgent {
  values: AgentValues
  notes: string[]
  errors: FileError[]
}

/** Reads an agent file. `have` is the agent of the page, whose name and "works as" cannot change; null = a new one. */
export function parseAgent(src: string, have: Pick<AgentValues, 'name' | 'kind' | 'step_type'> | null = null): ParsedAgent {
  const values = emptyValues('')
  values.receives = []
  const notes: string[] = []
  const errors: FileError[] = []
  const at: Record<string, number> = {}
  const add = (line: number, field: string, message: string) => errors.push({ file: '', line, field, message })
  const done = (): ParsedAgent => ({ values, notes, errors: errors.map((e, i) => [e, i] as const).sort((x, y) => x[0].line - y[0].line || x[1] - y[1]).map(([e]) => e) })

  const lines = src.replace(/\r\n/g, '\n').split('\n')
  lines.forEach((l, i) => {
    const m = HIDDEN.exec(l)
    if (!m) return
    add(i + 1, '', `There is a hidden character (${codePoint(m[0])}) in this line. Remove it.`)
    lines[i] = l.replace(new RegExp(HIDDEN.source, 'g'), '')
  })
  const end = lines[0]?.trimEnd() === '---' ? lines.findIndex((l, i) => i > 0 && l.trimEnd() === '---') : -1
  if (end < 0) {
    add(1, '', "The file must start with a line '---', then the header, then another '---'.")
    return done()
  }
  values.instructions = lines.slice(end + 1).join('\n').trim()
  const firstText = lines.findIndex((l, i) => i > end && l.trim() !== '')
  at.instructions = firstText < 0 ? end + 1 : firstText + 1
  if (!values.instructions) add(end + 1, 'instructions', 'Write the instructions under the header.')

  const head = lines.slice(1, end)
  let root: YNode | null
  try {
    root = parseYaml(head.join('\n'))
  } catch (e) {
    if (!(e instanceof YamlError)) throw e
    add(Math.min(e.line, Math.max(head.length, 1)) + 1, '', `Invalid header: ${e.message}`)
    return done()
  }
  if (root && root.kind !== 'map') {
    add(root.line + 1, '', "Invalid header: write one 'key: value' on each line.")
    return done()
  }
  head.forEach((l, i) => {
    if (/(^|\s)#/.test(l.replace(/"(\\.|[^"])*"|'[^']*'/g, ''))) add(i + 2, '', 'Comments in the header are not kept. Move the note into the text below.')
  })

  const entries = (n: YNode | null): YEntry[] => {
    const seen = new Set<string>()
    return (n?.kind === 'map' ? n.entries : []).map((e) => ({ ...e, line: e.line + 1 })).filter((e) => {
      if (e.value.kind === 'scalar' && e.value.alias) add(e.line, e.key, 'Anchors and aliases are not supported in the header.')
      else if (seen.has(e.key)) add(e.line, e.key, `The key '${e.key}' appears twice. Keep one.`)
      else {
        seen.add(e.key)
        return true
      }
      return false
    })
  }
  const text = (e: YEntry, field: string): string => {
    at[field] = e.line
    if (e.value.kind !== 'scalar') {
      add(e.line, field, `'${e.key}' must be text.`)
      return ''
    }
    return tagOf(e.value) === 'null' ? '' : e.value.text.trim()
  }
  const list = (e: YEntry, field: string, commas: boolean): string[] | null => {
    at[field] = e.line
    const v = e.value
    if (v.kind === 'scalar' && tagOf(v) === 'null') return null
    if (v.kind === 'scalar' && commas) return v.text.split(',').map((s) => s.trim()).filter(Boolean)
    if (v.kind === 'seq' && v.items.every((x) => x.kind === 'scalar')) return v.items.map((x) => (x.kind === 'scalar' ? x.text.trim() : ''))
    add(e.line, field, v.kind === 'seq' ? `'${e.key}' must be a list of words.` : `'${e.key}' must be a list, for example: ${e.key}: [${commas ? 'Read, Grep' : 'rules, memory'}]`)
    return null
  }

  const top = entries(root)
  const farm = top.find((e) => e.key === 'farm')
  if (farm?.value.kind === 'map' && farm.value.entries.some((e) => e.key === 'component')) {
    values.kind = 'component'
    values.receives = null
  }
  const helper = values.kind === 'helper'
  for (const e of top) {
    switch (e.key) {
      case 'name': values.name = text(e, 'name'); break
      case 'description': values.description = text(e, 'description'); break
      case 'effort': values.effort = text(e, 'effort') as Effort | ''; break
      case 'model':
        values.model = text(e, 'model')
        if (values.model === 'inherit') {
          values.model = defaultModel('claude').model
          notes.push(`Line ${e.line}: The farm always names the model, so ${values.model} is used instead of 'inherit'.`)
        }
        break
      case 'tools':
        if (helper) values.tools = list(e, 'tools', true) ?? []
        else add(e.line, 'tools', "'tools' is only for helpers. What a component may do is set under 'farm'.")
        break
      case 'farm':
        at.farm = e.line
        if (e.value.kind !== 'map' && !(e.value.kind === 'scalar' && tagOf(e.value) === 'null')) add(e.line, 'farm', "'farm' must hold 'key: value' lines.")
        break
      case 'color': notes.push(`Line ${e.line}: 'color' is ignored. The farm does not keep it.`); break
      default:
        add(e.line, e.key, NOT_USED.includes(e.key) ? `The farm does not use '${e.key}'. Remove this line.` : `Unknown key '${e.key}'. Allowed here: name, description, model, effort, tools, farm.`)
    }
  }
  for (const e of entries(farm?.value ?? null)) {
    if (helper && ['files', 'receives', 'asks'].includes(e.key)) {
      add(e.line, e.key, `'${e.key}' is only for components. Remove this line.`)
      continue
    }
    switch (e.key) {
      case 'title': values.title = text(e, 'title'); break
      case 'component': values.step_type = text(e, 'step_type') as ComponentType | ''; break
      case 'files': values.files = text(e, 'files') as AgentFiles | ''; break
      case 'asks': values.asks = text(e, 'asks') as AgentAsks | ''; break
      case 'receives': {
        const l = list(e, 'receives', false) as ReceiveKey[] | null
        values.receives = l && l.every((k) => RECEIVE_KEYS.includes(k)) ? inOrder(l) : l
        break
      }
      case 'codex':
        if (e.value.kind !== 'map') {
          if (!(e.value.kind === 'scalar' && tagOf(e.value) === 'null')) add(e.line, 'codex', "'codex' must be written like: codex: {model: gpt-6.2-sol, effort: medium}")
          break
        }
        for (const x of entries(e.value)) {
          if (x.key === 'model') values.codex_model = text(x, 'codex_model')
          else if (x.key === 'effort') values.codex_effort = text(x, 'codex_effort') as Effort | ''
          else add(x.line, x.key, `Unknown key '${x.key}'. Allowed here: model, effort.`)
        }
        break
      default: add(e.line, e.key, `Unknown key '${e.key}'. Allowed here: ${helper ? 'title, codex' : 'title, component, files, receives, asks, codex'}.`)
    }
  }
  const bad = (field: string) => errors.some((e) => e.field === field)
  if (!bad('name')) {
    if (!values.name) add(at.name ?? 1, 'name', "The header needs 'name'.")
    else if (!NAME_RE.test(values.name)) add(at.name!, 'name', `'${values.name}' is not a valid name. Use lowercase letters, digits and '-', starting with a letter.`)
    else if ((RESERVED_AGENT_NAMES as readonly string[]).includes(values.name)) add(at.name!, 'name', `The name '${values.name}' is reserved. Choose another one.`)
    else if (have && values.name !== have.name) add(at.name!, 'name', 'The name cannot be changed here. Use Copy to make a new agent.')
  }
  if (!values.description && !bad('description')) add(at.description ?? 1, 'description', "The header needs 'description': one sentence on what this agent does.")
  for (const p of problems(values)) if (!bad(p.field)) add(at[p.field] ?? 0, p.field, p.message)
  if (have && (values.kind !== have.kind || values.step_type !== have.step_type) && !bad('step_type')) add(at.step_type ?? at.farm ?? at.name ?? 1, 'step_type', "'component' cannot be changed here. Use Copy to make one that works differently.")
  return done()
}

// ---- what a program receives for a helper ----
const flat = (s: string) => s.split(/\s+/).filter(Boolean).join(' ')

/** agents.json for Claude Code (`--agents`). */
export function claudeFile(helpers: FullAgent[]): string {
  const all = Object.fromEntries(helpers.map((h) => [h.name, { description: flat(h.description), prompt: h.instructions, ...(h.tools.length ? { tools: h.tools } : {}), model: h.model, effort: h.effort }]))
  return `${JSON.stringify(all, null, 2)}\n`
}
/** <name>.toml in the format of Codex. */
export function codexFile(h: FullAgent): string {
  const esc = (s: string, multi = false) => s.replace(/[\\"]/g, '\\$&').replace(/[\u0000-\u001f\u007f]/g, (c) => (multi && (c === '\n' || c === '\t') ? c : `\\u${c.charCodeAt(0).toString(16).toUpperCase().padStart(4, '0')}`))
  return `name = "${esc(h.name)}"\ndescription = "${esc(flat(h.description))}"\nmodel = "${esc(h.codex_model)}"\nmodel_reasoning_effort = "${h.codex_effort}"\ndeveloper_instructions = """\n${esc(h.instructions, true)}\n"""\n`
}
