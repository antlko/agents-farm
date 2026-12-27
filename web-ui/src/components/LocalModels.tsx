import { useState } from 'react'
import { ApiError } from '../api/client'
import { useLlmNodes, useLocalModelMutations } from '../api/hooks'
import type { Worker } from '../api/types'
import { Button, Card, CardHeader, CopyCommand, Dialog, HelpTip, StatusMarker } from '../ui'
import { LIST_SEARCH_FROM, localRows, matches, type LocalRow } from '../lib/localModels'
import { useConnectWorker } from '../app/ConnectWorker'
import { InstallLocalDialog } from './InstallLocal'
import { LocalModelFold } from './LocalModel'

/** The local models of a worker, one line each: the model, its machine, how it is, Remove. A long list gets a search box and scrolls. */
export function LocalList({ w, now }: { w: Worker; now: Date }) {
  const m = useLocalModelMutations()
  const [query, setQuery] = useState('')
  const rows = localRows(w, now)
  const shown = rows.filter((r) => matches(query, r.model, r.name, r.machine))
  const err = m.remove.error instanceof ApiError ? m.remove.error.message : m.remove.error ? 'Could not send the request. Try again.' : null
  const cancelErr = m.cancel.error instanceof ApiError ? m.cancel.error.message : null
  const remove = (r: LocalRow) => m.remove.mutate({ workerId: w.id, profile: r.name })
  return (
    <div className="stack">
      {rows.length > LIST_SEARCH_FROM && (
        <>
          <label className="visually-hidden" htmlFor={`local-search-${w.id}`}>
            Search the local models
          </label>
          <input id={`local-search-${w.id}`} type="search" value={query} placeholder="Search the models" autoComplete="off" onChange={(e) => setQuery(e.target.value)} />
        </>
      )}
      <ul className={`local-rows${rows.length > LIST_SEARCH_FROM ? ' model-scroll' : ''}`}>
        {shown.length === 0 && <li className="muted">No model matches.</li>}
        {shown.map((r) => (
          <li key={r.name}>
            <span className="row-main">
              <span className="strong">{r.model || r.name}</span>
              <span className="sub">{r.machine ? `on ${r.machine}` : r.name}</span>
              {r.detail && <span className="field-error">{r.detail}</span>}
              {r.hint && <span className="sub">{r.hint}</span>}
            </span>
            <span className="row-gap">
              <StatusMarker label={r.text} tone={r.tone} />
              {r.request && r.request.state === 'pending' && (
                <Button small onClick={() => m.cancel.mutate({ workerId: w.id, instruction: r.request!.id })} aria-label={`Cancel the request for ${r.model || r.name}`}>
                  Cancel
                </Button>
              )}
              {r.removable && !r.request && (
                <Button small variant="danger-text" busy={m.remove.isPending && m.remove.variables?.profile === r.name} onClick={() => remove(r)} aria-label={`Remove ${r.model || r.name}`}>
                  Remove
                </Button>
              )}
            </span>
          </li>
        ))}
      </ul>
      {(err || cancelErr) && (
        <p className="field-error" role="alert">
          {err ?? cancelErr}
        </p>
      )}
    </div>
  )
}

/** "Add model" for a worker: the dialog, or what stands in its way. */
export function AddModel({ w }: { w: Worker }) {
  const [open, setOpen] = useState(false)
  if (!w.can_install) return null
  return (
    <>
      <Button small onClick={() => setOpen(true)}>
        Add model
      </Button>
      {open && <InstallLocalDialog worker={w} onClose={() => setOpen(false)} />}
    </>
  )
}

/** The Local models card of the worker page. */
export function LocalModelsCard({ w, now }: { w: Worker; now: Date }) {
  const nodes = useLlmNodes()
  const connect = useConnectWorker()
  const rows = localRows(w, now)
  const noMachines = nodes.isSuccess && nodes.data.length === 0
  return (
    <Card>
      <CardHeader title="Local models">
        <HelpTip id="worker.local" />
        <AddModel w={w} />
      </CardHeader>
      <div className="pad stack">
        {!w.can_install && w.update_command && (
          <>
            <p className="muted">Update farm-node on this worker to add models from here. Run this on the worker machine:</p>
            <CopyCommand command={w.update_command} />
          </>
        )}
        {rows.length === 0 ? (
          <p className="muted">
            {noMachines ? (
              <>
                No model yet. A model runs on a model machine: connect one first.{' '}
                <Button small onClick={connect}>
                  Connect a model machine
                </Button>
              </>
            ) : (
              'No local model on this worker. Add one from a model machine.'
            )}
          </p>
        ) : (
          <LocalList w={w} now={now} />
        )}
        <LocalModelFold idPrefix="local-card" />
      </div>
    </Card>
  )
}

/** The Local column of the Control room: opens the list of one worker's local models, with Add model. */
export function LocalDialog({ w, now, onClose }: { w: Worker; now: Date; onClose: () => void }) {
  const rows = localRows(w, now)
  return (
    <Dialog title={`Local models on ${w.name}`} onClose={onClose}>
      <div className="stack">
        {rows.length === 0 ? <p className="muted">No local model on this worker.</p> : <LocalList w={w} now={now} />}
        <div className="row-end">
          <AddModel w={w} />
          <Button onClick={onClose}>Close</Button>
        </div>
      </div>
    </Dialog>
  )
}
