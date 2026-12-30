import { farmEnvSnippet, readServices, setFarmEnv, yamlValue, writeFarmEnv } from './composeFarmEnv'
import { buildVars, prefill, typeOfImage, varPrefix } from './serviceConnect'

const ok = (r: ReturnType<typeof setFarmEnv>) => {
  if (!r.ok) throw new Error(r.reason)
  return r.text
}

describe('readServices', () => {
  it('lists services with image, environment and x-farm-env', () => {
    const t = 'services:\n  api:\n    image: x:1\n    environment:\n      PORT: "8080"\n    x-farm-env:\n      API_URL: http://api:8080\n  db:\n    image: postgres:17\n'
    const s = readServices(t)
    expect(s.map((x) => x.name)).toEqual(['api', 'db'])
    expect(s[0]).toMatchObject({ image: 'x:1', hasFarmEnv: true, environment: [{ name: 'PORT', value: '8080' }], farmEnv: [{ name: 'API_URL', value: 'http://api:8080' }] })
    expect(s[1]!.hasFarmEnv).toBe(false)
  })
  it('reads list form and flow form', () => {
    const s = readServices('services:\n  a:\n    image: x\n    environment:\n      - A=1\n    x-farm-env: {B: 2}\n')
    expect(s[0]!.environment).toEqual([{ name: 'A', value: '1' }])
    expect(s[0]!.hasFarmEnv).toBe(true)
    expect(readServices('services:\n  a:\n    image: x\n    x-farm-env: {}\n')[0]!.hasFarmEnv).toBe(false)
  })
  it('returns nothing for text without services', () => {
    expect(readServices('')).toEqual([])
    expect(readServices('hello')).toEqual([])
  })
})

describe('setFarmEnv', () => {
  const vars = [{ name: 'API_HOST', value: 'api' }, { name: 'API_URL', value: 'http://api:8080' }]
  it('adds x-farm-env after the last line of the service and keeps comments and the next service', () => {
    const t = 'services:\n  # the api\n  api:\n    image: x:1 # pinned\n    environment:\n      PORT: 1\n\n  # next\n  db:\n    image: y\n'
    const out = ok(setFarmEnv(t, 'api', vars))
    expect(out).toBe('services:\n  # the api\n  api:\n    image: x:1 # pinned\n    environment:\n      PORT: 1\n    x-farm-env:\n      API_HOST: api\n      API_URL: http://api:8080\n\n  # next\n  db:\n    image: y\n')
  })
  it('uses the indentation of the text (4 spaces)', () => {
    const out = ok(setFarmEnv('services:\n    api:\n        image: x\n', 'api', vars))
    expect(out).toBe('services:\n    api:\n        image: x\n        x-farm-env:\n            API_HOST: api\n            API_URL: http://api:8080\n')
  })
  it('merges into an existing block: updates the same name in place, appends the rest, keeps a comment', () => {
    const t = 'services:\n  api:\n    image: x\n    x-farm-env:\n      API_URL: old # keep\n      OTHER: "1"\n    mem_limit: 1g\n'
    const out = ok(setFarmEnv(t, 'api', vars))
    expect(out).toBe('services:\n  api:\n    image: x\n    x-farm-env:\n      API_URL: http://api:8080 # keep\n      OTHER: "1"\n      API_HOST: api\n    mem_limit: 1g\n')
  })
  it('merges into the list form and an empty flow map', () => {
    const t = 'services:\n  api:\n    image: x\n    x-farm-env:\n      - API_URL=old\n'
    expect(ok(setFarmEnv(t, 'api', vars))).toBe('services:\n  api:\n    image: x\n    x-farm-env:\n      - API_URL=http://api:8080\n      - API_HOST=api\n')
    expect(ok(setFarmEnv('services:\n  api:\n    image: x\n    x-farm-env: {}\n', 'api', [vars[0]!]))).toBe('services:\n  api:\n    image: x\n    x-farm-env:\n      API_HOST: api\n')
  })
  it('keeps CRLF', () => {
    expect(ok(setFarmEnv('services:\r\n  api:\r\n    image: x\r\n', 'api', [vars[0]!]))).toBe('services:\r\n  api:\r\n    image: x\r\n    x-farm-env:\r\n      API_HOST: api\r\n')
  })
  it('quotes a value that needs it and leaves references plain', () => {
    expect(yamlValue('http://api:8080')).toBe('http://api:8080')
    expect(yamlValue('${FARM_PASSWORD}')).toBe('${FARM_PASSWORD}')
    expect(yamlValue('postgres://u:${FARM_PASSWORD}@db:5432/app?sslmode=disable')).toBe('postgres://u:${FARM_PASSWORD}@db:5432/app?sslmode=disable')
    expect(yamlValue('a b')).toBe('"a b"')
    expect(yamlValue('x: y')).toBe('"x: y"')
    expect(yamlValue('#c')).toBe('"#c"')
    expect(yamlValue('say "hi"')).toBe('"say \\"hi\\""')
    expect(yamlValue('true')).toBe('"true"')
    expect(yamlValue('')).toBe('""')
  })
  it('refuses forms it cannot edit safely', () => {
    expect(setFarmEnv('services:\n  api: {image: x}\n', 'api', vars).ok).toBe(false)
    expect(setFarmEnv('services:\n  api:\n    image: x\n    x-farm-env: {A: 1}\n', 'api', vars).ok).toBe(false)
    expect(setFarmEnv('services:\n  api:\n    image: x\n', 'nope', vars).ok).toBe(false)
    expect(setFarmEnv('image: x\n', 'api', vars).ok).toBe(false)
    expect(setFarmEnv('services:\n\tapi:\n\t\timage: x\n', 'api', vars).ok).toBe(false)
    expect(setFarmEnv('services:\n  api:\n    image: x\n    x-farm-env:\n      A: |\n        text\n', 'api', vars).ok).toBe(false)
  })
  it('makes a snippet to paste', () => {
    expect(farmEnvSnippet(vars)).toBe('x-farm-env:\n  API_HOST: api\n  API_URL: http://api:8080')
  })
})

describe('writeFarmEnv', () => {
  const text = 'services:\n  api:\n    image: x\n    x-farm-env:\n      # the address\n      A: "1" # one\n      B: 2\n      C: 3\n    tmpfs: /tmp\n'
  const write = (vars: Parameters<typeof writeFarmEnv>[2], t = text) => {
    const r = writeFarmEnv(t, 'api', vars)
    return r.ok ? r.text : r.reason
  }
  it('renames in place, removes what is not named, and leaves an unchanged line as it is', () => {
    expect(write([{ name: 'A', value: '1', was: 'A' }, { name: 'D', value: '3', was: 'C' }, { name: 'E', value: '4' }])).toBe(text.replace('      B: 2\n', '').replace('C: 3\n', 'D: 3\n      E: 4\n'))
  })
  it('takes the key out with its last variable', () => {
    expect(readServices(write([]))[0]!.hasFarmEnv).toBe(false)
    expect(write([])).not.toContain('x-farm-env')
    expect(write([], 'services:\n  api:\n    image: x\n')).toBe('services:\n  api:\n    image: x\n')
  })
  it('works on a list too', () => {
    const list = 'services:\n  api:\n    x-farm-env:\n      - A=1\n      - B=2\n'
    expect(write([{ name: 'Z', value: '1', was: 'A' }], list)).toBe('services:\n  api:\n    x-farm-env:\n      - Z=1\n')
  })
})

describe('buildVars', () => {
  const info = (image: string, env: [string, string][] = []) => ({ name: 'api', image, environment: env.map(([name, value]) => ({ name, value })), farmEnv: [], hasFarmEnv: false })
  it('knows the usual images and their ports', () => {
    expect(typeOfImage('docker.io/library/redis:8')).toBe('redis')
    expect(typeOfImage('mariadb:11')).toBe('mysql')
    expect(typeOfImage('mongo:7')).toBe('mongodb')
    expect(typeOfImage('registry.example.com/team/app:1')).toBe('other')
    expect(prefill(info('redis:8')).port).toBe('6379')
    expect(prefill(info('nginx')).port).toBe('80')
    expect(prefill(info('my/app:1', [['PORT', '8080']])).port).toBe('8080')
    expect(prefill(info('my/app:1', [['HTTP_PORT', '3000']])).port).toBe('3000')
  })
  it('reads user, database and the password reference from the environment, never a literal password', () => {
    const f = prefill(info('postgres:17', [['POSTGRES_USER', 'me'], ['POSTGRES_DB', 'shop'], ['POSTGRES_PASSWORD', '${FARM_PASSWORD}']]))
    expect(f).toMatchObject({ type: 'postgres', user: 'me', database: 'shop', password: 'step', port: '5432' })
    expect(prefill(info('postgres:17', [['POSTGRES_PASSWORD', 'abc123plain']])).password).toBe('none')
    expect(prefill(info('mysql:8', [['MYSQL_ROOT_PASSWORD', '${DB_PW}']]))).toMatchObject({ user: 'root', password: 'secret', passwordSecret: 'DB_PW' })
  })
  it('builds the variables per type', () => {
    const base = { port: '', user: '', database: '', password: 'none' as const, passwordSecret: '' }
    const names = (type: Parameters<typeof buildVars>[1]['type'], more = {}) => buildVars('api', { ...base, type, ...more })
    expect(names('http', { port: '8080' })).toEqual([{ name: 'API_HOST', value: 'api' }, { name: 'API_PORT', value: '8080' }, { name: 'API_URL', value: 'http://api:8080' }])
    expect(names('redis', { port: '6379' }).find((v) => v.name === 'API_URL')!.value).toBe('redis://api:6379/0')
    expect(names('postgres', { port: '5432', user: 'postgres', database: 'app', password: 'step' }).map((v) => `${v.name}=${v.value}`)).toEqual([
      'API_HOST=api',
      'API_PORT=5432',
      'API_URL=postgres://postgres:${FARM_PASSWORD}@api:5432/app?sslmode=disable',
      'API_USER=postgres',
      'API_PASSWORD=${FARM_PASSWORD}',
      'API_DB=app',
    ])
    expect(names('mysql', { port: '3306', user: 'root', database: 'd', password: 'secret', passwordSecret: 'DB_PW' }).find((v) => v.name === 'API_URL')!.value).toBe('mysql://root:${DB_PW}@api:3306/d')
    expect(names('mongodb', { port: '27017', user: 'u', password: 'step' }).find((v) => v.name === 'API_URL')!.value).toBe('mongodb://u:${FARM_PASSWORD}@api:27017')
    expect(names('rabbitmq', { port: '5672', user: 'guest', password: 'step' }).find((v) => v.name === 'API_URL')!.value).toBe('amqp://guest:${FARM_PASSWORD}@api:5672/')
    expect(names('other', { port: '9000' }).map((v) => v.name)).toEqual(['API_HOST', 'API_PORT'])
  })
  it('prefixes names the farm keeps', () => {
    expect(varPrefix('my-api')).toBe('MY_API')
    expect(varPrefix('9db')).toBe('SVC_9DB')
    expect(varPrefix('docker')).toBe('SVC_DOCKER')
    expect(varPrefix('claude')).toBe('SVC_CLAUDE')
  })
})
