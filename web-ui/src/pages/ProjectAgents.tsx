import { useEffect, useRef, useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { ApiError, errorText } from '../api/client'
import { useAgentMutations, useAgents, usePipelines, useProject } from '../api/hooks'
import { componentFor } from '../api/models'
import { COMPONENT_NAMES, LIMITS, RESERVED_AGENT_NAMES, type Agent, type AgentField, type AgentInput, type Pipeline } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog, Dialog, Empty, Field, HelpTip, LinkButton, Notice } from '../ui'
import { useStepInfo } from '../lib/stepInfo'
import { AgentEditor } from '../components/AgentEditor'
import { useUnsaved } from './Project'

const FIELD_LABEL: Record<AgentField, string> = {
  title: 'title',
  description: 'description',
  model: 'Claude model',
  effort: 'Claude effort',
  codex_model: 'Codex model',
  codex_effort: 'Codex effort',
  tools: 'tools',
  files: 'files',
  receives: 'what it receives',
  asks: 'questions',
  instructions: 'instructions',
}

/** What this project does with an agent, in words. */
export function projectState(a: Pick<Agent, 'source' | 'replaces' | 'changed' | 'enabled'>): string {
  const own = a.source !== 'project' ? 'Same as the farm' : a.replaces === '' ? 'Added in this project' : `Changed for this project${a.changed.length ? `: ${a.changed.map((f) => FIELD_LABEL[f] ?? f).join(', ')}` : ''}`
  if (a.enabled) return own
  return a.source === 'project' ? `Off in this project. ${own}` : 'Off in this project'
}

/** Whether a step of the pipeline is run by this component. A script check runs no agent. */
export function runsComponent(p: Pick<Pipeline, 'spec'>, name: string): boolean {
  return p.spec.steps.some((s) => (s.type !== 'check' || s.prompt.trim() !== '') && (s.component || componentFor(s.type)) === name)
}

const NAME_RE = /^[a-z][a-z0-9-]{0,63}$/

/** A helper of this project only. The rest of its settings are on its own page, which opens after this. */
function NewHelper({ projectId, taken, onClose }: { projectId: number; taken: string[]; onClose: () => void }) {
  const nav = useNavigate()
  const m = useAgentMutations(projectId)
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [instructions, setInstructions] = useState('')
  useUnsaved('new-helper', name !== '' || description !== '' || instructions !== '')
  const fields = m.put.error instanceof ApiError ? m.put.error.fields : {}
  const bad = name === '' ? undefined
    : !NAME_RE.test(name) ? 'Use lowercase letters, digits and "-", starting with a letter.'
    : ([...COMPONENT_NAMES, ...RESERVED_AGENT_NAMES] as string[]).includes(name) ? 'This name is used by the farm. Choose another one.'
    : taken.includes(name) ? 'There is an agent with this name. Choose another one.'
    : undefined
  const long = instructions.length > LIMITS.agentInstructions
  // its page opens with what was sent, so nothing can be typed from then on
  const sent = m.put.isPending || m.put.isSuccess
  const ready = name !== '' && !bad && description.trim() !== '' && instructions.trim() !== '' && !long
  function save() {
    if (!ready) return
    const input: AgentInput = {
      title: '', kind: 'helper', step_type: '', description: description.trim(), model: '', effort: '', codex_model: '', codex_effort: '', tools: [], files: '', receives: null, asks: '', instructions,
    }
    m.put.mutate({ name, input }, { onSuccess: (a) => nav(`/projects/${projectId}/agents/${a.name}`) })
  }
  return (
    <Dialog title="New helper for this project" onClose={onClose}>
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault()
          save()
        }}
      >
        <Field label="Name" htmlFor="helper-name" error={bad ?? fields.name}>
          <input id="helper-name" className="mono" spellCheck={false} placeholder="db-expert" disabled={sent} value={name} onChange={(e) => setName(e.target.value.trim())} />
        </Field>
        <Field label="When to call it" htmlFor="helper-description" error={fields.description}>
          <input id="helper-description" placeholder="Questions about the schema and slow queries." maxLength={LIMITS.agentDescription} disabled={sent} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <Field label="Instructions" htmlFor="helper-instructions" error={long ? 'At most 16 KB.' : fields.instructions}>
          <textarea id="helper-instructions" rows={6} disabled={sent} value={instructions} onChange={(e) => setInstructions(e.target.value)} />
        </Field>
        {m.put.isError && Object.keys(fields).length === 0 && <Notice tone="error" role="alert">{errorText(m.put.error)}</Notice>}
        <div className="row-end">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" busy={m.put.isPending} disabled={!ready}>
            Add helper
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

/** `asks`: the question before it is switched off, null = none. `onDeleted`: its row goes, so the focus needs another place. */
function Row({ a, projectId, model, asks, onDeleted }: { a: Agent; projectId: number; model: string; asks: string | null; onDeleted: () => void }) {
  const m = useAgentMutations(projectId)
  const [confirm, setConfirm] = useState<'off' | 'remove' | null>(null)
  /** what was asked: the pipelines may load while the question is open */
  const [asked, setAsked] = useState('')
  const edit = useRef<HTMLAnchorElement>(null)
  const removed = useRef<(() => void) | null>(null)
  // the closed dialog has given the focus back to a button that goes away
  useEffect(() => {
    if (confirm !== null || !removed.current) return
    removed.current()
    removed.current = null
  }, [confirm])
  const added = a.source === 'project' && a.replaces === ''
  const close = () => {
    setConfirm(null)
    m.remove.reset()
    m.setEnabled.reset()
  }
  const turn = (enabled: boolean) => m.setEnabled.mutate({ name: a.name, enabled }, { onSuccess: () => setConfirm(null) })
  return (
    <tr className={a.enabled ? undefined : 'is-off'}>
      <td className="cell-switch">
        <input
          type="checkbox"
          role="switch"
          className="switch"
          aria-label={`Use ${a.title} in this project`}
          checked={a.enabled}
          disabled={m.setEnabled.isPending}
          onChange={(e) => {
            if (e.target.checked || !asks) return turn(e.target.checked)
            setAsked(asks)
            setConfirm('off')
          }}
        />
      </td>
      <td className="cell-agent">
        <span className="strong">{a.title}</span>
        {a.description && <span className="sub">{a.description}</span>}
        {m.setEnabled.isError && confirm === null && (
          <span className="field-error" role="alert">
            {errorText(m.setEnabled.error)}
          </span>
        )}
      </td>
      <td data-label="State">{projectState(a)}</td>
      <td data-label="Model">{model}</td>
      <td className="cell-action">
        <span className="row-gap">
          {a.source === 'project' && (
            <Button small variant="danger-text" aria-label={`${added ? 'Delete' : 'Reset'} ${a.title}`} onClick={() => setConfirm('remove')}>
              {added ? 'Delete' : 'Reset'}
            </Button>
          )}
          <LinkButton ref={edit} small to={`/projects/${projectId}/agents/${a.name}`} aria-label={`Edit ${a.title}`}>
            Edit
          </LinkButton>
        </span>
        {confirm === 'off' && (
          <ConfirmDialog
            title={`Switch off ${a.title}?`}
            body={asks ?? asked}
            confirmLabel="Switch off"
            busy={m.setEnabled.isPending}
            error={m.setEnabled.error}
            onClose={close}
            onConfirm={() => turn(false)}
          />
        )}
        {confirm === 'remove' && (
          <ConfirmDialog
            title={added ? `Delete ${a.title}?` : `Reset ${a.title}?`}
            body={added ? 'It is deleted in this project.' : 'This project uses the version of the farm again. Your changes for this project are lost.'}
            confirmLabel={added ? 'Delete' : 'Reset'}
            busy={m.remove.isPending}
            error={m.remove.error}
            onClose={close}
            onConfirm={() =>
              m.remove.mutate(a.name, {
                onSuccess: () => {
                  removed.current = added ? onDeleted : () => edit.current?.focus()
                  setConfirm(null)
                },
              })
            }
          />
        )}
      </td>
    </tr>
  )
}

function Agents({ projectId }: { projectId: number }) {
  const agents = useAgents(projectId)
  const project = useProject(projectId)
  const pipelines = usePipelines()
  const info = useStepInfo(projectId)
  const [adding, setAdding] = useState(false)
  const newHelper = useRef<HTMLButtonElement>(null)
  const used = pipelines.data?.find((p) => p.id === project.data?.default_pipeline_id)
  /** Switching off a component that new tasks need asks first; also while it is not known whether they do. */
  function question(a: Agent): string | null {
    if (a.kind !== 'component') return null
    const who = !pipelines.data || !project.data ? 'The default pipeline may use' : used && runsComponent(used, a.name) ? `${used.name} uses` : ''
    return who ? `${who} ${a.title}. New tasks with it are refused in this project until you switch it on or choose another component.` : null
  }
  const table = (list: Agent[], label: string) => (
    <div className="table-scroll">
      <table className="table project-agents" aria-label={label}>
        <thead>
          <tr>
            <th>Use</th>
            <th>Agent</th>
            <th>State</th>
            <th>Model</th>
            <th>
              <span className="visually-hidden">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {list.map((a) => (
            <Row
              key={a.name}
              a={a}
              projectId={projectId}
              model={info.agent(a)}
              asks={question(a)}
              onDeleted={() => newHelper.current?.focus()}
            />
          ))}
        </tbody>
      </table>
    </div>
  )
  return (
    <div className="stack-cards">
      <div className="title-row">
        <p>Change an agent for this project only, or switch it off here.</p>
        <HelpTip id="project.agents" />
      </div>
      <Async query={agents} loading="Loading the agents...">
        {(list) => {
          const helpers = list.filter((a) => a.kind === 'helper')
          return (
            <>
              <Card>
                <CardHeader title="Components" />
                {table(list.filter((a) => a.kind === 'component'), 'Components')}
              </Card>
              <Card>
                <CardHeader title="Helpers">
                  <Button ref={newHelper} small onClick={() => setAdding(true)}>
                    New helper
                  </Button>
                </CardHeader>
                {helpers.length === 0 ? <Empty title="No helpers yet" /> : table(helpers, 'Helpers')}
              </Card>
              {adding && <NewHelper projectId={projectId} taken={list.map((a) => a.name)} onClose={() => setAdding(false)} />}
            </>
          )
        }}
      </Async>
    </div>
  )
}

/** `/projects/:id/agents`: the agents as this project uses them, each with a switch. */
export function ProjectAgentsPage() {
  const id = Number(useParams().id)
  if (!Number.isFinite(id)) return <Empty title="This project does not exist" />
  return <Agents projectId={id} />
}

/** `/projects/:id/agents/:name`: the same editor as on the Agents page; the first save makes the project's version. */
export function ProjectAgentPage() {
  const { id, name = '' } = useParams()
  return <AgentEditor name={name} projectId={Number(id)} />
}
