import { Fragment, useEffect, useRef, useState } from 'react'
import { Link, useParams } from 'react-router'
import { Search } from 'lucide-react'
import { errorText } from '../api/client'
import { useMemory, useMemoryMutations, useProject, useProjectMutations, useProposals } from '../api/hooks'
import { LIMITS, type Fact, type MemoryFile, type Project, type SummaryEntry } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog, Empty, HelpTip, Notice } from '../ui'
import { ago } from '../lib/format'
import { Markdown } from '../components/Markdown'
import { Suggestions } from '../components/Suggestions'
import { useUnsaved } from './Project'

const PAGE = LIMITS.memoryPage

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

// ---- rules ----

function Rules({ project }: { project: Project }) {
  const m = useProjectMutations(project.id)
  const [editing, setEditing] = useState(false)
  const [text, setText] = useState(project.instructions)
  useUnsaved('rules', editing && text !== project.instructions)
  useEffect(() => {
    if (!editing) setText(project.instructions)
  }, [project.instructions, editing])
  const empty = project.instructions.trim() === ''
  return (
    <Card>
      <CardHeader title="Rules" help="memory.rules">
        {!editing && (
          <Button small onClick={() => setEditing(true)}>
            {empty ? 'Write rules' : 'Edit'}
          </Button>
        )}
      </CardHeader>
      <div className="card-body stack">
        {editing ? (
          <form
            className="stack"
            onSubmit={(e) => {
              e.preventDefault()
              m.patch.mutate({ instructions: text }, { onSuccess: () => setEditing(false) })
            }}
          >
            <div className="field">
              <label className="visually-hidden" htmlFor="project-rules">Rules</label>
              <textarea id="project-rules" rows={8} value={text} onChange={(e) => setText(e.target.value)} placeholder="For example: Run make test before you finish. Use the existing error type. Never edit generated files." />
            </div>
            {m.patch.isError && <Notice tone="error" role="alert">{errorText(m.patch.error)}</Notice>}
            <div className="row-end">
              <Button onClick={() => { setEditing(false); setText(project.instructions); m.patch.reset() }}>Cancel</Button>
              <Button variant="primary" type="submit" busy={m.patch.isPending} disabled={text === project.instructions}>Save</Button>
            </div>
          </form>
        ) : empty ? (
          <p className="muted">No rules yet. Write what every agent must know: how to check the work, what not to touch.</p>
        ) : (
          <p className="prewrap">{project.instructions}</p>
        )}
      </div>
    </Card>
  )
}

// ---- facts and notes ----

function NoteForm({ initial, label, onSave, onCancel, busy, error }: { initial: string; label: string; onSave: (body: string) => void; onCancel: () => void; busy: boolean; error: unknown }) {
  const [text, setText] = useState(initial)
  const over = text.length > LIMITS.fact
  const id = `note-${label.replace(/\s+/g, '-')}`
  useUnsaved(id, text !== initial)
  return (
    <form
      className="stack"
      onSubmit={(e) => {
        e.preventDefault()
        if (text.trim() && !over) onSave(text.trim())
      }}
    >
      <div className="field">
        <label className="visually-hidden" htmlFor={id}>{label}</label>
        <textarea id={id} rows={3} value={text} onChange={(e) => setText(e.target.value)} autoFocus />
        <div className={`field-hint${over ? ' text-red' : ''}`}>{text.length} of {LIMITS.fact} characters</div>
      </div>
      {error != null && <Notice tone="error" role="alert">{errorText(error)}</Notice>}
      <div className="row-end">
        <Button onClick={onCancel}>Cancel</Button>
        <Button variant="primary" type="submit" busy={busy} disabled={!text.trim() || over || text.trim() === initial}>Save</Button>
      </div>
    </form>
  )
}

function FactRow({ fact, projectId }: { fact: Fact; projectId: number }) {
  const m = useMemoryMutations(projectId)
  const [editing, setEditing] = useState(false)
  const [confirm, setConfirm] = useState(false)
  return (
    <li className="memory-row">
      {editing ? (
        <NoteForm
          initial={fact.body}
          label={`Edit note ${fact.id}`}
          busy={m.putFact.isPending}
          error={m.putFact.error}
          onCancel={() => { setEditing(false); m.putFact.reset() }}
          onSave={(body) => m.putFact.mutate({ id: fact.id, body }, { onSuccess: () => setEditing(false) })}
        />
      ) : (
        <>
          <div className="memory-main">
            <p className="prewrap">{fact.body}</p>
            <p className="sub">
              {fact.task ? <>from <Link to={`/tasks/${fact.task.id}`}>task #{fact.task.id}</Link></> : 'written by you'}, {ago(fact.updated_at)}
            </p>
          </div>
          <span className="row-gap">
            <Button small aria-label={`Edit note: ${fact.body.slice(0, 40)}`} onClick={() => setEditing(true)}>Edit</Button>
            <Button small variant="danger-text" aria-label={`Delete note: ${fact.body.slice(0, 40)}`} onClick={() => setConfirm(true)}>Delete</Button>
          </span>
        </>
      )}
      {confirm && (
        <ConfirmDialog
          title="Delete this note?"
          body={<p className="prewrap">{fact.body}</p>}
          confirmLabel="Delete note"
          busy={m.deleteFact.isPending}
          error={m.deleteFact.error}
          onClose={() => { setConfirm(false); m.deleteFact.reset() }}
          onConfirm={() => m.deleteFact.mutate(fact.id, { onSuccess: () => setConfirm(false) })}
        />
      )}
    </li>
  )
}

function FactsPage({ projectId, q, offset }: { projectId: number; q: string; offset: number }) {
  const mem = useMemory(projectId, { q, factsOffset: offset })
  if (!mem.data) return mem.isError ? <li><Notice tone="error" role="alert">{errorText(mem.error)}</Notice></li> : <li className="muted">Loading...</li>
  return (
    <>
      {mem.data.facts.map((f) => (
        <FactRow key={f.id} fact={f} projectId={projectId} />
      ))}
    </>
  )
}

function Facts({ projectId, q, total }: { projectId: number; q: string; total: number }) {
  const m = useMemoryMutations(projectId)
  const [adding, setAdding] = useState(false)
  const [pages, setPages] = useState(1)
  useEffect(() => setPages(1), [q])
  return (
    <Card>
      <CardHeader title="Facts and notes" help="memory.facts">
        {!adding && (
          <Button small onClick={() => setAdding(true)}>
            Add a note
          </Button>
        )}
      </CardHeader>
      <div className="card-body stack">
        {adding && (
          <NoteForm
            initial=""
            label="New note"
            busy={m.addFact.isPending}
            error={m.addFact.error}
            onCancel={() => { setAdding(false); m.addFact.reset() }}
            onSave={(body) => m.addFact.mutate(body, { onSuccess: () => setAdding(false) })}
          />
        )}
        {total === 0 ? (
          <p className="muted">{q ? `Nothing matches '${q}'.` : 'No facts yet. Agents suggest them after a task, or add a note yourself.'}</p>
        ) : (
          <ul className="memory-list">
            {Array.from({ length: pages }, (_, i) => (
              <FactsPage key={i} projectId={projectId} q={q} offset={i * PAGE} />
            ))}
          </ul>
        )}
        {total > pages * PAGE && (
          <div>
            <Button variant="text" onClick={() => setPages(pages + 1)}>
              Show {Math.min(PAGE, total - pages * PAGE)} more
            </Button>
          </div>
        )}
      </div>
    </Card>
  )
}

// ---- finished tasks ----

function SummaryRow({ s, projectId }: { s: SummaryEntry; projectId: number }) {
  const m = useMemoryMutations(projectId)
  const [confirm, setConfirm] = useState(false)
  const [all, setAll] = useState(false)
  // closed: the first paragraph, at most three lines of it
  const first = s.body.split('\n\n')[0]!
  const box = useRef<HTMLDivElement>(null)
  const [cut, setCut] = useState(false)
  useEffect(() => {
    const el = box.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const seen = new ResizeObserver(() => setCut(el.scrollHeight > el.clientHeight + 1))
    seen.observe(el)
    return () => seen.disconnect()
  }, [all, first])
  const more = all || first !== s.body || cut
  return (
    <li className="memory-row">
      <div className="memory-main">
        <p>
          <Link to={`/tasks/${s.task.id}`} className="strong">{s.title || s.task.title}</Link> <span className="muted">task #{s.task.id}, {ago(s.created_at)}</span>
        </p>
        {all ? <Markdown className="summary-body" text={s.body} /> : <div ref={box} className="summary-first"><Markdown text={first} /></div>}
        {more && (
          <Button small variant="text" aria-expanded={all} aria-label={`${all ? 'Show less' : 'Show all'} of the summary of task #${s.task.id}`} onClick={() => setAll(!all)}>
            {all ? 'Show less' : 'Show all'}
          </Button>
        )}
        {!s.in_prompts && <p className="sub">Not given to agents: nobody approved this result.</p>}
      </div>
      <Button small variant="danger-text" aria-label={`Remove task #${s.task.id} from memory`} onClick={() => setConfirm(true)}>
        Remove from memory
      </Button>
      {confirm && (
        <ConfirmDialog
          title="Remove from memory?"
          body={`The summary of task #${s.task.id} is hidden here and agents no longer get it. The task itself stays as it is.`}
          confirmLabel="Remove from memory"
          busy={m.removeSummary.isPending}
          error={m.removeSummary.error}
          onClose={() => { setConfirm(false); m.removeSummary.reset() }}
          onConfirm={() => m.removeSummary.mutate(s.task.id, { onSuccess: () => setConfirm(false) })}
        />
      )}
    </li>
  )
}

function SummariesPage({ projectId, q, offset }: { projectId: number; q: string; offset: number }) {
  const mem = useMemory(projectId, { q, tasksOffset: offset })
  if (!mem.data) return mem.isError ? <li><Notice tone="error" role="alert">{errorText(mem.error)}</Notice></li> : <li className="muted">Loading...</li>
  return (
    <>
      {mem.data.summaries.map((s) => (
        <SummaryRow key={s.task.id} s={s} projectId={projectId} />
      ))}
    </>
  )
}

function Summaries({ projectId, q, total }: { projectId: number; q: string; total: number }) {
  const [pages, setPages] = useState(1)
  useEffect(() => setPages(1), [q])
  return (
    <Card>
      <CardHeader title="Finished tasks" help="memory.tasks" />
      <div className="card-body stack">
        {total === 0 ? (
          <p className="muted">{q ? `Nothing matches '${q}'.` : 'No finished tasks yet. A short summary appears here after each completed task.'}</p>
        ) : (
          <ul className="memory-list">
            {Array.from({ length: pages }, (_, i) => (
              <SummariesPage key={i} projectId={projectId} q={q} offset={i * PAGE} />
            ))}
          </ul>
        )}
        {total > pages * PAGE && (
          <div>
            <Button variant="text" onClick={() => setPages(pages + 1)}>
              Show more
            </Button>
          </div>
        )}
      </div>
    </Card>
  )
}

// ---- copies of repository files ----

function FileRow({ f, projectId }: { f: MemoryFile; projectId: number }) {
  const m = useMemoryMutations(projectId)
  const [confirm, setConfirm] = useState(false)
  return (
    <li className="memory-row">
      <div className="memory-main">
        <details className="fold fold-flat">
          <summary>
            <code className="strong">{f.path}</code> <span className="muted">copied {ago(f.updated_at)}</span>
          </summary>
          <pre className="suggest-pre" tabIndex={0} aria-label={`Copy of ${f.path}`}>{f.body}</pre>
        </details>
      </div>
      <Button small variant="danger-text" aria-label={`Remove the copy of ${f.path}`} onClick={() => setConfirm(true)}>
        Remove copy
      </Button>
      {confirm && (
        <ConfirmDialog
          title={`Remove the copy of ${f.path}?`}
          body="Only the farm's copy is removed. The file in the repository stays."
          confirmLabel="Remove copy"
          busy={m.removeFile.isPending}
          error={m.removeFile.error}
          onClose={() => { setConfirm(false); m.removeFile.reset() }}
          onConfirm={() => m.removeFile.mutate(f.id, { onSuccess: () => setConfirm(false) })}
        />
      )}
    </li>
  )
}

// ---- suggesting facts ----

function FactSettings({ project }: { project: Project }) {
  const m = useProjectMutations(project.id)
  const current = project.facts_instructions || project.facts_instructions_default
  const [text, setText] = useState(current)
  useEffect(() => setText(current), [current])
  const dirty = text !== current
  useUnsaved('facts-text', dirty)
  return (
    <Card>
      <CardHeader title="Suggestions from tasks" help="memory.suggest" />
      <div className="card-body stack">
        <label className="check-row">
          <input type="checkbox" checked={project.suggest_facts} disabled={m.patch.isPending} onChange={(e) => m.patch.mutate({ suggest_facts: e.target.checked })} />
          <span className="strong">Ask agents to suggest facts</span>
        </label>
        <details className="fold">
          <summary>What agents are told</summary>
          <div className="stack fold-body">
            <div className="field">
              <label className="visually-hidden" htmlFor="facts-instructions">What agents are told when they suggest facts</label>
              <textarea id="facts-instructions" rows={8} value={text} onChange={(e) => setText(e.target.value)} />
              <div className="field-hint">{project.facts_instructions ? 'This project has its own text.' : 'This is the text of the farm.'}</div>
            </div>
            {m.patch.isError && <Notice tone="error" role="alert">{errorText(m.patch.error)}</Notice>}
            <div className="row-end">
              <Button disabled={!project.facts_instructions || m.patch.isPending} onClick={() => m.patch.mutate({ facts_instructions: '' })}>
                Use the text of the farm
              </Button>
              <Button
                variant="primary"
                busy={m.patch.isPending}
                disabled={!dirty || !text.trim()}
                onClick={() => m.patch.mutate({ facts_instructions: text.trim() === project.facts_instructions_default.trim() ? '' : text })}
              >
                Save
              </Button>
            </div>
          </div>
        </details>
      </div>
    </Card>
  )
}

// ---- the tab ----

function Memory({ project }: { project: Project }) {
  const [search, setSearch] = useState('')
  const q = useDebounced(search.trim(), 250)
  const mem = useMemory(project.id, { q })
  const proposals = useProposals(project.id)
  const searching = q !== ''
  const suggestions = proposals.data && (
    <Suggestions
      title={`Suggestions (${proposals.data.length})`}
      note="Nothing is saved until you approve it."
      items={proposals.data}
      projectId={project.id}
      canDecide
      showTask
    />
  )
  const results = (
    <Async query={mem} loading="Loading the memory...">
      {(d) => (
        <>
          <Facts projectId={project.id} q={q} total={d.facts_total} />
          <Summaries projectId={project.id} q={q} total={d.summaries_total} />
          {d.files.length > 0 && (
            <Card>
              <CardHeader title="Rules in the repository" help="memory.files" />
              <ul className="memory-list card-body">
                {d.files.map((f) => (
                  <FileRow key={f.id} f={f} projectId={project.id} />
                ))}
              </ul>
            </Card>
          )}
        </>
      )}
    </Async>
  )
  // a search filters the facts and the finished tasks, so its results come first; the suggestions wait below them
  return (
    <div className="stack-cards memory-tab">
      <div className="label-row memory-search">
        <label className="search">
          <Search size={15} aria-hidden="true" />
          <input type="search" placeholder="Search facts and finished tasks" aria-label="Search memory" value={search} onChange={(e) => setSearch(e.target.value)} />
        </label>
        <HelpTip id="memory.search" />
      </div>
      {/* keyed, so moving a block does not restart it (a rule being edited stays as it is) */}
      {(searching ? ['results', 'suggestions', 'rules'] : ['suggestions', 'rules', 'results']).map((k) => (
        <Fragment key={k}>{k === 'results' ? results : k === 'suggestions' ? suggestions : <Rules project={project} />}</Fragment>
      ))}
      <FactSettings project={project} />
    </div>
  )
}

export function ProjectMemoryPage() {
  const id = Number(useParams().id)
  const q = useProject(id)
  if (!Number.isFinite(id)) return <Empty title="This project does not exist" />
  return <Async query={q}>{(p) => <Memory project={p} />}</Async>
}
