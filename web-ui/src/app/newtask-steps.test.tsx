// Steps inside New task: the list, the settings of a step and what is sent with the task, against the mock API.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { renderApp } from '../test-utils'
import type { Spec } from '../api/types'

// whole pages against the mock: slow when the machine is busy with other test files
vi.setConfig({ testTimeout: 30_000 })

const names = (list: HTMLElement) => [...list.querySelectorAll('.step-select .step-name')].map((n) => n.textContent)
const note = () => document.querySelector('.step-note') as HTMLElement
const add = async (user: ReturnType<typeof userEvent.setup>, item: RegExp) => {
  await user.click(screen.getByRole('button', { name: 'Add a step' }))
  await user.click(await screen.findByRole('menuitem', { name: item }))
}
const more = (user: ReturnType<typeof userEvent.setup>) => user.click(screen.getByRole('button', { name: /^More/ }))
const panel = () => within(screen.getByRole('complementary', { name: 'Task summary' }))

describe('New task: the steps', () => {
  it('goes red when the chosen worker cannot run a step', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Anything')
    await screen.findByText('Starts right away')
    await user.selectOptions(screen.getByLabelText('Worker'), 'office-linux')
    expect(await screen.findAllByText('No worker can run Code')).toHaveLength(2) // the side panel and the settings of the step
    expect(screen.getAllByText('1 problem').length).toBeGreaterThan(0) // the row of the step
    expect(panel().getByRole('button', { name: 'Add to queue anyway' })).toBeInTheDocument()
  })

  it('edits steps for this task only, and can undo', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    expect(names(list)).toEqual(['Code', 'Review', 'Approve', 'Pull request'])
    await add(user, /^Script check/)
    expect(names(list)).toEqual(['Code', 'Tests', 'Review', 'Approve', 'Pull request'])
    // the new check: an empty script with the placeholder, 1 slot, back to Code, 3 times
    const script = screen.getByLabelText('Script')
    expect(script).toHaveValue('')
    expect(script).toHaveAttribute('placeholder', 'make test')
    expect(screen.getByText('Write a script.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^More/ })).toHaveTextContent('1 slot, no secrets')
    expect(screen.getByLabelText('If it finds problems')).toHaveDisplayValue('Back to Code')
    expect(screen.getByLabelText('Times')).toHaveValue('3')
    await user.type(script, 'make check')
    expect(screen.getByText('Changed for this task only. The saved pipeline stays as it is.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Undo changes' }))
    expect(names(list)).toEqual(['Code', 'Review', 'Approve', 'Pull request'])
    expect(screen.queryByText('Changed for this task only. The saved pipeline stays as it is.')).not.toBeInTheDocument()
  })

  it('removes any step, Approve and Pull request too, with undo', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    for (const step of ['Review', 'Approve', 'Pull request']) await user.click(screen.getByRole('button', { name: `Remove ${step}` }))
    expect(names(list)).toEqual(['Code'])
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(names(list)).toEqual(['Code', 'Pull request'])
  })

  it('does not start while a field holds a text that cannot be its value, and forgets it with another pipeline', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Anything')
    await screen.findByText('Starts right away')
    await more(user)
    await user.clear(screen.getByLabelText('Slots'))
    await user.type(screen.getByLabelText('Slots'), '0')
    expect(await panel().findByText('Fix 1 problem to start')).toBeInTheDocument()
    expect(panel().getByRole('button', { name: /Start task|Add to queue/ })).toBeDisabled()
    // the other pipeline also has a step "code": the text of the first one does not appear there
    await user.selectOptions(screen.getByLabelText('Pipeline'), 'Quick fix')
    expect(await panel().findByText('Starts right away')).toBeInTheDocument()
    await more(user)
    expect(screen.getByLabelText('Slots')).toHaveValue('1')
  })

  it('moves with Alt and an arrow, says what happened, and keeps the focus on the step', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    await add(user, /^Script check/)
    const row = within(list).getByRole('button', { name: /^Tests/ })
    expect(row).toHaveFocus()
    await user.keyboard('{Alt>}{ArrowDown}{/Alt}')
    expect(names(list)).toEqual(['Code', 'Review', 'Tests', 'Approve', 'Pull request'])
    expect(note()).toHaveTextContent('Tests moved to position 3 of 5.')
    expect(within(list).getByRole('button', { name: /^Tests/ })).toHaveFocus()
    // it may go anywhere, also behind the pull request: the way back is cut there
    await user.keyboard('{Alt>}{ArrowDown}{ArrowDown}{/Alt}')
    expect(names(list).at(-1)).toBe('Tests')
    expect(note()).toHaveTextContent('Tests moved to position 5 of 5. Tests no longer goes back.')
  })

  it('a planner is a step like any other: there is no "Plan first" box', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    expect(screen.queryByRole('checkbox', { name: /Plan first/ })).not.toBeInTheDocument()
    await add(user, /^Planner/)
    await user.keyboard('{Alt>}{ArrowUp}{/Alt}')
    expect(names(list)).toEqual(['Planner', 'Code', 'Review', 'Approve', 'Pull request'])
    expect(screen.getByText('Changed for this task only. The saved pipeline stays as it is.')).toBeInTheDocument()
  })

  it('Enter in a field of a step does not start the task', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Anything')
    await screen.findByText('Starts right away')
    await user.type(screen.getByLabelText('Step name'), ' it{Enter}')
    await more(user)
    await user.type(screen.getByLabelText('Slots'), '{Enter}')
    await user.type(screen.getByLabelText('Secrets'), 'NEW_ONE{Enter}')
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(false)
  })

  it('problems and warnings of the preview stand at the step: a secret this project does not have is red', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=2')
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Anything')
    await more(user)
    const secrets = screen.getByLabelText('Secrets')
    await user.type(secrets, 'NOPE{Enter}')
    expect(await screen.findByText('The secret NOPE is not set in this project. Add it in the project settings.', { selector: '.field-error' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Open the secrets of the project/ })).toHaveAttribute('href', '/projects/2/settings')
    await user.click(screen.getByRole('button', { name: 'Remove Approve' }))
    expect(within(await screen.findByRole('region', { name: 'Warnings' })).getByText(/runs without your approval/)).toBeInTheDocument()
  })

  it('shows model, effort, skills and helpers, and sends them with the task', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    server.projects[0]!.skills = [{ name: 'go-style', description: 'How we write Go', updated_at: new Date().toISOString(), offer: false, source_path: '', source_task: null }]
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Use a skill')
    // Claude: the models of the program with their versions, older ones in a group, "Other model..." last
    const model = screen.getByLabelText('Model')
    const labels = within(model).getAllByRole('option').map((o) => o.textContent)
    expect(labels.slice(0, 4)).toEqual(['Opus 5.6', 'Sonnet 5.6', 'Haiku 5.5', 'Fable 5.2'])
    await waitFor(() => expect(model).toHaveDisplayValue('Sonnet 5.6')) // the Coder's own model, not "default"
    expect(labels.at(-1)).toBe('Other model...')
    expect(within(model).queryByRole('option', { name: 'GPT-6.3 Astra' })).not.toBeInTheDocument()
    await user.selectOptions(model, 'Opus 5.6')
    expect(screen.getByText('claude-opus-5-6')).toBeInTheDocument() // the full ID under the field
    await user.selectOptions(screen.getByLabelText('Effort'), 'High')
    await more(user)
    expect(screen.getByRole('checkbox', { name: /Researcher/ })).toBeChecked()
    await user.click(screen.getByRole('checkbox', { name: /Adviser/ }))
    await user.click(screen.getByLabelText('Skills'))
    await user.click(await screen.findByRole('option', { name: /go-style/ }))
    expect(screen.getByRole('button', { name: 'Remove go-style' })).toBeInTheDocument()
    await screen.findByText('Starts right away')
    await user.click(panel().getByRole('button', { name: 'Start task' }))
    await screen.findByRole('heading', { name: /Use a skill/ })
    const post = server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')!
    const code = (post.body as { pipeline: { steps: Record<string, unknown>[] } }).pipeline.steps[0]!
    expect(code).toMatchObject({ model: 'claude-opus-5-6', effort: 'high', skills: ['go-style'], subagents: ['researcher'] })
  })

  it('Codex gets the Codex models and no helpers', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await more(user)
    expect(await screen.findByRole('checkbox', { name: /Researcher/ })).toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Runs with'), 'codex')
    const options = within(screen.getByLabelText('Model')).getAllByRole('option').map((o) => o.textContent)
    expect(options).toContain('GPT-6.3 Astra')
    expect(options).not.toContain('Opus 5.6')
    expect(screen.queryByRole('checkbox', { name: /Researcher/ })).not.toBeInTheDocument()
  })
})

describe('the step editor: tools', () => {
  it('every step that runs an agent has the Browser ticked; an approval has none', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/new?project=1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    const group = () => screen.queryByRole('group', { name: 'Tools' })
    // Code: the browser is on, and any worker may take the step
    expect(within(group()!).getByRole('checkbox', { name: 'Browser' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: 'Only on a worker with a browser' })).not.toBeChecked()
    // ticking the second box asks for a worker with a browser, and the card says so
    await user.click(screen.getByRole('checkbox', { name: 'Only on a worker with a browser' }))
    expect(within(list.querySelector('[data-step="code"]') as HTMLElement).getByText('browser')).toBeInTheDocument()
    // Review: the same fields, its own values
    await user.click(within(list).getByRole('button', { name: /^Review/ }))
    expect(screen.getByRole('checkbox', { name: 'Browser' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: 'Only on a worker with a browser' })).not.toBeChecked()
    // unticking the browser removes the second box and writes browser: false
    await user.click(screen.getByRole('checkbox', { name: 'Browser' }))
    expect(screen.getByRole('checkbox', { name: 'Browser' })).not.toBeChecked()
    expect(screen.queryByRole('checkbox', { name: 'Only on a worker with a browser' })).not.toBeInTheDocument()
    // Approve runs no agent
    await user.click(within(list).getByRole('button', { name: /^Approve/ }))
    expect(group()).not.toBeInTheDocument()
    // Code: unticking removes the worker rule too, ticking again brings the box back without it
    await user.click(within(list).getByRole('button', { name: /^Code/ }))
    await user.click(screen.getByRole('checkbox', { name: 'Browser' }))
    await user.click(screen.getByRole('checkbox', { name: 'Browser' }))
    expect(screen.getByRole('checkbox', { name: 'Only on a worker with a browser' })).not.toBeChecked()
    await user.type(screen.getByLabelText('What should be done, and why?'), 'Look at the page')
    await screen.findByText('Starts right away')
    await user.click(panel().getByRole('button', { name: 'Start task' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(true))
    const sent = (server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')!.body as { pipeline: Spec }).pipeline.steps
    expect(sent.find((x) => x.id === 'code')).toMatchObject({ needs: [] })
    expect(sent.find((x) => x.id === 'code')!.browser).toBeUndefined()
    expect(sent.find((x) => x.id === 'review')).toMatchObject({ needs: [], browser: false })
  })

  it('unticking the Browser removes the worker rule from needs', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    await user.click(screen.getByRole('checkbox', { name: 'Only on a worker with a browser' }))
    expect(within(list.querySelector('[data-step="code"]') as HTMLElement).getByText('browser')).toBeInTheDocument()
    await user.click(screen.getByRole('checkbox', { name: 'Browser' }))
    expect(within(list.querySelector('[data-step="code"]') as HTMLElement).queryByText('browser')).not.toBeInTheDocument()
  })
})

describe('the step editor: the test step and the component', () => {
  async function addCheck(path = '/tasks/new?project=1') {
    const user = userEvent.setup()
    const r = renderApp(path)
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await add(user, /^Script check/)
    return { user, ...r }
  }

  it('one form for every case: a script, a prompt, or both; neither says what to do', async () => {
    const { user } = await addCheck()
    expect(screen.getByText('This runs before you approve the changes. Do not deploy to production here.')).toBeInTheDocument()
    expect(screen.queryByText(/Use it to build, start or deploy/)).not.toBeInTheDocument() // behind the "?"
    expect(screen.getByRole('button', { name: 'Help: Script' })).toBeInTheDocument()
    expect(screen.getByText('Write a script.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Runs with')).not.toBeInTheDocument() // no agent without a prompt
    expect(screen.queryByRole('checkbox', { name: 'Browser' })).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Script'), 'make check')
    expect(screen.queryByText('Write a script.')).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('What to test'), 'Open the page')
    expect(screen.getByLabelText('Runs with')).toBeInTheDocument()
    expect(screen.getByLabelText('Model')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Browser' })).toBeInTheDocument()
    expect(screen.getByLabelText('Component')).toHaveDisplayValue('Tester')
    await more(user)
    expect(screen.getByRole('group', { name: 'Helpers' })).toBeInTheDocument()
    await user.type(screen.getByLabelText('Secrets'), 'TEST_KEY{Enter}')
    expect(screen.getByText(/The agent can read this step's secrets and reach the internet\. Use test accounts and test addresses\./)).toBeInTheDocument()
  })

  it('"If it finds problems": back to Code, stop, or only report; the row shows it', async () => {
    const { user, server } = await addCheck()
    const list = screen.getByRole('list', { name: 'Pipeline steps' })
    await user.type(screen.getByLabelText('What to test'), 'Look at it')
    await user.click(screen.getByRole('checkbox', { name: 'Only on a worker with a browser' }))
    const fail = screen.getByLabelText('If it finds problems')
    expect(within(fail).getAllByRole('option').map((o) => o.textContent)).toEqual([
      'Back to Code',
      'Stop the task',
      'Only report',
    ])
    const tests = list.querySelector('[data-step="test"]') as HTMLElement
    expect(within(tests).getByText('back to Code, 3x')).toBeInTheDocument()
    expect(within(tests).getByText('browser')).toBeInTheDocument()
    await user.selectOptions(fail, 'Only report')
    const card = list.querySelector('[data-step="test"]') as HTMLElement
    expect(within(card).getByText('only reports')).toBeInTheDocument()
    expect(within(card).queryByText(/back to Code/)).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('What should be done, and why?'), 'Try it')
    await screen.findByText('Starts right away')
    await user.click(within(screen.getByRole('complementary', { name: 'Task summary' })).getByRole('button', { name: 'Start task' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/tasks')).toBe(true))
    const sent = (server.calls.find((c) => c.method === 'POST' && c.path === '/api/tasks')!.body as { pipeline: Spec }).pipeline.steps.find((s) => s.type === 'check')!
    expect(sent).toMatchObject({ blocking: false, on_fail: null, needs: ['browser'], prompt: 'Look at it', profile: 'claude' })
  })

  it('clearing the prompt clears the agent settings with it', async () => {
    const { user } = await addCheck()
    await user.type(screen.getByLabelText('What to test'), 'x')
    await user.selectOptions(screen.getByLabelText('Model'), 'Haiku 5.5')
    await user.click(screen.getByRole('checkbox', { name: 'Browser' }))
    await user.clear(screen.getByLabelText('What to test'))
    expect(screen.queryByLabelText('Runs with')).not.toBeInTheDocument()
    expect(within(screen.getByRole('list', { name: 'Pipeline steps' })).queryByText('browser')).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('What to test'), 'again')
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('Sonnet 5.6') // the Tester's own again
    expect(screen.getByRole('checkbox', { name: 'Browser' })).not.toBeChecked()
  })

  it('the settings of an agent step name its component, with its page and the whole prompt one click away', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    await user.click(within(list).getByRole('button', { name: /^Review/ }))
    expect(screen.getByLabelText('Component')).toHaveDisplayValue('Reviewer')
    expect(screen.getByRole('link', { name: /Open Reviewer/ })).toHaveAttribute('href', '/projects/1/agents/reviewer')
    await user.click(screen.getByRole('button', { name: 'Preview prompt' }))
    const dialog = await screen.findByRole('dialog', { name: 'Prompt of Review' })
    await user.click(within(dialog).getByRole('button', { name: 'Close' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('the model picker shows what the component runs on, with the full ID and where it comes from', async () => {
    const { server } = renderApp('/tasks/new?project=1')
    server.agents.set(null, 'coder', { model: 'claude-opus-5-6', effort: 'high' })
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByLabelText('Model')).toHaveDisplayValue('Opus 5.6'))
    expect(screen.getByText('claude-opus-5-6').parentElement).toHaveTextContent('claude-opus-5-6, from Coder')
    expect(screen.getByLabelText('Effort')).toHaveDisplayValue('High')
    expect(within(screen.getByRole('list', { name: 'Pipeline steps' })).getByText('Coder, Opus 5.6, high')).toBeInTheDocument()
  })
})
