import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'
import type { MockServer } from '../mock/server'
import type { GitAccount, GitRepo } from '../api/types'

const NOW = new Date().toISOString()
const account = (over: Partial<GitAccount> = {}): GitAccount => ({ id: 501, provider: 'github', base_url: 'https://github.com', name: 'acme-github', username: 'octo', checked_at: NOW, check_error: '', repositories: 0, ...over })
const REPOS: GitRepo[] = [
  { full_name: 'acme/payments', owner: 'acme', url: 'https://github.com/acme/payments', default_branch: 'main', private: true, can_push: true },
  { full_name: 'acme/web', owner: 'acme', url: 'https://github.com/acme/web', default_branch: 'develop', private: false, can_push: false },
  { full_name: 'zed/tools', owner: 'zed', url: 'https://github.com/zed/tools', default_branch: 'main', private: false, can_push: null },
]
function connect(server: MockServer, a: GitAccount = account()) {
  server.gitAccounts.push(a)
  server.gitRepos.set(a.id, REPOS)
}

describe('New project: choosing repositories from a git account (E1)', () => {
  it('lists repositories grouped by owner, with a note when the token cannot push, and creates the project without typing a URL', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/new', { seed: 'empty' })
    connect(server)
    await user.type(await screen.findByLabelText('Name'), 'shop')
    const group = await screen.findByRole('group', { name: 'acme' })
    expect(screen.getByRole('group', { name: 'zed' })).toBeInTheDocument()
    expect(within(group).getByText(/This token cannot push here/)).toBeInTheDocument()
    expect(screen.queryByLabelText('Repository address')).not.toBeInTheDocument() // the URL form is the second way
    expect(screen.getByRole('button', { name: 'Create project' })).toBeDisabled()
    await user.click(screen.getByRole('checkbox', { name: /payments/ }))
    await user.click(screen.getByRole('checkbox', { name: /tools/ }))
    expect(screen.getByText('Ready to create')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Create project' }))
    await waitFor(() => expect(server.projects).toHaveLength(1))
    expect(server.projects[0]!.repositories.map((r) => [r.url, r.git_account_id])).toEqual([
      ['https://github.com/acme/payments', 501],
      ['https://github.com/zed/tools', 501],
    ])
    expect(server.projects[0]!.repositories.every((r) => !r.has_token)).toBe(true)
  })

  it('searches and offers "Use a repository URL" as the second way', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/new', { seed: 'empty' })
    connect(server)
    await user.type(await screen.findByLabelText('Search repositories'), 'tools')
    expect(screen.queryByRole('checkbox', { name: /payments/ })).not.toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: /tools/ })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Use a repository URL' }))
    expect(screen.getByLabelText('Repository address')).toBeInTheDocument()
  })

  it('with no account, shows "Connect GitHub or GitLab" and the URL form together', async () => {
    renderApp('/projects/new', { seed: 'empty' })
    const link = await screen.findByRole('link', { name: 'Connect GitHub or GitLab' })
    expect(link).toHaveAttribute('href', '/connections')
    expect(screen.getByLabelText('Repository address')).toBeInTheDocument()
  })

  it('preselects Default as the pipeline, and None is a choice', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/new', { seed: 'empty' })
    await user.type(await screen.findByLabelText('Name'), 'one')
    await user.type(screen.getByLabelText('Repository address'), 'https://github.com/a/one')
    await user.click(screen.getByRole('button', { name: 'Create project' }))
    await waitFor(() => expect(server.projects).toHaveLength(1))
    expect(server.projects[0]!.default_pipeline_id).toBe(1)
  })

  it('creates a project with default pipeline None', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/new', { seed: 'empty' })
    await user.type(await screen.findByLabelText('Name'), 'two')
    await user.type(screen.getByLabelText('Repository address'), 'https://github.com/a/two')
    const row = screen.getByText('Limits').closest('.form-row') as HTMLElement
    await user.click(within(row).getByRole('button', { name: 'Change' }))
    const select = await screen.findByLabelText('Default pipeline')
    await waitFor(() => expect(select).toHaveDisplayValue('Default'))
    await user.selectOptions(select, 'None')
    await user.click(screen.getByRole('button', { name: 'Create project' }))
    await waitFor(() => expect(server.projects).toHaveLength(1))
    expect(server.projects[0]!.default_pipeline_id).toBeNull()
  })

  it('has one heading for the rules and no bare "None"', async () => {
    const user = userEvent.setup()
    renderApp('/projects/new', { seed: 'empty' })
    const title = await screen.findByRole('heading', { name: 'Rules' }) // the same word as on the Memory tab
    expect(screen.getAllByRole('heading', { name: 'Rules' })).toHaveLength(1)
    const row = title.closest('.form-row') as HTMLElement
    expect(within(row).queryByText('None')).not.toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: 'Change' }))
    expect(within(row).getAllByRole('heading')).toHaveLength(1)
    expect(within(row).getByLabelText('Project instructions')).toBeInTheDocument()
  })

  it('offers only the secrets that exist for the setup script', async () => {
    const user = userEvent.setup()
    renderApp('/projects/new', { seed: 'empty' })
    const secretsRow = (await screen.findByRole('heading', { name: 'Secrets' })).closest('.form-row') as HTMLElement
    await user.click(within(secretsRow).getByRole('button', { name: 'Change' }))
    await user.click(screen.getByRole('button', { name: 'Add secret' }))
    await user.type(screen.getByLabelText('Secret name'), 'npm_token')
    await user.type(screen.getByLabelText('Secret value'), 'abcd')
    const setupRow = screen.getByRole('heading', { name: 'Setup script' }).closest('.form-row') as HTMLElement
    await user.click(within(setupRow).getByRole('button', { name: 'Change' }))
    await user.click(within(setupRow).getByRole('checkbox', { name: 'NPM_TOKEN' }))
    expect(within(setupRow).getByRole('checkbox', { name: 'NPM_TOKEN' })).toBeChecked()
  })
})

describe('Project settings', () => {
  it('shows read and push access separately', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/settings')
    await user.click((await screen.findAllByRole('button', { name: 'Edit' }))[0]!)
    await user.type(screen.getByLabelText('Access token'), 'read-only')
    await user.click(screen.getByRole('button', { name: 'Check access' }))
    const list = await screen.findByRole('list', { name: 'Access' })
    expect(list).toHaveTextContent('Read access: Yes')
    expect(list).toHaveTextContent('Push access: No')
    expect(screen.getByText(/can read this repository but cannot push/)).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Access token'))
    await user.type(screen.getByLabelText('Access token'), 'unsure')
    await user.click(screen.getByRole('button', { name: 'Check access' }))
    await waitFor(() => expect(screen.getByRole('list', { name: 'Access' })).toHaveTextContent('Push access: Could not confirm'))
  })

  it('sends the saved repository to the access check, and warns that a new address drops the token', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/settings')
    await user.click((await screen.findAllByRole('button', { name: 'Edit' }))[0]!)
    await user.click(screen.getByRole('button', { name: 'Check access' }))
    await waitFor(() => expect(server.calls.some((c) => c.path === '/api/repositories/check')).toBe(true))
    expect(server.calls.find((c) => c.path === '/api/repositories/check')!.body).toMatchObject({ repository_id: 1, git_account_id: null, token: '' })
    expect(screen.queryByText('The address changed')).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Repository address'), '-2')
    expect(screen.getByText('The address changed')).toBeInTheDocument()
    expect(screen.getByText(/saved token and the account link are removed unless you set them again/)).toBeInTheDocument()
  })

  it('links a repository to an account', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/settings')
    connect(server)
    await user.click((await screen.findAllByRole('button', { name: 'Edit' }))[0]!)
    await user.selectOptions(await screen.findByLabelText('Git account'), 'acme-github (GitHub)')
    await user.click(screen.getByRole('button', { name: 'Save repository' }))
    await waitFor(() => expect(server.projects[0]!.repositories[0]!.git_account_id).toBe(501))
    expect(server.calls.find((c) => c.method === 'PATCH' && c.path === '/api/projects/1/repositories/1')!.body).toMatchObject({ git_account_id: 501 })
  })

  it('adds repositories from an account', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/3/settings')
    connect(server)
    await screen.findByRole('heading', { name: 'homelab' })
    await user.click(screen.getByRole('button', { name: 'Add repository' }))
    await user.click(await screen.findByRole('checkbox', { name: /payments/ }))
    await user.click(screen.getByRole('button', { name: 'Add repository' }))
    await waitFor(() => expect(server.projects[2]!.repositories.map((r) => r.git_account_id)).toEqual([null, 501]))
  })

  it('the rules are written on the Memory tab, not in the settings (round 2)', async () => {
    renderApp('/projects/1/settings')
    await screen.findByRole('heading', { name: 'payments' })
    expect(screen.queryByRole('heading', { name: 'Project instructions' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Project instructions')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Skills' })).not.toBeInTheDocument()
  })

  it('saves the setup script with the secrets it may use, and the text says the agent can read them', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/settings')
    await screen.findByRole('heading', { name: 'Setup script' })
    expect(screen.queryByText('The agent runs in the same container and can read these secrets.')).not.toBeInTheDocument()
    await user.click(screen.getByRole('checkbox', { name: 'STRIPE_TEST_KEY' }))
    expect(screen.getByText('The agent runs in the same container and can read these secrets.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(server.projects[0]!.setup_secrets).toEqual(['STRIPE_TEST_KEY']))
  })

  it('None clears the default pipeline', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/settings')
    await user.selectOptions(await screen.findByLabelText('Default pipeline'), 'None')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(server.projects[0]!.default_pipeline_id).toBeNull())
    expect(server.calls.find((c) => c.method === 'PATCH' && c.path === '/api/projects/1')!.body).toMatchObject({ default_pipeline_id: 0 })
  })
})

describe('Skills (G4)', () => {
  it('adds a skill by pasting, edits it, and deletes it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/skills')
    await screen.findByRole('heading', { name: 'Skills' })
    expect(screen.getByText('No skills yet.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Add a skill' }))
    await user.type(screen.getByLabelText('Skill name'), 'go-style')
    await user.type(screen.getByLabelText('Skill text'), 'description: How we write Go{enter}Prefer small functions.')
    await user.click(screen.getByRole('button', { name: 'Save skill' }))
    expect(await screen.findByText('How we write Go')).toBeInTheDocument()
    expect(server.skillBodies.get('1/go-style')!.body).toContain('Prefer small functions.')
    await user.click(screen.getByRole('button', { name: 'Edit go-style' }))
    const text = await screen.findByLabelText('Skill text')
    await waitFor(() => expect(text).toHaveValue('description: How we write Go\nPrefer small functions.'))
    await user.type(text, ' Add tests.')
    await user.click(screen.getByRole('button', { name: 'Save skill' }))
    await waitFor(() => expect(server.skillBodies.get('1/go-style')!.body).toContain('Add tests.'))
    await user.click(screen.getByRole('button', { name: 'Delete go-style' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete skill' }))
    await waitFor(() => expect(server.projects[0]!.skills).toHaveLength(0))
  })

  it('adds a skill by uploading one .md file, and refuses another kind', async () => {
    const user = userEvent.setup({ applyAccept: false })
    const { server } = renderApp('/projects/1/skills')
    await user.click(await screen.findByRole('button', { name: 'Add a skill' }))
    await user.upload(screen.getByLabelText('Upload a .md file'), new File(['---\ndescription: Review rules\n---\nBe kind.'], 'Review Rules.md', { type: 'text/markdown' }))
    await waitFor(() => expect(screen.getByLabelText('Skill name')).toHaveValue('review-rules'))
    expect(screen.getByLabelText('Skill text')).toHaveValue('---\ndescription: Review rules\n---\nBe kind.')
    await user.click(screen.getByRole('button', { name: 'Save skill' }))
    await waitFor(() => expect(server.projects[0]!.skills.map((s) => s.name)).toEqual(['review-rules']))
    await user.click(await screen.findByRole('button', { name: 'Add a skill' }))
    await user.upload(screen.getByLabelText('Upload a .md file'), new File(['x'], 'notes.txt', { type: 'text/plain' }))
    expect(await screen.findByText('Choose one .md file.')).toBeInTheDocument()
  })

  it('does not save a bad name', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/skills')
    await user.click(await screen.findByRole('button', { name: 'Add a skill' }))
    await user.type(screen.getByLabelText('Skill name'), 'Bad Name')
    await user.type(screen.getByLabelText('Skill text'), 'x')
    expect(screen.getByRole('button', { name: 'Save skill' })).toBeDisabled()
    expect(screen.getByText(/Start with a letter; use lowercase letters/)).toBeInTheDocument()
  })
})

describe('Git accounts page', () => {
  it('names the permissions and connects an account', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/git-accounts')
    expect(await screen.findByRole('heading', { name: 'Connect GitHub or GitLab' })).toBeInTheDocument()
    // round 2: the page is reached as Connections; /git-accounts redirects there
    expect(screen.getByRole('navigation', { name: 'Main' })).toHaveTextContent('Connections')
    expect(screen.getByText(/Contents/)).toBeInTheDocument()
    expect(screen.getByText(/Pull requests/)).toBeInTheDocument()
    expect(screen.getByText('Workflows')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Help: Access token' }))
    expect(screen.getByRole('dialog', { name: 'Access token' })).toHaveTextContent('covers one organisation')
    expect(screen.getByRole('link', { name: 'classic token' })).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'GitLab' }))
    expect(screen.getByText(/scope \(in GitLab/)).toBeInTheDocument()
    expect(screen.getByLabelText('GitLab address')).toHaveValue('https://gitlab.com')
    await user.click(screen.getByRole('radio', { name: 'GitHub' }))
    await user.type(screen.getByLabelText('Name'), 'work')
    await user.type(screen.getByLabelText('Access token'), 'bad')
    await user.click(screen.getByRole('button', { name: 'Check and connect' }))
    expect(await screen.findByText(/GitHub rejected the token/)).toBeInTheDocument()
    expect(server.gitAccounts).toHaveLength(0)
    await user.clear(screen.getByLabelText('Access token'))
    await user.type(screen.getByLabelText('Access token'), 'ghp_good')
    await user.click(screen.getByRole('button', { name: 'Check and connect' }))
    expect(await screen.findByText('Connected accounts')).toBeInTheDocument()
    expect(screen.getByText('work')).toBeInTheDocument()
    expect(server.gitAccounts[0]).toMatchObject({ provider: 'github', base_url: 'https://github.com', name: 'work' })
    expect(JSON.stringify(server.calls.filter((c) => c.method === 'GET'))).not.toContain('ghp_good')
    expect(screen.queryByDisplayValue('ghp_good')).not.toBeInTheDocument()
  })

  it('shows a token problem with Replace token, replaces it, and renames', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/git-accounts')
    server.gitAccounts.push(account({ check_error: 'GitHub rejected the token (401).' }))
    expect(await screen.findByText('GitHub rejected the token (401). Use Replace token to give the farm a new one.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Replace token of acme-github' }))
    expect(screen.getByText(/Contents/)).toBeInTheDocument()
    await user.type(screen.getByLabelText('New access token'), 'ghp_new')
    await user.click(screen.getByRole('button', { name: 'Check and replace' }))
    await waitFor(() => expect(screen.queryByText(/Use Replace token/)).not.toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: 'Rename acme-github' }))
    const input = screen.getByLabelText('New name for acme-github')
    await user.clear(input)
    await user.type(input, 'acme')
    await user.click(screen.getByRole('button', { name: 'Save name' }))
    await waitFor(() => expect(server.gitAccounts[0]!.name).toBe('acme'))
  })

  it('removes an account, and says which project still uses it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/git-accounts')
    server.gitAccounts.push(account({ repositories: 1 }))
    server.projects[0]!.repositories[0]!.git_account_id = 501
    await user.click(await screen.findByRole('button', { name: 'Remove acme-github' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove account' }))
    expect(await screen.findByText(/is used by: payments/)).toBeInTheDocument()
    expect(server.gitAccounts).toHaveLength(1)
    server.projects[0]!.repositories[0]!.git_account_id = null
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Remove account' }))
    await waitFor(() => expect(server.gitAccounts).toHaveLength(0))
  })
})

describe('Worker page: slots and updates (F3)', () => {
  it('edits the slots', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/workers/1')
    await screen.findByRole('heading', { name: 'pve-vm' })
    await user.click(screen.getByRole('button', { name: 'Change slots' }))
    const input = screen.getByLabelText('Slots')
    await user.clear(input)
    await user.type(input, '2')
    expect(screen.queryByText(/room for/)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save slots' }))
    await waitFor(() => expect(server.workers[0]!.slots_total).toBe(2))
    expect(server.calls.find((c) => c.method === 'PATCH' && c.path === '/api/workers/1')!.body).toEqual({ slots: 2 })
  })

  it('warns above what the machine fits and with a subscription, without blocking', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/workers/2')
    server.workers[1]!.slots_fit = 2
    await screen.findByRole('heading', { name: 'windows' })
    await user.click(await screen.findByRole('button', { name: 'Change slots' }))
    const input = screen.getByLabelText('Slots')
    await user.clear(input)
    await user.type(input, '3')
    expect(screen.getByText('This machine has room for 2 slots.')).toBeInTheDocument()
    expect(screen.getByText('A subscription runs one agent at a time.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save slots' })).toBeEnabled()
    await user.clear(input)
    await user.type(input, '70')
    expect(screen.getByRole('button', { name: 'Save slots' })).toBeDisabled()
    expect(screen.getByText('Use a whole number from 1 to 64.')).toBeInTheDocument()
  })

  it('shows the update command when the worker is too old', async () => {
    const { server } = renderApp('/workers/4')
    server.workers[3]!.update_required = true
    server.workers[3]!.update_command = 'curl -fsSL https://farm.example.ts.net/install.sh | sh'
    expect(await screen.findByText('This worker needs an update')).toBeInTheDocument()
    expect(screen.getByText('curl -fsSL https://farm.example.ts.net/install.sh | sh')).toBeInTheDocument()
  })

  it('puts the update alert on the Alerts page with a copyable command', async () => {
    const { server } = renderApp('/alerts')
    server.workers[0]!.update_required = true
    server.workers[0]!.update_command = 'curl -fsSL https://farm.example.ts.net/install.sh | sh'
    expect(await screen.findByText('Update this worker')).toBeInTheDocument()
    expect(screen.getByText('curl -fsSL https://farm.example.ts.net/install.sh | sh')).toBeInTheDocument()
  })
})
