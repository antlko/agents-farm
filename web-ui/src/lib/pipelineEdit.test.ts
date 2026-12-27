import { DEFAULT_SPEC, FULL_SPEC, SEED_DEFAULT_SPEC } from '../mock/server'
import { makeStep } from '../mock/pipeline'
import type { Spec, StepType } from '../api/types'
import { addStep, backTargets, moveStepTo, removeStep, sameSpec, secretProblem, secretText, setOutcome, specChanged, updateStep, wholeNumber, type NewStep } from './pipelineEdit'

const ids = (s: Spec) => s.steps.map((x) => x.id)
const step = (s: Spec, id: string) => s.steps.find((x) => x.id === id)!
const component = (step_type: StepType, name = 'mine', title = 'Mine'): NewStep => ({ component: { name, title, step_type } })
const coder = component('agent', 'coder', 'Coder')
const reviewer = component('reviewer', 'reviewer', 'Reviewer')
const spec = (...steps: ReturnType<typeof makeStep>[]): Spec => ({ name: 'x', description: '', on_node_lost: '', steps })
const code = (id: string, name = id) => makeStep(id, 'agent', { name, profile: 'claude' })
const check = (id: string, goto: string | null) => makeStep(id, 'check', { name: id, run: 'make', on_fail: goto ? { goto, max: 3 } : null })
const approve = makeStep('approve', 'approval')
const pr = makeStep('pr', 'pull_request')

describe('adding a step', () => {
  it('puts it after the chosen one, or first', () => {
    const r = addStep(DEFAULT_SPEC, 'code', { type: 'check' }, 'claude')
    expect(ids(r.spec)).toEqual(['code', r.id, 'test', 'review', 'approve', 'pr'])
    expect(ids(addStep(DEFAULT_SPEC, null, coder, 'claude').spec)[0]).toBe('code2')
  })
  it('works anywhere, also after the pull request', () => {
    const r = addStep(DEFAULT_SPEC, 'pr', coder, 'claude')
    expect(ids(r.spec).at(-1)).toBe(r.id)
    expect(r.note).toBe('Coder added.')
  })
  it('names a component only when it is not the built-in one of the type', () => {
    expect(step(addStep(FULL_SPEC, 'code', coder, 'claude').spec, 'code2')).toMatchObject({ component: '', name: 'Coder', type: 'agent' })
    expect(step(addStep(FULL_SPEC, 'code', component('agent', 'coder-2', 'Coder 2.0'), 'claude').spec, 'code2')).toMatchObject({ component: 'coder-2', name: 'Coder 2.0' })
  })
  it('gives new steps their own id and name', () => {
    let s = addStep(DEFAULT_SPEC, 'code', coder, 'claude').spec
    s = addStep(s, 'code', coder, 'claude').spec
    expect(ids(s).slice(0, 3)).toEqual(['code', 'code3', 'code2'])
    expect(step(s, 'code3').name).toBe('Coder 2')
  })
  it('takes the profile of the nearest agent step, else the first one, and helpers for plan and agent only', () => {
    const s = spec({ ...code('a'), profile: 'codex' }, code('b'))
    const helpers = (p: string) => (p === 'claude' ? ['researcher'] : [])
    expect(step(addStep(s, 'a', coder, 'x', helpers).spec, 'code')).toMatchObject({ profile: 'codex', subagents: [] })
    expect(step(addStep(s, 'b', coder, 'x', helpers).spec, 'code')).toMatchObject({ profile: 'claude', subagents: ['researcher'] })
    expect(step(addStep(s, 'b', reviewer, 'x', helpers).spec, 'review').subagents).toEqual([])
    expect(step(addStep(spec(approve), null, coder, 'first').spec, 'code').profile).toBe('first')
    expect(step(addStep(s, 'b', { type: 'approval' }, 'x').spec, 'approve').profile).toBe('')
  })
  it('a review, a tester and a script check go back to the nearest earlier agent step, 2, 3 and 3 times; without one they do not', () => {
    const s = spec(code('a'), code('b'), approve)
    expect(step(addStep(s, 'approve', reviewer, 'claude').spec, 'review').on_fail).toEqual({ goto: 'b', max: 2 })
    expect(step(addStep(s, 'a', component('check', 'tester', 'Tester'), 'claude').spec, 'test')).toMatchObject({ on_fail: { goto: 'a', max: 3 }, prompt: 'Use the result and check that it does what the task asks.' })
    expect(step(addStep(s, 'b', { type: 'check' }, 'claude').spec, 'test')).toMatchObject({ on_fail: { goto: 'b', max: 3 }, name: 'Tests', run: '', prompt: '', profile: '' })
    expect(step(addStep(s, null, { type: 'check' }, 'claude').spec, 'test').on_fail).toBeNull()
  })
  it('a pull request in between cuts a way back, and the note says so', () => {
    const r = addStep(spec(code('a'), check('t', 'a')), 'a', { type: 'pull_request' }, 'claude')
    expect(step(r.spec, 't').on_fail).toBeNull()
    expect(r.note).toBe('Pull request added. t no longer goes back.')
  })
})

describe('removing a step', () => {
  it('removes any step, Approve and Pull request too', () => {
    let s = FULL_SPEC
    for (const id of ['approve', 'pr', 'review', 'test']) s = removeStep(s, id).spec
    expect(ids(s)).toEqual(['code'])
  })
  it('keeps only the last step that does work', () => {
    const s = spec(code('a'), approve)
    expect(removeStep(s, 'a')).toEqual({ spec: s, note: 'A pipeline needs at least one step that does work.' })
    expect(removeStep(s, 'a').spec).toBe(s)
    expect(ids(removeStep(spec(code('a'), check('t', 'a')), 'a').spec)).toEqual(['t']) // a check does work
  })
  it('points a way back at the nearest earlier agent step, or ends it, and says so', () => {
    const s = spec(code('a'), code('b'), check('t', 'b'))
    const one = removeStep(s, 'b')
    expect(step(one.spec, 't').on_fail).toEqual({ goto: 'a', max: 3 })
    expect(one.note).toBe('b removed. t now goes back to a.')
    const two = removeStep(one.spec, 'a')
    expect(step(two.spec, 't').on_fail).toBeNull()
    expect(two.note).toBe('a removed. t no longer goes back.')
  })
  it('leaves a way back alone that was wrong before', () => {
    const s = spec(code('a'), check('t', 'nowhere'), approve)
    expect(step(removeStep(s, 'approve').spec, 't').on_fail).toEqual({ goto: 'nowhere', max: 3 })
  })
})

describe('moving a step', () => {
  it('moves it to a place and says where it is', () => {
    const r = moveStepTo(FULL_SPEC, 'review', 1)
    expect(ids(r.spec)).toEqual(['code', 'review', 'test', 'approve', 'pr'])
    expect(r.note).toBe('Review moved to position 2 of 5.')
  })
  it('does nothing at the same place and at the ends', () => {
    expect(moveStepTo(FULL_SPEC, 'test', 1)).toEqual({ spec: FULL_SPEC, note: '' })
    expect(moveStepTo(FULL_SPEC, 'code', -1).note).toBe('Code is already the first step.')
    expect(moveStepTo(FULL_SPEC, 'pr', 5)).toEqual({ spec: FULL_SPEC, note: 'Pull request is already the last step.' })
  })
  it('is never refused because of a rule: Approve first, the pull request before the code', () => {
    expect(ids(moveStepTo(FULL_SPEC, 'approve', 0).spec)[0]).toBe('approve')
    expect(ids(moveStepTo(FULL_SPEC, 'pr', 0).spec)[0]).toBe('pr')
  })
  it('repairs the ways back it breaks', () => {
    const s = spec(code('a'), code('b'), check('t', 'b'), approve)
    const r = moveStepTo(s, 'b', 3)
    expect(ids(r.spec)).toEqual(['a', 't', 'approve', 'b'])
    expect(step(r.spec, 't').on_fail!.goto).toBe('a')
    expect(r.note).toBe('b moved to position 4 of 4. t now goes back to a.')
    expect(step(moveStepTo(spec(code('a'), check('t', 'a')), 't', 0).spec, 't').on_fail).toBeNull()
  })
  it('works on 40 steps', () => {
    const s = spec(...Array.from({ length: 40 }, (_, i) => code(`s${i}`)))
    expect(ids(moveStepTo(s, 's0', 39).spec).at(-1)).toBe('s0')
  })
})

describe('the way back', () => {
  it('may lead to every earlier agent step, but not across a pull request', () => {
    const s = spec(code('a'), makeStep('p', 'plan'), code('b'), check('t', null), pr, code('c'), check('u', null))
    expect(backTargets(s, 't').map((x) => x.id)).toEqual(['a', 'b'])
    expect(backTargets(s, 'u').map((x) => x.id)).toEqual(['c'])
  })
  it('keeps the target or the number when only the other one is chosen', () => {
    const s = spec(code('a'), code('b'), { ...check('t', 'b'), on_fail: { goto: 'b', max: 5 } })
    expect(step(setOutcome(s, 't', 'back', { goto: 'a' }), 't').on_fail).toEqual({ goto: 'a', max: 5 })
    expect(step(setOutcome(s, 't', 'back', { max: 1 }), 't').on_fail).toEqual({ goto: 'b', max: 1 })
  })
  it('a review stops the task or sends it back; it cannot only report', () => {
    const s = spec(code('a'), makeStep('r', 'reviewer', { on_fail: { goto: 'a', max: 2 } }))
    expect(step(setOutcome(s, 'r', 'stop'), 'r').on_fail).toBeNull()
    expect(step(setOutcome(setOutcome(s, 'r', 'stop'), 'r', 'back'), 'r').on_fail).toEqual({ goto: 'a', max: 2 })
    expect(setOutcome(s, 'r', 'report')).toBe(s)
  })
})

describe('comparing', () => {
  it('updates a step and detects changes', () => {
    const next = updateStep(DEFAULT_SPEC, 'test', { run: 'make check', slots: -1 })
    expect(next.steps[1]).toMatchObject({ run: 'make check', slots: -1 })
    expect(specChanged(DEFAULT_SPEC, next)).toBe(true)
    expect(specChanged(DEFAULT_SPEC, structuredClone(DEFAULT_SPEC))).toBe(false)
  })
  it('a step without a name means the usual one', () => {
    expect(sameSpec(SEED_DEFAULT_SPEC, updateStep(SEED_DEFAULT_SPEC, 'review', { name: '' }))).toBe(true)
    expect(sameSpec(SEED_DEFAULT_SPEC, updateStep(SEED_DEFAULT_SPEC, 'review', { name: 'Look' }))).toBe(false)
  })
})

describe('what can be typed', () => {
  it('whole numbers from the smallest one on; a number above the limit is one', () => {
    expect(['1', ' 7 ', '64', '999', '0', '-1', '1.5', 'two', '', '99999999'].map((t) => wholeNumber(t, 1))).toEqual([1, 7, 64, 999, null, null, null, null, null, null])
  })
  it('names of secrets follow the rule of the server', () => {
    expect(['A', 'STRIPE_KEY', 'A1_2', 'A'.repeat(64)].map(secretProblem)).toEqual([null, null, null, null])
    for (const bad of ['1A', '_A', 'A B', 'A-B', '']) expect(secretProblem(bad)).toBe('Use capital letters, digits and "_", starting with a letter, for example STRIPE_KEY.')
    expect(secretProblem('A'.repeat(65))).toBe('A name has at most 64 characters.')
  })
  it('a letter that only looks Latin is named', () => {
    expect(secretProblem('\u0410123')).toMatch(/for example STRIPE_KEY\. The first character is not a Latin letter\.$/)
    expect(secretProblem('AB\u0421')).toMatch(/Character 3 is not a Latin letter\.$/)
  })
  it('Latin letters become capitals, others stay', () => {
    expect(secretText('stripe_\u0430')).toBe('STRIPE_\u0430')
  })
})
