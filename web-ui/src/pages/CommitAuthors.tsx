import { useState } from 'react'
import { ApiError, errorText } from '../api/client'
import { useCommitAuthorMutations, useCommitAuthors } from '../api/hooks'
import type { CommitAuthor } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog, Empty, Field, HelpTip, Notice } from '../ui'

function AddForm({ onDone }: { onDone?: () => void }) {
  const { add } = useCommitAuthorMutations()
  const [name, setName] = useState('')
  const [email, setEmail] = useState('')
  const err = add.error instanceof ApiError ? add.error : null
  return (
    <Card>
      <CardHeader title="Add an author" />
      <form
        className="card-body stack"
        onSubmit={(e) => {
          e.preventDefault()
          add.mutate(
            { name: name.trim(), email: email.trim() },
            {
              onSuccess: () => {
                setName('')
                setEmail('')
                onDone?.()
              },
            },
          )
        }}
      >
        <Field label="Author name" htmlFor="ca-name" error={err?.fields.name}>
          <input id="ca-name" value={name} maxLength={100} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Author email" htmlFor="ca-email" error={err?.fields.email}>
          <input id="ca-email" type="text" inputMode="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        {add.isError && !err?.fields.name && !err?.fields.email && (
          <Notice tone="error" role="alert">
            {errorText(add.error)}
          </Notice>
        )}
        <div className="row-end">
          <Button variant="primary" type="submit" busy={add.isPending}>
            Add author
          </Button>
        </div>
      </form>
    </Card>
  )
}

function AuthorRow({ author }: { author: CommitAuthor }) {
  const { remove } = useCommitAuthorMutations()
  const [confirm, setConfirm] = useState(false)
  return (
    <li className="repo-item">
      <div className="repo-item-head">
        <div>
          <span className="strong">{author.name}</span>
          <span className="sub mono">{author.email}</span>
        </div>
        <span className="row-gap">
          <Button small variant="danger-text" onClick={() => setConfirm(true)} aria-label={`Delete ${author.name}`}>
            Delete
          </Button>
        </span>
      </div>
      {confirm && (
        <ConfirmDialog
          title={`Delete ${author.name}?`}
          body="Tasks that use this author go back to the farm's own author. Commits that were pushed keep their author."
          confirmLabel="Delete author"
          busy={remove.isPending}
          error={remove.error}
          onClose={() => setConfirm(false)}
          onConfirm={() => remove.mutate(author.id, { onSuccess: () => setConfirm(false) })}
        />
      )}
    </li>
  )
}

/** A section of the Connections page: who the farm commits as, besides its own author. */
export function CommitAuthorsSection() {
  const q = useCommitAuthors()
  const [adding, setAdding] = useState(false)
  return (
    <section className="page-section" aria-labelledby="commit-authors-title">
      <div className="section-head">
        <div className="title-row">
          <h2 id="commit-authors-title">Commit authors</h2>
          <HelpTip id="connections.authors" />
        </div>
        {q.data && q.data.authors.length > 0 && !adding && (
          <Button variant="primary" onClick={() => setAdding(true)}>
            Add author
          </Button>
        )}
      </div>
      <Async query={q}>
        {(data) => (
          <div className="stack-cards">
            {data.authors.length === 0 ? (
              <>
                <Card>
                  <Empty title="No author added">Commits are made as {data.bot.name} until you add yourself or someone else.</Empty>
                </Card>
                <AddForm />
              </>
            ) : (
              <>
                <Card>
                  <CardHeader title="Authors" />
                  <div className="card-body">
                    <ul className="repo-list">
                      {data.authors.map((a) => (
                        <AuthorRow key={a.id} author={a} />
                      ))}
                    </ul>
                  </div>
                </Card>
                {adding && <AddForm onDone={() => setAdding(false)} />}
              </>
            )}
          </div>
        )}
      </Async>
    </section>
  )
}
