// Shared texts of the mock API: the built-in ones and what the user changed. MockServer owns one instance (`server.texts`).
import type { Alert, SharedText, TextToken } from '../api/types'
import { LIMITS } from '../api/types'
import { TEXTS } from './builtin'
import type { MockResponse, MockServer } from './server'

export class MockTexts {
  /** key -> the user's text */
  changed = new Map<string, string>()

  constructor(private s: MockServer) {}

  private missing(key: string, body: string): TextToken[] {
    return (TEXTS.find((t) => t.key === key)?.required ?? []).filter((t) => !body.includes(t.text))
  }

  /** Why a text cannot be saved, in the server's words; '' = it can. */
  problem(key: string, body: string): string {
    const t = TEXTS.find((x) => x.key === key)
    if (!t) return `There is no shared text '${key}'.`
    if (new TextEncoder().encode(body).length > LIMITS.sharedText) return 'The text is too long (at most 16 KB).'
    if (!body.trim() && !t.may_be_empty) return 'The text cannot be empty. Write it or reset it to the built-in text.'
    const missing = this.missing(key, body)
    if (missing.length === 0) return ''
    return `The farm needs these words in the text: ${missing.map((m) => `\`${m.text}\` (${m.why})`).join(', ')}. Put them back or reset the text.`
  }

  /** The text the farm uses: the user's, unless it lacks something the farm needs. */
  get(key: string): string {
    const own = this.changed.get(key)
    if (own !== undefined && this.problem(key, own) === '') return own.trimEnd()
    return TEXTS.find((t) => t.key === key)?.default ?? ''
  }

  list(): SharedText[] {
    return TEXTS.map((t) => {
      const own = this.changed.get(t.key)
      return { key: t.key, group: t.group, title: t.title, when: t.when, body: own ?? t.default, default: t.default, changed: own !== undefined, required: t.required, missing: own === undefined ? [] : this.missing(t.key, own) }
    })
  }

  alerts(): Alert[] {
    return this.list().filter((t) => t.changed && this.problem(t.key, t.body) !== '').map((t) => ({
      id: `text:${t.key}`, read: false, code: 'text_outdated', severity: 'warning', title: 'A shared text needs an update',
      detail: `${t.title}: the farm uses its built-in text until you add ${t.missing.map((m) => m.text).join(', ')}.`, fix: 'Open Agents, Shared texts', worker_id: null, since: this.s.startedAt.toISOString(),
    }))
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    if (path === '/api/texts' && method === 'GET') return { status: 200, body: this.list() }
    const key = /^\/api\/texts\/([a-z-]+)$/.exec(path)?.[1]
    if (!key || (method !== 'PUT' && method !== 'DELETE')) return null
    if (!TEXTS.some((t) => t.key === key)) return { status: 404, body: { error: 'not_found', message: `There is no shared text '${key}'.` } }
    if (method === 'DELETE') this.changed.delete(key)
    else {
      const body = String(b.body ?? '').replace(/\r\n/g, '\n')
      const message = this.problem(key, body)
      if (message) return { status: 400, body: { error: 'invalid', message, fields: { body: message } } }
      if (body.trimEnd() === TEXTS.find((t) => t.key === key)!.default) this.changed.delete(key)
      else this.changed.set(key, body)
    }
    this.s.emit('pipeline', { id: 0 })
    return method === 'DELETE' ? { status: 204 } : { status: 200, body: this.list().find((t) => t.key === key) }
  }
}
