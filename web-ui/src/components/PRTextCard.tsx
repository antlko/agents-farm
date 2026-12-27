import { useEffect, useImperativeHandle, useRef, useState, type Ref } from 'react'
import { ApiError, errorText } from '../api/client'
import { useCommitAuthors, usePRText, usePRTextMutations } from '../api/hooks'
import type { PRText, TaskDetail } from '../api/types'
import { Button, Card, CardHeader, Field, Notice } from '../ui'

/** What the Approve button asks the card: are there edits that are not saved, and save them. */
export interface PRTextHandle {
  dirty: () => boolean
  /** true when nothing was left to save, or the save worked */
  save: () => Promise<boolean>
}

interface Draft {
  title: string
  body: string
  commit_message: string
  author_id: number | null
}

const draftOf = (t: PRText): Draft => ({ title: t.title, body: t.body, commit_message: t.commit_message, author_id: t.author_id })

/** The card shows while the text can still change: the task waits for approval, or its pull request step failed. */
export function prTextWanted(t: Pick<TaskDetail, 'status' | 'human_reason' | 'steps'>): boolean {
  const pr = t.steps.find((s) => s.type === 'pull_request')
  if (!pr) return false
  if (t.status === 'needs_human' && t.human_reason === 'approval') return true
  return t.status === 'failed' && pr.status === 'error'
}

/**
 * The text of the pull request and the commit, and who commits. The farm writes the text; here a person may change it
 * before the approval. A draft that is not saved is never overwritten by a refetch.
 */
export function PRTextCard({ task, handleRef }: { task: TaskDetail; handleRef?: Ref<PRTextHandle> }) {
  const wanted = prTextWanted(task)
  const q = usePRText(task.id, wanted)
  const authors = useCommitAuthors()
  const m = usePRTextMutations(task.id)
  const [draft, setDraft] = useState<Draft | null>(null)
  const base = useRef<Draft | null>(null)
  const data = q.data

  const dirty = !!draft && !!base.current && (draft.title !== base.current.title || draft.body !== base.current.body || draft.commit_message !== base.current.commit_message || draft.author_id !== base.current.author_id)
  const dirtyRef = useRef(dirty)
  dirtyRef.current = dirty

  // a refetch brings the new text in only while the person has not changed anything
  useEffect(() => {
    if (!data) return
    const fresh = draftOf(data)
    const old = base.current
    base.current = fresh
    setDraft((cur) => {
      if (!cur || !old) return fresh
      const wasClean = cur.title === old.title && cur.body === old.body && cur.commit_message === old.commit_message && cur.author_id === old.author_id
      return wasClean ? fresh : cur
    })
  }, [data])

  const hasPR = data?.has_pull_request ?? true
  const textDirty = !!draft && !!base.current && (draft.title !== base.current.title || draft.body !== base.current.body || draft.commit_message !== base.current.commit_message)

  function save(): Promise<boolean> {
    if (!draft || !data || !dirtyRef.current) return Promise.resolve(true)
    const body = {
      author_id: draft.author_id,
      text: textDirty ? { title: draft.title, body: draft.body, commit_message: draft.commit_message } : null,
    }
    // the server trims the text: what it answers is the new saved state, and the draft is that
    return m.save.mutateAsync(body).then(
      (saved) => {
        base.current = draftOf(saved)
        setDraft(draftOf(saved))
        return true
      },
      () => false,
    )
  }
  const saveRef = useRef(save)
  saveRef.current = save
  useImperativeHandle(handleRef, () => ({ dirty: () => dirtyRef.current, save: () => saveRef.current() }), [])

  if (!wanted || !data || !data.editable || !draft) return null
  const err = m.save.error instanceof ApiError ? m.save.error : null
  const bot = authors.data?.bot
  const list = authors.data?.authors ?? []
  const set = (p: Partial<Draft>) => {
    if (m.save.isError) m.save.reset()
    setDraft({ ...draft, ...p })
  }

  return (
    <Card className="pr-text-card">
      <CardHeader title={hasPR ? 'Pull request' : 'Commit'} help="task.pr_text" />
      <form
        className="card-body stack"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        {hasPR && (
          <>
            <Field label="Title" htmlFor="pr-title" error={err?.fields.title}>
              <input id="pr-title" value={draft.title} maxLength={256} onChange={(e) => set({ title: e.target.value.replace(/[\r\n]+/g, ' ') })} />
            </Field>
            <Field label="Description" htmlFor="pr-body" error={err?.fields.body}>
              <textarea id="pr-body" rows={9} value={draft.body} onChange={(e) => set({ body: e.target.value })} />
            </Field>
          </>
        )}
        <Field label="Commit message" htmlFor="pr-commit" error={err?.fields.commit_message}>
          <textarea id="pr-commit" rows={hasPR ? 5 : 8} value={draft.commit_message} onChange={(e) => set({ commit_message: e.target.value })} />
        </Field>
        <Field label="Author" htmlFor="pr-author" help="task.commit_author" error={err?.fields.author_id}>
          <select id="pr-author" value={draft.author_id ?? ''} onChange={(e) => set({ author_id: e.target.value ? Number(e.target.value) : null })}>
            <option value="">{bot ? `${bot.name} (bot)` : 'Agent Farm (bot)'}</option>
            {list.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name} ({a.email})
              </option>
            ))}
          </select>
        </Field>
        {data.removed.length > 0 && (
          <Notice tone="warning" role="status">
            Left out of the text: {data.removed.join(', ')}.
          </Notice>
        )}
        {m.save.isError && !err?.fields.title && !err?.fields.body && !err?.fields.commit_message && !err?.fields.author_id && (
          <Notice tone="error" role="alert">
            {errorText(m.save.error)}
          </Notice>
        )}
        {m.reset.isError && (
          <Notice tone="error" role="alert">
            {errorText(m.reset.error)}
          </Notice>
        )}
        <div className="row-end">
          {data.edited && (
            <Button
              variant="text"
              busy={m.reset.isPending}
              onClick={() => m.reset.mutate(undefined, { onSuccess: (t) => setDraft(draftOf({ ...t, author_id: draft.author_id })) })}
            >
              Reset
            </Button>
          )}
          {dirty && (
            <Button variant="primary" type="submit" busy={m.save.isPending}>
              Save
            </Button>
          )}
        </div>
      </form>
    </Card>
  )
}
