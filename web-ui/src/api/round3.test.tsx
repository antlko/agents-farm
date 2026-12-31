// The client functions and hooks of round 3 against the mock API.
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { vi } from 'vitest'
import { agentInput } from '../test-utils'
import { installMock } from '../mock/install'
import type { MockOptions } from '../mock/server'
import { ApiError, stepIssues } from './client'
import { convertAgent, useAgentMutations, useAgents, useApplyFarmFiles, useCheckFarmFiles, useDownloadFarmFiles, useDownloadPatch, useTextMutations, useTexts } from './hooks'

function setup(opts: MockOptions = {}) {
  const installed = installMock({ seed: 'demo', ...opts })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return { ...installed, client, wrapper }
}

describe('stepIssues', () => {
  it('gives every field of a refused pipeline to its step', () => {
    const e = new ApiError(400, { error: 'invalid', message: 'a', fields: { pipeline: 'a', 'steps.code.secrets': 'a', 'steps.look-2.on_fail': 'b', 'steps.x': 'c' } })
    expect(stepIssues(e)).toEqual([
      { step: 'code', field: 'secrets', message: 'a' },
      { step: 'look-2', field: 'on_fail', message: 'b' },
      { step: 'x', field: '', message: 'c' },
    ])
  })
  it('keeps a message about the whole pipeline, and gives nothing for another error', () => {
    expect(stepIssues(new ApiError(400, { fields: { pipeline: 'No steps.', 'steps.a.run': 'b' } }))[0]).toEqual({ step: '', field: '', message: 'No steps.' })
    expect(stepIssues(new ApiError(400, { fields: { description: 'Required' } }))).toEqual([])
    expect(stepIssues(new ApiError(500, { fields: { pipeline: 'x' } }))).toEqual([])
    expect(stepIssues(null)).toEqual([])
  })
})

describe('agents', () => {
  it('switches an agent off in a project and converts between form and file', async () => {
    const { wrapper } = setup()
    const { result } = renderHook(() => ({ list: useAgents(2), farm: useAgents(), m: useAgentMutations(2) }), { wrapper })
    await waitFor(() => expect(result.current.list.data).toBeDefined())
    await result.current.m.setEnabled.mutateAsync({ name: 'coder', enabled: false })
    await waitFor(() => expect(result.current.list.data!.find((a) => a.name === 'coder')!.enabled).toBe(false))
    await waitFor(() => expect(result.current.farm.data!.find((a) => a.name === 'coder')!.changed_in).toEqual(['payments', 'game']))
    const file = await convertAgent({ name: 'my-helper', project_id: 0, input: agentInput({ title: 'Mine', description: 'Helps.', instructions: 'Help.' }) })
    expect(file.ok).toBe(true)
    const form = await convertAgent({ name: 'my-helper', project_id: 0, md: file.md })
    expect(form.input).toEqual(file.input)
  })
})

describe('shared texts', () => {
  it('saves, refuses a text without a needed word, and resets', async () => {
    const { wrapper } = setup({ seed: 'full' })
    const { result } = renderHook(() => ({ list: useTexts(), m: useTextMutations() }), { wrapper })
    await waitFor(() => expect(result.current.list.data).toHaveLength(27))
    await result.current.m.put.mutateAsync({ key: 'start', body: 'Read AGENTS.md.' })
    await waitFor(() => expect(result.current.list.data![0]).toMatchObject({ key: 'start', changed: true, body: 'Read AGENTS.md.' }))
    const e = await result.current.m.put.mutateAsync({ key: 'finish', body: 'Done.' }).catch((x: ApiError) => x)
    expect((e as ApiError).fields.body).toContain('/farm/out/report.md')
    await result.current.m.reset.mutateAsync('start')
    await waitFor(() => expect(result.current.list.data![0]!.changed).toBe(false))
  })
})

describe('files', () => {
  /** jsdom has no object URLs and follows no download: record what the page hands to the browser */
  function recordDownloads() {
    const seen: { name: string; blob: Blob }[] = []
    let last: Blob
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: (b: Blob) => ((last = b), 'blob:x'), revokeObjectURL: () => {} }))
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      seen.push({ name: this.download, blob: last })
    })
    return seen
  }
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('downloads the farm and a patch under the names of the server; a task without changes is an error', async () => {
    const seen = recordDownloads()
    const { wrapper } = setup()
    const { result } = renderHook(() => ({ farm: useDownloadFarmFiles(), patch: useDownloadPatch(161), none: useDownloadPatch(160) }), { wrapper })
    expect(await result.current.farm.mutateAsync()).toMatch(/^farm-files-\d{4}-\d\d-\d\d\.zip$/)
    expect(await result.current.patch.mutateAsync()).toBe('task-161.patch')
    expect(seen.map((s) => s.name.replace(/\d{4}-\d\d-\d\d/, 'DAY'))).toEqual(['farm-files-DAY.zip', 'task-161.patch'])
    expect(await seen[1]!.blob.text()).toContain('+++ b/internal/refunds/handler.go')
    expect(await result.current.none.mutateAsync().catch((e: ApiError) => e)).toMatchObject({ status: 404 })
    expect(seen).toHaveLength(2)
  })

  it('compares with a ZIP and with a repository, and applies what was chosen', async () => {
    const { wrapper, server } = setup()
    const { result } = renderHook(() => ({ check: useCheckFarmFiles(), apply: useApplyFarmFiles(), agents: useAgents() }), { wrapper })
    const plan = await result.current.check.mutateAsync({ zip: new File(['PK'], 'farm.zip', { type: 'application/zip' }) })
    expect(plan.items.some((i) => i.id === 'agent:db-reviewer')).toBe(true)
    const repo = await result.current.check.mutateAsync({ repository: { git_account_id: 501, url: 'https://github.com/acme/farm', branch: 'main', folder: '' } })
    expect(repo.source.name).toBe('acme/farm')
    expect(await result.current.apply.mutateAsync({ files: plan.files, select: ['agent:db-reviewer'], state: plan.state })).toEqual({ applied: 1 })
    await waitFor(() => expect(result.current.agents.data!.some((a) => a.name === 'db-reviewer')).toBe(true))
    expect(await result.current.apply.mutateAsync({ files: plan.files, select: [], state: plan.state }).catch((e: ApiError) => e)).toMatchObject({ status: 409, code: 'farm_changed' })
    expect(server.calls.filter((c) => c.path === '/api/farm-files/check')[0]!.body).toMatchObject({ name: 'farm.zip', size: 2 })
  })

  it('the fail hook of the mock answers for every new route', async () => {
    const { wrapper } = setup({ fail: (m, p) => (m === 'POST' && p === '/api/farm-files/check' ? { status: 413, body: { error: 'too_large', message: 'The ZIP is too large (at most 2 MB).' } } : null) })
    const { result } = renderHook(() => useCheckFarmFiles(), { wrapper })
    expect(await result.current.mutateAsync({ zip: new File(['PK'], 'farm.zip') }).catch((e: ApiError) => e)).toMatchObject({ status: 413, message: 'The ZIP is too large (at most 2 MB).' })
  })
})
