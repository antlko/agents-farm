import { useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { Check, X } from 'lucide-react'
import { errorText } from '../api/client'
import { useProjects, useTextMutations, useTexts } from '../api/hooks'
import { LIMITS, type SharedText } from '../api/types'
import { LineDiff } from '../components/LineDiff'
import { TextEditor } from '../components/TextEditor'
import { fieldsOf } from '../lib/agentSync'
import { anchorOf } from '../lib/anchor'
import { useLeaveGuard } from '../lib/leaveGuard'
import { useMedia } from '../lib/useMedia'
import type { Token } from '../lib/yamlTokens'
import { Async, Button, Card, ConfirmDialog, Empty, HelpTip, LinkButton, Notice, PageTitle } from '../ui'
import { AgentTabs } from './Agents'

/** These texts also keep planted instructions from working; the server says the same when files change them. */
const PROTECTIVE = ['memory', 'test-rules', 'function-start']

const plain = (src: string): Token[][] => src.split('\n').map((text) => (text === '' ? [] : [{ kind: 'block', text }]))
const lowerFirst = (s: string) => s.charAt(0).toLowerCase() + s.slice(1)

function mark(t: SharedText): string {
  return t.missing.length > 0 ? 'Needs an update' : t.changed ? 'Changed' : ''
}

/** `/agents/texts#<key>`: the texts the farm adds to prompts (spec 8.7). */
export function SharedTextsPage() {
  const q = useTexts()
  return (
    <div className="texts-page">
      <PageTitle title="Shared texts" help="texts.page">
        <LinkButton to="/pipelines/files">Files</LinkButton>
      </PageTitle>
      <AgentTabs />
      <Async query={q}>{(list) => <Texts list={list} />}</Async>
    </div>
  )
}

function Texts({ list }: { list: SharedText[] }) {
  const { hash } = useLocation()
  const nav = useNavigate()
  const wide = useMedia('(min-width: 900px)')
  /** what was typed and not saved, by key: choosing another text does not lose it */
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const drop = (key: string) => setDrafts(({ [key]: _gone, ...rest }) => rest)
  /** `body` is stored now. What was typed since then stays. */
  const stored = (key: string, body: string) => setDrafts((d) => (d[key] === body ? (({ [key]: _gone, ...rest }) => rest)(d) : d))
  const unsaved = (t: SharedText) => drafts[t.key] !== undefined && drafts[t.key] !== t.body
  useLeaveGuard(list.some(unsaved))

  const key = anchorOf(hash)
  const text = key ? list.find((t) => t.key === key) : list[0]
  const groups = [...new Set(list.map((t) => t.group))].map((g) => ({ name: g, texts: list.filter((t) => t.group === g) }))
  // a link from another page may name a text at the end of the list
  const index = useRef<HTMLElement>(null)
  useEffect(() => {
    const link = index.current?.querySelector<HTMLElement>('[aria-current]')
    const box = index.current?.parentElement
    if (!link || !box) return
    // only the list scrolls, not the page
    const top = link.offsetTop
    if (top < box.scrollTop || top + link.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTop = top - box.clientHeight / 2
  }, [text?.key, wide])
  const marks = (t: SharedText) => [mark(t), unsaved(t) ? 'Not saved' : ''].filter(Boolean)
  return (
    <div className="texts-layout">
      {wide ? (
        <Card className="texts-list">
          <nav aria-label="Shared texts" ref={index}>
            {groups.map((g) => (
              <section key={g.name} aria-label={g.name}>
                <h2>{g.name}</h2>
                <ul>
                  {g.texts.map((t) => (
                    <li key={t.key}>
                      <Link to={`#${t.key}`} aria-current={t === text ? 'true' : undefined}>
                        <span>{t.title}</span>
                        {marks(t).map((m) => (
                          <span key={m} className={`tag${m === 'Needs an update' ? ' tag-amber' : ' tag-changed'}`}>
                            {m}
                          </span>
                        ))}
                      </Link>
                    </li>
                  ))}
                </ul>
              </section>
            ))}
          </nav>
        </Card>
      ) : (
        <select aria-label="Shared text" value={text?.key ?? ''} onChange={(e) => nav(`#${e.target.value}`)}>
          {!text && <option value="">Choose a text</option>}
          {groups.map((g) => (
            <optgroup key={g.name} label={g.name}>
              {g.texts.map((t) => (
                <option key={t.key} value={t.key}>
                  {[t.title, ...marks(t).map((m) => `(${lowerFirst(m)})`)].join(' ')}
                </option>
              ))}
            </optgroup>
          ))}
        </select>
      )}
      <Card>
        {text ? (
          <TextForm key={text.key} text={text} body={drafts[text.key] ?? text.body} dirty={unsaved(text)} onChange={(v) => setDrafts((d) => ({ ...d, [text.key]: v }))} onDrop={() => drop(text.key)} onStored={(body) => stored(text.key, body)} />
        ) : (
          <Empty title={`There is no shared text '${key}'`}>Choose one from the list.</Empty>
        )}
      </Card>
    </div>
  )
}

function TextForm({ text, body, dirty, onChange, onDrop, onStored }: { text: SharedText; body: string; dirty: boolean; onChange: (v: string) => void; onDrop: () => void; onStored: (body: string) => void }) {
  const m = useTextMutations()
  const [confirm, setConfirm] = useState(false)
  const lacks = text.required.filter((r) => !body.includes(r.text))
  const tooLong = new TextEncoder().encode(body).length > LIMITS.sharedText
  const refused = m.put.isError ? (fieldsOf(m.put.error)?.body ?? errorText(m.put.error)) : ''
  return (
    <>
      <header className="card-header">
        <h2>{text.title}</h2>
        <span className="card-note">Used in: {lowerFirst(text.when)}</span>
      </header>
      {text.missing.length > 0 && !dirty && (
        <div className="pad">
          <Notice tone="warning" title="This text needs an update">
            The farm uses its built-in text until you add {text.missing.map((t) => t.text).join(', ')}.
          </Notice>
        </div>
      )}
      <TextEditor
        label={text.title}
        value={body}
        onChange={(v) => {
          if (m.put.isError || m.put.isSuccess) m.put.reset()
          onChange(v)
        }}
        tokenize={plain}
        describedBy="text-must"
        wrap
      />
      <div className="pad stack" id="text-must">
        {text.required.length > 0 && (
          <div className="field">
            <div className="label-row">
              <h3>What must stay</h3>
              <HelpTip id="texts.must" />
            </div>
            <ul className="tokens">
              {text.required.map((r) => {
                const there = !lacks.includes(r)
                return (
                  <li key={r.text} className={there ? '' : 'text-red'}>
                    {there ? <Check size={16} aria-hidden="true" className="text-green" /> : <X size={16} aria-hidden="true" />}
                    <span>
                      <code>{r.text}</code> {there ? '' : 'is missing: '}
                      <span className={there ? 'muted' : ''}>{r.why}</span>
                    </span>
                  </li>
                )
              })}
            </ul>
          </div>
        )}
        {PROTECTIVE.includes(text.key) && <p className="text-amber">This text also protects the agent from instructions hidden in notes, pages and files. Keep that part.</p>}
        {text.key === 'facts' && <FactsOfProjects />}
        {tooLong && (
          <p className="field-error" role="alert">
            The text is too long (at most 16 KB).
          </p>
        )}
        {refused && (
          <Notice tone="error" role="alert">
            {refused}
          </Notice>
        )}
        <div className="row-gap">
          <Button variant="primary" busy={m.put.isPending} disabled={!dirty || lacks.length > 0 || tooLong} onClick={() => m.put.mutate({ key: text.key, body }, { onSuccess: () => onStored(body) })}>
            Save
          </Button>
          {(text.changed || dirty) && (
            <Button variant="danger-text" onClick={() => setConfirm(true)}>
              Reset to the built-in text
            </Button>
          )}
          <span role="status">
            {m.put.isSuccess && !dirty ? <span className="text-green">Saved</span> : dirty && lacks.length > 0 ? <span className="text-red">Put the missing words back to save.</span> : null}
          </span>
        </div>
      </div>
      {confirm && (
        <ConfirmDialog
          title="Reset to the built-in text?"
          body={
            <div className="stack">
              <p>Your text is lost. This is what changes:</p>
              <LineDiff before={body} after={text.default} />
            </div>
          }
          confirmLabel="Reset"
          busy={m.reset.isPending}
          error={m.reset.error}
          onClose={() => {
            setConfirm(false)
            m.reset.reset()
          }}
          onConfirm={() => {
            const done = () => {
              onDrop()
              setConfirm(false)
            }
            if (!text.changed) return done() // only typed here, never saved
            m.reset.mutate(text.key, { onSuccess: done })
          }}
        />
      )}
    </>
  )
}

/** The one shared text a project may replace: its own is on the project's Memory page. */
function FactsOfProjects() {
  const own = (useProjects().data ?? []).filter((p) => p.facts_instructions)
  if (own.length === 0) return <p>A project can have its own version: open the project, Memory.</p>
  return (
    <p>
      Projects with their own version:{' '}
      {own.map((p, i) => (
        <span key={p.id}>
          {i > 0 && ', '}
          <Link to={`/projects/${p.id}/memory`}>{p.name}</Link>
        </span>
      ))}
    </p>
  )
}
