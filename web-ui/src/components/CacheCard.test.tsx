import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, vi } from 'vitest'
import type { CacheWorker, ProjectCache } from '../api/types'
import { renderApp, renderWith } from '../test-utils'
import { CacheCard } from './CacheCard'

const MB = 1024 * 1024
const row = (over: Partial<CacheWorker>): CacheWorker => ({
  worker_id: 1, name: 'mac-mini', online: true, update_required: false, bytes: 495 * MB, mirror_bytes: 412 * MB, step_bytes: 83 * MB, pending: false, reported_at: '2027-01-15T08:00:00Z', ...over,
})

/** A server that answers the cache routes; `calls` has what was posted. */
function serve(initial: ProjectCache, after?: ProjectCache) {
  const calls: { path: string; body: unknown }[] = []
  let current = initial
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input)
      if (init?.method === 'POST') {
        calls.push({ path, body: JSON.parse(String(init.body)) })
        if (after) current = after
      }
      return new Response(JSON.stringify(current), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }),
  )
  return calls
}

afterEach(() => vi.unstubAllGlobals())

describe('Project settings: the Cache card', () => {
  it('shows a row for each worker with the split in small text, and clears one worker', async () => {
    const calls = serve(
      { workers: [row({}), row({ worker_id: 2, name: 'pve-vm', bytes: 120 * MB, mirror_bytes: 120 * MB, step_bytes: 0 })] },
      { workers: [row({ pending: true }), row({ worker_id: 2, name: 'pve-vm', bytes: 120 * MB, mirror_bytes: 120 * MB, step_bytes: 0 })] },
    )
    const user = userEvent.setup()
    renderWith(<CacheCard projectId={5} />)
    expect(await screen.findByText('mac-mini')).toBeInTheDocument()
    expect(screen.getByText('495 MB (repository copy 412 MB, kept step folders 83 MB)')).toBeInTheDocument()
    expect(screen.getByText('120 MB, repository copy')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Clear all' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Clear the cache on mac-mini' }))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Clearing…'))
    expect(calls).toEqual([{ path: '/api/projects/5/cache/clear', body: { worker_id: 1 } }])
    // there is no confirm dialog, and the row that is being cleared has no button
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Clear the cache on mac-mini' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Clear all' })).not.toBeInTheDocument() // one row is left to clear
  })

  it('Clear all asks for every worker', async () => {
    const calls = serve({ workers: [row({}), row({ worker_id: 2, name: 'pve-vm' })] })
    const user = userEvent.setup()
    renderWith(<CacheCard projectId={5} />)
    await user.click(await screen.findByRole('button', { name: 'Clear all' }))
    await waitFor(() => expect(calls).toEqual([{ path: '/api/projects/5/cache/clear', body: { worker_id: null } }]))
  })

  it('one row has no Clear all; an offline worker waits; an old worker is told to update', async () => {
    serve({ workers: [row({ online: false, pending: true }), row({ worker_id: 3, name: 'old-box', update_required: true, bytes: 0, mirror_bytes: 0, step_bytes: 0, reported_at: null })] })
    renderWith(<CacheCard projectId={5} />)
    expect(await screen.findByText('Will clear when the worker is online')).toBeInTheDocument()
    expect(screen.getByText('Update this worker to see its cache')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Clear all' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Clear/ })).not.toBeInTheDocument()
  })

  it('says so when nothing is kept, and has a help tip', async () => {
    serve({ workers: [] })
    renderWith(<CacheCard projectId={5} />)
    expect(await screen.findByText('Nothing is kept for this project.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Help: Cache' })).toBeInTheDocument()
  })
})

describe('the mock dashboard', () => {
  it('shows the Cache card on the settings of a project with realistic rows, and clearing one finishes', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/settings')
    expect(await screen.findByRole('heading', { name: 'Cache' })).toBeInTheDocument()
    const clear = (await screen.findAllByRole('button', { name: /^Clear the cache on/ }))[0]!
    expect(screen.getAllByText(/repository copy/).length).toBeGreaterThan(0)
    await user.click(clear)
    await waitFor(() => expect(screen.getAllByRole('status').length).toBeGreaterThan(0))
  })
})
