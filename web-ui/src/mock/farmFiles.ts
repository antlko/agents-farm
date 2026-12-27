// Farm files of the mock API: the farm as files, a comparison, and applying it. The mock
// does not unpack what you send: what the "files" hold follows from the name of the ZIP, or from the repository and
// branch. A name with "error" gives files with errors, one with "same" the farm as it is; any other name gives the farm
// with one of everything: added, changed, removed, blocked. MockServer owns one instance (`server.farmFiles`).
import type { FarmFile, FarmFilesApply, FarmFilesPlan, FarmFilesRepository, FarmFilesSource, FarmItem, FarmItemWarning, FileError, PipelineStep } from '../api/types'
import { parseAgent, renderAgent, usualFiles, type FullAgent } from './agentFile'
import { inputOf } from './agents'
import { TEXTS } from './builtin'
import { agentProblems, filesOf, pipelineWarnings, readPipeline } from './pipeline'
import type { MockResponse, MockServer } from './server'

interface Parsed {
  pipelines: Map<string, { file: string; yaml: string }>
  agents: Map<string, { file: string; agent: FullAgent }>
  texts: Map<string, { file: string; body: string }>
  errors: FileError[]
  folders: Set<string>
}

const slug = (name: string) => name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'pipeline'
const err = (status: number, error: string, message: string, fields?: Record<string, string>): MockResponse => ({ status, body: { error, message, ...(fields ? { fields } : {}) } })

const README = `# Farm files

This folder describes how the farm works: its pipelines, its agents and the texts the farm adds to prompts. Load it on
the page Pipelines, Files: choose the ZIP or the repository, compare, and apply what you want.
`

export class MockFarmFiles {
  /** set this to answer the next comparisons with a plan of your own */
  plan: FarmFilesPlan | null = null

  constructor(private s: MockServer) {}

  /** The whole farm as files, also what nobody changed. */
  write(): FarmFile[] {
    const out: FarmFile[] = [{ path: 'README.md', body: README }]
    const used = new Set<string>()
    const rows: string[] = []
    const files = this.s.pipelines.map((p) => {
      let name = slug(p.name)
      for (let n = 2; used.has(name); n++) name = `${slug(p.name)}-${n}`
      used.add(name)
      const cell = (t: string) => t.replace(/\|/g, '\\|').replace(/\s*\n\s*/g, ' ')
      rows.push(`| ${cell(p.name)} | ${cell(p.description || p.spec.steps.map((s) => s.name).join(', '))} | [${name}.yaml](${name}.yaml) |`)
      return { path: `pipelines/${name}.yaml`, body: p.yaml }
    })
    out.push({ path: 'pipelines/README.md', body: `# Pipelines\n\nThe farm writes this list from the \`description:\` line of each file. Change it there, not here.\n\n| Pipeline | What it does | File |\n|---|---|---|\n${rows.join('\n')}\n` }, ...files)
    for (const a of this.s.agents.resolve(null)) out.push({ path: `agents/${a.name}.md`, body: a.md })
    for (const t of this.s.texts.list()) out.push({ path: `texts/${t.key}.md`, body: `${t.body.trimEnd()}\n` })
    return out
  }

  private read(files: FarmFile[]): Parsed {
    const out: Parsed = { pipelines: new Map(), agents: new Map(), texts: new Map(), errors: [], folders: new Set() }
    const twice = (file: string, other: string, what: string) => out.errors.push({ file, line: 0, field: 'name', message: `${other} has the same ${what}. Give one of them another name.` })
    for (const { path, body } of files) {
      const [folder, name = ''] = path.split('/')
      if (name === '' || name === 'README.md') continue
      out.folders.add(folder!)
      if (folder === 'pipelines') {
        const r = readPipeline(body)
        out.errors.push(...r.errors.map((e) => ({ file: path, line: e.line, field: e.field, message: e.message })))
        if (!r.spec || r.errors.length) continue
        const have = out.pipelines.get(r.spec.name)
        if (have) twice(path, have.file, 'pipeline name')
        else out.pipelines.set(r.spec.name, { file: path, yaml: body })
      } else if (folder === 'agents') {
        const r = parseAgent(body)
        out.errors.push(...r.errors.map((e) => ({ ...e, file: path })))
        if (r.errors.length) continue
        const { kind, step_type, name: _n, ...rest } = r.values
        out.agents.set(r.values.name, { file: path, agent: this.s.agents.draft(null, r.values.name, { ...rest, kind, step_type }, kind, step_type) })
      } else if (folder === 'texts') {
        const key = name.replace(/\.md$/, '')
        // an outdated text the farm has itself comes back from its own download: that is no error
        const own = this.s.texts.changed.get(key)?.trimEnd() === body.trimEnd()
        const problem = own ? '' : this.s.texts.problem(key, body)
        if (problem) out.errors.push({ file: path, line: 0, field: '', message: problem })
        else out.texts.set(key, { file: path, body: body.trimEnd() })
      }
    }
    return out
  }

  private compare(next: Parsed): FarmItem[] {
    const items: FarmItem[] = []
    const add = (kind: FarmItem['kind'], name: string, file: string, current: string, after: string, warnings: FarmItemWarning[] = [], blocked = '') =>
      items.push({ id: `${kind}:${name}`, kind, name, action: current === after ? 'same' : current === '' ? 'add' : after === '' ? 'remove' : 'change', file, current, next: after, warnings: current === after ? [] : warnings, blocked })
    const agents = this.s.agents.resolve(null)

    for (const [name, p] of next.pipelines) {
      const have = this.s.pipelines.find((x) => x.name === name)
      const { spec, pos } = readPipeline(p.yaml)
      const w: FarmItemWarning[] = []
      const before = (id: string) => have?.spec.steps.find((s) => s.id === id)
      if (spec!.steps.some((s) => s.run.trim() !== '' && s.run !== before(s.id)?.run)) w.push({ code: 'runs_script', message: 'Has a script that runs on your workers.' })
      const secrets = [...new Set(spec!.steps.flatMap((s) => s.secrets.filter((n) => !before(s.id)?.secrets.includes(n))))]
      if (secrets.length) w.push({ code: 'uses_secrets', message: `Uses the secrets ${secrets.join(', ')}.` })
      const future = filesOf(agents)
      const files = (s: PipelineStep) => next.agents.get(s.component)?.agent.files ?? future(s)
      for (const x of pipelineWarnings(spec!, pos, files)) if (x.code.startsWith('push_')) w.push({ code: x.code, message: x.message })
      add('pipeline', name, p.file, have?.yaml ?? '', p.yaml, w)
    }
    for (const p of next.folders.has('pipelines') ? this.s.pipelines.filter((x) => !next.pipelines.has(x.name)) : []) {
      const users = this.s.projects.filter((x) => x.default_pipeline_id === p.id).map((x) => x.name)
      add('pipeline', p.name, '', p.yaml, '', [], users.length ? `${users.length === 1 ? `The project ${users[0]} uses` : `The projects ${users.join(', ')} use`} it as ${users.length === 1 ? 'its' : 'their'} default.` : '')
    }

    for (const [name, { file, agent }] of next.agents) {
      const have = agents.find((a) => a.name === name)
      const w: FarmItemWarning[] = []
      let blocked = ''
      if (have && (have.kind !== agent.kind || have.step_type !== agent.step_type)) {
        const how = (a: { kind: string; step_type: string }) => (a.kind === 'helper' ? 'is a helper' : `works as a${a.step_type === 'agent' ? 'n' : ''} ${a.step_type}`)
        blocked = `${have.title} ${how(have)} here and ${how(agent)} in the file. Give the file another name.`
      }
      const files = have?.files ?? usualFiles(agent.step_type)
      if (files === 'read' && agent.files !== 'read' && agent.kind === 'component') w.push({ code: 'files', message: 'Can now change files. Its step also gets the setup secrets and runs the setup script, which the author may have changed.' })
      const usual = have?.receives ?? this.s.agents.draft(null, 'new-one', { ...inputOf(agent), receives: null }, agent.kind, agent.step_type).receives
      const more = (['memory', 'diff'] as const).filter((k) => agent.receives.includes(k) && !usual.includes(k))
      if (more.length) w.push({ code: 'receives', message: `Now receives: ${more.map((k) => (k === 'memory' ? 'project memory' : 'the changes')).join(', ')}.` })
      if (agent.kind === 'helper') {
        const grown = agent.tools.filter((t) => have && have.tools.length > 0 && !have.tools.includes(t))
        if (agent.tools.length === 0 && (!have || have.tools.length > 0)) w.push({ code: 'tools', message: 'May use every tool of the step.' })
        else if (grown.length) w.push({ code: 'tools', message: `May now also use: ${grown.join(', ')}.` })
      }
      add('agent', name, file, have?.md ?? '', renderAgent(agent), w, blocked)
    }
    for (const a of next.folders.has('agents') ? agents.filter((x) => x.source === 'farm' && !next.agents.has(x.name)) : [])
      add('agent', a.name, '', a.md, '', a.replaces === '' && a.changed_in.length ? [{ code: 'removes_versions', message: `Also removes its versions in: ${a.changed_in.join(', ')}.` }] : [])

    for (const [key, t] of next.texts) {
      const protective = ['memory', 'test-rules', 'function-start'].includes(key)
      add('text', key, t.file, this.s.texts.list().find((x) => x.key === key)!.body.trimEnd(), t.body, protective ? [{ code: 'protective_text', message: 'This text also protects the agent from instructions hidden in notes, pages and files. Check that this part is still there.' }] : [])
    }
    for (const t of next.folders.has('texts') ? this.s.texts.list().filter((x) => x.changed && !next.texts.has(x.key)) : []) add('text', t.key, '', t.body.trimEnd(), '')
    return items
  }

  /** A hash over everything a comparison looks at. */
  state(): string {
    let h = 5381
    for (const c of JSON.stringify(this.write())) h = ((h * 33) ^ c.codePointAt(0)!) >>> 0
    return `sha256:mock${h.toString(16).padStart(8, '0')}`
  }

  /** The files a made-up archive or branch holds; see the top of this file. */
  private scenario(name: string): FarmFile[] {
    const files = this.write()
    const at = (path: string) => files.find((f) => f.path === path)
    const change = (path: string, from: string | RegExp, to: string) => {
      const f = at(path)
      if (f) f.body = f.body.replace(from, to)
    }
    if (/same/i.test(name)) return files
    if (/error/i.test(name)) {
      change('agents/coder.md', /effort: \w+/, 'effort: hi')
      change('pipelines/default.yaml', /profile: claude/, 'modle: claude-opus-5-6')
      files.push({ path: 'texts/finsh.md', body: 'Write a report.\n' })
      change('texts/finish.md', '/farm/out/report.md', 'a report')
      return files
    }
    change('pipelines/default.yaml', /  - id: approve\n    type: approval\n/, '')
    change('agents/reviewer.md', 'files: read', 'files: scratch')
    change('texts/finish.md', 'at most 80 words', 'at most 60 words')
    const added = [
      { path: 'pipelines/deploy.yaml', body: 'name: Deploy\ndescription: Builds, then deploys after your approval.\non_node_lost: ask\nsteps:\n  - id: build\n    type: check\n    name: Build\n    run: |\n      make build\n      make test\n  - id: approve\n    type: approval\n  - id: deploy\n    type: check\n    name: Deploy\n    run: ./deploy.sh\n    secrets: [DEPLOY_TOKEN]\n' },
      { path: 'agents/db-reviewer.md', body: '---\nname: db-reviewer\ndescription: Reads schema changes and says ok or asks for changes.\nmodel: claude-opus-5-6\neffort: high\nfarm:\n  title: DB reviewer\n  component: reviewer\n  receives: [rules, memory, reports, diff]\n---\n\nYou review changes of the database schema.\n- Look for locks, missing indexes and data that would be lost.\n' },
    ]
    // after they were applied, the farm writes them itself
    files.push(...added.filter((f) => !at(f.path)))
    // the farm has them, the files do not: one is free to go, one is a project's default
    const gone = new Set(['pipelines/quick-fix.yaml', 'pipelines/plan-first.yaml'])
    return files.filter((f) => !gone.has(f.path))
  }

  private answer(source: FarmFilesSource, files: FarmFile[], notes: FarmFilesPlan['notes']): MockResponse {
    if (this.plan) return { status: 200, body: this.plan }
    const next = this.read(files)
    if (next.errors.length) return { status: 200, body: { source, errors: next.errors, notes, items: [], files: [], state: '' } satisfies FarmFilesPlan }
    const kept = files.filter((f) => /^(pipelines|agents|texts)\//.test(f.path) && !f.path.endsWith('README.md'))
    return { status: 200, body: { source, errors: [], notes, items: this.compare(next), files: kept, state: this.state() } satisfies FarmFilesPlan }
  }

  private apply(b: Partial<FarmFilesApply>): MockResponse {
    if (b.state !== this.state()) return err(409, 'farm_changed', 'The farm changed after this comparison. Compare again.')
    const next = this.read(b.files ?? [])
    if (next.errors.length) return err(400, 'invalid', next.errors[0]!.message)
    const chosen = this.compare(next).filter((i) => (b.select ?? []).includes(i.id))
    const fields: Record<string, string> = {}
    for (const i of chosen) if (i.blocked) fields[i.id] = i.blocked
    // the farm as it would be: every agent a remaining pipeline names must exist and fit
    const removed = new Set(chosen.filter((i) => i.action === 'remove').map((i) => i.id))
    const agents = this.s.agents.resolve(null).filter((a) => !(removed.has(`agent:${a.name}`) && a.replaces === ''))
    for (const i of chosen) if (i.kind === 'agent' && i.next) agents.push({ ...agents[0]!, ...next.agents.get(i.name)!.agent })
    const pipelines = new Map(this.s.pipelines.map((p) => [p.name, p.yaml]))
    for (const i of chosen) if (i.kind === 'pipeline') i.next ? pipelines.set(i.name, i.next) : pipelines.delete(i.name)
    for (const [name, yaml] of pipelines) {
      const spec = readPipeline(yaml).spec
      const p = spec ? agentProblems(spec, agents, false)[0] : undefined
      if (p) fields[`pipeline:${name}`] = p.message
    }
    if (Object.keys(fields).length) return err(400, 'invalid', Object.values(fields)[0]!, fields)
    for (const i of chosen) {
      if (i.kind === 'pipeline') this.s.savePipeline(i.name, i.next)
      else if (i.kind === 'text') i.next ? this.s.texts.changed.set(i.name, i.next) : this.s.texts.changed.delete(i.name)
      else if (i.next) this.s.agents.set(null, i.name, next.agents.get(i.name)!.agent)
      else if (this.s.agents.below(null, i.name, this.s.agents.farm.get(i.name)!.kind)) this.s.agents.farm.delete(i.name)
      else this.s.agents.removeEverywhere(i.name)
      if (i.kind === 'text' && i.next === TEXTS.find((t) => t.key === i.name)?.default) this.s.texts.changed.delete(i.name)
    }
    this.s.emit('pipeline', { id: 0 })
    return { status: 200, body: { applied: chosen.length } }
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    if (path === '/api/farm-files' && method === 'GET') {
      const day = this.s.now().toISOString().slice(0, 10)
      return { status: 200, bytes: zip(this.write()), headers: { 'Content-Type': 'application/zip', 'Content-Disposition': `attachment; filename="farm-files-${day}.zip"` } }
    }
    if (method !== 'POST') return null
    if (path === '/api/farm-files/check') {
      if (typeof b.size !== 'number' || b.size === 0) return err(400, 'invalid', 'Choose a ZIP file.')
      if (b.size > 2 << 20) return err(413, 'too_large', 'The ZIP is too large (at most 2 MB).')
      const name = String(b.name ?? '')
      if (!/\.zip$/i.test(name)) return err(400, 'invalid', 'This file is not a ZIP archive.')
      return this.answer({ kind: 'zip', name: '', branch: '', commit: '', folder: '' }, this.scenario(name), [{ file: '', message: '2 files outside pipelines, agents and texts were left out.' }])
    }
    if (path === '/api/farm-files/check-repository') {
      const r = b as unknown as FarmFilesRepository
      const account = this.s.gitAccounts.find((a) => a.id === r.git_account_id)
      if (!account) return err(400, 'invalid', 'Choose a git account.', { git_account_id: 'Choose a git account.' })
      const repo = this.s.gitRepos.get(account.id)?.find((x) => x.url === r.url)
      if (!repo) return err(400, 'invalid', 'The address is not on this account. Choose a repository from the list.', { url: 'Choose a repository.' })
      if (!/^[A-Za-z0-9._/-]{1,200}$/.test(r.branch) || r.branch.includes('..')) return err(400, 'invalid', 'This is not a branch name.', { branch: 'This is not a branch name.' })
      if (r.branch === 'missing') return err(400, 'invalid', `There is no branch ${r.branch} in ${repo.full_name}.`, { branch: `There is no branch ${r.branch}.` })
      return this.answer({ kind: 'repository', name: repo.full_name, branch: r.branch, commit: '1a2b3c4', folder: r.folder }, this.scenario(`${repo.full_name} ${r.branch} ${r.folder}`), [])
    }
    if (path === '/api/farm-files/apply') return this.apply(b as Partial<FarmFilesApply>)
    return null
  }
}

// ---- a ZIP without compression ----
const CRC = Array.from({ length: 256 }, (_, n) => {
  let c = n
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
  return c >>> 0
})
export function zip(files: FarmFile[]): Uint8Array<ArrayBuffer> {
  const enc = new TextEncoder()
  const parts: Uint8Array[] = []
  const central: Uint8Array[] = []
  let offset = 0
  const record = (size: number, put: (v: DataView) => void) => {
    const b = new Uint8Array(size)
    put(new DataView(b.buffer))
    return b
  }
  for (const f of files) {
    const name = enc.encode(f.path)
    const data = enc.encode(f.body)
    let crc = 0xffffffff
    for (const x of data) crc = CRC[(crc ^ x) & 0xff]! ^ (crc >>> 8)
    crc = (crc ^ 0xffffffff) >>> 0
    // both headers share version, UTF-8 flag, no compression, 1980-01-01, CRC, sizes and the length of the name
    const common = (v: DataView, at: number) => {
      v.setUint16(at, 20, true)
      v.setUint16(at + 2, 0x0800, true)
      v.setUint16(at + 8, 33, true)
      v.setUint32(at + 10, crc, true)
      v.setUint32(at + 14, data.length, true)
      v.setUint32(at + 18, data.length, true)
      v.setUint16(at + 22, name.length, true)
    }
    const local = record(30, (v) => {
      v.setUint32(0, 0x04034b50, true)
      common(v, 4)
    })
    const start = offset
    central.push(
      record(46, (v) => {
        v.setUint32(0, 0x02014b50, true)
        v.setUint16(4, 20, true)
        common(v, 6)
        v.setUint32(42, start, true)
      }),
      name,
    )
    parts.push(local, name, data)
    offset += 30 + name.length + data.length
  }
  const size = central.reduce((n, p) => n + p.length, 0)
  const end = record(22, (v) => {
    v.setUint32(0, 0x06054b50, true)
    v.setUint16(8, files.length, true)
    v.setUint16(10, files.length, true)
    v.setUint32(12, size, true)
    v.setUint32(16, offset, true)
  })
  const all = [...parts, ...central, end]
  const out = new Uint8Array(all.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of all) {
    out.set(p, at)
    at += p.length
  }
  return out
}
