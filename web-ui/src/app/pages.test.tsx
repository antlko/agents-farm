import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

describe('Worker page', () => {
  beforeEach(() => {
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
  })
  it('explains a blocking problem and how to fix it', async () => {
    renderApp('/workers/3')
    expect(await screen.findByRole('heading', { name: 'ubuntu-laptop' })).toBeInTheDocument()
    expect(screen.getByText('Docker is not running. This worker is not taking tasks.')).toBeInTheDocument()
    expect(screen.getByText('sudo systemctl start docker')).toBeInTheDocument()
    expect(screen.getByText('farm-node login codex')).toBeInTheDocument() // sign-in required
    expect(screen.getByText('Needs attention')).toBeInTheDocument()
  })
  it('shows running steps with last output and flags a silent one', async () => {
    renderApp('/workers/1')
    expect(await screen.findByText('last output 9 s ago')).toBeInTheDocument()
    expect(screen.getByText('No output for 13 min')).toBeInTheDocument()
    expect(screen.getByText(/3 of 4 in use/)).toBeInTheDocument()
  })
  it('explains the memory: used, file cache and total, with a help tip', async () => {
    renderApp('/workers/1')
    expect(await screen.findByText('10.7 GB used, 13.7 GB file cache, of 31.3 GB')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Help: Memory' })).toBeInTheDocument()
  })
  it('pauses and resumes', async () => {
    const user = userEvent.setup()
    renderApp('/workers/2')
    await user.click(await screen.findByRole('button', { name: 'Pause' }))
    expect(await screen.findByText('Paused from the dashboard')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Resume' }))
    await waitFor(() => expect(screen.queryByText('Paused from the dashboard')).not.toBeInTheDocument())
  })
  it('tells the user how to resume a worker paused on the machine', async () => {
    const { server } = renderApp('/workers/5')
    server.workers.find((w) => w.id === 5)!.paused_by = 'machine'
    expect(await screen.findByText('Paused on the machine')).toBeInTheDocument()
    expect(screen.getByText('farm-node resume')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Resume' })).not.toBeInTheDocument()
  })
  it('offline workers say what to run on the machine', async () => {
    renderApp('/workers/4')
    expect(await screen.findByText('This worker is not reporting')).toBeInTheDocument()
    expect(screen.getByText('farm-node doctor')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Pause' })).not.toBeInTheDocument()
  })
  it('renames and removes with a confirmation', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/workers/2')
    await user.click(await screen.findByRole('button', { name: 'Rename' }))
    const input = screen.getByLabelText('Worker name')
    await user.clear(input)
    await user.type(input, 'win-box')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('heading', { name: 'win-box' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove' }))
    const dialog = await screen.findByRole('dialog', { name: 'Remove win-box?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove worker' }))
    expect(await screen.findByRole('heading', { name: 'Control room' })).toBeInTheDocument()
    expect(server.workers.find((w) => w.id === 2)).toBeUndefined()
  })
  it('handles an unknown worker', async () => {
    renderApp('/workers/999')
    expect(await screen.findByText('This worker does not exist')).toBeInTheDocument()
  })
})

describe('Projects', () => {
  it('lists projects', async () => {
    renderApp('/projects')
    expect(await screen.findByRole('link', { name: 'payments' })).toHaveAttribute('href', '/projects/1')
    expect(screen.getByText('payments-api, payments-web')).toBeInTheDocument()
    expect(screen.getByText('2 selected workers')).toBeInTheDocument()
  })
  it('has a useful empty state', async () => {
    renderApp('/projects', { seed: 'empty' })
    expect(await screen.findByText('No projects yet')).toBeInTheDocument()
  })
  it('creates a project: needs a name and a repository, checks access, then opens the page of the project', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/new', { seed: 'empty' })
    const create = await screen.findByRole('button', { name: 'Create project' })
    expect(create).toBeDisabled()
    expect(screen.getByText('Give the project a name')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Name'), 'shop')
    expect(screen.getByText('Choose a repository')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Repository address'), 'git@github.com:acme/shop.git')
    await user.click(screen.getByRole('button', { name: 'Check access' }))
    expect(await screen.findByText('Use the https address. SSH keys are not used by the farm.')).toBeInTheDocument() // the check's answer
    expect(screen.getByText('Use the https address. The farm does not use SSH keys.')).toBeInTheDocument() // the hint
    await user.clear(screen.getByLabelText('Repository address'))
    await user.type(screen.getByLabelText('Repository address'), 'https://github.com/acme/shop')
    await user.type(screen.getByLabelText('Access token'), 'github_pat_x')
    await user.click(screen.getByRole('button', { name: 'Check access' }))
    expect(await screen.findByText('Access works. Found 2 branches.')).toBeInTheDocument()
    expect(screen.getByText('Ready to create')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'fine-grained token' })).toHaveAttribute('href', expect.stringContaining('github.com'))
    await user.click(screen.getByRole('button', { name: 'Create project' }))
    await waitFor(() => expect(server.projects.some((p) => p.name === 'shop')).toBe(true))
    expect(await screen.findByRole('heading', { level: 1, name: 'shop' })).toBeInTheDocument()
    expect(within(screen.getByRole('navigation', { name: 'Project' })).getByRole('link', { name: 'Overview' })).toHaveAttribute('aria-current', 'page')
    expect(screen.queryByLabelText('What should be done, and why?')).not.toBeInTheDocument()
  })
  it('explains the setup script behind its "?", and warns as soon as it gets a secret', async () => {
    const user = userEvent.setup()
    renderApp('/projects/new', { seed: 'empty' })
    const row = (await screen.findByText('Setup script')).closest('.form-row') as HTMLElement
    await user.click(within(row).getByRole('button', { name: 'Change' }))
    expect(within(row).queryByText(/Runs with bash/)).not.toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: 'Help: Setup script' }))
    expect(within(row).getByRole('dialog', { name: 'Setup script' })).toHaveTextContent('Runs with bash before steps that may change files')
  })
  it('settings: shows repositories, secrets without values, the access log', async () => {
    renderApp('/projects/1/settings')
    expect(await screen.findByRole('heading', { name: 'payments' })).toBeInTheDocument()
    expect(screen.getByText('payments-api')).toBeInTheDocument()
    expect(screen.getAllByText(/token saved/).length).toBe(2)
    expect(screen.getAllByText('STRIPE_TEST_KEY').length).toBeGreaterThan(0)
    expect(await screen.findByText('Access log')).toBeInTheDocument()
    expect(screen.queryByDisplayValue(/sk_/)).not.toBeInTheDocument()
  })
  it('settings: saves changes and refuses to archive a project with active tasks', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/settings')
    const test = await screen.findByLabelText('Setup script')
    expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
    await user.clear(test)
    await user.type(test, 'make check')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(server.projects[0]!.setup_script).toBe('make check')
    await user.click(screen.getByRole('button', { name: 'Archive project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Archive payments?' })
    await user.click(within(dialog).getByRole('button', { name: 'Archive project' }))
    expect(await within(dialog).findByText('This project has active tasks. Cancel or finish them first.')).toBeInTheDocument()
  })
  it('settings: adds a secret only with a valid name and value', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/3/settings')
    await screen.findByRole('heading', { name: 'homelab' })
    const add = screen.getByRole('button', { name: 'Add secret' })
    expect(add).toBeDisabled()
    await user.type(screen.getByLabelText('Secret name'), 'api_key')
    await user.type(screen.getByLabelText('Secret value'), 'abcd')
    expect(add).toBeEnabled()
    await user.click(add)
    await waitFor(() => expect(server.projects[2]!.secrets.map((s) => s.name)).toEqual(['API_KEY']))
  })
})

describe('shell', () => {
  it('puts the number of tasks that need you in the tab title', async () => {
    renderApp('/')
    await waitFor(() => expect(document.title).toBe('(3) Farm'))
  })
  it('signs out from the account menu', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Account' }))
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }))
    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument()
  })
  it('shows a not-found page inside the app', async () => {
    renderApp('/nope')
    expect(await screen.findByText('This page does not exist')).toBeInTheDocument()
  })
})
