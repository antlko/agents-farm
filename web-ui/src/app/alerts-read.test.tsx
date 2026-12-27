// Alerts: "Mark as read" on a row, "Mark all as read", the Read chip, and the Control room tile that counts unread only.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

describe('Alerts: mark as read', () => {
  it('a row can be marked as read; it leaves the lists and moves to the Read chip', async () => {
    const user = userEvent.setup()
    renderApp('/alerts', { alerts: 12 })
    const all = await screen.findByRole('button', { name: 'All 12' })
    expect(screen.queryByRole('button', { name: /^Read/ })).not.toBeInTheDocument()
    await user.click(screen.getAllByRole('button', { name: /^Mark as read/ })[0]!)
    expect(await screen.findByRole('button', { name: 'All 11' })).toBeInTheDocument()
    expect(all).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Read 1' }))
    expect(document.querySelectorAll('.alerts li')).toHaveLength(1)
    expect(screen.queryByRole('button', { name: /^Mark as read/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Mark all as read' })).not.toBeInTheDocument()
  })

  it('"Mark all as read" marks what the filter and the search show, and says when everything is read', async () => {
    const user = userEvent.setup()
    renderApp('/alerts', { alerts: 12 })
    await screen.findByRole('button', { name: 'All 12' })
    const errors = Number(/\d+$/.exec(screen.getByRole('button', { name: /^Errors/ }).textContent!)![0])
    expect(errors).toBeGreaterThan(0)
    await user.click(screen.getByRole('button', { name: /^Errors/ }))
    await user.click(screen.getByRole('button', { name: 'Mark all as read' }))
    expect(await screen.findByRole('button', { name: `All ${12 - errors}` })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: `Read ${errors}` })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /^All/ }))
    await user.click(screen.getByRole('button', { name: 'Mark all as read' }))
    expect(await screen.findByText('Everything is read.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Read 12' }))
    expect(document.querySelectorAll('.alerts li')).toHaveLength(12)
  })

  it('shows an error next to the control when the request fails', async () => {
    const user = userEvent.setup()
    renderApp('/alerts', { alerts: 12, fail: (m, p) => (m === 'POST' && p === '/api/alerts/read' ? { status: 500, body: { error: 'internal', message: 'The database is down.' } } : null) })
    await user.click((await screen.findAllByRole('button', { name: /^Mark as read/ }))[0]!)
    expect(await screen.findByRole('alert')).toHaveTextContent('The database is down.')
    expect(screen.getByRole('button', { name: 'All 12' })).toBeInTheDocument()
  })

  it('the Control room tile counts unread alerts only', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/', { alerts: 12 })
    const tile = await screen.findByRole('link', { name: /^Alerts/ })
    expect(tile).toHaveTextContent('12 need action')
    await user.click(tile)
    await user.click((await screen.findAllByRole('button', { name: /^Mark as read/ }))[0]!)
    await waitFor(() => expect(server.overview().alerts.filter((a) => !a.read)).toHaveLength(11))
    expect(within(document.body).getByRole('button', { name: 'All 11' })).toBeInTheDocument()
  })
})
