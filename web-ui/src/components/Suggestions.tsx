import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { Check, X } from 'lucide-react'
import { errorText } from '../api/client'
import { useMemoryMutations, useProposalMutations } from '../api/hooks'
import { LIMITS, type Proposal, type ProposalKind } from '../api/types'
import { Button, Card, CardHeader, HelpTip } from '../ui'
import { plural } from '../lib/format'
import { LineDiff } from './LineDiff'

export const KIND_LABEL: Record<ProposalKind, string> = {
  fact: 'Fact',
  rules: 'Rules',
  skill: 'Skill',
  agent: 'Agent',
  setup_script: 'Setup script',
  repo_rules: 'Repository rules',
}

const FOLD_LINES = 12

/** The full text; more than 12 lines are folded behind "Show all N lines". */
function FoldedText({ text, label }: { text: string; label: string }) {
  const [all, setAll] = useState(false)
  const lines = text.split('\n')
  const long = lines.length > FOLD_LINES
  const shown = all || !long ? text : lines.slice(0, FOLD_LINES).join('\n')
  return (
    <div className="suggest-text">
      <pre className="suggest-pre" aria-label={label} tabIndex={0}>
        {shown}
      </pre>
      {long && (
        <Button small variant="text" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? 'Show less' : `Show all ${lines.length} lines`}
        </Button>
      )}
    </div>
  )
}

interface ItemProps {
  p: Proposal
  /** the buttons are shown; false while the task has not finished */
  canDecide: boolean
  showTask: boolean
  projectId: number
  error?: string
  onDecided: (p: Proposal) => void
  onError: (id: number, message: string) => void
}

function Item({ p, canDecide, showTask, projectId, error, onDecided, onError }: ItemProps) {
  const m = useProposalMutations()
  const notes = useMemoryMutations(projectId)
  const [editing, setEditing] = useState(false)
  const [body, setBody] = useState(p.body)
  const [name, setName] = useState(p.name)
  const [noted, setNoted] = useState(false)
  const named = p.kind === 'skill' || p.kind === 'agent'
  const tooLong = (p.kind === 'fact' ? body.length > LIMITS.fact : false) || (p.kind === 'agent' && body.length > LIMITS.agentInstructions)
  const busy = m.approve.isPending || m.reject.isPending

  function decide(kind: 'approve' | 'reject', edited: boolean) {
    onError(p.id, '')
    const done = { onSuccess: onDecided, onError: (e: unknown) => onError(p.id, errorText(e)) }
    if (kind === 'reject') m.reject.mutate(p.id, done)
    else m.approve.mutate(edited ? { id: p.id, body, ...(named ? { name } : {}) } : { id: p.id }, done)
  }

  const head = (
    <div className="suggest-head">
      <span className="tag">{KIND_LABEL[p.kind]}</span>
      {p.name && <code className="strong">{p.name}</code>}
      {p.kind === 'rules' && <HelpTip id="suggestions.rules" />}
      {p.path && <span className="muted">from {p.path}</span>}
      {showTask && (
        <span className="muted">
          from <Link to={`/tasks/${p.task.id}`}>task #{p.task.id}</Link>
        </span>
      )}
    </div>
  )

  if (p.status === 'approved' || p.status === 'rejected') {
    const approved = p.status === 'approved'
    return (
      <li className="suggest-item is-decided">
        {head}
        <p className="suggest-status" role="status">
          {approved ? <Check size={14} aria-hidden="true" /> : <X size={14} aria-hidden="true" />}
          <span className="strong">{approved ? 'Approved' : 'Rejected'}</span>
          {!approved && p.kind === 'fact' && !noted && (
            <Button small variant="text" busy={notes.addFact.isPending} onClick={() => notes.addFact.mutate(p.body, { onSuccess: () => setNoted(true) })}>
              Add as a note
            </Button>
          )}
          {noted && <span className="muted">Added to the facts and notes.</span>}
        </p>
        {notes.addFact.isError && <p className="field-error" role="alert">{errorText(notes.addFact.error)}</p>}
        <details className="fold fold-flat">
          <summary>Show the text</summary>
          <FoldedText text={p.body} label={`${KIND_LABEL[p.kind]} text`} />
        </details>
      </li>
    )
  }

  const replacing = p.replaces !== '' && p.kind !== 'fact'
  return (
    <li className="suggest-item">
      {head}
      {p.note && <p className="suggest-note">{p.note}</p>}
      {p.kind === 'fact' && p.updates && (
        <div className="suggest-update">
          <p className="strong">Updates an existing fact</p>
          <p className="sub">Now:</p>
          <FoldedText text={p.updates.body} label="Existing fact" />
          <p className="sub">New:</p>
        </div>
      )}
      {p.kind === 'agent' && (
        <p className="sub">
          {p.meta.description ? `${p.meta.description.replace(/\.$/, '')}. ` : ''}May use: {(p.meta.tools ?? []).join(', ') || 'every tool of the step'}
          {p.meta.model ? `. Model: ${p.meta.model}` : ''}
        </p>
      )}
      {p.kind === 'setup_script' && <p className="sub">This script runs before every step of this project that may change files.</p>}
      {replacing && !editing && <p className="sub">Replaces the current text. Lines with - go away, lines with + are new.</p>}
      {editing ? (
        <div className="stack">
          {named && (
            <div className="field">
              <label className="field-label" htmlFor={`sg-name-${p.id}`}>Name</label>
              <input id={`sg-name-${p.id}`} className="mono" value={name} onChange={(e) => setName(e.target.value)} />
            </div>
          )}
          <div className="field">
            <label className="field-label" htmlFor={`sg-body-${p.id}`}>Text to save</label>
            <textarea id={`sg-body-${p.id}`} className={p.kind === 'fact' || p.kind === 'rules' ? '' : 'mono'} rows={Math.min(Math.max(body.split('\n').length + 1, 3), 16)} spellCheck={false} value={body} onChange={(e) => setBody(e.target.value)} />
            {p.kind === 'fact' && <div className={`field-hint${tooLong ? ' text-red' : ''}`}>{body.length} of {LIMITS.fact} characters</div>}
          </div>
        </div>
      ) : replacing ? (
        <LineDiff before={p.replaces} after={p.body} />
      ) : (
        <FoldedText text={p.body} label={`${KIND_LABEL[p.kind]} text`} />
      )}
      {error && <p className="field-error" role="alert">{error}</p>}
      {canDecide ? (
        <div className="row-gap suggest-actions">
          {editing ? (
            <>
              <Button variant="primary" busy={m.approve.isPending} disabled={!body.trim() || tooLong || (named && !name.trim())} onClick={() => decide('approve', true)}>
                Save and approve
              </Button>
              <Button onClick={() => { setEditing(false); setBody(p.body); setName(p.name) }}>Cancel</Button>
            </>
          ) : (
            <>
              <Button variant="primary" busy={m.approve.isPending} disabled={busy} onClick={() => decide('approve', false)}>
                Approve
              </Button>
              <Button disabled={busy} onClick={() => setEditing(true)}>Edit</Button>
              <Button variant="danger-text" busy={m.reject.isPending} disabled={busy} onClick={() => decide('reject', false)}>
                Reject
              </Button>
            </>
          )}
        </div>
      ) : (
        <p className="sub">You can decide when the task is completed or waits for your approval.</p>
      )}
    </li>
  )
}

/** Unchanged imports of repository files: one group, one button (amendment 15). */
function ImportGroup({ items, projectId, errors, showTask, onDecided, onImported, onError }: { items: Proposal[]; projectId: number; errors: Record<number, string>; showTask: boolean; onDecided: (p: Proposal) => void; onImported: (ids: number[]) => void; onError: (id: number, message: string) => void }) {
  const m = useProposalMutations()
  const [off, setOff] = useState<Set<number>>(new Set())
  const picked = items.filter((p) => !off.has(p.id))
  const [general, setGeneral] = useState('')
  function run() {
    setGeneral('')
    m.importMany.mutate(
      { projectId, ids: picked.map((p) => p.id) },
      {
        onSuccess: (r) => {
          for (const a of r.approved) onDecided(a)
          onImported(r.approved.map((a) => a.id))
          for (const f of r.failed) onError(f.id, f.message)
        },
        onError: (e) => setGeneral(errorText(e)),
      },
    )
  }
  return (
    <li className="suggest-item suggest-group">
      <div className="suggest-head">
        <span className="tag">Files</span>
        <span className="strong">From the repository ({items.length})</span>
        <HelpTip id="suggestions.files" />
      </div>
      <ul className="suggest-files">
        {items.map((p) => (
          <li key={p.id}>
            <label className="check-row">
              <input
                type="checkbox"
                checked={!off.has(p.id)}
                aria-label={`Import ${p.path}`}
                onChange={(e) => {
                  const next = new Set(off)
                  if (e.target.checked) next.delete(p.id)
                  else next.add(p.id)
                  setOff(next)
                }}
              />
              <span>
                <code className="strong">{p.path}</code> <span className="muted">{KIND_LABEL[p.kind]}{showTask ? `, task #${p.task.id}` : ''}</span>
              </span>
            </label>
            <details className="fold fold-flat">
              <summary aria-label={`Read ${p.path}`}>Read the file</summary>
              {p.replaces && p.replaces !== p.body ? <LineDiff before={p.replaces} after={p.body} /> : <FoldedText text={p.body} label={p.path} />}
            </details>
            {errors[p.id] && <p className="field-error" role="alert">{errors[p.id]}</p>}
          </li>
        ))}
      </ul>
      {general && <p className="field-error" role="alert">{general}</p>}
      <div className="row-gap suggest-actions">
        <Button variant="primary" busy={m.importMany.isPending} disabled={picked.length === 0} onClick={run}>
          {`Import ${plural(picked.length, 'file')}`}
        </Button>
      </div>
    </li>
  )
}

/**
 * The list of suggestions of agents for the project memory (spec 8.3), used on the project's Memory tab and on a
 * task's Result tab. Nothing here is saved before a person approves its full text, so there is no "Approve all";
 * only unchanged copies of repository files can be imported together.
 *
 * `canDecide`: the buttons are shown. `showTask`: each item names its task (the project list). Items the person
 * decided in this view stay on screen with their outcome, even when the server stops listing them.
 */
export function Suggestions({
  title = 'Suggested for the project memory',
  note = 'Nothing is saved until you approve it.',
  items,
  projectId,
  canDecide,
  showTask = false,
}: {
  title?: string
  note?: string
  items: Proposal[]
  projectId: number
  canDecide: boolean | ((p: Proposal) => boolean)
  showTask?: boolean
}) {
  const [decided, setDecided] = useState<Record<number, Proposal>>({})
  const [errors, setErrors] = useState<Record<number, string>>({})
  const onDecided = (p: Proposal) => {
    setDecided((d) => ({ ...d, [p.id]: p }))
    setErrors((e) => ({ ...e, [p.id]: '' }))
  }
  const onError = (id: number, message: string) => setErrors((e) => ({ ...e, [id]: message }))
  // files imported together are shown as one line, not one "Approved" row each
  const [imported, setImported] = useState<number[]>([])

  // the open ones, then the ones decided here that the server no longer lists, in their old place
  const shown = useMemo(() => {
    const byId = new Map(items.map((p) => [p.id, p]))
    for (const [id, p] of Object.entries(decided)) if (!byId.has(Number(id))) byId.set(Number(id), p)
    return [...byId.values()].sort((a, b) => a.id - b.id).map((p) => decided[p.id] ?? p)
  }, [items, decided])
  if (shown.length === 0) return null
  const allowed = (p: Proposal) => (typeof canDecide === 'function' ? canDecide(p) : canDecide)
  const open = shown.filter((p) => p.status === 'proposed')
  // a skill that would replace one you have is not imported with the group: it is a single suggestion with the
  // difference and its own buttons (the server refuses it in the group)
  const imports = open.filter((p) => p.path !== '' && (p.kind === 'repo_rules' || (p.kind === 'skill' && p.replaces === '')) && allowed(p))
  const importIds = new Set(imports.map((p) => p.id))
  const importedDone = shown.filter((p) => imported.includes(p.id) && p.status === 'approved')
  const doneIds = new Set(importedDone.map((p) => p.id))
  const rest = shown.filter((p) => !importIds.has(p.id) && !doneIds.has(p.id))

  return (
    <Card className="suggestions">
      <CardHeader title={title} note={note} />
      <div className="card-body">
        {open.length === 0 && (
          <p className="strong" role="status">
            All suggestions are decided.
          </p>
        )}
        <ul className="suggest-list">
          {imports.length > 0 && <ImportGroup items={imports} projectId={projectId} errors={errors} showTask={showTask} onDecided={onDecided} onImported={(ids) => setImported((x) => [...x, ...ids])} onError={onError} />}
          {rest.map((p) => (
            <Item key={p.id} p={p} canDecide={allowed(p)} showTask={showTask} projectId={projectId} error={errors[p.id]} onDecided={onDecided} onError={onError} />
          ))}
          {importedDone.length > 0 && (
            <li className="suggest-item is-decided">
              <p className="suggest-status" role="status">
                <Check size={14} aria-hidden="true" />
                <span className="strong">Imported {plural(importedDone.length, 'file')}</span>
              </p>
              <ul className="suggest-files">
                {importedDone.map((p) => (
                  <li key={p.id}>
                    <code>{p.path}</code>
                  </li>
                ))}
              </ul>
            </li>
          )}
        </ul>
      </div>
    </Card>
  )
}
