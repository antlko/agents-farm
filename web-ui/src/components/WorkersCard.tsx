import { useState } from 'react'
import { Link } from 'react-router'
import { Server } from 'lucide-react'
import type { Worker } from '../api/types'
import { Button, Card, CardHeader, Empty, Pips, StatusMarker } from '../ui'
import { workerStatus } from '../lib/status'
import { localRows, localSummary } from '../lib/localModels'
import { LocalDialog } from './LocalModels'
import { LimitsCell } from './LimitsCell'
import { ago } from '../lib/format'
import { useConnectWorker } from '../app/ConnectWorker'

export function workerSubline(w: Worker, now: Date): string {
  if (w.running.length > 0) {
    const first = w.running[0]!
    return w.running.length > 1 ? `${first.title}, ${w.running.length - 1} more` : first.title
  }
  if (w.update_required) return 'Needs an update, gets no new tasks'
  switch (w.status) {
    case 'idle':
      return 'Ready for a task'
    case 'paused':
      return w.paused_by === 'machine' ? 'Paused on the machine' : 'Paused, not taking tasks'
    case 'needs_attention':
      return w.status_text || 'Not taking tasks'
    case 'offline':
      return w.last_seen_at ? `Last seen ${ago(w.last_seen_at, now)}` : 'Never connected'
    default:
      return w.status_text
  }
}

function ProfileCol({ w, harness, now }: { w: Worker; harness: 'claude' | 'codex'; now: Date }) {
  return <LimitsCell worker={w} profile={w.profiles.find((p) => p.harness === harness && !p.local)} now={now} />
}

/** One short status of the local models of a worker; a click opens the list, with Add model. */
function LocalCol({ w, now }: { w: Worker; now: Date }) {
  const [open, setOpen] = useState(false)
  const s = localSummary(w, now)
  if (localRows(w, now).length === 0 && !w.can_install) return <span className="muted">Not used</span>
  return (
    <>
      <button type="button" className="link-button" onClick={() => setOpen(true)} aria-label={`Local models of ${w.name}: ${s.text}`}>
        <StatusMarker label={s.text} tone={s.tone} />
      </button>
      {open && <LocalDialog w={w} now={now} onClose={() => setOpen(false)} />}
    </>
  )
}

export function WorkersCard({ workers, now }: { workers: Worker[]; now: Date }) {
  const connect = useConnectWorker()
  const hasLocal = workers.some((w) => w.profiles.some((p) => p.local) || w.instructions.length > 0)
  return (
    <Card className="workers-card">
      <CardHeader title="Workers" help="control.workers" />
      {workers.length === 0 ? (
        <Empty
          title="No workers yet"
          action={
            <Button variant="primary" onClick={connect}>
              Connect worker
            </Button>
          }
        >
          Tasks need a worker to run on. It takes a few minutes: you paste one command on a Linux, macOS or Windows machine.
        </Empty>
      ) : (
        <div className="table-scroll">
          <table className="table workers-table">
            <thead>
              <tr>
                <th>Worker</th>
                <th>Status</th>
                <th>Slots</th>
                <th>Claude</th>
                <th>Codex</th>
                {hasLocal && <th>Local</th>}
              </tr>
            </thead>
            <tbody>
              {workers.map((w) => {
                const st = workerStatus(w.status)
                return (
                  <tr key={w.id}>
                    <td className="cell-worker">
                      <span className="tile" aria-hidden="true">
                        <Server size={18} />
                      </span>
                      <span>
                        <Link to={`/workers/${w.id}`} className="strong-link">
                          {w.name}
                        </Link>
                        <span className="sub">{workerSubline(w, now)}</span>
                      </span>
                    </td>
                    <td data-label="Status">
                      <StatusMarker label={st.label} tone={st.tone} />
                    </td>
                    <td data-label="Slots">
                      {w.status === 'offline' ? (
                        <span className="muted">Offline</span>
                      ) : (
                        <span className="slots">
                          <span>
                            {w.slots_used} of {w.slots_total}
                          </span>
                          <Pips used={w.slots_used} total={w.slots_total} />
                        </span>
                      )}
                    </td>
                    <td data-label="Claude">
                      <ProfileCol w={w} harness="claude" now={now} />
                    </td>
                    <td data-label="Codex">
                      <ProfileCol w={w} harness="codex" now={now} />
                    </td>
                    {hasLocal && (
                      <td data-label="Local">
                        <LocalCol w={w} now={now} />
                      </td>
                    )}
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  )
}
