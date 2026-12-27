// Services in the mock API: a project's own, a worker's, the switches of the project, the presets.
// A secret's value is kept apart and never leaves in an answer (the server does the same).
import type { ProjectServices, Service, ServiceField, ServiceInput, ServicePreset, WorkerServiceChoice } from '../api/types'
import type { MockResponse, MockServer } from './server'
import { reservedSecretName, secretRefs } from '../lib/composeSecrets'

const NAME = /^[a-z][a-z0-9-]{0,31}$/
const ENV = /^[A-Z][A-Z0-9_]{0,63}$/

export const MOCK_PRESETS: ServicePreset[] = [
  {
    id: 'postgres',
    title: 'Postgres',
    name: 'postgres',
    compose: `services:\n  postgres:\n    image: postgres:17\n    environment:\n      POSTGRES_PASSWORD: \${FARM_PASSWORD}\n      POSTGRES_DB: app\n    tmpfs:\n      - /var/lib/postgresql/data\n    healthcheck:\n      test: ["CMD", "pg_isready", "-h", "127.0.0.1", "-U", "postgres"]\n      interval: 2s\n      timeout: 3s\n      retries: 30\n    x-farm-env:\n      DATABASE_URL: postgres://postgres:\${FARM_PASSWORD}@postgres:5432/app?sslmode=disable\n`,
  },
  {
    id: 'mysql',
    title: 'MySQL',
    name: 'mysql',
    compose: `services:\n  mysql:\n    image: mysql:8.4\n    mem_limit: 1g\n    command: --skip-log-bin --innodb-use-native-aio=0 --innodb-redo-log-capacity=32M --performance-schema=OFF\n    environment:\n      MYSQL_ROOT_PASSWORD: \${FARM_PASSWORD}\n      MYSQL_DATABASE: app\n      MYSQL_USER: app\n      MYSQL_PASSWORD: \${FARM_PASSWORD}\n    tmpfs:\n      - /var/lib/mysql\n    healthcheck:\n      test: ["CMD", "mysqladmin", "ping", "-h", "127.0.0.1"]\n      interval: 3s\n      timeout: 3s\n      retries: 40\n    x-farm-env:\n      MYSQL_URL: mysql://app:\${FARM_PASSWORD}@mysql:3306/app\n`,
  },
  {
    id: 'redis',
    title: 'Redis',
    name: 'redis',
    compose: `services:\n  redis:\n    image: redis:8\n    command: --save "" --appendonly no\n    tmpfs:\n      - /data\n    healthcheck:\n      test: ["CMD", "redis-cli", "ping"]\n      interval: 2s\n      timeout: 3s\n      retries: 30\n    x-farm-env:\n      REDIS_URL: redis://redis:6379/0\n`,
  },
]

interface Row {
  owner: 'project' | 'worker'
  ownerId: number
  s: Service
  /** secret values by field label */
  secrets: Map<string, string>
}

const err = (status: number, error: string, message: string, fields?: Record<string, string>): MockResponse => ({ status, body: { error, message, ...(fields ? { fields } : {}) } })

export class MockServices {
  private rows: Row[] = []
  /** project id -> switched-on worker service names */
  private on = new Map<number, string[]>()
  private nextId = 1

  constructor(private s: MockServer) {
    // one existing service on the first worker, so the pages are not empty
    this.add('worker', 1, {
      name: 'crm-db',
      type: 'external',
      kind: 'postgres',
      note: 'Test copy of the CRM database.',
      fields: [
        { key: 'Host', env: 'CRM_DB_HOST', secret: false, value: '10.0.0.5', has_value: true },
        { key: 'User', env: 'CRM_DB_USER', secret: false, value: 'tester', has_value: true },
        { key: 'Password', env: 'CRM_DB_PASSWORD', secret: true, value: 'test-pass-1', has_value: true },
      ],
      compose: '',
    })
  }

  private add(owner: 'project' | 'worker', ownerId: number, i: ServiceInput): Row {
    const secrets = new Map<string, string>()
    const fields = i.fields.map((f): ServiceField => {
      if (f.secret) {
        if (f.value) secrets.set(f.key, f.value)
        return { ...f, value: '', has_value: secrets.has(f.key) }
      }
      return { ...f, has_value: f.value !== '' }
    })
    const row: Row = { owner, ownerId, secrets, s: { id: this.nextId++, name: i.name, type: i.type, kind: i.kind, note: i.note, fields, compose: i.compose, used_by: [], updated_at: this.s.now().toISOString() } }
    this.rows.push(row)
    return row
  }

  private of(owner: 'project' | 'worker', id: number): Row[] {
    return this.rows.filter((r) => r.owner === owner && r.ownerId === id)
  }

  /** The service with its `used_by` filled in (a worker's service: the projects that switched the name on). */
  private view(r: Row): Service {
    if (r.owner === 'project') return { ...r.s, used_by: [] }
    const used = this.s.projects.filter((p) => (this.on.get(p.id) ?? []).includes(r.s.name) && (p.all_workers || p.worker_ids.includes(r.ownerId)))
    return { ...r.s, used_by: used.map((p) => ({ id: p.id, name: p.name, color: p.color })) }
  }

  private project(id: number): ProjectServices {
    const p = this.s.projects.find((x) => x.id === id)!
    const own = this.of('project', id)
    const chosen = this.on.get(id) ?? []
    const names = new Map<string, WorkerServiceChoice>()
    for (const w of this.s.workers) {
      if (!p.all_workers && !p.worker_ids.includes(w.id)) continue
      for (const r of this.of('worker', w.id)) {
        const c = names.get(r.s.name) ?? { name: r.s.name, type: r.s.type, kind: r.s.kind, note: r.s.note, workers: [], on: chosen.includes(r.s.name) }
        c.workers.push({ id: w.id, name: w.name })
        names.set(r.s.name, c)
      }
    }
    const problems: string[] = []
    // the secrets a started service references that the project does not have
    const lacks = (r: Row) => secretRefs(r.s.compose).filter((n) => !p.secrets.some((x) => x.name === n))
    const seenSecret = new Set<string>()
    const needSecret = (r: Row) => {
      if (r.s.type !== 'started') return
      for (const n of lacks(r)) {
        if (seenSecret.has(n)) continue
        seenSecret.add(n)
        problems.push(`A service needs the secret ${n}, which this project does not have. Add it to the project's secrets.`)
      }
    }
    own.forEach(needSecret)
    for (const n of chosen) {
      for (const w of this.s.workers) {
        if (!p.all_workers && !p.worker_ids.includes(w.id)) continue
        this.of('worker', w.id).filter((r) => r.s.name === n).forEach(needSecret)
      }
      if (own.some((r) => r.s.name === n)) problems.push(`${n} is a service of this project and of a worker. Rename one of them.`)
      for (const w of this.s.workers) {
        if (!p.all_workers && !p.worker_ids.includes(w.id)) continue
        if (!this.of('worker', w.id).some((r) => r.s.name === n)) problems.push(`${w.name} has no service ${n}. Add it on the worker's page or switch it off here.`)
      }
    }
    return { own: own.map((r) => this.view(r)), from_workers: [...names.values()], problems }
  }

  private check(owner: 'project' | 'worker', ownerId: number, b: ServiceInput, keep?: Row): MockResponse | null {
    const fields: Record<string, string> = {}
    if (!NAME.test(b.name)) fields.name = 'Use lower-case letters, digits and dashes, starting with a letter.'
    else if (this.of(owner, ownerId).some((r) => r !== keep && r.s.name === b.name)) fields.name = 'There is a service with this name already.'
    if (b.note.length > 500) fields.note = 'At most 500 characters.'
    if (b.type === 'started') {
      const lines = b.compose.split('\n')
      const at = lines.findIndex((l) => /^\s+(volumes|ports|privileged|network_mode|build):/.test(l))
      if (at >= 0) {
        const key = /^\s+(\w+):/.exec(lines[at]!)![1]
        fields.compose = key === 'ports' ? `Line ${at + 1}: ports are not needed: the step reaches this service by its name.` : `Line ${at + 1}: ${key} is not available here. Use tmpfs for temporary data.`
      } else if (!/^\s+image:\s*\S/m.test(b.compose)) fields.compose = 'Add a service with an image.'
      else {
        // the dollar sign: $$, ${FARM_PASSWORD} and ${NAME} of a project secret are the only uses
        const text = b.compose
        for (let i = 0; i < text.length && !fields.compose; i++) {
          if (text[i] !== '$') continue
          if (text[i + 1] === '$') {
            i++
            continue
          }
          const end = text.indexOf('}', i)
          const name = text[i + 1] === '{' && end > 0 ? text.slice(i + 2, end) : ''
          const line = text.slice(0, i).split('\n').length
          if (name === 'FARM_PASSWORD') i = end
          else if (/^[A-Z][A-Z0-9_]{0,63}$/.test(name) && !reservedSecretName(name)) i = end
          else fields.compose = `Line ${line}: a $ must be written $$, or be \${FARM_PASSWORD} or \${SECRET_NAME} of a project secret.`
        }
      }
    } else {
      const seen = new Set<string>()
      b.fields.forEach((f, i) => {
        if (!ENV.test(f.env)) fields[`fields.${i}.env`] = 'Use capital letters, digits and underscores.'
        else if (seen.has(f.env)) fields[`fields.${i}.env`] = 'This variable is used twice.'
        seen.add(f.env)
        const saved = keep?.secrets.get(f.key)
        if (f.secret && f.value === '' && !saved) fields[`fields.${i}.value`] = 'Type a value.'
        if (f.secret && f.value !== '' && f.value.length < 4) fields[`fields.${i}.value`] = 'At least 4 characters.'
      })
    }
    return Object.keys(fields).length ? err(400, 'invalid', 'Some fields need a change.', fields) : null
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    if (path === '/api/service-presets') return method === 'GET' ? { status: 200, body: MOCK_PRESETS } : null
    let m = path.match(/^\/api\/(projects|workers)\/(\d+)\/services(?:\/(\d+))?$/)
    if (m) {
      const owner = m[1] === 'projects' ? 'project' : 'worker'
      const id = Number(m[2])
      const exists = owner === 'project' ? this.s.projects.some((p) => p.id === id) : this.s.workers.some((w) => w.id === id)
      if (!exists) return err(404, 'not_found', owner === 'project' ? 'There is no project with this number.' : 'There is no worker with this number.')
      const input = b as unknown as ServiceInput
      if (!m[3]) {
        if (method === 'GET') return { status: 200, body: owner === 'project' ? this.project(id) : this.of('worker', id).map((r) => this.view(r)) }
        if (method !== 'POST') return null
        const bad = this.check(owner, id, input)
        if (bad) return bad
        const row = this.add(owner, id, input)
        this.s.emit(owner === 'project' ? 'project' : 'worker', { id })
        return { status: 201, body: this.view(row) }
      }
      const row = this.of(owner, id).find((r) => r.s.id === Number(m![3]))
      if (!row) return err(404, 'not_found', 'There is no such service here.')
      if (method === 'DELETE') {
        this.rows = this.rows.filter((r) => r !== row)
        this.s.emit(owner === 'project' ? 'project' : 'worker', { id })
        return { status: 204, body: undefined }
      }
      if (method !== 'PUT') return null
      if (input.type !== row.s.type) return err(400, 'invalid', 'The type cannot change.', { type: 'The type cannot change.' })
      const bad = this.check(owner, id, input, row)
      if (bad) return bad
      const fresh = new Map<string, string>()
      const fields = input.fields.map((f): ServiceField => {
        if (!f.secret) return { ...f, has_value: f.value !== '' }
        const v = f.value || row.secrets.get(f.key) || ''
        if (v) fresh.set(f.key, v)
        return { ...f, value: '', has_value: v !== '' }
      })
      row.secrets = fresh
      const oldName = row.s.name
      row.s = { ...row.s, name: input.name, kind: input.kind, note: input.note, fields, compose: input.compose, updated_at: this.s.now().toISOString() }
      if (owner === 'worker' && oldName !== input.name) for (const [pid, names] of this.on) this.on.set(pid, names.map((n) => (n === oldName ? input.name : n)))
      this.s.emit(owner === 'project' ? 'project' : 'worker', { id })
      return { status: 200, body: this.view(row) }
    }
    m = path.match(/^\/api\/projects\/(\d+)\/worker-services$/)
    if (m && method === 'PUT') {
      const id = Number(m[1])
      if (!this.s.projects.some((p) => p.id === id)) return err(404, 'not_found', 'There is no project with this number.')
      this.on.set(id, [...((b.names as string[]) ?? [])])
      this.s.emit('project', { id })
      return { status: 200, body: this.project(id) }
    }
    return null
  }

  /** The lines of the prompt for a project: its own services in full, the switched-on ones of workers as "(from the worker)". */
  promptLines(projectId: number): string[] {
    if (projectId === 0) return []
    const line = (r: Row, from: string): string => {
      const vars = r.s.fields.map((f) => (f.secret ? `${f.env} (secret)` : `${f.env}=${f.value}`)).join(', ')
      const how = r.s.type === 'started' ? 'started for this step' : 'already running'
      return `- ${r.s.name} (${kindOf(r.s.kind)}, ${how})${from}${r.s.note ? `: ${r.s.note}` : ''}${vars ? ` ${vars}` : ''}`
    }
    const own = this.of('project', projectId).map((r) => line(r, ''))
    const chosen = this.on.get(projectId) ?? []
    const theirs = chosen.flatMap((n) => {
      const r = this.rows.find((x) => x.owner === 'worker' && x.s.name === n)
      return r ? [line(r, ' (from the worker)')] : []
    })
    return [...own, ...theirs]
  }
}

const kindOf = (k: string): string => (k === 'mysql' ? 'MySQL' : k === 'compose' ? 'Compose' : k.charAt(0).toUpperCase() + k.slice(1))
