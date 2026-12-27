import { useState } from 'react'
import { Link } from 'react-router'
import { errorText } from '../api/client'
import { useProjectServices, useServiceMutations, useServicePresets, useSetWorkerServices, useWorkerServices } from '../api/hooks'
import type { ProjectRef, Service, ServiceInput, ServicePreset, WorkerServiceChoice } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog, Notice } from '../ui'
import { ago } from '../lib/format'
import { ServiceForm, kindLabel, type FormTarget } from './ServiceForm'

/** One line about a service: what it is and which variables a step gets. */
function what(s: { type: string; kind: string }): string {
  return s.type === 'started' ? (s.kind && s.kind !== 'compose' ? `Started for each step, ${kindLabel(s.kind)}` : 'Started for each step, your Compose') : `Existing service, ${kindLabel(s.kind)}`
}

function variables(s: Service): string {
  if (s.type === 'started') return ''
  return s.fields.map((f) => (f.secret ? `${f.env} (secret)` : f.env)).join(', ')
}

function ServiceRow({ s, onChange, onRemove, children }: { s: Service; onChange: () => void; onRemove: () => void; children?: React.ReactNode }) {
  const vars = variables(s)
  return (
    <li className="repo-item">
      <div className="repo-item-head">
        <div>
          <code className="strong">{s.name}</code>
          <span className="sub">{what(s)}</span>
          {vars && <span className="sub mono">{vars}</span>}
          {s.note && <span className="sub">{s.note}</span>}
          <span className="sub">Saved {ago(s.updated_at)}</span>
          {children}
        </div>
        <span className="row-gap">
          <Button small aria-label={`Change ${s.name}`} onClick={onChange}>
            Change
          </Button>
          <Button small variant="danger-text" aria-label={`Remove ${s.name}`} onClick={onRemove}>
            Remove
          </Button>
        </span>
      </div>
    </li>
  )
}

function usedBy(p: ProjectRef[]): React.ReactNode {
  if (p.length === 0) return <span className="sub">Not used yet. Switch it on in a project's settings.</span>
  return (
    <span className="sub">
      Used by{' '}
      {p.map((x, i) => (
        <span key={x.id}>
          {i > 0 && ', '}
          <Link to={`/projects/${x.id}/settings`}>{x.name}</Link>
        </span>
      ))}
    </span>
  )
}

/** The buttons that start adding: an existing service, a preset, or your own Compose. */
function AddMenu({ presets, onPick }: { presets: ServicePreset[]; onPick: (t: FormTarget) => void }) {
  return (
    <div className="row-gap add-menu" role="group" aria-label="Add a service">
      <Button small onClick={() => onPick({ type: 'external' })}>
        Existing service
      </Button>
      {presets.map((p) => (
        <Button key={p.id} small onClick={() => onPick({ type: 'started', preset: { id: p.id, name: p.name, compose: p.compose } })}>
          {p.title}
        </Button>
      ))}
      <Button small onClick={() => onPick({ type: 'started', preset: { id: 'compose', name: '', compose: '' } })}>
        Your own Compose
      </Button>
    </div>
  )
}

/** From your workers: a switch for each name that a worker of the project has. */
function FromWorkers({ projectId, choices }: { projectId: number; choices: WorkerServiceChoice[] }) {
  const set = useSetWorkerServices(projectId)
  if (choices.length === 0) return null
  const on = choices.filter((c) => c.on).map((c) => c.name)
  return (
    <div className="stack">
      <h3 className="subhead">From your workers</h3>
      <ul className="repo-list">
        {choices.map((c) => (
          <li key={c.name} className="repo-item">
            <label className="check-row">
              <input
                type="checkbox"
                role="switch"
                aria-label={`Use ${c.name}`}
                checked={c.on}
                onChange={(e) => set.mutate(e.target.checked ? [...on, c.name] : on.filter((n) => n !== c.name))}
              />
              <span>
                <code className="strong">{c.name}</code>
                <span className="sub">
                  {what(c)}. On {c.workers.map((w) => w.name).join(', ')}
                </span>
                {c.note && <span className="sub">{c.note}</span>}
              </span>
            </label>
          </li>
        ))}
      </ul>
      {set.isError && (
        <Notice tone="error" role="alert">
          {errorText(set.error)}
        </Notice>
      )}
    </div>
  )
}

/** The Services card of a project (Settings) or of a worker. */
export function ServicesCard({ owner, id }: { owner: 'projects' | 'workers'; id: number }) {
  const project = owner === 'projects'
  const pq = useProjectServices(project ? id : 0)
  const wq = useWorkerServices(project ? 0 : id)
  const presets = useServicePresets()
  const m = useServiceMutations(owner, id)
  const [form, setForm] = useState<FormTarget | null>(null)
  const [remove, setRemove] = useState<Service | null>(null)
  const close = () => {
    setForm(null)
    m.create.reset()
    m.update.reset()
  }
  const save = (input: ServiceInput) => {
    const done = { onSuccess: close }
    if (form?.service) m.update.mutate({ sid: form.service.id, input }, done)
    else m.create.mutate(input, done)
  }
  const body = (own: Service[], extra: React.ReactNode) => (
    <>
      {own.length === 0 ? <p className="muted">{project ? 'No services of this project yet.' : 'No services on this worker yet.'}</p> : (
        <ul className="repo-list">
          {own.map((s) => (
            <ServiceRow key={s.id} s={s} onChange={() => setForm({ type: s.type, service: s })} onRemove={() => setRemove(s)}>
              {!project && usedBy(s.used_by)}
            </ServiceRow>
          ))}
        </ul>
      )}
      <AddMenu presets={presets.data ?? []} onPick={setForm} />
      {extra}
    </>
  )
  return (
    <Card>
      <CardHeader title="Services" help={project ? 'project.services' : 'worker.services'} />
      <div className="card-body stack">
        <p className="muted">Databases and other services your agents may use.</p>
        {project ? (
          <Async query={pq} loading="Loading the services...">
            {(d) => (
              <>
                {d.problems.map((p) => (
                  <Notice key={p} tone="warning" role="status">
                    {p}
                  </Notice>
                ))}
                {body(d.own, <FromWorkers projectId={id} choices={d.from_workers} />)}
              </>
            )}
          </Async>
        ) : (
          <Async query={wq} loading="Loading the services...">
            {(list) => body(list, null)}
          </Async>
        )}
      </div>
      {form && <ServiceForm target={form} owner={owner} ownerId={id} busy={m.create.isPending || m.update.isPending} error={m.create.error ?? m.update.error} onSave={save} onClose={close} />}
      {remove && (
        <ConfirmDialog
          title={`Remove ${remove.name}?`}
          body={
            !project && remove.used_by.length > 0
              ? `Projects that use it: ${remove.used_by.map((p) => p.name).join(', ')}. Their tasks will wait until it is back.`
              : 'Steps that use it will run without it. This cannot be undone.'
          }
          confirmLabel="Remove service"
          busy={m.remove.isPending}
          error={m.remove.error}
          onClose={() => setRemove(null)}
          onConfirm={() => m.remove.mutate(remove.id, { onSuccess: () => setRemove(null) })}
        />
      )}
    </Card>
  )
}
