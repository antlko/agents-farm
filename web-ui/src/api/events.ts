// Live updates: one SSE stream of "something changed" hints. The client refetches.
import type { SseEventName, SseEvents } from './types'

export interface EventSourceLike {
  addEventListener(type: string, listener: (e: { data?: string }) => void): void
  close(): void
  onopen: ((e: unknown) => void) | null
  onerror: ((e: unknown) => void) | null
}
export type EventSourceFactory = (url: string) => EventSourceLike

export interface LiveStatus {
  connected: boolean
  /** when the data on screen was last known to be current (set while disconnected for over `bannerAfterMs`) */
  asOf: Date | null
}

export interface LiveHandlers {
  onEvent: <K extends SseEventName>(name: K, data: SseEvents[K]) => void
  /** after a reconnect: refetch everything */
  onReconnect: () => void
  onStatus: (s: LiveStatus) => void
}

export const EVENT_NAMES: SseEventName[] = ['task', 'worker', 'project', 'pipeline', 'llm_node', 'log']

export class LiveConnection {
  private es: EventSourceLike | null = null
  private lostAt: Date | null = null
  private timer: ReturnType<typeof setTimeout> | null = null
  private everOpened = false
  private stopped = false

  constructor(
    private url: string,
    private handlers: LiveHandlers,
    private create: EventSourceFactory = (u) => new EventSource(u) as unknown as EventSourceLike,
    private now: () => Date = () => new Date(),
    /** the banner shows only after this long without a connection */
    private bannerAfterMs = 5000,
  ) {}

  start(): void {
    this.stopped = false
    const es = this.create(this.url)
    this.es = es
    es.onopen = () => {
      if (this.stopped) return
      const wasLost = this.lostAt !== null
      this.lostAt = null
      if (this.timer) clearTimeout(this.timer)
      this.timer = null
      this.handlers.onStatus({ connected: true, asOf: null })
      if (wasLost && this.everOpened) this.handlers.onReconnect()
      this.everOpened = true
    }
    es.onerror = () => {
      if (this.stopped || this.lostAt) return
      this.lostAt = this.now()
      const asOf = this.lostAt
      this.timer = setTimeout(() => {
        if (this.lostAt) this.handlers.onStatus({ connected: false, asOf })
      }, this.bannerAfterMs)
    }
    for (const name of EVENT_NAMES) {
      es.addEventListener(name, (e) => {
        let data: unknown = {}
        try {
          data = e.data ? JSON.parse(e.data) : {}
        } catch {
          return
        }
        this.handlers.onEvent(name, data as never)
      })
    }
  }

  stop(): void {
    this.stopped = true
    if (this.timer) clearTimeout(this.timer)
    this.timer = null
    this.es?.close()
    this.es = null
  }
}

// ---- log hints: the log view subscribes and fetches from its own offset ----
type LogListener = (e: SseEvents['log']) => void
const logListeners = new Set<LogListener>()
export function subscribeLog(fn: LogListener): () => void {
  logListeners.add(fn)
  return () => logListeners.delete(fn)
}
export function emitLog(e: SseEvents['log']): void {
  logListeners.forEach((f) => f(e))
}
