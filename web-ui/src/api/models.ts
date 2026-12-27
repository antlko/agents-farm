// Helpers for the model catalogue (GET /api/models), for the model a step runs on and for how a model is shown.
// One place, so the list of steps, the picker and the Agents page say the same thing.
import type { Agent, Effort, ModelInfo, PipelineStep, StepType, Worker } from './types'

export const ALL_EFFORTS: Effort[] = ['low', 'medium', 'high', 'xhigh', 'max']

/** The catalogue entry for an ID; an alias such as `opus` resolves to the model it stands for. */
export function findModel(models: ModelInfo[], id: string): ModelInfo | undefined {
  const base = id.replace(/\[[^\]]*\]$/, '')
  const row = models.find((m) => m.id === id) ?? models.find((m) => m.id === base)
  if (!row) return undefined
  return row.alias_of ? (models.find((m) => m.id === row.alias_of) ?? row) : row
}

export const isAlias = (models: ModelInfo[], id: string): boolean => {
  const base = id.replace(/\[[^\]]*\]$/, '')
  return models.some((m) => m.alias_of !== null && m.id === base)
}

/** "Opus 5.6" for a catalogue ID; an alias reads "Opus, newest (Opus 5.6 today)"; any other text is shown as it is. */
export function modelLabel(models: ModelInfo[], id: string): string {
  const base = id.replace(/\[[^\]]*\]$/, '')
  const row = models.find((m) => m.id === id) ?? models.find((m) => m.id === base)
  return row ? row.label : id
}

/** The effort levels valid for a model. An empty or unknown model (free text) gets all five. */
export function effortsFor(models: ModelInfo[], id: string): Effort[] {
  const m = id ? findModel(models, id) : undefined
  return m ? m.efforts : ALL_EFFORTS
}

/** The effort a model uses when none is set ('' for a model the catalogue does not know). */
export function defaultEffortOf(models: ModelInfo[], id: string): Effort | '' {
  return (id && findModel(models, id)?.default_effort) || ''
}

export interface ModelGroups {
  /** the models of the program that are not older */
  current: ModelInfo[]
  older: ModelInfo[]
  aliases: ModelInfo[]
}
/** Splits the catalogue for the picker: only models of the step's agent program (harness `claude` or `codex`). */
export function modelGroups(models: ModelInfo[], harness: string): ModelGroups {
  const mine = models.filter((m) => m.harness === harness)
  return {
    current: mine.filter((m) => !m.older && m.alias_of === null),
    older: mine.filter((m) => m.older && m.alias_of === null),
    aliases: mine.filter((m) => m.alias_of !== null),
  }
}

/** The agent program a profile runs: from the workers' reports, else the profile name when it is one of the two known. */
export function harnessOfProfile(profile: string, workers: Worker[]): string {
  for (const w of workers) {
    const p = w.profiles.find((x) => x.name === profile)
    if (p) return p.local ? 'local' : p.harness
  }
  return profile === 'claude' || profile === 'codex' ? profile : ''
}

/** A model and its effort. '' = not set here. */
export interface ModelValue {
  model: string
  effort: Effort | ''
}

/** What a program runs on when nothing else names a model: an agent without one, a project function (the server's catalog.Default). */
export function defaultModel(harness: string): ModelValue {
  if (harness === 'claude') return { model: 'claude-sonnet-5-6', effort: 'medium' }
  if (harness === 'codex') return { model: 'gpt-6.2-sol', effort: 'medium' }
  return { model: '', effort: '' }
}

/** The built-in component that runs a step type when the step names none (the server's agents.ComponentFor); '' = none. */
export function componentFor(type: StepType): string {
  switch (type) {
    case 'plan':
      return 'planner'
    case 'agent':
      return 'coder'
    case 'reviewer':
      return 'reviewer'
    case 'check':
      return 'tester'
    default:
      return ''
  }
}

/** The component of a step: the one it names, else the built-in one of its type. null = missing, a helper, or it works as another type. */
export function componentOf(step: Pick<PipelineStep, 'type' | 'component'>, agents: Agent[]): Agent | null {
  const name = step.component || componentFor(step.type)
  return agents.find((a) => a.name === name && a.kind === 'component' && a.step_type === step.type) ?? null
}

/** The agent's own model and effort for a program; empty for a program without models. */
export function agentModel(agent: Pick<Agent, 'model' | 'effort' | 'codex_model' | 'codex_effort'>, harness: string): ModelValue {
  if (harness === 'claude') return { model: agent.model, effort: agent.effort }
  if (harness === 'codex') return { model: agent.codex_model, effort: agent.codex_effort }
  return { model: '', effort: '' }
}

export interface StepModel extends ModelValue {
  /** where the model comes from; '' = there is none (a program without models) */
  from: 'step' | 'component' | ''
}

/**
 * The model and effort a step runs on, always concrete for Claude and Codex (the server's dispatch.StepModel):
 *   1. the step's model, else the component's for the step's program;
 *   2. the step's effort, else the component's if the model has that level, else the model's own;
 *   3. for a program without models, or a component that does not exist, only what the step names.
 */
export function stepModel(step: ModelValue, component: Pick<Agent, 'model' | 'effort' | 'codex_model' | 'codex_effort'> | null, harness: string, models: ModelInfo[]): StepModel {
  const base = component ? agentModel(component, harness) : { model: '', effort: '' as const }
  if (!base.model) return { model: step.model, effort: step.effort, from: step.model ? 'step' : '' }
  const model = step.model || base.model
  let effort = step.effort
  if (!effort) effort = base.effort && effortsFor(models, model).includes(base.effort) ? base.effort : defaultEffortOf(models, model)
  return { model, effort, from: step.model ? 'step' : 'component' }
}

export const EFFORT_LABEL: Record<Effort, string> = { low: 'Low', medium: 'Medium', high: 'High', xhigh: 'Extra high', max: 'Max' }

/** "Opus 5.6, medium": the model and its effort in one line ("medium" alone when no model is set). */
export function modelAndEffort(models: ModelInfo[], model: string, effort: Effort | ''): string {
  return [model ? modelLabel(models, model) : '', effort].filter(Boolean).join(', ')
}
