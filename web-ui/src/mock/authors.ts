// Commit authors and the pull request text of a task, in the mock API: GET, POST, DELETE /api/commit-authors and
// GET, PUT, DELETE /api/tasks/{id}/pr-text. The text is made from the task like the server does (no report).
import type { CommitAuthor, CommitAuthors, PRText, TaskDetail } from '../api/types'
import type { MockResponse, MockServer } from './server'

interface Stored {
  author_id: number | null
  text: { title: string; body: string; commit_message: string } | null
}

const err = (status: number, error: string, message: string, fields?: Record<string, string>): MockResponse => ({ status, body: { error, message, ...(fields ? { fields } : {}) } })

/** what the server would remove: an address, an email, a token shape, a password assignment (the mock knows four) */
export function removedKinds(text: string): string[] {
  const kinds: string[] = []
  if (/\b\d{1,3}(\.\d{1,3}){3}\b/.test(text)) kinds.push('address')
  if (/[\w.+-]+@[\w-]+(\.[\w-]+)*\.[a-z]{2,}/i.test(text)) kinds.push('email')
  if (/password\s*=\s*\S+/i.test(text)) kinds.push('password')
  if (/ghp_[A-Za-z0-9]{20,}/.test(text)) kinds.push('token')
  return kinds.sort()
}

export class MockAuthors {
  authors: CommitAuthor[] = []
  private stored = new Map<number, Stored>()
  private nextId = 1

  constructor(private s: MockServer) {}

  private botOf(): CommitAuthors['bot'] {
    return { name: 'Agent Farm', email: 'agent-farm@localhost' }
  }

  /** a new task keeps the author chosen on the New task page */
  setAuthor(taskId: number, authorId: number | null): void {
    this.stored.set(taskId, { author_id: authorId, text: null })
  }

  /** Send back: the text goes, the author stays */
  resetText(taskId: number): void {
    const x = this.stored.get(taskId)
    if (x) x.text = null
  }

  hasAuthor(id: number): boolean {
    return this.authors.some((a) => a.id === id)
  }

  private generated(t: TaskDetail): { title: string; body: string; commit_message: string } {
    const title = t.title
    const parts = ['## Task\n\n' + [t.title, t.description].filter((x) => x.trim()).join('\n\n') + (t.done_when ? `\n\nDone when: ${t.done_when}` : '')]
    parts.push(`Created by Agent Farm (task #${t.id}).`)
    const body = parts.join('\n\n')
    return { title, body, commit_message: `${title}\n\n${body}` }
  }

  private editable(t: TaskDetail): boolean {
    if (t.status === 'canceled' || t.status === 'completed') return false
    const pr = t.steps.find((s) => s.type === 'pull_request')
    return !!pr && (pr.status === 'pending' || pr.status === 'queued' || pr.status === 'error')
  }

  private view(t: TaskDetail): PRText {
    const x = this.stored.get(t.id) ?? { author_id: null, text: null }
    const text = x.text ?? this.generated(t)
    const author = x.author_id !== null && this.hasAuthor(x.author_id) ? x.author_id : null
    const repo = t.repository
    return {
      ...text,
      edited: x.text !== null,
      editable: this.editable(t),
      author_id: author,
      has_pull_request: repo.provider === 'github' || repo.provider === 'gitlab',
      removed: removedKinds(`${t.title}\n${t.description}`),
    }
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    let m: RegExpMatchArray | null
    if (path === '/api/commit-authors') {
      if (method === 'GET') return { status: 200, body: { bot: this.botOf(), authors: this.authors } satisfies CommitAuthors }
      if (method === 'POST') {
        const name = String(b.name ?? '').trim()
        const email = String(b.email ?? '').trim()
        const fields: Record<string, string> = {}
        if (!name || name.length > 100 || /[<>]/.test(name) || !/[\p{L}\p{N}]/u.test(name)) fields.name = 'Use a name of 1 to 100 characters with a letter or digit, without < or >.'
        if (!/^[^@\s<>]+@[^@\s<>]+\.[^@\s<>]+$/.test(email)) fields.email = 'Enter an email address like name@example.com.'
        if (Object.keys(fields).length) return err(400, 'invalid', Object.values(fields)[0]!, fields)
        if (this.authors.some((a) => a.name === name && a.email === email)) return err(400, 'invalid', 'This author already exists.', { email: 'This author already exists.' })
        const a = { id: this.nextId++, name, email }
        this.authors.push(a)
        return { status: 201, body: a }
      }
      return null
    }
    if ((m = path.match(/^\/api\/commit-authors\/(\d+)$/)) && method === 'DELETE') {
      const id = Number(m[1])
      if (!this.hasAuthor(id)) return err(404, 'not_found', 'That author does not exist (it may have been removed).')
      this.authors = this.authors.filter((a) => a.id !== id)
      return { status: 204 }
    }
    if ((m = path.match(/^\/api\/tasks\/(\d+)\/pr-text$/))) {
      const t = this.s.task(Number(m[1]))
      if (!t) return err(404, 'not_found', 'There is no task with this number.')
      if (!t.pipeline.steps.some((s) => s.type === 'pull_request')) return err(404, 'not_found', 'This task has no pull request step.')
      if (method === 'GET') return { status: 200, body: this.view(t) }
      if (!this.editable(t)) return err(409, 'wrong_state', 'The pull request text cannot change now.')
      const cur = this.stored.get(t.id) ?? { author_id: null, text: null }
      if (method === 'DELETE') {
        this.stored.set(t.id, { ...cur, text: null })
      } else if (method === 'PUT') {
        const authorId = typeof b.author_id === 'number' ? b.author_id : null
        if (authorId !== null && !this.hasAuthor(authorId)) return err(400, 'invalid', 'That author does not exist.', { author_id: 'That author does not exist.' })
        const tx = b.text as { title?: string; body?: string; commit_message?: string } | null
        let text = cur.text
        if (tx) {
          const next = { title: String(tx.title ?? '').trim(), body: String(tx.body ?? '').trim(), commit_message: String(tx.commit_message ?? '').trim() }
          const fields: Record<string, string> = {}
          if (!next.title || next.title.length > 256 || /[\r\n]/.test(next.title)) fields.title = 'Write the title, one line.'
          if (!next.commit_message) fields.commit_message = 'Write the commit message.'
          for (const [k, v] of Object.entries(next)) {
            const kinds = removedKinds(v)
            if (kinds.length) fields[k] = `This text has a ${kinds.join(', ')}. Remove it.`
          }
          const first = Object.values(fields)[0]
          if (first) return err(400, 'invalid', first, fields)
          text = next
        }
        this.stored.set(t.id, { author_id: authorId, text })
      } else return null
      this.s.emit('task', { id: t.id })
      return { status: 200, body: this.view(t) }
    }
    return null
  }
}
