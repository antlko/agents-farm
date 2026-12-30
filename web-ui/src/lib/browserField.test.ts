import { applySpec, readPipeline, specToYaml } from '../mock/pipeline'
import { clearAgentSettings, runsAgent } from './pipelineEdit'

const doc = (step: string) => `name: T\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - ${step}\n  - {id: pr, type: pull_request}\n`

describe('the browser field of a step', () => {
  it('absent and true mean on; false is kept; a stored step without it behaves as on', () => {
    expect(readPipeline(doc('{id: r, type: reviewer, profile: claude}')).spec!.steps[1]!.browser).toBeUndefined()
    const t = readPipeline(doc('{id: r, type: reviewer, profile: claude, browser: true}'))
    expect(t.errors).toEqual([])
    expect(t.spec!.steps[1]!.browser).toBeUndefined()
    const f = readPipeline(doc('{id: r, type: reviewer, profile: claude, browser: false}'))
    expect(f.errors).toEqual([])
    expect(f.spec!.steps[1]!.browser).toBe(false)
    expect(readPipeline(doc('{id: r, type: reviewer, profile: claude, browser: maybe}')).errors[0]!.message).toMatch(/true or false/)
  })

  it('is refused on a step without an agent and together with needs: [browser]', () => {
    const noAgent = readPipeline(doc('{id: t, type: check, run: make, browser: false}')).errors
    expect(noAgent.map((e) => e.field)).toContain('browser')
    const both = readPipeline(doc('{id: r, type: reviewer, profile: claude, browser: false, needs: [browser]}')).errors
    expect(both).toHaveLength(1)
    expect(both[0]).toMatchObject({ step: 'r', field: 'browser' })
    expect(readPipeline(doc('{id: r, type: reviewer, profile: claude, browser: true, needs: [browser]}')).errors).toEqual([])
  })

  it('is written only when it is false, and ticking removes the line', () => {
    const src = doc('{id: r, type: reviewer, profile: claude}')
    const spec = readPipeline(src).spec!
    const off = { ...spec, steps: spec.steps.map((s) => (s.id === 'r' ? { ...s, browser: false } : s)) }
    const out = applySpec(src, off)!.yaml
    expect(out).toContain('browser: false')
    expect(specToYaml(off)).toContain('browser: false')
    const on = { ...off, steps: off.steps.map((s) => (s.id === 'r' ? { ...s, browser: undefined } : s)) }
    expect(applySpec(out, on)!.yaml).not.toContain('browser')
    expect(specToYaml(on)).not.toContain('browser')
  })

  it('a check that loses its prompt loses the field with it', () => {
    const s = readPipeline(doc('{id: t, type: check, prompt: look, profile: claude, browser: false}')).spec!.steps[1]!
    expect(runsAgent(s)).toBe(true)
    expect('browser' in clearAgentSettings(s)).toBe(false)
  })
})
