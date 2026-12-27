import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router'
import { defaultModel, harnessOfProfile } from '../api/models'
import { useStartAction, useWorkers } from '../api/hooks'
import { ApiError, errorText } from '../api/client'
import { LIMITS, type Effort, type Project, type ProjectAction, type Worker } from '../api/types'
import { Button, Dialog, Field, Notice, type HelpId } from '../ui'
import { harnessLabel, profileLabels, workerStatus } from '../lib/status'
import { ModelPicker } from './ModelPicker'

/** The "?" of a function on the project page; a function without an entry has none. */
export const ACTION_HELP: Partial<Record<string, HelpId>> = { setup: 'project.setup', analyse: 'project.analyse' }

/** What stays in the project's memory when the function has run. */
const STAYS: Partial<Record<string, string>> = {
  setup: "What you approve becomes the project's rules, skills, helpers or setup script. A short summary of the run appears under Memory, Finished tasks. Agents do not receive the summary.",
  analyse: 'The report stays with its task. A short summary appears under Memory, Finished tasks. Agents do not receive either. To keep a finding for them, add it as a note on the Memory tab.',
}

/** Whether a worker can take the function now: the words of the list, and the reason when it cannot. */
export function workerFit(w: Worker, profile: string, harness: string): { label: string; reason: string } {
  const program = harnessLabel(harness || profile).replace(/ Code$/, '')
  if (w.status === 'offline') return { label: `${w.name}, offline`, reason: `${w.name} is offline. The task waits until it is back.` }
  const p = w.profiles.find((x) => x.name === profile)
  if (!p) return { label: `${w.name} has no ${program}`, reason: `${w.name} has no ${program}. The task waits until it is set up there.` }
  // only a worker of revision 2 lacks project functions, and its note says so
  if (w.update_required || (w.outdated && /project functions/.test(w.outdated_text))) return { label: `${w.name}, needs an update`, reason: `${w.name} needs an update before it can run this. The task waits until then.` }
  if (w.status === 'paused') return { label: `${w.name}, paused`, reason: `${w.name} is paused. The task waits until you resume it.` }
  if (w.status === 'needs_attention') return { label: `${w.name}, needs attention`, reason: `${w.name} takes no tasks now: ${w.status_text || 'it has a problem'}. The task waits until this is fixed.` }
  if (p.status === 'sign_in_required') return { label: `${w.name}, signed out of ${program}`, reason: `${w.name} is signed out of ${program}. The task waits until you sign in there.` }
  if (p.status === 'unreachable') return { label: `${w.name}, local model offline`, reason: `The local model of ${w.name} is offline: the model machine does not answer. The task waits until it does.` }
  if (p.status === 'model_missing') return { label: `${w.name}, local model offline`, reason: `The local model of ${w.name} is offline: it is not loaded on the model machine. The task waits until it is loaded.` }
  if (p.status === 'limit_reached') return { label: `${w.name}, ${program} limit reached`, reason: `The ${program} limit on ${w.name} is reached. The task waits until it resets.` }
  if (w.slots_used >= w.slots_total) return { label: `${w.name}, busy`, reason: `${w.name} is busy. The task waits for a free slot.` }
  return { label: `${w.name}, ${workerStatus(w.status).label === 'Idle' ? 'idle' : 'has a free slot'}`, reason: '' }
}

/**
 * Starts a project function as a task: repository (only when there are several), worker, program,
 * model and effort, notes, and what stays in the memory. The task page opens when it starts.
 */
export function ActionDialog({ project, action, onClose }: { project: Project; action: ProjectAction; onClose: () => void }) {
  const nav = useNavigate()
  const workers = useWorkers()
  const start = useStartAction(project.id)
  const allowed = useMemo(() => (workers.data ?? []).filter((w) => project.all_workers || project.worker_ids.includes(w.id)), [workers.data, project])
  const profiles = useMemo(() => {
    const names = new Set<string>()
    for (const w of allowed) for (const p of w.profiles) names.add(p.name)
    return names.size ? [...names] : ['claude', 'codex']
  }, [allowed])
  const [repoId, setRepoId] = useState(project.repositories[0]?.id ?? 0)
  const [workerId, setWorkerId] = useState<number | null>(null)
  const [profile, setProfile] = useState('')
  const [model, setModel] = useState<{ model: string; effort: Effort | '' }>({ model: '', effort: '' })
  const [notes, setNotes] = useState('')
  const chosen = profile || profiles[0] || 'claude'
  const harness = harnessOfProfile(chosen, workers.data ?? [])
  const labels = profileLabels(profiles, (p) => harnessOfProfile(p, workers.data ?? []))
  const noRepo = project.repositories.length === 0
  const tooLong = notes.length > LIMITS.actionNotes
  const worker = allowed.find((w) => w.id === workerId)
  const fields = start.error instanceof ApiError ? start.error.fields : {}

  function submit() {
    if (noRepo || tooLong) return
    start.mutate(
      { action: action.id, input: { repository_id: repoId, worker_id: workerId, profile: chosen, model: model.model, effort: model.effort, notes: notes.trim() } },
      { onSuccess: (t) => nav(`/tasks/${t.id}`) },
    )
  }

  return (
    <Dialog title={action.title} onClose={onClose}>
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        {noRepo && (
          <Notice tone="warning" title="This project has no repository">
            Add one in the project settings, then start again.
          </Notice>
        )}
        {project.repositories.length > 1 && (
          <Field label="Repository" htmlFor="action-repo" error={fields.repository_id}>
            <select id="action-repo" value={repoId} onChange={(e) => setRepoId(Number(e.target.value))}>
              {project.repositories.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Worker" htmlFor="action-worker" help="project.function_worker" warning={worker && workerFit(worker, chosen, harness).reason} error={fields.worker_id}>
          <select
            id="action-worker"
            value={workerId ?? ''}
            onChange={(e) => {
              if (start.isError) start.reset()
              setWorkerId(e.target.value ? Number(e.target.value) : null)
            }}
          >
            <option value="">Any free worker</option>
            {allowed.map((w) => (
              <option key={w.id} value={w.id}>
                {workerFit(w, chosen, harness).label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Runs with" help="step.profile" htmlFor="action-profile">
          <select
            id="action-profile"
            value={chosen}
            onChange={(e) => {
              setProfile(e.target.value)
              setModel({ model: '', effort: '' })
            }}
          >
            {profiles.map((p, i) => (
              <option key={p} value={p}>
                {labels[i]}
              </option>
            ))}
          </select>
        </Field>
        <ModelPicker
          idPrefix="action"
          harness={harness}
          value={model}
          base={defaultModel(harness)}
          baseTitle=""
          onChange={setModel}
        />
        <Field label="Anything to add? (optional)" htmlFor="action-notes" error={tooLong ? `Use at most ${LIMITS.actionNotes} characters.` : undefined}>
          <textarea id="action-notes" rows={3} value={notes} onChange={(e) => setNotes(e.target.value)} placeholder="For example: Look at the payments code first." />
        </Field>
        {STAYS[action.id] && (
          <div>
            <h3>What stays in memory</h3>
            <p className="muted">{STAYS[action.id]}</p>
          </div>
        )}
        <p className="muted">Runs as a task on a worker and uses your agent's tokens.</p>
        {start.isError && !fields.worker_id && !fields.repository_id && <Notice tone="error" role="alert">{errorText(start.error)}</Notice>}
        <div className="row-end">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" busy={start.isPending} disabled={noRepo || tooLong}>
            Start
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
