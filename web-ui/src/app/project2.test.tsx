// Contract U2 (round 2): the project page and its tabs, memory, suggestions, skills, project functions,
// New task, the task page, Worker and Connections. All against the mock API.
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { QueryClientProvider } from '@tanstack/react-query'
import { renderApp, makeClient } from '../test-utils'
import { Suggestions } from '../components/Suggestions'
import { lineDiff } from '../lib/diff'
import type { Proposal, StepDetail } from '../api/types'

const tabs = () => within(screen.getByRole('navigation', { name: 'Project' }))

describe('project page shell', () => {
  it('has five tabs, the count of suggestions on Memory, and New task with the project', async () => {
    renderApp('/projects/1')
    expect(await screen.findByRole('heading', { level: 1, name: 'payments' })).toBeInTheDocument()
    const names = [...document.querySelectorAll('nav[aria-label="Project"] a')].map((a) => a.textContent)
    expect(names).toEqual(['Overview', 'Memory4 (4 suggestions)', 'Agents', 'Skills', 'Settings'])
    expect(tabs().getByRole('link', { name: 'Overview' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: 'New task' })).toHaveAttribute('href', '/tasks/new?project=1')
    expect(screen.getByText('3 active tasks')).toBeInTheDocument() // the header says it once
  })

  it('moves between tabs and marks the open one', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1')
    await screen.findByRole('navigation', { name: 'Project' })
    await user.click(tabs().getByRole('link', { name: /Memory/ }))
    expect(await screen.findByRole('heading', { name: 'Rules' })).toBeInTheDocument()
    expect(tabs().getByRole('link', { name: /Memory/ })).toHaveAttribute('aria-current', 'page')
    await user.click(tabs().getByRole('link', { name: 'Skills' }))
    expect(await screen.findByText('No skills yet.')).toBeInTheDocument()
    await user.click(tabs().getByRole('link', { name: 'Settings' }))
    expect(await screen.findByRole('heading', { name: 'Repositories' })).toBeInTheDocument()
  })

  it('says so when the project does not exist', async () => {
    renderApp('/projects/99/memory')
    expect(await screen.findByText('This project does not exist')).toBeInTheDocument()
    expect(screen.getByText('It may have been archived.')).toBeInTheDocument()
  })
})

describe('Overview', () => {
  it('lists what needs you, with one row for the suggestions to the memory', async () => {
    renderApp('/projects/1')
    const needs = await screen.findByRole('heading', { name: 'Needs you' })
    const card = needs.closest('section') as HTMLElement
    expect(await within(card).findByRole('link', { name: 'Refund endpoint returns 500 on empty cart' })).toBeInTheDocument()
    expect(within(card).getByText('4 suggestions for the project memory')).toBeInTheDocument()
    expect(within(card).getByRole('link', { name: 'Review' })).toHaveAttribute('href', '/projects/1/memory')
  })

  it('shows only this project in the task table and links to the whole list', async () => {
    renderApp('/projects/1')
    const tasks = (await screen.findByRole('heading', { name: 'Tasks' })).closest('section') as HTMLElement
    expect(await within(tasks).findByRole('link', { name: 'Card spending limits' })).toBeInTheDocument()
    expect(within(tasks).queryByText('Pause menu')).not.toBeInTheDocument()
    expect(within(tasks).queryByRole('columnheader', { name: 'Project' })).not.toBeInTheDocument()
    expect(within(tasks).queryByRole('combobox', { name: 'Project' })).not.toBeInTheDocument()
    expect(within(tasks).getByRole('link', { name: 'All tasks of this project' })).toHaveAttribute('href', '/?project=1')
  })

  it('the Control room starts with the project filter from the address', async () => {
    renderApp('/?project=2')
    expect(await screen.findByRole('link', { name: 'Pause menu' })).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Project' })).toHaveValue('2')
    expect(screen.queryByRole('link', { name: 'Card spending limits' })).not.toBeInTheDocument()
  })

  it('lists the project functions with their last run', async () => {
    renderApp('/projects/1')
    const side = await screen.findByRole('complementary', { name: 'Project functions' })
    expect(await within(side).findByText('Set up project')).toBeInTheDocument()
    // one line for each function; the rest is behind the "?" (round 3)
    expect(within(side).getByText('Reads the repository and suggests what agents need to work in it: rules, skills, helpers and a setup script.')).toBeInTheDocument()
    expect(within(side).getByText('Nothing is written to the repository.')).toBeInTheDocument()
    expect(within(side).getByRole('button', { name: 'Help: Set up project' })).toBeInTheDocument()
    expect(within(side).getByRole('link', { name: 'task #150' })).toHaveAttribute('href', '/tasks/150')
    expect(within(side).getByRole('button', { name: 'Analyse: Analyse project' })).toBeInTheDocument()
  })

  it('starts a function from a dialog and opens the task page, which marks it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1')
    await user.click(await screen.findByRole('button', { name: 'Analyse: Analyse project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Analyse project' })
    expect(within(dialog).getByLabelText('Repository')).toBeInTheDocument() // the project has two
    expect(within(dialog).getByLabelText('Runs with')).toHaveDisplayValue('Claude Code')
    expect(within(dialog).getByLabelText('Model')).toBeInTheDocument()
    expect(within(dialog).getByText("Runs as a task on a worker and uses your agent's tokens.")).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Anything to add? (optional)'), 'Look at docs too.')
    await user.click(within(dialog).getByRole('button', { name: 'Start' }))
    const start = await screen.findByRole('heading', { level: 1, name: /Analyse project/ })
    expect(start).toBeInTheDocument()
    const call = server.calls.find((c) => c.method === 'POST' && c.path === '/api/projects/1/actions/analyse')!
    expect(call.body).toMatchObject({ repository_id: 1, profile: 'claude', model: '', effort: '', notes: 'Look at docs too.' })
    await waitFor(() => expect(document.querySelector('.task-meta .action-mark')).toHaveTextContent('Analyse project'))
  })

  it('a project with one repository does not ask for it', async () => {
    const user = userEvent.setup()
    renderApp('/projects/2')
    await user.click(await screen.findByRole('button', { name: 'Analyse: Analyse project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Analyse project' })
    expect(within(dialog).queryByLabelText('Repository')).not.toBeInTheDocument()
  })

  it('shows "Running: task #n" in place of the button, and refuses a second start with the server text', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1')
    await user.click(await screen.findByRole('button', { name: 'Analyse: Analyse project' }))
    // another browser tab started it first
    server.handle('POST', '/api/projects/1/actions/analyse', { repository_id: 1, profile: 'claude', model: '', effort: '', notes: '' })
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Start' }))
    expect(await screen.findByText(/Analyse project is already running: task #\d+\./)).toBeInTheDocument()
  })

  it('shows the running function as a link', async () => {
    const { server } = renderApp('/projects/1')
    const t = server.handle('POST', '/api/projects/1/actions/analyse', { repository_id: 1, profile: 'claude', model: '', effort: '', notes: '' }).body as { id: number }
    expect(await screen.findByRole('link', { name: `Running: task #${t.id}` })).toHaveAttribute('href', `/tasks/${t.id}`)
    expect(screen.queryByRole('button', { name: 'Analyse: Analyse project' })).not.toBeInTheDocument()
  })

  it('a project with no rules, notes or skills that was never set up says so; the one Set up button is under Project functions', async () => {
    const user = userEvent.setup()
    renderApp('/projects/3')
    expect(await screen.findByText('This project has no rules, notes or skills yet')).toBeInTheDocument()
    const notice = screen.getByText('This project has no rules, notes or skills yet').closest('.notice') as HTMLElement
    expect(within(notice).queryByRole('button')).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /^Set up/ })).toHaveLength(1)
    await user.click(await screen.findByRole('button', { name: /^Set up/ }))
    expect(await screen.findByRole('dialog', { name: 'Set up project' })).toBeInTheDocument()
  })

  it('the notice is absent once the project has been set up', async () => {
    renderApp('/projects/1')
    await screen.findByRole('heading', { name: 'Project functions' })
    expect(screen.queryByText('This project has no rules, notes or skills yet')).not.toBeInTheDocument()
  })
})

describe('Memory tab', () => {
  it('shows rules, facts with their source, finished tasks and repository copies', async () => {
    renderApp('/projects/1/memory')
    expect(await screen.findByText('No rules yet. Write what every agent must know: how to check the work, what not to touch.')).toBeInTheDocument()
    const facts = (await screen.findByRole('heading', { name: 'Facts and notes' })).closest('section') as HTMLElement
    expect(within(facts).getByText('Migrations run with make migrate; the app does not run them at start.')).toBeInTheDocument()
    expect(within(facts).getByRole('link', { name: 'task #127' })).toHaveAttribute('href', '/tasks/127')
    expect(within(facts).getByText(/written by you/)).toBeInTheDocument()
    const done = (await screen.findByRole('heading', { name: 'Finished tasks' })).closest('section') as HTMLElement
    expect(within(done).getByRole('link', { name: 'Updated the dotfiles' })).toBeInTheDocument()
    expect(within(done).getByText('Not given to agents: nobody approved this result.')).toBeInTheDocument()
    const repo = (await screen.findByRole('heading', { name: 'Rules in the repository' })).closest('section') as HTMLElement
    expect(within(repo).getByText('AGENTS.md')).toBeInTheDocument()
    expect(within(repo).getByRole('button', { name: 'Help: Rules in the repository' })).toBeInTheDocument()
  })

  it('one search field filters facts and finished tasks; no match says what was searched', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/memory')
    const field = await screen.findByLabelText('Search memory')
    await screen.findByText('Use tabs, not spaces, in Go files.')
    const facts = screen.getByRole('heading', { name: 'Facts and notes' }).closest('section') as HTMLElement
    await user.type(field, 'tabs')
    await waitFor(() => expect(within(facts).queryByText(/Migrations run with make migrate; the app/)).not.toBeInTheDocument())
    expect(within(facts).getByText('Use tabs, not spaces, in Go files.')).toBeInTheDocument()
    await user.clear(field)
    await user.type(field, 'migrations')
    expect(await screen.findAllByText("Nothing matches 'migrations'.")).toHaveLength(1) // only the finished tasks have none
  })

  it('adds, edits and deletes a note; delete asks first', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    await user.click(await screen.findByRole('button', { name: 'Add a note' }))
    await user.type(screen.getByLabelText('New note'), 'Run make seed first.')
    await user.click(within(screen.getByLabelText('New note').closest('form')!).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(server.r2.facts.get(1)!.map((f) => f.body)).toContain('Run make seed first.'))
    expect(await screen.findByText('Run make seed first.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Edit note: Run make seed first.' }))
    const box = screen.getByRole('textbox', { name: /Edit note/ })
    await user.clear(box)
    await user.type(box, 'Run make seed once.')
    await user.click(within(box.closest('form')!).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Run make seed once.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Delete note: Run make seed once.' }))
    const dialog = await screen.findByRole('dialog', { name: 'Delete this note?' })
    expect(server.r2.facts.get(1)!.map((f) => f.body)).toContain('Run make seed once.') // nothing is gone yet
    await user.click(within(dialog).getByRole('button', { name: 'Delete note' }))
    await waitFor(() => expect(server.r2.facts.get(1)!.map((f) => f.body)).not.toContain('Run make seed once.'))
  })

  it('a note over 1000 characters cannot be saved', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/memory')
    await user.click(await screen.findByRole('button', { name: 'Add a note' }))
    await user.click(screen.getByLabelText('New note'))
    await user.paste('x'.repeat(1001))
    expect(screen.getByText('1001 of 1000 characters')).toBeInTheDocument()
    expect(within(screen.getByLabelText('New note').closest('form')!).getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('shows the first paragraph of a finished task, and the decisions as a list on request', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    server.r2.summaries.get(1)!.find((s) => s.task.id === 133)!.body = 'Changed the profile.\n\nDecisions:\n- Kept the old font.\n- No new settings.'
    expect(await screen.findByText('Changed the profile.')).toBeInTheDocument()
    expect(screen.queryByText('Kept the old font.')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Show all of the summary of task #133' }))
    expect((await screen.findByText('Kept the old font.')).closest('li')).not.toBeNull()
    await user.click(screen.getByRole('button', { name: 'Show less of the summary of task #133' }))
    expect(screen.queryByText('Kept the old font.')).not.toBeInTheDocument()
  })

  it('a one-paragraph summary that does not fit in three lines gets "Show all", and its markdown is rendered', async () => {
    const observers: (() => void)[] = []
    const real = globalThis.ResizeObserver
    globalThis.ResizeObserver = class {
      constructor(cb: () => void) { observers.push(cb) }
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver
    const height = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(120)
    try {
      const { server } = renderApp('/projects/1/memory')
      server.r2.summaries.get(1)!.find((s) => s.task.id === 133)!.body = '**Added** the `src/**/*.ts` option.'
      expect((await screen.findByText('Added')).tagName).toBe('STRONG')
      expect(screen.getByText('src/**/*.ts').tagName).toBe('CODE')
      expect(screen.queryByRole('button', { name: 'Show all of the summary of task #133' })).not.toBeInTheDocument()
      act(() => observers.forEach((cb) => cb()))
      expect(await screen.findByRole('button', { name: 'Show all of the summary of task #133' })).toBeInTheDocument()
    } finally {
      height.mockRestore()
      globalThis.ResizeObserver = real
    }
  })

  it('removes a finished task from memory after a question', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    await user.click(await screen.findByRole('button', { name: 'Remove task #133 from memory' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove from memory' }))
    await waitFor(() => expect(server.r2.summaries.get(1)!.find((s) => s.task.id === 133)!.hidden).toBe(true))
  })

  it('removes the copy of a repository file', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    await user.click(await screen.findByRole('button', { name: 'Remove the copy of AGENTS.md' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove copy' }))
    await waitFor(() => expect(server.r2.files.get(1)).toHaveLength(0))
  })

  it('writes the rules with Edit, Save and Cancel', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    await user.click(await screen.findByRole('button', { name: 'Write rules' }))
    await user.type(screen.getByLabelText('Rules'), 'Use tabs.')
    await user.click(within(screen.getByLabelText('Rules').closest('form')!).getByRole('button', { name: 'Cancel' }))
    expect(screen.getByText(/No rules yet/)).toBeInTheDocument()
    expect(server.projects[0]!.instructions).toBe('')
    await user.click(screen.getByRole('button', { name: 'Write rules' }))
    await user.type(screen.getByLabelText('Rules'), 'Use tabs.')
    await user.click(within(screen.getByLabelText('Rules').closest('form')!).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(server.projects[0]!.instructions).toBe('Use tabs.'))
    expect(await screen.findByText('Use tabs.')).toBeInTheDocument()
    const rules = screen.getByRole('heading', { name: 'Rules' }).closest('section') as HTMLElement
    expect(within(rules).getByRole('button', { name: 'Edit' })).toBeInTheDocument()
  })

  it('asks before leaving with rules that are not saved, and Stay keeps them', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/memory')
    await user.click(await screen.findByRole('button', { name: 'Write rules' }))
    await user.type(screen.getByLabelText('Rules'), 'Half a thought');
    await user.click(tabs().getByRole('link', { name: 'Skills' }))
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' })
    await user.click(within(dialog).getByRole('button', { name: 'Stay' }))
    expect(screen.getByLabelText('Rules')).toHaveValue('Half a thought')
    await user.click(tabs().getByRole('link', { name: 'Skills' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Leave without saving' }))
    expect(await screen.findByText('No skills yet.')).toBeInTheDocument()
  })

  it('does not ask when nothing changed', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/memory')
    await user.click(await screen.findByRole('button', { name: 'Write rules' }))
    await user.click(tabs().getByRole('link', { name: 'Skills' }))
    expect(await screen.findByText('No skills yet.')).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('the facts switch and the text agents are told are saved per project', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    const box = await screen.findByRole('checkbox', { name: /Ask agents to suggest facts/ })
    expect(box).toBeChecked()
    expect(screen.getByRole('button', { name: 'Help: Suggested facts' })).toBeInTheDocument()
    await user.click(box)
    await waitFor(() => expect(server.projects[0]!.suggest_facts).toBe(false))
    await user.click(screen.getByText('What agents are told'))
    const text = screen.getByLabelText('What agents are told when they suggest facts')
    expect((text as HTMLTextAreaElement).value).toContain('Suggest at most 3 facts')
    expect(screen.getByRole('button', { name: 'Use the text of the farm' })).toBeDisabled()
    await user.clear(text)
    await user.type(text, 'Write in Russian.')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(server.projects[0]!.facts_instructions).toBe('Write in Russian.'))
    await user.click(screen.getByRole('button', { name: 'Use the text of the farm' }))
    await waitFor(() => expect(server.projects[0]!.facts_instructions).toBe(''))
  })
})

describe('Suggestions', () => {
  it('groups unchanged imports and imports them with one button; each file can be read', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    const card = (await screen.findByRole('heading', { name: 'Suggestions (4)' })).closest('section') as HTMLElement
    expect(within(card).getByText('From the repository (2)')).toBeInTheDocument()
    await user.click(within(card).getAllByText('Read the file')[0]!)
    expect(within(card).getByLabelText('AGENTS.md')).toHaveTextContent('Run make test before you finish.')
    await user.click(within(card).getByRole('checkbox', { name: 'Import .claude/skills/go-style/SKILL.md' }))
    expect(within(card).getByRole('button', { name: 'Import 1 file' })).toBeInTheDocument()
    await user.click(within(card).getByRole('checkbox', { name: 'Import .claude/skills/go-style/SKILL.md' }))
    await user.click(within(card).getByRole('button', { name: 'Import 2 files' }))
    await waitFor(() => expect(server.r2.files.get(1)!.map((f) => f.path)).toEqual(['AGENTS.md']))
    expect(server.projects[0]!.skills.map((s) => s.name)).toEqual(['go-style'])
    expect(await within(card).findByText('Imported 2 files')).toBeInTheDocument() // one line, not one Approved row per file
    expect(within(card).queryByText('Approved')).not.toBeInTheDocument()
  })

  it('a fact that corrects another shows the old text, and Approve saves it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    const card = (await screen.findByRole('heading', { name: 'Suggestions (4)' })).closest('section') as HTMLElement
    expect(within(card).getByText('Updates an existing fact')).toBeInTheDocument()
    expect(within(card).getByLabelText('Existing fact')).toHaveTextContent('Migrations run with make migrate; the app does not run them at start.')
    expect(within(card).getByText('The Makefile and README agree.')).toBeInTheDocument()
    expect(within(card).getAllByRole('link', { name: 'task #150' })[0]).toHaveAttribute('href', '/tasks/150')
    const item = within(card).getByText('Updates an existing fact').closest('li') as HTMLElement
    await user.click(within(item).getByRole('button', { name: 'Approve' }))
    await waitFor(() => expect(server.r2.facts.get(1)!.find((f) => f.id === 1)!.body).toBe('Migrations run with make migrate, not at app start.'))
    expect(within(item).getByText('Approved')).toBeInTheDocument()
  })

  it('Edit opens the text and "Save and approve" saves the edited text; Approve all does not exist', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    const card = (await screen.findByRole('heading', { name: 'Suggestions (4)' })).closest('section') as HTMLElement
    expect(within(card).queryByRole('button', { name: /approve all/i })).not.toBeInTheDocument()
    const item = within(card).getByRole('button', { name: 'Help: Suggested rules' }).closest('li.suggest-item') as HTMLElement
    await user.click(within(item).getByRole('button', { name: 'Edit' }))
    const box = within(item).getByLabelText('Text to save')
    await user.clear(box)
    await user.type(box, 'Build with make build.')
    await user.click(within(item).getByRole('button', { name: 'Save and approve' }))
    await waitFor(() => expect(server.projects[0]!.instructions).toBe('Build with make build.'))
    expect(await within(item).findByText('Approved')).toBeInTheDocument()
  })

  it('Reject says Rejected without an undo, and a rejected fact can be added as a note', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    const card = (await screen.findByRole('heading', { name: 'Suggestions (4)' })).closest('section') as HTMLElement
    const item = within(card).getByText('Updates an existing fact').closest('li') as HTMLElement
    await user.click(within(item).getByRole('button', { name: 'Reject' }))
    expect(await within(item).findByText('Rejected')).toBeInTheDocument()
    expect(within(item).queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    await user.click(within(item).getByRole('button', { name: 'Add as a note' }))
    await waitFor(() => expect(server.r2.facts.get(1)!.map((f) => f.body)).toContain('Migrations run with make migrate, not at app start.'))
  })

  it('says when all are decided, and the tab count follows', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    const card = (await screen.findByRole('heading', { name: 'Suggestions (4)' })).closest('section') as HTMLElement
    await user.click(within(card).getByRole('button', { name: 'Import 2 files' }))
    for (const text of ['Updates an existing fact', 'Build with make build. Check with make lint and make test.']) {
      const item = within(card).getByText(text).closest('li') as HTMLElement
      await user.click(within(item).getByRole('button', { name: 'Reject' }))
      await within(item).findByText('Rejected')
    }
    expect(await within(card).findByText('All suggestions are decided.')).toBeInTheDocument()
    expect(server.r2.proposals.every((p) => p.status !== 'proposed')).toBe(true)
    await waitFor(() => expect(tabs().getByRole('link', { name: 'Memory' })).toBeInTheDocument())
  })

  it('an error stays on its item and the item stays open', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    server.r2.addProposal(1, 150, { kind: 'agent', name: 'db-expert', body: 'Answer schema questions.', meta: { description: 'Schema questions', tools: ['Read'] } })
    const card = (await screen.findByRole('heading', { name: 'Suggestions (5)' })).closest('section') as HTMLElement
    const item = within(card).getByText('Answer schema questions.').closest('li') as HTMLElement
    expect(within(item).getByText(/May use: Read/)).toBeInTheDocument()
    await user.click(within(item).getByRole('button', { name: 'Edit' }))
    const name = within(item).getByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'reviewer')
    await user.click(within(item).getByRole('button', { name: 'Save and approve' }))
    expect(await within(item).findByRole('alert')).toHaveTextContent('Use another name for the helper.')
    expect(within(item).getByRole('button', { name: 'Save and approve' })).toBeInTheDocument()
    expect(server.r2.proposals.find((p) => p.name === 'db-expert')!.status).toBe('proposed')
  })

  it('a long text is folded behind "Show all N lines"', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/memory')
    server.r2.addProposal(1, 150, { kind: 'setup_script', body: Array.from({ length: 30 }, (_, i) => `echo ${i + 1}`).join('\n') })
    const card = (await screen.findByRole('heading', { name: 'Suggestions (5)' })).closest('section') as HTMLElement
    expect(within(card).getByText('This script runs before every step of this project that may change files.')).toBeInTheDocument()
    const pre = within(card).getByLabelText('Setup script text')
    expect(pre.textContent!.split('\n')).toHaveLength(12)
    await user.click(within(card).getByRole('button', { name: 'Show all 30 lines' }))
    expect(pre.textContent!.split('\n')).toHaveLength(30)
  })

  it('a replaced skill shows a line diff', () => {
    const rows = lineDiff('a\nb\nc', 'a\nB\nc\nd')
    expect(rows.map((r) => `${r.kind}:${r.text}`)).toEqual(['same:a', 'del:b', 'add:B', 'same:c', 'add:d'])
    expect(lineDiff('', '').length).toBe(1)
  })

  it('renders a replaced skill with + and - lines', () => {
    const p: Proposal = {
      id: 9, kind: 'skill', name: 'go-style', body: 'one\ntwo', meta: {}, path: '', note: '', updates: null, replaces: 'one\nold', task: { id: 5, title: 'T' }, status: 'proposed', created_at: '2026-12-23T10:00:00Z',
    }
    render(
      <QueryClientProvider client={makeClient()}>
        <MemoryRouter>
          <Suggestions items={[p]} projectId={1} canDecide />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    const diff = screen.getByLabelText('Changes to the current text')
    expect(diff).toHaveTextContent('- old')
    expect(diff).toHaveTextContent('+ two')
  })
})

describe('Suggestions: an import that would replace your skill', () => {
  it('is a single suggestion with the difference and its buttons, not part of the import group', () => {
    const base = { body: 'one\ntwo', meta: {}, note: '', updates: null, task: { id: 5, title: 'T' }, status: 'proposed', created_at: '2026-12-23T10:00:00Z' } as const
    const items: Proposal[] = [
      { ...base, id: 9, kind: 'skill', name: 'go-style', path: '.claude/skills/go-style/SKILL.md', replaces: 'one\nOWN TEXT' },
      { ...base, id: 10, kind: 'skill', name: 'plain', path: '.claude/skills/plain/SKILL.md', replaces: '' },
    ]
    render(
      <QueryClientProvider client={makeClient()}>
        <MemoryRouter>
          <Suggestions items={items} projectId={1} canDecide />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    expect(screen.getByText('From the repository (1)')).toBeInTheDocument()
    expect(screen.queryByRole('checkbox', { name: 'Import .claude/skills/go-style/SKILL.md' })).not.toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Import .claude/skills/plain/SKILL.md' })).toBeInTheDocument()
    expect(screen.getByLabelText('Changes to the current text')).toHaveTextContent('- OWN TEXT')
    expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Edit' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reject' })).toBeInTheDocument()
  })
})

describe('Skills tab', () => {
  it('"Offer to agents" is saved with the text; an import shows where it came from', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/skills')
    server.handle('PUT', '/api/projects/1/skills/go-style', { body: 'description: Go\nUse tabs.' })
    server.handle('PUT', '/api/projects/1/skills/from-repo', { body: 'description: Imported\nx' })
    const imported = server.skillBodies.get('1/from-repo')!
    Object.assign(imported, { source_path: '.claude/skills/from-repo/SKILL.md', source_task: { id: 150, title: 'Set up project' }, offer: false })
    Object.assign(server.projects[0]!.skills.find((s) => s.name === 'from-repo')!, { source_path: imported.source_path, source_task: imported.source_task, offer: false })
    expect(await screen.findAllByRole('checkbox', { name: /Offer .* to agents/ })).toHaveLength(2)
    expect(screen.getByText(/from \.claude\/skills\/from-repo\/SKILL\.md/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Help: Skills' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'task #150' })).toHaveAttribute('href', '/tasks/150')
    expect(screen.getByRole('checkbox', { name: 'Offer go-style to agents' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: 'Offer from-repo to agents' })).not.toBeChecked()
    await user.click(screen.getByRole('checkbox', { name: 'Offer from-repo to agents' }))
    await waitFor(() => expect(server.skillBodies.get('1/from-repo')!.offer).toBe(true))
    const put = server.calls.filter((c) => c.method === 'PUT' && c.path === '/api/projects/1/skills/from-repo').pop()!
    expect(put.body).toEqual({ body: 'description: Imported\nx', offer: true })
  })

  it('a new skill sends no offer, so the server offers it', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/skills')
    await user.click(await screen.findByRole('button', { name: 'Add a skill' }))
    await user.type(screen.getByLabelText('Skill name'), 'go-style')
    await user.type(screen.getByLabelText('Skill text'), 'x')
    await user.click(screen.getByRole('button', { name: 'Save skill' }))
    await waitFor(() => expect(server.skillBodies.get('1/go-style')!.offer).toBe(true))
    expect(server.calls.find((c) => c.method === 'PUT' && c.path === '/api/projects/1/skills/go-style')!.body).toEqual({ body: 'x' })
  })
})

describe('Settings tab', () => {
  it('has no rules and no skills, and saving does not send the rules', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/settings')
    await screen.findByRole('heading', { name: 'Setup script' })
    expect(screen.queryByRole('heading', { name: 'Skills' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Project instructions')).not.toBeInTheDocument()
    server.projects[0]!.instructions = 'Rules written on the Memory tab'
    const script = screen.getByLabelText('Setup script')
    await user.clear(script)
    await user.type(script, 'make check')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(server.projects[0]!.setup_script).toBe('make check'))
    const sent = server.calls.find((c) => c.method === 'PATCH' && c.path === '/api/projects/1')!.body as Record<string, unknown>
    expect('instructions' in sent).toBe(false)
    expect(server.projects[0]!.instructions).toBe('Rules written on the Memory tab')
  })

  it('asks before leaving with changes that are not saved', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/settings')
    const script = await screen.findByLabelText('Setup script')
    await user.type(script, ' more')
    await user.click(tabs().getByRole('link', { name: 'Overview' }))
    expect(await screen.findByRole('dialog', { name: 'Leave without saving?' })).toBeInTheDocument()
  })
})

describe('Connections', () => {
  it('has the title Connections and Git accounts as its first section', async () => {
    renderApp('/connections')
    expect(await screen.findByRole('heading', { level: 1, name: 'Connections' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: 'Git accounts' })).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Connect GitHub or GitLab' })).toBeInTheDocument()
    expect(document.body).not.toHaveTextContent(/Version \d/)
  })

  it('the old address redirects', async () => {
    renderApp('/git-accounts')
    expect(await screen.findByRole('heading', { level: 1, name: 'Connections' })).toBeInTheDocument()
  })
})

describe('New task: suggest facts', () => {
  const fill = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Fix the login redirect')
    await screen.findByText('Starts right away')
  }

  it('starts from the project default and sends null until the person touches the box', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    await fill(user)
    const box = screen.getByRole('checkbox', { name: /Suggest facts for project memory/ })
    expect(box).toBeChecked()
    expect(screen.getByRole('button', { name: 'Help: Suggested facts' })).toBeInTheDocument() // "Nothing is saved until you approve it."
    await user.click(screen.getByRole('button', { name: 'Start task' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(true))
    expect(server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')!.body).toMatchObject({ suggest_facts: null })
  })

  it('an unchecked box sends false, and a project whose default is off starts unchecked', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    await fill(user)
    await user.click(screen.getByRole('checkbox', { name: /Suggest facts for project memory/ }))
    await user.click(screen.getByRole('button', { name: 'Start task' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(true))
    expect(server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')!.body).toMatchObject({ suggest_facts: false })
  })

  it('follows the project when another one is chosen', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    server.projects[1]!.suggest_facts = false
    await fill(user)
    await user.selectOptions(screen.getByRole('combobox', { name: 'Project' }), 'game')
    expect(screen.getByRole('checkbox', { name: /Suggest facts for project memory/ })).not.toBeChecked()
  })
})

describe('Task page', () => {
  it('shows the suggestions of the task on the Result tab, before the checks, with decisions', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/150?tab=result')
    const card = (await screen.findByRole('heading', { name: 'Suggested for the project memory' })).closest('section') as HTMLElement
    expect(within(card).getByText('Nothing is saved until you approve it.')).toBeInTheDocument()
    expect(within(card).queryByText(/from task #150/)).not.toBeInTheDocument() // it is this task's own page
    const item = within(card).getByText('Updates an existing fact').closest('li') as HTMLElement
    await user.click(within(item).getByRole('button', { name: 'Approve' }))
    await waitFor(() => expect(server.r2.proposals.find((p) => p.id === 1)!.status).toBe('approved'))
    expect((await within(card).findAllByText('Approved')).length).toBeGreaterThan(0)
  })

  it('a task that is still running shows its suggestions without buttons', async () => {
    const { server } = renderApp('/tasks/127?tab=result')
    server.r2.addProposal(1, 127, { kind: 'fact', body: 'A fact of a running task.' })
    const card = (await screen.findByRole('heading', { name: 'Suggested for the project memory' })).closest('section') as HTMLElement
    expect(within(card).getByText('A fact of a running task.')).toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
    expect(within(card).getByText('You can decide when the task is completed or waits for your approval.')).toBeInTheDocument()
  })

  it('marks a function task in the header', async () => {
    renderApp('/tasks/150')
    await screen.findByRole('heading', { level: 1, name: /Set up project/ })
    await waitFor(() => expect(document.querySelector('.task-meta .action-mark')).toHaveTextContent('Set up project'))
  })

  const checkStep = (over: Partial<StepDetail> = {}): StepDetail => ({
    id: 9001, key: 'look', type: 'check', name: 'Look at the site', profile: 'claude', status: 'passed', attempt: 1, loops_used: 0, phase: null, idle_s: null,
    blocking: false, found_problems: true, component: 'Tester', files: 'scratch', machine_runs: [],
    runs: [{
      attempt: 1, worker: null, status: 'rejected', started_at: null, finished_at: null, duration_s: 40, exit_code: null, reason_code: null, message: null,
      review: { verdict: 'changes', remarks: 'The **save** button does nothing.' }, question: null, answer: null, log_size: 0, log_truncated: false, model: 'claude-opus-5-6',
    }],
    ...over,
  })

  it('a check that only reports shows an amber mark, the words, and the remarks as markdown', async () => {
    const { server } = renderApp('/tasks/128?tab=result')
    server.task(128)!.steps.splice(1, 0, checkStep())
    const checks = (await screen.findByRole('heading', { name: 'Checks' })).closest('section') as HTMLElement
    const row = (await within(checks).findByText('Look at the site')).closest('li') as HTMLElement
    expect(within(row).getByText(/Found problems \(only reports\)/)).toBeInTheDocument()
    expect(row.querySelector('.check-mark.warn')).not.toBeNull()
    await waitFor(() => expect(row.querySelector('.check-remarks strong')).toHaveTextContent('save')) // the markdown renderer loads on first use
  })

  it('a blocking tester that found problems says so without "only reports"', async () => {
    const { server } = renderApp('/tasks/128?tab=result')
    server.task(128)!.steps.splice(1, 0, checkStep({ blocking: true, found_problems: false }))
    const checks = (await screen.findByRole('heading', { name: 'Checks' })).closest('section') as HTMLElement
    const row = (await within(checks).findByText('Look at the site')).closest('li') as HTMLElement
    expect(within(row).getByText(/^Found problems/)).not.toHaveTextContent('only reports')
    expect(row.querySelector('.check-mark.bad')).not.toBeNull()
  })

  it('groups screenshots by step when two steps have some, and not when one does', async () => {
    const { server } = renderApp('/tasks/128?tab=result')
    const t = server.task(128)!
    t.steps.splice(1, 0, checkStep({ found_problems: false }))
    t.artifacts = [
      { id: 1, name: 'before.png', content_type: 'image/png', size: 10, step_key: 'code', attempt: 1 },
      { id: 2, name: 'after.png', content_type: 'image/png', size: 10, step_key: 'look', attempt: 1 },
    ]
    const shots = (await screen.findByRole('heading', { name: 'Screenshots (2)' })).closest('section') as HTMLElement
    expect(within(shots).getByRole('heading', { level: 3, name: 'Code' })).toBeInTheDocument()
    expect(within(shots).getByRole('heading', { level: 3, name: 'Look at the site' })).toBeInTheDocument()
  })

  it('opens a screenshot over the window, at full size on a click, and moves with the arrow keys', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/128?tab=result')
    server.task(128)!.artifacts = [
      { id: 1, name: 'before.png', content_type: 'image/png', size: 10, step_key: 'code', attempt: 1 },
      { id: 2, name: 'after.png', content_type: 'image/png', size: 10, step_key: 'code', attempt: 1 },
    ]
    await user.click(await screen.findByRole('button', { name: /before\.png/ }))
    const d = screen.getByRole('dialog', { name: 'before.png' })
    expect(d).toHaveClass('dialog-full')
    expect(within(d).getByRole('link', { name: 'Open in a new tab' })).toHaveAttribute('target', '_blank')
    await user.keyboard('{ArrowRight}')
    expect(screen.getByRole('dialog', { name: 'after.png' })).toBeInTheDocument()
    await user.keyboard('{ArrowLeft}')
    await user.click(within(d).getByRole('button', { name: 'Show at full size' }))
    expect(within(d).getByRole('button', { name: 'Fit to the window' })).toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('shows the model by its label with the full ID in small text on the Details tab', async () => {
    const { server } = renderApp('/tasks/128?tab=details')
    server.task(128)!.steps[0]!.runs[0]!.model = 'claude-opus-5-6'
    expect(await screen.findByText(/Model: Opus 5\.6/)).toBeInTheDocument()
    expect(screen.getByText('claude-opus-5-6')).toHaveClass('model-id')
    expect(screen.getByText('Suggest facts')).toBeInTheDocument()
  })
})

describe('Worker page', () => {
  it('a worker one revision behind gets a quiet notice with the update command, and no alert', async () => {
    const { server } = renderApp('/workers/1')
    server.workers[0]!.outdated = true
    server.workers[0]!.outdated_text = 'An update is available. Until then this worker cannot run tests with a prompt or project functions.'
    server.workers[0]!.update_command = 'curl -fsSL https://farm.example.ts.net/install.sh | sh'
    const notice = (await screen.findByText('An update is available')).closest('.notice') as HTMLElement
    expect(notice).toHaveTextContent('Until then this worker cannot run tests with a prompt or project functions.')
    expect(within(notice).getByText('curl -fsSL https://farm.example.ts.net/install.sh | sh')).toBeInTheDocument()
    expect(screen.queryByText('This worker needs an update')).not.toBeInTheDocument()
    expect(notice).not.toHaveAttribute('role', 'alert')
  })

  it('says whether the worker has a browser and how to add it', async () => {
    renderApp('/workers/1')
    expect(await screen.findByText('No. To add it, run farm-node setup --browser on this machine.')).toBeInTheDocument()
    expect(screen.getByText('Abilities').closest('dt')!.nextElementSibling).toHaveTextContent('Docker, repositories on its own disk')
  })

  it('a worker with a browser says Yes', async () => {
    const { server } = renderApp('/workers/1')
    server.workers[0]!.capabilities = ['docker', 'browser']
    expect((await screen.findByText('Browser')).nextElementSibling).toHaveTextContent('Yes')
    expect(screen.getByText('Abilities').closest('dt')!.nextElementSibling).toHaveTextContent('Docker')
    expect(screen.getByText('Abilities').closest('dt')!.nextElementSibling).not.toHaveTextContent('browser')
  })
})
