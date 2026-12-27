// The Agents pages, the page of one agent and the prompt preview, all against the mock API.
import { fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { cssText, renderApp } from '../test-utils'
import { installMock } from '../mock/install'
import { SEED_PLAN_SPEC } from '../mock/server'
import { usePromptPreview } from '../api/hooks'
import type { PromptPreviewRequest } from '../api/types'
import { sizeText } from '../components/PromptPreview'
import { TextEditor } from '../components/TextEditor'
import { tokenizeMd } from '../lib/yamlTokens'

function setup() {
  const installed = installMock()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrap = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <MemoryRouter>{children}</MemoryRouter>
    </QueryClientProvider>
  )
  return { ...installed, client, wrap }
}

describe('routes of the new pages', () => {
  it.each([
    ['/agents', 1, 'Agents'],
    ['/agents/reviewer', 1, 'Reviewer'],
    ['/projects/1/agents', 2, 'Components'],
    ['/projects/1/agents/coder', 2, 'Coder'],
  ])('%s shows a page with the heading %s', async (path, level, title) => {
    renderApp(path)
    expect(await screen.findByRole('heading', { level: level as number, name: title })).toBeInTheDocument()
  })
})

describe('prompt preview: hook and mock handler', () => {
  it('prompt preview: parts in order with their source, and the role text from the agents list', async () => {
    const { wrap } = setup()
    const req: PromptPreviewRequest = { project_id: 1, pipeline: SEED_PLAN_SPEC, step_id: 'review', draft: null }
    const { result } = renderHook(() => usePromptPreview(req), { wrapper: wrap })
    await waitFor(() => expect(result.current.data).toBeDefined())
    const sources = result.current.data!.parts.map((p) => p.source)
    expect(sources).toEqual(['farm', 'task', 'role', 'farm', 'farm', 'task', 'task', 'farm']) // no check runs before it, so there are no check results
    expect(result.current.data!.parts.find((p) => p.source === 'role')).toMatchObject({ title: 'Reviewer', link: '/agents/reviewer', fixed: false })
    expect(result.current.data).toMatchObject({ model: 'claude-sonnet-5-6', effort: 'high' })
    // every shared text is a part of its own with its own place to edit it
    expect(result.current.data!.parts.filter((p) => p.source === 'farm').map((p) => p.link)).toEqual(['start', 'files-read', 'reports-note', 'verdict-review'].map((k) => `/agents/texts#${k}`))
    expect(result.current.data!.parts.some((p) => p.source === 'memory')).toBe(false) // a reviewer gets no memory
    expect(result.current.data!.bytes).toBeGreaterThan(100)
  })
})

describe('Agents: every agent names its model', () => {
  it('the list shows the model and effort of each, whatever the workers report', async () => {
    const { server } = renderApp('/agents')
    for (const w of server.workers) for (const p of w.profiles) if (p.name === 'claude') p.model = 'claude-haiku-5-5'
    const list = await screen.findByRole('list', { name: 'Components' })
    await waitFor(() => expect([...list.querySelectorAll('.agent-model')].map((e) => e.textContent)).toEqual(['Opus 5.6, high', 'Sonnet 5.6, medium', 'Sonnet 5.6, high', 'Sonnet 5.6, medium', 'Sonnet 5.6, high']))
    expect(document.body).not.toHaveTextContent(/worker's default/i)
  })

  it('the page of an agent has a model for Claude and one for Codex', async () => {
    renderApp('/agents/coder')
    const claude = await screen.findByLabelText('Claude model')
    await waitFor(() => expect(claude).toHaveDisplayValue('Sonnet 5.6')) // the list of models has arrived
    expect(screen.getByLabelText('Claude effort')).toHaveDisplayValue('Medium')
    expect(screen.getByLabelText('Codex model')).toHaveDisplayValue('GPT-6.2 Sol')
    expect(screen.getByLabelText('Codex effort')).toHaveDisplayValue('Medium')
  })
})

describe('Styles of the agent pages', () => {
  it('a text that is only shown is not drawn like a field', () => {
    const rule = /\.program-text \{([^}]*)\}/.exec(cssText('agents'))![1]
    expect(rule).toContain('background: var(--bg-panel)')
    expect(rule).not.toContain('border:')
  })
})

describe('Agents page', () => {
  it('has two groups, a mark, the model with its version and effort, and the pipelines that use each', async () => {
    renderApp('/agents')
    expect(await screen.findByRole('heading', { level: 1, name: 'Agents' })).toBeInTheDocument()
    expect(screen.queryByText(/Changes count for steps/)).not.toBeInTheDocument() // explanations are in the tips
    expect(screen.getByRole('button', { name: 'Help: Agents' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Shared texts' })).toHaveAttribute('href', '/agents/texts')
    expect(screen.getByRole('link', { name: 'Files' })).toHaveAttribute('href', '/pipelines/files')
    expect(await screen.findByRole('link', { name: 'New component' })).toHaveAttribute('href', '/agents/new?kind=component')
    const main = await screen.findByRole('list', { name: 'Components' })
    expect(within(main).getAllByRole('listitem').map((li) => li.querySelector('.strong')?.textContent)).toEqual(['Planner', 'Coder', 'Reviewer', 'Tester', 'Analyst'])
    expect(within(main).getAllByText('Built in')).toHaveLength(5)
    expect(within(main).getByText('Opus 5.6, high')).toBeInTheDocument() // the Planner
    const helpers = screen.getByRole('list', { name: 'Helpers' })
    expect(within(helpers).getByText('Haiku 5.5, medium')).toBeInTheDocument()
    expect(within(helpers).getByText('Opus 5.6, high')).toBeInTheDocument()
    expect(within(helpers).getAllByText(/^Used in: /).length).toBeGreaterThan(0)
    expect(within(main).getByRole('link', { name: /Reviewer/ })).toHaveAttribute('href', '/agents/reviewer')
  })

  it('adds a helper on a page of its own with its checks, then opens it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/agents')
    await user.click(await screen.findByRole('link', { name: 'New helper' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'New helper' })).toBeInTheDocument()
    expect(screen.queryByText('Write the instructions.')).not.toBeInTheDocument() // nothing is wrong before you begin
    await user.type(screen.getByLabelText('Title'), 'Planner')
    expect(screen.getByLabelText('Name')).toHaveValue('planner') // follows the title until it is typed
    await user.click(screen.getByRole('button', { name: 'Add helper' }))
    expect(await screen.findByText('There is already an agent named planner. Choose another name.')).toBeInTheDocument()
    expect(screen.getByText('Say in one sentence when to call this helper.')).toBeInTheDocument()
    expect(screen.getByText('Write the instructions.')).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'PUT')).toBe(false)
    await user.clear(screen.getByLabelText('Name'))
    await user.type(screen.getByLabelText('Name'), 'db-expert')
    await user.clear(screen.getByLabelText('Title'))
    await user.type(screen.getByLabelText('Title'), 'DB expert')
    expect(screen.getByLabelText('Name')).toHaveValue('db-expert')
    await user.type(screen.getByLabelText('When should it be called?'), 'For questions about the schema.')
    await user.type(screen.getByLabelText('Instructions'), 'Answer from the migrations.')
    await user.click(screen.getByRole('button', { name: 'Add helper' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'DB expert' })).toBeInTheDocument()
    const put = server.calls.find((c) => c.method === 'PUT' && c.path === '/api/agents/db-expert')!
    expect(put.body).toMatchObject({ title: 'DB expert', kind: 'helper', tools: [], instructions: 'Answer from the migrations.' })
    expect(screen.getByText('Added by you')).toBeInTheDocument()
    expect(screen.queryByText('This agent does not exist')).not.toBeInTheDocument()
  })
})

describe('Agent page', () => {
  it('a component shows what it may do as settings, its instructions, and links to what the farm adds', async () => {
    renderApp('/agents/reviewer')
    expect(await screen.findByRole('heading', { level: 1, name: 'Reviewer' })).toBeInTheDocument()
    const may = screen.getByRole('group', { name: 'What it may do' })
    expect(within(may).getByText('Reviewer: ends with ok or changes')).toBeInTheDocument()
    expect(within(may).queryByRole('combobox', { name: 'Works as' })).not.toBeInTheDocument() // fixed, so no field
    expect(within(may).getByLabelText('Files')).toHaveDisplayValue('Cannot change files')
    expect(within(may).getAllByRole('checkbox').filter((c) => (c as HTMLInputElement).checked).map((c) => c.closest('label')!.textContent)).toEqual(['Project rules', 'Reports of earlier steps', 'The changes', 'Check results'])
    expect(within(may).getByText('Never asks')).toBeInTheDocument()
    expect(within(may).getByText(/^Where a pipeline puts it\. Used in: Default/)).toBeInTheDocument()
    expect((screen.getByLabelText('Instructions') as HTMLTextAreaElement).value).toContain('You are the reviewer')
    expect(screen.queryByText(/May use only/)).not.toBeInTheDocument() // a component has no tool list
    const added = await screen.findByRole('list', { name: 'Texts the farm adds' })
    await waitFor(() => expect(within(added).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['start', 'reports-note', 'files-read', 'verdict-review'].map((k) => `/agents/texts#${k}`)))
  })

  it('editing a component changes the mark, saves, and "Reset to built-in" goes back after a confirmation', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/agents/coder')
    await screen.findByRole('heading', { level: 1, name: 'Coder' })
    expect(screen.queryByRole('button', { name: 'Reset to built-in' })).not.toBeInTheDocument()
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await user.type(screen.getByLabelText('Instructions'), ' Also write tests.')
    expect(save).toBeEnabled()
    await user.selectOptions(screen.getByLabelText('Claude model'), 'Opus 5.6')
    await user.click(save)
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    const put = server.calls.find((c) => c.method === 'PUT' && c.path === '/api/agents/coder')!
    expect(put.body).toMatchObject({ model: 'claude-opus-5-6', codex_model: 'gpt-6.2-sol', kind: 'component', step_type: 'agent', files: 'keep', tools: [] })
    expect((put.body as { instructions: string }).instructions).toMatch(/Also write tests\.$/)
    expect(await screen.findByText('Changed')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Reset to built-in' }))
    expect(screen.getByRole('dialog')).toHaveTextContent('Your changes are lost: Claude model, instructions.')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Reset to built-in' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Reset to built-in' })).not.toBeInTheDocument())
    expect((screen.getByLabelText('Instructions') as HTMLTextAreaElement).value).not.toContain('Also write tests')
  })

  it('a helper in use cannot be deleted and the page says which pipelines use it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/agents/db-expert') // the page asks after this line: the helper exists by then
    server.agents.set(null, 'db-expert', { title: 'DB expert', description: 'Schema questions', instructions: 'Answer.' })
    server.pipelines[0]!.spec.steps[0]!.subagents.push('db-expert')
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }))
    expect(await within(screen.getByRole('dialog')).findByText(/is used by the pipeline Default/)).toBeInTheDocument()
  })

  it('in a project the first save makes the project\'s version; "Reset to the farm\'s version" undoes it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/agents/coder')
    expect(await screen.findByRole('heading', { level: 2, name: 'Coder' })).toBeInTheDocument()
    expect(screen.getByLabelText('Instructions')).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Change for this project' })).not.toBeInTheDocument()
    expect(screen.getByText('Same as the farm')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Instructions'), ' For payments only.')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'PUT' && c.path === '/api/projects/1/agents/coder')).toBe(true)
    expect(server.calls.some((c) => c.method === 'PUT' && c.path === '/api/agents/coder')).toBe(false)
    expect(await screen.findByText('Changed for this project')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: "Reset to the farm's version" }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: "Reset to the farm's version" }))
    await waitFor(() => expect(screen.queryByRole('button', { name: "Reset to the farm's version" })).not.toBeInTheDocument())
    expect((screen.getByLabelText('Instructions') as HTMLTextAreaElement).value).not.toContain('For payments only')
  })

  it('says so for an agent that does not exist', async () => {
    renderApp('/agents/nobody')
    expect(await screen.findByText('This agent does not exist')).toBeInTheDocument()
  })
})

describe('the size of a prompt', () => {
  it('is told in bytes, then KB', () => {
    expect(sizeText(512)).toBe('512 bytes')
    expect(sizeText(5120)).toBe('5.0 KB')
  })
})

describe('TextEditor', () => {
  const MD = '---\nname: coder-2 # c\nfarm:\n  files: keep\n---\n\nname: not a key\n'

  it('colours the header of an agent file as YAML and leaves its text plain; the lines join back to the source', () => {
    const t = tokenizeMd(MD)
    expect(t).toHaveLength(MD.split('\n').length)
    expect(t[1]!.map((x) => x.kind)).toEqual(['key', 'punct', 'plain', 'string', 'plain', 'comment'])
    expect(t[6]!.map((x) => x.kind)).toEqual(['block'])
    for (const src of [MD, '---\nname: x\n', 'no header', '---\n---\nx', '']) expect(tokenizeMd(src).map((l) => l.map((x) => x.text).join('')).join('\n')).toBe(src)
  })

  it('is a text field with a name of its own; lines with an error have a red number', () => {
    const onChange = vi.fn()
    const { container } = render(<TextEditor label="File of Coder 2.0" value={MD} onChange={onChange} tokenize={tokenizeMd} errors={[{ line: 2 }, { line: 0 }]} />)
    const field = screen.getByRole('textbox', { name: 'File of Coder 2.0' })
    expect(field).toHaveValue(MD)
    expect(field).toHaveAttribute('aria-invalid', 'true')
    expect([...container.querySelectorAll('.yaml-bad')].map((e) => e.textContent)).toEqual(['2'])
    fireEvent.change(field, { target: { value: 'x' } })
    expect(onChange).toHaveBeenCalledWith('x')
    fireEvent.keyUp(field) // without parts to choose the cursor means nothing
  })

  it('can be read-only', () => {
    render(<TextEditor label="What Claude Code receives" value="{}" onChange={() => {}} readOnly />)
    expect(screen.getByRole('textbox')).toHaveAttribute('readonly')
  })
})
