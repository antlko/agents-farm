import { cleanup, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'
import { llmNode, ollamaNode, openaiNode } from '../mock/llm'
import { commandActive, gb, llmStatus, loadedGroups, loadedName, memPercent, stepsOnLocalWorkers } from '../lib/llm'
import type { Worker } from '../api/types'
import { localCell, profileCell } from '../lib/status'

describe('lib/llm', () => {
  it('never turns a missing number into a zero', () => {
    expect(memPercent(null, 12)).toBeNull()
    expect(memPercent(3, null)).toBeNull()
    expect(memPercent(3, 0)).toBeNull()
    expect(memPercent(6, 12)).toBe(50)
    expect(memPercent(99, 12)).toBe(100)
    expect(gb(9.43)).toBe('9.4 GB')
    expect(gb(32)).toBe('32 GB')
  })
  it('tells the status and an active command', () => {
    expect(llmStatus({ status: 'offline', host: 'ok', host_kind: 'strata' }).label).toBe('Offline')
    expect(llmStatus({ status: 'online', host: 'not_running', host_kind: 'strata' }).tone).toBe('warning')
    expect(llmStatus({ status: 'online', host: 'not_running', host_kind: 'ollama' }).label).toBe('Model server is not running')
    expect(llmStatus({ status: 'online', host: 'needs_key', host_kind: 'openai' }).label).toBe('The model server needs a key')
    expect(llmStatus({ status: 'online', host: 'ok', host_kind: 'strata' }).label).toBe('Online')
    expect(commandActive(null)).toBe(false)
  })
  it('counts the running steps of workers with a local model only', () => {
    const w = (local: boolean, n: number) => ({ profiles: [{ local }], running: new Array(n).fill({}) }) as unknown as Worker
    expect(stepsOnLocalWorkers([w(true, 2), w(false, 5), w(true, 1)])).toBe(3)
  })
})

describe('lib/llm instances', () => {
  const inst = (model: string, status: string, cmd = '') => ({ model, api_model_id: model, label: model, status, context: null, local_command: cmd })
  it('collapses two instances of one model into one row and keeps the worker command of a ready one', () => {
    const g = loadedGroups([inst('a', 'error'), inst('a', 'ready', 'farm-node setup x'), inst('b', 'loading')])
    expect(g.map((x) => [x.model, x.count, x.ready, x.local_command])).toEqual([['a', 2, true, 'farm-node setup x'], ['b', 1, false, '']])
    expect(loadedName({ loaded: [inst('a', 'ready'), inst('b', 'loading')] })).toBe('a, b (loading)')
  })
})

describe('profile status model_missing', () => {
  it('a local model that is not loaded is Offline, not a problem; for Claude and Codex it stays Model not loaded', () => {
    expect(localCell({ status: 'model_missing' })).toEqual({ text: 'Offline', tone: 'neutral' })
    expect(localCell({ status: 'unreachable' })).toEqual({ text: 'Offline', tone: 'neutral' })
    expect(localCell({ status: 'ready' })).toEqual({ text: 'Online', tone: 'success' })
    expect(localCell({ status: 'sign_in_required' })).toEqual({ text: 'Key needed', tone: 'warning' })
    const w = { profiles: [{ harness: 'claude', local: false, status: 'model_missing' }] } as unknown as Worker
    expect(profileCell(w, 'claude').text).toBe('Model not loaded')
  })
})

describe('Control room card', () => {
  it('is absent when there is no model machine', async () => {
    renderApp('/')
    await screen.findByText('Card spending limits')
    expect(screen.queryByText('Model machines')).not.toBeInTheDocument()
  })
  it('shows the machine with its memory when there is one', async () => {
    renderApp('/', { llmNodes: [llmNode(7, 'gaming-pc')] })
    expect(await screen.findByRole('link', { name: 'gaming-pc' })).toHaveAttribute('href', '/llm-nodes/7')
    expect(screen.getByText('Model machines')).toBeInTheDocument()
    expect(screen.getByText('9.4 GB of 12 GB')).toBeInTheDocument()
  })
})

describe('Connect dialog, only a model', () => {
  it('shows the Windows command and the machine when it connects', async () => {
    const user = userEvent.setup()
    renderApp('/', { publicUrl: 'https://farm.example.ts.net' })
    await screen.findByText('Card spending limits')
    await user.click(screen.getAllByRole('button', { name: 'Connect worker' })[0]!)
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('tab', { name: 'Only a model' }))
    // Linux is the first tab and the default: a shell command, not PowerShell
    expect(within(dialog).getByRole('tab', { name: 'Linux' })).toHaveAttribute('aria-selected', 'true')
    expect(await within(dialog).findByText(/install-llm\.sh/)).toBeInTheDocument()
    expect(within(dialog).queryByText(/install-llm\.ps1/)).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('tab', { name: 'Windows' }))
    expect(await within(dialog).findByText(/install-llm\.ps1/)).toBeInTheDocument()
    expect(within(dialog).queryByText(/This server address only works/)).not.toBeInTheDocument()
    expect(await within(dialog).findByText('new-pc is connected', {}, { timeout: 12000 })).toBeInTheDocument()
    expect(within(dialog).getByRole('link', { name: 'new-pc page' })).toHaveAttribute('href', expect.stringMatching(/^\/llm-nodes\/\d+$/))
  }, 20000)
  it('adds the port to the copied command and rejects a bad one next to the field', async () => {
    const user = userEvent.setup()
    renderApp('/', { publicUrl: 'https://farm.example.ts.net' })
    await screen.findByText('Card spending limits')
    await user.click(screen.getAllByRole('button', { name: 'Connect worker' })[0]!)
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('tab', { name: 'Only a model' }))
    expect(await within(dialog).findByText(/install-llm\.sh/)).toBeInTheDocument()
    expect(within(dialog).getByText(/Ollama/)).toBeInTheDocument()
    expect(within(dialog).queryByText(/--model-port/)).not.toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Port of the model server'), '12345')
    expect(within(dialog).getByText(/install-llm\.sh.* --model-port 12345$/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('tab', { name: 'Windows' }))
    expect(within(dialog).getByText(/install-llm\.ps1.* -ModelPort 12345$/)).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText('Port of the model server'))
    await user.type(within(dialog).getByLabelText('Port of the model server'), '99999')
    expect(within(dialog).getByRole('alert')).toHaveTextContent('A port is a number from 1 to 65535.')
    expect(within(dialog).queryByText(/-ModelPort/)).not.toBeInTheDocument()
  })
  it('warns when the server address is localhost', async () => {
    const user = userEvent.setup()
    renderApp('/', { publicUrl: 'http://localhost:8080' })
    await screen.findByText('Card spending limits')
    await user.click(screen.getAllByRole('button', { name: 'Connect worker' })[0]!)
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('tab', { name: 'Only a model' }))
    expect(await within(dialog).findByText(/This server address only works/)).toBeInTheDocument()
  })
})

describe('Model machine page', () => {
  it('shows memory bars, loaded and installed models, and hides rows without numbers', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { ram_used_gb: null, ram_total_gb: null })] })
    expect(await screen.findByRole('heading', { name: 'gaming-pc' })).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: 'Video memory' })).toHaveAttribute('aria-valuenow', '78')
    expect(screen.queryByRole('progressbar', { name: 'Memory' })).not.toBeInTheDocument()
    expect(screen.getAllByText('Qwen3 Coder 30B').length).toBeGreaterThan(0)
    expect(screen.queryByText('llama-3.3-70b')).not.toBeInTheDocument() // installed, but not ready: no step could use it
    expect(screen.queryByRole('button', { name: 'Load qwen3-coder-30b' })).not.toBeInTheDocument() // it is the loaded one
    expect(screen.getByRole('button', { name: 'Load gpt-oss-20b' })).toBeInTheDocument()
  })

  it('shows the share and the warning about the open port, and no command for a worker', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    await screen.findByRole('heading', { name: 'gaming-pc' })
    expect(screen.getByText(/Anyone on the network can reach a shared port unless the server asks for a key/)).toBeInTheDocument()
    expect(screen.queryByText(/Set a key/)).not.toBeInTheDocument()
    expect(screen.queryByText(/farm-node setup/)).not.toBeInTheDocument()
  })

  it('says nothing can be read while the server is not running, and does not claim that no model is loaded', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { host: 'not_running', loaded: [], installed: [], vram_used_gb: null, vram_total_gb: null, ram_used_gb: null, ram_total_gb: null, local_command: '' })] })
    await screen.findByRole('heading', { name: 'gaming-pc' })
    expect(screen.getByText(/Nothing can be read from it until it runs/)).toBeInTheDocument()
    expect(screen.queryByText(/the last it reported/)).not.toBeInTheDocument()
    expect(screen.queryByText('No model is loaded.')).not.toBeInTheDocument()
    expect(screen.queryByText('The machine did not report its memory.')).not.toBeInTheDocument()
  })

  it('shows the status of an instance, two instances are one row', async () => {
    const mk = (status: string, cmd: string) => ({ model: 'qwen3-coder-30b', api_model_id: 'qwen3-coder-30b-a3b', label: 'Qwen3 Coder 30B', status, context: 32768, local_command: cmd })
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { loaded: [mk('error', ''), mk('loading', '')], local_command: '' })] })
    await screen.findByRole('heading', { name: 'gaming-pc' })
    expect(screen.getAllByText('loading').length).toBeGreaterThan(0)
    expect(screen.getByText(/2 instances/)).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Unload qwen3-coder-30b' })).toHaveLength(1)
    expect(screen.queryByText(/farm-node setup/)).not.toBeInTheDocument()
  })

  it('explains an off share and has no command', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { share: { url: '', state: 'off' }, local_command: '', loaded: [{ model: 'qwen3-coder-30b', api_model_id: 'qwen3-coder-30b-a3b', label: 'Qwen3 Coder 30B', status: 'ready', context: 32768, local_command: '' }] })] })
    await screen.findByRole('heading', { name: 'gaming-pc' })
    expect(screen.getByText(/Other machines cannot use this model yet/)).toBeInTheDocument()
    expect(screen.queryByText(/farm-node setup/)).not.toBeInTheDocument()
  })

  it('asks before loading, then shows the progress until the model is loaded', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    await user.click(await screen.findByRole('button', { name: 'Load gpt-oss-20b' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/unloads the loaded model \(Qwen3 Coder 30B\) and loads this one instead/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Load model' }))
    expect(await screen.findByText(/(Waiting for the machine to load|Loading) gpt-oss-20b/)).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/llm-nodes/7/load')).toBe(true)
    expect(screen.queryByRole('button', { name: /^Load / })).not.toBeInTheDocument()
    expect(await screen.findByText('gpt-oss-20b is loaded', {}, { timeout: 12000 })).toBeInTheDocument()
  }, 20000)

  it('loads alongside and keeps the loaded model', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    await user.click(await screen.findByRole('button', { name: 'Load gpt-oss-20b alongside' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/next to the loaded model \(Qwen3 Coder 30B\)/)).toBeInTheDocument()
    expect(within(dialog).getByText(/Nothing checks that they fit in video memory/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Load alongside' }))
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/llm-nodes/7/load' && (c.body as { keep?: boolean }).keep === true)).toBe(true)
    expect(await screen.findByText('gpt-oss-20b is loaded', {}, { timeout: 12000 })).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /^Unload / })).toHaveLength(2)
    // with two loaded, no command follows "whatever is loaded"
    expect(screen.queryByText(/--local-model auto/)).not.toBeInTheDocument()
  }, 20000)

  it('offers no "alongside" when nothing is loaded', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { loaded: [], local_command: '' })] })
    expect(await screen.findByRole('button', { name: 'Load gpt-oss-20b' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /alongside/ })).not.toBeInTheDocument()
  })

  it('unloads one model after asking', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    await user.click(await screen.findByRole('button', { name: 'Unload qwen3-coder-30b' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/refuses while the model is answering a request/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Unload model' }))
    expect(await screen.findByText(/(Waiting for the machine to unload|Unloading) qwen3-coder-30b/)).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/llm-nodes/7/unload')).toBe(true)
    expect(await screen.findByText('qwen3-coder-30b is unloaded', {}, { timeout: 12000 })).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: 'Load qwen3-coder-30b' })).toBeInTheDocument()
  }, 20000)

  it('says how many running steps may be hit', async () => {
    const user = userEvent.setup()
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    // the seed's workers have no local model: the sentence about steps is left out
    await user.click(await screen.findByRole('button', { name: 'Load gpt-oss-20b' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).queryByText(/running step/)).not.toBeInTheDocument()
  })

  it('shows the machine refusal as it is', async () => {
    renderApp('/llm-nodes/7', {
      llmNodes: [llmNode(7, 'gaming-pc', { command: { id: 3, kind: 'load', model: 'gpt-oss-20b', state: 'failed', keep: false, message: 'The model is answering a request.', created_at: new Date().toISOString(), finished_at: new Date().toISOString() } })],
    })
    expect(await screen.findByText('Could not load gpt-oss-20b')).toBeInTheDocument()
    expect(screen.getByText('The model is answering a request.')).toBeInTheDocument()
  })

  it('lets the result of a command be dismissed, also after a reload, and drops an old one', async () => {
    const at = (msAgo: number) => new Date(Date.now() - msAgo).toISOString()
    const failed = (msAgo: number) => llmNode(7, 'gaming-pc', { command: { id: 8, kind: 'unload', model: 'qwen3', state: 'failed', keep: false, message: 'The model server is not running on this machine (Ollama, Strata or another).', created_at: at(msAgo), finished_at: at(msAgo) } })
    const user = userEvent.setup()
    renderApp('/llm-nodes/7', { llmNodes: [failed(0)] })
    await user.click(await screen.findByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText('Could not unload qwen3')).not.toBeInTheDocument()
    cleanup()
    renderApp('/llm-nodes/7', { llmNodes: [failed(0)] })
    await screen.findByRole('heading', { name: 'gaming-pc' })
    expect(screen.queryByText('Could not unload qwen3')).not.toBeInTheDocument()
    cleanup()
    localStorage.clear()
    renderApp('/llm-nodes/7', { llmNodes: [failed(11 * 60_000)] })
    await screen.findByRole('heading', { name: 'gaming-pc' })
    expect(screen.queryByText('Could not unload qwen3')).not.toBeInTheDocument()
  }, 20000)

  it('offers no load or unload while a task holds the machine', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { held_by: { task_id: 162, title: 'Split the ledger', since: new Date().toISOString() } })] })
    expect(await screen.findByRole('button', { name: 'Release' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^(Load|Unload) / })).not.toBeInTheDocument()
  })

  it('offers no load when the machine is offline, and says so', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { status: 'offline', status_text: 'Offline', last_seen_at: new Date(Date.now() - 3600_000).toISOString() })] })
    expect(await screen.findByText('This machine is not reporting')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Load / })).not.toBeInTheDocument()
  })

  it('says when the model server is not running, whatever server it is', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { host: 'not_running', loaded: [] })] })
    expect(await screen.findByText('Model server is not running (Ollama, Strata or another)')).toBeInTheDocument()
    expect(screen.queryByText('Strata is not running')).not.toBeInTheDocument()
    expect(screen.getByText(/This machine was set up for Strata/)).toBeInTheDocument()
  })

  it('shows an Ollama machine: models, load and unload, no memory card, no Strata words', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [ollamaNode(7, 'mac-studio')] })
    await screen.findByRole('heading', { name: 'mac-studio' })
    expect(screen.getByRole('heading', { name: 'Models' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Memory' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Unload llama3.1:8b' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Load qwen2.5-coder:14b' })).toBeInTheDocument()
    expect(screen.queryByText(/Strata/)).not.toBeInTheDocument()
  })

  it('shows a plain OpenAI-compatible machine: only the models it lists, nothing it cannot do', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [openaiNode(7, 'lmstudio-pc')] })
    await screen.findByRole('heading', { name: 'lmstudio-pc' })
    expect(screen.getByRole('heading', { name: 'Models' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Memory' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^(Load|Unload) / })).not.toBeInTheDocument()
    expect(screen.getAllByText('qwen2.5-coder-7b-instruct').length).toBeGreaterThan(0)
  })

  it('names the server that asks for a key', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [openaiNode(7, 'lmstudio-pc', { host: 'needs_key', loaded: [], local_command: '' })] })
    expect(await screen.findByText('The model server asks for a key')).toBeInTheDocument()
  })

  it('renames and removes', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    await user.click(await screen.findByRole('button', { name: 'Rename' }))
    const input = screen.getByLabelText('Machine name')
    await user.clear(input)
    await user.type(input, 'rtx-box')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('heading', { name: 'rtx-box' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove' }))
    await user.click(await screen.findByRole('button', { name: 'Remove machine' }))
    await waitFor(() => expect(server.llm.nodes).toHaveLength(0))
    expect(await screen.findByRole('heading', { name: 'Control room' })).toBeInTheDocument()
  })

  it('says when the machine does not exist', async () => {
    renderApp('/llm-nodes/99')
    expect(await screen.findByText('This machine does not exist')).toBeInTheDocument()
  })
})
