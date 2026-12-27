// The mock API of round 3 must answer the way the real server does, because the pages are
// built and tested against it. The Go tests are the truth for rules and words; these tests hold the mock to its data.
import type { Agent, AgentConverted, AgentInput, EditResponse, FarmFilesPlan, Overview, Pipeline, PreviewResponse, PromptPreview, SharedText, Spec, TaskDetail, ValidateResponse } from '../api/types'
import { agentInput } from '../test-utils'
import { parseAgent, renderAgent } from './agentFile'
import { BUILTIN_AGENTS, DEFAULT_YAML, PLAN_YAML, QUICK_YAML, RESEARCH_YAML, TEXTS } from './builtin'
import { zip } from './farmFiles'
import { MockServer, SEED_DEFAULT_SPEC, type MockOptions } from './server'
import { parseYaml, YamlError, writeScalar } from './yaml'

const demo = (over: MockOptions = {}) => new MockServer({ seed: 'demo', ...over })
const call = <T>(s: MockServer, method: string, path: string, body?: unknown) => {
  const r = s.handle(method, path, body)
  return { status: r.status, body: r.body as T }
}
const refused = (s: MockServer, method: string, path: string, body?: unknown) => call<{ error: string; message: string; fields?: Record<string, string> }>(s, method, path, body)
const validate = (s: MockServer, yaml: string) => call<ValidateResponse>(s, 'POST', '/api/pipelines/validate', { yaml }).body
const plain = (yaml: string) => JSON.parse(JSON.stringify(parseYaml(yaml), (k, v: unknown) => (['line', 'end', 'starts', 'flow', 'alias', 'quoted'].includes(k) ? undefined : v))) as unknown

describe('the YAML reader', () => {
  const s = (text: string) => ({ kind: 'scalar', text })
  it('reads maps, lists, flow style, quotes, comments and blocks', () => {
    expect(plain('a: 1 # one\n"b c": \'it\'\'s\'\nd:\n- x\n- y: "\\u0041\\n"\n  z: {k: [1, "2,3"], e: }\n')).toEqual({
      kind: 'map',
      entries: [
        { key: 'a', value: s('1') },
        { key: 'b c', value: s("it's") },
        { key: 'd', value: { kind: 'seq', items: [s('x'), { kind: 'map', entries: [{ key: 'y', value: s('A\n') }, { key: 'z', value: { kind: 'map', entries: [{ key: 'k', value: { kind: 'seq', items: [s('1'), s('2,3')] } }, { key: 'e', value: s('') }] } }] }] } },
      ],
    })
    expect(plain('run: |\n  a\n\n    b # not a comment\nfold: >-\n  one\n  two\n\n  three\nlast: a\n  b\n')).toEqual({
      kind: 'map',
      entries: [{ key: 'run', value: s('a\n\n  b # not a comment\n') }, { key: 'fold', value: s('one two\nthree') }, { key: 'last', value: s('a b') }],
    })
  })
  it('names the line of a mistake', () => {
    const line = (y: string) => {
      try {
        parseYaml(y)
      } catch (e) {
        return (e as YamlError).line
      }
      return 0
    }
    expect(line('a: 1\n\tb: 2')).toBe(2)
    expect(line('a: 1\nb: c: d')).toBe(2)
    expect(line('a: 1\nb: [1, 2\n')).toBe(3)
    expect(line('a: 1\n  b: 2')).toBe(2)
    expect(line('a: 1\n\nword\n')).toBe(3)
    expect(line('a: 1\n# b\n')).toBe(0)
  })
  it('a written scalar reads back as the same text', () => {
    for (const t of ['Coder 2.0', 'a, b', 'x: y', 'x #y', '', 'true', '12', '- a', ' a', 'it\'s "so"', 'Héllö', 'a\nb', '[x]', 'a:'])
      for (const flow of [false, true]) expect(plain(flow ? `{k: ${writeScalar(t, true)}}` : `k: ${writeScalar(t)}`)).toEqual({ kind: 'map', entries: [{ key: 'k', value: s(t) }] })
  })
})

describe('pipelines', () => {
  it('the seeds and every demo pipeline are valid; there are ones of 1, 4, 10 and 40 steps', () => {
    const s = demo()
    for (const y of [DEFAULT_YAML, QUICK_YAML, PLAN_YAML, RESEARCH_YAML]) expect(validate(s, y)).toMatchObject({ ok: true, errors: [], warnings: [] })
    const list = call<Pipeline[]>(s, 'GET', '/api/pipelines').body
    for (const p of list) expect(validate(s, p.yaml).errors, p.name).toEqual([])
    expect(new Set(list.map((p) => p.spec.steps.length))).toEqual(new Set([1, 2, 3, 4, 5, 10, 40]))
    expect(list.find((p) => p.name === 'Default')!.description).toBe('Code, an independent review, your approval, then a pull request.')
    expect(list.find((p) => p.name === 'Default 2')!.spec.steps[0]!.component).toBe('coder-2')
    expect(Object.fromEntries(list.filter((p) => p.warnings.length).map((p) => [p.name, p.warnings.map((w) => w.code)]))).toEqual({ 'Ten steps': ['push_after_approval'], 'Straight to a branch': ['push_without_approval'] })
  })

  it('a rule that is broken: ok false, the spec all the same, and the error with its line, step and field', () => {
    const v = validate(demo(), DEFAULT_YAML.replace('goto: code', 'goto: nobody').replace('type: approval', 'type: approval\n    slots: 2').replace('subagents: [researcher, adviser]', 'component: ghost\n    secrets: [a1]'))
    expect(v.ok).toBe(false)
    expect(v.spec!.steps).toHaveLength(4)
    expect(v.errors.map((e) => [e.line, e.step, e.field])).toEqual([[8, 'code', 'component'], [9, 'code', 'secrets'], [13, 'review', 'on_reject'], [16, 'approve', 'slots']])
    expect(v.errors[0]!.message).toBe('The component ghost does not exist. Add it on the Agents page or choose another one for the step Code.')
  })

  it('a text that cannot be read has no spec', () => {
    for (const y of ['', 'name: X\nsteps:\n  - {id: a, type: agent, profile: claude, modle: x}\n', 'name: X\nsteps:\n  - {id: a, type: plan, profile: claude}\n  - {id: a, type: plan, profile: claude}\n', 'steps: 3\n']) {
      const v = validate(demo(), y)
      expect(v).toMatchObject({ ok: false, spec: null })
      expect(v.errors.length).toBeGreaterThan(0)
    }
  })

  const edit = (s: MockServer, yaml: string, spec: Spec) => call<EditResponse>(s, 'POST', '/api/pipelines/edit', { yaml, spec })
  it('the form can write what breaks a rule; the text then says the same', () => {
    const s = demo()
    const want = structuredClone(SEED_DEFAULT_SPEC)
    want.steps = want.steps.filter((x) => x.id !== 'code')
    want.description = ''
    const r = edit(s, DEFAULT_YAML, want).body
    expect(r.ok).toBe(false)
    expect(r.errors.map((e) => `${e.step}.${e.field}`)).toEqual(['review.on_reject', 'pr.type'])
    expect(r.yaml).not.toContain('description')
    expect(r.spec).toEqual(want)
    expect(validate(s, r.yaml).errors).toEqual(r.errors)
  })

  it('writes components, names, scripts and new steps, and keeps comments and untouched lines', () => {
    const s = demo()
    const ten = s.pipelines.find((p) => p.name === 'Ten steps')!
    const want = structuredClone(ten.spec)
    want.description = 'New: a line'
    want.steps[2]!.component = ''
    want.steps[3]!.run = 'make lint\n\nmake vet'
    want.steps.push({ ...want.steps[3]!, id: 'after', name: 'After', on_fail: null })
    const r = edit(s, ten.yaml, want).body
    expect(r.ok).toBe(true)
    expect(r.spec!.steps.map((x) => x.id)).toEqual(want.steps.map((x) => x.id))
    expect(r.spec!.description).toBe('New: a line')
    expect(r.yaml).toContain('# the whole suite needs a database')
    expect(r.yaml).toContain("run: |-\n      make lint\n\n      make vet\n")
    expect(edit(s, 'name: X\nsteps: [{id: a, type: plan, profile: claude}]\n', want).status).toBe(422)
    expect(edit(s, 'name: [', want).body).toMatchObject({ ok: false, spec: null, yaml: 'name: [' })
  })

  it('a key without a value and a number below 1 do not lock the form', () => {
    const s = demo()
    const v = validate(s, 'name:\nsteps:\n  - {id: a, type: agent, profile: claude, slots: 0}\n  - {id: b, type: }\n')
    expect(v.errors.map((e) => [e.line, e.step, e.field])).toEqual([[1, '', 'name'], [3, 'a', 'slots'], [4, 'b', 'type']])
    expect(v.spec!.steps[0]!.slots).toBe(0)
    v.spec!.steps[1]!.type = 'plan'
    v.spec!.steps[0]!.prompt = 'x'
    expect(edit(s, 'name: A\nsteps:\n  - {id: a, type: agent, profile: claude, slots: 0}\n', { ...v.spec!, name: 'A', steps: v.spec!.steps.slice(0, 1) }).body.yaml).toContain('slots: 0')
    // no steps yet, and the first ones
    const empty = validate(s, 'name: X\nsteps: # none\n').spec!
    expect(empty.steps).toEqual([])
    expect(edit(s, 'name: X\nsteps: # none\n', { ...empty, name: 'Y', steps: SEED_DEFAULT_SPEC.steps }).body).toMatchObject({ ok: true, yaml: expect.stringMatching(/^name: Y\nsteps: # none\n {2}- id: code\n/) as string })
  })

  it('writes every text, also with blank lines at its end', () => {
    const s = demo()
    for (const prompt of ['a\n\n', '\n', '\ta\nb', 'a\nb']) {
      const want = structuredClone(SEED_DEFAULT_SPEC)
      want.steps[0]!.prompt = prompt
      expect(edit(s, DEFAULT_YAML, want), JSON.stringify(prompt)).toMatchObject({ status: 200, body: { ok: true } })
    }
  })

  it('saving needs a valid text, a free name and the newest version', () => {
    const s = demo()
    expect(refused(s, 'POST', '/api/pipelines', { yaml: DEFAULT_YAML }).body.message).toContain('already exists')
    expect(refused(s, 'POST', '/api/pipelines', { yaml: 'name: X\nsteps: []\n' })).toMatchObject({ status: 400 })
    expect(refused(s, 'PUT', '/api/pipelines/1', { yaml: DEFAULT_YAML, version: 9 }).body.error).toBe('version_conflict')
    expect(refused(s, 'DELETE', '/api/pipelines/3').body.error).toBe('default_pipeline')
  })
})

describe('agents', () => {
  it('the user has a component, a helper and a changed Reviewer; payments changed some and switched two off', () => {
    const s = demo()
    const farm = call<Agent[]>(s, 'GET', '/api/agents').body
    const by = (l: Agent[], n: string) => l.find((a) => a.name === n)!
    expect(by(farm, 'coder-2')).toMatchObject({ kind: 'component', step_type: 'agent', source: 'farm', replaces: '', files: 'keep', asks: 'never', used_by: ['Default 2', 'Ten steps'], changed_in: ['payments'] })
    expect(by(farm, 'reviewer')).toMatchObject({ source: 'farm', replaces: 'builtin', changed: ['model'], model: 'claude-opus-5-6', effort: 'high' })
    const mine = call<Agent[]>(s, 'GET', '/api/projects/1/agents').body
    expect(mine.filter((a) => !a.enabled).map((a) => a.name)).toEqual(['tester', 'adviser'])
    expect(by(mine, 'coder')).toMatchObject({ source: 'project', replaces: 'builtin', changed: ['model', 'instructions'] })
    expect(by(mine, 'ledger-expert')).toMatchObject({ source: 'project', replaces: '', kind: 'helper' })
    expect(by(mine, 'reviewer')).toMatchObject({ source: 'farm', model: 'claude-opus-5-6' })
  })

  it('a field that equals the level below keeps following it; null and [] differ for receives', () => {
    const s = demo()
    const { md: _m, ...have } = s.agents.resolve(1).find((a) => a.name === 'reviewer')!
    const put = (over: Partial<AgentInput>) => call<Agent>(s, 'PUT', '/api/projects/1/agents/reviewer', agentInput({ ...(have as unknown as AgentInput), ...over })).body
    expect(put({ instructions: 'Only mine.' })).toMatchObject({ source: 'project', changed: ['instructions'] })
    s.agents.set(null, 'reviewer', { model: 'claude-haiku-5-5' })
    expect(s.agents.resolve(1).find((a) => a.name === 'reviewer')!.model).toBe('claude-haiku-5-5')
    expect(call<Agent>(s, 'PUT', '/api/projects/1/agents/reviewer', agentInput({ receives: [] })).body).toMatchObject({ receives: [], changed: ['receives'] })
    expect(call<Agent>(s, 'PUT', '/api/projects/1/agents/reviewer', agentInput()).body).toMatchObject({ source: 'farm', receives: ['rules', 'reports', 'diff', 'checks'] })
  })

  it('refuses what the server refuses', () => {
    const s = demo()
    const component = agentInput({ kind: 'component', step_type: 'reviewer', description: 'x', instructions: 'x' })
    expect(refused(s, 'PUT', '/api/projects/1/agents/rev-2', component).body.fields).toEqual({ name: 'Add components on the Agents page. A project can change them or switch them off.' })
    expect(refused(s, 'PUT', '/api/agents/coder-2', component).body.fields).toEqual({ step_type: 'Use Copy to make a component that works differently.' })
    expect(refused(s, 'PUT', '/api/agents/rev-2', { ...component, files: 'keep', asks: 'once' }).body.fields).toEqual({ files: "'keep' is only for a component that works as an agent.", asks: 'Only a component that works as a plan or an agent can ask. Use never.' })
    expect(refused(s, 'DELETE', '/api/agents/coder-2').body).toMatchObject({ error: 'in_use', message: 'The component coder-2 is used by the pipelines Default 2, Ten steps. Remove it from the steps first.' })
    expect(refused(s, 'DELETE', '/api/agents/tester').status).toBe(404)
  })

  it('deleting an agent the farm added takes the versions and switches of the projects with it', () => {
    const s = demo()
    s.agents.off.get(2)!.add('coder-2')
    for (const p of [...s.pipelines]) if (p.spec.steps.some((x) => x.component === 'coder-2')) s.pipelines.splice(s.pipelines.indexOf(p), 1)
    expect(call(s, 'DELETE', '/api/agents/coder-2').status).toBe(204)
    for (const id of [null, 1, 2]) expect(s.agents.resolve(id).some((a) => a.name === 'coder-2')).toBe(false)
    expect(s.agents.off.get(2)!.has('coder-2')).toBe(false)
  })

  it('switches an agent off and on in a project', () => {
    const s = demo()
    expect(call<Agent>(s, 'PUT', '/api/projects/2/agents/reviewer/enabled', { enabled: false }).body.enabled).toBe(false)
    expect(call<Agent>(s, 'PUT', '/api/projects/2/agents/reviewer/enabled', { enabled: true }).body.enabled).toBe(true)
    expect(call(s, 'PUT', '/api/projects/2/agents/nobody/enabled', { enabled: true }).status).toBe(404)
  })

  it('the file of every agent reads back as the agent', () => {
    const s = demo()
    for (const a of [...s.agents.resolve(null), ...s.agents.resolve(1)]) {
      const p = parseAgent(a.md, a)
      expect(p.errors, a.name).toEqual([])
      expect(renderAgent({ ...p.values, receives: p.values.receives ?? [] })).toBe(a.md)
    }
    expect(BUILTIN_AGENTS).toHaveLength(7)
  })

  const convert = (s: MockServer, body: unknown) => call<AgentConverted>(s, 'POST', '/api/agents/convert', body).body
  it('converts the form to the file and back; a helper also has what the programs receive', () => {
    const s = demo()
    const a = s.agents.resolve(null).find((x) => x.name === 'db-expert')!
    const fromFile = convert(s, { name: 'db-expert', project_id: 0, md: a.md })
    expect(fromFile).toMatchObject({ ok: true, errors: [], md: a.md, notes: [] })
    expect(JSON.parse(fromFile.claude!.body)).toMatchObject({ 'db-expert': { tools: ['Read', 'Grep', 'Glob'], model: 'claude-sonnet-5-6' } })
    expect(fromFile.codex!.path).toBe('/farm/home/.codex/agents/db-expert.toml')
    expect(fromFile.codex!.notes).toHaveLength(2)
    const fromForm = convert(s, { name: 'db-expert', project_id: 0, input: { ...fromFile.input!, title: 'DB: expert' } })
    expect(fromForm.md).toContain('title: "DB: expert"')
    expect(convert(s, { name: 'coder', project_id: 1, input: agentInput() }).input).toMatchObject({ model: 'claude-sonnet-5-6', receives: ['rules', 'memory', 'plan', 'reports'] })
  })

  it('a file with mistakes: every error with its line and field; color and inherit are notes', () => {
    const s = demo()
    const md = '---\nname: coder-3\ndescription: Codes.\nmodel: inherit\ncolor: blue\neffort: hi # soon\nhooks: {}\ntools: Read, Look\nfarm:\n  component: reviewer\n  files: keep\n  receives: [rules, all]\n---\n\nText with \u202e in it.\n'
    const r = convert(s, { name: 'coder-2', project_id: 0, md })
    expect(r).toMatchObject({ ok: false, input: null, md })
    expect(r.errors.map((e) => [e.line, e.field])).toEqual([[2, 'name'], [6, ''], [6, 'effort'], [7, 'hooks'], [8, 'tools'], [10, 'step_type'], [11, 'files'], [12, 'receives'], [15, '']])
    expect(r.notes).toEqual(["Line 4: The farm always names the model, so claude-sonnet-5-6 is used instead of 'inherit'.", "Line 5: 'color' is ignored. The farm does not keep it."])
    expect(convert(s, { name: '', project_id: 0, md: 'no header' }).errors[0]).toMatchObject({ line: 1 })
    // a new file may not take the name of an agent that exists
    expect(convert(s, { name: '', project_id: 0, md: '---\nname: coder\ndescription: d\n---\n\nDo it.\n' })).toMatchObject({ ok: false, input: null, errors: [{ line: 2, field: 'name', message: 'There is already an agent named coder. Choose another name.' }] })
    expect(convert(s, { name: '', project_id: 0, md: '---\nname: x\ndescription: "b\\u202Ec"\n---\n\nDo it.\n' }).errors).toMatchObject([{ line: 3, field: 'description', message: 'There is a hidden character (U+202E) in the description. Remove it.' }])
  })
})

describe('shared texts', () => {
  const texts = (s: MockServer) => call<SharedText[]>(s, 'GET', '/api/texts').body
  it('26 texts in groups; one changed, one outdated with an alert', () => {
    const s = demo()
    expect(TEXTS).toHaveLength(26)
    expect(texts(s).filter((t) => t.changed).map((t) => [t.key, t.missing.length])).toEqual([['finish', 0], ['facts-format', 1]])
    const alert = call<Overview>(s, 'GET', '/api/overview').body.alerts.find((a) => a.code === 'text_outdated')!
    expect(alert).toMatchObject({ severity: 'warning', worker_id: null, fix: 'Open Agents, Shared texts' })
    expect(s.texts.get('facts-format')).toBe(TEXTS.find((t) => t.key === 'facts-format')!.default) // the farm does not use it
  })
  it('each built-in text has what it needs; a missing word is refused; reset', () => {
    const s = demo()
    for (const t of TEXTS) expect(s.texts.problem(t.key, t.default), t.key).toBe('')
    const no = refused(s, 'PUT', '/api/texts/finish', { body: 'Write a report.' })
    expect(no.status).toBe(400)
    expect(no.body.fields!.body).toMatch(/^The farm needs these words in the text: `\/farm\/out\/report\.md` \(the farm reads the report from this file\), .*\. Put them back or reset the text\.$/)
    expect(refused(s, 'PUT', '/api/texts/start', { body: '' }).status).toBe(200)
    expect(refused(s, 'PUT', '/api/texts/memory', { body: ' ' }).status).toBe(400)
    expect(call(s, 'DELETE', '/api/texts/finish').status).toBe(204)
    expect(texts(s).find((t) => t.key === 'finish')).toMatchObject({ changed: false })
    expect(refused(s, 'PUT', '/api/texts/nope', { body: 'x' }).status).toBe(404)
  })
})

describe('farm files', () => {
  const check = (s: MockServer, name: string) => call<FarmFilesPlan>(s, 'POST', '/api/farm-files/check', { name, size: 900, type: 'application/zip' }).body
  it('the download is a ZIP with every pipeline, agent and text', async () => {
    const s = demo()
    const r = s.handle('GET', '/api/farm-files', undefined)
    expect(r.headers!['Content-Disposition']).toMatch(/farm-files-\d{4}-\d\d-\d\d\.zip/)
    expect([...r.bytes!.slice(0, 4)]).toEqual([0x50, 0x4b, 3, 4])
    const paths = s.farmFiles.write().map((f) => f.path)
    expect(paths).toEqual(expect.arrayContaining(['README.md', 'pipelines/README.md', 'pipelines/default-2.yaml', 'agents/coder-2.md', 'texts/finish.md']))
    expect(paths).toHaveLength(2 + s.pipelines.length + s.agents.resolve(null).length + 26)
    // the check sum of a ZIP entry, as every program computes it ("123456789" is the usual example)
    expect(new DataView(zip([{ path: 'a', body: '123456789' }]).buffer).getUint32(14, true)).toBe(0xcbf43926)
  })

  it('a comparison has every action, warnings and something that is blocked; applying does what was chosen', () => {
    const s = demo()
    const plan = check(s, 'farm.zip')
    expect(plan.errors).toEqual([])
    expect(new Set(plan.items.map((i) => i.action))).toEqual(new Set(['add', 'change', 'remove', 'same']))
    expect(new Set(plan.items.map((i) => i.kind))).toEqual(new Set(['pipeline', 'agent', 'text']))
    const of = (id: string) => plan.items.find((i) => i.id === id)!
    expect(of('pipeline:Default')).toMatchObject({ action: 'change', warnings: [{ code: 'push_without_approval' }] })
    expect(of('pipeline:Deploy').warnings.map((w) => w.code)).toEqual(['runs_script', 'uses_secrets'])
    expect(of('agent:reviewer').warnings[0]!.message).toContain('Can now change files.')
    expect(of('agent:db-reviewer')).toMatchObject({ action: 'add', warnings: [{ message: 'Now receives: project memory.' }] })
    expect(of('pipeline:Plan first')).toMatchObject({ action: 'remove', blocked: 'The project game uses it as its default.' })
    expect(of('pipeline:Quick fix')).toMatchObject({ action: 'remove', blocked: '' })

    const apply = (select: string[]) => refused(s, 'POST', '/api/farm-files/apply', { files: plan.files, state: plan.state, select })
    expect(apply(['pipeline:Plan first', 'pipeline:Deploy']).body.fields).toEqual({ 'pipeline:Plan first': 'The project game uses it as its default.' })
    expect(s.pipelines.some((p) => p.name === 'Deploy')).toBe(false) // nothing was written
    expect(apply(['pipeline:Deploy', 'agent:db-reviewer', 'agent:reviewer', 'text:finish', 'pipeline:Quick fix'])).toMatchObject({ status: 200, body: { applied: 5 } })
    expect(s.pipelines.some((p) => p.name === 'Deploy')).toBe(true)
    expect(s.pipelines.some((p) => p.name === 'Quick fix')).toBe(false)
    expect(s.agents.resolve(null).find((a) => a.name === 'reviewer')!.files).toBe('scratch')
    expect(s.texts.get('finish')).toBe(plan.files.find((f) => f.path === 'texts/finish.md')!.body.trimEnd())
    expect(apply(['pipeline:Default'])).toMatchObject({ status: 409, body: { error: 'farm_changed' } })
    expect(check(s, 'farm-same.zip').items.every((i) => i.action === 'same')).toBe(true)
  })

  it('files with errors: all of them with file and line, and nothing to apply', () => {
    const plan = check(demo(), 'farm-errors.zip')
    expect(plan.items).toEqual([])
    expect(plan.errors.map((e) => [e.file, e.line])).toEqual(expect.arrayContaining([['agents/coder.md', 5], ['pipelines/default.yaml', 7], ['texts/finsh.md', 0], ['texts/finish.md', 0]]))
  })

  it('compares with a repository of a connected account', () => {
    const s = demo()
    const from = (over: object) => refused(s, 'POST', '/api/farm-files/check-repository', { git_account_id: 501, url: 'https://github.com/acme/farm', branch: 'main', folder: '', ...over })
    expect(from({}).body).toMatchObject({ source: { kind: 'repository', name: 'acme/farm', branch: 'main', commit: '1a2b3c4' } })
    expect(from({ url: 'https://evil.example/x' }).status).toBe(400)
    expect(from({ branch: 'missing' }).body.fields).toHaveProperty('branch')
    expect(refused(s, 'POST', '/api/farm-files/check', { name: 'notes.txt', size: 10 }).status).toBe(400)
    expect(refused(s, 'POST', '/api/farm-files/check', { name: 'a.zip', size: 3 << 20 }).status).toBe(413)
    s.farmFiles.plan = { source: { kind: 'zip', name: '', branch: '', commit: '', folder: '' }, errors: [], notes: [], items: [], files: [], state: 'x' }
    expect(check(s, 'farm.zip').state).toBe('x')
  })
})

describe('prompt preview', () => {
  it('shared texts are parts of their own with a link; the draft of an open editor is used; a step without an agent is refused', () => {
    const s = demo()
    const ask = (over: object) => call<PromptPreview>(s, 'POST', '/api/prompts/preview', { project_id: 1, pipeline: SEED_DEFAULT_SPEC, step_id: 'code', draft: null, ...over })
    const p = ask({}).body
    expect(p).toMatchObject({ model: 'claude-opus-5-6', effort: 'medium' }) // the Coder of payments
    const text = p.parts.map((x) => x.text).join('')
    expect(new TextEncoder().encode(text)).toHaveLength(p.bytes)
    expect(text).toMatch(/^# Project instructions\n\nUse tabs/)
    expect(text).toContain('at most 40 words, plain English') // the changed text
    expect(p.parts.filter((x) => x.link.startsWith('/agents/texts#')).length).toBeGreaterThan(5)
    const mine = ask({ project_id: 0, draft: agentInput({ instructions: 'Not saved yet.', files: 'read', receives: ['rules'], model: 'claude-haiku-5-5' }) }).body
    const draft = mine.parts.map((x) => x.text).join('')
    expect(draft).toContain('Not saved yet.')
    expect(draft).toContain('The workspace is read-only')
    expect(draft).not.toContain('What the farm remembers')
    expect(mine.model).toBe('claude-haiku-5-5')
    expect(ask({ step_id: 'approve' }).status).toBe(400)
  })

  it('shows what earlier steps can leave; for the draft of a component everything it receives', () => {
    const s = demo()
    const skills = [{ ...s.projects[0]!.skills[0]!, name: 'go-style', description: 'How Go is written', offer: true }]
    s.projects[0]!.skills = skills
    const titles = (over: object) => call<PromptPreview>(s, 'POST', '/api/prompts/preview', { project_id: 1, pipeline: SEED_DEFAULT_SPEC, step_id: 'code', draft: null, ...over }).body.parts
    // Code is the first step: no plan, no reports, no remarks
    const first = titles({})
    expect(first.map((p) => p.title)).not.toEqual(expect.arrayContaining(['The plan']))
    expect(first.some((p) => /Reports of earlier steps|Feedback/.test(p.title))).toBe(false)
    expect(first.find((p) => p.link === '/agents/texts#skills-offered')).toMatchObject({ source: 'skills', fixed: false })
    // the reviewer reads the report of Code and its changes; no check ran
    const review = titles({ step_id: 'review' })
    expect(review.map((p) => p.title)).toEqual(expect.arrayContaining(["The author's report", 'The changes']))
    expect(review.some((p) => p.title === 'Check results')).toBe(false)
    // on the page of a component there is no pipeline around it
    const draft = titles({ project_id: 0, draft: agentInput({ receives: ['plan', 'reports', 'diff', 'checks'] }) })
    expect(draft.map((p) => p.title)).toEqual(expect.arrayContaining(['The plan', 'Reports of earlier steps', 'Check results', 'The changes']))
  })
})

describe('tasks', () => {
  it('the preview names the field of a problem and carries the warnings', () => {
    const s = demo()
    const preview = (over: object, project = 1) => call<PreviewResponse>(s, 'POST', '/api/tasks/preview', { project_id: project, repository_id: 1, worker_id: null, pipeline: SEED_DEFAULT_SPEC, ...over })
    expect(preview({}).body).toMatchObject({ blocked_steps: [], warnings: [] })
    const spec = structuredClone(SEED_DEFAULT_SPEC)
    spec.steps[0]!.secrets = ['NOT_THERE']
    spec.steps[1]!.slots = 9
    spec.steps = spec.steps.filter((x) => x.type !== 'approval')
    const r = preview({ pipeline: spec }).body
    expect(r.state).toBe('blocked')
    expect(r.blocked_steps.map((b) => [b.step_id, b.field])).toEqual([['code', 'secrets'], ['review', 'slots']])
    expect(r.warnings.map((w) => w.code)).toEqual(['push_without_approval'])
    // the Tester is switched off in payments
    const test = structuredClone(SEED_DEFAULT_SPEC)
    test.steps.splice(1, 0, { ...test.steps[0]!, id: 'look', type: 'check', name: 'Look', prompt: 'Look', subagents: [] })
    expect(preview({ pipeline: test }).body.blocked_steps[0]).toMatchObject({ step_id: 'look', field: 'component', text: expect.stringContaining('Tester is switched off in this project.') })
    // a rule that is broken is a 400 with every field
    const bad = structuredClone(SEED_DEFAULT_SPEC)
    bad.steps[0]!.secrets = ['a']
    bad.steps[1]!.on_fail = { goto: 'x', max: 2 }
    const no = refused(s, 'POST', '/api/tasks/preview', { project_id: 1, repository_id: 1, worker_id: null, pipeline: bad })
    expect(no.status).toBe(400)
    expect(Object.keys(no.body.fields!)).toEqual(['pipeline', 'steps.code.secrets', 'steps.review.on_reject'])
  })

  it('tasks that end without a pull request, and the patch', () => {
    const s = demo()
    const get = (id: number) => call<TaskDetail>(s, 'GET', `/api/tasks/${id}`).body
    expect(get(160)).toMatchObject({ status: 'completed', stage_label: 'Report ready', subtitle: 'Report ready, no code changes', additions: 0, actions: ['send_back'] })
    expect(get(160).steps[0]).toMatchObject({ component: 'Analyst', files: 'read' })
    expect(get(161)).toMatchObject({ subtitle: 'Changes ready, not pushed', branch: null, pr_url: null, actions: ['send_back'] })
    expect(get(163).earlier_reports).toHaveLength(2)
    expect(call(s, 'GET', '/api/tasks/160/patch').status).toBe(404)
    const patch = s.handle('GET', '/api/tasks/161/patch', undefined)
    expect(patch.text).toMatch(/^diff --git a\/internal\/refunds\/handler\.go/)
    expect(patch.headers!['Content-Disposition']).toContain('task-161.patch')
  })

  it('approving a plan without changes starts the next step; undo goes back', () => {
    let now = new Date('2026-12-24T10:00:00Z')
    const s = demo({ now: () => now })
    const post = (path: string, body: object = {}) => call<TaskDetail>(s, 'POST', `/api/tasks/162/${path}`, body)
    expect(post('approve', { patch_sha256: 'x' }).status).toBe(409)
    expect(post('approve', { patch_sha256: '' }).body).toMatchObject({ stage_label: 'Starting Code', actions: ['undo_approve'] })
    expect(post('undo-approve').body).toMatchObject({ stage_label: 'Waiting for approval', approve_at: null })
    post('approve', { patch_sha256: '' })
    now = new Date(now.getTime() + 11_000)
    expect(call<TaskDetail>(s, 'GET', '/api/tasks/162').body).toMatchObject({ status: 'running', stage_label: 'Code, running', subtitle: 'Coder is working', segments: ['passed', 'passed', 'running', 'pending', 'pending'] })
  })

  it('a project function runs on the chosen worker, which the project must use', () => {
    const s = demo()
    const start = (project: number, worker_id: number | null) => refused(s, 'POST', `/api/projects/${project}/actions/analyse`, { repository_id: 0, worker_id, profile: 'claude', model: '', effort: '', notes: '' })
    expect(start(1, 1).body).toMatchObject({ worker_pin: { id: 1, name: 'pve-vm' }, queue_reason: 'Starts when pve-vm is free' })
    expect(start(2, 5).body.fields!.worker_id).toBe('This project does not use macbook. Choose another worker, or allow it in the project settings.')
  })
})

it('makes as many alerts as asked for, on many workers and of both kinds', () => {
  for (const n of [12, 100]) {
    const { alerts } = call<Overview>(demo({ alerts: n }), 'GET', '/api/overview').body
    expect(alerts).toHaveLength(n)
    expect(new Set(alerts.map((a) => a.severity))).toEqual(new Set(['error', 'warning']))
    expect(alerts.some((a) => a.worker_id === null)).toBe(true)
  }
})
