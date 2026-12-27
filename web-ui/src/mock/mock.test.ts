// The mock API must answer the round 1 routes the way the real server does, because
// the dashboard tests of the parallel contracts run against it.
import { MockServer } from './server'
import { artifactPath } from './taskFixtures'
import type { GitAccount, GitRepo, Project, Skill, TaskDetail, Worker } from '../api/types'

const call = <T>(s: MockServer, method: string, path: string, body?: unknown) => {
  const r = s.handle(method, path, body)
  return { status: r.status, body: r.body as T }
}

describe('mock server: round 1 routes', () => {
  it('git accounts: connect, list repositories sorted, refuse a bad token, conflict on delete', () => {
    const s = new MockServer()
    expect(call<GitAccount[]>(s, 'GET', '/api/git-accounts').body).toEqual([])
    expect(call(s, 'POST', '/api/git-accounts', { provider: 'github', base_url: 'https://github.com', name: 'me', token: 'bad' }).status).toBe(400)
    const a = call<GitAccount>(s, 'POST', '/api/git-accounts', { provider: 'github', base_url: 'https://github.com', name: 'me', token: 'ok' })
    expect(a.status).toBe(201)
    const repos = call<GitRepo[]>(s, 'GET', `/api/git-accounts/${a.body.id}/repositories`).body
    expect(repos.map((r) => r.full_name)).toEqual(['acme/payments', 'acme/web'])
    expect(repos[1]!.can_push).toBe(false)
    // linked repository: delete is refused and names the project
    s.projects[0]!.repositories[0]!.git_account_id = a.body.id
    const del = call<{ error: string; message: string }>(s, 'DELETE', `/api/git-accounts/${a.body.id}`)
    expect(del.status).toBe(409)
    expect(del.body.error).toBe('git_account_in_use')
    expect(del.body.message).toContain(s.projects[0]!.name)
    expect(call<GitAccount[]>(s, 'GET', '/api/git-accounts').body[0]!.repositories).toBe(1)
    s.projects[0]!.repositories[0]!.git_account_id = null
    expect(call(s, 'DELETE', `/api/git-accounts/${a.body.id}`).status).toBe(204)
  })

  it('skills: put, get, list in the project, delete', () => {
    const s = new MockServer()
    const put = call<Skill>(s, 'PUT', '/api/projects/1/skills/style-guide', { body: '---\ndescription: How we write code\n---\n# Style\n' })
    expect(put.status).toBe(200)
    expect(put.body.description).toBe('How we write code')
    expect(call<Skill>(s, 'GET', '/api/projects/1/skills/style-guide').body.body).toContain('# Style')
    expect(call<Project>(s, 'GET', '/api/projects/1').body.skills.map((k) => k.name)).toEqual(['style-guide'])
    expect(call(s, 'PUT', '/api/projects/1/skills/empty', { body: ' ' }).status).toBe(400)
    expect(call(s, 'DELETE', '/api/projects/1/skills/style-guide').status).toBe(204)
    expect(call(s, 'GET', '/api/projects/1/skills/style-guide').status).toBe(404)
  })

  it('workers: slots 1..64, at least one field', () => {
    const s = new MockServer()
    const id = s.workers[0]!.id
    expect(call(s, 'PATCH', `/api/workers/${id}`, {}).status).toBe(400)
    expect(call(s, 'PATCH', `/api/workers/${id}`, { slots: 0 }).status).toBe(400)
    expect(call(s, 'PATCH', `/api/workers/${id}`, { slots: 65 }).status).toBe(400)
    expect(call<Worker>(s, 'PATCH', `/api/workers/${id}`, { slots: 3 }).body.slots_total).toBe(3)
  })

  it('answer: exactly one of text or answers, one answer per question', () => {
    const s = new MockServer()
    const t = s.tasks.find((x) => x.human_reason === 'question')!
    expect(t.questions.length).toBe(2)
    expect(call(s, 'POST', `/api/tasks/${t.id}/answer`, {}).status).toBe(400)
    expect(call(s, 'POST', `/api/tasks/${t.id}/answer`, { text: 'a', answers: ['b'] }).status).toBe(400)
    expect(call(s, 'POST', `/api/tasks/${t.id}/answer`, { answers: ['only one'] }).status).toBe(400)
    const ok = call<TaskDetail>(s, 'POST', `/api/tasks/${t.id}/answer`, { answers: ['1 hour', 'Decide yourself'] })
    expect(ok.status).toBe(200)
    expect(ok.body.questions).toEqual([])
  })

  it('every seeded task has the round 1 fields', () => {
    const s = new MockServer()
    for (const t of s.tasks) {
      expect(Array.isArray(t.questions) && Array.isArray(t.artifacts)).toBe(true)
      expect(t.tokens.cost_usd).toBeTypeOf('number')
    }
    expect(s.tasks.find((t) => t.id === 133)!.report?.source).toBe('file')
    expect(artifactPath(1, 7)).toBe('/api/tasks/1/artifacts/7')
  })
})
