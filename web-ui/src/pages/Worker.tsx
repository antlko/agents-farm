import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ArrowLeft } from 'lucide-react'
import { ApiError, errorText } from '../api/client'
import { useWorker, useWorkerMutations } from '../api/hooks'
import type { Worker } from '../api/types'
import { Button, Card, CardHeader, ConfirmDialog, CopyCommand, Empty, ErrorState, FixHint, HelpTip, LinkButton, Loading, Notice, Pips, StatusMarker } from '../ui'
import { ago, duration, megabytes, memoryLine, relativeTime } from '../lib/format'
import { harnessLabel, profileCell, workerStatus } from '../lib/status'
import { useNow } from '../lib/useNow'
import { LimitsCell } from '../components/LimitsCell'
import { LocalModelsCard } from '../components/LocalModels'
import { DiskCard } from '../components/DiskCard'
import { ServicesCard } from '../components/ServicesCard'

/** What a worker says it can do, in plain words; a new one is shown as the worker calls it. The browser has its own line. */
const ABILITY: Partial<Record<string, string>> = { docker: 'Docker', local_repos: 'repositories on its own disk' }

function lastOutput(idle: number): string {
  return idle >= 600 ? `No output for ${duration(idle)}` : `last output ${duration(idle)} ago`
}

/** Slots: edit the number, and warn (without blocking) when the machine or the sign-in cannot carry it. */
function SlotsEditor({ w }: { w: Worker }) {
  const m = useWorkerMutations(w.id)
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState(String(w.slots_total))
  useEffect(() => setValue(String(w.slots_total)), [w.slots_total])
  const n = Number(value)
  const valid = Number.isInteger(n) && n >= 1 && n <= 64
  const subscription = w.profiles.some((p) => p.auth === 'subscription')
  const err = m.patch.error instanceof ApiError ? m.patch.error : null
  const warnings = [
    valid && w.slots_fit != null && n > w.slots_fit ? `This machine has room for ${w.slots_fit} ${w.slots_fit === 1 ? 'slot' : 'slots'}.` : null,
    valid && n > 1 && subscription ? 'A subscription runs one agent at a time.' : null,
  ].filter((x): x is string => x !== null)
  if (!editing)
    return (
      <>
        <span className="slots">
          {w.slots_used} of {w.slots_total} in use <Pips used={w.slots_used} total={w.slots_total} />
        </span>
        <Button small onClick={() => setEditing(true)} aria-label="Change slots">
          Change
        </Button>
        {w.slots_fit != null && <span className={`sub${w.slots_total > w.slots_fit ? ' text-amber' : ''}`}>This machine has room for {w.slots_fit} {w.slots_fit === 1 ? 'slot' : 'slots'}.</span>}
      </>
    )
  return (
    <form
      className="stack slots-form"
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) m.patch.mutate({ slots: n }, { onSuccess: () => setEditing(false) })
      }}
    >
      <div className="row-gap">
        <label className="visually-hidden" htmlFor="worker-slots">Slots</label>
        <input id="worker-slots" type="number" inputMode="numeric" min={1} max={64} step={1} value={value} onChange={(e) => setValue(e.target.value)} autoFocus />
        <Button variant="primary" small type="submit" busy={m.patch.isPending} disabled={!valid}>Save slots</Button>
        <Button small onClick={() => { setEditing(false); setValue(String(w.slots_total)) }}>Cancel</Button>
      </div>
      {!valid && value !== '' && <p className="field-error" role="alert">Use a whole number from 1 to 64.</p>}
      {warnings.map((x) => (
        <p key={x} className="text-amber" role="status">{x}</p>
      ))}
      {err && <p className="field-error" role="alert">{err.fields.slots ?? err.message}</p>}
    </form>
  )
}

function Detail({ w }: { w: Worker }) {
  const nav = useNavigate()
  const m = useWorkerMutations(w.id)
  const now = useNow(10_000)
  const [renaming, setRenaming] = useState(false)
  const [name, setName] = useState(w.name)
  const [remove, setRemove] = useState(false)
  useEffect(() => setName(w.name), [w.name])
  const st = workerStatus(w.status)
  const blocking = w.problems.filter((p) => p.blocking)
  const other = w.problems.filter((p) => !p.blocking)
  const renameErr = m.rename.error instanceof ApiError ? m.rename.error.message : null
  // local models have their own card: the sign-ins stay here
  const cloud = w.profiles.filter((p) => !p.local)

  return (
    <div className="worker-page">
      <Link to="/" className="back-link">
        <ArrowLeft size={14} aria-hidden="true" /> Control room
      </Link>
      <div className="page-title">
        <div>
          {renaming ? (
            <form
              className="row-gap"
              onSubmit={(e) => {
                e.preventDefault()
                if (name.trim()) m.rename.mutate(name.trim(), { onSuccess: () => setRenaming(false) })
              }}
            >
              <label className="visually-hidden" htmlFor="worker-name">Worker name</label>
              <input id="worker-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
              <Button variant="primary" type="submit" busy={m.rename.isPending}>Save</Button>
              <Button onClick={() => { setRenaming(false); setName(w.name) }}>Cancel</Button>
            </form>
          ) : (
            <h1>{w.name}</h1>
          )}
          {renameErr && <p className="field-error" role="alert">{renameErr}</p>}
          <div className="task-meta">
            <StatusMarker label={st.label} tone={st.tone} />
            {w.status_text !== st.label && <span className="muted">{w.status_text}</span>}
          </div>
        </div>
        <div className="page-actions">
          {!renaming && <Button onClick={() => setRenaming(true)}>Rename</Button>}
          {w.status === 'paused' && w.paused_by !== 'machine' ? (
            <Button variant="primary" busy={m.resume.isPending} onClick={() => m.resume.mutate()}>Resume</Button>
          ) : w.status !== 'paused' && w.status !== 'offline' ? (
            <Button busy={m.pause.isPending} onClick={() => m.pause.mutate()}>Pause</Button>
          ) : null}
          <Button variant="danger-text" onClick={() => setRemove(true)}>Remove</Button>
        </div>
      </div>

      {w.update_required && (
        <Notice tone="warning" title="This worker needs an update">
          It runs an older farm-node and gets no new tasks until it is updated. Run this on the worker machine:
          <CopyCommand command={w.update_command} />
        </Notice>
      )}
      {w.outdated && !w.update_required && (
        <Notice tone="neutral" title="An update is available">
          {/* the title says the first sentence already */}
          {w.outdated_text.replace(/^An update is available\.\s*/, '')}
          {w.update_command && (
            <>
              {' '}Run this on the worker machine:
              <CopyCommand command={w.update_command} />
            </>
          )}
        </Notice>
      )}
      {(m.pause.isError || m.resume.isError) && <Notice tone="error" role="alert">{errorText(m.pause.error ?? m.resume.error)}</Notice>}

      {w.status === 'paused' && (
        <Notice tone="neutral" title={w.paused_by === 'machine' ? 'Paused on the machine' : 'Paused from the dashboard'}>
          {w.paused_by === 'machine' ? (
            <>
              Running steps finish, no new ones start. To resume, run this on the worker machine:
              <CopyCommand command="farm-node resume" />
            </>
          ) : (
            <>Running steps finish, no new ones start. Press Resume here, or run <code>farm-node resume</code> on the machine.</>
          )}
        </Notice>
      )}
      {w.status === 'offline' && (
        <Notice tone="warning" title="This worker is not reporting">
          {w.last_seen_at ? `Last seen ${ago(w.last_seen_at, now)}. ` : 'It has not connected yet. '}
          If the machine is on, run this there to see why:
          <CopyCommand command="farm-node doctor" />
          If farm-node is not running, start it with <code>farm-node service start</code> when you installed the service, or <code>farm-node run</code> otherwise. If the machine is off, turn it on. It reconnects by itself.
        </Notice>
      )}
      {blocking.map((p) => (
        <Notice key={p.code} tone="error" title={`${p.message}. This worker is not taking tasks.`}>
          Since {ago(p.since, now)}.{' '}
          {p.fix && (
            <>
              How to fix it:
              <FixHint fix={p.fix} />
            </>
          )}
        </Notice>
      ))}
      {other.map((p) => (
        <Notice key={p.code} tone="warning" title={p.message}>
          {p.fix && <FixHint fix={p.fix} />}
        </Notice>
      ))}

      <div className="two-up">
        <Card>
          <CardHeader title="Capacity" />
          <dl className="kv">
            <dt className="title-row">Slots <HelpTip id="worker.slots" /></dt>
            <dd className="slots-cell">
              <SlotsEditor w={w} />
            </dd>
            <dt className="title-row">Memory <HelpTip id="worker.memory" /></dt>
            <dd>{memoryLine(w.ram_total_mb, w.ram_free_mb, w.ram_cache_mb)}</dd>
            <dt>Disk</dt>
            <dd>{w.disk_free_mb == null ? 'unknown' : `${megabytes(w.disk_free_mb)} free`}</dd>
            <dt>Machine</dt>
            <dd>
              {w.os} {w.arch}, {w.cores} cores
            </dd>
            <dt>Program</dt>
            <dd>farm-node {w.node_version}</dd>
            <dt className="title-row">Abilities <HelpTip id="worker.abilities" /></dt>
            <dd>{w.capabilities.filter((c) => c !== 'browser').map((c) => ABILITY[c] ?? c).join(', ') || 'none'}</dd>
            <dt>Browser</dt>
            <dd>{w.capabilities.includes('browser') ? 'Yes' : 'No. To add it, run farm-node setup --browser on this machine.'}</dd>
          </dl>
        </Card>
        <Card>
          <CardHeader title="Agent sign-in" />
          {cloud.length === 0 ? (
            <Empty title="No agents set up">
              On the worker machine run this to choose and sign in an agent:
              <CopyCommand command="farm-node setup" />
            </Empty>
          ) : (
            <ul className="profiles">
              {cloud.map((p) => {
                const cell = profileCell({ profiles: [p] }, p.harness === 'codex' ? 'codex' : 'claude', now)
                const shown = p.harness === 'claude' || p.harness === 'codex' ? cell : { text: p.status === 'ready' ? 'Ready' : cell.text, tone: cell.tone, fix: cell.fix }
                return (
                  <li key={p.name}>
                    <div>
                      <span className="strong">{p.name}</span>
                      <span className="sub">
                        {harnessLabel(p.harness)}
                        {p.model ? `, ${p.model}` : ''}
                        {p.version ? `, ${p.version}` : ''}
                        {p.auth === 'api_key' ? ', API key' : p.auth === 'subscription' ? ', subscription' : ''}
                      </span>
                    </div>
                    <div>
                      {p.harness === 'claude' || p.harness === 'codex' ? (
                        <LimitsCell worker={w} profile={p} now={now} />
                      ) : (
                        <span className={`profile-cell tone-${shown.tone}`}>{shown.text}</span>
                      )}
                      {p.status === 'sign_in_required' && <CopyCommand command={`farm-node login ${p.harness}`} />}
                    </div>
                  </li>
                )
              })}
            </ul>
          )}
        </Card>
      </div>

      <LocalModelsCard w={w} now={now} />

      <ServicesCard owner="workers" id={w.id} />

      <DiskCard workerId={w.id} />

      <Card>
        <CardHeader title="Running now" />
        {w.running.length === 0 ? (
          <p className="pad muted">Nothing is running on this worker.</p>
        ) : (
          <div className="table-scroll">
            <table className="table stack-table">
              <thead>
                <tr>
                  <th>Task</th>
                  <th>Step</th>
                  <th>Slots</th>
                  <th>Running</th>
                  <th>Output</th>
                </tr>
              </thead>
              <tbody>
                {w.running.map((r) => (
                  <tr key={`${r.task_id}-${r.step_name}`}>
                    <td className="cell-task">
                      <Link to={`/tasks/${r.task_id}?tab=log`} className="task-title">{r.title}</Link>
                    </td>
                    <td data-label="Step">{r.step_name}, {r.phase}</td>
                    <td data-label="Slots">{r.slots}</td>
                    <td data-label="Running">{duration(r.running_s)}</td>
                    <td data-label="Output" className={r.idle_s >= 600 ? 'text-amber' : 'muted'}>{lastOutput(r.idle_s)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {remove && (
        <ConfirmDialog
          title={`Remove ${w.name}?`}
          body={
            <>
              The worker's key is revoked. Steps running on it are marked lost and follow each task's policy. To use the machine again, connect it as a new worker.
              {w.last_seen_at && <span className="muted"> Last seen {relativeTime(w.last_seen_at, now)} ago.</span>}
            </>
          }
          confirmLabel="Remove worker"
          busy={m.remove.isPending}
          error={m.remove.error}
          onClose={() => setRemove(false)}
          onConfirm={() => m.remove.mutate(undefined, { onSuccess: () => nav('/') })}
        />
      )}
    </div>
  )
}

export function WorkerPage() {
  const id = Number(useParams().id)
  const q = useWorker(id)
  if (!Number.isFinite(id)) return <Empty title="This worker does not exist" action={<LinkButton to="/">Back to the Control room</LinkButton>} />
  if (q.isPending) return <Loading label="Loading the worker..." />
  if (q.isError) {
    if (q.error instanceof ApiError && q.error.status === 404)
      return (
        <Empty title="This worker does not exist" action={<LinkButton to="/">Back to the Control room</LinkButton>}>
          It may have been removed. Use Connect worker on the Control room to add a machine.
        </Empty>
      )
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  }
  return <Detail w={q.data} />
}
