import { useEffect, useMemo, useState } from 'react'
import { errorText } from '../api/client'
import { useAnswer } from '../api/hooks'
import type { Question, TaskDetail } from '../api/types'
import { Button, Notice } from '../ui'
import { Markdown } from './Markdown'

/** What is sent when the user lets the agent decide. The server stores it as the answer. */
export const DECIDE_YOURSELF = 'Decide yourself: choose the most reasonable option and record it under Decisions in the report.'

type Choice = { kind: 'option'; index: number } | { kind: 'other' } | { kind: 'self' }
interface Draft {
  choice: Choice | null
  other: string
}
const EMPTY: Draft = { choice: null, other: '' }

export function draftKey(task: Pick<TaskDetail, 'id'>, questions: Question[]): string {
  return `farm:answers:${task.id}:${questions.map((q) => q.title).join('|').slice(0, 200)}`
}

function loadDrafts(key: string, n: number): Draft[] {
  try {
    const v = JSON.parse(localStorage.getItem(key) ?? 'null') as Draft[] | null
    if (Array.isArray(v) && v.length === n) return v
  } catch {
    /* a broken draft is not worth a crash */
  }
  return Array.from({ length: n }, () => EMPTY)
}

/** The answer text of one question, or '' while it is not answered. */
export function answerOf(q: Question, d: Draft): string {
  const c = d.choice
  if (!c) return ''
  if (c.kind === 'self') return DECIDE_YOURSELF
  if (c.kind === 'other') return d.other.trim()
  return q.options[c.index] ?? ''
}

/** A task with no parsed questions (an older one): the raw text becomes one question. */
export function fallbackQuestions(raw: string | null): Question[] {
  const text = (raw ?? '').trim()
  const first = text.split('\n').find((l) => l.trim()) ?? 'The agent has a question'
  const title = first.replace(/^[#>*\s-]+/, '').replace(/[*_`]/g, '').slice(0, 80) || 'The agent has a question'
  return [{ title, details: text === first.trim() ? '' : text, options: [], recommended: null }]
}

function QuestionDetails({ q }: { q: Question }) {
  if (!q.details.trim()) return null
  return (
    <details className="q-details">
      <summary>Details</summary>
      <Markdown text={q.details} />
    </details>
  )
}

/** Above the tracker. Editable while the agent waits for answers; read only when the task is blocked. */
export function QuestionCard({ task }: { task: TaskDetail }) {
  const waiting = task.actions.includes('answer')
  const parsed = task.questions.length > 0
  const questions = useMemo(() => (parsed ? task.questions : fallbackQuestions(task.question)), [parsed, task.questions, task.question])
  const key = draftKey(task, questions)
  const [drafts, setDrafts] = useState<Draft[]>(() => loadDrafts(key, questions.length))
  const m = useAnswer(task.id)
  const [lastKey, setLastKey] = useState(key)
  if (lastKey !== key) {
    // another set of questions (the agent asked again): start from its own draft
    setLastKey(key)
    setDrafts(loadDrafts(key, questions.length))
  }
  useEffect(() => {
    if (!waiting) return
    try {
      if (drafts.every((d) => d.choice === null && !d.other)) localStorage.removeItem(key)
      else localStorage.setItem(key, JSON.stringify(drafts))
    } catch {
      /* storage may be full or blocked */
    }
  }, [drafts, key, waiting])

  const asked = [...task.steps].reverse().find((s) => s.runs.some((r) => r.question !== null))
  const answers = questions.map((q, i) => answerOf(q, drafts[i] ?? EMPTY))
  const done = answers.filter(Boolean).length
  const many = questions.length > 1
  const heading = waiting
    ? many ? `The agent has ${questions.length} questions` : 'The agent has a question'
    : many ? `The agent could not continue: ${questions.length} questions` : 'The agent could not continue'

  function setDraft(i: number, d: Partial<Draft>) {
    setDrafts((all) => all.map((x, j) => (j === i ? { ...x, ...d } : x)))
  }
  function send() {
    if (done < questions.length || m.isPending) return
    const body = parsed ? { answers } : { text: answers[0]! }
    m.mutate(body, {
      onSuccess: () => {
        try {
          localStorage.removeItem(key)
        } catch {
          /* ignore */
        }
      },
    })
  }

  return (
    <section
      className={`qcard${waiting ? '' : ' qcard-readonly'}`}
      aria-labelledby="qcard-title"
      onKeyDown={(e) => {
        if (waiting && e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
          e.preventDefault()
          send()
        }
      }}
    >
      <header className="qcard-head">
        <h2 id="qcard-title">{heading}</h2>
        {asked && <span className="muted">{asked.name}</span>}
      </header>
      {!waiting && <p className="muted qcard-note">The agent cannot get answers any more. These are the options it listed. Send the task back with a note, or retry it.</p>}
      <form
        onSubmit={(e) => {
          e.preventDefault()
          send()
        }}
      >
        {questions.map((q, i) => {
          const d = drafts[i] ?? EMPTY
          const name = `q${i}`
          return (
            <fieldset key={i} className="q-item" disabled={!waiting || m.isPending}>
              <legend>
                <span className="q-no">{i + 1}</span> {q.title}
              </legend>
              <QuestionDetails q={q} />
              {waiting && (
                <div className="q-choices">
                  {q.options.map((o, oi) => (
                    <label key={oi} className="q-choice">
                      <input type="radio" name={name} checked={d.choice?.kind === 'option' && d.choice.index === oi} onChange={() => setDraft(i, { choice: { kind: 'option', index: oi } })} />
                      <span>
                        {o}
                        {q.recommended === oi && <span className="q-rec"> (recommended)</span>}
                      </span>
                    </label>
                  ))}
                  <label className="q-choice">
                    <input type="radio" name={name} checked={d.choice?.kind === 'other'} onChange={() => setDraft(i, { choice: { kind: 'other' } })} />
                    <span>Other</span>
                  </label>
                  {d.choice?.kind === 'other' && (
                    <textarea
                      className="q-other"
                      rows={2}
                      aria-label={`Your answer to: ${q.title}`}
                      value={d.other}
                      onChange={(e) => setDraft(i, { other: e.target.value })}
                      autoFocus
                    />
                  )}
                  <label className="q-choice">
                    <input type="radio" name={name} checked={d.choice?.kind === 'self'} onChange={() => setDraft(i, { choice: { kind: 'self' } })} />
                    <span>Decide yourself</span>
                  </label>
                </div>
              )}
              {!waiting && q.options.length > 0 && (
                <ul className="q-options">
                  {q.options.map((o, oi) => (
                    <li key={oi}>
                      {o}
                      {q.recommended === oi ? ' (recommended)' : ''}
                    </li>
                  ))}
                </ul>
              )}
            </fieldset>
          )
        })}
        {waiting && (
          <footer className="qcard-foot">
            <span className="muted" role="status">
              {done} of {questions.length} answered
            </span>
            <Button variant="primary" type="submit" busy={m.isPending} disabled={done < questions.length}>
              {many ? 'Send answers' : 'Send answer'}
            </Button>
          </footer>
        )}
      </form>
      {m.isError && (
        <Notice tone="error" role="alert">
          {errorText(m.error)}
        </Notice>
      )}
    </section>
  )
}
