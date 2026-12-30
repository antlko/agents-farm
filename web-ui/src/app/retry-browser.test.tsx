import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

const actions = () => within(document.querySelector('.task-actions') as HTMLElement)

describe('Retry and the Browser', () => {
  async function failedTask(mutate?: (t: NonNullable<ReturnType<ReturnType<typeof renderApp>['server']['task']>>) => void) {
    const r = renderApp('/tasks/130')
    await screen.findByText('Tests failed 4 times, agent stopped')
    const t = r.server.task(130)!
    t.status = 'failed'
    t.failure_code = 'harness_failed'
    t.actions = ['retry', 'cancel']
    t.steps.forEach((s) => { s.status = s.type === 'agent' ? 'error' : 'passed' })
    mutate?.(t)
    r.server.emit('task', { id: 130 })
    return r
  }

  it('shows a Browser box that starts as the failed step has it, and sends it with the click', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask()
    const box = await actions().findByRole('checkbox', { name: 'Browser' })
    expect(box).toBeChecked()
    expect(actions().getByRole('button', { name: 'Help: Browser on retry' })).toBeInTheDocument()
    await user.click(box)
    await user.click(actions().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(server.calls.some((c) => c.path === '/api/tasks/130/retry')).toBe(true))
    expect(server.calls.find((c) => c.path === '/api/tasks/130/retry')!.body).toEqual({ browser: false })
    expect(server.task(130)!.pipeline.steps.find((s) => s.type === 'agent')!.browser).toBe(false)
  })

  it('starts unticked for a step that has browser: false, and ticking sends true', async () => {
    const user = userEvent.setup()
    const { server } = await failedTask((t) => { t.pipeline.steps.find((s) => s.type === 'agent')!.browser = false })
    const box = await actions().findByRole('checkbox', { name: 'Browser' })
    expect(box).not.toBeChecked()
    await user.click(box)
    await user.click(actions().getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(server.calls.some((c) => c.path === '/api/tasks/130/retry')).toBe(true))
    expect(server.calls.find((c) => c.path === '/api/tasks/130/retry')!.body).toEqual({ browser: true })
  })

  it('is not shown when the failed step runs no agent', async () => {
    await failedTask((t) => { t.steps.forEach((s) => { s.status = s.type === 'approval' || s.type === 'pull_request' ? 'error' : 'passed' }) })
    await actions().findByRole('button', { name: 'Retry' })
    expect(actions().queryByRole('checkbox', { name: 'Browser' })).not.toBeInTheDocument()
  })

  it('is not shown for a project function, which gets no browser', async () => {
    await failedTask((t) => { t.action = 'analyse' })
    await actions().findByRole('button', { name: 'Retry' })
    expect(actions().queryByRole('checkbox', { name: 'Browser' })).not.toBeInTheDocument()
  })

  it('goes with Retry on another worker too', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/134')
    await screen.findByText('The worker went away while this step was running')
    const t = server.task(134)!
    t.steps.forEach((x) => { x.status = x.type === 'agent' ? 'lost' : 'passed' })
    server.emit('task', { id: 134 })
    const box = await actions().findByRole('checkbox', { name: 'Browser' })
    await user.click(box)
    await user.click(actions().getByRole('button', { name: 'Retry on another worker' }))
    await waitFor(() => expect(server.calls.some((c) => c.path === '/api/tasks/134/worker-lost')).toBe(true))
    expect(server.calls.find((c) => c.path === '/api/tasks/134/worker-lost')!.body).toEqual({ action: 'retry', browser: false })
  })
})
