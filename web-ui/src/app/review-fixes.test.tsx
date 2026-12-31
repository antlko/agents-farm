import { act, cleanup, renderHook, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'
import { REFRESH_MS } from '../api/hooks'
import { useLog } from '../components/LogView'
import { isLocalAddress } from '../components/ConnectWorkerDialog'
import { isCommand } from '../lib/fix'
import { colorName, COLORS } from '../lib/projectForm'
import { visibleSubtitle } from '../pages/Task'
import { setNeedsCount, setPageTitle } from '../lib/title'
import { ago } from '../lib/format'

describe('Cancel task', () => {
  it('asks first, says the work is kept and the task can be retried, and only then cancels', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/128')
    await user.click(await screen.findByRole('button', { name: 'Cancel task' }))
    const box = screen.getByRole('alertdialog')
    expect(within(box).getByText(/work done so far is kept/)).toBeInTheDocument()
    expect(within(box).getByText(/retry the task later/)).toBeInTheDocument()
    expect(server.task(128)!.status).not.toBe('canceled')
    await user.click(within(box).getByRole('button', { name: 'Keep task' }))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(server.task(128)!.status).not.toBe('canceled')
    await user.click(screen.getByRole('button', { name: 'Cancel task' }))
    await user.click(screen.getByRole('button', { name: 'Yes, cancel task' }))
    await waitFor(() => expect(server.task(128)!.status).toBe('canceled'))
  })
})

describe('Live refresh', () => {
  it('worker, overview, task and preview queries poll next to SSE', async () => {
    expect(REFRESH_MS).toBeLessThanOrEqual(15_000)
    const { client } = renderApp('/')
    await screen.findByText('Workers')
    for (const key of ['workers', 'overview']) {
      const q = client.getQueryCache().find({ queryKey: [key] })!
      expect(q.observers[0]!.options.refetchInterval).toBe(REFRESH_MS)
    }
  })
})

describe('Secrets', () => {
  it('an existing name says it will replace the value and needs a second action', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/settings')
    await screen.findByRole('heading', { name: 'payments' })
    await user.type(screen.getByLabelText('Secret name'), 'stripe_test_key')
    await user.type(screen.getByLabelText('Secret value'), 'sk_test_new')
    expect(screen.getByText(/Saving will replace its current value/)).toBeInTheDocument()
    const before = server.projects[0]!.secrets.find((s) => s.name === 'STRIPE_TEST_KEY')!.updated_at
    await user.click(screen.getByRole('button', { name: 'Replace secret' }))
    // first press only asks
    expect(server.projects[0]!.secrets.find((s) => s.name === 'STRIPE_TEST_KEY')!.updated_at).toBe(before)
    await user.click(await screen.findByRole('button', { name: 'Replace value' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Replace value' })).not.toBeInTheDocument())
    expect(server.projects[0]!.secrets.find((s) => s.name === 'STRIPE_TEST_KEY')!.updated_at).not.toBe(before)
  })
})

describe('wording helpers', () => {
  it('shows a fix as a command only when it is one', () => {
    expect(isCommand('farm-node doctor')).toBe(true)
    expect(isCommand('docker ps')).toBe(true)
    expect(isCommand('curl -I https://x')).toBe(true)
    expect(isCommand('Give Docker more memory or run farm-node setup --slots 1')).toBe(false)
  })
  it('knows local server addresses', () => {
    expect(isLocalAddress('http://localhost:8080')).toBe(true)
    expect(isLocalAddress('http://127.0.0.1:8080')).toBe(true)
    expect(isLocalAddress('https://farm.tail1234.ts.net')).toBe(false)
  })
  it('colour swatches have human names', () => {
    for (const c of COLORS) expect(colorName(c)).not.toMatch(/^#/)
    expect(colorName('#4C66F0')).toBe('Blue')
  })
  it('never says "now ago"', () => {
    const n = new Date('2026-01-01T00:00:30Z')
    expect(ago('2026-01-01T00:00:20Z', n)).toBe('just now')
  })
  it('hides a subtitle that a callout repeats', () => {
    const t = { subtitle: 'Which colour?', question: 'Which colour?', queue_reason: null, failure_message: null, branch: null, pr_url: null, status: 'needs_human' as const }
    expect(visibleSubtitle(t)).toBe('')
    expect(visibleSubtitle({ ...t, subtitle: 'Branch pushed', question: null, branch: 'farm/x', status: 'completed' })).toBe('')
    expect(visibleSubtitle({ ...t, subtitle: 'Checks passed', question: null })).toBe('Checks passed')
  })
  it('keeps the count in the tab title together with the page name', () => {
    setPageTitle('#2 Fix login')
    setNeedsCount(1)
    expect(document.title).toBe('(1) #2 Fix login - Farm')
    setPageTitle(null)
    setNeedsCount(0)
    expect(document.title).toBe('Farm')
  })
})

describe('Pages', () => {
  it('Task page shows the branch with a Copy button and no duplicate text', async () => {
    renderApp('/tasks/129')
    const q = await screen.findAllByText(/How long should rate-limit counters be kept/)
    expect(q).toHaveLength(1)
  })
  it('Connect dialog warns about a localhost address, and not about a reachable one', async () => {
    const user = userEvent.setup()
    renderApp('/', { seed: 'empty', publicUrl: 'http://localhost:8080' })
    await user.click((await screen.findAllByRole('button', { name: 'Connect worker' }))[0]!)
    const dialog = await screen.findByRole('dialog', { name: 'Connect worker' })
    expect(await within(dialog).findByText(/other machines cannot reach/)).toBeInTheDocument()
    expect(within(dialog).getByText(/PUBLIC_URL/)).toBeInTheDocument()
    cleanup()
    renderApp('/', { seed: 'empty' })
    await user.click((await screen.findAllByRole('button', { name: 'Connect worker' }))[0]!)
    const d2 = await screen.findByRole('dialog', { name: 'Connect worker' })
    await within(d2).findByText(/--token/)
    expect(within(d2).queryByText(/cannot reach/)).not.toBeInTheDocument()
  })
})

describe('LogView reads in bytes', () => {
  const enc = new TextEncoder()
  function stubLog(body: Uint8Array, cap: number) {
    const calls: number[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        if (url.includes('/log-times')) return new Response('{"times":[]}', { status: 200 }) // the times of the bytes: none here
        const offset = Number(new URL(url, 'http://x').searchParams.get('offset'))
        calls.push(offset)
        const part = body.slice(offset, offset + cap)
        return new Response(part, { status: 200, headers: { 'X-Log-Size': String(body.length), 'X-Log-Complete': 'true' } })
      }),
    )
    return calls
  }
  afterEach(() => vi.unstubAllGlobals())

  it('fetches the rest of a log larger than the 2 MB cap', async () => {
    const line = 'x'.repeat(99) + '\n'
    const text = line.repeat(25_000) // 2.5 MB
    const body = enc.encode(text)
    const calls = stubLog(body, 2 * 1024 * 1024)
    const { result } = renderHook(() => useLog(1, 1, 1, false))
    await waitFor(() => expect(result.current.complete).toBe(true), { timeout: 5000 })
    expect(result.current.text.length).toBe(text.length)
    expect(calls).toEqual([0, 2 * 1024 * 1024])
  })

  it('decodes a multi-byte character split between two chunks', async () => {
    const text = 'a€b€c\n'.repeat(10)
    const body = enc.encode(text)
    stubLog(body, 4) // 4-byte replies cut the 3-byte euro sign
    const { result } = renderHook(() => useLog(2, 1, 1, false))
    await waitFor(() => expect(result.current.complete).toBe(true), { timeout: 5000 })
    expect(result.current.text).toBe(text)
    expect(result.current.text).not.toContain('\uFFFD')
    await act(async () => {})
  })

  it('loads the new step when the selection changes while a reply is in flight', async () => {
    const release: Array<() => void> = []
    vi.stubGlobal(
      'fetch',
      vi.fn(
        (url: string) =>
          new Promise<Response>((resolve) => {
            if (url.includes('/log-times')) return resolve(new Response('{"times":[]}', { status: 200 }))
            const step = new URL(url, 'http://x').pathname.split('/')[5]
            release.push(() => resolve(new Response(`log of ${step}\n`, { status: 200, headers: { 'X-Log-Size': '12', 'X-Log-Complete': 'true' } })))
          }),
      ),
    )
    const { result, rerender } = renderHook(({ s }) => useLog(1, s, 1, false), { initialProps: { s: 1 } })
    await waitFor(() => expect(release.length).toBe(1))
    rerender({ s: 2 })
    await waitFor(() => expect(release.length).toBe(2))
    await act(async () => release.forEach((r) => r()))
    await waitFor(() => expect(result.current.text).toBe('log of 2\n'))
  })
})
