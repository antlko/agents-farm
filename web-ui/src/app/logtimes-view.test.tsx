import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'
import { MARK } from '../lib/log'

const enc = new TextEncoder()
const at = (h: number, m: number, s: number, d = 31) => new Date(2026, 11, d, h, m, s).getTime() / 1000

/** Serves `body` as the log and `pairs` as its times; the real mock for the rest. */
function serve(body: string, pairs: [number, number][]) {
  const real = globalThis.fetch
  const bytes = enc.encode(body)
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : (input as Request).url
    if (/\/steps\/\d+\/log-times/.test(url)) return new Response(JSON.stringify({ times: pairs }), { status: 200 })
    if (/\/steps\/\d+\/log\?/.test(url)) return new Response(bytes, { status: 200, headers: { 'X-Log-Size': String(bytes.length), 'X-Log-Complete': 'true' } })
    return real(input, init)
  })
}
afterEach(() => vi.restoreAllMocks())

/** A marked log of three entries: a message, a command with output, and a message of two lines. */
const log = `${MARK}m Hello there\n${MARK}t Bash ls\n${MARK}o file.txt\n${MARK}m Done\nwith two lines\n`
const start = (needle: string) => enc.encode(log.slice(0, log.indexOf(needle))).length

describe('Times in the log', () => {
  it('shows the time at every entry, with the full time as the title and the day once where it changes', async () => {
    renderApp('/tasks/128?tab=log&step=code')
    serve(log, [[0, at(23, 59, 58)], [start(`${MARK}t`), at(23, 59, 59)], [start(`${MARK}m Done`), at(0, 0, 4, 32)]])
    const box = await screen.findByLabelText(/^Log of/)
    await within(box).findByText('Hello there')
    const times = [...box.querySelectorAll('time.le-time')]
    expect(times.map((t) => t.textContent)).toEqual(['23:59:58', '23:59:59', '00:00:04'])
    expect(times[0]).toHaveAttribute('title', '2026-12-31 23:59:58')
    expect(times[2]).toHaveAttribute('title', '2027-01-01 00:00:04')
    expect([...box.querySelectorAll('.le-day')].map((d) => d.textContent)).toEqual(['2026-12-31', '2027-01-01'])
  })

  it('an offset in the middle of a line gives the time to the next entry; tool output stays with its call', async () => {
    renderApp('/tasks/128?tab=log&step=code')
    // one byte after the start of the command: the command keeps the time of the first entry
    serve(log, [[0, at(10, 0, 0)], [start(`${MARK}t`) + 1, at(10, 0, 5)]])
    const box = await screen.findByLabelText(/^Log of/)
    await within(box).findByText('Hello there')
    const rows = [...box.querySelectorAll('.le-row')]
    expect(rows.map((r) => r.querySelector('time')!.textContent)).toEqual(['10:00:00', '10:00:00', '10:00:05'])
    expect(rows).toHaveLength(3) // the output of Bash ls is inside its entry, not a row of its own
  })

  it('has the time in the raw view too', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/128?tab=log&step=code')
    serve(log, [[0, at(8, 1, 2)]])
    const box = await screen.findByLabelText(/^Log of/)
    await within(box).findByText('Hello there')
    await user.click(screen.getByRole('button', { name: 'Raw' }))
    expect(box.querySelector('pre.log-pre')!.textContent).toBe('2026-12-31\n08:01:02  [m] Hello there\n          [t] Bash ls\n          [o] file.txt\n          [m] Done\n          with two lines\n')
  })

  it('looks as it did when the log has no times', async () => {
    renderApp('/tasks/128?tab=log&step=code')
    serve(log, [])
    const box = await screen.findByLabelText(/^Log of/)
    await within(box).findByText('Hello there')
    expect(box.querySelector('time')).toBeNull()
    expect(box.querySelector('.le-row')).toBeNull()
    expect(box.querySelector('.le-day')).toBeNull()
  })

  it('looks as it did when the times cannot be read', async () => {
    renderApp('/tasks/128?tab=log&step=code')
    const real = globalThis.fetch
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : (input as Request).url
      if (/\/log-times/.test(url)) return new Response('{"error":"internal","message":"boom"}', { status: 500 })
      if (/\/steps\/\d+\/log\?/.test(url)) return new Response(enc.encode(log), { status: 200, headers: { 'X-Log-Size': String(enc.encode(log).length), 'X-Log-Complete': 'true' } })
      return real(input, init)
    })
    const box = await screen.findByLabelText(/^Log of/)
    await within(box).findByText('Hello there')
    expect(box.querySelector('time')).toBeNull()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})
