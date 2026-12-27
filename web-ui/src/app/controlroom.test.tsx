import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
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

  it('shows 8 rows then a Show more button', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await screen.findByText('Card spending limits')
    const tbody = screen.getAllByRole('table')[1]!.querySelector('tbody')!
    expect(tbody.querySelectorAll('tr')).toHaveLength(8)
    await user.click(screen.getByRole('button', { name: /^Show \d+ more/ }))
    await waitFor(() => expect(tbody.querySelectorAll('tr').length).toBeGreaterThan(8))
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
