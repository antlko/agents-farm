import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router'
import { Loader } from 'lucide-react'
import { ApiError } from '../api/client'
import { useLlmNodes, useLocalModelMutations, useWorkers } from '../api/hooks'
import type { LlmModelEntry, LlmNode, Worker } from '../api/types'
import { Button, Dialog, Field, Notice, StatusMarker } from '../ui'
import { requestText } from '../lib/localModels'

/** A model a worker can be given: it exists on the machine (not "not installed"). */
const offered = (e: LlmModelEntry) => e.state !== 'missing'

/**
 * Give a worker a model of a model machine. Either side may be fixed (`worker` from the worker page,
 * `machine` and `model` from the machine page); the rest is chosen here. The farm tells farm-node, which adds
 * the profile itself; the dialog then follows the request until it is done.
 */
export function InstallLocalDialog({ worker, machine, model, onClose }: { worker?: Worker; machine?: LlmNode; model?: string; onClose: () => void }) {
  const workers = useWorkers()
  const nodes = useLlmNodes()
  const m = useLocalModelMutations()
  const allowed = useMemo(() => (workers.data ?? []).filter((w) => w.can_install), [workers.data])
  const stale = (workers.data ?? []).filter((w) => !w.can_install && w.status !== 'offline')
  const [workerId, setWorkerId] = useState<number | null>(worker?.id ?? null)
  const [machineId, setMachineId] = useState<number | null>(machine?.id ?? null)
  const [name, setName] = useState(model ?? '')
  const [pickErr, setPickErr] = useState('')
  const [sent, setSent] = useState<{ workerId: number; instruction: number } | null>(null)

  const machines = nodes.data ?? []
  const node = machine ?? machines.find((x) => x.id === machineId)
  const models = (node?.models ?? []).filter(offered)
  // one worker or one machine: nothing to choose
  useEffect(() => {
    if (!worker && workerId == null && allowed.length === 1) setWorkerId(allowed[0]!.id)
  }, [worker, workerId, allowed])
  useEffect(() => {
    if (!machine && machineId == null && machines.length === 1) setMachineId(machines[0]!.id)
  }, [machine, machineId, machines])
  useEffect(() => {
    if (!model && node && name === '' && models.length > 0) setName((models.find((e) => e.state === 'loaded') ?? models[0]!).model)
  }, [model, node, name, models])

  const entry = node?.models.find((e) => e.model === name)
  const target = worker ?? allowed.find((w) => w.id === workerId) ?? (workers.data ?? []).find((w) => w.id === workerId)
  const err = m.install.error instanceof ApiError ? m.install.error : null
  const fieldErr = (k: string) => (err?.fields[k] ? err.fields[k] : undefined)
  const generic = err && !err.fields.model && !err.fields.machine ? err.message : m.install.error && !err ? 'Could not send the request. Try again.' : null

  // follow the request on the worker
  const live = sent ? (workers.data ?? []).find((w) => w.id === sent.workerId) : undefined
  const request = live?.instructions.find((i) => i.id === sent?.instruction)

  const title = worker ? `Add a model to ${worker.name}` : `Install ${model ?? 'a model'} to a worker`

  if (sent) {
    const state = request?.state ?? 'pending'
    return (
      <Dialog title={title} onClose={onClose}>
        <div className="stack">
          {state === 'done' ? (
            <Notice tone="success" title={`${request!.model} is on ${live!.name}`} role="status">
              Steps on {live!.name} can run it now: choose OpenCode and the profile <code>{request!.profile}</code>, or pick the machine in the step.
            </Notice>
          ) : state === 'failed' ? (
            <Notice tone="error" title={`Could not add it to ${live?.name ?? 'the worker'}`} role="alert">
              {request?.message || 'The worker gave no reason.'}
            </Notice>
          ) : state === 'canceled' ? (
            <Notice tone="neutral" title="Cancelled" />
          ) : (
            <div className="waiting" role="status" aria-live="polite">
              <Loader size={16} className="spin" aria-hidden="true" />
              <span>{request ? requestText(request, live?.status === 'offline') : 'Sending...'}</span>
            </div>
          )}
          {(state === 'pending' || state === 'sent') && (
            <p className="muted">
              farm-node adds it by itself, and builds OpenCode the first time (a few hundred MB). You can close this window; <Link to={`/workers/${sent.workerId}`}>the worker's page</Link> shows how it goes.
            </p>
          )}
          <div className="row-end">
            {state === 'pending' && request && (
              <Button variant="danger-text" busy={m.cancel.isPending} onClick={() => m.cancel.mutate({ workerId: sent.workerId, instruction: request.id })}>
                Cancel the request
              </Button>
            )}
            <Button variant="primary" onClick={onClose}>
              Close
            </Button>
          </div>
        </div>
      </Dialog>
    )
  }

  const noWorker = !worker && allowed.length === 0 && workers.isSuccess
  const noMachine = !machine && machines.length === 0 && nodes.isSuccess
  return (
    <Dialog title={title} onClose={onClose}>
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault()
          if (!target) return setPickErr('Choose a worker.')
          if (!node) return setPickErr('Choose a model machine.')
          if (!name || (entry && !entry.install)) return
          m.install.mutate(
            { workerId: target.id, machine_id: node.id, model: name },
            { onSuccess: (w) => setSent({ workerId: w.id, instruction: Math.max(...w.instructions.filter((i) => i.profile !== '').map((i) => i.id)) }) },
          )
        }}
      >
        {!worker &&
          (noWorker ? (
            <p className="muted">No worker can take a model yet. Connect one, or update farm-node on the ones you have.</p>
          ) : (
            <Field label="Worker" htmlFor="install-worker" error={pickErr && workerId == null ? pickErr : fieldErr('worker')}>
              <select id="install-worker" value={workerId ?? ''} onChange={(e) => {
                  setPickErr('')
                  setWorkerId(e.target.value === '' ? null : Number(e.target.value))
                }}>
                <option value="">Choose a worker</option>
                {allowed.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                    {w.status === 'offline' ? ' (offline: it is added when it is back)' : ''}
                  </option>
                ))}
              </select>
            </Field>
          ))}
        {!worker && stale.length > 0 && <p className="muted">{stale.map((w) => w.name).join(', ')} needs a newer farm-node first.</p>}
        {!machine &&
          (noMachine ? (
            <p className="muted">No model machine is connected yet. Connect one from the Control room, Connect worker, Only a model.</p>
          ) : (
            <>
              <Field label="Model machine" htmlFor="install-machine" error={pickErr && machineId == null && workerId != null ? pickErr : fieldErr('machine')}>
                <select
                  id="install-machine"
                  value={machineId ?? ''}
                  onChange={(e) => {
                    setMachineId(e.target.value === '' ? null : Number(e.target.value))
                    setName('')
                  }}
                >
                  <option value="">Choose a machine</option>
                  {machines.map((x) => (
                    <option key={x.id} value={x.id}>
                      {x.name}
                      {x.status === 'offline' ? ' (offline)' : ''}
                    </option>
                  ))}
                </select>
              </Field>
              {node && (
                <Field label="Model" htmlFor="install-model" error={fieldErr('model')}>
                  {models.length === 0 ? (
                    <p className="muted">{node.name} lists no model yet.</p>
                  ) : (
                    <select id="install-model" value={name} onChange={(e) => setName(e.target.value)}>
                      {models.map((e) => (
                        <option key={e.model} value={e.model}>
                          {e.model}
                          {e.state === 'loaded' ? ' (loaded)' : ''}
                        </option>
                      ))}
                    </select>
                  )}
                </Field>
              )}
            </>
          ))}
        {machine && (
          <p>
            <span className="strong">{name}</span> <span className="muted">on {machine.name}</span> <StatusMarker label={entry?.state === 'loaded' ? 'Loaded' : 'Installed'} tone={entry?.state === 'loaded' ? 'success' : 'neutral'} />
          </p>
        )}
        {entry && !entry.install && <p className="field-error">{entry.install_note}</p>}
        {machine && err?.fields.model && <p className="field-error" role="alert">{err.fields.model}</p>}
        {generic && (
          <Notice tone="error" role="alert">
            {generic}
          </Notice>
        )}
        <p className="muted">The worker gets it as a local OpenCode model with the context saved here. The model machine has to be reachable from the worker.</p>
        <div className="row-end">
          <Button onClick={onClose}>Cancel</Button>
          {(!entry || entry.install) && (
            <Button variant="primary" type="submit" busy={m.install.isPending}>
              {worker ? 'Add model' : 'Install'}
            </Button>
          )}
        </div>
      </form>
    </Dialog>
  )
}
