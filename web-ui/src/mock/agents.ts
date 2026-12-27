// Components and helpers of the mock API: the rows of the farm and of each project over the built-in agents, field by
// field, the switches of a project, and the conversion between form and file. MockServer owns one instance (`server.agents`).
import type { Agent, AgentConvert, AgentConverted, AgentField, AgentInput, AgentKind, TaskRef } from '../api/types'
import { COMPONENT_NAMES, RESERVED_AGENT_NAMES } from '../api/types'
import { claudeFile, codexFile, complete, effortOver, emptyValues, parseAgent, problems, renderAgent, type AgentValues, type FullAgent } from './agentFile'
import { BUILTIN_AGENTS } from './builtin'
import { componentFor } from '../api/models'
import { stepRunsAgent } from './pipeline'
import type { MockResponse, MockServer } from './server'

interface Row extends AgentValues {
  source_path: string
  source_task: TaskRef | null
  updated_at: string
}
const FIELDS: AgentField[] = ['title', 'description', 'model', 'effort', 'codex_model', 'codex_effort', 'tools', 'files', 'receives', 'asks', 'instructions']
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
const differences = (a: FullAgent, b: FullAgent): AgentField[] => FIELDS.filter((f) => !same(a[f], b[f]))

export const inputOf = (a: FullAgent): AgentInput => {
  const { name: _n, ...rest } = a
  return { ...rest, tools: [...rest.tools], receives: [...a.receives] }
}
const full = (a: Agent): FullAgent => ({
  name: a.name, kind: a.kind, step_type: a.step_type, title: a.title, description: a.description, model: a.model, effort: a.effort, codex_model: a.codex_model, codex_effort: a.codex_effort,
  tools: a.tools, files: a.files, receives: a.receives, asks: a.asks, instructions: a.instructions,
})

export class MockAgents {
  farm = new Map<string, Row>()
  projects = new Map<number, Map<string, Row>>()
  /** project id -> the names switched off in it */
  off = new Map<number, Set<string>>()

  constructor(private s: MockServer) {}

  /** The resolved agents of the farm (null) or of a project: the built-in ones, then the added ones by name. */
  resolve(projectId: number | null): Agent[] {
    const mine = projectId === null ? undefined : this.projects.get(projectId)
    const names = [...BUILTIN_AGENTS.map((b) => b.name)]
    names.push(...[...new Set([...this.farm.keys(), ...(mine?.keys() ?? [])])].filter((n) => !names.includes(n)).sort())
    return names.flatMap((name) => this.one(name, projectId) ?? [])
  }

  private one(name: string, projectId: number | null): Agent | null {
    const builtin = BUILTIN_AGENTS.find((b) => b.name === name)
    let cur: FullAgent | null = builtin ? { ...builtin } : null
    let source: Agent['source'] = 'builtin'
    let replaces: Agent['replaces'] = ''
    let changed: AgentField[] = []
    let row: Row | undefined
    for (const [level, r] of [['farm', this.farm.get(name)], ['project', projectId === null ? undefined : this.projects.get(projectId)?.get(name)]] as const) {
      if (!r) continue
      const below: FullAgent | null = cur?.kind === r.kind ? cur : null
      const next = complete(r, below)
      const diff = below ? differences(next, below) : []
      if (below && diff.length === 0 && !r.source_path) continue
      replaces = below ? (source as 'builtin' | 'farm') : ''
      cur = next
      source = level
      changed = diff
      row = r
    }
    if (!cur) return null
    return {
      ...cur, md: renderAgent(cur), source, replaces, changed, enabled: projectId === null || !this.off.get(projectId)?.has(name),
      source_path: row?.source_path ?? '', source_task: row?.source_task ?? null, used_by: this.usedBy(name), changed_in: projectId === null ? this.changedIn(name) : [], updated_at: row?.updated_at ?? null,
    }
  }

  private usedBy(name: string): string[] {
    return this.s.pipelines
      .filter((p) => p.spec.steps.some((st) => stepRunsAgent(st) && ((st.component || componentFor(st.type)) === name || st.subagents.includes(name))))
      .map((p) => p.name)
      .sort()
  }
  private changedIn(name: string): string[] {
    return this.s.projects.filter((p) => this.projects.get(p.id)?.has(name) || this.off.get(p.id)?.has(name)).map((p) => p.name)
  }

  /** What a reset in this scope returns to; null = the scope adds the agent. */
  below(projectId: number | null, name: string, kind: AgentKind): FullAgent | null {
    const a: FullAgent | null = projectId === null ? (BUILTIN_AGENTS.find((b) => b.name === name) ?? null) : (this.resolve(null).find((x) => x.name === name) ?? null)
    return a && a.kind === kind ? ('md' in a ? full(a as Agent) : a) : null
  }

  /** An agent as an open editor has it, not saved: the values that are missing come from the level below. */
  draft(projectId: number | null, name: string, input: AgentInput, kind: AgentKind, stepType: AgentInput['step_type']): FullAgent {
    return complete({ ...input, name, kind, step_type: stepType }, this.below(projectId, name, kind))
  }

  /** Writes a row (for seeds and approved suggestions); empty values are inherited. */
  set(projectId: number | null, name: string, values: Partial<AgentValues>, from: { path?: string; task?: TaskRef | null } = {}): void {
    const rows = projectId === null ? this.farm : (this.projects.get(projectId) ?? new Map<string, Row>())
    if (projectId !== null) this.projects.set(projectId, rows)
    const have = this.one(name, projectId)
    const v: AgentValues = { ...emptyValues(name, values.kind || have?.kind || 'helper'), step_type: have?.step_type ?? '', ...values, name }
    const below = this.below(projectId, name, v.kind)
    const next = complete(v, below)
    const row: Row = { ...next, source_path: from.path ?? '', source_task: from.task ?? null, updated_at: this.s.now().toISOString() }
    if (below) {
      // what equals the level below keeps following it
      const effort = next.effort === effortOver(next.model, '', below.effort)
      const codex = next.codex_effort === effortOver(next.codex_model, '', below.codex_effort)
      for (const f of ['title', 'description', 'model', 'codex_model', 'files', 'asks', 'instructions'] as const) if (next[f] === below[f]) row[f] = ''
      if (effort) row.effort = ''
      if (codex) row.codex_effort = ''
      if (same(next.receives, below.receives)) row.receives = null
      if (differences(next, below).length === 0 && !row.source_path) {
        rows.delete(name)
        return
      }
    }
    rows.set(name, row)
  }

  /** The name and the values of an AgentInput, checked like every edit form of the server. */
  private check(projectId: number | null, name: string, b: Partial<AgentInput>): { values: AgentValues; fields: Record<string, string> } {
    const have = this.one(name, projectId)
    const values: AgentValues = { ...emptyValues(name, b.kind || have?.kind || 'helper'), ...b, name, kind: b.kind || have?.kind || 'helper', tools: b.tools ?? [], receives: b.receives ?? null }
    for (const f of ['title', 'description', 'model', 'codex_model', 'instructions'] as const) values[f] = String(values[f] ?? '').trim()
    if (have) {
      if ((b.kind && b.kind !== have.kind) || (b.step_type && b.step_type !== have.step_type)) return { values, fields: { step_type: 'Use Copy to make a component that works differently.' } }
      values.step_type = have.step_type
    } else if (values.kind === 'component' && projectId !== null) {
      return { values, fields: { name: 'Add components on the Agents page. A project can change them or switch them off.' } }
    }
    if (values.kind === 'component') values.tools = []
    else values.step_type = ''
    const fields = Object.fromEntries(problems(values).map((p) => [p.field, p.message]))
    const next = complete(values, this.below(projectId, name, values.kind))
    if (!next.description) fields.description = values.kind === 'helper' ? 'Say in one sentence when to call this helper.' : 'Say in one sentence what this component does.'
    if (!next.instructions) fields.instructions = 'Write the instructions.'
    return { values, fields }
  }

  private put(projectId: number | null, name: string, b: Partial<AgentInput>): MockResponse {
    const builtin = BUILTIN_AGENTS.some((x) => x.name === name)
    if (!builtin && (!/^[a-z][a-z0-9-]{0,63}$/.test(name) || (RESERVED_AGENT_NAMES as readonly string[]).includes(name))) return invalid({ name: `Use a name of lowercase letters, digits and dashes, starting with a letter, like reviewer-db. The names ${COMPONENT_NAMES.slice(0, -1).join(', ')} and ${COMPONENT_NAMES[4]} belong to the built-in components.` })
    const { values, fields } = this.check(projectId, name, b)
    if (Object.keys(fields).length) return invalid(fields)
    this.set(projectId, name, values)
    this.changed(projectId)
    return { status: 200, body: this.one(name, projectId) }
  }

  private remove(projectId: number | null, name: string): MockResponse {
    const rows = projectId === null ? this.farm : this.projects.get(projectId)
    const row = rows?.get(name)
    if (!rows || !row) return { status: 404, body: { error: 'not_found', message: `There is nothing to reset or delete: ${name} has no changes here.` } }
    if (projectId === null && !this.below(null, name, row.kind)) {
      const users = this.usedBy(name)
      if (users.length) {
        const where = users.length === 1 ? `the pipeline ${users[0]}` : `the pipelines ${users.join(', ')}`
        return { status: 409, body: { error: 'in_use', message: `The ${row.kind} ${name} is used by ${where}. Remove it from the steps first.` } }
      }
      this.removeEverywhere(name)
    } else rows.delete(name)
    this.changed(projectId)
    return { status: 204 }
  }

  /** Deletes an agent the farm added with every project's version and switch. */
  removeEverywhere(name: string): void {
    this.farm.delete(name)
    for (const rows of this.projects.values()) rows.delete(name)
    for (const off of this.off.values()) off.delete(name)
  }

  private convert(b: Partial<AgentConvert>): MockResponse {
    if ((b.md === undefined) === (b.input === undefined)) return { status: 400, body: { error: 'invalid', message: 'Send either the file or the form.' } }
    const projectId = b.project_id || null
    const have = b.name ? this.one(b.name, projectId) : null
    const out: AgentConverted = { ok: false, errors: [], md: b.md ?? '', input: null, claude: null, codex: null, notes: [] }
    let values: AgentValues
    if (b.md !== undefined) {
      const p = parseAgent(b.md, have)
      out.notes = p.notes
      out.errors = p.errors
      values = p.values
      const line = b.md.split('\n').findIndex((l) => l.startsWith('name:')) + 1
      // a new file may not take the name of an agent that exists
      if (!out.errors.length && !have && this.one(values.name, projectId)) out.errors = [{ file: '', line, field: 'name', message: `There is already an agent named ${values.name}. Choose another name.` }]
    } else {
      const c = this.check(projectId, b.name ?? '', b.input!)
      if (!have && !/^[a-z][a-z0-9-]{0,63}$/.test(b.name ?? '')) c.fields.name = 'Use lowercase letters, digits and "-", starting with a letter.'
      out.errors = Object.entries(c.fields).map(([field, message]) => ({ file: '', line: 0, field, message }))
      values = c.values
    }
    if (out.errors.length) return { status: 200, body: out }
    const a = complete(values, this.below(projectId, values.name, values.kind))
    out.ok = true
    out.md = renderAgent(a)
    out.input = inputOf(a)
    if (a.kind === 'helper') {
      out.claude = { path: '/farm/in/agents.json', body: claudeFile([a]), notes: [] }
      out.codex = {
        path: `/farm/home/.codex/agents/${a.name}.toml`, body: codexFile(a),
        notes: ["Codex steps run without helpers. This is the file in Codex's format.", ...(a.tools.length ? ['Codex has no tool list. This helper can use everything the step can.'] : [])],
      }
    }
    return { status: 200, body: out }
  }

  private changed(projectId: number | null) {
    this.s.emit(projectId === null ? 'pipeline' : 'project', { id: projectId ?? 0 })
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    if (path === '/api/agents/convert' && method === 'POST') return this.convert(b as Partial<AgentConvert>)
    const m = /^\/api\/(?:projects\/(\d+)\/)?agents(?:\/([^/]+)(\/enabled)?)?$/.exec(path)
    if (!m) return null
    const projectId = m[1] ? Number(m[1]) : null
    if (projectId !== null && !this.s.projects.some((p) => p.id === projectId)) return { status: 404, body: { error: 'not_found', message: 'There is no project with this number.' } }
    const name = m[2]
    if (!name) return method === 'GET' ? { status: 200, body: this.resolve(projectId) } : null
    if (m[3]) {
      if (projectId === null || method !== 'PUT') return null
      if (!this.one(name, projectId)) return { status: 404, body: { error: 'not_found', message: 'That agent does not exist.' } }
      const off = this.off.get(projectId) ?? new Set<string>()
      if (b.enabled === false) off.add(name)
      else off.delete(name)
      this.off.set(projectId, off)
      this.changed(projectId)
      return { status: 200, body: this.one(name, projectId) }
    }
    if (method === 'PUT') return this.put(projectId, name, b as Partial<AgentInput>)
    if (method === 'DELETE') return this.remove(projectId, name)
    return null
  }
}

function invalid(fields: Record<string, string>): MockResponse {
  return { status: 400, body: { error: 'invalid', message: Object.values(fields)[0], fields } }
}
