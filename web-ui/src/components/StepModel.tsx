import { useMemo, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import type { StepIssue } from '../api/client'
import { useAgents, useLlmNodes, useWorkers } from '../api/hooks'
import { agentModel, EFFORT_LABEL } from '../api/models'
import type { Effort, LlmNode, PipelineStep } from '../api/types'
import { Field, type HelpId } from '../ui'
import { harnessLabel, profileLabels } from '../lib/status'
import type { StepInfo } from '../lib/stepInfo'
import { ModelPicker } from './ModelPicker'

/** A link that opens in a new tab, so a form being filled is not lost. */
export function NewTabLink({ to, children, label }: { to: string; children: ReactNode; label?: string }) {
  return (
    <Link to={to} target="_blank" rel="noreferrer" aria-label={label && `${label} (opens in a new tab)`}>
      {children}
      {!label && <span className="visually-hidden"> (opens in a new tab)</span>}
    </Link>
  )
}

/** The names of the programs the workers have, and what each one is ('claude', 'codex', 'local' or another harness). */
export function useWorkerProfiles(): { profiles: string[]; harnesses: Record<string, string> } {
  const workers = useWorkers()
  return useMemo(() => {
    const names = new Set<string>()
    const harnesses: Record<string, string> = { claude: 'claude', codex: 'codex' }
    for (const w of workers.data ?? []) {
      for (const p of w.profiles) {
        names.add(p.name)
        harnesses[p.name] = p.local ? 'local' : p.harness
      }
    }
    return { profiles: names.size ? [...names] : ['claude', 'codex'], harnesses }
  }, [workers.data])
}

export const USUAL_LEVELS: Effort[] = ['low', 'medium', 'high']
/** The programs a step on a model machine can run with. */
export const MACHINE_PROGRAMS = ['opencode', 'claude', 'codex']

/** The effort of a step on a local model. "Server's choice" sends none; a saved level that is not offered stays visible. */
function LocalEffort({ id, help, value, levels, error, onChange }: { id: string; help: HelpId; value: string; levels: Effort[]; error?: string; onChange: (e: Effort | '') => void }) {
  return (
    <Field label="Effort" help={help} htmlFor={id} error={error}>
      <select id={id} value={value} onChange={(e) => onChange(e.target.value as Effort | '')}>
        <option value="">Server's choice</option>
        {value !== '' && !levels.includes(value as Effort) && <option value={value}>{EFFORT_LABEL[value as Effort] ?? value}</option>}
        {levels.map((l) => (
          <option key={l} value={l}>
            {EFFORT_LABEL[l]}
          </option>
        ))}
      </select>
    </Field>
  )
}

export interface StepModelFieldsProps {
  step: PipelineStep
  /** gets what changes in the step */
  onPatch: (p: Partial<PipelineStep>) => void
  /** the project whose components are used; null on the Pipelines page */
  projectId: number | null
  profiles: string[]
  harnesses?: Record<string, string>
  info: StepInfo
  /** what is wrong with this step: the issues of the model fields are shown at them */
  issues: StepIssue[]
  idPrefix: string
}

/**
 * Where the model of a step runs, its program, model and effort: the component's own model as the base, a worker's local
 * model, or a model on a model machine. Shared by the step settings and the Retry window.
 */
export function StepModelFields({ step, onPatch, projectId, profiles, harnesses, info, issues, idPrefix: prefix }: StepModelFieldsProps) {
  const agents = useAgents(projectId)
  const workers = useWorkers()
  const machines = useLlmNodes().data ?? []
  // the lines about a model or effort that was dropped belong to the machine they were made on
  const [gone, setGone] = useState({ at: '', model: '', effort: '' })
  const goneModel = gone.at === step.machine ? gone.model : ''
  const goneEffort = gone.at === step.machine ? gone.effort : ''
  const set = onPatch
  const errorOf = (...fields: string[]): string | undefined => {
    const list = [...new Set(issues.filter((i) => fields.includes(i.field)).map((i) => i.message))]
    return list.length ? list.join(' ') : undefined
  }
  const viaMachine = step.machine !== ''
  const machine: LlmNode | undefined = machines.find((m) => m.name === step.machine)
  const notThere = step.model !== '' && !!machine && !machine.models.some((m) => m.model === step.model)
  // the levels the machine reports for the chosen model; a saved level that is not among them stays visible, with an error
  const levels = machine?.models.find((m) => m.model === step.model)?.efforts ?? []
  // nothing is said about the effort of a model the machine does not have: the model is what is wrong
  const effortOff = step.effort !== '' && !!machine && !notThere && !levels.includes(step.effort)
  const harness = viaMachine ? 'machine' : info.harness(step)
  // a worker's own local model: the levels its model machine reports, else the three that model servers usually take
  const ownModels = (workers.data ?? []).flatMap((w) => w.profiles).filter((p) => p.local && p.name === step.profile)
  const ownEntry = ownModels.map((p) => machines.find((m) => m.name === p.machine)?.models.find((m) => m.model === p.model)).find((e) => e !== undefined)
  const ownLevels = ownEntry ? ownEntry.efforts : USUAL_LEVELS
  const component = info.component(step)

  // ---- which program: only a question when there is more than one ----
  const known = profiles.includes(step.profile)
  const profileOptions = [...new Set([...profiles, step.profile])].filter((p) => p !== '' || step.profile === '')
  const labels = profileLabels(profileOptions, (p) => harnesses?.[p] ?? p)
  const profileIssue = issues.some((i) => i.field === 'profile')
  // a worker's own local model: named by its model, and set apart from the agents
  const localModel = new Map<string, string>()
  for (const w of workers.data ?? []) for (const p of w.profiles) if (p.local && p.model && !localModel.has(p.name)) localModel.set(p.name, p.model)
  const isLocal = (p: string) => localModel.has(p) || harnesses?.[p] === 'local'
  const labelOf = (p: string, i: number) => (isLocal(p) ? `${localModel.get(p) ?? p} (on the worker)` : labels[i]!)
  const agentOptions = profileOptions.filter((p) => p !== '' && !isLocal(p))
  const localOptions = profileOptions.filter((p) => p !== '' && isLocal(p))
  const showProfile = !viaMachine && (profiles.length > 1 || !known || profileIssue)

  /** the model machine the step runs on; '' = a cloud model or the worker's own */
  function chooseMachine(name: string) {
    setGone({ at: name, model: '', effort: '' })
    if (name === '') {
      // an agent of the cloud first: a worker's own local model only when there is nothing else
      set({ machine: '', model: '', effort: '', profile: profiles.find((p) => !isLocal(p)) ?? profiles[0] ?? '' })
      return
    }
    const m = machines.find((x) => x.name === name)
    // the model that is loaded is the natural start; nothing is chosen for the person when there is none
    const first = m?.models.find((e) => e.state === 'loaded') ?? m?.models.find((e) => e.state === 'installed') ?? m?.models[0]
    set({ machine: name, profile: viaMachine && MACHINE_PROGRAMS.includes(step.profile) ? step.profile : 'opencode', model: first?.model ?? '', effort: '', subagents: [] })
  }
  /** a model belongs to one program: with another one the component's own is used, and a line says so */
  function chooseProfile(profile: string) {
    const other = info.program(profile) !== harness
    const had = step.model !== '' || step.effort !== ''
    setGone({ at: step.machine, model: other && had ? `This step had a model or effort for ${harnessLabel(harness)}. The component's own are used now.` : '', effort: '' })
    set(other ? { profile, model: '', effort: '' } : { profile })
  }
  /** a model of the machine: an effort it does not list is dropped, and a line says so */
  function chooseMachineModel(model: string) {
    const lv = machine?.models.find((m) => m.model === model)?.efforts ?? []
    const drop = step.effort !== '' && !lv.includes(step.effort)
    setGone({ at: step.machine, model: '', effort: drop ? `${model} has no ${EFFORT_LABEL[step.effort as Effort] ?? step.effort} level. The server's choice is used now.` : '' })
    set(drop ? { model, effort: '' } : { model })
  }

  return (
    <>
        {(machines.length > 0 || viaMachine) && (
          <Field label="Model runs on" help="step.machine" htmlFor={`${prefix}-machine`} error={errorOf('machine')} warning={viaMachine && !machine && machines.length > 0 ? `There is no model machine called "${step.machine}".` : undefined}>
            <select id={`${prefix}-machine`} value={step.machine} onChange={(e) => chooseMachine(e.target.value)}>
              <option value="">Cloud or the worker's own model</option>
              {viaMachine && !machine && <option value={step.machine}>{step.machine}</option>}
              {machines.map((m) => (
                <option key={m.id} value={m.name}>
                  {m.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {viaMachine && (
          <>
            <Field label="Runs with" help="step.profile" htmlFor={`${prefix}-profile`} error={errorOf('profile')}>
              <select id={`${prefix}-profile`} value={step.profile || 'opencode'} onChange={(e) => set({ profile: e.target.value })}>
                {MACHINE_PROGRAMS.map((p) => (
                  <option key={p} value={p}>
                    {harnessLabel(p)}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Model" help="step.machine_model" htmlFor={`${prefix}-model`} error={errorOf('model') ?? (step.model === '' ? 'Choose a model.' : undefined)} warning={notThere ? `${step.machine} does not list ${step.model} now.` : undefined}>
              <select id={`${prefix}-model`} value={step.model} onChange={(e) => chooseMachineModel(e.target.value)}>
                {step.model === '' && <option value="">Choose a model</option>}
                {notThere && <option value={step.model}>{step.model} (not on this machine)</option>}
                {step.model !== '' && !machine && <option value={step.model}>{step.model}</option>}
                {(machine?.models ?? []).map((m) => (
                  <option key={m.model} value={m.model}>
                    {m.model}
                  </option>
                ))}
              </select>
              {machine && machine.models.length === 0 && (
                <span className="sub">
                  <NewTabLink to={`/llm-nodes/${machine.id}`}>Add models on the machine page</NewTabLink>
                </span>
              )}
            </Field>
            {(levels.length > 0 || step.effort !== '') && (
              <LocalEffort
                id={`${prefix}-effort`}
                help={machine?.host_kind === 'strata' ? 'step.machine_effort_strata' : 'step.machine_effort'}
                value={step.effort}
                levels={levels}
                error={errorOf('effort') ?? (effortOff ? `${step.model} does not list ${EFFORT_LABEL[step.effort as Effort] ?? step.effort} on ${step.machine}. Choose another level or the server's choice.` : undefined)}
                onChange={(effort) => {
                  setGone({ at: step.machine, model: gone.model, effort: '' })
                  set({ effort })
                }}
              />
            )}
            {goneEffort && (
              <span className="sub" role="status">
                {goneEffort}
              </span>
            )}
          </>
        )}
        {showProfile && (
          <Field
            label="Runs with"
            help="step.profile"
            htmlFor={`${prefix}-profile`}
            error={errorOf('profile')}
            warning={!known && step.profile && (workers.data?.length ?? 0) > 0 ? `No worker has "${step.profile}". The task would wait.` : undefined}
          >
            <select id={`${prefix}-profile`} value={step.profile} onChange={(e) => chooseProfile(e.target.value)}>
              {step.profile === '' && <option value="">Choose a program</option>}
              {localOptions.length === 0
                ? profileOptions.map((p, i) =>
                    p === '' ? null : (
                      <option key={p} value={p}>
                        {labels[i]}
                      </option>
                    ),
                  )
                : (
                    <>
                      <optgroup label="Agents">
                        {agentOptions.map((p) => (
                          <option key={p} value={p}>
                            {labelOf(p, profileOptions.indexOf(p))}
                          </option>
                        ))}
                      </optgroup>
                      <optgroup label="Local models">
                        {localOptions.map((p) => (
                          <option key={p} value={p}>
                            {labelOf(p, profileOptions.indexOf(p))}
                          </option>
                        ))}
                      </optgroup>
                    </>
                  )}
            </select>
            {goneModel && (
              <span className="sub" role="status">
                {goneModel}
              </span>
            )}
          </Field>
        )}
        {/* which model runs is only known with the component */}
        {!viaMachine && harness === 'local' && (ownLevels.length > 0 || step.effort !== '') && (
          <LocalEffort
            id={`${prefix}-effort`}
            help="step.local_effort"
            value={step.effort}
            levels={ownLevels}
            error={errorOf('effort') ?? (step.effort !== '' && !ownLevels.includes(step.effort) ? `This model does not list ${EFFORT_LABEL[step.effort] ?? step.effort}. Choose another level or the server's choice.` : undefined)}
            onChange={(effort) => set({ effort })}
          />
        )}
        {!viaMachine && harness !== 'local' && !agents.isPending && (
          <ModelPicker
            key={`${step.id}-${harness}`}
            idPrefix={`${prefix}-model`}
            help="step.model"
            harness={harness}
            value={{ model: step.model, effort: step.effort }}
            base={component ? agentModel(component, harness) : { model: '', effort: '' }}
            baseTitle={component?.title ?? ''}
            errors={{ model: errorOf('model'), effort: errorOf('effort') }}
            onChange={(v) => {
              setGone({ at: step.machine, model: '', effort: '' })
              set({ model: v.model, effort: v.effort })
            }}
          />
        )}
    </>
  )
}
