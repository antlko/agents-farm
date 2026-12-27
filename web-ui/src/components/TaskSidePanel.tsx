import { Link } from 'react-router'
import { AlertTriangle } from 'lucide-react'
import { useAgents } from '../api/hooks'
import { componentOf } from '../api/models'
import type { Agent, PipelineStep, PreviewResponse, Project } from '../api/types'
import { Button, Card, Dot, Notice } from '../ui'
import { eligibilityTone, sidePanel } from '../lib/sidepanel'
import { stepName } from '../lib/pipelineEdit'
import { useConnectWorker } from '../app/ConnectWorker'

interface Props {
  description: string
  hasRepo: boolean
  hasPipeline: boolean
  preview: PreviewResponse | undefined
  loading: boolean
  failed: boolean
  /** why the check failed, when it is not the pipeline's fault */
  failure?: string
  /** rules the pipeline breaks */
  problems: number
  project: Project
  steps: PipelineStep[]
  workersConnected: number
  /** the chosen repository is not on GitHub: the task ends with a pushed branch, not a pull request */
  pushOnly?: boolean
  submitting: boolean
  error: string | null
  onSubmit: () => void
}

const USUAL_FILES: Record<string, string> = { plan: 'read', agent: 'keep', reviewer: 'read', check: 'scratch' }
/** What the step may do with files: its component's setting, else the usual one of its type. */
const filesOf = (s: PipelineStep, agents: Agent[]): string => componentOf(s, agents)?.files || USUAL_FILES[s.type] || ''

/** Whether a plan or agent step may stop with a question: its own setting, else its component's. */
const mayAsk = (s: PipelineStep, agents: Agent[]): boolean => (s.type === 'plan' || s.type === 'agent') && (s.asks || componentOf(s, agents)?.asks || 'never') !== 'never'

/** What you do in this task and what is pushed. The two amber texts follow the server's warnings. */
export function yourPart(steps: PipelineStep[], preview: PreviewResponse | undefined, agents: Agent[], pushOnly: boolean): { text: string; warn: boolean } | null {
  const pr = steps.findIndex((s) => s.type === 'pull_request')
  const has = (code: string) => preview?.warnings.some((w) => w.code === code)
  if (pr < 0 || has('nothing_to_push')) return { text: 'Nothing is pushed. You get the report and, if files changed, a patch.', warn: false }
  if (!preview) return null
  if (has('push_without_approval')) return { text: 'This pipeline pushes a branch without asking you.', warn: true }
  if (has('push_after_approval')) {
    const approval = steps.slice(0, pr).map((s) => s.type).lastIndexOf('approval')
    const names = steps.slice(approval + 1, pr).filter((s) => s.type === 'agent' && filesOf(s, agents) === 'keep').map(stepName)
    const list = names.length > 1 ? `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}` : (names[0] ?? 'the last step')
    return { text: `You approve before ${list} ${names.length > 1 ? 'run' : 'runs'}. What ${names.length > 1 ? 'they change' : `${list} changes`} is pushed without asking you again.`, warn: true }
  }
  return { text: `${pushOnly ? 'You approve the changes before the branch is pushed. Nothing is pushed to your base branch.' : 'You approve the changes before a pull request is created.'}${steps.some((s) => mayAsk(s, agents)) ? ' An agent can also stop and ask you something.' : ''}`, warn: false }
}

export function TaskSidePanel(p: Props) {
  const connect = useConnectWorker()
  const sp = sidePanel(p)
  const agents = useAgents(p.project.id).data ?? []
  // a step that may change files runs the setup script, so it gets the script's secrets too
  const granted = p.steps
    .map((s) => ({ step: s, names: [...new Set([...s.secrets, ...(['keep', 'scratch'].includes(filesOf(s, agents)) ? p.project.setup_secrets : [])])] }))
    .filter((g) => g.names.length > 0)
  const part = p.hasPipeline ? yourPart(p.steps, p.preview, agents, !!p.pushOnly) : null
  return (
    <aside className="side-panel" aria-label="Task summary">
      <Card className="side-card">
        <div className="side-status" role="status">
          <Dot tone={sp.tone} />
          <div>
            <p className="side-title">{sp.title}</p>
            <p className="muted">{sp.text}</p>
          </div>
        </div>
        {p.error && <Notice tone="error" role="alert">{p.error}</Notice>}
        <Button variant="primary" className="btn-block" busy={p.submitting} disabled={sp.needsInput} onClick={p.onSubmit}>
          {sp.button}
        </Button>
        <Link to="/" className="side-link">
          Cancel
        </Link>
      </Card>

      <Card className="side-card">
        <h3>Workers for the first step</h3>
        <p className="muted">{p.project.all_workers ? `${p.project.name} uses all workers` : `${p.project.name} uses ${p.project.worker_ids.length} selected ${p.project.worker_ids.length === 1 ? 'worker' : 'workers'}`}</p>
        {p.workersConnected === 0 ? (
          <div className="stack">
            <p>No worker is connected, so the task would wait.</p>
            <Button onClick={connect}>Connect worker</Button>
          </div>
        ) : p.preview && p.preview.workers.length > 0 ? (
          <ul className="worker-fit">
            {p.preview.workers.map((w) => (
              <li key={w.id}>
                <span>{w.name}</span>
                <span className="fit-text">
                  <Dot tone={eligibilityTone(w.code)} />
                  {w.text}
                </span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="muted">{p.preview ? 'No worker is allowed to run this project. Pick workers in the project settings.' : !p.hasPipeline ? 'Choose a pipeline to see which workers can take the first step.' : !p.hasRepo ? 'Choose a repository to see which workers can take the first step.' : p.problems > 0 ? 'Fix the pipeline to see which workers can take it.' : p.failed ? p.failure || 'Could not check the workers.' : 'Checking...'}</p>
        )}
      </Card>

      {granted.length > 0 && (
        <Card className="side-card">
          <h3>Secrets</h3>
          <ul className="plain">
            {granted.map((g) => (
              <li key={g.step.id}>
                {stepName(g.step)} gets {g.names.join(', ')}
              </li>
            ))}
          </ul>
        </Card>
      )}

      {part && (
        <Card className="side-card">
          <h3>Your part</h3>
          {part.warn ? (
            <p className="field-warning">
              <AlertTriangle size={14} aria-hidden="true" />
              <span>{part.text}</span>
            </p>
          ) : (
            <p className="muted">{part.text}</p>
          )}
        </Card>
      )}
    </aside>
  )
}
