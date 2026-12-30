import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ArrowLeft, Loader } from 'lucide-react'
import { ApiError } from '../api/client'
import { useLlmMutations, useLlmNode, useWorkers } from '../api/hooks'
import type { LlmModelEntry, LlmNode } from '../api/types'
import { Button, Card, CardHeader, ConfirmDialog, Empty, ErrorState, HelpTip, LinkButton, Loading, Notice, StatusMarker } from '../ui'
import { ago, relativeTime } from '../lib/format'
import type { LoadedGroup } from '../lib/llm'
import { commandActive, commandVerb, gb, hostName, llmStatus, loadedGroups, loadedName, memPercent, stepsOnLocalWorkers } from '../lib/llm'
import { InstallLocalDialog } from '../components/InstallLocal'
import { ContextSelect, MachineModels } from '../components/MachineModels'
import { useNow } from '../lib/useNow'

/** How to share a model server with other machines, by its kind. */
function shareHint(kind: LlmNode['host_kind']): string {
  if (kind === 'strata') return 'Turn on "Share with other devices" in Strata.'
  if (kind === 'ollama') return 'Start Ollama with OLLAMA_HOST=0.0.0.0.'
  if (kind === 'openai') return 'Start the model server so that it listens on 0.0.0.0.'
  return ''
}

function MemRow({ label, used, total }: { label: string; used: number | null; total: number | null }) {
  const pct = memPercent(used, total)
  // a number the machine did not say hides the row: never a zero in its place
  if (pct == null || used == null || total == null) return null
  const tone = pct >= 95 ? ' tone-high' : pct >= 85 ? ' tone-warn' : ''
  return (
    <>
      <dt>{label}</dt>
      <dd>
        <span className="mem-line">
          <span>
            {gb(used)} of {gb(total)}
          </span>
          <span className="limit-pct">{pct}%</span>
        </span>
        <span className="limit-bar" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
          <span className={`limit-fill${tone}`} style={{ width: `${pct}%` }} />
        </span>
      </dd>
    </>
  )
}

/** How long the end of a command stays on the page. The server keeps the last one until the next. */
const RESULT_SHOWN_MS = 10 * 60_000

const dismissedKey = (id: number) => `llm-dismissed-${id}`

function readDismissed(node: number): number {
  try {
    return Number(localStorage.getItem(dismissedKey(node))) || 0
  } catch {
    return 0
  }
}

function CommandStatus({ n, now }: { n: LlmNode; now: Date }) {
  const [dismissed, setDismissed] = useState(() => readDismissed(n.id))
  const c = n.command
  if (!c) return null
  const v = commandVerb(c)
  if (commandActive(c))
    return (
      <div className="waiting" role="status" aria-live="polite">
        <Loader size={16} className="spin" aria-hidden="true" />
        <span>{c.state === 'pending' ? `Waiting for the machine to ${c.kind} ${c.model}...` : `${v.doing} ${c.model}...`}</span>
      </div>
    )
  if (dismissed === c.id || (c.finished_at && now.getTime() - new Date(c.finished_at).getTime() > RESULT_SHOWN_MS)) return null
  const close = () => {
    setDismissed(c.id)
    try {
      localStorage.setItem(dismissedKey(n.id), String(c.id))
    } catch {
      // storage is off: the notice stays closed until the page is loaded again
    }
  }
  const failed = c.state === 'failed'
  return (
    <Notice tone={failed ? 'error' : 'success'} title={failed ? `${v.failed} ${c.model}` : `${c.model} ${v.done}`} role={failed ? 'alert' : 'status'} onClose={close}>
      {failed ? c.message || 'The machine gave no reason.' : c.message}
    </Notice>
  )
}

/** Free, or held by a task; the tasks that wait, in queue order. */
function UseCard({ n, now }: { n: LlmNode; now: Date }) {
  const m = useLlmMutations(n.id)
  const [confirm, setConfirm] = useState(false)
  const error = m.release.error instanceof ApiError ? m.release.error.message : null
  return (
    <Card>
      {confirm && n.held_by && (
        <ConfirmDialog
          title="Release the machine?"
          body={<>Task #{n.held_by.task_id} may still be running a step on it; another task can then switch the model under that step.</>}
          confirmLabel="Release"
          busy={m.release.isPending}
          error={m.release.error}
          onClose={() => {
            setConfirm(false)
            m.release.reset()
          }}
          onConfirm={() => m.release.mutate(undefined, { onSuccess: () => setConfirm(false) })}
        />
      )}
      <CardHeader title="Use">
        <HelpTip id="llm.use" />
      </CardHeader>
      <div className="pad stack">
        {n.held_by ? (
          <div className="row-gap">
            <StatusMarker label="In use" tone="warning" />
            <span>
              by task <Link to={`/tasks/${n.held_by.task_id}`}>#{n.held_by.task_id}</Link> <span className="muted">{n.held_by.title}, {ago(n.held_by.since, now)}</span>
            </span>
            <Button small onClick={() => setConfirm(true)}>
              Release
            </Button>
          </div>
        ) : (
          <p>
            <StatusMarker label="Free" tone="success" />
          </p>
        )}
        {error && (
          <p className="field-error" role="alert">
            {error}
          </p>
        )}
        {n.waiting.length > 0 && (
          <div>
            <span className="field-label">Waiting</span>
            <ol className="plain-list">
              {n.waiting.map((w) => (
                <li key={w.task_id}>
                  <Link to={`/tasks/${w.task_id}`}>#{w.task_id}</Link> <span className="muted">{w.title}</span>
                </li>
              ))}
            </ol>
          </div>
        )}
      </div>
    </Card>
  )
}

function Detail({ n }: { n: LlmNode }) {
  const nav = useNavigate()
  const m = useLlmMutations(n.id)
  const workers = useWorkers()
  const now = useNow(10_000)
  const [renaming, setRenaming] = useState(false)
  const [name, setName] = useState(n.name)
  const [remove, setRemove] = useState(false)
  const [pick, setPick] = useState<{ model: string; keep: boolean; context: number | null } | null>(null)
  const [install, setInstall] = useState<LlmModelEntry | null>(null)
  const loadCtxErr = m.load.error instanceof ApiError ? (m.load.error.fields.context ?? null) : null
  const [drop, setDrop] = useState<LoadedGroup | null>(null)
  useEffect(() => setName(n.name), [n.name])
  const st = llmStatus(n)
  const online = n.status === 'online'
  const busy = commandActive(n.command)
  const renameErr = m.rename.error instanceof ApiError ? (m.rename.error.fields.name ?? m.rename.error.message) : null
  const running = workers.data ? stepsOnLocalWorkers(workers.data) : 0
  const groups = loadedGroups(n.loaded)
  // the host's own words: nothing at all can be read while its server does not answer
  const unreadable = online && (n.host === 'not_running' || n.host === 'unexpected' || n.host === 'needs_key')
  const host = hostName(n.host_kind)
  const strata = n.host_kind === 'strata'
  const hasMemory = [n.vram_used_gb, n.ram_used_gb].some((x) => memPercent(x, x === n.vram_used_gb ? n.vram_total_gb : n.ram_total_gb) != null)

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
              <label className="visually-hidden" htmlFor="llm-name">Machine name</label>
              <input id="llm-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
              <Button variant="primary" type="submit" busy={m.rename.isPending}>Save</Button>
              <Button onClick={() => { setRenaming(false); setName(n.name) }}>Cancel</Button>
            </form>
          ) : (
            <h1>{n.name}</h1>
          )}
          {renameErr && <p className="field-error" role="alert">{renameErr}</p>}
          <div className="task-meta">
            <StatusMarker label={st.label} tone={st.tone} />
            {n.status_text && n.status_text !== st.label && <span className="muted">{n.status_text}</span>}
          </div>
        </div>
        <div className="page-actions">
          {!renaming && <Button onClick={() => setRenaming(true)}>Rename</Button>}
          <Button variant="danger-text" onClick={() => setRemove(true)}>Remove</Button>
        </div>
      </div>

      {!online && (
        <Notice tone="warning" title="This machine is not reporting">
          {n.last_seen_at ? `Last seen ${ago(n.last_seen_at, now)}. ` : 'It has not connected yet. '}
          Check that the machine is on and that farm-llm is running there. It reconnects by itself.
        </Notice>
      )}
      {online && n.host === 'not_running' && (
        <Notice tone="warning" title="Model server is not running (Ollama, Strata or another)">
          Nothing can be read from it until it runs, so memory and models are not shown.
          {n.host_kind !== 'openai' && ` This machine was set up for ${host}. To use another server, connect the machine again.`}
        </Notice>
      )}
      {online && n.host === 'unexpected' && (
        <Notice tone="warning" title={`${host} answered in a way this farm does not know`}>
          Update farm-llm and the model server on that machine. Nothing can be read or loaded until then.
        </Notice>
      )}
      {online && n.host === 'needs_key' && (
        <Notice tone="warning" title={`${host} asks for a key`}>
          farm-llm sends no key, so nothing can be read. Turn the key off for this machine, or use a server that does not ask.
        </Notice>
      )}

      <CommandStatus n={n} now={now} />

      <UseCard n={n} now={now} />
      <MachineModels
        n={n}
        groups={groups}
        canAct={online && !busy && !n.held_by}
        onLoad={(e, keep) => setPick({ model: e.model, keep, context: e.context })}
        onUnload={setDrop}
        onInstall={setInstall}
      />

      {n.can.memory && (
        <Card>
          <CardHeader title="Memory" />
          {unreadable ? (
            <p className="pad muted">Nothing can be read until the server answers.</p>
          ) : !online ? (
            <p className="pad muted">Not known while the machine is offline.</p>
          ) : hasMemory ? (
            <dl className="kv">
              <MemRow label="Video memory" used={n.vram_used_gb} total={n.vram_total_gb} />
              <MemRow label="Memory" used={n.ram_used_gb} total={n.ram_total_gb} />
            </dl>
          ) : (
            <p className="pad muted">The machine did not report its memory.</p>
          )}
        </Card>
      )}

      <Card>
        <CardHeader title="Sharing">
          <HelpTip id="llm.sharing" />
        </CardHeader>
        <div className="pad stack">
          {n.share.state === 'on' ? (
            <p>
              <StatusMarker label="On" tone="success" />
              {n.share.url && <span className="sub">{n.share.url}</span>}
            </p>
          ) : (
            <p>
              <StatusMarker label="Off" tone="neutral" /> <span className="muted">Other machines cannot use this model yet. {shareHint(n.host_kind)}</span>
            </p>
          )}
          <p className="muted">Anyone on the network can reach a shared port unless the server asks for a key. Share only on a network you trust.</p>
        </div>
      </Card>

      <p className="muted">
        {[n.os && n.arch ? `${n.os} ${n.arch}` : n.os, n.version ? `farm-llm ${n.version}` : ''].filter(Boolean).join(', ')}
      </p>

      {pick && (
        <ConfirmDialog
          title={`${pick.keep ? 'Load alongside: ' : 'Load '}${n.installed.find((i) => i.model === pick.model)?.name || pick.model}?`}
          body={
            <>
              {pick.keep ? (
                <>
                  This loads it next to the loaded model{n.loaded.length === 1 ? '' : 's'} ({loadedName(n)}). Nothing checks that they fit in video memory together: watch the memory above, and unload one if the machine struggles.
                </>
              ) : (
                <>
                  This unloads {n.loaded.length === 0 ? 'nothing' : `the loaded model${n.loaded.length === 1 ? '' : 's'} (${loadedName(n)})`} and loads this one instead.
                </>
              )}{' '}
              {strata && <>The machine refuses while it is answering a request, and then nothing changes.</>}
              {n.host_kind === 'ollama' && <>Ollama keeps it loaded until it is unloaded.</>}
              {running > 0 && (
                <>
                  {' '}
                  {running} running {running === 1 ? 'step is' : 'steps are'} on workers that use a local model and may {pick.keep ? 'slow down or fail' : 'fail'}.
                </>
              )}
              {n.can.context && (
                <div className="field">
                  <span className="field-label row-gap">
                    <label htmlFor="llm-load-ctx">Context</label>
                    <HelpTip id="llm.context" />
                  </span>
                  <ContextSelect id="llm-load-ctx" label="Context" value={pick.context} invalid={!!loadCtxErr} onChange={(v) => setPick({ ...pick, context: v })} />
                  {loadCtxErr && (
                    <p className="field-error" role="alert">
                      {loadCtxErr}
                    </p>
                  )}
                </div>
              )}
            </>
          }
          confirmLabel={pick.keep ? 'Load alongside' : 'Load model'}
          busy={m.load.isPending}
          error={loadCtxErr ? null : m.load.error}
          onClose={() => {
            setPick(null)
            m.load.reset()
          }}
          onConfirm={() => m.load.mutate({ model: pick.model, keep: pick.keep, context: pick.context ?? 0 }, { onSuccess: () => setPick(null) })}
        />
      )}
      {install && <InstallLocalDialog machine={n} model={install.model} onClose={() => setInstall(null)} />}
      {drop && (
        <ConfirmDialog
          title={`Unload ${drop.label || drop.model}?`}
          body={
            <>
              {drop.count > 1 && <>All {drop.count} instances of it are unloaded. </>}The model leaves memory. Workers that use it get no answers until it is loaded again.{strata && <> The machine refuses while the model is answering a request, and then nothing changes.</>}
              {running > 0 && (
                <>
                  {' '}
                  {running} running {running === 1 ? 'step is' : 'steps are'} on workers that use a local model and may fail.
                </>
              )}
            </>
          }
          confirmLabel="Unload model"
          busy={m.unload.isPending}
          error={m.unload.error}
          onClose={() => {
            setDrop(null)
            m.unload.reset()
          }}
          onConfirm={() => m.unload.mutate({ model: drop.model }, { onSuccess: () => setDrop(null) })}
        />
      )}
      {remove && (
        <ConfirmDialog
          title={`Remove ${n.name}?`}
          body={
            <>
              The machine's key is revoked and it stops reporting. To use it again, connect it as a new model machine.
              {n.last_seen_at && <span className="muted"> Last seen {relativeTime(n.last_seen_at, now)} ago.</span>}
            </>
          }
          confirmLabel="Remove machine"
          busy={m.remove.isPending}
          error={m.remove.error}
          onClose={() => setRemove(false)}
          onConfirm={() => m.remove.mutate(undefined, { onSuccess: () => nav('/') })}
        />
      )}
    </div>
  )
}

export function LlmNodePage() {
  const id = Number(useParams().id)
  const q = useLlmNode(id)
  if (!Number.isFinite(id)) return <Empty title="This machine does not exist" action={<LinkButton to="/">Back to the Control room</LinkButton>} />
  if (q.isPending) return <Loading label="Loading the machine..." />
  if (q.isError) {
    if (q.error instanceof ApiError && q.error.status === 404)
      return (
        <Empty title="This machine does not exist" action={<LinkButton to="/">Back to the Control room</LinkButton>}>
          It may have been removed. Use Connect worker on the Control room, then Only a model, to add one.
        </Empty>
      )
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  }
  return <Detail n={q.data} />
}
