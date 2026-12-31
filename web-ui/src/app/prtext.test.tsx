// The pull request card of a task that waits for approval, the author choice on New task, and the Commit authors
// section of Connections.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { renderApp } from '../test-utils'

vi.setConfig({ testTimeout: 30_000 })

const approveButton = () => within(document.querySelector('.task-actions') as HTMLElement).getByRole('button', { name: /^Create PR|^Approve|^Push branch/ })

const calls = (server: { calls: { method: string; path: string; body: unknown }[] }, method: string, path: string) =>
  server.calls.filter((c) => c.method === method && c.path === path)

describe('The Pull request card', () => {
  it('shows the text and the author, saves an edit, and Reset brings the written text back', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/128')
    server.authors.authors.push({ id: 7, name: 'Ann Example', email: 'ann@example.com' })
    const title = await screen.findByLabelText('Title')
    expect(title).toHaveValue('Refund endpoint returns 500 on empty cart')
    expect((screen.getByLabelText('Description') as HTMLTextAreaElement).value).toContain('## Task')
    expect(screen.getByLabelText('Commit message')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Reset' })).not.toBeInTheDocument() // not edited yet
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument() // nothing to save
    await user.clear(title)
    await user.type(title, 'Fix the refund crash')
    await user.selectOptions(screen.getByLabelText('Author'), 'Ann Example (ann@example.com)')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Reset' })).toBeInTheDocument())
    const put = calls(server, 'PUT', '/api/tasks/128/pr-text')[0]!.body as { author_id: number; text: { title: string } }
    expect(put.author_id).toBe(7)
    expect(put.text.title).toBe('Fix the refund crash')
    expect(screen.getByLabelText('Title')).toHaveValue('Fix the refund crash')
    await user.click(screen.getByRole('button', { name: 'Reset' }))
    await waitFor(() => expect(screen.getByLabelText('Title')).toHaveValue('Refund endpoint returns 500 on empty cart'))
    expect(screen.queryByRole('button', { name: 'Reset' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Author')).toHaveDisplayValue('Ann Example (ann@example.com)') // Reset keeps the author
  })

  it('shows the saved (trimmed) text after a save, and then has nothing left to save', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128')
    const title = await screen.findByLabelText('Title')
    await user.type(title, ' and more   ')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.getByLabelText('Title')).toHaveValue('Refund endpoint returns 500 on empty cart and more'))
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  })

  it('offers the bot first, named as one', async () => {
    renderApp('/tasks/128')
    await screen.findByLabelText('Title')
    expect(screen.getByLabelText('Author')).toHaveDisplayValue('Agent Farm (bot)')
  })

  it('shows a field error that names the kind and never repeats the value', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128')
    const body = await screen.findByLabelText('Description')
    await user.clear(body)
    await user.type(body, 'Call me at ann@example.com')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('This text has a email. Remove it.')).toBeInTheDocument()
  })

  it('Approve saves the edit first, and does not approve when the save fails', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/128')
    const title = await screen.findByLabelText('Title')
    await user.clear(title)
    await user.type(title, 'Mail ann@example.com')
    await user.click(approveButton())
    await screen.findByText('This text has a email. Remove it.')
    expect(calls(server, 'POST', '/api/tasks/128/approve')).toHaveLength(0)
    await user.clear(screen.getByLabelText('Title'))
    await user.type(screen.getByLabelText('Title'), 'Fix the refund crash')
    await user.click(approveButton())
    await waitFor(() => expect(calls(server, 'POST', '/api/tasks/128/approve')).toHaveLength(1))
    const order = server.calls.map((c) => `${c.method} ${c.path}`)
    const put = order.lastIndexOf('PUT /api/tasks/128/pr-text')
    expect(put).toBeGreaterThan(-1)
    expect(order.indexOf('POST /api/tasks/128/approve')).toBeGreaterThan(put)
  })

  it('keeps what you typed when the page refetches', async () => {
    const user = userEvent.setup()
    const { client } = renderApp('/tasks/128')
    const title = await screen.findByLabelText('Title')
    await user.type(title, ' (draft)')
    await client.invalidateQueries({ queryKey: ['pr-text', 128] })
    await client.invalidateQueries({ queryKey: ['task', 128] })
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.getByLabelText('Title')).toHaveValue('Refund endpoint returns 500 on empty cart (draft)')
  })

  it('is not there for a task that does not wait for approval', async () => {
    renderApp('/tasks/129')
    await screen.findByText(/How long should rate-limit counters be kept/)
    expect(screen.queryByLabelText('Commit message')).not.toBeInTheDocument()
  })
})

describe('Commit author on New task', () => {
  it('shows only when an author exists and the pipeline has a pull request step, and is sent', async () => {
    const user = userEvent.setup()
    const { server, client } = renderApp('/tasks/new?project=1')
    await screen.findByLabelText('Questions')
    expect(screen.queryByLabelText('Commit author')).not.toBeInTheDocument() // no author yet
    server.authors.authors.push({ id: 3, name: 'Ann Example', email: 'ann@example.com' })
    await client.invalidateQueries({ queryKey: ['commit-authors'] })
    const select = await screen.findByLabelText('Commit author')
    expect(select).toHaveDisplayValue('Agent Farm (bot)')
    await user.selectOptions(select, 'Ann Example (ann@example.com)')
    await user.type(screen.getByLabelText('What should be done, and why?'), 'Fix the crash')
    await user.click(screen.getByRole('button', { name: /^Start|^Create|^Run/ }))
    await waitFor(() => expect(calls(server, 'POST', '/api/tasks')).toHaveLength(1))
    expect((calls(server, 'POST', '/api/tasks')[0]!.body as { commit_author_id: number }).commit_author_id).toBe(3)
  })
})

describe('Commit authors on Connections', () => {
  it('adds an author, shows the mistake of a bad email, and deletes after a confirm', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/connections')
    await screen.findByRole('heading', { name: 'Commit authors' })
    // the button works with empty fields and shows what is missing
    await user.click(await screen.findByRole('button', { name: 'Add author' }))
    expect(await screen.findByText('Use a name of 1 to 100 characters with a letter or digit, without < or >.')).toBeInTheDocument()
    expect(screen.getByText('Enter an email address like name@example.com.')).toBeInTheDocument()
    await user.type(await screen.findByLabelText('Author name'), 'Ann Example')
    await user.type(screen.getByLabelText('Author email'), 'not-an-email')
    await user.click(screen.getByRole('button', { name: 'Add author' }))
    expect(await screen.findByText('Enter an email address like name@example.com.')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Author email'))
    await user.type(screen.getByLabelText('Author email'), 'ann@example.com')
    await user.click(screen.getByRole('button', { name: 'Add author' }))
    expect(await screen.findByText('ann@example.com')).toBeInTheDocument()
    expect(server.authors.authors).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: 'Delete Ann Example' }))
    const dialog = await screen.findByRole('dialog')
    expect(server.authors.authors).toHaveLength(1) // not yet
    await user.click(within(dialog).getByRole('button', { name: 'Delete author' }))
    await waitFor(() => expect(server.authors.authors).toHaveLength(0))
  })
})
