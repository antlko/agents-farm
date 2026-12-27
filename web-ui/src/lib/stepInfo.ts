import { useAgents, useModels, useWorkers } from '../api/hooks'
import { agentModel, componentOf, harnessOfProfile, modelAndEffort, stepModel, type StepModel } from '../api/models'
import type { Agent, PipelineStep } from '../api/types'

export interface StepInfo {
  /** the agent program behind the name of a profile: 'claude', 'codex', 'script' or another name; '' for no name */
  program: (profile: string) => string
  /** the agent program a step runs */
  harness: (s: PipelineStep) => string
  /** the component that runs a step, resolved for the project; null = none, or it does not exist */
  component: (s: PipelineStep) => Agent | null
  /** the model and effort the step runs on */
  model: (s: PipelineStep) => StepModel
  /** the same in words: "Sonnet 5.6, medium"; '' for a program without models */
  text: (s: PipelineStep) => string
  /** "Haiku 5.5, medium": what an agent runs on in Claude */
  agent: (a: Agent) => string
}

/** Everything the list of steps and the settings need to say which agent and model run a step. One place. */
export function useStepInfo(projectId: number | null, harnesses?: Record<string, string>): StepInfo {
  const models = useModels().data ?? []
  const workers = useWorkers().data ?? []
  const agents = useAgents(projectId).data ?? []
  const program = (profile: string): string => (!profile ? '' : harnesses?.[profile] || harnessOfProfile(profile, workers) || (profile.startsWith('codex') ? 'codex' : 'claude'))
  const harness = (s: PipelineStep): string => program(s.profile)
  const component = (s: PipelineStep) => componentOf(s, agents)
  const model = (s: PipelineStep) => stepModel(s, component(s), harness(s), models)
  return {
    program,
    harness,
    component,
    model,
    text: (s) => {
      if (s.machine) return `${s.model || 'no model'} on ${s.machine}${s.effort ? `, ${s.effort}` : ''}`
      const m = model(s)
      return modelAndEffort(models, m.model, m.effort)
    },
    agent: (a) => {
      const m = agentModel(a, 'claude')
      return modelAndEffort(models, m.model, m.effort)
    },
  }
}
