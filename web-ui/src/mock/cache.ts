// What a project takes on the workers, in the mock API: GET /api/projects/{id}/cache and POST .../cache/clear.
// The numbers are made up from the ids (the same every time). A clear shows as pending at once and is done
// a moment later when the worker is online; for an offline worker it waits (and shows so).
import type { CacheWorker, ProjectCache } from '../api/types'
import type { MockResponse, MockServer } from './server'

interface Held {
  mirror: number
  steps: number
}

const MB = 1024 * 1024

export class MockCache {
  /** project id -> worker id -> what is kept */
  private held = new Map<number, Map<number, Held>>()
  private pending = new Set<string>()
  private reported = new Map<number, string>()

  constructor(private s: MockServer) {}

  private of(projectId: number): Map<number, Held> {
    let m = this.held.get(projectId)
    if (!m) {
      m = new Map()
      for (const w of this.s.workers) {
        // two thirds of the workers have a copy; the odd one also keeps the folders of a failed step
        if ((w.id + projectId) % 3 === 0 || w.update_required) continue
        m.set(w.id, { mirror: (180 + ((w.id * 97 + projectId * 53) % 620)) * MB, steps: (w.id + projectId) % 2 === 0 ? (40 + ((w.id * 31) % 160)) * MB : 0 })
      }
      this.held.set(projectId, m)
    }
    return m
  }

  private view(projectId: number): ProjectCache {
    const p = this.s.projects.find((x) => x.id === projectId)!
    const rows: CacheWorker[] = []
    for (const w of this.s.workers) {
      if (!p.all_workers && !p.worker_ids.includes(w.id)) continue
      const h = this.of(projectId).get(w.id) ?? { mirror: 0, steps: 0 }
      const pending = this.pending.has(`${projectId}:${w.id}`)
      if (w.update_required) {
        rows.push({ worker_id: w.id, name: w.name, online: w.status !== 'offline', update_required: true, bytes: 0, mirror_bytes: 0, step_bytes: 0, pending: false, reported_at: null })
        continue
      }
      if (h.mirror + h.steps === 0 && !pending) continue
      const at = this.reported.get(w.id) ?? new Date(this.s.now().getTime() - (2 + w.id) * 60_000).toISOString()
      rows.push({ worker_id: w.id, name: w.name, online: w.status !== 'offline', update_required: false, bytes: h.mirror + h.steps, mirror_bytes: h.mirror, step_bytes: h.steps, pending, reported_at: at })
    }
    return { workers: rows.sort((a, b) => b.bytes - a.bytes) }
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    const m = path.match(/^\/api\/projects\/(\d+)\/cache(\/clear)?$/)
    if (!m) return null
    const id = Number(m[1])
    if (!this.s.projects.some((p) => p.id === id)) return { status: 404, body: { error: 'not_found', message: 'There is no project with this number.' } }
    if (!m[2]) return method === 'GET' ? { status: 200, body: this.view(id) } : null
    if (method !== 'POST') return null
    const only = typeof b.worker_id === 'number' ? b.worker_id : null
    const rows = this.view(id).workers
    if (only !== null && !rows.some((r) => r.worker_id === only) && !this.s.workers.some((w) => w.id === only)) return { status: 404, body: { error: 'not_found', message: 'This project does not use that worker.' } }
    for (const r of rows) {
      if ((only !== null && r.worker_id !== only) || r.update_required || r.bytes === 0 || r.pending) continue
      const key = `${id}:${r.worker_id}`
      this.pending.add(key)
      // the worker answers in a moment; one that is offline keeps the request until it is back
      if (r.online) {
        setTimeout(() => {
          this.of(id).set(r.worker_id, { mirror: 0, steps: 0 })
          this.pending.delete(key)
          this.reported.set(r.worker_id, this.s.now().toISOString())
          this.s.emit('project', { id })
        }, 1500)
      }
    }
    this.s.emit('project', { id })
    return { status: 200, body: this.view(id) }
  }
}
