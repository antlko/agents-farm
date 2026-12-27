// POST /api/prompts/preview of the mock API: the parts of a prompt in the order of the specification, with a line in
// round brackets where only a real task has text (prompt.PreviewInput of the server). The parts' texts joined are the prompt.
import type { Spec, PipelineStep, Project, PromptPart, PromptPreview, PromptPreviewRequest, PromptSource } from '../api/types'
import { componentFor, stepModel } from '../api/models'
import type { FullAgent } from './agentFile'
import { TEXTS } from './builtin'
import { MODELS } from './models'
import { stepRunsAgent } from './pipeline'
import type { MockResponse, MockServer } from './server'

const bad = (field: string, message: string): MockResponse => ({ status: 400, body: { error: 'invalid', message, fields: { [field]: message } } })

export function promptPreview(s: MockServer, req: Partial<PromptPreviewRequest>): MockResponse {
  const step = req.pipeline?.steps.find((x) => x.id === req.step_id)
  if (!req.pipeline || !step) return bad('step_id', `The pipeline has no step ${req.step_id ?? ''}.`)
  if (!stepRunsAgent(step)) return bad('step_id', 'This step does not start an agent, so it has no prompt.')
  const project = req.project_id ? s.projects.find((p) => p.id === req.project_id) : null
  if (project === undefined) return bad('project_id', 'Choose a project.')
  const pid = project?.id ?? null
  const agents = s.agents.resolve(pid)
  const name = step.component || componentFor(step.type)
  const saved = agents.find((a) => a.name === name)
  if (!saved && !req.draft) return bad('step_id', `The component ${name} does not exist. Add it on the Agents page or choose another one for the step ${step.name}.`)
  if (saved && (saved.kind !== 'component' || saved.step_type !== step.type)) return bad('step_id', 'The component of this step does not exist or works differently.')
  const agent: FullAgent = req.draft ? s.agents.draft(pid, name, req.draft, 'component', saved?.step_type || (step.type as FullAgent['step_type'])) : saved!
  const link = `${pid !== null && (req.draft || saved?.source === 'project') ? `/projects/${pid}` : ''}/agents/${name}`

  const harness = step.profile === 'codex' || step.model.startsWith('gpt-') ? 'codex' : 'claude'
  const planned = req.pipeline.steps.slice(0, req.pipeline.steps.indexOf(step)).some((x) => x.type === 'plan')
  const asks = step.asks || agent.asks
  const mayAsk = asks === 'once' || (asks === 'unless_planned' && !planned)
  // a component on its own page has no pipeline around it: everything it receives is shown
  const keeps = (x: PipelineStep) => (agents.find((a) => a.name === (x.component || componentFor(x.type)))?.files ?? 'keep') === 'keep'
  const left = whatIsLeft(req.pipeline, step, keeps, !!req.draft)
  const parts = buildParts(s, step, agent, project, link, mayAsk, harness === 'codex' ? [] : helperLines(step, agents), left)
  const { model, effort } = stepModel(step, agent, harness, MODELS)
  const bytes = parts.reduce((n, p) => n + new TextEncoder().encode(p.text).length, 0)
  return { status: 200, body: { parts, bytes, model, effort } satisfies PromptPreview }
}

function helperLines(step: PipelineStep, agents: ReturnType<MockServer['agents']['resolve']>): string[] {
  if (step.subagents.length === 0) return []
  // a helper the project added is there for every step that has helpers
  const added = agents.filter((a) => a.kind === 'helper' && a.source === 'project' && a.replaces === '').map((a) => a.name)
  return agents.filter((a) => a.kind === 'helper' && a.enabled && (step.subagents.includes(a.name) || added.includes(a.name))).map((a) => `- ${a.name}: ${a.description}`)
}

/** What the steps before leave for this one. `whole` = everything, for a component without a pipeline. */
interface Left {
  plan: boolean
  checks: boolean
  changes: boolean
  reports: { name: string; text: string }[]
  /** no agent step comes after this one */
  lastAgent: boolean
}
function whatIsLeft(spec: Spec, step: PipelineStep, keeps: (x: PipelineStep) => boolean, whole: boolean): Left {
  const i = spec.steps.indexOf(step)
  const before = spec.steps.slice(0, i)
  const reports = before.filter((x) => x.type === 'agent').map((x) => ({ name: x.name, text: `(the report of ${x.name})` }))
  if (whole && reports.length === 0) reports.push({ name: 'Code', text: '(the report of the step before)' })
  return {
    plan: whole || before.some((x) => x.type === 'plan'),
    checks: whole || before.some((x) => x.type === 'check'),
    changes: whole || before.some((x) => x.type === 'agent' && keeps(x)),
    reports,
    lastAgent: step.type === 'agent' && !spec.steps.slice(i + 1).some((x) => x.type === 'agent'),
  }
}

function buildParts(s: MockServer, step: PipelineStep, agent: FullAgent, project: Project | null, link: string, mayAsk: boolean, helpers: string[], left: Left): PromptPart[] {
  const out: PromptPart[] = []
  const gets = (k: FullAgent['receives'][number]) => agent.receives.includes(k)
  const add = (source: PromptSource, title: string, text: string, to = '') => out.push({ source, title, text, link: to, fixed: to === '' && source === 'farm' })
  const shared = (key: string, end = '\n\n', fill?: [string, string], before = '', source: PromptSource = 'farm') => {
    const text = s.texts.get(key)
    if (text) add(source, TEXTS.find((t) => t.key === key)!.title, `${before}${fill ? text.replaceAll(fill[0], fill[1]) : text}${end}`, `/agents/texts#${key}`)
  }
  const tab = (t: string) => (project ? `/projects/${project.id}/${t}` : '')
  const reviewer = step.type === 'reviewer'
  const check = step.type === 'check'

  if (gets('rules') && project?.instructions.trim()) add('rules', 'Project instructions', `# Project instructions\n\n${project.instructions.trim()}\n\n`, tab('memory'))
  shared('start')
  add('task', 'The task', '# Task\n\n(the task you write)\n\n')
  if (gets('memory')) {
    shared('memory', '\n\n', undefined, '# What the farm remembers\n\n')
    add('memory', 'Notes', '- (the notes that fit this task are listed here)\n\n', tab('memory'))
  }
  if (step.skills.length) shared('skills-required', '\n\n', ['{skills}', step.skills.map((n) => `/farm/in/skills/${n}/SKILL.md`).join(', ')], '', 'skills')
  const offered = (project?.skills ?? []).filter((k) => k.offer && !step.skills.includes(k.name))
  if (offered.length) shared('skills-offered', '\n\n', ['{skills}', offered.map((k) => `- /farm/in/skills/${k.name}/SKILL.md: ${k.description}`).join('\n')], '', 'skills')
  const lines = step.type === 'agent' || check ? s.services.promptLines(project?.id ?? 0) : []
  if (lines.length) shared('services', '\n\n', ['{services}', lines.join('\n')], '', 'farm')
  if (step.prompt.trim()) {
    const title = check ? 'What to test' : reviewer ? 'Extra instructions for this review' : 'Extra instructions for this step'
    add('step', title, `# ${title}\n\n${step.prompt.trim()}\n\n`, '/pipelines')
  }

  const plan = () => gets('plan') && left.plan && add('task', 'The plan', '# The plan\n\n(the plan)\n\n')
  const checks = () => gets('checks') && left.checks && add('task', 'Check results', '# Check results\n\n- (the results of the checks)\n\n')
  const reports = () => {
    if (!gets('reports') || left.reports.length === 0) return
    const one = reviewer && left.reports.length === 1
    shared('reports-note', '\n\n', undefined, one ? "# The author's report\n\n" : '# Reports of earlier steps\n\n')
    if (one) add('task', "The author's report", `${left.reports[0]!.text}\n\n`)
    else add('task', 'Reports of earlier steps', left.reports.map((r) => `## ${r.name}\n\n${r.text}\n\n`).join(''))
  }
  const changes = () => {
    if (!gets('diff')) return
    if (left.changes) add('task', 'The changes', '# The changes\n\n```diff\n(the changes)\n```\n\n')
    else if (reviewer) add('task', 'The changes', '# The changes\n\nThere are no file changes. Review the report.\n\n')
  }
  const files = () => gets('diff') && left.changes && add('task', 'Changed files', '# Changed files\n\n- (the files the steps before changed)\n\n')
  const data = () => {
    const order = { agent: [plan, reports, checks, changes], plan: [reports, plan, checks, changes], check: [files, plan, reports, checks], reviewer: [plan, checks, reports, changes] }
    for (const part of order[step.type as keyof typeof order]) part()
  }

  if (!reviewer) data()
  add('role', agent.title, `# ${step.type === 'plan' ? 'How to plan' : step.type === 'agent' ? 'How to work' : 'Your job'}\n\n${agent.instructions.trim()}${check ? '\n\n' : '\n'}`, link)
  const keys = [`files-${agent.files}`]
  if (step.type === 'plan') keys.push(mayAsk ? 'ask-plan' : 'cannot-ask')
  if (step.type === 'agent') keys.push(mayAsk ? 'ask' : 'cannot-ask')
  if (check) {
    keys.push('test-rules')
    if (step.run.trim()) keys.push('test-script')
    if (step.needs.includes('browser')) keys.push('test-browser')
  }
  keys.forEach((key, i) => shared(key, i === keys.length - 1 ? '\n\n' : '\n', undefined, check && i === 0 ? '# Rules of the test\n\n' : ''))
  if (helpers.length) shared('helpers', '\n\n', ['{helpers}', helpers.join('\n')])
  if (reviewer) data()
  shared(step.type === 'plan' ? 'finish-plan' : reviewer ? 'verdict-review' : check ? 'verdict-test' : agent.files === 'keep' ? 'finish' : 'finish-text', '\n')
  if (left.lastAgent && project?.suggest_facts) {
    if (project.facts_instructions) add('farm', TEXTS.find((t) => t.key === 'facts')!.title, `\n# Notes for later tasks\n\n${project.facts_instructions}\n`, tab('memory'))
    else shared('facts', '\n', undefined, '\n# Notes for later tasks\n\n')
    shared('facts-format', '\n')
  }
  return out
}
