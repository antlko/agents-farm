import { MODELS } from '../mock/models'
import type { Agent, Worker } from './types'
import { componentFor, componentOf, defaultEffortOf, defaultModel, effortsFor, findModel, harnessOfProfile, isAlias, modelAndEffort, modelGroups, modelLabel, stepModel } from './models'

const worker = (name: string, model: string, profile = 'claude', harness = 'claude'): Worker =>
  ({ id: 1, name, profiles: [{ name: profile, harness, model, version: '', auth: 'api_key', status: 'ready', available_at: null }] }) as unknown as Worker

describe('model helpers', () => {
  it('finds models and resolves aliases', () => {
    expect(findModel(MODELS, 'claude-opus-5-6')?.label).toBe('Opus 5.6')
    expect(findModel(MODELS, 'opus')?.id).toBe('claude-opus-5-6')
    expect(findModel(MODELS, 'opus[1m]')?.id).toBe('claude-opus-5-6')
    expect(findModel(MODELS, 'my-model')).toBeUndefined()
    expect(isAlias(MODELS, 'sonnet')).toBe(true)
    expect(isAlias(MODELS, 'claude-sonnet-5-6')).toBe(false)
  })

  it('labels', () => {
    expect(modelLabel(MODELS, 'claude-opus-5-6')).toBe('Opus 5.6')
    expect(modelLabel(MODELS, 'opus')).toBe('Opus, newest (Opus 5.6 today)')
    expect(modelLabel(MODELS, 'my-model')).toBe('my-model')
    expect(modelAndEffort(MODELS, 'claude-haiku-5-5', 'medium')).toBe('Haiku 5.5, medium')
    expect(modelAndEffort(MODELS, '', 'high')).toBe('high')
  })

  it('efforts: valid levels of a model, all five for no model and for free text', () => {
    expect(effortsFor(MODELS, 'claude-opus-5-6')).toEqual(['low', 'medium', 'high', 'xhigh', 'max'])
    expect(effortsFor(MODELS, '')).toHaveLength(5)
    expect(effortsFor(MODELS, 'my-model')).toHaveLength(5)
    expect(defaultEffortOf(MODELS, 'claude-opus-4-7')).toBe('xhigh')
    expect(defaultEffortOf(MODELS, 'gpt-6-luna')).toBe('medium')
    expect(defaultEffortOf(MODELS, 'my-model')).toBe('')
  })

  it('groups the picker by agent program', () => {
    const claude = modelGroups(MODELS, 'claude')
    expect(claude.current.map((m) => m.label)).toEqual(['Opus 5.6', 'Sonnet 5.6', 'Haiku 5.5', 'Fable 5.2'])
    expect(claude.older).toHaveLength(7)
    expect(claude.aliases.map((m) => m.id)).toEqual(['opus', 'sonnet', 'haiku', 'fable'])
    const codex = modelGroups(MODELS, 'codex')
    expect(codex.current).toHaveLength(6)
    expect(codex.older).toHaveLength(0)
    expect(codex.aliases).toHaveLength(0)
  })

  it('harness of a profile', () => {
    expect(harnessOfProfile('work', [worker('a', '', 'work', 'codex')])).toBe('codex')
    expect(harnessOfProfile('claude', [])).toBe('claude')
    expect(harnessOfProfile('mine', [])).toBe('')
  })

  it('the model of a step: its own, else the component\'s for the program; an effort the model lacks becomes its own default', () => {
    const coder = { model: 'claude-sonnet-5-6', effort: 'high' as const, codex_model: 'gpt-6-luna', codex_effort: 'medium' as const }
    const none = { model: '', effort: '' as const }
    expect(stepModel(none, coder, 'claude', MODELS)).toEqual({ model: 'claude-sonnet-5-6', effort: 'high', from: 'component' })
    expect(stepModel(none, coder, 'codex', MODELS)).toEqual({ model: 'gpt-6-luna', effort: 'medium', from: 'component' })
    expect(stepModel({ model: 'claude-opus-5-6', effort: '' }, coder, 'claude', MODELS)).toEqual({ model: 'claude-opus-5-6', effort: 'high', from: 'step' })
    expect(stepModel({ model: '', effort: 'low' }, coder, 'claude', MODELS)).toEqual({ model: 'claude-sonnet-5-6', effort: 'low', from: 'component' })
    const few = MODELS.map((m) => (m.id === 'claude-opus-4-7' ? { ...m, efforts: ['low' as const, 'xhigh' as const] } : m))
    expect(stepModel({ model: 'claude-opus-4-7', effort: '' }, coder, 'claude', few)).toEqual({ model: 'claude-opus-4-7', effort: 'xhigh', from: 'step' })
    // a program without models: nothing unless the step names it
    expect(stepModel(none, coder, 'script', MODELS)).toEqual({ model: '', effort: '', from: '' })
    expect(stepModel({ model: 'x', effort: '' }, coder, 'script', MODELS)).toEqual({ model: 'x', effort: '', from: 'step' })
    expect(stepModel(none, null, 'claude', MODELS)).toEqual({ model: '', effort: '', from: '' })
    expect(defaultModel('claude')).toEqual({ model: 'claude-sonnet-5-6', effort: 'medium' })
    expect(defaultModel('codex')).toEqual({ model: 'gpt-6.2-sol', effort: 'medium' })
    expect(defaultModel('script')).toEqual({ model: '', effort: '' })
  })

  it('the component of a step: the one it names, else the built-in one; a helper or another type does not count', () => {
    const agent = (name: string, kind: 'component' | 'helper', step_type: string) => ({ name, kind, step_type }) as unknown as Agent
    const list = [agent('coder', 'component', 'agent'), agent('coder-2', 'component', 'agent'), agent('adviser', 'helper', '')]
    expect(componentOf({ type: 'agent', component: '' }, list)?.name).toBe('coder')
    expect(componentOf({ type: 'agent', component: 'coder-2' }, list)?.name).toBe('coder-2')
    expect(componentOf({ type: 'agent', component: 'adviser' }, list)).toBeNull()
    expect(componentOf({ type: 'reviewer', component: 'coder-2' }, list)).toBeNull()
    expect(componentOf({ type: 'approval', component: '' }, list)).toBeNull()
    expect((['plan', 'agent', 'reviewer', 'check', 'approval', 'pull_request'] as const).map(componentFor)).toEqual(['planner', 'coder', 'reviewer', 'tester', '', ''])
  })
})
