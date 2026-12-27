import { screen } from '@testing-library/react'
import { renderApp } from '../test-utils'

const down = (_m: string, path: string) =>
  path.startsWith('/api/session') ? null : { status: 500, body: { error: 'internal', message: 'The server could not finish this. Check its log and try again.' } }

// Every route handles loading, empty, error and populated states. Populated and empty are covered
// next to each page's own tests; this file covers loading and error for all of them.
const ROUTES = ['/', '/tasks/new', '/tasks/127', '/projects', '/projects/1', '/workers/1', '/pipelines', '/pipelines/1']

describe.each(ROUTES)('route %s', (route) => {
  it('shows a loading state first', async () => {
    renderApp(route, { latencyMs: 40 })
    expect((await screen.findAllByRole('status')).length).toBeGreaterThan(0)
  })
  it('shows an error with a retry button when the API fails', async () => {
    renderApp(route, { fail: down })
    expect(await screen.findByText('The server could not finish this. Check its log and try again.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })
})
