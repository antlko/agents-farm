import { useState } from 'react'
import { errorText } from '../api/client'
import { useClearStorage, useWorkerStorage } from '../api/hooks'
import type { StorageItem, StorageKind } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog } from '../ui'
import { ago, diskSize } from '../lib/format'
import { useNow } from '../lib/useNow'

const LABEL: Record<StorageKind, string> = {
  mirrors: 'Repository copies',
  steps: 'Step folders',
  logs: 'Step logs',
  containers: 'Old containers',
  images: 'Unused images',
  build_cache: 'Docker build cache',
}

const count = (n: number) => `${n} ${n === 1 ? 'item' : 'items'}`

/** What can be cleared now: something there and no clear under way. */
const clearable = (i: StorageItem) => i.count > 0 && !i.pending

/** The Disk card of a worker: what takes space on the machine, and Clear for each kind. */
export function DiskCard({ workerId }: { workerId: number }) {
  const q = useWorkerStorage(workerId)
  const clear = useClearStorage(workerId)
  const now = useNow()
  const [confirm, setConfirm] = useState<StorageKind[] | null>(null)
  const go = (kinds: StorageKind[]) => {
    clear.mutate(kinds, { onSuccess: () => setConfirm(null) })
  }
  const ask = (kinds: StorageKind[]) => (kinds.includes('build_cache') ? setConfirm(kinds) : go(kinds))
  return (
    <Card>
      <CardHeader title="Disk" help="worker.disk" />
      <div className="card-body stack">
        <Async query={q} loading="Loading the disk...">
          {(data) => {
            if (data.update_required) return <p className="muted">Update this worker to see its disk</p>
            if (!data.reported_at) return <p className="muted">The worker has not reported its disk yet.</p>
            const rows = data.items.filter((i) => i.count > 0 || i.pending)
            const all = rows.filter(clearable)
            return (
              <>
                {rows.length === 0 ? (
                  data.docker_measured && <p className="muted">Nothing to clean.</p>
                ) : (
                  <ul className="disk-list">
                    {rows.map((i) => (
                      <li key={i.kind}>
                        <span className="strong">{LABEL[i.kind]}</span>
                        <span className="muted disk-size">
                          {diskSize(i.bytes)}, {count(i.count)}
                        </span>
                        {i.pending ? (
                          <span className="muted" role="status">
                            {data.online ? 'Clearing…' : 'Will clear when the worker is online'}
                          </span>
                        ) : (
                          <Button small aria-label={`Clear ${LABEL[i.kind].toLowerCase()}`} busy={clear.isPending && clear.variables?.length === 1 && clear.variables[0] === i.kind} onClick={() => ask([i.kind])}>
                            Clear
                          </Button>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
                {!data.docker_measured && <p className="muted">Docker was not measured.</p>}
                <div className="row-end disk-foot">
                  <span className="muted">Measured {ago(data.reported_at, now)}</span>
                  {clear.isError && confirm === null && (
                    <span className="text-red" role="alert">
                      {errorText(clear.error)}
                    </span>
                  )}
                  {all.length >= 2 && (
                    <Button busy={clear.isPending && (clear.variables?.length ?? 0) > 1} onClick={() => ask(all.map((i) => i.kind))}>
                      Clear all
                    </Button>
                  )}
                </div>
                {confirm && (
                  <ConfirmDialog
                    title={confirm.length === 1 ? 'Clear the Docker build cache?' : 'Clear all?'}
                    body="The Docker build cache belongs to the whole machine, not only to the farm. The next image build on it is slower."
                    confirmLabel="Clear"
                    busy={clear.isPending}
                    error={clear.error}
                    onClose={() => {
                      setConfirm(null)
                      clear.reset()
                    }}
                    onConfirm={() => go(confirm)}
                  />
                )}
              </>
            )
          }}
        </Async>
      </div>
    </Card>
  )
}
