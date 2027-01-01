import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

const buttons = () => within(document.querySelector('.task-actions') as HTMLElement).getAllByRole('button').map((b) => b.textContent)

describe('Task page', () => {
  it('shows exactly the actions the server sends, primary named by effect', async () => {
    renderApp('/tasks/128')
    expect(await screen.findByRole('heading', { name: /Refund endpoint returns 500/ })).toBeInTheDocument()
    expect(buttons()).toEqual(['Create PR', 'Send back', 'Cancel task'])
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    expect(screen.getAllByText('Needs you').length).toBeGreaterThan(0)
  })

  it('lists changed tests separately from code and warns about them', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128')
    await user.click(await screen.findByText('Code changes')) // the diff loads on the first open
    const code = await screen.findByRole('region', { name: 'Code' })
    const tests = screen.getByRole('region', { name: 'Tests changed' })
    expect(within(code).getByText('internal/refunds/handler.go')).toBeInTheDocument()
    expect(within(code).queryByText('internal/refunds/handler_test.go')).not.toBeInTheDocument()
    expect(within(tests).getByText('internal/refunds/handler_test.go')).toBeInTheDocument()
    expect(screen.getAllByText('Tests were changed').length).toBeGreaterThan(0)
    expect(within(code).getByText('Binary file, not shown.')).toBeInTheDocument()
    // added and removed lines are marked with words for screen readers, not colour only
    expect(within(code).getAllByLabelText('added').length).toBeGreaterThan(0)
    expect(within(code).getAllByLabelText('removed').length).toBeGreaterThan(0)
  })

  it('approve goes on at once: no countdown, no Undo', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/128')
    await user.click(await screen.findByRole('button', { name: 'Create PR' }))
    await waitFor(() => expect(server.task(128)!.status).toBe('completed'))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Create PR' })).not.toBeInTheDocument())
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
    expect(screen.queryByText(/in \d+ s$/)).not.toBeInTheDocument()
  })

  it('tells the user when the diff changed under them', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/128')
    await screen.findByRole('button', { name: 'Create PR' })
    server.task(128)!.patch_sha256 = 'sha-new' // the agent pushed a newer diff after the page loaded
    await user.click(screen.getByRole('button', { name: 'Create PR' }))
    expect(await screen.findByText('The changes were updated')).toBeInTheDocument()
  })

  it('send back needs a note', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128')
    await user.click(await screen.findByRole('button', { name: 'Send back' }))
    const submit = screen.getAllByRole('button', { name: 'Send back' }).pop()!
    expect(submit).toBeDisabled()
    await user.type(screen.getByLabelText('What should the agent change?'), 'Also cover the empty list')
    expect(submit).toBeEnabled()
    await user.click(submit)
    expect(await screen.findByText('Queued')).toBeInTheDocument()
  })

  it('shows the agent questions in a card above the tracker and sends the answers', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/129')
    expect(await screen.findByRole('heading', { name: 'The agent has 2 questions' })).toBeInTheDocument()
    expect(screen.getByRole('group', { name: /How long should rate-limit counters be kept/ })).toBeInTheDocument()
    expect(buttons()).toEqual(['Cancel task']) // answering happens in the card
    const send = screen.getByRole('button', { name: 'Send answers' })
    expect(send).toBeDisabled()
    expect(screen.getByText('0 of 2 answered')).toBeInTheDocument()
    // the details are closed until asked for
    expect(screen.getByText('Details', { selector: 'summary' }).closest('details')).not.toHaveAttribute('open')
    expect(screen.getByText('(recommended)')).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: /24 hours/ }))
    const second = screen.getByRole('group', { name: /Should locked-out users get an email/ })
    await user.click(within(second).getByRole('radio', { name: 'Other' }))
    await user.type(within(second).getByRole('textbox'), 'Yes, one email')
    expect(screen.getByText('2 of 2 answered')).toBeInTheDocument()
    await user.click(send)
    expect(await screen.findByText('Running')).toBeInTheDocument()
    expect(server.task(129)!.questions).toEqual([])
    expect(screen.queryByRole('heading', { name: /questions/ })).not.toBeInTheDocument()
  })

  it('keeps an unsent answer in the browser and offers Decide yourself', async () => {
    const user = userEvent.setup()
    localStorage.clear()
    const first = renderApp('/tasks/129')
    await user.click((await screen.findAllByRole('radio', { name: 'Decide yourself' }))[0]!)
    await waitFor(() => expect(Object.keys(localStorage).some((k) => k.startsWith('farm:answers:129'))).toBe(true))
    first.client.clear()
    document.body.innerHTML = ''
    renderApp('/tasks/129')
    expect(await screen.findByText('1 of 2 answered')).toBeInTheDocument()
    localStorage.clear()
  })

  it('shows the questions of a blocked task read only, next to Send back and Retry', async () => {
    const { server } = renderApp('/tasks/129')
    await screen.findByRole('heading', { name: 'The agent has 2 questions' })
    const t = server.task(129)!
    t.status = 'failed'
    t.human_reason = null
    t.failure_code = 'blocked'
    t.failure_message = 'The agent could not continue: How long should rate-limit counters be kept?'
    t.actions = ['send_back', 'retry']
    t.question = null
    server.emit('task', { id: 129 })
    expect(await screen.findByRole('heading', { name: /The agent could not continue: 2 questions/ })).toBeInTheDocument()
    expect(screen.queryByRole('radio')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Send answers?/ })).not.toBeInTheDocument()
    expect(buttons()).toEqual(['Retry', 'Send back'])
  })

  it('explains a lost worker and offers the two server actions', async () => {
    renderApp('/tasks/134')
    expect(await screen.findByText('The worker went away while this step was running')).toBeInTheDocument()
    expect(buttons()).toEqual(['Keep waiting', 'Retry on another worker', 'Cancel task'])
  })

  it('explains a failure and what to do next', async () => {
    renderApp('/tasks/130')
    expect(await screen.findByText('Tests failed 4 times, agent stopped')).toBeInTheDocument()
    expect(screen.getByText(/send it back with your own notes/)).toBeInTheDocument()
    expect(buttons()).toEqual(['Retry', 'Send back', 'Cancel task'])
  })

  it('a running task offers only Cancel and shows a live log', async () => {
    renderApp('/tasks/127')
    expect(await screen.findByRole('heading', { name: /Card spending limits/ })).toBeInTheDocument()
    expect(buttons()).toEqual(['Cancel task'])
    const log = await screen.findByLabelText(/^Log of/)
    await waitFor(() => expect(log.textContent).toContain('working on'))
    expect(screen.getByText('Live')).toBeInTheDocument()
  })

  it('warns in amber when there has been no output for a long time', async () => {
    renderApp('/tasks/131')
    expect(await screen.findByText(/No output for 13 min/)).toBeInTheDocument()
  })

  it('shows the PR link on a finished task and no buttons', async () => {
    renderApp('/tasks/133?tab=details')
    const link = await screen.findByRole('link', { name: /Open the pull request/ })
    expect(link).toHaveAttribute('href', 'https://github.com/example/dotfiles/pull/84')
    expect(document.querySelector('.task-actions')).toBeNull()
  })

  it('handles a missing task', async () => {
    renderApp('/tasks/9999')
    expect(await screen.findByText('This task does not exist')).toBeInTheDocument()
  })

  it('shows loading, then the details tab', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128')
    await user.click(await screen.findByRole('tab', { name: 'Details' }))
    expect(await screen.findByText('Done when')).toBeInTheDocument()
    expect(screen.getByText('Ask me')).toBeInTheDocument()
  })

  it('shows the tokens by model in the details, and not also as one line in the Task card', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128') // 128 is not divisible by 3: two models with a split
    await user.click(await screen.findByRole('tab', { name: 'Details' }))
    expect(await screen.findByRole('heading', { name: 'Tokens' })).toBeInTheDocument()
    expect(screen.getByRole('columnheader', { name: 'Cache read' })).toBeInTheDocument()
    expect(screen.getAllByText('Total').length).toBe(1)
    expect(screen.queryByText(/ in, .* out$/)).not.toBeInTheDocument()
  })

  it('opens on Result with the report, the farm checks and a closed code section', async () => {
    renderApp('/tasks/133')
    expect(await screen.findByRole('tab', { name: 'Result', selected: true })).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Rate limiting added to the login route' })).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Checks run' })).toBeInTheDocument() // formatted markdown
    expect(screen.getByText('Details', { selector: 'summary' }).closest('details')).not.toHaveAttribute('open')
    expect(screen.getByText('Code changes').closest('details')).not.toHaveAttribute('open')
  })

  it('says so when the agent wrote no report, and keeps ?tab=diff as the Result tab', async () => {
    renderApp('/tasks/128?tab=diff')
    expect(await screen.findByRole('tab', { name: 'Result', selected: true })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Diff' })).not.toBeInTheDocument()
  })

  it('labels a last message as such', async () => {
    const { server } = renderApp('/tasks/133')
    await screen.findByText('Code changes')
    const t = server.task(133)!
    t.report = { ...t.report!, source: 'final_message', title: 'x', body: 'The query scans the table.', details: '' }
    server.emit('task', { id: 133 })
    expect(await screen.findByText('The agent did not write a report. This is its last message.')).toBeInTheDocument()
  })

  it('draws the pipeline as a progress list and opens a step log from it, with the step in the address', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128')
    const list = await screen.findByRole('list', { name: 'Pipeline progress' })
    const items = within(list).getAllByRole('listitem')
    expect(items.length).toBeGreaterThan(2)
    const first = within(items[0]!).getByRole('button')
    expect(first).toHaveAccessibleName(/Show log$/)
    await user.click(first)
    expect(await screen.findByRole('tab', { name: 'Log', selected: true })).toBeInTheDocument()
    expect(first).toHaveAttribute('aria-pressed', 'true')
    expect(await screen.findByLabelText(/^Log of/)).toBeInTheDocument()
  })

  it('shows a skipped step as skipped, in words', async () => {
    const { server } = renderApp('/tasks/128')
    await screen.findByRole('list', { name: 'Pipeline progress' })
    const t = server.task(128)!
    t.segments = t.segments.map((s, i) => (i === 1 ? 'skipped' : s))
    t.steps[1]!.status = 'skipped'
    server.emit('task', { id: 128 })
    expect(await screen.findByText('Skipped')).toBeInTheDocument()
  })

  it('tells what to do for no_changes and time_limit', async () => {
    const { server } = renderApp('/tasks/130')
    await screen.findByText('Tests failed 4 times, agent stopped')
    const t = server.task(130)!
    t.failure_code = 'time_limit'
    server.emit('task', { id: 130 })
    expect(await screen.findByText(/Retry it and choose a higher time limit/)).toBeInTheDocument()
    expect(screen.queryByText(/Retry with a longer time limit/)).not.toBeInTheDocument()
  })
})
