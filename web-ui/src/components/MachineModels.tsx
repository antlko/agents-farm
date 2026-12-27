import { useState } from 'react'
import { ApiError } from '../api/client'
import { useLlmMutations } from '../api/hooks'
import type { LlmModelEntry, LlmModelState, LlmNode } from '../api/types'
import { Button, Card, CardHeader, HelpTip, StatusMarker } from '../ui'
import type { LoadedGroup } from '../lib/llm'
import { CONTEXT_CHOICES, contextLabel, gb } from '../lib/llm'
import { LIST_SEARCH_FROM, matches } from '../lib/localModels'

const MODEL_STATE: Record<LlmModelState, { label: string; tone: 'success' | 'neutral' | 'warning' }> = {
  loaded: { label: 'Loaded', tone: 'success' },
  installed: { label: 'Installed', tone: 'neutral' },
  missing: { label: 'Not installed', tone: 'warning' },
  unchecked: { label: 'Not checked', tone: 'neutral' },
}

/** The context length of a load: no number is the server's own choice. */
export function ContextSelect({ id, value, onChange, label, invalid }: { id: string; value: number | null; onChange: (v: number | null) => void; label: string; invalid?: boolean }) {
  // a value saved some other way, outside the choices, stays visible instead of being dropped
  const extra = value != null && !(CONTEXT_CHOICES as readonly number[]).includes(value) ? [value] : []
  return (
    <select id={id} aria-label={label} aria-invalid={invalid ? true : undefined} value={value ?? ''} onChange={(e) => onChange(e.target.value === '' ? null : Number(e.target.value))}>
      <option value="">Server's choice</option>
      {[...CONTEXT_CHOICES, ...extra].sort((a, b) => a - b).map((c) => (
        <option key={c} value={c}>
          {contextLabel(c)} tokens
        </option>
      ))}
    </select>
  )
}

interface Props {
  n: LlmNode
  groups: LoadedGroup[]
  /** the machine takes a command now: online, nothing running, not held by a task */
  canAct: boolean
  onLoad: (e: LlmModelEntry, keep: boolean) => void
  onUnload: (g: LoadedGroup) => void
  onInstall: (e: LlmModelEntry) => void
}

/** One list of the machine's models: size, state, context, and what can be done with each. */
export function MachineModels({ n, groups, canAct, onLoad, onUnload, onInstall }: Props) {
  const m = useLlmMutations(n.id)
  const [name, setName] = useState('')
  const [query, setQuery] = useState('')
  const [ctxFor, setCtxFor] = useState('')
  const saved = n.models.filter((e) => e.saved).map((e) => e.model)
  const listed = new Set(n.models.map((x) => x.model))
  const err = m.setModels.error instanceof ApiError ? (m.setModels.error.fields.models ?? m.setModels.error.message) : null
  const ctxErr = m.setContext.error instanceof ApiError ? (m.setContext.error.fields.context ?? m.setContext.error.message) : m.setContext.error ? 'Could not save the context.' : null
  // a machine whose program is too old to apply a context: no select, one line
  const oldProgram = n.can.load && !n.can.context && n.models.length > 0
  const search = n.models.length > LIST_SEARCH_FROM
  const shown = n.models.filter((e) => matches(query, e.model, n.installed.find((i) => i.model === e.model)?.name ?? ''))
  const listId = `llm-models-${n.id}`
  const withSize = n.models.some((e) => e.disk_gb != null)
  const add = () => {
    const v = name.trim()
    if (v === '') return
    if (listed.has(v)) {
      setName('')
      return
    }
    m.setModels.mutate([...saved, v], { onSuccess: () => setName('') })
  }
  return (
    <Card>
      <CardHeader title="Models">
        <HelpTip id="llm.models" />
      </CardHeader>
      <div className="pad stack">
        {n.models.length === 0 ? (
          <p className="muted">{n.status === 'online' ? 'This machine lists no model yet. Load one in its server, or add a name below.' : 'Not known while the machine is offline.'}</p>
        ) : (
          <>
            {search && (
              <>
                <label className="visually-hidden" htmlFor={`${listId}-search`}>
                  Search the models
                </label>
                <input id={`${listId}-search`} type="search" value={query} placeholder="Search the models" autoComplete="off" onChange={(e) => setQuery(e.target.value)} />
              </>
            )}
            <div className={`model-table${search ? ' model-scroll' : ''}`}>
              <div className="model-grid model-head muted">
                <span>Model</span>
                <span className="title-row">
                  {withSize ? 'Size' : ''} {withSize && <HelpTip id="llm.size" />}
                </span>
                <span>State</span>
                <span className="title-row">{n.can.context ? 'Context' : ''} {n.can.context && <HelpTip id="llm.context" />}</span>
                <span />
              </div>
              <ul className="model-grid-list">
                {shown.length === 0 && <li className="muted">No model matches.</li>}
                {shown.map((e) => {
                  const g = groups.find((x) => x.model === e.model)
                  // the host's own word while it loads or unloads, instead of "Installed"
                  const busyWord = g && !g.ready ? g.statuses.filter((x) => x.toLowerCase() !== 'error').join(', ') : ''
                  const st = MODEL_STATE[e.state]
                  const loaded = e.state === 'loaded'
                  const installedHere = e.state === 'installed'
                  return (
                    <li key={e.model} className="model-grid">
                      <span className="model-name">
                        <span className="strong">{e.model}</span>
                        {(() => {
                          const nm = n.installed.find((i) => i.model === e.model)?.name
                          const parts = [nm && nm !== e.model ? nm : '', g && g.count > 1 ? `${g.count} instances` : ''].filter(Boolean)
                          return parts.length > 0 ? <span className="sub">{parts.join(', ')}</span> : null
                        })()}
                      </span>
                      <span className="muted" data-label="Size">
                        {e.disk_gb != null ? gb(e.disk_gb) : ''}
                      </span>
                      <span data-label="State">{busyWord ? <span className="muted">{busyWord}</span> : <StatusMarker label={st.label} tone={st.tone} />}</span>
                      <span data-label="Context">
                        {n.can.context && (loaded || installedHere) && (
                          <>
                            <ContextSelect
                              id={`${listId}-ctx-${e.model}`}
                              label={`Context of ${e.model}`}
                              value={e.context}
                              invalid={!!ctxErr && ctxFor === e.model}
                              onChange={(v) => {
                                setCtxFor(e.model)
                                m.setContext.mutate({ model: e.model, context: v })
                              }}
                            />
                            {ctxFor === e.model && ctxErr && (
                              <span className="field-error" role="alert">
                                {ctxErr}
                              </span>
                            )}
                          </>
                        )}
                      </span>
                      <span className="row-gap model-actions">
                        {n.can.load && canAct && installedHere && !busyWord && (
                          <>
                            <Button small onClick={() => onLoad(e, false)} aria-label={`Load ${e.model}`}>
                              Load
                            </Button>
                            {n.loaded.length > 0 && (
                              <Button small onClick={() => onLoad(e, true)} aria-label={`Load ${e.model} alongside`}>
                                Load alongside
                              </Button>
                            )}
                          </>
                        )}
                        {n.can.unload && canAct && g && (
                          <Button small onClick={() => onUnload(g)} aria-label={`Unload ${e.model}`}>
                            Unload
                          </Button>
                        )}
                        {e.state !== 'missing' && (
                          <Button small onClick={() => onInstall(e)} aria-label={`Install ${e.model} to a worker`}>
                            Install to worker
                          </Button>
                        )}
                        {e.saved && !loaded && !installedHere && (
                          <Button small variant="danger-text" onClick={() => m.setModels.mutate(saved.filter((x) => x !== e.model))} aria-label={`Remove ${e.model}`}>
                            Remove
                          </Button>
                        )}
                      </span>
                    </li>
                  )
                })}
              </ul>
            </div>
          </>
        )}
        {oldProgram && <p className="muted">Update farm-llm on this machine to choose the context.</p>}
        <form
          className="row-gap"
          onSubmit={(e) => {
            e.preventDefault()
            add()
          }}
        >
          <label className="visually-hidden" htmlFor={`${listId}-input`}>
            Add a model by name
          </label>
          <input
            id={`${listId}-input`}
            value={name}
            placeholder="Add a model by name"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={err ? true : undefined}
            onChange={(e) => setName(e.target.value)}
          />
          <Button type="submit" busy={m.setModels.isPending}>
            Add
          </Button>
          <HelpTip id="llm.pipelines" />
        </form>
        {err && (
          <p className="field-error" role="alert">
            {err}
          </p>
        )}
      </div>
    </Card>
  )
}
