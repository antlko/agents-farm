// What the agent gets from a started service: the host (the name of the service) and the variables of x-farm-env.
// This file knows the usual kinds of service (type, port, user, database) so the person does not write YAML by hand.
// A password is never a value here: it is ${FARM_PASSWORD} or ${SECRET_NAME}.

import type { FarmVar, ServiceInfo } from './composeFarmEnv'
import { validSecretName } from './composeSecrets'

export type ConnType = 'http' | 'postgres' | 'mysql' | 'redis' | 'mongodb' | 'rabbitmq' | 'other'

export const CONN_TYPES: { id: ConnType; label: string; port: string }[] = [
  { id: 'http', label: 'HTTP', port: '' },
  { id: 'postgres', label: 'Postgres', port: '5432' },
  { id: 'mysql', label: 'MySQL', port: '3306' },
  { id: 'redis', label: 'Redis', port: '6379' },
  { id: 'mongodb', label: 'MongoDB', port: '27017' },
  { id: 'rabbitmq', label: 'RabbitMQ', port: '5672' },
  { id: 'other', label: 'Other', port: '' },
]

/** Where the password comes from: none, the password the farm makes for each step, or a secret of the project. */
export type PasswordMode = 'none' | 'step' | 'secret'

export interface ConnForm {
  type: ConnType
  port: string
  user: string
  database: string
  password: PasswordMode
  /** the name of the project secret for the password */
  passwordSecret: string
}

/** The image without registry and tag: ghcr.io/x/redis:8 gives redis. */
function imageName(image: string): string {
  const noTag = image.replace(/@.*$/, '').replace(/:[^/:]*$/, '')
  return noTag.slice(noTag.lastIndexOf('/') + 1).toLowerCase()
}

export function typeOfImage(image: string): ConnType {
  const n = imageName(image)
  if (n === 'postgres' || n === 'postgis' || n === 'pgvector' || n.startsWith('postgres')) return 'postgres'
  if (n === 'mysql' || n === 'mariadb') return 'mysql'
  if (n === 'redis' || n === 'valkey' || n === 'redis-stack') return 'redis'
  if (n === 'mongo' || n === 'mongodb') return 'mongodb'
  if (n.startsWith('rabbitmq')) return 'rabbitmq'
  if (n === 'nginx' || n === 'httpd' || n === 'caddy' || n === 'traefik') return 'http'
  return 'other'
}

/** The port a type has when the image is the usual one. */
export function typePort(type: ConnType, image: string): string {
  const n = imageName(image)
  if (type === 'http' && (n === 'nginx' || n === 'httpd' || n === 'caddy')) return '80'
  return CONN_TYPES.find((t) => t.id === type)?.port ?? ''
}

const PW_NAMES = ['POSTGRES_PASSWORD', 'MYSQL_PASSWORD', 'MYSQL_ROOT_PASSWORD', 'MARIADB_PASSWORD', 'MARIADB_ROOT_PASSWORD', 'MONGO_INITDB_ROOT_PASSWORD', 'RABBITMQ_DEFAULT_PASS', 'REDIS_PASSWORD']

/** The port of the environment of the service: PORT, or a name ending in _PORT with a number. */
function envPort(env: FarmVar[]): string {
  const hit = env.find((v) => v.name === 'PORT' && /^\d+$/.test(v.value)) ?? env.find((v) => /_PORT$/.test(v.name) && /^\d+$/.test(v.value))
  return hit?.value ?? ''
}

/** The values to start from, read from the image and the environment of the service. Nothing here is a password. */
export function prefill(s: ServiceInfo, tried?: ConnType): ConnForm {
  const env = (n: string) => s.environment.find((v) => v.name === n)?.value ?? ''
  const type = tried ?? typeOfImage(s.image)
  let user = ''
  let database = ''
  if (type === 'postgres') {
    user = env('POSTGRES_USER') || 'postgres'
    database = env('POSTGRES_DB') || user
  } else if (type === 'mysql') {
    const u = env('MYSQL_USER') || env('MARIADB_USER')
    user = u || (env('MYSQL_ROOT_PASSWORD') || env('MARIADB_ROOT_PASSWORD') ? 'root' : '')
    database = env('MYSQL_DATABASE') || env('MARIADB_DATABASE')
  } else if (type === 'mongodb') {
    user = env('MONGO_INITDB_ROOT_USERNAME')
    database = env('MONGO_INITDB_DATABASE')
  } else if (type === 'rabbitmq') {
    user = env('RABBITMQ_DEFAULT_USER') || 'guest'
  }
  let password: PasswordMode = 'none'
  let passwordSecret = ''
  for (const n of PW_NAMES) {
    const v = env(n)
    if (v.includes('${FARM_PASSWORD}')) password = 'step'
    else if (v !== '' && password === 'none') {
      const m = /^\$\{([A-Z][A-Z0-9_]*)\}$/.exec(v)
      if (m && validSecretName(m[1]!)) {
        password = 'secret'
        passwordSecret = m[1]!
      }
    }
  }
  return { type, port: envPort(s.environment) || typePort(type, s.image), user, database, password, passwordSecret }
}

/** The start of the variable names: API for the service api, SVC_9DB for 9db. A name the farm keeps is changed too. */
export function varPrefix(service: string): string {
  let p = service.toUpperCase().replace(/[^A-Z0-9]+/g, '_').replace(/^_+|_+$/g, '')
  if (!/^[A-Z]/.test(p)) p = `SVC_${p}`
  if (!validSecretName(`${p}_URL`) || /^(ANTHROPIC|CLAUDE|CODEX|OPENAI|OPENCODE)$/.test(p)) p = `SVC_${p}`
  return p
}

const enc = encodeURIComponent

/** The password as it is written in a URL: the reference itself, with the person's secret URL-safe left to them. */
function pwRef(f: ConnForm): string {
  if (f.password === 'step') return '${FARM_PASSWORD}'
  if (f.password === 'secret' && f.passwordSecret !== '') return '${' + f.passwordSecret + '}'
  return ''
}

/**
 * The variables for x-farm-env. Names: PREFIX_HOST, _PORT, _URL (not for Other), _USER, _PASSWORD and _DB.
 * Only what has a value is written.
 */
export function buildVars(service: string, f: ConnForm): FarmVar[] {
  const p = varPrefix(service)
  const out: FarmVar[] = [{ name: `${p}_HOST`, value: service }]
  const port = f.port.trim()
  if (port !== '') out.push({ name: `${p}_PORT`, value: port })
  const hp = port === '' ? service : `${service}:${port}`
  const pw = pwRef(f)
  const cred = f.user !== '' ? `${enc(f.user)}${pw !== '' ? ':' + pw : ''}@` : ''
  const db = f.database.trim()
  let url = ''
  switch (f.type) {
    case 'http':
      url = `http://${hp}`
      break
    case 'postgres':
      url = `postgres://${cred}${hp}/${enc(db)}?sslmode=disable`
      break
    case 'mysql':
      url = `mysql://${cred}${hp}/${enc(db)}`
      break
    case 'redis':
      url = `redis://${pw !== '' ? ':' + pw + '@' : ''}${hp}/${db !== '' ? enc(db) : '0'}`
      break
    case 'mongodb':
      url = `mongodb://${cred}${hp}${db !== '' ? '/' + enc(db) : ''}`
      break
    case 'rabbitmq':
      url = `amqp://${cred}${hp}/`
      break
  }
  if (url !== '') out.push({ name: `${p}_URL`, value: url })
  if (f.user !== '') out.push({ name: `${p}_USER`, value: f.user })
  if (pw !== '') out.push({ name: `${p}_PASSWORD`, value: pw })
  if (db !== '') out.push({ name: `${p}_DB`, value: db })
  return out
}

/** A variable of the agent as a row of the form. */
export interface VarRow {
  name: string
  /** the text of a plain value; of a secret it is only what was typed before Secret was ticked, and never written */
  value: string
  secret: boolean
  /** the project secret that holds the value */
  secretName: string
  /** the row was read from the text, not made in the form */
  loaded?: boolean
  /** its name in the text now; none for a row that is not in the text yet */
  was?: string
}

/** NAME when the whole value is ${NAME} of a project secret, else ''. */
export function exactRef(value: string): string {
  const m = /^\$\{([A-Z][A-Z0-9_]*)\}$/.exec(value)
  return m && validSecretName(m[1]!) ? m[1]! : ''
}

export function rowsFrom(vars: FarmVar[]): VarRow[] {
  return vars.map((v) => {
    const ref = exactRef(v.value)
    return { name: v.name, value: ref ? '' : v.value, secret: ref !== '', secretName: ref, was: v.name, loaded: true }
  })
}

/** The value as it stands in the text. */
export const rowValue = (r: VarRow): string => (r.secret ? '${' + r.secretName + '}' : r.value)

/** What is wrong with a row, or ''. A name that is in the text already is left to the server. */
export function rowProblem(r: VarRow): string {
  if (r.name === '') return 'Type a key.'
  if (r.name !== r.was) {
    if (!/^[A-Z][A-Z0-9_]{0,63}$/.test(r.name)) return 'A key has capital letters, digits and _, and starts with a letter.'
    if (/^(ANTHROPIC_|CLAUDE_|CODEX_|OPENAI_|OPENCODE_)/.test(r.name) || !validSecretName(r.name)) return `The farm uses the name ${r.name} itself. Choose another key.`
  }
  if (r.secret && !validSecretName(r.secretName)) return `A secret cannot be called ${r.secretName}. Choose another key.`
  if (!r.secret && r.value === '' && r.was === undefined) return 'Type a value.'
  return ''
}
