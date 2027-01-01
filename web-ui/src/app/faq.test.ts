// The FAQ has a section for everything that links to it, for every page and for every limit it names. These tests check
// anchors, words and numbers, not whether a sentence is still true: read the section you touched.
import { readdirSync, readFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import pipelineJson from '../../../backend/internal/api/dto/testdata/pipeline.json'
import { help } from '../help'
import { faq, parseFaq, searchFaq } from '../lib/faq'

const src = resolve(process.cwd(), 'src')
const sections = faq.flatMap((f) => f.sections)
const ids = new Set(sections.map((s) => s.id))
const section = (id: string) => sections.find((s) => s.id === id)!
/** the text of a section as a person reads it: no marks, one space between words */
const plain = (id: string) => section(id).body.replace(/[*`]/g, '').replace(/\s+/g, ' ')

/** The anchors other files may link to. */
const ANCHORS: Record<string, string[]> = {
  '01-overview.md': ['what-is-this', 'parts', 'how-a-task-flows', 'task-states'],
  '02-tabs.md': ['tab-control-room', 'tab-projects', 'tab-pipelines', 'tab-agents', 'tab-connections', 'tab-faq', 'alerts', 'new-task', 'task-page', 'task-tokens', 'retry'],
  '03-pipelines.md': ['pipelines', 'step-types', 'no-code-pipelines', 'approval', 'pull-request', 'loops', 'slots', 'worker-disappears', 'pipeline-yaml', 'warnings'],
  '04-agents.md': ['components', 'what-it-may-do', 'helpers', 'models', 'agent-file', 'claude-codex-files', 'shared-texts', 'prompt-order', 'project-agents'],
  '05-memory.md': ['memory', 'memory-parts', 'memory-readers', 'memory-when', 'memory-choice', 'memory-write', 'memory-cost', 'memory-not'],
  '06-skills-rules.md': ['rules', 'skills', 'repository-files'],
  '07-project-functions.md': ['project-functions', 'set-up-project', 'analyse-project'],
  '08-workers.md': ['workers', 'worker-choice', 'sign-in', 'browser', 'update-worker', 'worker-disk', 'worker-memory', 'worker-cache'],
  '09-secrets-security.md': ['secrets', 'what-agents-can-read', 'untrusted-text', 'git-accounts', 'approvals-matter'],
  '10-files.md': ['farm-files', 'files-layout', 'files-load', 'files-not-included'],
  '11-services.md': ['services', 'testing-the-app', 'services-add', 'services-compose', 'services-connect', 'services-own', 'services-localhost', 'services-security', 'services-problems'],
}

/** Every file below src, except tests, the mock and the FAQ itself. */
function sources(dir = src): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = join(dir, e.name)
    if (e.isDirectory()) return path === join(src, 'faq') || path === join(src, 'mock') ? [] : sources(path)
    return /\.tsx?$/.test(e.name) && !/\.test\.tsx?$/.test(e.name) ? [path] : []
  })
}

describe('FAQ', () => {
  it('has every file with its title and every fixed anchor, in order, and each section says something', () => {
    expect(faq.map((f) => f.file)).toEqual(Object.keys(ANCHORS))
    for (const f of faq) {
      expect(f.title, f.file).not.toBe('')
      expect(f.sections.map((s) => s.id), f.file).toEqual(expect.arrayContaining(ANCHORS[f.file]!))
    }
    for (const s of sections) expect(s.body.length, `#${s.id} is empty`).toBeGreaterThan(20)
  })

  it('every anchor is unique, and every "## " heading has one', () => {
    expect(ids.size).toBe(sections.length)
    for (const s of sections) expect(s.body.replace(/```[\s\S]*?```/g, ''), `a heading without an anchor in #${s.id}`).not.toMatch(/^## /m)
  })

  it('every help tip links to a section', () => {
    for (const [id, entry] of Object.entries(help)) expect(ids.has(entry.faq), `${id} links to #${entry.faq}`).toBe(true)
  })

  it('every /faq# link in the code and every link inside the FAQ has a section', () => {
    const links: [string, string][] = []
    for (const file of sources()) for (const m of readFileSync(file, 'utf8').matchAll(/\/faq#([a-z][a-z0-9-]*)/g)) links.push([file, m[1]!])
    for (const f of faq) for (const s of f.sections) for (const m of s.body.matchAll(/\]\((?:\/faq)?#([^)\s]+)\)/g)) links.push([`${f.file}#${s.id}`, m[1]!])
    for (const [from, id] of links) expect(ids.has(id), `${from} links to #${id}`).toBe(true)
  })

  it('every item of the navigation has a section', () => {
    const items = [...readFileSync(join(src, 'app/Layout.tsx'), 'utf8').matchAll(/<NavLink to="\/[a-z-]*"(?: end)?>([^<]+)<\/NavLink>/g)].map((m) => m[1]!)
    expect(items.length).toBeGreaterThanOrEqual(6)
    for (const label of items) expect(ids.has(`tab-${label.toLowerCase().replace(/\s+/g, '-')}`), label).toBe(true)
  })

  it('names every key of a pipeline and of a step', () => {
    const { spec } = pipelineJson
    const keys = [...Object.keys(spec), ...Object.keys(spec.steps[0]!), 'on_reject']
    expect(keys).toEqual(expect.arrayContaining(['description', 'component', 'subagents', 'on_fail']))
    for (const k of keys) expect(section('pipeline-yaml').body, k).toMatch(new RegExp(`\`${k}\``))
  })

  it('the numbers about memory are those of the server', () => {
    // read at run time: the image build type-checks this file without this folder
    const l = JSON.parse(readFileSync(resolve(process.cwd(), '../backend/internal/store/testdata/memory_limits.json'), 'utf8')) as Record<string, number>
    const kb = (n: number) => `${n / 1024} KB`
    for (const words of [
      `first ${kb(l.task_text_bytes!)}`,
      `${l.all_facts_up_to} or fewer facts`,
      `a fact needs ${l.fact_stems} shared stems`,
      `summary needs ${l.summary_stems}`,
      `at most ${l.records} records`,
      `at most ${l.summaries} summaries`,
      `${l.record_chars} characters`,
      `${kb(l.total_bytes!)} together`,
      `above ${l.all_facts_up_to} facts`,
    ]) expect(plain('memory-choice').toLowerCase()).toContain(words.toLowerCase())
    expect(plain('memory-write')).toContain(`at most ${l.suggested_facts} facts`)
    expect(plain('memory-cost')).toContain(`at most ${kb(l.total_bytes!)}`)
  })
})

describe('FAQ: services', () => {
  it('names every Compose key that is accepted and every preset image, and the secure refusals', () => {
    const t = plain('services-compose')
    for (const k of ['image', 'command', 'entrypoint', 'environment', 'x-farm-env', 'healthcheck', 'tmpfs', 'depends_on', 'mem_limit', 'user', 'working_dir']) expect(t, k).toContain(k)
    for (const img of ['postgres:17', 'mysql:8.4', 'redis:8']) expect(t).toContain(img)
    for (const k of ['volumes', 'ports', 'privileged', '${FARM_PASSWORD}']) expect(t, k).toContain(k)
  })
  it('says the two kinds, how the app is tested and why a task waits', () => {
    expect(plain('services')).toMatch(/Existing service.*Started for each step/)
    expect(plain('services')).toContain('if [ -n "$DATABASE_URL" ]')
    expect(plain('testing-the-app')).toContain('The container has no Docker')
    expect(plain('services-problems')).toContain('A service did not start')
    expect(plain('services-localhost')).toContain('host.docker.internal')
  })
  it('teaches how the agent connects and how to run an own image, and links to it', () => {
    expect(plain('services-connect')).toContain('x-farm-env')
    expect(plain('services-connect')).toContain('${FARM_PASSWORD}')
    for (const w of ['docker push', 'healthcheck', 'NET_BIND_SERVICE', '127.0.0.1', 'Existing service', 'not tested']) expect(plain('services-own'), w).toContain(w)
  })
  it('does not use the word default or a dash for a pause', () => {
    for (const id of ['services', 'testing-the-app', 'services-add', 'services-compose', 'services-connect', 'services-own', 'services-localhost', 'services-security', 'services-problems']) {
      expect(plain(id), id).not.toMatch(/\bdefault/i)
      expect(plain(id), id).not.toContain('\u2014')
    }
  })
})

describe('reading the FAQ files', () => {
  const file = parseFaq('x.md', '# Title\n\nintro\n\n## One {#one}\n\nText with **words**.\n\n```\n## not a heading {#no}\n# neither\n```\n\n## Two  {#two-b}\nMore text.\n')

  it('splits a file into its sections and leaves code blocks alone', () => {
    expect(file.title).toBe('Title')
    expect(file.sections.map((s) => [s.id, s.title])).toEqual([['one', 'One'], ['two-b', 'Two']])
    expect(file.sections[0]!.body).toContain('## not a heading {#no}')
    expect(file.sections[1]!.body).toBe('More text.')
  })

  it('finds the sections with every word, in the title or the text', () => {
    const found = (q: string) => searchFaq([file], q).flatMap((f) => f.sections.map((s) => s.id))
    expect(found('')).toEqual(['one', 'two-b'])
    expect(found('TEXT')).toEqual(['one', 'two-b'])
    expect(found('words one')).toEqual(['one'])
    expect(found('words two')).toEqual([])
    expect(searchFaq([file], 'nothing like this')).toEqual([])
  })
})
