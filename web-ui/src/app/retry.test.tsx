import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'
import type { TaskDetail } from '../api/types'
import type { MockResponse } from '../mock/server'
import { llmNode } from '../mock/llm'

const actions = () => within(document.querySelector('.task-actions') as HTMLElement)
const dialog = () => within(screen.getByRole('dialog', { name: 'Retry' }))
const retryCall = (server: { calls: { path: string; body?: unknown }[] }, id: number) => server.calls.find((c) => c.path === `/api/tasks/${id}/retry`)

/** The failed task 130 (Code, Review, Approve, Pull request), stopped at the review. */
async function failedTask(mutate?: (t: TaskDetail) => void, opts: Parameters<typeof renderApp>[1] = {}) {
  const r = renderApp('/tasks/130', opts)
  await screen.findByText('Tests failed 4 times, agent stopped')
  const t = r.server.task(130)!
  t.status = 'failed'
  t.failure_code = 'harness_failed'
  t.actions = ['retry', 'cancel']
  t.steps.forEach((s) => { s.status = s.key === 'review' ? 'error' : s.type === 'approval' || s.type === 'pull_request' ? 'pending' : 'passed' })
  t.retry_from = ['code', 'review']
  mutate?.(t)
  r.server.emit('task', { id: 130 })
  return r
}
async function open(user: ReturnType<typeof userEvent.setup>, label = 'Retry') {
  await user.click(await actions().findByRole('button', { name: label }))
  return screen.findByRole('dialog', { name: 'Retry' })
}

describe('The Retry window', () => {
  it('has Start from at the step the task stands at, a message, the steps and a notice; a plain retry sends only where from', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask()
    await open(user)
    expect(dialog().getByLabelText('Start from')).toHaveDisplayValue('Review')
    expect([...(dialog().getByLabelText('Start from') as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(['Code', 'Review'])
    expect(dialog().getByLabelText('Anything to add? (optional)')).toHaveAttribute('maxlength', '20000')
    // the steps from the chosen one on that run an agent: only the review
    expect(dialog().getAllByRole('listitem').map((li) => li.getAttribute('aria-label'))).toEqual(['Review'])
    expect(dialog().getByRole('checkbox', { name: 'Keep what was done so far' })).toBeChecked()
    expect(dialog().getByText(/changes and reports made so far are kept/)).toBeInTheDocument()
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(retryCall(server, 130)!.body).toEqual({ from: 'review' })
    expect(server.task(130)!.status).toBe('queued')
  })

  it('starting earlier shows the steps from there and sends the trimmed message', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask()
    await open(user)
    await user.selectOptions(dialog().getByLabelText('Start from'), 'Code')
    expect(dialog().getAllByRole('listitem').map((li) => li.getAttribute('aria-label'))).toEqual(['Code', 'Review'])
    await user.type(dialog().getByLabelText('Anything to add? (optional)'), '  Also cover the empty cart  ')
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 130)).toBeDefined())
    expect(retryCall(server, 130)!.body).toEqual({ from: 'code', text: 'Also cover the empty cart' })
    const t = server.task(130)!
    expect(t.retry_messages.map((m) => m.text)).toEqual(['Also cover the empty cart'])
    expect(t.steps.map((s) => s.status).slice(0, 2)).toEqual(['queued', 'pending'])
  })

  it('has no Start from when there is only one step to start from', async () => {
    const user = userEvent.setup()
    await failedTask((t) => { t.retry_from = ['review'] })
    await open(user)
    expect(dialog().queryByLabelText('Start from')).not.toBeInTheDocument()
  })

  it('ticking Browser off and on again changes nothing, so no pipeline is sent', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask()
    await open(user)
    const review = within(dialog().getByRole('listitem', { name: 'Review' }))
    const box = review.getByRole('checkbox', { name: 'Browser' })
    expect(box).toBeChecked()
    await user.click(box)
    await user.click(box)
    expect(box).toBeChecked()
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 130)).toBeDefined())
    expect(retryCall(server, 130)!.body).toEqual({ from: 'review' }) // ticked again: the same as before
  })

  it('unticking Browser sends the changed copy: browser false and no "browser" among the needs', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask((t) => { t.pipeline.steps.find((s) => s.id === 'review')!.needs = ['browser'] })
    await open(user)
    await user.click(within(dialog().getByRole('listitem', { name: 'Review' })).getByRole('checkbox', { name: 'Browser' }))
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 130)).toBeDefined())
    const body = retryCall(server, 130)!.body as { from: string; pipeline: { steps: { id: string; browser?: boolean; needs: string[] }[] } }
    expect(body.from).toBe('review')
    const sent = body.pipeline.steps.find((s) => s.id === 'review')!
    expect(sent.browser).toBe(false)
    expect(sent.needs).toEqual([])
    expect(server.task(130)!.pipeline.steps.find((s) => s.id === 'review')!.browser).toBe(false)
    expect(server.task(130)!.events.at(-1)!.text).toBe('Changed for this task: Review')
  })

  it('ticking Browser again brings back that the step needs a worker with a browser', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask((t) => { t.pipeline.steps.find((s) => s.id === 'review')!.needs = ['browser'] })
    await open(user)
    const box = within(dialog().getByRole('listitem', { name: 'Review' })).getByRole('checkbox', { name: 'Browser' })
    await user.click(box)
    await user.click(box)
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 130)).toBeDefined())
    expect(retryCall(server, 130)!.body).toEqual({ from: 'review' }) // nothing changed
  })

  it('a step on a model machine can go to Claude; a model the machine lost is said, without a word about its effort', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask(
      (t) => { Object.assign(t.pipeline.steps.find((s) => s.id === 'review')!, { machine: 'gaming-pc', profile: 'opencode', model: 'gone-35b', effort: 'medium' }) },
      { llmNodes: [llmNode(7, 'gaming-pc')] },
    )
    await open(user)
    const review = within(dialog().getByRole('listitem', { name: 'Review' }))
    expect(await review.findByText('gaming-pc does not list gone-35b now.')).toBeInTheDocument()
    expect(review.queryByText(/does not list Medium/)).not.toBeInTheDocument()
    await user.selectOptions(review.getByLabelText('Model runs on'), "Cloud or the worker's own model")
    expect(review.getByLabelText('Runs with')).toHaveValue('claude')
    await user.selectOptions(await review.findByLabelText('Model'), 'Opus 5')
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 130)).toBeDefined())
    const body = retryCall(server, 130)!.body as { pipeline: { steps: { id: string }[] } }
    expect(body.pipeline.steps.find((s) => s.id === 'review')).toMatchObject({ machine: '', profile: 'claude', model: 'claude-opus-5' })
  })

  it('names a problem of a step that is not in the window', async () => {
    const user = userEvent.setup()
    const said = 'The worker gone does not exist.'
    const refuse = (_m: string, p: string): MockResponse | null => (p.endsWith('/retry') ? { status: 400, body: { error: 'invalid', message: said, fields: { pipeline: said, 'steps.code.worker': said } } } : null)
    await failedTask(undefined, { fail: refuse })
    await open(user)
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    expect(await dialog().findByText('Code: The worker gone does not exist.')).toBeInTheDocument()
  })

  it('a step that has browser: false starts unticked; the effort of a step can be changed', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask((t) => { t.pipeline.steps.find((s) => s.id === 'review')!.browser = false })
    await open(user)
    const review = within(dialog().getByRole('listitem', { name: 'Review' }))
    expect(review.getByRole('checkbox', { name: 'Browser' })).not.toBeChecked()
    // the same pickers as in the step settings
    expect(review.getByLabelText('Model')).toBeInTheDocument()
    await user.selectOptions(review.getByLabelText('Effort'), 'Low')
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 130)).toBeDefined())
    const body = retryCall(server, 130)!.body as { pipeline: { steps: { id: string; effort: string; browser?: boolean }[] } }
    expect(body.pipeline.steps.find((s) => s.id === 'review')).toMatchObject({ effort: 'low', browser: false })
  })

  it('shows a server error at its field and leaves the window open', async () => {
    const user = userEvent.setup()
    const refuse = (_m: string, p: string): MockResponse | null => (p.endsWith('/retry') ? { status: 400, body: { error: 'invalid', message: 'Write at most 20000 characters.', fields: { text: 'Write at most 20000 characters.' } } } : null)
    await failedTask(undefined, { fail: refuse })
    await open(user)
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    const field = dialog().getByLabelText('Anything to add? (optional)').closest('.field') as HTMLElement
    expect(await within(field).findByRole('alert')).toHaveTextContent('Write at most 20000 characters.')
    expect(screen.getByRole('dialog', { name: 'Retry' })).toBeInTheDocument()
  })

  it('shows the problem of a step at that step, and another error as a notice in the window', async () => {
    const user = userEvent.setup()
    let answer: MockResponse = { status: 400, body: { error: 'invalid', message: 'This model does not exist.', fields: { 'steps.review.model': 'This model does not exist.' } } }
    await failedTask(undefined, { fail: (_m, p) => (p.endsWith('/retry') ? answer : null) })
    await open(user)
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    const step = dialog().getByRole('listitem', { name: 'Review' })
    expect(await within(step).findByText('This model does not exist.')).toBeInTheDocument()
    answer = { status: 409, body: { error: 'wrong_state', message: 'The worker is still saving the work of the stopped step. Try again in a few seconds.' } }
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    expect(await dialog().findByText(/still saving the work/)).toBeInTheDocument()
    expect(within(step).queryByText('This model does not exist.')).not.toBeInTheDocument()
  })

  it('asks for a larger time limit only when the time is used up, with the smallest that fits chosen', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask((t) => { t.failure_code = 'time_limit'; t.time_limit_s = 7200; t.run_time_s = 7200 })
    await open(user)
    const select = dialog().getByLabelText('Time limit')
    expect(select).toHaveDisplayValue('4 hours')
    expect([...(select as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(['4 hours', '8 hours', '24 hours', '72 hours'])
    await user.selectOptions(select, '24 hours')
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 130)).toBeDefined())
    expect(retryCall(server, 130)!.body).toEqual({ from: 'review', time_limit_s: 86400 })
    expect(server.task(130)!.time_limit_s).toBe(86400)
  })

  it('has no time limit when the time is not used up', async () => {
    const user = userEvent.setup()
    await failedTask()
    await open(user)
    expect(dialog().queryByLabelText('Time limit')).not.toBeInTheDocument()
  })

  it('when no limit is large enough, says so and leaves only the new task', async () => {
    const user = userEvent.setup()
    await failedTask((t) => { t.failure_code = 'time_limit'; t.time_limit_s = 259200; t.run_time_s = 259200 })
    await open(user)
    expect(dialog().getByText(/no limit is large enough/)).toBeInTheDocument()
    expect(dialog().queryByLabelText('Time limit')).not.toBeInTheDocument()
    expect(dialog().getByRole('checkbox', { name: 'Keep what was done so far' })).toBeDisabled()
    expect(dialog().getByRole('button', { name: 'Open new task form' })).toBeInTheDocument()
    expect(dialog().queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
  })

  it('a project function has no steps and no box to keep the work', async () => {
    const user = userEvent.setup()
    await failedTask((t) => { t.action = 'analyse' })
    await open(user)
    expect(dialog().queryByRole('group', { name: 'Steps' })).not.toBeInTheDocument()
    expect(dialog().queryByRole('checkbox', { name: 'Keep what was done so far' })).not.toBeInTheDocument()
    expect(dialog().getByLabelText('Anything to add? (optional)')).toBeInTheDocument()
  })

  it('unticking the box opens the New task form filled in with the message and the changed steps; nothing is sent to retry', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask()
    await open(user)
    await user.type(dialog().getByLabelText('Anything to add? (optional)'), 'Also check the empty cart')
    await user.click(within(dialog().getByRole('listitem', { name: 'Review' })).getByRole('checkbox', { name: 'Browser' }))
    await user.click(dialog().getByRole('checkbox', { name: 'Keep what was done so far' }))
    expect(dialog().getByText(/new task starts from zero/)).toBeInTheDocument()
    expect(dialog().queryByLabelText('Start from')).not.toBeInTheDocument()
    expect(dialog().getByLabelText('Anything to add? (optional)')).toHaveValue('Also check the empty cart')
    await user.click(dialog().getByRole('button', { name: 'Open new task form' }))
    const description = await screen.findByLabelText('What should be done, and why?')
    expect(description).toHaveValue('Fix flaky invoice test.\n\nPlease keep the change small and add a test.\n\nAlso check the empty cart')
    expect(screen.getByLabelText('Project')).toHaveDisplayValue('payments')
    expect(screen.getByLabelText('Done when (optional)')).toHaveValue('The new test passes')
    expect(screen.getByLabelText('Pipeline')).toHaveDisplayValue('Default')
    // the changed step replaces the copy, so the form says it differs from the saved pipeline
    expect(await screen.findByText(/Changed for this task only/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'task #130' })).toHaveAttribute('href', '/tasks/130')
    expect(server.calls.some((c) => c.path === '/api/tasks/130/retry')).toBe(false)
  })

  it('goes with Retry on another worker too, and posts to retry', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/134')
    await screen.findByText('The worker went away while this step was running')
    const t = server.task(134)!
    t.steps.forEach((x) => { x.status = x.key === t.steps[1]!.key ? 'lost' : x.type === 'approval' || x.type === 'pull_request' ? 'pending' : 'passed' })
    t.retry_from = t.steps.slice(0, 2).map((s) => s.key)
    server.emit('task', { id: 134 })
    await user.click(await actions().findByRole('button', { name: 'Retry on another worker' }))
    await screen.findByRole('dialog', { name: 'Retry' })
    await user.click(dialog().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(retryCall(server, 134)).toBeDefined())
    expect(server.calls.some((c) => c.path === '/api/tasks/134/worker-lost')).toBe(false)
  })

  it('is offered for a canceled task, and Cancel says the work is kept', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/144')
    await user.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('dialog', { name: 'Retry' })).toBeInTheDocument()
    await user.click(dialog().getByRole('button', { name: 'Cancel' }))
    expect(server.task(144)!.actions).toEqual(['retry'])
  })
})
