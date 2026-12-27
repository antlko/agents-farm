// Local models of a worker: the card on the worker page, the Local column of the Control room, the request to the farm and its follow-up.
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { renderApp } from '../test-utils'
import { llmNode } from '../mock/llm'
import type { ProfileInfo, Worker } from '../api/types'

vi.setConfig({ testTimeout: 30_000 })

const local = (name: string, model: string, over: Partial<ProfileInfo> = {}): ProfileInfo => ({
  name, harness: 'opencode', model, local: true, machine: 'gaming-pc', version: '1.2.0', auth: 'none', status: 'ready', available_at: null, limits: null, ...over,
})
const giveLocals = (...ps: ProfileInfo[]) => (ws: Worker[]) => {
  ws[0]!.profiles = [...ws[0]!.profiles, ...ps]
}

describe('Worker page: Local models', () => {
  it('keeps the cloud sign-ins in their card and puts local models in one of their own', async () => {
    renderApp('/workers/1', { workers: giveLocals(local('local-a', 'qwen3-30b')) })
    const card = (await screen.findByRole('heading', { name: 'Local models' })).closest('.card') as HTMLElement
    expect(within(card).getByText('qwen3-30b')).toBeInTheDocument()
    expect(within(card).getByText('on gaming-pc')).toBeInTheDocument()
    expect(within(card).getByText('Online')).toBeInTheDocument()
    const signIn = screen.getByRole('heading', { name: 'Agent sign-in' }).closest('.card') as HTMLElement
    expect(within(signIn).queryByText('local-a')).not.toBeInTheDocument()
    // the manual way stays, folded and small
    expect(within(card).getByText('Local model').closest('details')).not.toHaveAttribute('open')
  })

  it('searches and scrolls a long list', async () => {
    const user = userEvent.setup()
    renderApp('/workers/1', { workers: giveLocals(...Array.from({ length: 12 }, (_, i) => local(`local-m${i}`, `model-${String(i).padStart(2, '0')}`))) })
    const card = (await screen.findByRole('heading', { name: 'Local models' })).closest('.card') as HTMLElement
    expect(card.querySelector('.model-scroll')).not.toBeNull()
    await user.type(within(card).getByLabelText('Search the local models'), 'model-04')
    expect(within(card).getAllByRole('listitem').filter((li) => li.closest('.local-rows'))).toHaveLength(1)
  })

  it('adds a model from a machine and follows the request to the end', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/workers/1', { llmNodes: [llmNode(7, 'gpu-box')] })
    const card = (await screen.findByRole('heading', { name: 'Local models' })).closest('.card') as HTMLElement
    expect(within(card).getByText(/No local model on this worker/)).toBeInTheDocument()
    await user.click(within(card).getByRole('button', { name: 'Add model' }))
    const dialog = await screen.findByRole('dialog')
    await user.selectOptions(within(dialog).getByLabelText('Model machine'), 'gpu-box')
    expect(within(dialog).getByLabelText('Model')).toHaveDisplayValue('qwen3-coder-30b (loaded)')
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }))
    await vi.waitFor(() => expect(server.calls.find((c) => c.method === 'POST' && c.path === '/api/workers/1/local-models')?.body).toEqual({ machine_id: 7, model: 'qwen3-coder-30b' }))
    expect(await within(dialog).findByText('qwen3-coder-30b is on pve-vm', undefined, { timeout: 15_000 })).toBeInTheDocument()
    await user.click(within(dialog).getAllByRole('button', { name: 'Close' })[0]!)
    // it is in the list now, with its machine, and can be removed again
    expect(await within(card).findByText('on gpu-box')).toBeInTheDocument()
    await user.click(within(card).getByRole('button', { name: 'Remove qwen3-coder-30b' }))
    await vi.waitFor(() => expect(server.calls.some((c) => c.method === 'DELETE' && c.path === '/api/workers/1/local-models/local-qwen3-coder-30b-a3b')).toBe(true))
    await vi.waitFor(() => expect(within(card).queryByText('qwen3-coder-30b')).not.toBeInTheDocument(), { timeout: 15_000 })
  })

  it('says how to connect a model machine when there is none, and what to update on an old worker', async () => {
    renderApp('/workers/1', { workers: (ws) => {
        ws[0]!.can_install = false
        ws[0]!.update_command = 'curl -fsSL https://farm.example.ts.net/install.sh | sh'
      }, })
    const card = (await screen.findByRole('heading', { name: 'Local models' })).closest('.card') as HTMLElement
    expect(within(card).queryByRole('button', { name: 'Add model' })).not.toBeInTheDocument()
    expect(within(card).getByText(/Update farm-node on this worker to add models from here/)).toBeInTheDocument()
  })

  it('offers a machine to connect first when there is none', async () => {
    renderApp('/workers/1')
    const card = (await screen.findByRole('heading', { name: 'Local models' })).closest('.card') as HTMLElement
    expect(await within(card).findByRole('button', { name: 'Connect a model machine' })).toBeInTheDocument()
  })

  it('shows a failed request with the worker\'s words', async () => {
    renderApp('/workers/1', {
      workers: (ws) => {
        ws[0]!.instructions = [{ id: 9, kind: 'add_local', profile: 'local-x', machine: 'gpu-box', model: 'x', state: 'failed', message: 'Docker is not running on this worker.', created_at: new Date().toISOString(), finished_at: new Date().toISOString() }]
      },
    })
    const card = (await screen.findByRole('heading', { name: 'Local models' })).closest('.card') as HTMLElement
    expect(within(card).getByText('Could not add')).toBeInTheDocument()
    expect(within(card).getByText('Docker is not running on this worker.')).toBeInTheDocument()
  })
})

describe('Control room: the Local column', () => {
  it('shows one short status, no model names, and opens the list with Add model', async () => {
    const user = userEvent.setup()
    renderApp('/', { workers: giveLocals(local('local-a', 'a'), local('local-b', 'b', { status: 'unreachable' }), local('local-c', 'c')) })
    const open = await screen.findByRole('button', { name: /Local models of pve-vm: 2 of 3 online/ })
    expect(screen.queryByText('qwen3-30b')).not.toBeInTheDocument()
    await user.click(open)
    const dialog = await screen.findByRole('dialog', { name: 'Local models on pve-vm' })
    expect(within(dialog).getAllByRole('listitem')).toHaveLength(3)
    expect(within(dialog).getByRole('button', { name: 'Add model' })).toBeInTheDocument()
  })

  it('says Online when every local model answers', async () => {
    renderApp('/', { workers: giveLocals(local('local-a', 'a'), local('local-c', 'c')) })
    expect(await screen.findByRole('button', { name: 'Local models of pve-vm: Online' })).toBeInTheDocument()
  })

  it('says Offline when none answers, and still shows a key that is needed', async () => {
    renderApp('/', { workers: giveLocals(local('local-a', 'a', { status: 'unreachable' }), local('local-c', 'c', { status: 'model_missing' })) })
    expect(await screen.findByRole('button', { name: 'Local models of pve-vm: Offline' })).toBeInTheDocument()
  })
})

describe('Try again now on a task that waits for a usage limit', () => {
  const limited = (ws: Worker[]) => {
    ws[0]!.profiles = ws[0]!.profiles.map((p) => (p.name === 'claude' ? { ...p, status: 'limit_reached' as const } : p))
  }
  it('is offered only while the text names a limit, and tells the workers', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/132', {
      workers: limited,
      tasks: (ts) => {
        const t = ts.find((x) => x.id === 132)!
        t.queue_reason = 'Claude on pve-vm reached its weekly limit. The worker checks again at Mon 4 Jan, 14:05 UTC. You can turn on usage credits in your provider account (https://claude.ai/settings/usage).'
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Try again now' }))
    expect(await screen.findByText(/Told .*pve-vm.* to try again/)).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks/132/try-again')).toBe(true)
  })
  it('is not there for another reason to wait', async () => {
    renderApp('/tasks/132')
    expect(await screen.findByText('Waiting in the queue')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Try again now' })).not.toBeInTheDocument()
  })
})
