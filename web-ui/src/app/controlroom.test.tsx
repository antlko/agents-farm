import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { TaskDetail } from '../api/types'
import { renderApp } from '../test-utils'

const counter = async (name: RegExp) => {
  await screen.findByText('Card spending limits')
  return within(document.querySelector('.counters') as HTMLElement).getByRole('button', { name })
}

describe('Control room', () => {
  it('shows counters, workers, alerts and tasks from the API', async () => {
    renderApp('/')
    expect(await screen.findByRole('heading', { name: 'Control room' })).toBeInTheDocument()
    const needs = await counter(/Needs you/)
    expect(needs).toHaveTextContent('3')
    expect(await screen.findByRole('link', { name: 'pve-vm' })).toHaveAttribute('href', '/workers/1')
    expect(screen.getByText('Sign-in required')).toBeInTheDocument() // ubuntu-laptop codex
    expect(screen.getByText(/Limit reached, resets in 2 h/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /^Alerts/ })).toHaveAttribute('href', '/alerts')
    expect(await screen.findByText('Card spending limits')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Review result' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Answer' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Decide' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Open log' })).toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'Watch' }).length).toBeGreaterThan(0)
  })

  it('does not show the first-run checklist once everything exists', async () => {
    renderApp('/')
    await screen.findByText('Card spending limits')
    expect(screen.queryByText('Get started')).not.toBeInTheDocument()
  })

  it('filters tasks when a counter or chip is pressed, and clears again', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await screen.findByText('Card spending limits')
    const failed = await counter(/^Failed/)
    await user.click(failed)
    expect(failed).toHaveAttribute('aria-pressed', 'true')
    await waitFor(() => expect(screen.queryByText('Card spending limits')).not.toBeInTheDocument())
    expect(screen.getByText('Fix flaky invoice test')).toBeInTheDocument()
    await user.click(failed)
    expect(await screen.findByText('Card spending limits')).toBeInTheDocument()
  })

  it('shows an empty state with Clear filters when nothing matches', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await screen.findByText('Card spending limits')
    await user.type(screen.getByRole('searchbox', { name: 'Search tasks' }), 'zzzz-no-such')
    expect(await screen.findByText('No tasks match these filters.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(await screen.findByText('Card spending limits')).toBeInTheDocument()
  })

  // more than 100 tasks: the server gives at most 100 at once, so the list must turn pages
  const many = (ts: TaskDetail[]) => {
    const first = ts[0]!
    ts.splice(0, ts.length, ...Array.from({ length: 123 }, (_, i) => ({ ...first, id: 1000 + i, title: `Job ${String(i + 1).padStart(3, '0')}`, created_at: new Date(Date.UTC(2026, 0, 1, 0, i)).toISOString() })))
  }
  const rows = () => document.querySelectorAll('.tasks-table tbody tr')

  it('turns pages, to the last task of a long list', async () => {
    const user = userEvent.setup()
    renderApp('/', { tasks: many })
    const pager = within(await screen.findByRole('navigation', { name: 'Pages of tasks' }))
    expect(rows()).toHaveLength(10)
    expect(pager.getByText('1-10 of 123')).toBeInTheDocument()
    expect(pager.getByRole('button', { name: 'Previous' })).toBeDisabled()
    const seen = new Set<string>()
    for (let p = 0; p < 13; p++) {
      const from = p * 10 + 1
      await screen.findByText(`${from}-${Math.min(from + 9, 123)} of 123`)
      await waitFor(() => expect(rows()).toHaveLength(p === 12 ? 3 : 10))
      await waitFor(() => expect(seen.has(rows()[0]!.querySelector('.task-title')!.textContent!)).toBe(false))
      rows().forEach((r) => seen.add(r.querySelector('.task-title')!.textContent!))
      if (p < 12) await user.click(pager.getByRole('button', { name: 'Next' }))
    }
    expect(seen.size).toBe(123)
    expect(pager.getByRole('button', { name: 'Next' })).toBeDisabled()
  })

  it('starts at the first page with other filters, and steps back when the last page is gone', async () => {
    const user = userEvent.setup()
    const { server, client } = renderApp('/', { tasks: many })
    for (let i = 0; i < 12; i++) await user.click(await screen.findByRole('button', { name: 'Next' }))
    await waitFor(() => expect(rows()).toHaveLength(3))
    server.tasks.splice(0, 5)
    await client.invalidateQueries()
    expect(await screen.findByText('111-118 of 118')).toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Sort'), 'oldest')
    expect(await screen.findByText('1-10 of 118')).toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Sort'), 'newest')
    expect(await screen.findByText('1-10 of 118')).toBeInTheDocument()
  })

  it('has no pager when everything fits on one page', async () => {
    renderApp('/', { tasks: (ts) => ts.splice(3) })
    await waitFor(() => expect(rows()).toHaveLength(3))
    expect(screen.queryByRole('navigation', { name: 'Pages of tasks' })).not.toBeInTheDocument()
  })

  it('moves with J and K and opens with Enter', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await screen.findByText('Card spending limits')
    await user.keyboard('j')
    const rows = document.querySelectorAll('tbody tr.row-focus')
    expect(rows).toHaveLength(1)
    await user.keyboard('j')
    await user.keyboard('k')
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('tablist', { name: 'Task sections' })).toBeInTheDocument()
  })

  it('shows the error state with a way to retry', async () => {
    const user = userEvent.setup()
    let broken = true
    renderApp('/', {
      fail: (_m, path) => (broken && path.startsWith('/api/overview') ? { status: 500, body: { error: 'internal', message: 'The database is not reachable. Check the server log.' } } : null),
    })
    expect(await screen.findByText('The database is not reachable. Check the server log.')).toBeInTheDocument()
    broken = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Card spending limits')).toBeInTheDocument()
  })
})

describe('first run', () => {
  it('guides a new farm: connect a worker, create a project, start a task', async () => {
    const user = userEvent.setup()
    renderApp('/', { seed: 'empty' })
    expect(await screen.findByText('Get started')).toBeInTheDocument()
    expect(screen.getByText('Connect your first worker')).toBeInTheDocument()
    expect(screen.getByText('No workers yet')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /^Alerts/ })).toHaveTextContent('0Nothing to fix')
    expect(await screen.findByText(/Create a project first/)).toBeInTheDocument()
    const card = screen.getByText('Get started').closest('section')!
    await user.click(within(card).getByRole('button', { name: 'Connect worker' }))
    expect(await screen.findByRole('dialog', { name: 'Connect worker' })).toBeInTheDocument()
  })

  it('checks steps off from real data', async () => {
    renderApp('/', { seed: 'full' })
    await screen.findByText('Card spending limits')
    expect(screen.queryByText('Get started')).not.toBeInTheDocument()
  })

  it('has an empty tasks state that points at the next step', async () => {
    renderApp('/', { seed: 'empty' })
    expect(await screen.findByText('No tasks yet')).toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'New project' }).length).toBeGreaterThan(0)
  })
})
