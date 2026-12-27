// Memory, suggestions and project functions of the mock API, and the model catalogue. MockServer owns one instance
// (`server.r2`) and delegates these paths to `handle`. All data below is invented.
import type { ActionStart, Fact, MemoryFile, Project, Proposal, ProposalKind, Skill, SummaryEntry, TaskRef } from '../api/types'
import { COMPONENT_NAMES, HELPER_TOOLS, LIMITS } from '../api/types'
import { MODELS } from './models'
import { makeStep } from './pipeline'
import type { MockResponse, MockServer } from './server'

export interface ActionDef {
  id: string
  title: string
  description: string
  button: string
}
/** The registry of project functions. A new function is one entry. */
export const ACTIONS: ActionDef[] = [
  { id: 'setup', title: 'Set up project', button: 'Set up', description: 'Reads the repository and suggests what agents need to work in it: rules, skills, helpers and a setup script. Existing rules files are imported. You approve each item; nothing is written to the repository.' },
  { id: 'analyse', title: 'Analyse project', button: 'Analyse', description: 'Studies the code, tests and history and reports the most important risks and next improvements. It suggests nothing and changes nothing.' },
]

interface ProposalRec extends Proposal {
  project_id: number
}

const ago = (now: Date, sec: number) => new Date(now.getTime() - sec * 1000).toISOString()

export class Round2 {
  /** project id -> facts (newest change first) */
  facts = new Map<number, Fact[]>()
  summaries = new Map<number, (SummaryEntry & { hidden: boolean })[]>()
  files = new Map<number, MemoryFile[]>()
  proposals: ProposalRec[] = []
  private nextId = { fact: 100, proposal: 100, file: 10 }

  constructor(private s: MockServer) {}

  /** invented memory for project 1 and a finished "Set up project" task with suggestions */
  seed() {
    const now = this.s.now()
    const t = (id: number, title: string): TaskRef => ({ id, title })
    this.facts.set(1, [
      { id: 1, body: 'Migrations run with make migrate; the app does not run them at start.', task: t(127, 'Card spending limits'), created_at: ago(now, 86400 * 3), updated_at: ago(now, 86400 * 3) },
      { id: 2, body: 'Use tabs, not spaces, in Go files.', task: null, created_at: ago(now, 86400 * 5), updated_at: ago(now, 86400 * 5) },
    ])
    this.summaries.set(1, [
      { task: t(133, 'Update dotfiles for new terminal'), title: 'Updated the dotfiles', body: 'Changed the terminal profile.\nTests passed twice.', in_prompts: true, created_at: ago(now, 86400), hidden: false },
      { task: t(135, 'Housekeeping task 1'), title: 'Housekeeping', body: 'Removed unused files.', in_prompts: false, created_at: ago(now, 86400 * 2), hidden: false },
    ])
    this.files.set(1, [{ id: 1, path: 'AGENTS.md', body: '# Agents\nRun make test before you finish.', task: t(150, 'Set up project'), updated_at: ago(now, 86400) }])
    const task = this.s.buildTask({ id: 150, title: 'Set up project', projectId: 1, status: 'completed', stage: 1, age: 86400, worker: 1 })
    task.action = 'setup'
    task.description = ACTIONS[0]!.description
    this.s.tasks.push(task)
    const base = { project_id: 1, task: t(150, 'Set up project'), status: 'proposed' as const, created_at: ago(now, 86400), replaces: '', note: '', meta: {}, updates: null }
    this.proposals.push(
      { ...base, id: 1, kind: 'fact', name: '', body: 'Migrations run with make migrate, not at app start.', path: '', note: 'The Makefile and README agree.', updates: { id: 1, body: 'Migrations run with make migrate; the app does not run them at start.' } },
      { ...base, id: 2, kind: 'repo_rules', name: '', body: '# Agents\nRun make test before you finish.', path: 'AGENTS.md' },
      { ...base, id: 3, kind: 'skill', name: 'go-style', body: '---\nname: go-style\ndescription: How Go code is written in this project\n---\nUse tabs.', path: '.claude/skills/go-style/SKILL.md' },
      { ...base, id: 4, kind: 'rules', name: '', body: 'Build with make build. Check with make lint and make test.', path: '', note: 'No rules are written yet.' },
    )
    this.nextId.proposal = 5
    this.refreshCounts()
  }

  // ---- derived data ----
  proposalsOfTask(taskId: number): Proposal[] {
    return this.proposals.filter((p) => p.task.id === taskId).map(({ project_id: _p, ...rest }) => rest)
  }

  private openFor(projectId: number): ProposalRec[] {
    return this.proposals.filter((p) => p.project_id === projectId && p.status === 'proposed' && this.s.task(p.task.id)?.status === 'completed')
  }

  /** keeps Project.open_proposals and the facts text fields current */
  refreshCounts() {
    for (const p of this.s.projects) {
      p.open_proposals = this.openFor(p.id).length
      p.facts_instructions_default = this.s.texts.get('facts')
    }
  }

  addProposal(projectId: number, taskId: number, over: Partial<Proposal> & { kind: ProposalKind; body: string }): Proposal {
    const task = this.s.task(taskId)
    const rec: ProposalRec = {
      id: this.nextId.proposal++, name: '', meta: {}, path: '', note: '', updates: null, replaces: '', status: 'proposed', created_at: this.s.now().toISOString(),
      task: { id: taskId, title: task?.title ?? `Task ${taskId}` }, project_id: projectId, ...over,
    }
    this.proposals.push(rec)
    this.refreshCounts()
    return rec
  }

  // ---- project functions ----
  private actionList(projectId: number) {
    return ACTIONS.map((a) => {
      const mine = this.s.tasks.filter((t) => t.project.id === projectId && t.action === a.id)
      const running = mine.find((t) => ['queued', 'running', 'needs_human'].includes(t.status))
      const last = mine.filter((t) => ['completed', 'failed', 'canceled'].includes(t.status)).sort((x, y) => y.id - x.id)[0]
      return {
        id: a.id, title: a.title, description: a.description, button: a.button,
        running_task: running ? { id: running.id, title: running.title } : null,
        last_task: last ? { id: last.id, title: last.title, at: last.updated_at } : null,
      }
    })
  }

  private startAction(p: Project, id: string, b: Partial<ActionStart>): MockResponse {
    const def = ACTIONS.find((a) => a.id === id)
    if (!def) return { status: 404, body: { error: 'not_found', message: 'There is no such project function.' } }
    const running = this.s.tasks.find((t) => t.project.id === p.id && t.action === id && ['queued', 'running', 'needs_human'].includes(t.status))
    if (running) return { status: 409, body: { error: 'already_running', message: `${def.title} is already running: task #${running.id}.` } }
    if (!p.repositories.some((r) => r.id === b.repository_id) && p.repositories.length > 0 && b.repository_id) return { status: 400, body: { error: 'invalid', message: 'Choose a repository of this project.', fields: { repository_id: 'Choose one' } } }
    const pin = b.worker_id ? this.s.workers.find((w) => w.id === b.worker_id) : null
    if (pin === undefined) return { status: 400, body: { error: 'invalid', message: 'That worker does not exist.', fields: { worker_id: 'That worker does not exist.' } } }
    if (pin && !p.all_workers && !p.worker_ids.includes(pin.id)) {
      const message = `This project does not use ${pin.name}. Choose another worker, or allow it in the project settings.`
      return { status: 400, body: { error: 'invalid', message, fields: { worker_id: message } } }
    }
    const step = makeStep('study', 'agent', { name: 'Study the project', profile: b.profile || 'claude', model: b.model ?? '', effort: b.effort ?? '' })
    const spec = { name: def.title, description: '', on_node_lost: 'ask' as const, steps: [step] }
    const t = this.s.buildTask({ id: this.s.takeTaskId(), title: def.title, projectId: p.id, status: 'queued', stage: 0, age: 1, spec, repoId: b.repository_id || undefined, queueReason: pin ? `Starts when ${pin.name} is free` : 'Starts when a worker is free' })
    t.action = id
    t.worker_pin = pin ? { id: pin.id, name: pin.name } : null
    // a function always reads only, and its text is not a component's
    t.steps[0]!.component = ''
    t.steps[0]!.files = 'read'
    t.description = [def.description, b.notes?.trim()].filter(Boolean).join('\n\n')
    this.s.tasks.unshift(t)
    this.s.recount()
    this.s.emit('task', { id: t.id })
    this.s.emit('project', { id: p.id })
    return { status: 201, body: t }
  }

  // ---- decisions ----
  private decide(rec: ProposalRec, edit: { body?: string; name?: string }): MockResponse | null {
    const p = this.s.projects.find((x) => x.id === rec.project_id)!
    const body = (edit.body ?? rec.body).trim()
    const name = (edit.name ?? rec.name).trim()
    const bad = (field: string, message: string): MockResponse => ({ status: 400, body: { error: 'invalid', message, fields: { [field]: message } } })
    const now = this.s.now().toISOString()
    switch (rec.kind) {
      case 'fact': {
        if (!body || body.length > LIMITS.fact) return bad('body', `Write one or two sentences, at most ${LIMITS.fact} characters.`)
        const list = this.facts.get(p.id) ?? []
        const target = rec.updates ? list.find((f) => f.id === rec.updates!.id) : undefined
        if (target) Object.assign(target, { body, task: rec.task, updated_at: now })
        else list.unshift({ id: this.nextId.fact++, body, task: rec.task, created_at: now, updated_at: now })
        this.facts.set(p.id, list)
        break
      }
      case 'rules':
        if (!body) return bad('body', 'The rules are empty.')
        p.instructions = p.instructions.trim() ? `${p.instructions.trim()}\n\n${body}` : body
        break
      case 'repo_rules': {
        const list = this.files.get(p.id) ?? []
        const f = list.find((x) => x.path === rec.path)
        if (f) Object.assign(f, { body, task: rec.task, updated_at: now })
        else list.push({ id: this.nextId.file++, path: rec.path, body, task: rec.task, updated_at: now })
        this.files.set(p.id, list)
        break
      }
      case 'skill': {
        if (!/^[a-z][a-z0-9-]{0,63}$/.test(name)) return bad('name', 'Use lowercase letters, digits and "-".')
        if (!body) return bad('body', 'The skill is empty.')
        const description = /^description:\s*(.+)$/m.exec(body)?.[1]?.trim() ?? ''
        const skill: Skill = { name, description, body, updated_at: now, offer: !rec.path, source_path: rec.path, source_task: rec.task }
        this.s.skillBodies.set(`${p.id}/${name}`, skill)
        p.skills = [...p.skills.filter((x) => x.name !== name), { name, description, updated_at: now, offer: skill.offer, source_path: rec.path, source_task: rec.task }].sort((x, y) => x.name.localeCompare(y.name))
        break
      }
      case 'agent': {
        if (!/^[a-z][a-z0-9-]{0,63}$/.test(name) || (COMPONENT_NAMES as readonly string[]).includes(name)) return bad('name', 'Use another name for the helper.')
        // no list means every tool; a list in which no tool is known stays a narrow one
        const wanted = rec.meta.tools ?? []
        const known = wanted.filter((x) => (HELPER_TOOLS as readonly string[]).includes(x))
        const model = rec.meta.model ?? ''
        const effort = (rec.meta.effort ?? '') as ActionStart['effort']
        const codex = /^(gpt-|codex-|o1|o3|o4)/.test(model)
        this.s.agents.set(p.id, name, {
          kind: 'helper', title: rec.meta.title || name, description: rec.meta.description ?? '', instructions: body, tools: wanted.length > 0 && known.length === 0 ? ['Read', 'Grep', 'Glob'] : known,
          ...(codex ? { codex_model: model, codex_effort: effort } : { model, effort }),
        }, { path: rec.path, task: rec.task })
        break
      }
      case 'setup_script':
        if (!body) return bad('body', 'The script is empty.')
        p.setup_script = body
        break
    }
    return null
  }

  private canDecide(rec: ProposalRec): boolean {
    const t = this.s.task(rec.task.id)
    return !!t && (t.status === 'completed' || (t.status === 'needs_human' && t.human_reason === 'approval'))
  }

  // ---- HTTP ----
  /** Returns a response for a round 2 path, or null when the path is not one of them. */
  handle(method: string, path: string, q: URLSearchParams, b: Record<string, unknown>): MockResponse | null {
    const err = (status: number, error: string, message: string, fields?: Record<string, string>): MockResponse => ({ status, body: { error, message, ...(fields ? { fields } : {}) } })
    const proj = (id: string): Project | null => this.s.projects.find((x) => x.id === Number(id)) ?? null
    const noProject = () => err(404, 'not_found', 'There is no project with this number.')
    let m: RegExpMatchArray | null

    if (path === '/api/models' && method === 'GET') return { status: 200, body: MODELS }

    if ((m = path.match(/^\/api\/projects\/(\d+)\/memory$/)) && method === 'GET') {
      const p = proj(m[1]!)
      if (!p) return noProject()
      const text = (q.get('q') ?? '').trim().toLowerCase()
      const hit = (s: string) => !text || s.toLowerCase().includes(text)
      const facts = (this.facts.get(p.id) ?? []).filter((f) => hit(f.body)).sort((x, y) => y.updated_at.localeCompare(x.updated_at))
      const sums = (this.summaries.get(p.id) ?? []).filter((x) => !x.hidden && hit(`${x.title} ${x.body}`)).sort((x, y) => y.created_at.localeCompare(x.created_at))
      const fo = Number(q.get('facts_offset') ?? 0)
      const to = Number(q.get('tasks_offset') ?? 0)
      return {
        status: 200,
        body: {
          rules: p.instructions, facts: facts.slice(fo, fo + LIMITS.memoryPage), facts_total: facts.length,
          summaries: sums.slice(to, to + LIMITS.memoryPage).map(({ hidden: _h, ...rest }) => rest), summaries_total: sums.length,
          files: this.files.get(p.id) ?? [],
        },
      }
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/facts$/)) && method === 'POST') {
      const p = proj(m[1]!)
      if (!p) return noProject()
      const body = String(b.body ?? '').trim()
      if (!body || body.length > LIMITS.fact) return err(400, 'invalid', `Write a note of 1 to ${LIMITS.fact} characters.`, { body: 'Required' })
      const now = this.s.now().toISOString()
      const f: Fact = { id: this.nextId.fact++, body, task: null, created_at: now, updated_at: now }
      this.facts.set(p.id, [f, ...(this.facts.get(p.id) ?? [])])
      this.s.emit('project', { id: p.id })
      return { status: 201, body: f }
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/facts\/(\d+)$/))) {
      const p = proj(m[1]!)
      if (!p) return noProject()
      const list = this.facts.get(p.id) ?? []
      const f = list.find((x) => x.id === Number(m![2]))
      if (!f) return err(404, 'not_found', 'There is no such fact in this project.')
      if (method === 'DELETE') {
        this.facts.set(p.id, list.filter((x) => x !== f))
        this.s.emit('project', { id: p.id })
        return { status: 204 }
      }
      if (method === 'PUT') {
        const body = String(b.body ?? '').trim()
        if (!body || body.length > LIMITS.fact) return err(400, 'invalid', `Write a note of 1 to ${LIMITS.fact} characters.`, { body: 'Required' })
        Object.assign(f, { body, updated_at: this.s.now().toISOString() })
        this.s.emit('project', { id: p.id })
        return { status: 200, body: f }
      }
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/summaries\/(\d+)$/)) && method === 'DELETE') {
      const p = proj(m[1]!)
      if (!p) return noProject()
      const row = (this.summaries.get(p.id) ?? []).find((x) => x.task.id === Number(m![2]))
      if (!row) return err(404, 'not_found', 'There is no such task in this project memory.')
      row.hidden = true
      this.s.emit('project', { id: p.id })
      return { status: 204 }
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/files\/(\d+)$/)) && method === 'DELETE') {
      const p = proj(m[1]!)
      if (!p) return noProject()
      const list = this.files.get(p.id) ?? []
      if (!list.some((x) => x.id === Number(m![2]))) return err(404, 'not_found', 'There is no such file in this project.')
      this.files.set(p.id, list.filter((x) => x.id !== Number(m![2])))
      this.s.emit('project', { id: p.id })
      return { status: 204 }
    }

    if ((m = path.match(/^\/api\/projects\/(\d+)\/proposals$/)) && method === 'GET') {
      const p = proj(m[1]!)
      if (!p) return noProject()
      return { status: 200, body: this.openFor(p.id).map(({ project_id: _p, ...rest }) => rest) }
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/proposals\/import$/)) && method === 'POST') {
      const p = proj(m[1]!)
      if (!p) return noProject()
      const ids = (b.ids as number[] | undefined) ?? []
      const recs = ids.map((id) => this.proposals.find((x) => x.id === id && x.project_id === p.id))
      if (recs.some((r) => !r || !r.path || (r.kind !== 'repo_rules' && r.kind !== 'skill'))) return err(400, 'invalid', 'Only unchanged imports of repository files can be approved together.')
      const approved: Proposal[] = []
      const failed: { id: number; message: string }[] = []
      for (const r of recs as ProposalRec[]) {
        if (r.status !== 'proposed') { failed.push({ id: r.id, message: 'Already decided.' }); continue }
        const e = this.decide(r, {})
        if (e) { failed.push({ id: r.id, message: (e.body as { message: string }).message }); continue }
        r.status = 'approved'
        const { project_id: _p, ...rest } = r
        approved.push(rest)
      }
      this.refreshCounts()
      this.s.emit('project', { id: p.id })
      return { status: 200, body: { approved, failed } }
    }
    if ((m = path.match(/^\/api\/proposals\/(\d+)\/(approve|reject)$/)) && method === 'POST') {
      const rec = this.proposals.find((x) => x.id === Number(m![1]))
      if (!rec) return err(404, 'not_found', 'This suggestion was replaced by a newer one.')
      if (rec.status !== 'proposed') return err(409, 'already_decided', 'This suggestion was decided already.')
      if (m[2] === 'approve') {
        if (!this.canDecide(rec)) return err(409, 'wrong_state', 'The task has not finished yet. Decide when it is completed or waits for your approval.')
        const e = this.decide(rec, { body: typeof b.body === 'string' ? b.body : undefined, name: typeof b.name === 'string' ? b.name : undefined })
        if (e) return e
        if (typeof b.body === 'string') rec.body = b.body
        if (typeof b.name === 'string') rec.name = b.name
        rec.status = 'approved'
      } else rec.status = 'rejected'
      this.refreshCounts()
      this.s.emit('project', { id: rec.project_id })
      this.s.emit('task', { id: rec.task.id })
      const { project_id: _p, ...rest } = rec
      return { status: 200, body: rest }
    }

    if ((m = path.match(/^\/api\/projects\/(\d+)\/actions$/)) && method === 'GET') return proj(m[1]!) ? { status: 200, body: this.actionList(Number(m[1])) } : noProject()
    if ((m = path.match(/^\/api\/projects\/(\d+)\/actions\/([a-z][a-z0-9-]*)$/)) && method === 'POST') {
      const p = proj(m[1]!)
      return p ? this.startAction(p, m[2]!, b as Partial<ActionStart>) : noProject()
    }
    return null
  }
}
