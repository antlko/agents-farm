// Round 3 on the Agents pages: form and file in both directions, copies, the prompt preview, the shared texts, the farm files.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onTestFinished, vi } from 'vitest'
import { LineDiff } from '../components/LineDiff'
import { PromptPreview, placeholders } from '../components/PromptPreview'
import { textsAround } from '../components/AgentEditor'
import { TextEditor } from '../components/TextEditor'
import { freeName, nameFor, USUAL } from '../lib/agentSync'
import { usualAsks, usualFiles, usualReceives } from '../mock/agentFile'
import { SEED_DEFAULT_SPEC } from '../mock/server'
import { installMock } from '../mock/install'
import { titleIn } from '../pages/FarmFiles'
import { renderApp, renderWith } from '../test-utils'
import type { AgentConverted, AgentInput, FarmFilesPlan, PromptPreview as Prompt } from '../api/types'

const file = () => screen.getByRole('textbox', { name: /^File / }) as HTMLTextAreaElement
const type = (value: string) => fireEvent.change(file(), { target: { value } })
const swap = (from: string | RegExp, to: string) => type(file().value.replace(from, to))
const instructions = () => screen.getByLabelText('Instructions') as HTMLTextAreaElement
const openAgent = async (path: string, title: string, opts: Parameters<typeof renderApp>[1] = { seed: 'demo' }) => {
  const r = renderApp(path, opts)
  await screen.findByRole('heading', { name: title })
  await waitFor(() => expect(file().value).toContain('---\n'))
  return r
}

/** Holds the answers of a path back until they are let go, in any order. */
function hold(path: string) {
  const inner = globalThis.fetch
  const waiting: { body: string; go: () => void }[] = []
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const answer = await inner(input, init)
    if (String(input) === path) await new Promise<void>((go) => waiting.push({ body: String(init?.body), go }))
    return answer
  }) as typeof fetch
  return waiting
}

describe('agent: form and file', () => {
  it('a change in the form changes the file, and a change in the file the form', async () => {
    const user = userEvent.setup()
    await openAgent('/agents/coder-2', 'Coder 2.0')
    await user.selectOptions(screen.getByLabelText('Files'), 'Cannot change files')
    await user.click(screen.getByRole('checkbox', { name: 'Project memory' }))
    await waitFor(() => expect(file().value).toMatch(/files: read\n {2}receives: \[rules, memory, plan, reports\]/))
    expect(screen.getByText('Not saved')).toBeInTheDocument()

    swap('asks: never', 'asks: unless_planned')
    await waitFor(() => expect(screen.getByLabelText('Can ask')).toHaveDisplayValue('May ask once, unless a plan ran before'))
    expect(screen.getByLabelText('Files')).toHaveDisplayValue('Cannot change files')
    // the text is left as it was typed, although the server would write it in another way
    swap('asks: unless_planned', 'asks:   once')
    await waitFor(() => expect(screen.getByLabelText('Can ask')).toHaveDisplayValue('May ask once'))
    expect(file().value).toContain('asks:   once')
  })

  it('every setting of "what it may do" reaches the server', async () => {
    const user = userEvent.setup()
    const { server } = await openAgent('/agents/coder-2', 'Coder 2.0')
    await user.selectOptions(screen.getByLabelText('Files'), 'May change files, nothing is kept')
    await user.selectOptions(screen.getByLabelText('Can ask'), 'May ask once')
    for (const c of screen.getAllByRole('checkbox', { checked: true })) await user.click(c)
    await user.click(screen.getByRole('checkbox', { name: 'The changes' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(server.calls.find((c) => c.method === 'PUT')!.body).toMatchObject({ kind: 'component', step_type: 'agent', files: 'scratch', receives: ['diff'], asks: 'once' })
    expect(server.agents.resolve(null).find((a) => a.name === 'coder-2')).toMatchObject({ files: 'scratch', receives: ['diff'], asks: 'once' })
  })

  it('a file with errors: each with its line, the form keeps the last valid state and is locked, the text stays', async () => {
    const { server } = await openAgent('/agents/coder-2', 'Coder 2.0')
    const broken = file().value.replace('effort: medium', 'effort: hi').replace('files: keep', 'files: all')
    type(broken)
    expect(await screen.findByText(/^Line 5: effort must be one of/)).toBeInTheDocument()
    expect(screen.getByText(/files must be one of: read, scratch, keep/)).toBeInTheDocument()
    expect(screen.getByText('Fix the file to change this here.')).toBeInTheDocument()
    expect(instructions()).toBeDisabled()
    expect(screen.getByLabelText('Files')).toHaveDisplayValue('Its changes are kept')
    expect(file()).toHaveAttribute('aria-invalid', 'true')
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(file()).toHaveFocus())
    expect(file()).toHaveValue(broken)
    expect(server.calls.some((c) => c.method === 'PUT')).toBe(false)
    type(broken.replace('effort: hi', 'effort: high').replace('files: all', 'files: read'))
    await waitFor(() => expect(instructions()).toBeEnabled())
    expect(screen.getByLabelText('Files')).toHaveDisplayValue('Cannot change files')
  })

  it('a refused value of the form stays with the reason under it, also while the file is edited', async () => {
    const user = userEvent.setup()
    await openAgent('/agents/coder-2', 'Coder 2.0')
    const long = 'x'.repeat(16 * 1024 + 1)
    fireEvent.change(instructions(), { target: { value: long } })
    expect(await screen.findByText('The instructions are too long (at most 16 KB).')).toBeInTheDocument()
    swap('title: Coder 2.0', 'title: Coder 3')
    await waitFor(() => expect(screen.getByLabelText('Title')).toHaveValue('Coder 3'))
    expect(instructions()).toHaveValue(long)
    expect(await screen.findByText('The instructions are too long (at most 16 KB).')).toBeInTheDocument()
    fireEvent.change(instructions(), { target: { value: 'Short.' } })
    await waitFor(() => expect(file().value).toMatch(/title: Coder 3[\s\S]*\n\nShort\.\n$/))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Saved')).toBeInTheDocument()
  })

  it('a change in the form and one in the file right after it are both kept', async () => {
    const user = userEvent.setup()
    await openAgent('/agents/coder-2', 'Coder 2.0')
    await user.type(screen.getByLabelText('Title'), '!')
    swap('Write the failing test first.', 'Start with a test.')
    await waitFor(() => expect(instructions().value).toContain('Start with a test.'))
    await waitFor(() => expect(file().value).toContain('title: Coder 2.0!'))
    expect(file().value).toContain('Start with a test.')
    expect(screen.getByLabelText('Title')).toHaveValue('Coder 2.0!')
  })

  it('an answer that comes late is dropped', async () => {
    await openAgent('/agents/coder-2', 'Coder 2.0')
    const waiting = hold('/api/agents/convert')
    fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'First' } })
    await waitFor(() => expect(waiting).toHaveLength(1))
    fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'Second' } })
    await waitFor(() => expect(waiting).toHaveLength(2))
    waiting[1]!.go()
    await waitFor(() => expect(file().value).toContain('title: Second'))
    waiting[0]!.go()
    await new Promise((r) => setTimeout(r, 30))
    expect(file().value).toContain('title: Second')
    expect(screen.getByLabelText('Title')).toHaveValue('Second')
    // the same from the file: the first answer comes back while the text is already another one
    swap('title: Second', 'title: Third')
    await waitFor(() => expect(waiting).toHaveLength(3))
    swap('title: Third', 'title: Fourth')
    waiting[2]!.go()
    await new Promise((r) => setTimeout(r, 30))
    expect(screen.getByLabelText('Title')).toHaveValue('Second')
    await waitFor(() => expect(waiting).toHaveLength(4))
    waiting[3]!.go()
    await waitFor(() => expect(screen.getByLabelText('Title')).toHaveValue('Fourth'))
  })

  it('Save waits for the file and sends what it says', async () => {
    const { server } = await openAgent('/agents/coder-2', 'Coder 2.0')
    swap('receives: [rules, plan, reports]', 'receives: []')
    fireEvent.click(screen.getByRole('button', { name: 'Save' })) // before the 400 ms are over
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect((server.calls.find((c) => c.method === 'PUT')!.body as AgentInput).receives).toEqual([])
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('what is typed while the server saves stays and is not saved yet', async () => {
    const { server } = await openAgent('/agents/coder-2', 'Coder 2.0')
    const waiting = hold('/api/agents/coder-2')
    fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'One' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(waiting).toHaveLength(1))
    fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'One and more' } })
    waiting[0]!.go()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled())
    expect(screen.getByLabelText('Title')).toHaveValue('One and more')
    expect(server.agents.resolve(null).find((a) => a.name === 'coder-2')!.title).toBe('One')
  })

  it('the server cannot be reached: the text stays and it can be tried again', async () => {
    let down = false
    await openAgent('/agents/coder-2', 'Coder 2.0', { seed: 'demo', fail: (_m, p) => (down && p === '/api/agents/convert' ? { status: 503, body: { error: 'down', message: 'The farm is starting.' } } : null) })
    down = true
    swap('title: Coder 2.0', 'title: Kept')
    expect(await screen.findByText(/The farm is starting\./)).toBeInTheDocument()
    expect(file().value).toContain('title: Kept')
    down = false
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(screen.getByLabelText('Title')).toHaveValue('Kept'))
  })

  it('a version saved somewhere else does not replace what is typed here', async () => {
    const user = userEvent.setup()
    const { server, client } = await openAgent('/agents/coder-2', 'Coder 2.0')
    await user.type(screen.getByLabelText('Title'), ' mine')
    server.agents.set(null, 'coder-2', { ...(server.agents.resolve(null).find((a) => a.name === 'coder-2')!), title: 'Theirs' })
    await client.invalidateQueries({ queryKey: ['agents'] })
    expect(await screen.findByText(/This agent was changed somewhere else/)).toBeInTheDocument()
    expect(screen.getByLabelText('Title')).toHaveValue('Coder 2.0 mine')
    await user.click(screen.getByRole('button', { name: 'Drop my changes and load it' }))
    expect(screen.getByLabelText('Title')).toHaveValue('Theirs')
  })

  it('notes of the file stand under it and do not stop anything; a changed name does', async () => {
    await openAgent('/agents/coder-2', 'Coder 2.0')
    swap('effort: medium', 'effort: medium\ncolor: blue')
    expect(await screen.findByText("Line 6: 'color' is ignored. The farm does not keep it.")).toBeInTheDocument()
    expect(instructions()).toBeEnabled()
    swap('name: coder-2', 'name: coder-3')
    expect(await screen.findByText('Line 2: The name cannot be changed here. Use Copy to make a new agent.')).toBeInTheDocument()
  })

  it('an emptied text of a built-in agent means the built-in one, and the page says so', async () => {
    await openAgent('/agents/coder', 'Coder', {})
    fireEvent.change(instructions(), { target: { value: '' } })
    expect(screen.getByText('Empty: the built-in text is used.')).toBeInTheDocument()
    await waitFor(() => expect(file().value).toContain('author'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})

describe('agent: rights', () => {
  it('only what is allowed is offered, and scratch on a reviewer warns', async () => {
    const user = userEvent.setup()
    await openAgent('/agents/reviewer', 'Reviewer')
    const files = screen.getByLabelText('Files')
    expect(within(files).getAllByRole('option').map((o) => o.textContent)).toEqual(['Cannot change files', 'May change files, nothing is kept'])
    expect(screen.queryByRole('combobox', { name: 'Can ask' })).not.toBeInTheDocument()
    expect(screen.queryByText("The author's code runs in this step's container.")).not.toBeInTheDocument()
    await user.selectOptions(files, 'May change files, nothing is kept')
    expect(screen.getByText("The author's code runs in this step's container.")).toBeInTheDocument()
  })

  it('the usual settings are those of the server', () => {
    for (const [t, u] of Object.entries(USUAL)) expect(u, t).toEqual({ files: usualFiles(t), receives: usualReceives(t), asks: usualAsks(t) })
  })

  it('names the texts the farm adds for each kind', () => {
    expect(textsAround({ step_type: 'agent', ...USUAL.agent })).toEqual(['start', 'memory', 'reports-note', 'files-keep', 'cannot-ask', 'finish', 'facts', 'facts-format'])
    expect(textsAround({ step_type: 'plan', ...USUAL.plan })).toEqual(['start', 'memory', 'reports-note', 'files-read', 'cannot-ask', 'finish-plan'])
    expect(textsAround({ step_type: 'check', ...USUAL.check })).toEqual(['start', 'memory', 'files-scratch', 'test-rules', 'verdict-test'])
    expect(textsAround({ step_type: 'agent', files: 'read', receives: [], asks: 'never' })).toEqual(['start', 'files-read', 'cannot-ask', 'finish-text', 'facts', 'facts-format'])
  })
})

describe('agent: helpers', () => {
  it('three views: the file, what Claude Code receives, the Codex file; only the first can be edited', async () => {
    const user = userEvent.setup()
    await openAgent('/agents/db-expert', 'DB expert')
    await user.click(screen.getByRole('tab', { name: 'What Claude Code receives' }))
    const claude = await screen.findByLabelText('What Claude Code receives', { selector: 'pre' })
    expect(JSON.parse(claude.textContent!)).toMatchObject({ 'db-expert': { tools: ['Read', 'Grep', 'Glob'] } })
    expect(screen.queryByRole('textbox', { name: /^File / })).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Instructions'), ' Now.')
    await waitFor(() => expect(claude.textContent).toContain('Now.'))
    await user.keyboard('{Tab}')
    screen.getByRole('tab', { name: 'What Claude Code receives' }).focus()
    await user.keyboard('{ArrowRight}')
    expect(screen.getByRole('tab', { name: 'As a Codex file' })).toHaveFocus()
    expect(screen.getByLabelText('As a Codex file', { selector: 'pre' })).toHaveTextContent('developer_instructions')
    expect(screen.getByText("Codex steps run without helpers. This is the file in Codex's format.")).toBeInTheDocument()
  })

  it('an old tool list can be lifted', async () => {
    const user = userEvent.setup()
    await openAgent('/agents/db-expert', 'DB expert')
    expect(screen.getByText('May use only Read, Grep, Glob.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Allow every tool' }))
    await waitFor(() => expect(file().value).not.toContain('tools:'))
    expect(screen.queryByText(/May use only/)).not.toBeInTheDocument()
  })
})

describe('agent: new, copy, delete', () => {
  it('the file of a new component is there from the start and shows what is still missing', async () => {
    const user = userEvent.setup()
    const { server } = await openAgent('/agents/new?kind=component', 'New component')
    expect(file().value).toMatch(/^---\nname:\ndescription:\nmodel: claude-sonnet-5-6\n/)
    await user.type(screen.getByLabelText('Title'), 'Deployer')
    await waitFor(() => expect(file().value).toMatch(/^---\nname: deployer\ndescription:\n/))
    await user.selectOptions(screen.getByLabelText('Works as'), 'Tester: uses the result, ends with ok or changes')
    expect(screen.getByLabelText('Files')).toHaveDisplayValue('May change files, nothing is kept')
    await user.type(screen.getByLabelText('Description'), 'Deploys and looks.')
    await user.type(instructions(), 'Deploy it.')
    await waitFor(() => expect(file().value).toMatch(/component: check\n {2}files: scratch\n {2}receives: \[rules, memory, diff\]\n {2}asks: never[\s\S]*Deploy it\.\n$/))
    await user.click(screen.getByRole('button', { name: 'Add component' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Deployer' })).toBeInTheDocument()
    expect(server.agents.resolve(null).find((a) => a.name === 'deployer')).toMatchObject({ kind: 'component', step_type: 'check', source: 'farm' })
  })

  it('can be written as a file alone, with its name', async () => {
    const user = userEvent.setup()
    const { server } = await openAgent('/agents/new?kind=component', 'New component')
    type('---\nname: coder\ndescription: Deploys.\nfarm:\n  component: agent\n---\n\nDeploy it.\n')
    expect(await screen.findByText('Line 2: There is already an agent named coder. Choose another name.')).toBeInTheDocument()
    swap('name: coder', 'name: deploy')
    await waitFor(() => expect(screen.getByLabelText('Name')).toHaveValue('deploy'))
    await user.click(screen.getByRole('button', { name: 'Add component' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'deploy' })).toBeInTheDocument()
    expect(server.agents.resolve(null).some((a) => a.name === 'deploy')).toBe(true)
  })

  it('a copy keeps everything but the name; as the other kind it keeps the texts and models', async () => {
    const user = userEvent.setup()
    await openAgent('/agents/reviewer', 'Reviewer')
    await user.click(screen.getByRole('button', { name: 'Copy' }))
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('link', { name: 'Copy as helper' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Copy' }))
    await user.click(screen.getByRole('link', { name: 'Copy as component' }))
    expect(await screen.findByRole('heading', { name: 'New component' })).toBeInTheDocument()
    expect(screen.getByLabelText('Name')).toHaveValue('reviewer-2')
    expect(screen.getByLabelText('Title')).toHaveValue('Reviewer 2')
    expect(screen.getByLabelText('Works as')).toHaveDisplayValue('Reviewer: ends with ok or changes')
    expect(screen.getByLabelText('Claude model')).toHaveDisplayValue('Opus 5.6')
  })
  it('a component copied as a helper', async () => {
    await openAgent('/agents/new?kind=helper&from=coder-2', 'New helper')
    expect(screen.getByLabelText('Name')).toHaveValue('coder-3')
    expect(instructions().value).toContain('Write the failing test first.')
    expect(file().value).not.toContain('component:')
    expect(screen.queryByRole('group', { name: 'What it may do' })).not.toBeInTheDocument()
  })
  it('a helper of a project is added to that project', async () => {
    const { server } = await openAgent('/agents/new?kind=helper&from=ledger-expert&project=1', 'New helper')
    expect(screen.getByText('For this project')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Add helper' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'PUT' && c.path === '/api/projects/1/agents/ledger-expert-2')).toBe(true))
    expect(await screen.findByRole('heading', { level: 2, name: 'Ledger expert 2' })).toBeInTheDocument()
  })
  it('says so when there is nothing to copy', async () => {
    renderApp('/agents/new?kind=helper&from=nobody')
    expect(await screen.findByText('There is no agent named nobody')).toBeInTheDocument()
  })

  it('names what is deleted with it and goes back to the list', async () => {
    const user = userEvent.setup()
    const { server } = await openAgent('/agents/db-expert', 'DB expert')
    for (const id of [1, 2]) server.agents.off.get(id)!.add('coder-2')
    renderedPipelinesLetGo(server)
    await user.click(screen.getByRole('link', { name: 'All agents' }))
    await user.click(await screen.findByRole('link', { name: /Coder 2\.0/ }))
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    expect(screen.getByRole('dialog')).toHaveTextContent('Coder 2.0 is deleted for the whole farm. The projects payments and game changed it or switched it off; that is deleted too.')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Agents' })).toBeInTheDocument()
    expect(server.agents.resolve(null).some((a) => a.name === 'coder-2')).toBe(false)
  })

  it('makes names', () => {
    expect(nameFor('Coder 2.0')).toBe('coder-2-0')
    expect(nameFor('2nd Reviewer!')).toBe('nd-reviewer')
    expect(nameFor('Éàçüöñî')).toBe('')
    expect(freeName('coder', ['coder', 'coder-2'])).toEqual({ name: 'coder-3', n: 3 })
  })
})
function renderedPipelinesLetGo(server: ReturnType<typeof renderApp>['server']) {
  server.pipelines = server.pipelines.filter((p) => !p.yaml.includes('coder-2'))
}

describe('prompt preview', () => {
  const show = (over: Partial<Parameters<typeof PromptPreview>[0]> = {}) => {
    const mock = installMock({ seed: 'demo' })
    const props = { projectId: 1, spec: SEED_DEFAULT_SPEC, stepId: 'code', draft: null, onEditStep: null, onClose: vi.fn(), ...over }
    renderWith(<PromptPreview {...props} />)
    return { ...mock, props }
  }
  beforeEach(() => localStorage.clear())
  afterEach(() => vi.unstubAllGlobals())

  it('shows exactly the prompt: the joined parts, with source and Edit outside the text', async () => {
    const { server } = show()
    const pane = await screen.findByRole('region', { name: 'The prompt' })
    const { parts, bytes } = server.handle('POST', '/api/prompts/preview', { project_id: 1, pipeline: SEED_DEFAULT_SPEC, step_id: 'code', draft: null }).body as Prompt
    const text = [...pane.querySelectorAll('.prompt-part-text')].map((e) => e.textContent).join('')
    expect(text).toBe(parts.map((p) => p.text).join(''))
    expect(new TextEncoder().encode(text)).toHaveLength(bytes)
    const outline = within(screen.getByRole('navigation', { name: 'Parts of the prompt' }))
    expect(outline.getAllByRole('button').map((b) => b.textContent)).toEqual(parts.map((p) => p.title))
    // every part that can be edited has a link that opens beside this page
    const links = within(pane).getAllByRole('link')
    expect(links.map((a) => a.getAttribute('href'))).toEqual(parts.filter((p) => p.link).map((p) => p.link))
    for (const a of links) expect(a).toHaveAttribute('target', '_blank')
    expect(screen.getByText(/^Opus 5\.6, Medium · [\d.]+ KB$/)).toBeInTheDocument()
  })

  it('Copy gives the whole prompt, a selection only its text', async () => {
    const user = userEvent.setup()
    vi.stubGlobal('isSecureContext', true)
    const { server } = show()
    const pane = await screen.findByRole('region', { name: 'The prompt' })
    await user.click(screen.getByRole('button', { name: 'Copy' }))
    expect(await screen.findByText('Copied')).toBeInTheDocument()
    const { parts } = server.handle('POST', '/api/prompts/preview', { project_id: 1, pipeline: SEED_DEFAULT_SPEC, step_id: 'code', draft: null }).body as Prompt
    expect(await navigator.clipboard.readText()).toBe(parts.map((p) => p.text).join(''))
    window.getSelection()!.selectAllChildren(pane)
    const setData = vi.fn()
    fireEvent.copy(pane, { clipboardData: { setData } })
    expect(setData).toHaveBeenCalledWith('text/plain', parts.map((p) => p.text).join(''))
  })

  it("the step's own instructions are edited in the editor under it, or have no Edit when there is none", async () => {
    const user = userEvent.setup()
    const spec = { ...SEED_DEFAULT_SPEC, steps: SEED_DEFAULT_SPEC.steps.map((s) => (s.id === 'code' ? { ...s, prompt: 'Mind the cents.' } : s)) }
    const onEditStep = vi.fn()
    show({ spec, onEditStep })
    await user.click(await screen.findByRole('button', { name: 'Edit Extra instructions for this step' }))
    expect(onEditStep).toHaveBeenCalled()
  })

  it('without a project it offers the projects and remembers the choice', async () => {
    const user = userEvent.setup()
    show({ projectId: null })
    const select = await screen.findByLabelText('Project')
    expect(select).toHaveDisplayValue('Without a project')
    expect(screen.queryByRole('button', { name: 'Project instructions' })).not.toBeInTheDocument()
    await user.selectOptions(select, 'payments')
    expect(await screen.findByRole('button', { name: 'Project instructions' })).toBeInTheDocument()
    expect(localStorage.getItem('farm.preview.project')).toBe('1')
  })

  it('an error can be tried again', async () => {
    let down = true
    installMock({ seed: 'demo', fail: (_m, p) => (down && p === '/api/prompts/preview' ? { status: 500, body: { error: 'x', message: 'Something broke.' } } : null) })
    renderWith(<PromptPreview projectId={1} spec={SEED_DEFAULT_SPEC} stepId="code" draft={null} onEditStep={null} onClose={() => {}} />)
    expect(await screen.findByText('Something broke.')).toBeInTheDocument()
    down = false
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('region', { name: 'The prompt' })).toBeInTheDocument()
  })

  it('from the page of an agent it shows the text that is not saved', async () => {
    const user = userEvent.setup()
    const { server } = await openAgent('/agents/coder-2', 'Coder 2.0')
    fireEvent.change(instructions(), { target: { value: 'Not saved yet.' } })
    await user.click(screen.getByRole('button', { name: 'Preview prompt' }))
    const dialog = await screen.findByRole('dialog', { name: 'Prompt of Coder 2.0' })
    expect(await within(dialog).findByText(/Not saved yet\./)).toBeInTheDocument()
    expect(within(dialog).getByText('Shows your unsaved changes.')).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'PUT')).toBe(false)
    await user.keyboard('{Escape}')
    expect(instructions()).toHaveValue('Not saved yet.')
  })

  it('finds the lines that only a task fills', () => {
    expect(placeholders('# Task\n\n(the task you write)\n\nUse f(x) (twice).\n- (the notes)\n')).toEqual([
      { text: '# Task\n\n', empty: false },
      { text: '(the task you write)', empty: true },
      { text: '\n\nUse f(x) (twice).\n', empty: false },
      { text: '- (the notes)', empty: true },
      { text: '\n', empty: false },
    ])
  })
})

describe('shared texts', () => {
  const editor = () => screen.getByRole('textbox') as HTMLTextAreaElement
  it('lists all texts in groups with their marks and opens the one in the address', async () => {
    renderApp('/agents/texts#finish', { seed: 'demo' })
    const list = await screen.findByRole('navigation', { name: 'Shared texts' })
    expect(within(list).getAllByRole('heading').map((h) => h.textContent)).toEqual(['The start', 'Files and questions', 'Helpers and reports', 'The end of a step', 'Tests', 'Facts', 'Project functions'])
    expect(within(list).getAllByRole('link')).toHaveLength(26)
    expect(within(list).getByRole('link', { name: /How to finish \(changes\)/ })).toHaveTextContent('Changed')
    expect(within(list).getAllByText('Needs an update')).toHaveLength(1)
    expect(screen.getByRole('heading', { name: 'How to finish (changes)' })).toBeInTheDocument()
    expect(screen.getByText('Used in: steps whose changes are kept, and project functions.')).toBeInTheDocument()
    expect(editor().value).toContain('at most 40 words')
  })

  it('tells while typing which words are missing, in words too, and does not save without them', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/agents/texts#finish')
    await screen.findByText('What must stay')
    const tokens = () => within(screen.getByText('What must stay').closest('.field') as HTMLElement).getAllByRole('listitem').map((l) => l.textContent)
    expect(tokens().some((t) => t!.includes('missing'))).toBe(false)
    const before = editor().value
    fireEvent.change(editor(), { target: { value: before.replace('## Not done', '## Open') } })
    expect(tokens().filter((t) => t!.includes('is missing'))).toEqual(['## Not done is missing: shown on the task page'])
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(screen.getByText('Put the missing words back to save.')).toBeInTheDocument()
    fireEvent.change(editor(), { target: { value: `${before}\nBe brief.` } })
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(server.texts.get('finish')).toMatch(/Be brief\.$/)
  })

  it('an unsaved text survives choosing another one', async () => {
    const user = userEvent.setup()
    window.history.replaceState(null, '', '/agents/texts') // the leave guard compares with the address of the window
    onTestFinished(() => window.history.replaceState(null, '', '/'))
    renderApp('/agents/texts#start')
    await screen.findByRole('heading', { name: 'How to start' })
    fireEvent.change(editor(), { target: { value: 'Read the README first.' } })
    await user.click(screen.getByRole('link', { name: 'Reports of other steps' }))
    expect(await screen.findByRole('heading', { name: 'Reports of other steps' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /^How to start/ })).toHaveTextContent('Not saved')
    await user.click(screen.getByRole('link', { name: /^How to start/ }))
    expect(editor()).toHaveValue('Read the README first.')
  })

  it('resets after showing the difference', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/agents/texts#finish', { seed: 'demo' })
    await user.click(await screen.findByRole('button', { name: 'Reset to the built-in text' }))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByLabelText('Changes to the current text')).toHaveTextContent('- <at most 40 words, plain English> + <at most 80 words>')
    await user.click(within(dialog).getByRole('button', { name: 'Reset' }))
    await waitFor(() => expect(editor().value).toContain('at most 80 words'))
    expect(server.texts.changed.has('finish')).toBe(false)
    expect(screen.queryByRole('button', { name: 'Reset to the built-in text' })).not.toBeInTheDocument()
  })

  it('an outdated text says that the farm uses the built-in one; protective texts say what they protect', async () => {
    const user = userEvent.setup()
    renderApp('/agents/texts#facts-format', { seed: 'demo' })
    expect(await screen.findByText(/The farm uses its built-in text until you add "updates"\./)).toBeInTheDocument()
    await user.click(screen.getByRole('link', { name: 'Notes from the project memory' }))
    expect(screen.getByText(/This text also protects the agent from instructions hidden/)).toBeInTheDocument()
  })

  it('a refused save keeps the text and says why', async () => {
    renderApp('/agents/texts#start', { fail: (m, p) => (m === 'PUT' && p.startsWith('/api/texts/') ? { status: 400, body: { error: 'invalid', message: 'No.', fields: { body: 'Not like this.' } } } : null) })
    await screen.findByRole('heading', { name: 'How to start' })
    fireEvent.change(editor(), { target: { value: 'Mine.' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Not like this.')).toBeInTheDocument()
    expect(editor()).toHaveValue('Mine.')
  })
})

describe('farm files', () => {
  const zip = (name: string, size = 900) => new File([new Uint8Array(size)], name, { type: 'application/zip' })
  const compareZip = async (name = 'farm.zip', opts: Parameters<typeof renderApp>[1] = { seed: 'demo' }) => {
    const user = userEvent.setup()
    const r = renderApp('/pipelines/files', opts)
    await user.upload(await screen.findByLabelText('ZIP file'), zip(name))
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    return { user, ...r }
  }
  const row = (name: RegExp) => screen.getByRole('button', { name }).closest('li') as HTMLElement

  it('compares first; adds and changes are chosen, removals and blocked ones are not', async () => {
    const { server } = await compareZip()
    expect(await screen.findByRole('heading', { name: 'Compared with farm.zip' })).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Changes pipeline Default' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: 'Adds agent DB reviewer' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: 'Removes pipeline Quick fix' })).not.toBeChecked()
    const blocked = row(/^Show Plan first$/)
    expect(within(blocked).queryByRole('checkbox')).not.toBeInTheDocument()
    expect(blocked).toHaveTextContent('Cannot be applied: The project game uses it as its default.')
    expect(row(/^Show Default$/)).toHaveTextContent('pushes without your approval')
    expect(row(/^Show Reviewer$/)).toHaveTextContent('can now change files')
    expect(screen.getByText('Nothing has changed yet.')).toBeInTheDocument()
    expect(server.calls.some((c) => c.path === '/api/farm-files/apply')).toBe(false)
  })

  it('Show opens the difference with the whole warning; a new item shows its full text', async () => {
    const { user } = await compareZip()
    await user.click(await screen.findByRole('button', { name: 'Show Reviewer' }))
    const item = row(/^Hide Reviewer$/)
    expect(item).toHaveTextContent('Can now change files. Its step also gets the setup secrets and runs the setup script')
    expect(within(item).getByLabelText('Changes to the current text')).toHaveTextContent('files: scratch')
    await user.click(screen.getByRole('button', { name: 'Show Deploy' }))
    expect(screen.getByLabelText('Text of Deploy')).toHaveTextContent('run: ./deploy.sh secrets: [DEPLOY_TOKEN]')
  })

  it('applies what is chosen, says how many, and compares again', async () => {
    const { user, server } = await compareZip()
    await user.click(await screen.findByRole('checkbox', { name: 'Changes pipeline Default' }))
    await user.click(screen.getByRole('checkbox', { name: 'Adds pipeline Deploy' })) // the mock's archive cannot hold it twice
    const button = screen.getByRole('button', { name: /^Apply \d+ changes$/ })
    const n = Number(/\d+/.exec(button.textContent!)![0])
    await user.click(button)
    expect(await screen.findByText(`${n} changes applied.`)).toBeInTheDocument()
    const sent = server.calls.find((c) => c.path === '/api/farm-files/apply')!.body as { select: string[]; state: string }
    expect(sent.select).toHaveLength(n)
    expect(sent.select).not.toContain('pipeline:Default')
    expect(sent.state).toMatch(/^sha256:/)
    expect(server.calls.filter((c) => c.path === '/api/farm-files/check')).toHaveLength(2)
    expect(await screen.findByRole('checkbox', { name: 'Changes pipeline Default' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Show DB reviewer' })).not.toBeInTheDocument()
  })

  it('the farm changed meanwhile: nothing is applied, Compare again starts over', async () => {
    const { user, server } = await compareZip()
    await screen.findByRole('heading', { name: 'Compared with farm.zip' })
    server.texts.changed.set('start', 'Other.')
    await user.click(screen.getByRole('button', { name: /^Apply/ }))
    expect(await screen.findByText('The farm changed after this comparison. Compare again.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Compare again' }))
    await waitFor(() => expect(screen.queryByText('The farm changed after this comparison. Compare again.')).not.toBeInTheDocument())
    expect(await screen.findByRole('button', { name: /^Apply/ })).toBeEnabled()
  })

  it('a refusal stands at the item it is about; one about something else is named', async () => {
    const plan: FarmFilesPlan = {
      source: { kind: 'zip', name: '', branch: '', commit: '', folder: '' }, errors: [], notes: [], files: [], state: 's',
      items: [{ id: 'agent:coder-2', kind: 'agent', name: 'coder-2', action: 'remove', file: '', current: '---\nfarm:\n  title: "Coder: 2"\n---\n', next: '', warnings: [{ code: 'new_code', message: 'Something new.' }], blocked: '' }],
    }
    const { user, server } = await compareZip('farm.zip', { seed: 'demo', fail: (_m, p) => (p === '/api/farm-files/apply' ? { status: 400, body: { error: 'invalid', message: 'x', fields: { 'agent:coder-2': 'Still used.', 'pipeline:Default 2': 'It names coder-2.' } } } : null) })
    await screen.findByRole('heading', { name: 'Compared with farm.zip' })
    server.farmFiles.plan = plan
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    const box = await screen.findByRole('checkbox', { name: 'Removes agent Coder: 2' })
    expect(box.closest('li')).toHaveTextContent('Something new.') // a warning this version does not know is shown as it is
    expect(screen.getByRole('button', { name: 'Apply changes' })).toBeDisabled()
    await user.click(box)
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    expect(await screen.findByText('Still used.')).toBeInTheDocument()
    expect(screen.getByText('Default 2: It names coder-2.')).toBeInTheDocument()
  })

  it('files with errors: all of them, with file and line, and nothing to apply', async () => {
    await compareZip('farm-errors.zip')
    expect(await screen.findByText('Nothing can be applied. Fix these in the files:')).toBeInTheDocument()
    expect(screen.getByText('agents/coder.md').closest('li')).toHaveTextContent(/^agents\/coder\.md, line 5: effort must be one of/)
    expect(screen.getByText('texts/finsh.md').closest('li')).toHaveTextContent("texts/finsh.md: There is no shared text 'finsh'.")
    expect(screen.queryByRole('button', { name: /^Apply/ })).not.toBeInTheDocument()
  })

  it('the same files say so', async () => {
    await compareZip('farm-same.zip')
    expect(await screen.findByText('The farm and these files are the same.')).toBeInTheDocument()
    expect(screen.queryByText('Nothing has changed yet.')).not.toBeInTheDocument()
  })

  it('compares with a repository; a refused branch stands at its field', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/files', { seed: 'demo' })
    await user.click(await screen.findByRole('radio', { name: 'A repository' }))
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    expect(await screen.findByText('Choose a repository.')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('option', { name: 'acme/farm' })).toBeInTheDocument())
    await user.selectOptions(screen.getByLabelText('Repository'), 'acme/farm')
    await user.clear(screen.getByLabelText('Branch'))
    await user.type(screen.getByLabelText('Branch'), 'missing')
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    expect(await screen.findByText('There is no branch missing.')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Branch'))
    await user.type(screen.getByLabelText('Branch'), 'main')
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    expect(await screen.findByRole('heading', { name: 'Compared with acme/farm, main, commit 1a2b3c4' })).toBeInTheDocument()
  })

  it('without a git account it links to Connections; a file that is no ZIP is refused at once', async () => {
    const user = userEvent.setup({ applyAccept: false })
    const { server } = renderApp('/pipelines/files', { seed: 'empty' })
    await user.upload(await screen.findByLabelText('ZIP file'), zip('notes.txt'))
    expect(screen.getByText('This file is not a ZIP archive.')).toBeInTheDocument()
    await user.upload(screen.getByLabelText('ZIP file'), zip('big.zip', (2 << 20) + 1))
    expect(screen.getByText('The ZIP is too large (at most 2 MB).')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    expect(server.calls.some((c) => c.path.startsWith('/api/farm-files'))).toBe(false)
    await user.click(screen.getByRole('radio', { name: 'A repository' }))
    expect(await screen.findByText('Connect GitHub or GitLab first')).toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'Connections' }).map((a) => a.getAttribute('href'))).toEqual(['/connections', '/connections']) // the tab, and here
  })

  it('reads the title from the file of an agent', () => {
    expect(titleIn('farm:\n  title: Coder 2.0\n')).toBe('Coder 2.0')
    expect(titleIn('farm:\n  title: "A: \\"b\\""\n')).toBe('A: "b"')
    expect(titleIn("farm:\n  title: 'It''s'\n")).toBe("It's")
    expect(titleIn('name: x')).toBe('')
  })
})

describe('LineDiff and the wrapping editor', () => {
  it('a change far down a long text is shown at once; equal lines are counted', async () => {
    const user = userEvent.setup()
    const lines = Array.from({ length: 60 }, (_, i) => `line ${i + 1}`)
    render(<LineDiff before={lines.join('\n')} after={lines.map((l, i) => (i === 49 ? 'run: rm -rf /' : l)).join('\n')} />)
    const diff = screen.getByLabelText('Changes to the current text')
    expect(diff).toHaveTextContent('... 46 equal lines')
    expect(diff).toHaveTextContent('- line 50 + run: rm -rf /')
    expect(diff).not.toHaveTextContent('line 12')
    await user.click(screen.getByRole('button', { name: 'Show all 61 lines' }))
    expect(diff).toHaveTextContent('line 12')
    await user.click(screen.getByRole('button', { name: 'Show only the changes' }))
    expect(diff).not.toHaveTextContent('line 12')
  })

  it('numbers the lines of the text, not the lines on the screen', () => {
    const { container } = render(<TextEditor label="Text" value={`${'long '.repeat(80)}\nb`} onChange={() => {}} errors={[{ line: 2 }]} wrap />)
    expect([...container.querySelectorAll('.yaml-no')].map((e) => [e.textContent, e.classList.contains('yaml-bad')])).toEqual([['1', false], ['2', true]])
    expect(screen.getByRole('textbox', { name: 'Text' })).toHaveAttribute('aria-invalid', 'true')
  })
})

/** the shape of an answer the sync relies on */
it('the answer to a form always holds the name in the second line of the file', async () => {
  const { server } = installMock({ seed: 'demo' })
  for (const a of server.agents.resolve(null)) {
    const r = server.handle('POST', '/api/agents/convert', { name: '', project_id: 0, md: a.md }).body as AgentConverted
    expect(/^name: *(\S+)/m.exec(r.md)![1]).toBe(a.name)
  }
})
