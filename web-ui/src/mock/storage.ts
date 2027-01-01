// The disk of a whole worker, in the mock API: GET /api/workers/{id}/storage and POST .../storage/clear.
// The numbers are made up from the id (the same every time). A clear shows as pending at once and is done a
// moment later when the worker is online; for an offline worker it waits. Worker 2 has no Docker measured.
import type { StorageItem, StorageKind, WorkerStorage } from '../api/types'
import type { MockResponse, MockServer } from './server'

const MB = 1024 * 1024
const KINDS: StorageKind[] = ['mirrors', 'steps', 'logs', 'containers', 'images', 'build_cache']

export class MockStorage {
  private size = new Map<number, Map<StorageKind, { bytes: number; count: number }>>()
  private pending = new Map<number, Set<StorageKind>>()
  private reported = new Map<number, string>()

  constructor(private s: MockServer) {}

  private sizes(id: number) {
    let m = this.size.get(id)
    if (!m) {
      m = new Map()
      m.set('mirrors', { bytes: (300 + ((id * 97) % 900)) * MB, count: 2 + (id % 4) })
      m.set('steps', { bytes: (60 + ((id * 31) % 300)) * MB, count: 1 + (id % 3) })
      m.set('logs', { bytes: (4 + (id % 9)) * MB, count: 12 + id })
      m.set('containers', { bytes: id % 2 === 0 ? 0 : 35 * MB, count: id % 2 === 0 ? 0 : 3 })
      m.set('images', { bytes: (1200 + ((id * 211) % 1500)) * MB, count: 2 + (id % 3) })
      m.set('build_cache', { bytes: (8000 + ((id * 503) % 9000)) * MB, count: 90 + id })
      this.size.set(id, m)
    }
    return m
  }

  private view(id: number): WorkerStorage {
    const w = this.s.workers.find((x) => x.id === id)!
    const online = w.status !== 'offline'
    if (w.update_required) return { items: [], bytes: 0, online, update_required: true, docker_measured: false, reported_at: null }
    const docker = id !== 2
    const pend = this.pending.get(id) ?? new Set<StorageKind>()
    const items: StorageItem[] = []
    for (const k of KINDS) {
      if (!docker && (k === 'containers' || k === 'images' || k === 'build_cache')) continue
      const v = this.sizes(id).get(k)!
      items.push({ kind: k, bytes: v.bytes, count: v.count, pending: pend.has(k) })
    }
    const at = this.reported.get(id) ?? new Date(this.s.now().getTime() - (3 + id) * 60_000).toISOString()
    return { items, bytes: items.reduce((n, i) => n + i.bytes, 0), online, update_required: false, docker_measured: docker, reported_at: at }
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    const m = path.match(/^\/api\/workers\/(\d+)\/storage(\/clear)?$/)
    if (!m) return null
    const id = Number(m[1])
    const w = this.s.workers.find((x) => x.id === id)
    if (!w) return { status: 404, body: { error: 'not_found', message: 'That worker does not exist (it may have been removed).' } }
    if (!m[2]) return method === 'GET' ? { status: 200, body: this.view(id) } : null
    if (method !== 'POST') return null
    if (w.update_required) return { status: 409, body: { error: 'worker_update_required', message: 'Update farm-node on this worker first.' } }
    const kinds = Array.isArray(b.kinds) ? (b.kinds as unknown[]) : []
    if (kinds.length === 0 || !kinds.every((k) => KINDS.includes(k as StorageKind)))
      return { status: 400, body: { error: 'invalid', message: 'Choose what to clear.', fields: { kinds: 'Choose what to clear.' } } }
    const pend = this.pending.get(id) ?? new Set<StorageKind>()
    this.pending.set(id, pend)
    for (const k of kinds as StorageKind[]) {
      if (pend.has(k)) continue
      pend.add(k)
      if (w.status !== 'offline') {
        setTimeout(() => {
          this.sizes(id).set(k, { bytes: 0, count: 0 })
          pend.delete(k)
          this.reported.set(id, this.s.now().toISOString())
          this.s.emit('worker', { id })
        }, 1500)
      }
    }
    this.s.emit('worker', { id })
    return { status: 200, body: this.view(id) }
  }
}
