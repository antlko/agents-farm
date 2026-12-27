import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

const panel = () => within(screen.getByRole('complementary', { name: 'Task summary' }))

describe('New task', () => {
  it('walks through the side-panel states', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new')
    expect(await screen.findByText('Describe the task')).toBeInTheDocument()
    expect(panel().getByRole('button', { name: 'Start task' })).toBeDisabled()
    await user.type(screen.getByLabelText('What should be done, and why?'), 'Fix the login redirect')
    expect(await screen.findByText('Starts right away')).toBeInTheDocument()
    expect(panel().getByText(/First step runs on/)).toBeInTheDocument()
    expect(panel().getByText('Workers for the first step')).toBeInTheDocument()
    expect(panel().getByText('Your part')).toBeInTheDocument()
    expect(panel().getByRole('button', { name: 'Start task' })).toBeEnabled()
  })

  it('None means no pipeline: the reason is shown and Create stays disabled until one is chosen', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    server.projects[0]!.default_pipeline_id = null
    expect(await screen.findByText('Choose a pipeline', { selector: '.side-title' })).toBeInTheDocument()
    expect(panel().getByText(/cannot be created until a pipeline is chosen/)).toBeInTheDocument()
    expect(panel().getByRole('button', { name: 'Start task' })).toBeDisabled()
    expect(screen.queryByRole('list', { name: 'Pipeline steps' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Pipeline')).toHaveDisplayValue('Choose a pipeline')
    await user.type(screen.getByLabelText('What should be done, and why?'), 'Anything')
    expect(panel().getByRole('button', { name: 'Start task' })).toBeDisabled()
    await user.selectOptions(screen.getByLabelText('Pipeline'), 'Quick fix')
    expect(await screen.findByRole('list', { name: 'Pipeline steps' })).toBeInTheDocument()
    expect(await screen.findByText('Starts right away')).toBeInTheDocument()
    expect(panel().getByRole('button', { name: 'Start task' })).toBeEnabled()
  })

  it('has no deferred controls', async () => { // round 2: project memory is built (the Suggest facts box), so it is no longer in this list
    renderApp('/tasks/new')
    await screen.findByText('Describe the task')
    for (const text of [/Attach files/i, /Visual test/i, /Save as new pipeline/i, /coming soon/i]) expect(screen.queryByText(text)).not.toBeInTheDocument()
  })

  it('creates the task and opens it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=2')
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Add a mute button')
    await screen.findByText('Starts right away')
    await user.click(panel().getByRole('button', { name: 'Start task' }))
    expect(await screen.findByRole('heading', { name: /Add a mute button/ })).toBeInTheDocument()
    const created = server.tasks[0]!
    expect(created.project.name).toBe('game')
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(true)
  })

  it('asks for a project first when there is none', async () => {
    renderApp('/tasks/new', { seed: 'empty' })
    expect(await screen.findByText('Create a project first')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'New project' })).toHaveAttribute('href', '/projects/new')
  })

  it('tells the user to connect a worker when none exists', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    server.workers = []
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'x')
    expect(await screen.findByText('No worker is connected, so the task would wait.')).toBeInTheDocument()
    await user.click(panel().getByRole('button', { name: 'Connect worker' }))
    expect(await screen.findByRole('dialog', { name: 'Connect worker' })).toBeInTheDocument()
  })
})
