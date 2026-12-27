import { act, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { LiveConnection, type EventSourceLike } from './events'
import { useLive } from '../app/live'

class FakeES implements EventSourceLike {
  static all: FakeES[] = []
  onopen: ((e: unknown) => void) | null = null
  onerror: ((e: unknown) => void) | null = null
  handlers = new Map<string, ((e: { data?: string }) => void)[]>()
  closed = false
  constructor(public url: string) {
    FakeES.all.push(this)
  }
  addEventListener(t: string, fn: (e: { data?: string }) => void) {
    this.handlers.set(t, [...(this.handlers.get(t) ?? []), fn])
  }
  close() {
    this.closed = true
  }
  send(t: string, data: unknown) {
    this.handlers.get(t)?.forEach((f) => f({ data: JSON.stringify(data) }))
  }
}

beforeEach(() => {
  FakeES.all = []
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-22T14:32:00'))
})
afterEach(() => vi.useRealTimers())

function make() {
  const h = { onEvent: vi.fn(), onReconnect: vi.fn(), onStatus: vi.fn() }
  const c = new LiveConnection('/api/events', h, (u) => new FakeES(u))
  c.start()
  return { c, h, es: FakeES.all[0]! }
}

describe('LiveConnection', () => {
  it('passes events through as hints', () => {
    const { h, es } = make()
    es.onopen?.({})
    es.send('task', { id: 127 })
    expect(h.onEvent).toHaveBeenCalledWith('task', { id: 127 })
  })
  it('shows the banner only after 5 s without a connection', () => {
    const { h, es } = make()
    es.onopen?.({})
    es.onerror?.({})
    vi.advanceTimersByTime(4900)
    expect(h.onStatus).not.toHaveBeenCalledWith(expect.objectContaining({ connected: false }))
    vi.advanceTimersByTime(200)
    expect(h.onStatus).toHaveBeenLastCalledWith({ connected: false, asOf: new Date('2026-12-22T14:32:00') })
  })
  it('refetches everything after a reconnect, not after the first open', () => {
    const { h, es } = make()
    es.onopen?.({})
    expect(h.onReconnect).not.toHaveBeenCalled()
    es.onerror?.({})
    vi.advanceTimersByTime(6000)
    es.onopen?.({})
    expect(h.onReconnect).toHaveBeenCalledTimes(1)
    expect(h.onStatus).toHaveBeenLastCalledWith({ connected: true, asOf: null })
  })
  it('a short blip shows no banner', () => {
    const { h, es } = make()
    es.onopen?.({})
    es.onerror?.({})
    vi.advanceTimersByTime(2000)
    es.onopen?.({})
    vi.advanceTimersByTime(10000)
    expect(h.onStatus).not.toHaveBeenCalledWith(expect.objectContaining({ connected: false }))
    expect(h.onReconnect).toHaveBeenCalledTimes(1)
  })
  it('closes on stop', () => {
    const { c, es } = make()
    c.stop()
    expect(es.closed).toBe(true)
  })
})

describe('connection banner text', () => {
  it('says as of when the page is valid', () => {
    const original = globalThis.EventSource
    ;(globalThis as { EventSource: unknown }).EventSource = FakeES
    function Probe() {
      const banner = useLive(true)
      return <p>{banner ?? 'live'}</p>
    }
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Probe />
      </QueryClientProvider>,
    )
    expect(screen.getByText('live')).toBeInTheDocument()
    const es = FakeES.all[0]!
    act(() => es.onopen?.({}))
    act(() => es.onerror?.({}))
    act(() => void vi.advanceTimersByTime(5100))
    expect(screen.getByText('Connection lost. This page is as of 14:32.')).toBeInTheDocument()
    act(() => es.onopen?.({}))
    expect(screen.getByText('live')).toBeInTheDocument()
    ;(globalThis as { EventSource: unknown }).EventSource = original
  })
})
