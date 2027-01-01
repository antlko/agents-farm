import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, vi } from 'vitest'
import type { StorageItem, WorkerStorage } from '../api/types'
import { renderApp, renderWith } from '../test-utils'
import { DiskCard } from './DiskCard'

const MB = 1024 * 1024
const item = (kind: StorageItem['kind'], mb: number, count: number, pending = false): StorageItem => ({ kind, bytes: mb * MB, count, pending })
const state = (over: Partial<WorkerStorage>): WorkerStorage => ({
  items: [], bytes: 0, online: true, update_required: false, docker_measured: true, reported_at: new Date(Date.now() - 5 * 60_000).toISOString(), ...over,
})

/** A server for the two routes; `calls` has what was posted. */
function serve(initial: WorkerStorage, after?: WorkerStorage, fail?: { status: number; body: unknown }) {
  const calls: { path: string; body: unknown }[] = []
  let current = initial
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') {
        calls.push({ path: String(input), body: JSON.parse(String(init.body)) })
        if (fail) return new Response(JSON.stringify(fail.body), { status: fail.status, headers: { 'Content-Type': 'application/json' } })
        if (after) current = after
      }
      return new Response(JSON.stringify(current), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }),
  )
  return calls
}

afterEach(() => vi.unstubAllGlobals())

describe('Worker page: the Disk card', () => {
  it('lists the kinds that have something, hides the empty ones, and clears one at once', async () => {
    const calls = serve(
      state({ items: [item('mirrors', 412, 3), item('steps', 0, 0), item('images', 2100, 2)] }),
      state({ items: [item('mirrors', 412, 3, true), item('images', 2100, 2)] }),
    )
    const user = userEvent.setup()
    renderWith(<DiskCard workerId={7} />)
    expect(await screen.findByText('Repository copies')).toBeInTheDocument()
    expect(screen.getByText('412 MB, 3 items')).toBeInTheDocument()
    expect(screen.getByText('2.1 GB, 2 items')).toBeInTheDocument()
    expect(screen.queryByText('Step folders')).not.toBeInTheDocument()
    expect(screen.getByText('Measured 5 min ago')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Clear repository copies' }))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Clearing…'))
    expect(calls).toEqual([{ path: '/api/workers/7/storage/clear', body: { kinds: ['mirrors'] } }])
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument() // no confirmation for this one
    expect(screen.queryByRole('button', { name: 'Clear all' })).not.toBeInTheDocument() // one row is left
  })

  it('asks before the build cache is cleared, and says it belongs to the whole machine', async () => {
    const calls = serve(state({ items: [item('images', 100, 1), item('build_cache', 20880, 152)] }))
    const user = userEvent.setup()
    renderWith(<DiskCard workerId={7} />)
    await user.click(await screen.findByRole('button', { name: 'Clear docker build cache' }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent('belongs to the whole machine')
    expect(dialog).toHaveTextContent('slower')
    expect(calls).toEqual([])
    await user.click(within(dialog).getByRole('button', { name: 'Keep it' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(calls).toEqual([])
    await user.click(screen.getByRole('button', { name: 'Clear docker build cache' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Clear' }))
    await waitFor(() => expect(calls).toEqual([{ path: '/api/workers/7/storage/clear', body: { kinds: ['build_cache'] } }]))
  })

  it('Clear all asks for every row, and confirms when the build cache is among them', async () => {
    const calls = serve(state({ items: [item('mirrors', 5, 1), item('images', 100, 1), item('build_cache', 900, 4)] }))
    const user = userEvent.setup()
    renderWith(<DiskCard workerId={7} />)
    await user.click(await screen.findByRole('button', { name: 'Clear all' }))
    expect(await screen.findByRole('dialog')).toHaveTextContent('whole machine')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Clear' }))
    await waitFor(() => expect(calls).toEqual([{ path: '/api/workers/7/storage/clear', body: { kinds: ['mirrors', 'images', 'build_cache'] } }]))
  })

  it('Clear all without the build cache does not ask', async () => {
    const calls = serve(state({ items: [item('mirrors', 5, 1), item('logs', 1, 9)] }))
    const user = userEvent.setup()
    renderWith(<DiskCard workerId={7} />)
    await user.click(await screen.findByRole('button', { name: 'Clear all' }))
    await waitFor(() => expect(calls).toEqual([{ path: '/api/workers/7/storage/clear', body: { kinds: ['mirrors', 'logs'] } }]))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('an offline worker waits; a row that is clearing is left out of Clear all', async () => {
    serve(state({ online: false, items: [item('mirrors', 5, 1, true), item('logs', 1, 9), item('steps', 3, 1)] }))
    renderWith(<DiskCard workerId={7} />)
    expect(await screen.findByText('Will clear when the worker is online')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Clear all' })).toBeInTheDocument() // the two others
    expect(screen.queryByRole('button', { name: 'Clear repository copies' })).not.toBeInTheDocument()
  })

  it('shows the error next to the control', async () => {
    serve(state({ items: [item('mirrors', 5, 1)] }), undefined, { status: 409, body: { error: 'worker_update_required', message: 'Update farm-node on this worker first.' } })
    const user = userEvent.setup()
    renderWith(<DiskCard workerId={7} />)
    await user.click(await screen.findByRole('button', { name: 'Clear repository copies' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Update farm-node on this worker first.')
  })

  it('says so when nothing is there, when Docker was not measured, when the worker is old and when there is no report', async () => {
    serve(state({ items: [item('mirrors', 0, 0), item('images', 0, 0)] }))
    const { unmount } = renderWith(<DiskCard workerId={7} />)
    expect(await screen.findByText('Nothing to clean.')).toBeInTheDocument()
    expect(screen.queryByText('Docker was not measured.')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Help: Disk' })).toBeInTheDocument()
    unmount()
    vi.unstubAllGlobals()

    serve(state({ docker_measured: false, items: [item('mirrors', 5, 1)] }))
    const second = renderWith(<DiskCard workerId={7} />)
    expect(await screen.findByText('Docker was not measured.')).toBeInTheDocument()
    expect(screen.queryByText('Nothing to clean.')).not.toBeInTheDocument()
    second.unmount()
    vi.unstubAllGlobals()

    serve(state({ update_required: true, reported_at: null }))
    const third = renderWith(<DiskCard workerId={7} />)
    expect(await screen.findByText('Update this worker to see its disk')).toBeInTheDocument()
    third.unmount()
    vi.unstubAllGlobals()

    serve(state({ reported_at: null }))
    renderWith(<DiskCard workerId={7} />)
    expect(await screen.findByText('The worker has not reported its disk yet.')).toBeInTheDocument()
  })
})

describe('the mock dashboard', () => {
  it('shows the Disk card on a worker page and a clear finishes', async () => {
    const user = userEvent.setup()
    renderApp('/workers/1')
    expect(await screen.findByRole('heading', { name: 'Disk' })).toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Clear step logs' }))
    await waitFor(() => expect(screen.getAllByRole('status').some((e) => e.textContent === 'Clearing…')).toBe(true))
  })
})
