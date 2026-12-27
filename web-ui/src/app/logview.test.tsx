import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

const golden = readFileSync(resolve(process.cwd(), '../backend/internal/protocol/testdata/agent.log'), 'utf8')

/** Serves `body` for every step log, the real mock for the rest. */
function serveLog(body: string) {
  const real = globalThis.fetch
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : (input as Request).url
    if (/\/api\/tasks\/\d+\/steps\/\d+\/log/.test(url)) {
      return new Response(body, { status: 200, headers: { 'X-Log-Size': String(new TextEncoder().encode(body).length), 'X-Log-Complete': 'true' } })
    }
    return real(input, init)
  })
}

afterEach(() => vi.restoreAllMocks())

describe('Log tab', () => {
  it('shows messages and commands from a marked log, and no JSON, no control character', async () => {
    renderApp('/tasks/128?tab=log&step=code')
    serveLog(golden)
    const log = await screen.findByLabelText(/^Log of/)
    await within(log).findByText(/I will start by reading the repository/)
    expect(log.textContent).not.toContain('\u001e')
    expect(within(log).getByText('Bash npm test')).toBeInTheDocument()
    expect(within(log).getByText('[farm] Container started (2 slots).')).toBeInTheDocument()
    expect(log.textContent).not.toMatch(/\{"type"/)
  })

  it('filters to commands and to errors, and searches', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128?tab=log&step=code')
    serveLog(golden)
    const log = await screen.findByLabelText(/^Log of/)
    await within(log).findByText(/I will start/)
    await user.click(screen.getByRole('button', { name: 'Commands' }))
    expect(within(log).queryByText(/I will start/)).not.toBeInTheDocument()
    expect(within(log).getByText('Bash npm test')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /^Errors/ }))
    expect(within(log).getByText('Bash npm test')).toBeInTheDocument()
    expect(within(log).queryByText('Read /workspace/AGENTS.md')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'All' }))
    await user.type(screen.getByRole('searchbox', { name: 'Search the log' }), 'zzzz')
    expect(within(log).getByText('Nothing matches.')).toBeInTheDocument()
  })

  it('shows the last 500 entries and loads earlier ones on request', async () => {
    const user = userEvent.setup()
    let big = ''
    for (let i = 0; i < 620; i++) big += `\u001em message ${i}\n`
    renderApp('/tasks/128?tab=log&step=code')
    serveLog(big)
    const log = await screen.findByLabelText(/^Log of/)
    await within(log).findByText('message 619')
    expect(within(log).queryByText('message 0')).not.toBeInTheDocument()
    await user.click(within(log).getByRole('button', { name: /Show earlier \(120\)/ }))
    expect(within(log).getByText('message 0')).toBeInTheDocument()
  })

  it('hides JSON lines of an old log behind "Other events"', async () => {
    renderApp('/tasks/128?tab=log&step=code')
    serveLog('[claude] started\n{"type":"system","subtype":"x"}\nHello there\n')
    const log = await screen.findByLabelText(/^Log of/)
    await within(log).findByText('Hello there')
    const other = within(log).getByText('Other events (1)')
    expect(other.closest('details')).not.toHaveAttribute('open')
  })

  it('opens the attempt named in the address, and Raw shows the plain text', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128?tab=log&step=code&attempt=1')
    serveLog(golden)
    await screen.findByLabelText(/^Log of Code, attempt 1/)
    await user.click(screen.getByRole('button', { name: 'Raw' }))
    await waitFor(() => expect(screen.getByLabelText(/^Log of/).textContent).toContain('[m] I will start'))
  })
})
