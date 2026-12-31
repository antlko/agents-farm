// Model machine and worker per step: the machine page (models, in use, waiting), the Control room card and the step settings.
import { cleanup, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { renderApp, renderWith } from '../test-utils'
import { StepSettings } from '../components/StepSettings'
import { useStepInfo } from '../lib/stepInfo'
import { installMock } from '../mock/install'
import type { Spec } from '../api/types'
import { llmNode, openaiNode } from '../mock/llm'
import { readPipeline, specToYaml, validatePipelineText } from '../mock/pipeline'

vi.setConfig({ testTimeout: 30_000 })

const since = () => new Date(Date.now() - 12 * 60_000).toISOString()

describe('Model machine page', () => {
  it('lists what the machine has with nothing set up, adds a name by hand and removes only that one', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    const card = (await screen.findByRole('heading', { name: 'Models' })).closest('.card') as HTMLElement
    // loaded and installed models are there without being added; the one that is not ready is not
    expect(within(card).getByText('qwen3-coder-30b')).toBeInTheDocument()
    expect(within(card).getByText('Loaded')).toBeInTheDocument()
    expect(within(card).getByText('gpt-oss-20b')).toBeInTheDocument()
    expect(within(card).getByText('Installed')).toBeInTheDocument()
    expect(within(card).queryByText('llama-3.3-70b')).not.toBeInTheDocument()
    // the size is shown, with its help tip
    expect(within(card).getByText('17.6 GB')).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Help: Size' })).toBeInTheDocument()
    // the machine's own models cannot be removed, a typed name can
    expect(within(card).queryByRole('button', { name: 'Remove qwen3-coder-30b' })).not.toBeInTheDocument()
    await user.type(within(card).getByLabelText('Add a model by name'), 'my-new-model')
    await user.click(within(card).getByRole('button', { name: 'Add' }))
    expect(await within(card).findByText('my-new-model')).toBeInTheDocument()
    expect(within(card).getByText('Not installed')).toBeInTheDocument()
    expect(server.calls.find((c) => c.method === 'PUT' && c.path === '/api/llm-nodes/7/models')?.body).toEqual({ models: ['my-new-model'] })
    await user.click(within(card).getByRole('button', { name: 'Remove my-new-model' }))
    await vi.waitFor(() => expect(within(card).queryByText('my-new-model')).not.toBeInTheDocument())
  })

  it('has one list, no command for a worker, and a long list gets a search box and scrolls', async () => {
    const user = userEvent.setup()
    const many = Array.from({ length: 12 }, (_, i) => ({ model: `model-${String(i).padStart(2, '0')}`, name: `Model ${i}`, ready: true, disk_gb: 4 + i }))
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { installed: many })] })
    const card = (await screen.findByRole('heading', { name: 'Models' })).closest('.card') as HTMLElement
    expect(screen.queryByRole('heading', { name: 'Installed models' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Loaded now' })).not.toBeInTheDocument()
    expect(screen.queryByText("As a worker's own model")).not.toBeInTheDocument()
    expect(screen.queryByText(/farm-node setup/)).not.toBeInTheDocument()
    expect(card.querySelector('.model-scroll')).not.toBeNull()
    await user.type(within(card).getByLabelText('Search the models'), 'model-07')
    expect(within(card).getAllByRole('listitem')).toHaveLength(1)
    expect(within(card).getByText('model-07')).toBeInTheDocument()
  })

  it('gives a worker a model: Install to worker, choose the worker, and follow the request', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    await user.click(await screen.findByRole('button', { name: 'Install qwen3-coder-30b to a worker' }))
    const dialog = await screen.findByRole('dialog')
    await user.selectOptions(within(dialog).getByLabelText('Worker'), 'pve-vm')
    await user.click(within(dialog).getByRole('button', { name: 'Install' }))
    await vi.waitFor(() => expect(server.calls.find((c) => c.method === 'POST' && c.path === '/api/workers/1/local-models')?.body).toEqual({ machine_id: 7, model: 'qwen3-coder-30b' }))
    // the request is followed until the worker has done it
    expect(await within(dialog).findByText('qwen3-coder-30b is on pve-vm', undefined, { timeout: 15_000 })).toBeInTheDocument()
  })

  it('says why a model cannot be given to a worker yet, next to the model, with no button', async () => {
    const user = userEvent.setup()
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { loaded: [] })] })
    await user.click(await screen.findByRole('button', { name: 'Install gpt-oss-20b to a worker' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Load it once so the farm learns its id.')).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Install' })).not.toBeInTheDocument()
  })

  it('shows a refused name next to the field', async () => {
    const user = userEvent.setup()
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    const card = (await screen.findByRole('heading', { name: 'Models' })).closest('.card') as HTMLElement
    await user.type(within(card).getByLabelText('Add a model by name'), 'bad name')
    await user.click(within(card).getByRole('button', { name: 'Add' }))
    expect(await within(card).findByRole('alert')).toHaveTextContent("'bad name' is not a valid model name")
  })

  it('says Free, or In use by a task with a Release button, and lists the tasks that wait', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', {
      llmNodes: [llmNode(7, 'gaming-pc', { held_by: { task_id: 41, title: 'Split the ledger', since: since() }, waiting: [{ task_id: 42, title: 'Round fees' }, { task_id: 43, title: 'Fix login' }] })],
    })
    const use = (await screen.findByRole('heading', { name: 'Use' })).closest('.card') as HTMLElement
    expect(within(use).getByText('In use')).toBeInTheDocument()
    expect(within(use).getByRole('link', { name: '#41' })).toHaveAttribute('href', '/tasks/41')
    expect(within(use).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['#42 Round fees', '#43 Fix login'])
    await user.click(within(use).getByRole('button', { name: 'Release' }))
    // it asks first: the task's step may still be running
    expect(server.calls.some((c) => c.path === '/api/llm-nodes/7/release')).toBe(false)
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Release' }))
    expect(await within(use).findByText('Free')).toBeInTheDocument()
    expect(within(use).queryByText('Waiting')).not.toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/llm-nodes/7/release')).toBe(true)
  })

  it('has a cross in the corner of a failed result, not a Dismiss text button', async () => {
    const at = new Date().toISOString()
    const user = userEvent.setup()
    renderApp('/llm-nodes/7', {
      llmNodes: [llmNode(7, 'gaming-pc', { command: { id: 9, kind: 'unload', model: 'qwen3', state: 'failed', keep: false, message: 'Strata is not running.', created_at: at, finished_at: at } })],
    })
    const cross = await screen.findByRole('button', { name: 'Dismiss' })
    expect(cross).toHaveClass('icon-button')
    expect(cross).not.toHaveTextContent('Dismiss')
    await user.click(cross)
    expect(screen.queryByText('Could not unload qwen3')).not.toBeInTheDocument()
  })
})

describe('Control room', () => {
  it('shows Free or In use by a task for each model machine', async () => {
    renderApp('/', {
      llmNodes: [llmNode(7, 'gaming-pc'), llmNode(8, 'mac-studio', { held_by: { task_id: 41, title: 'Split', since: since() }, waiting: [{ task_id: 42, title: 'x' }] })],
    })
    const row = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement
    await screen.findByRole('link', { name: 'gaming-pc' })
    expect(within(row('gaming-pc')).getByText('Free')).toBeInTheDocument()
    expect(within(row('mac-studio')).getByRole('link', { name: '#41' })).toBeInTheDocument()
    expect(within(row('mac-studio')).getByText('1 waiting')).toBeInTheDocument()
  })
})

describe('Step settings with a model machine', () => {
  it('offers the machine, its models, the three programs, and no helpers; no effort when the model lists no level', async () => {
    const user = userEvent.setup()
    // a server that lists no reasoning levels: no Effort field
    const loaded = [
      { model: 'qwen3-30b', api_model_id: 'qwen3-30b', label: 'Qwen3 30B', status: 'ready', context: null, local_command: '' },
      { model: 'gpt-oss-20b', api_model_id: 'gpt-oss-20b', label: 'GPT-OSS 20B', status: 'ready', context: null, local_command: '' },
    ]
    renderApp('/tasks/new?project=1', { llmNodes: [openaiNode(7, 'gpu-box', { loaded })] })
    const machine = await screen.findByLabelText('Model runs on')
    expect(within(machine).getAllByRole('option').map((o) => o.textContent)).toEqual(["Cloud or the worker's own model", 'gpu-box'])
    await user.selectOptions(machine, 'gpu-box')
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('qwen3-30b')
    expect(within(screen.getByLabelText('Model')).getAllByRole('option').map((o) => o.textContent)).toEqual(['qwen3-30b', 'gpt-oss-20b'])
    expect(within(screen.getByLabelText('Runs with')).getAllByRole('option').map((o) => o.textContent)).toEqual(['OpenCode', 'Claude Code', 'Codex'])
    expect(screen.queryByLabelText('Effort')).not.toBeInTheDocument()
    expect(screen.queryByText('Helpers')).not.toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Model'), 'gpt-oss-20b')
    await user.selectOptions(machine, '')
    expect(screen.queryByLabelText('Model runs on')).toBeInTheDocument()
    expect(screen.queryByText(/not in the list/)).not.toBeInTheDocument()
  })

  it('has no machine field when there is no machine, and links to the machine page when its list is empty', async () => {
    renderApp('/tasks/new?project=1')
    await screen.findByLabelText('Worker for this step')
    expect(screen.queryByLabelText('Model runs on')).not.toBeInTheDocument()
    cleanup()
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1', { llmNodes: [llmNode(7, 'gpu-box', { loaded: [], installed: [] })] })
    await user.selectOptions(await screen.findByLabelText('Model runs on'), 'gpu-box')
    expect(screen.getByRole('link', { name: /Add models on the machine page/ })).toHaveAttribute('href', '/llm-nodes/7')
    // nothing is chosen for the person, and the field says what to do
    expect(screen.getByText('Choose a model.')).toBeInTheDocument()
  })

  it('starts a machine step on the loaded model, so no error shows before the person chose', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1', { llmNodes: [llmNode(7, 'gpu-box')] })
    await user.selectOptions(await screen.findByLabelText('Model runs on'), 'gpu-box')
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('qwen3-coder-30b')
    expect(screen.queryByText('Choose a model.')).not.toBeInTheDocument()
  })

  it('sets the worker\'s own local models apart and names them by their model', async () => {
    renderApp('/tasks/new?project=1', {
      workers: (ws) => {
        ws[0]!.profiles = [...ws[0]!.profiles, { name: 'local-qwen3', harness: 'opencode', model: 'qwen3-30b', local: true, machine: '', version: '', auth: 'none', status: 'ready', available_at: null, limits: null }]
      },
    })
    const runsWith = (await screen.findAllByLabelText('Runs with'))[0]!
    await vi.waitFor(() => expect(within(runsWith).getByRole('group', { name: 'Local models' })).toBeInTheDocument())
    expect(within(runsWith).getByRole('option', { name: 'qwen3-30b (on the worker)' })).toBeInTheDocument()
  })

  it('offers an effort for the worker\'s own local model, without a choice of Model runs on', async () => {
    const user = userEvent.setup()
    const own = (name: string, model: string, machine: string) => ({ name, harness: 'opencode', model, local: true, machine, version: '', auth: 'none' as const, status: 'ready' as const, available_at: null, limits: null })
    const node = llmNode(7, 'gpu-box', { models: [{ model: 'qwen3-coder-30b', state: 'loaded', context: null, efforts: ['low', 'high'], saved: true, disk_gb: null, install: true, install_note: '' }] })
    const { server } = renderApp('/tasks/new?project=1', {
      llmNodes: [node],
      workers: (ws) => {
        ws[0]!.profiles = [...ws[0]!.profiles, own('local-own', 'qwen3-30b', ''), own('local-box', 'qwen3-coder-30b', 'gpu-box')]
      },
    })
    const runsWith = await screen.findByLabelText('Runs with')
    await vi.waitFor(() => expect(within(runsWith).getByRole('group', { name: 'Local models' })).toBeInTheDocument())
    // made by hand: the farm does not know its machine, so the three usual levels are offered
    await user.selectOptions(runsWith, 'local-own')
    expect(screen.getByLabelText('Model runs on')).toHaveDisplayValue("Cloud or the worker's own model")
    const effort = () => within(screen.getByLabelText('Effort'))
    expect(effort().getAllByRole('option').map((o) => o.textContent)).toEqual(["Server's choice", 'Low', 'Medium', 'High'])
    await user.selectOptions(screen.getByLabelText('Effort'), 'high')
    // made from the dashboard: the levels its machine reports for the model
    await user.selectOptions(runsWith, 'local-box')
    expect(effort().getAllByRole('option').map((o) => o.textContent)).toEqual(["Server's choice", 'Low', 'High'])
    await user.selectOptions(runsWith, 'local-own')
    await user.type(screen.getByLabelText('What should be done, and why?'), 'Do it')
    await user.click(await screen.findByRole('button', { name: 'Start task' }))
    await vi.waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(true))
    const sent = server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')!.body as { pipeline: Spec }
    expect(sent.pipeline.steps[0]).toMatchObject({ profile: 'local-own', machine: '', model: '', effort: 'high' })
  })

  it('chooses a worker for the step: the first option is the task\'s choice', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const w = await screen.findByLabelText('Worker for this step')
    expect(within(w).getAllByRole('option')[0]).toHaveTextContent("Task's choice")
    const name = within(w).getAllByRole('option')[1]!.textContent!
    await user.selectOptions(w, name)
    expect(w).toHaveDisplayValue(name)
  })
})

describe('Pipeline YAML with worker and machine', () => {
  const yaml = 'name: x\nsteps:\n  - id: research\n    type: plan\n    worker: macbook\n    machine: gpu-box\n    model: qwen3-30b\n    profile: opencode\n'
  it('reads, writes and checks the two keys', () => {
    const r = readPipeline(yaml) as { spec: Spec }
    expect(r.spec.steps[0]).toMatchObject({ worker: 'macbook', machine: 'gpu-box', model: 'qwen3-30b', profile: 'opencode' })
    expect(specToYaml(r.spec)).toContain('machine: gpu-box')
    expect(specToYaml(r.spec)).toContain('worker: macbook')
    expect(validatePipelineText(yaml, []).errors.filter((e) => e.field !== 'component')).toEqual([])
    const bad = validatePipelineText(yaml.replace('    model: qwen3-30b\n', '').replace('profile: opencode', 'profile: opencode\n    subagents: [helper]'), [])
    expect([...new Set(bad.errors.map((e) => e.field))].filter((f) => f !== 'component').sort()).toEqual(['model', 'subagents'])
  })

  it('takes an effort on a machine step, writes it and refuses a level that does not exist', () => {
    const withEffort = yaml.replace('profile: opencode', 'profile: opencode\n    effort: xhigh')
    const r = readPipeline(withEffort) as { spec: Spec }
    expect(r.spec.steps[0]).toMatchObject({ machine: 'gpu-box', effort: 'xhigh' })
    expect(specToYaml(r.spec)).toContain('effort: xhigh')
    expect(validatePipelineText(withEffort, []).errors.filter((e) => e.field !== 'component')).toEqual([])
    const bad = validatePipelineText(yaml.replace('profile: opencode', 'profile: opencode\n    effort: extreme'), [])
    expect(bad.errors.map((e) => e.field).filter((f) => f !== 'component')).toEqual(['effort'])
  })
})

describe('Context of a model on a machine', () => {
  it('saves a context per listed model and takes it back to the server\'s choice', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { models: [{ model: 'qwen3-coder-30b', state: 'loaded', context: null, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }, { model: 'gpt-oss-20b', state: 'installed', context: 16384, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }] })] })
    const card = (await screen.findByRole('heading', { name: 'Models' })).closest('.card') as HTMLElement
    const a = within(card).getByLabelText('Context of qwen3-coder-30b') as HTMLSelectElement
    const b = within(card).getByLabelText('Context of gpt-oss-20b') as HTMLSelectElement
    expect(a.value).toBe('')
    expect(within(a).getAllByRole('option').map((o) => o.textContent)).toEqual(["Server's choice", '8,192 tokens', '16,384 tokens', '32,768 tokens', '65,536 tokens', '131,072 tokens', '262,144 tokens'])
    expect(b.value).toBe('16384')
    await user.selectOptions(a, '65536')
    await vi.waitFor(() => expect(server.calls.find((c) => c.method === 'PUT' && c.path === '/api/llm-nodes/7/model-context')?.body).toEqual({ model: 'qwen3-coder-30b', context: 65536 }))
    await vi.waitFor(() => expect((within(card).getByLabelText('Context of qwen3-coder-30b') as HTMLSelectElement).value).toBe('65536'))
    await user.selectOptions(b, '')
    await vi.waitFor(() => expect(server.calls.filter((c) => c.path === '/api/llm-nodes/7/model-context').pop()?.body).toEqual({ model: 'gpt-oss-20b', context: null }))
    expect(within(card).queryByText(/Update farm-llm/)).not.toBeInTheDocument()
  })

  it('hides the selects and says to update farm-llm for a machine that cannot apply a context', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { can: { installed: true, load: true, unload: true, memory: true, context: false }, models: [{ model: 'qwen3-coder-30b', state: 'loaded', context: null, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }] })] })
    const card = (await screen.findByRole('heading', { name: 'Models' })).closest('.card') as HTMLElement
    expect(within(card).getByText('Update farm-llm on this machine to choose the context.')).toBeInTheDocument()
    expect(within(card).queryByLabelText(/^Context of/)).not.toBeInTheDocument()
    // the manual load has no select either
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Load gpt-oss-20b' }))
    expect(within(await screen.findByRole('dialog')).queryByLabelText('Context')).not.toBeInTheDocument()
  })

  it('has no select and no line on a server that cannot load', async () => {
    renderApp('/llm-nodes/7', { llmNodes: [openaiNode(7, 'lmstudio-pc', { models: [{ model: 'qwen2.5-coder-7b-instruct', state: 'loaded', context: null, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }] })] })
    const card = (await screen.findByRole('heading', { name: 'Models' })).closest('.card') as HTMLElement
    expect(within(card).queryByLabelText(/^Context of/)).not.toBeInTheDocument()
    expect(within(card).queryByText(/Update farm-llm/)).not.toBeInTheDocument()
  })

  it('preselects the saved context in Load and sends the choice without saving it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc', { models: [{ model: 'gpt-oss-20b', state: 'installed', context: 32768, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }] })] })
    await user.click(await screen.findByRole('button', { name: 'Load gpt-oss-20b' }))
    const dialog = await screen.findByRole('dialog')
    const sel = within(dialog).getByLabelText('Context') as HTMLSelectElement
    expect(sel.value).toBe('32768')
    await user.selectOptions(sel, '131072')
    await user.click(within(dialog).getByRole('button', { name: 'Load model' }))
    await vi.waitFor(() => expect(server.calls.find((c) => c.method === 'POST' && c.path === '/api/llm-nodes/7/load')?.body).toEqual({ model: 'gpt-oss-20b', keep: false, context: 131072 }))
    expect(server.calls.some((c) => c.path === '/api/llm-nodes/7/model-context')).toBe(false)
  })

  it('sends 0 (the server\'s choice) when none is chosen', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/llm-nodes/7', { llmNodes: [llmNode(7, 'gaming-pc')] })
    await user.click(await screen.findByRole('button', { name: 'Load gpt-oss-20b' }))
    const dialog = await screen.findByRole('dialog')
    expect((within(dialog).getByLabelText('Context') as HTMLSelectElement).value).toBe('')
    await user.click(within(dialog).getByRole('button', { name: 'Load model' }))
    await vi.waitFor(() => expect(server.calls.find((c) => c.method === 'POST' && c.path === '/api/llm-nodes/7/load')?.body).toEqual({ model: 'gpt-oss-20b', keep: false, context: 0 }))
  })
})


describe('Effort of a step on a model machine', () => {
  const levels = ['low', 'medium', 'high'] as const
  const strata = () =>
    llmNode(7, 'gpu-box', {
      models: [
        { model: 'qwen3-30b', state: 'loaded', context: null, efforts: [...levels], saved: true, disk_gb: null, install: true, install_note: '' },
        { model: 'llama3.1:8b', state: 'installed', context: null, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' },
      ],
    })

  it('offers the levels of the chosen model and the server\'s choice, and sends what was chosen', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1', { llmNodes: [strata()] })
    await user.selectOptions(await screen.findByLabelText('Model runs on'), 'gpu-box')
    const effort = screen.getByLabelText('Effort')
    expect(within(effort).getAllByRole('option').map((o) => o.textContent)).toEqual(["Server's choice", 'Low', 'Medium', 'High'])
    expect(effort).toHaveDisplayValue("Server's choice")
    await user.selectOptions(effort, 'high')
    expect(screen.getByLabelText('Effort')).toHaveDisplayValue('High')
    // another model that lists no level: the control goes, the level is dropped and a line says so
    await user.selectOptions(screen.getByLabelText('Model'), 'llama3.1:8b')
    expect(screen.queryByLabelText('Effort')).not.toBeInTheDocument()
    expect(screen.getByText(/llama3.1:8b has no High level/)).toBeInTheDocument()
    // and back: nothing is chosen yet
    await user.selectOptions(screen.getByLabelText('Model'), 'qwen3-30b')
    expect(screen.getByLabelText('Effort')).toHaveDisplayValue("Server's choice")
  })

  it('says for Strata that it does not tell which models use the level, and never says default', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1', { llmNodes: [strata()] })
    await user.selectOptions(await screen.findByLabelText('Model runs on'), 'gpu-box')
    const field = screen.getByLabelText('Effort').closest('.field') as HTMLElement
    await user.click(within(field).getByRole('button'))
    expect(await screen.findByText(/does not say which models use them/)).toBeInTheDocument()
    expect(field.textContent ?? '').not.toMatch(/default/i)
  })

  it('has no Effort for a plain server, and for a machine that reports nothing', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1', { llmNodes: [openaiNode(7, 'lmstudio-pc', { models: [{ model: 'qwen2.5-coder-7b-instruct', state: 'loaded', context: null, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }] })] })
    await user.selectOptions(await screen.findByLabelText('Model runs on'), 'lmstudio-pc')
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('qwen2.5-coder-7b-instruct')
    expect(screen.queryByLabelText('Effort')).not.toBeInTheDocument()
  })

  it('shows a saved level that the model no longer lists, with an error next to the field', async () => {
    installMock({ llmNodes: [llmNode(7, 'gpu-box', { models: [{ model: 'qwen3-30b', state: 'loaded', context: null, efforts: ['low', 'medium'], saved: true, disk_gb: null, install: true, install_note: '' }] })] })
    const spec = (readPipeline('name: x\nsteps:\n  - {id: research, type: plan, machine: gpu-box, model: qwen3-30b, effort: high}\n') as { spec: Spec }).spec
    function Form() {
      const info = useStepInfo(null)
      return <StepSettings spec={spec} step={spec.steps[0]!} onChange={() => {}} project={null} profiles={['claude']} info={info} issues={[]} drafts={{}} onDraft={() => {}} more={false} onMore={() => {}} />
    }
    renderWith(<Form />)
    const effort = await screen.findByLabelText('Effort')
    await screen.findByRole('option', { name: 'Low' })
    expect(effort).toHaveDisplayValue('High')
    expect(within(effort).getAllByRole('option').map((o) => o.textContent)).toEqual(["Server's choice", 'High', 'Low', 'Medium'])
    expect(screen.getByRole('alert')).toHaveTextContent('qwen3-30b does not list High on gpu-box')
  })
})

describe('Step text with an effort on a machine', () => {
  it('says the model, the machine and the level, like a cloud step does', async () => {
    installMock({})
    const spec = (readPipeline('name: x\nsteps:\n  - {id: a, type: plan, machine: PC, model: m1, effort: high}\n  - {id: b, type: agent, machine: PC, model: m1}\n') as { spec: Spec }).spec
    function Texts() {
      const info = useStepInfo(null)
      return <p>{spec.steps.map((st) => info.text(st)).join(' | ')}</p>
    }
    renderWith(<Texts />)
    expect(await screen.findByText('m1 on PC, high | m1 on PC')).toBeInTheDocument()
  })
})
