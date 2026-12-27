// Contract F: the navigation, the routes of the new pages, the live hints and the React Query hooks of round 2,
// all against the mock API.
import { renderHook, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { agentInput, renderApp } from '../test-utils'
import { installMock } from '../mock/install'
import { ApiError } from '../api/client'
import { keys, memoryPath, useActions, useAgent, useAgentMutations, useAgents, useMemory, useMemoryMutations, useModels, useProposalMutations, useProposals, useStartAction } from '../api/hooks'
import { applyHint } from './live'

describe('navigation', () => {
  it('lists Control room, Projects, Pipelines, Agents, Connections and FAQ', async () => {
    renderApp('/')
    const nav = await screen.findByRole('navigation', { name: 'Main' })
    expect([...nav.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['Control room', 'Projects', 'Pipelines', 'Agents', 'Connections', 'FAQ'])
    expect(nav.querySelector('a[href="/connections"]')).not.toBeNull()
    expect(nav.querySelector('a[href="/agents"]')).not.toBeNull()
    expect(nav).not.toHaveTextContent('Git accounts')
  })

  it('/git-accounts redirects to /connections', async () => {
    renderApp('/git-accounts')
    expect(await screen.findByRole('heading', { name: 'Connect GitHub or GitLab' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Connections' })).toHaveClass('active')
  })
})

function wrapper(client: QueryClient) {
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <MemoryRouter>{children}</MemoryRouter>
    </QueryClientProvider>
  )
}
function setup() {
  const installed = installMock()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return { ...installed, client, wrap: wrapper(client) }
}

describe('hooks and mock handlers of round 2', () => {
  it('models: the catalogue with efforts, aliases last', async () => {
    const { wrap } = setup()
    const { result } = renderHook(() => useModels(), { wrapper: wrap })
    await waitFor(() => expect(result.current.data).toBeDefined())
    const m = result.current.data!
    expect(m.find((x) => x.id === 'claude-opus-5-6')).toMatchObject({ label: 'Opus 5.6', harness: 'claude', default_effort: 'medium', older: false, alias_of: null })
    expect(m.find((x) => x.id === 'opus')).toMatchObject({ alias_of: 'claude-opus-5-6' })
    expect(m.filter((x) => x.harness === 'codex')).toHaveLength(6)
  })

  it('agents: built-ins, a project copy over the farm row, reset', async () => {
    const { wrap, server } = setup()
    const { result } = renderHook(() => ({ farm: useAgents(), proj: useAgents(1), one: useAgent('researcher', 1), m: useAgentMutations(1) }), { wrapper: wrap })
    await waitFor(() => expect(result.current.proj.data).toBeDefined())
    expect(result.current.farm.data!.map((a) => a.name)).toEqual(['planner', 'coder', 'reviewer', 'tester', 'analyst', 'researcher', 'adviser'])
    expect(result.current.farm.data![5]).toMatchObject({ source: 'builtin', model: 'claude-haiku-5-5', effort: 'medium', kind: 'helper' })
    expect(result.current.farm.data![0]).toMatchObject({ kind: 'component', step_type: 'plan', model: 'claude-opus-5-6', effort: 'high', codex_model: 'gpt-6.2-sol', tools: [], used_by: ['Plan first'] })
    expect(result.current.farm.data![5]!.used_by).toEqual(['Default', 'Full', 'Plan first', 'Quick fix', 'Research'])
    const edit = agentInput({ title: 'Researcher', description: 'Reads.', model: 'claude-sonnet-5-6', effort: 'low', tools: ['Read'], instructions: 'Project text.' })
    await result.current.m.put.mutateAsync({ name: 'researcher', input: edit })
    await waitFor(() => expect(result.current.one.data?.source).toBe('project'))
    expect(result.current.one.data).toMatchObject({ replaces: 'builtin', instructions: 'Project text.', tools: ['Read'], codex_model: 'gpt-6-luna', changed: ['description', 'model', 'effort', 'tools', 'instructions'] })
    expect(server.agents.resolve(null)[5]).toMatchObject({ source: 'builtin', changed_in: ['payments'] }) // the farm's agent is unchanged and names the project
    await result.current.m.remove.mutateAsync('researcher')
    await waitFor(() => expect(result.current.one.data?.source).toBe('builtin'))
  })

  it('agents: an added helper needs a description and instructions; without tools it may use all of them', async () => {
    const { wrap } = setup()
    const { result } = renderHook(() => useAgentMutations(), { wrapper: wrap })
    const bad = await result.current.put.mutateAsync({ name: 'db-expert', input: agentInput({ title: 'DB' }) }).catch((e: ApiError) => e)
    expect(bad).toBeInstanceOf(ApiError)
    expect((bad as ApiError).fields).toMatchObject({ description: expect.any(String), instructions: expect.any(String) })
    const ok = await result.current.put.mutateAsync({ name: 'db-expert', input: agentInput({ title: 'DB', description: 'Schema questions', instructions: 'x' }) })
    expect(ok).toMatchObject({ name: 'db-expert', kind: 'helper', source: 'farm', replaces: '', tools: [], model: 'claude-sonnet-5-6', effort: 'medium' })
    const tool = await result.current.put.mutateAsync({ name: 'db-expert', input: agentInput({ tools: ['Look'] }) }).catch((e: ApiError) => e)
    expect((tool as ApiError).fields.tools).toContain("Unknown tool 'Look'")
  })

  it('agents: deleting a farm helper that a saved pipeline uses is 409 in_use', async () => {
    const { wrap, server } = setup()
    const { result } = renderHook(() => useAgentMutations(), { wrapper: wrap })
    await result.current.put.mutateAsync({ name: 'db-expert', input: agentInput({ title: 'DB', description: 'Schema', tools: ['Read'], instructions: 'x' }) })
    server.pipelines[0]!.spec.steps[0]!.subagents = ['db-expert']
    const e = await result.current.remove.mutateAsync('db-expert').catch((x: ApiError) => x)
    expect(e).toMatchObject({ status: 409, code: 'in_use' })
    expect((e as ApiError).message).toContain('Default')
  })

  it('memory: facts are added, searched, edited and deleted; a summary is removed from memory', async () => {
    const { wrap } = setup()
    const { result } = renderHook(() => ({ mem: useMemory(1, { q: 'tabs' }), all: useMemory(1), m: useMemoryMutations(1) }), { wrapper: wrap })
    await waitFor(() => expect(result.current.all.data).toBeDefined())
    expect(result.current.all.data).toMatchObject({ facts_total: 2, summaries_total: 2 })
    expect(result.current.all.data!.facts[0]).toMatchObject({ task: { id: 127 } })
    expect(result.current.all.data!.files).toHaveLength(1)
    await waitFor(() => expect(result.current.mem.data?.facts_total).toBe(1))
    const f = await result.current.m.addFact.mutateAsync('Run make seed first.')
    expect(f).toMatchObject({ body: 'Run make seed first.', task: null })
    await waitFor(() => expect(result.current.all.data?.facts_total).toBe(3))
    await result.current.m.putFact.mutateAsync({ id: f.id, body: 'Run make seed once.' })
    await result.current.m.deleteFact.mutateAsync(f.id)
    await waitFor(() => expect(result.current.all.data?.facts_total).toBe(2))
    const bad = await result.current.m.addFact.mutateAsync('  ').catch((e: ApiError) => e)
    expect(bad).toMatchObject({ status: 400 })
    await result.current.m.removeSummary.mutateAsync(133)
    await waitFor(() => expect(result.current.all.data?.summaries_total).toBe(1))
    expect(memoryPath(1, { q: 'a b', factsOffset: 20 })).toBe('/api/projects/1/memory?q=a+b&facts_offset=20')
    expect(memoryPath(2)).toBe('/api/projects/2/memory')
  })

  it('suggestions: open ones belong to completed tasks; approve with an edit; twice is 409; import is refused for other kinds', async () => {
    const { wrap, server } = setup()
    const { result } = renderHook(() => ({ list: useProposals(1), mem: useMemory(1), m: useProposalMutations() }), { wrapper: wrap })
    await waitFor(() => expect(result.current.list.data).toHaveLength(4))
    expect((await server.handle('GET', '/api/projects/1', undefined).body) as { open_proposals: number }).toMatchObject({ open_proposals: 4 })
    // a fact that updates another: the old text is shown by the page, the new text is saved
    const a = await result.current.m.approve.mutateAsync({ id: 1, body: 'Migrations run with make migrate.' })
    expect(a.status).toBe('approved')
    const fact = server.r2.facts.get(1)!.find((f) => f.id === 1)!
    expect(fact).toMatchObject({ body: 'Migrations run with make migrate.', task: { id: 150 } })
    const again = await result.current.m.approve.mutateAsync({ id: 1 }).catch((e: ApiError) => e)
    expect(again).toMatchObject({ status: 409, code: 'already_decided' })
    // a setup script and rules replace or append
    const rejected = await result.current.m.reject.mutateAsync(4)
    expect(rejected.status).toBe('rejected')
    // the import takes the two unchanged imports in one request
    const done = await result.current.m.importMany.mutateAsync({ projectId: 1, ids: [2, 3] })
    expect(done.approved.map((p) => p.id)).toEqual([2, 3])
    expect(server.r2.files.get(1)!.map((f) => f.path)).toEqual(['AGENTS.md'])
    expect(server.projects[0]!.skills.find((s) => s.name === 'go-style')).toMatchObject({ source_path: '.claude/skills/go-style/SKILL.md', offer: false })
    await waitFor(() => expect(result.current.list.data).toHaveLength(0))
    const wrong = await result.current.m.importMany.mutateAsync({ projectId: 1, ids: [1] }).catch((e: ApiError) => e)
    expect(wrong).toMatchObject({ status: 400 })
  })

  it('suggestions: one of a task that has not finished cannot be approved', async () => {
    const { wrap, server } = setup()
    const p = server.r2.addProposal(1, 127, { kind: 'fact', body: 'A fact of a running task.' })
    const { result } = renderHook(() => ({ list: useProposals(1), m: useProposalMutations() }), { wrapper: wrap })
    await waitFor(() => expect(result.current.list.data).toBeDefined())
    expect(result.current.list.data!.some((x) => x.id === p.id)).toBe(false) // not listed on the project yet
    expect(server.task(127)!.proposals.map((x) => x.id)).toEqual([p.id]) // but on the task's own page
    const e = await result.current.m.approve.mutateAsync({ id: p.id }).catch((x: ApiError) => x)
    expect(e).toMatchObject({ status: 409, code: 'wrong_state' })
    expect(await result.current.m.approve.mutateAsync({ id: 999 }).catch((x: ApiError) => x)).toMatchObject({ status: 404 })
  })

  it('project functions: a list, a start that opens a task, and a refused second start', async () => {
    const { wrap, server } = setup()
    const { result } = renderHook(() => ({ list: useActions(1), start: useStartAction(1) }), { wrapper: wrap })
    await waitFor(() => expect(result.current.list.data).toBeDefined())
    expect(result.current.list.data!.map((a) => a.id)).toEqual(['setup', 'analyse'])
    expect(result.current.list.data![0]).toMatchObject({ running_task: null, last_task: { id: 150 } })
    const input = { repository_id: 1, worker_id: null, profile: 'claude', model: '', effort: '' as const, notes: 'Look at docs too.' }
    const t = await result.current.start.mutateAsync({ action: 'analyse', input })
    expect(t).toMatchObject({ action: 'analyse', status: 'queued', title: 'Analyse project' })
    expect(t.description).toContain('Look at docs too.')
    expect(t.pipeline.steps).toHaveLength(1)
    await waitFor(() => expect(result.current.list.data![1]!.running_task).toEqual({ id: t.id, title: 'Analyse project' }))
    const second = await result.current.start.mutateAsync({ action: 'analyse', input }).catch((e: ApiError) => e)
    expect(second).toMatchObject({ status: 409, code: 'already_running' })
    expect((second as ApiError).message).toBe(`Analyse project is already running: task #${t.id}.`)
    expect(server.tasks[0]!.id).toBe(t.id)
    expect(await result.current.start.mutateAsync({ action: 'nope', input }).catch((e: ApiError) => e)).toMatchObject({ status: 404 })
  })

  it('skills: the offer flag is kept, defaults to true for a new skill, and an edit drops the import mark', async () => {
    const { server } = setup()
    const put = (body: string, offer?: boolean) => server.handle('PUT', '/api/projects/1/skills/go', offer === undefined ? { body } : { body, offer }).body as { offer: boolean; source_path: string }
    expect(put('# Go').offer).toBe(true)
    expect(put('# Go 2', false).offer).toBe(false)
    expect(put('# Go 3').offer).toBe(false)
  })

  it('worker: the outdated flag exists and a project carries the new fields', () => {
    const { server } = setup()
    expect(server.workers.every((w) => w.outdated === false)).toBe(true)
    expect(server.projects[0]).toMatchObject({ suggest_facts: true, facts_instructions: '', open_proposals: 4 })
    server.handle('GET', '/api/projects/1', undefined)
    expect(server.projects[0]!.facts_instructions_default).toContain('Suggest at most 3 facts')
    server.handle('PATCH', '/api/projects/1', { suggest_facts: false, facts_instructions: 'In Russian.' })
    expect(server.projects[0]).toMatchObject({ suggest_facts: false, facts_instructions: 'In Russian.' })
  })

  it('a new task follows the project default for facts unless the request says', () => {
    const { server } = setup()
    server.projects[0]!.suggest_facts = false
    const mk = (suggest: boolean | null) =>
      (server.handle('POST', '/api/tasks', {
        project_id: 1, repository_id: 1, base_branch: 'main', description: 'Do it', done_when: '', pipeline_name: 'Default', pipeline: server.pipelines[0]!.spec,
        worker_id: null, on_node_lost: 'ask', time_limit_s: 7200, suggest_facts: suggest,
      }).body as { suggest_facts: boolean }).suggest_facts
    expect(mk(null)).toBe(false)
    expect(mk(true)).toBe(true)
  })
})

describe('live hints', () => {
  it('a project hint refreshes memory, agents, skills, suggestions and functions of that project', () => {
    const qc = new QueryClient()
    const seen: unknown[][] = []
    qc.invalidateQueries = ((f: { queryKey: unknown[] }) => {
      seen.push(f.queryKey)
      return Promise.resolve()
    }) as never
    applyHint(qc, 'project', { id: 7 })
    expect(seen).toEqual(expect.arrayContaining([keys.project(7), ['memory', 7], keys.agents(7), ['skill', 7], keys.proposals(7), keys.actions(7)]))
  })

  it('a pipeline hint also refreshes the farm agents and prompt previews', () => {
    const qc = new QueryClient()
    const seen: unknown[][] = []
    qc.invalidateQueries = ((f: { queryKey: unknown[] }) => {
      seen.push(f.queryKey)
      return Promise.resolve()
    }) as never
    applyHint(qc, 'pipeline', { id: 2 })
    expect(seen).toEqual(expect.arrayContaining([keys.pipeline(2), keys.pipelines, ['agents'], ['prompt-preview'], keys.texts, keys.overview]))
  })
})
