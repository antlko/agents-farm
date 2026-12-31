import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'
import type { Project } from '../api/types'

const description = () => screen.findByLabelText('What should be done, and why?')

describe('New task: the project first', () => {
  it('with several projects shows only the choice, and choosing one shows the form', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new')
    const list = await screen.findByRole('list', { name: 'Projects' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(3)
    expect(within(list).getByRole('button', { name: /payments.*2 repositories/ })).toBeInTheDocument()
    expect(within(list).getByRole('button', { name: /game.*1 repository/ })).toBeInTheDocument()
    expect(screen.queryByLabelText('What should be done, and why?')).not.toBeInTheDocument()
    expect(screen.queryByRole('searchbox')).not.toBeInTheDocument() // at most 8 projects: no search
    expect(screen.getByRole('link', { name: 'New project' })).toHaveAttribute('href', '/projects/new')
    await user.click(within(list).getByRole('button', { name: /game/ }))
    await description()
    expect(screen.getByLabelText('Project')).toHaveDisplayValue('game')
    expect(screen.queryByRole('list', { name: 'Projects' })).not.toBeInTheDocument()
  })

  it('with exactly one project goes straight to the form', async () => {
    const { server } = renderApp('/tasks/new')
    server.projects.splice(1)
    await description()
    expect(screen.getByLabelText('Project')).toHaveDisplayValue('payments')
  })

  it('with no project asks to create one', async () => {
    renderApp('/tasks/new', { seed: 'empty' })
    expect(await screen.findByText('Create a project first')).toBeInTheDocument()
  })

  it('offers a search box with more than 8 projects, and filters by name', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new')
    const base = server.projects[0]!
    for (let i = 0; i < 7; i++) server.projects.push({ ...base, id: 20 + i, name: `service-${i}` } as Project)
    const search = await screen.findByRole('searchbox', { name: 'Find in 10 projects' })
    await user.type(search, 'service-3')
    expect(within(screen.getByRole('list', { name: 'Projects' })).getAllByRole('listitem')).toHaveLength(1)
    await user.clear(search)
    await user.type(search, 'nothing like this')
    expect(screen.getByText('No project matches.')).toBeInTheDocument()
  })

  it('opens the form at once for a link with ?project=, and shows the choice for an unknown id', async () => {
    renderApp('/tasks/new?project=2')
    await description()
    expect(screen.getByLabelText('Project')).toHaveDisplayValue('game')
  })

  it('an unknown project in the address shows the choice', async () => {
    renderApp('/tasks/new?project=99')
    expect(await screen.findByRole('list', { name: 'Projects' })).toBeInTheDocument()
  })

  it('the project select keeps the text and moves the repository and the pipeline to the project', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    await user.type(await description(), 'Fix the pause menu')
    await user.selectOptions(screen.getByLabelText('Project'), 'game')
    expect(screen.getByLabelText('What should be done, and why?')).toHaveValue('Fix the pause menu')
    expect(await screen.findByRole('radio', { name: /pause-menu/ })).toBeChecked()
  })
})

describe('New task from another task', () => {
  it('fills in everything the first task had, and links to it', async () => {
    renderApp('/tasks/new?from=146')
    const text = await description()
    expect(text).toHaveValue('Import the whole customer archive.\n\nPlease keep the change small and add a test.')
    expect(screen.getByLabelText('Done when (optional)')).toHaveValue('The new test passes')
    expect(screen.getByLabelText('Project')).toHaveDisplayValue('payments')
    expect(screen.getByRole('radio', { name: /payments-api/ })).toBeChecked()
    expect(screen.getByLabelText('Branch to start from')).toHaveValue('main')
    expect(screen.getByLabelText('Pipeline')).toHaveDisplayValue('Default')
    expect(screen.getByLabelText('Time limit')).toHaveDisplayValue('2 hours')
    expect(screen.getByRole('link', { name: 'task #146' })).toHaveAttribute('href', '/tasks/146')
  })

  it('appends the messages of earlier retries, and the pipeline of the task is used when no saved one has its name', async () => {
    const { server } = renderApp('/tasks/new?from=144')
    server.task(144)!.pipeline_name = 'Made by hand'
    server.task(144)!.pipeline = { ...server.task(144)!.pipeline, name: 'Made by hand' }
    const text = await description()
    expect(text).toHaveValue('Cache the exchange rates.\n\nPlease keep the change small and add a test.\n\nAlso cover the case where the rates service is down.')
    const select = screen.getByLabelText('Pipeline')
    expect(select).toHaveDisplayValue('Made by hand (of task #144)')
  })

  it('a repository that is gone falls back to the first one and says so; a worker that is not allowed falls back quietly', async () => {
    const { server } = renderApp('/tasks/new?from=146')
    const t = server.task(146)!
    t.repository = { ...t.repository, id: 999 }
    t.worker_pin = { id: 999, name: 'removed-worker' }
    await description()
    expect(await screen.findByText(/The repository of task #146 is not in this project any more/)).toBeInTheDocument()
    expect(screen.getByRole('radio', { name: /payments-api/ })).toBeChecked()
    expect(screen.getByLabelText('Worker')).toHaveDisplayValue('Any suitable worker')
  })

  it('takes over the worker, what to do when it disappears, the time limit and the facts box', async () => {
    const { server } = renderApp('/tasks/new?from=146')
    const t = server.task(146)!
    t.worker_pin = { id: 1, name: server.workers.find((w) => w.id === 1)!.name }
    t.on_node_lost = 'wait'
    t.time_limit_s = 28800
    t.suggest_facts = false
    await description()
    expect(await screen.findByLabelText('Worker')).toHaveValue('1')
    expect(screen.getByLabelText('If the worker disappears')).toHaveValue('wait')
    expect(screen.getByLabelText('Time limit')).toHaveValue('28800')
    expect(screen.getByRole('checkbox', { name: 'Suggest facts for project memory' })).not.toBeChecked()
  })

  it('does not ask before a link is followed until the person edits the form', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => false)
    vi.stubGlobal('confirm', confirm)
    renderApp('/tasks/new?from=146')
    await description()
    await user.click(within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'Projects' }))
    expect(confirm).not.toHaveBeenCalled()
    vi.unstubAllGlobals()
  })

  it('asks once the person edits a form that was filled in', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => false)
    vi.stubGlobal('confirm', confirm)
    renderApp('/tasks/new?from=146')
    await user.type(await description(), ' More.')
    await user.click(within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'Agents' }))
    await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1))
    vi.unstubAllGlobals()
  })

  it('creates the task from the filled form', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?from=146')
    await description()
    await screen.findByText('Starts right away')
    await user.click(within(screen.getByRole('complementary', { name: 'Task summary' })).getByRole('button', { name: 'Start task' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(true))
    const sent = server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')!.body as { project_id: number; time_limit_s: number; description: string; commit_author_id: number | null }
    expect(sent).toMatchObject({ project_id: 1, time_limit_s: 7200, commit_author_id: null })
    expect(sent.description).toContain('Import the whole customer archive')
  })
})
