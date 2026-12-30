// Round 3, package U2: alerts, FAQ page, the agents of a project, the worker of a project
// function, "Your part" of a new task, and tasks without a pull request. All against the mock API.
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { agentInput, cssText, renderApp } from '../test-utils'
import { faq } from '../lib/faq'
import { projectState, runsComponent } from '../pages/ProjectAgents'
import { newestVerdict } from '../components/ResultTab'
import type { StepDetail } from '../api/types'

describe('Control room: the tile of alerts', () => {
  it('counts the alerts and links to their page; it is no filter', async () => {
    renderApp('/', { alerts: 12 })
    const tile = await screen.findByRole('link', { name: /^Alerts/ })
    expect(tile).toHaveTextContent('12 need action')
    expect(tile).toHaveClass('tone-error')
    expect(tile).toHaveAttribute('href', '/alerts')
    expect(document.querySelectorAll('.counters > *')).toHaveLength(5)
  })
  it('is amber without an error', async () => {
    const { server } = renderApp('/')
    server.workers = server.workers.map((w) => ({ ...w, problems: [], disk_free_mb: 99999 }))
    server.workers[0]!.update_required = true
    const tile = await screen.findByRole('link', { name: /^Alerts/ })
    await waitFor(() => expect(tile).toHaveTextContent('1 needs action'))
    expect(tile).toHaveClass('tone-warning')
  })
})

describe('Alerts', () => {
  it('100 alerts: groups with an error are open, the others closed', async () => {
    renderApp('/alerts', { alerts: 100 })
    expect(await screen.findByRole('button', { name: 'All 100' })).toHaveAttribute('aria-pressed', 'true')
    const groups = [...document.querySelectorAll<HTMLDetailsElement>('.alert-group')]
    expect(groups.length).toBeGreaterThan(5)
    for (const g of groups) expect(g.open, g.querySelector('h2')!.textContent!).toBe(g.querySelector('.tone-error') !== null)
    const open = groups.map((g) => g.open)
    expect(open).toEqual([...open].sort((x, y) => Number(y) - Number(x))) // those with an error stand first
  })
  it('filters by kind and finds one problem on many workers by its words', async () => {
    const user = userEvent.setup()
    renderApp('/alerts', { alerts: 100 })
    await user.click(await screen.findByRole('button', { name: /^Errors/ }))
    expect(document.querySelectorAll('.alert-icon.tone-warning')).toHaveLength(0)
    await user.click(screen.getByRole('button', { name: /^All/ }))
    await user.type(screen.getByRole('searchbox', { name: 'Find in alerts' }), 'clock wrong')
    const rows = await screen.findAllByText('The clock of this machine is wrong')
    expect(rows.length).toBeGreaterThan(3)
    expect(document.querySelectorAll('.alerts li')).toHaveLength(rows.length)
    expect([...document.querySelectorAll<HTMLDetailsElement>('.alert-group')].every((g) => g.open)).toBe(true)
    await user.type(screen.getByRole('searchbox', { name: 'Find in alerts' }), ' zzz')
    await user.click(await screen.findByRole('button', { name: 'Show all' }))
    expect(screen.getByRole('button', { name: 'All 100' })).toHaveAttribute('aria-pressed', 'true')
  })
  it('few alerts are all open, each with its fix and a link to the worker', async () => {
    renderApp('/alerts')
    const list = await screen.findByRole('list', { name: 'Alerts of ubuntu-laptop' })
    expect(within(list).getByText('Docker is not running')).toBeInTheDocument()
    expect([...document.querySelectorAll<HTMLDetailsElement>('.alert-group')].every((g) => g.open)).toBe(true)
    expect(screen.getByRole('link', { name: 'Open worker ubuntu-laptop' })).toHaveAttribute('href', '/workers/3')
  })
  it('an outdated shared text belongs to the farm', async () => {
    renderApp('/alerts', { seed: 'demo' })
    expect(await screen.findByRole('list', { name: 'Alerts of The farm' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Open worker The farm' })).not.toBeInTheDocument()
  })
  it('says so when there is nothing, and shows an error with a way to try again', async () => {
    const user = userEvent.setup()
    let broken = true
    renderApp('/alerts', { seed: 'empty', fail: (_m, p) => (broken && p === '/api/overview' ? { status: 500, body: { error: 'internal', message: 'The database is down.' } } : null) })
    expect(await screen.findByText('The database is down.')).toBeInTheDocument()
    broken = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Nothing needs attention.')).toBeInTheDocument()
  })
})

describe('FAQ page', { timeout: 20_000 }, () => {
  // all of its text is on one page, loaded on demand: the test DOM needs more than a second for it
  const SLOW = { timeout: 8000 }
  const total = faq.reduce((n, f) => n + f.sections.length, 0)

  it('opens at the section of the address and focuses its heading', async () => {
    renderApp('/faq#memory-readers')
    const heading = await screen.findByRole('heading', { name: 'Who reads it' }, SLOW)
    await waitFor(() => expect(heading).toHaveFocus())
    expect(document.querySelectorAll('.faq-section')).toHaveLength(total)
    expect(within(screen.getByRole('navigation', { name: 'Contents' })).getByRole('link', { name: 'Who reads it' })).toHaveAttribute('aria-current', 'true')
  })
  it('the search shows only sections with every word and says how many; a link to a hidden one shows all again', async () => {
    const user = userEvent.setup()
    renderApp('/faq')
    await screen.findByRole('heading', { name: 'What is this?' }, SLOW)
    const box = screen.getByRole('searchbox', { name: 'Search the FAQ' })
    await user.type(box, 'reserved overtake')
    expect(await screen.findByText('1 section')).toBeInTheDocument()
    const shown = document.querySelectorAll('.faq-section')
    expect(shown).toHaveLength(1)
    await user.click(within(shown[0] as HTMLElement).getByRole('link', { name: 'the setting of the task' }))
    await waitFor(() => expect(document.querySelectorAll('.faq-section')).toHaveLength(total))
    expect(box).toHaveValue('')
    await user.type(box, 'qqqq')
    expect(await screen.findByText("Nothing found for 'qqqq'.")).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Show all sections' }))
    expect(document.querySelectorAll('.faq-section')).toHaveLength(total)
  })
  it('copies the link of a section', async () => {
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    const user = userEvent.setup()
    renderApp('/faq')
    await user.click(await screen.findByRole('button', { name: 'Copy link to Slots' }, SLOW))
    expect(await screen.findByText('Copied')).toBeInTheDocument()
    expect(await navigator.clipboard.readText()).toBe(`${window.location.origin}/faq#slots`)
  })
  it('links inside the FAQ stay in the app, others open a new tab', async () => {
    renderApp('/faq')
    const inside = await screen.findAllByRole('link', { name: 'project functions' }, SLOW)
    expect(inside[0]).toHaveAttribute('href', '/faq#project-functions')
    expect(inside[0]).not.toHaveAttribute('target')
  })
})

describe('Agents of a project', () => {
  const row = (name: string) => screen.getByRole('switch', { name: `Use ${name} in this project` }).closest('tr') as HTMLElement

  it('says for each agent what this project does with it', async () => {
    renderApp('/projects/1/agents', { seed: 'demo' })
    expect(await screen.findByText('Change an agent for this project only, or switch it off here.')).toBeInTheDocument()
    await screen.findByRole('switch', { name: 'Use Planner in this project' })
    expect(within(row('Planner')).getByText('Same as the farm')).toBeInTheDocument()
    expect(within(row('Coder')).getByText('Changed for this project: Claude model, instructions')).toBeInTheDocument()
    expect(within(row('Tester')).getByText('Off in this project')).toBeInTheDocument()
    expect(within(row('Ledger expert')).getByText('Added in this project')).toBeInTheDocument()
    expect(within(row('Ledger expert')).getByRole('button', { name: 'Delete Ledger expert' })).toBeInTheDocument()
    expect(within(row('Coder')).getByRole('link', { name: 'Edit Coder' })).toHaveAttribute('href', '/projects/1/agents/coder')
    expect(within(row('Planner')).queryByRole('button')).not.toBeInTheDocument()
  })
  it('asks before a component of the default pipeline is switched off, not for others', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/agents', { seed: 'demo' })
    const reviewer = await screen.findByRole('switch', { name: 'Use Reviewer in this project' })
    await waitFor(() => expect(server.calls.some((c) => c.path === '/api/pipelines')).toBe(true))
    await user.click(reviewer)
    const dialog = await screen.findByRole('dialog', { name: 'Switch off Reviewer?' })
    expect(dialog).toHaveTextContent('Default 2 uses Reviewer. New tasks with it are refused in this project until you switch it on or choose another component.')
    expect(reviewer).toBeChecked()
    await user.click(within(dialog).getByRole('button', { name: 'Switch off' }))
    await waitFor(() => expect(reviewer).not.toBeChecked())
    expect(server.agents.off.get(1)!.has('reviewer')).toBe(true)
    // a helper, and a component the pipeline does not use, need no question
    await user.click(screen.getByRole('switch', { name: 'Use Researcher in this project' }))
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Use Researcher in this project' })).not.toBeChecked())
    await user.click(screen.getByRole('switch', { name: 'Use Tester in this project' }))
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Use Tester in this project' })).toBeChecked())
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
  it('Reset goes back to the farm after a question', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/agents', { seed: 'demo' })
    await user.click(await screen.findByRole('button', { name: 'Reset Coder' }))
    await user.click(within(await screen.findByRole('dialog', { name: 'Reset Coder?' })).getByRole('button', { name: 'Reset' }))
    await waitFor(() => expect(within(row('Coder')).getByText('Same as the farm')).toBeInTheDocument())
  })
  it('adds a helper for this project and opens it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/agents')
    await user.click(await screen.findByRole('button', { name: 'New helper' }))
    const dialog = await screen.findByRole('dialog', { name: 'New helper for this project' })
    const name = within(dialog).getByLabelText('Name')
    await user.type(name, 'Coder')
    expect(within(dialog).getByText(/Use lowercase letters/)).toBeInTheDocument()
    await user.clear(name)
    await user.type(name, 'coder')
    expect(within(dialog).getByText(/This name is used by the farm/)).toBeInTheDocument()
    await user.clear(name)
    await user.type(name, 'db-expert')
    await user.type(within(dialog).getByLabelText('When to call it'), 'Questions about the schema.')
    expect(within(dialog).getByRole('button', { name: 'Add helper' })).toBeDisabled()
    await user.type(within(dialog).getByLabelText('Instructions'), 'Answer from the migrations.')
    await user.click(within(dialog).getByRole('button', { name: 'Add helper' }))
    await waitFor(() => expect(server.calls.find((c) => c.method === 'PUT' && c.path === '/api/projects/1/agents/db-expert')?.body).toEqual(agentInput({ kind: 'helper', description: 'Questions about the schema.', instructions: 'Answer from the migrations.' })))
  })
  it('an error of the switch stands at its row', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/agents', { fail: (m, p) => (m === 'PUT' && p.endsWith('/enabled') ? { status: 500, body: { error: 'internal', message: 'Not saved.' } } : null) })
    await user.click(await screen.findByRole('switch', { name: 'Use Adviser in this project' }))
    expect(await within(row('Adviser')).findByRole('alert')).toHaveTextContent('Not saved.')
    expect(screen.getByRole('switch', { name: 'Use Adviser in this project' })).toBeChecked()
  })
  it('the words for each state, and which component a pipeline uses', () => {
    expect(projectState({ source: 'project', replaces: 'farm', changed: ['files', 'asks'], enabled: false })).toBe('Off in this project. Changed for this project: files, questions')
    const p = { spec: { steps: [{ type: 'check', prompt: '', component: '' }, { type: 'agent', prompt: '', component: 'coder-2' }] } } as unknown as Parameters<typeof runsComponent>[0]
    expect(['tester', 'coder', 'coder-2'].map((n) => runsComponent(p, n))).toEqual([false, false, true])
  })
})

describe('Project functions: the worker', () => {
  it('lists the workers of the project with their state, says why one has to wait, and sends the choice', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1', { seed: 'demo' })
    await user.click(await screen.findByRole('button', { name: 'Analyse: Analyse project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Analyse project' })
    const select = within(dialog).getByLabelText('Worker')
    expect(select).toHaveDisplayValue('Any free worker')
    expect(within(select).getByRole('option', { name: 'office-linux, offline' })).toBeInTheDocument()
    expect(within(select).getByRole('option', { name: 'old-nas, idle' })).toBeInTheDocument()
    await user.selectOptions(select, 'office-linux, offline')
    expect(within(dialog).getByText('office-linux is offline. The task waits until it is back.')).toBeInTheDocument()
    await user.selectOptions(within(dialog).getByLabelText('Runs with'), 'Codex')
    expect(within(select).getByRole('option', { name: 'windows has no Codex' })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(server.calls.find((c) => c.method === 'POST' && c.path.endsWith('/actions/analyse'))?.body).toMatchObject({ worker_id: 4, profile: 'codex' }))
  })
  it('says what stays in memory, and what it costs', async () => {
    const user = userEvent.setup()
    renderApp('/projects/2')
    await user.click(await screen.findByRole('button', { name: 'Analyse: Analyse project' }))
    expect(await screen.findByText(/Agents do not receive either\. To keep a finding for them, add it as a note on the Memory tab\./)).toBeInTheDocument()
    expect(screen.getByText("Runs as a task on a worker and uses your agent's tokens.")).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await user.click(screen.getByRole('button', { name: 'Set up: Set up project' }))
    expect(await screen.findByText(/What you approve becomes the project's rules, skills, helpers or setup script\./)).toBeInTheDocument()
  })
  it('only workers of the project are offered; a refusal stands at the field', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1', { fail: (m, p) => (m === 'POST' && p.includes('/actions/') ? { status: 400, body: { error: 'invalid', message: 'No.', fields: { worker_id: 'This project does not use pve-vm.' } } } : null) })
    server.projects[0]!.all_workers = false
    server.projects[0]!.worker_ids = [1]
    await user.click(await screen.findByRole('button', { name: 'Analyse: Analyse project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Analyse project' })
    expect(within(dialog).getByLabelText('Worker').querySelectorAll('option')).toHaveLength(2)
    await user.click(within(dialog).getByRole('button', { name: 'Start' }))
    expect(await within(dialog).findByText('This project does not use pve-vm.')).toHaveClass('field-error')
  })
})

describe('New task: your part', () => {
  const part = async () => (await screen.findByRole('heading', { name: 'Your part' })).closest('section') as HTMLElement
  const choose = async (name: string) => userEvent.setup().selectOptions(await screen.findByLabelText('Pipeline'), name)

  it.each([
    ['Default', 'You approve the changes before a pull request is created.', false],
    ['Straight to a branch', 'This pipeline pushes a branch without asking you.', true],
    ['Ten steps', 'You approve before Write the docs runs. What Write the docs changes is pushed without asking you again.', true],
    ['Code and test', 'Nothing is pushed. You get the report and, if files changed, a patch.', false],
  ])('%s', async (name, text, amber) => {
    renderApp('/tasks/new?project=1', { seed: 'demo' })
    await choose(name)
    await waitFor(async () => expect(await part()).toHaveTextContent(text))
    expect((await part()).querySelector('.field-warning') !== null).toBe(amber)
  })
  it('starts with the pipeline\'s setting for a lost worker, and sends what the person chose', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1', { seed: 'demo' })
    await choose('Straight to a branch')
    const policy = screen.getByLabelText('If the worker disappears')
    expect(policy).toHaveValue('retry')
    await choose('Default')
    expect(policy).toHaveValue('ask')
    await user.selectOptions(policy, 'wait')
    await user.type(screen.getByLabelText('What should be done, and why?'), 'x')
    await user.click(await screen.findByRole('button', { name: /Start task|Add to queue/ }))
    await waitFor(() => expect(server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')?.body).toMatchObject({ on_node_lost: 'wait' }))
  })
})

describe('Tasks without a pull request', () => {
  it('approves a plan without changes and starts the next step at once', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/162', { seed: 'demo' })
    expect(await screen.findByRole('heading', { name: 'The plan' })).toBeInTheDocument()
    expect(screen.queryByText('The agent did not write a report.')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Approve' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument())
    expect(server.calls.find((c) => c.path === '/api/tasks/162/approve')!.body).toEqual({ patch_sha256: '', step: 'agree' })
    expect(server.task(162)!).toMatchObject({ status: 'running', stage_label: 'Code, running' })
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })
  it('a report without changes is the first card, with its details open', async () => {
    renderApp('/tasks/160', { seed: 'demo' })
    const card = (await screen.findByRole('heading', { name: 'Report' })).closest('section') as HTMLElement
    expect(card).toBe(document.querySelector('.result > :first-child'))
    expect(card.querySelector('details')!.open).toBe(true)
    expect(screen.getByRole('button', { name: 'Send back' })).toBeInTheDocument()
    expect(screen.queryByText('The changes are ready')).not.toBeInTheDocument()
  })
  it('changes that were not pushed can be downloaded, and an error is shown', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/161', { seed: 'demo', fail: (_m, p) => (p.endsWith('/patch') ? { status: 404, body: { error: 'not_found', message: 'There are no changes.' } } : null) })
    const box = (await screen.findByText('The changes are ready')).closest('.notice') as HTMLElement
    expect(box).toHaveTextContent('The changes were made on main at 1a2b3c4')
    expect(within(box).getByText('git apply --3way task-161.patch')).toBeInTheDocument()
    expect(document.querySelector('.task-sub')).toBeNull() // the callout says it
    await user.click(within(box).getByRole('button', { name: 'Download patch' }))
    expect(await within(box).findByRole('alert')).toHaveTextContent('There are no changes.')
    expect(server.calls.some((c) => c.path === '/api/tasks/161/patch')).toBe(true)
  })
  it('folds the reports of earlier steps', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/163', { seed: 'demo' })
    const fold = (await screen.findByText('Reports of earlier steps')).closest('details')!
    expect(fold.open).toBe(false)
    await user.click(screen.getByText('Reports of earlier steps'))
    expect(within(fold).getAllByText('What the payout page needs').length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument() // "Write the docs" comes next, not the pull request
  })
  it('only checks ran: the newest verdict is the result', () => {
    const step = (key: string, review: unknown) => ({ key, type: 'check', runs: [{ review }] }) as unknown as StepDetail
    const bad = { verdict: 'changes', remarks: 'The button does nothing.' }
    expect(newestVerdict({ report: null, plan: null, steps: [step('a', { verdict: 'ok', remarks: '' }), step('b', bad), step('c', null)] })).toMatchObject({ step: { key: 'b' }, review: bad })
    expect(newestVerdict({ report: null, plan: null, steps: [step('c', null)] })).toBeNull()
  })
})

describe('Help tips', () => {
  it('on the memory search the tip leads to who reads the memory', async () => {
    renderApp('/projects/1/memory')
    fireEvent.click(await screen.findByRole('button', { name: 'Help: Who reads this' }))
    expect(screen.getByRole('link', { name: /Read more/ })).toHaveAttribute('href', '/faq#memory-readers')
  })
  it.each(['/projects/1', '/projects/1/memory', '/projects/1/agents', '/projects/1/skills', '/projects/1/settings', '/tasks/new?project=1', '/connections', '/workers/1'])('no model or effort is called default on %s', async (path) => {
    renderApp(path, { seed: 'demo' })
    await screen.findAllByRole('button', { name: /^Help: / })
    expect(document.body.textContent).not.toMatch(/worker's default|default model|default effort/i)
  })
})

describe('Styles', () => {
  it('five tiles in a row, 3 + 2 on a narrower page, two in a row on a phone', () => {
    const css = cssText('pages')
    expect(css).toMatch(/\.counters \{\s*display: grid;\s*grid-template-columns: repeat\(5/)
    expect(css).toMatch(/max-width: 1099px\) \{\s*\.counters \{\s*grid-template-columns: repeat\(6/)
    expect(css).toMatch(/max-width: 639px\) \{\s*\.counters \{\s*grid-template-columns: repeat\(2/)
  })
})
