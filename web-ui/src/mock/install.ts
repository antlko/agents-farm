// Installs the mock API into the page: replaces fetch and EventSource. Used by `npm run dev:mock` and tests.
import type { EventSourceLike } from '../api/events'
import { MockServer, type MockOptions } from './server'

type Listener = (e: { data?: string }) => void

export class MockEventSource implements EventSourceLike {
  static instances = new Set<MockEventSource>()
  onopen: ((e: unknown) => void) | null = null
  onerror: ((e: unknown) => void) | null = null
  private listeners = new Map<string, Listener[]>()
  constructor(public url: string) {
    MockEventSource.instances.add(this)
    setTimeout(() => this.onopen?.({}), 0)
  }
  addEventListener(type: string, fn: Listener) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn])
  }
  close() {
    MockEventSource.instances.delete(this)
  }
  dispatch(type: string, data: unknown) {
    for (const f of this.listeners.get(type) ?? []) f({ data: JSON.stringify(data) })
  }
  static emit(type: string, data: unknown) {
    MockEventSource.instances.forEach((i) => i.dispatch(type, data))
  }
}

export interface Installed {
  server: MockServer
  restore: () => void
}

export function installMock(opts: MockOptions & { latencyMs?: number } = {}): Installed {
  const server = new MockServer({ emit: (n, d) => MockEventSource.emit(n, d), ...opts })
  const original = globalThis.fetch
  const originalES = (globalThis as { EventSource?: unknown }).EventSource
  const latency = opts.latencyMs ?? 0
  globalThis.fetch = async (input: RequestInfo | URL, init?: RequestInit) => {
    const raw = typeof input === 'string' ? input : input instanceof URL ? input.pathname + input.search : input.url
    const path = raw.replace(/^https?:\/\/[^/]+/, '')
    if (!path.startsWith('/api/')) return original(input, init)
    let body: unknown
    if (typeof init?.body === 'string' && init.body) body = JSON.parse(init.body)
    // a file: the mock looks only at its name and size (farmFiles.ts)
    else if (init?.body instanceof Blob) body = { name: (init.body as Partial<File>).name ?? '', size: init.body.size, type: init.body.type }
    if (latency) await new Promise((r) => setTimeout(r, latency))
    const r = server.handle(init?.method ?? 'GET', path, body)
    const headers = new Headers(r.headers)
    if (r.bytes) return new Response(r.bytes, { status: r.status, headers })
    if (r.text !== undefined) {
      if (!headers.has('Content-Type')) headers.set('Content-Type', 'text/plain')
      return new Response(r.text, { status: r.status, headers })
    }
    if (r.body === undefined) return new Response(null, { status: r.status, headers })
    headers.set('Content-Type', 'application/json')
    return new Response(JSON.stringify(r.body), { status: r.status, headers })
  }
  ;(globalThis as { EventSource?: unknown }).EventSource = MockEventSource
  return {
    server,
    restore: () => {
      globalThis.fetch = original
      ;(globalThis as { EventSource?: unknown }).EventSource = originalES
      MockEventSource.instances.clear()
    },
  }
}
