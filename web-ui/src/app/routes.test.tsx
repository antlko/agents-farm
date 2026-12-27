// Every address of round 3 opens its page inside the app (App.tsx); a page of its own wins over a page with an id.
import { screen, within } from '@testing-library/react'
import { renderApp } from '../test-utils'

// The FAQ is one long page with all of its text, loaded on demand: the test DOM needs more than a second for it.
const SLOW = { timeout: 8000 }

describe('routes', () => {
  it.each([
    ['/alerts', 'Alerts'],
    ['/pipelines/files', 'Files'],
    ['/agents/new?kind=component', 'New component'],
    ['/agents/new?kind=helper&from=researcher', 'New helper'],
    ['/agents/texts#finish', 'Shared texts'],
    ['/faq#slots', 'FAQ'],
    ['/pipelines/new', 'New pipeline'],
    ['/agents/coder-2', 'Coder 2.0'],
  ])('%s shows the page %s', async (path, title) => {
    renderApp(path, { seed: 'demo' })
    expect(await screen.findByRole('heading', { level: 1, name: title }, SLOW)).toBeInTheDocument()
  }, 15_000)

  it.each([
    ['/projects/1/agents', 'Components'],
    ['/projects/1/agents/ledger-expert', 'Ledger expert'],
  ])('%s is a tab of the project', async (path, title) => {
    renderApp(path, { seed: 'demo' })
    expect(await screen.findByRole('heading', { level: 1, name: 'payments' })).toBeInTheDocument()
    expect(await screen.findByRole('heading', { level: 2, name: title })).toBeInTheDocument()
  })

  it('FAQ is in the navigation, and its page has a heading for every anchor', async () => {
    renderApp('/faq')
    expect(within(await screen.findByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'FAQ' })).toHaveClass('active')
    await screen.findByRole('heading', { level: 1, name: 'FAQ' }, SLOW)
    for (const id of ['what-is-this', 'pipeline-yaml', 'memory-choice', 'files-not-included']) expect(document.getElementById(id)).not.toBeNull()
  }, 15_000)
})
