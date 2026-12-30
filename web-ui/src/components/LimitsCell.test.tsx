import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { ProfileInfo, Worker } from '../api/types'
import { LimitsCell } from './LimitsCell'

const now = new Date('2027-01-15T08:00:00Z')
const at = (min: number) => new Date(now.getTime() + min * 60000).toISOString()
const profile = (over: Partial<ProfileInfo> = {}): ProfileInfo => ({ name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '2.1', auth: 'subscription', status: 'ready', available_at: null, limits: null, ...over })
const worker = (profiles: ProfileInfo[], cost = { last_24h_usd: 3.5, last_7d_usd: 21.25 }): Worker =>
  ({ id: 1, name: 'pve-vm', profiles, cost }) as unknown as Worker
const show = (p: ProfileInfo | undefined, w = worker(p ? [p] : [])) =>
  render(
    <MemoryRouter>
      <LimitsCell worker={w} profile={p} now={now} />
    </MemoryRouter>,
  )

describe('LimitsCell', () => {
  it('never says "Ready" for an offline worker, and keeps the numbers it knows', () => {
    const p = profile({
      limits: { observed_at: at(-300), extra: null, windows: [{ kind: 'weekly', label: '', percent: 13, status: 'ok', resets_at: at(3000) }] },
    })
    const w = { ...worker([p]), status: 'offline' } as Worker
    show(p, w)
    const b = screen.getByRole('button', { name: /: Offline.*Week 13%.*As of 5 h ago/ })
    expect(b).toHaveTextContent('Offline')
    expect(b).not.toHaveTextContent('Ready')
    expect(b.querySelector('.profile-cell')).toHaveClass('tone-neutral')
  })

  it('says "Offline" also for a sign-in that needs attention on an offline worker, and "Not used" for no agent', () => {
    const p = profile({ status: 'sign_in_required' })
    const w = { ...worker([p]), status: 'offline' } as Worker
    const { unmount } = show(p, w)
    expect(screen.getByText('Offline')).toBeInTheDocument()
    unmount()
    show(undefined, w)
    expect(screen.getByText('Not used')).toBeInTheDocument()
  })

  it('keeps "Ready" when nothing is known and still opens a dialog with one sentence why', async () => {
    const user = userEvent.setup()
    show(profile())
    const b = screen.getByRole('button', { name: /Ready/ })
    expect(b).toHaveTextContent('Ready')
    expect(b).not.toHaveTextContent('%')
    await user.click(b)
    const d = screen.getByRole('dialog')
    expect(within(d).getByText(/Nothing was reported yet/)).toBeInTheDocument()
    expect(d).toHaveTextContent('$3.50')
    expect(d).toHaveTextContent('$21.25')
    expect(d).toHaveTextContent('Not a bill')
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(b).toHaveFocus()
  })

  it('shows the session and the week with bars, and every window with its reset in the dialog', async () => {
    const user = userEvent.setup()
    show(
      profile({
        limits: {
          observed_at: at(-4),
          extra: { in_use: true, used_cents: 1250, limit_cents: 5000, currency: 'USD' },
          windows: [
            { kind: 'session', label: '', percent: 42, status: 'ok', resets_at: at(120) },
            { kind: 'weekly', label: '', percent: 81.5, status: 'warning', resets_at: at(3000) },
            { kind: 'weekly_model', label: 'Opus', percent: null, status: '', resets_at: null },
          ],
        },
      }),
    )
    const b = screen.getByRole('button', { name: /Ready/ })
    expect(b).toHaveTextContent('Session')
    expect(b).toHaveTextContent('42%')
    expect(b).toHaveTextContent('82%')
    const bars = screen.getAllByRole('img')
    expect(bars.map((x) => x.querySelector('i')!.className)).toEqual(['limit-fill tone-ok', 'limit-fill tone-high'])
    await user.click(b)
    const d = screen.getByRole('dialog')
    expect(d).toHaveTextContent('Week, Opus')
    expect(d).toHaveTextContent('No number reported')
    expect(d).toHaveTextContent('Resets in 2 h')
    expect(d).toHaveTextContent('Close to the limit')
    expect(d).toHaveTextContent('Reset time not reported')
    expect(d).toHaveTextContent(/12\.50.*spent of .*50\.00.* a month/)
    expect(d).toHaveTextContent('As of 4 min ago')
  })

  it('says when a window resets if Claude sent no percent for it', () => {
    show(profile({ limits: { observed_at: at(-4), extra: null, windows: [{ kind: 'session', label: '', percent: null, status: 'ok', resets_at: at(120) }] } }))
    const b = screen.getByRole('button', { name: /Session resets in 2 h/ })
    expect(b).toHaveTextContent('Session resets in 2 h')
    expect(screen.queryByRole('img')).not.toBeInTheDocument()
  })

  it('an API key says it has no plan limit; a sign-in problem is plain text, not a button', () => {
    show(profile({ auth: 'api_key' }))
    expect(screen.getByRole('button')).toBeInTheDocument()
  })

  it('does not make a button of what has no limit to show', () => {
    show(profile({ status: 'sign_in_required' }))
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(screen.getByText('Sign-in required')).toBeInTheDocument()
  })

  it('no profile: "Not used"', () => {
    show(undefined)
    expect(screen.getByText('Not used')).toBeInTheDocument()
  })
})
