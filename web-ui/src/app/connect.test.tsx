import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

describe('Connect worker dialog', () => {
  beforeEach(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: vi.fn().mockResolvedValue(undefined) }, configurable: true })
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
  })

  it('shows requirements, a copyable one-time command, per-OS tabs and expiry', async () => {
    const user = userEvent.setup()
    renderApp('/', { seed: 'empty', tokenUsedAfter: 100 })
    await user.click((await screen.findAllByRole('button', { name: 'Connect worker' }))[0]!)
    const dialog = await screen.findByRole('dialog', { name: 'Connect worker' })
    expect(within(dialog).getAllByText(/Docker/).length).toBeGreaterThan(0)
    expect(within(dialog).getAllByText(/Tailscale/).length).toBeGreaterThan(0)
    await within(dialog).findByRole('tab', { name: 'Linux' })
    await user.click(within(dialog).getByRole('tab', { name: 'Linux' }))
    const cmd = await within(dialog).findByText(/--token reg_mock0001abcdef/)
    expect(cmd.tagName).toBe('CODE')
    expect(within(dialog).getByText(/Works once, expires in 5\d min/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Copy' }))
    expect(await navigator.clipboard.readText()).toContain('--token reg_mock0001abcdef')
    expect(await within(dialog).findByText('Copied')).toBeInTheDocument()
    expect(within(dialog).getByText('Waiting for the worker...')).toBeInTheDocument()

    await user.click(within(dialog).getByRole('tab', { name: 'Windows (WSL2)' }))
    expect(within(dialog).getByText('PowerShell')).toBeInTheDocument()
    const ps = within(dialog).getByText(/install\.ps1\)\)\) -Token reg_mock0001abcdef\S*$/)
    expect(ps.textContent).toMatch(/^& \(\[scriptblock\]::Create\(\(irm https?:\/\/\S+\/install\.ps1\)\)\) -Token /)
    expect(within(dialog).getByText(/-DockerDesktop$/)).toBeInTheDocument()
    expect(within(dialog).getByText('Windows Server')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('tab', { name: 'macOS' }))
    expect(within(dialog).getByText(/Start Docker Desktop/)).toBeInTheDocument()
    expect(within(dialog).getByText('Nothing happens?')).toBeInTheDocument()
  })

  it('opens on the Linux tab whatever the browser is', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')
    renderApp('/', { seed: 'empty', tokenUsedAfter: 100 })
    await user.click((await screen.findAllByRole('button', { name: 'Connect worker' }))[0]!)
    const dialog = await screen.findByRole('dialog', { name: 'Connect worker' })
    expect(await within(dialog).findByRole('tab', { name: 'Linux' })).toHaveAttribute('aria-selected', 'true')
    expect(within(dialog).queryByText('PowerShell')).not.toBeInTheDocument()
    vi.restoreAllMocks()
  })

  it('turns into "<name> is connected" with a link when the worker registers', async () => {
    const user = userEvent.setup()
    renderApp('/', { seed: 'empty', tokenUsedAfter: 0 })
    await user.click((await screen.findAllByRole('button', { name: 'Connect worker' }))[0]!)
    const dialog = await screen.findByRole('dialog', { name: 'Connect worker' })
    expect(await within(dialog).findByText('new-worker is connected', undefined, { timeout: 4000 })).toBeInTheDocument()
    const link = within(dialog).getByRole('link', { name: /new-worker page/ })
    expect(link).toHaveAttribute('href', expect.stringMatching(/^\/workers\/\d+$/))
    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('closes with Escape', async () => {
    const user = userEvent.setup()
    renderApp('/', { seed: 'empty' })
    await user.click((await screen.findAllByRole('button', { name: 'Connect worker' }))[0]!)
    await screen.findByRole('dialog')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })
})
