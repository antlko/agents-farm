import { useState } from 'react'
import { ApiError, errorText } from '../api/client'
import { useTaskAction } from '../api/hooks'
import type { TaskAction, TaskDetail } from '../api/types'
import { Button, HelpTip, Notice } from '../ui'
import { actionLabel, approvedText, orderedActions } from '../lib/status'
import { useNow } from '../lib/useNow'

/** "Creating PR in 8 s", "Starting Code in 8 s": the seconds left while the server waits out the undo window. */
export function undoCountdown(approveAt: string | null, now: Date): number | null {
  if (!approveAt) return null
  return Math.max(0, Math.ceil((new Date(approveAt).getTime() - now.getTime()) / 1000))
}

const NO_BODY: Partial<Record<TaskAction, string>> = {
  undo_approve: 'undo-approve',
  retry: 'retry',
  cancel: 'cancel',
}

/** beforeApprove saves what the person edited on the page first; Approve goes on only when it answers true. */
export function TaskActions({ task, beforeApprove }: { task: TaskDetail; beforeApprove?: () => Promise<boolean> }) {
  const m = useTaskAction(task.id)
  const [panel, setPanel] = useState<'send_back' | null>(null)
  const [confirmCancel, setConfirmCancel] = useState(false)
  const [text, setText] = useState('')
  const counting = task.actions.includes('undo_approve')
  const now = useNow(counting ? 1000 : 60_000)
  const left = counting ? undoCountdown(task.approve_at, now) : null
  const actions = orderedActions(task.actions).filter((a) => a !== 'answer') // answers go through the question card

  function run(path: string, body?: unknown) {
    m.mutate({ path, body })
  }
  function submitText(kind: 'send_back') {
    if (!text.trim() || kind !== 'send_back') return
    m.mutate({ path: 'send-back', body: { text: text.trim() } }, { onSuccess: () => { setPanel(null); setText('') } })
  }

  const diffChanged = m.error instanceof ApiError && m.error.code === 'diff_changed'

  if (actions.length === 0) return null
  return (
    <div className="task-actions">
      <div className="action-row">
        {actions.map((a) => {
          if (a === 'approve') {
            return (
              <Button
                key={a}
                variant="primary"
                busy={m.isPending}
                // '' = there are no changes: a plan, or a report
                onClick={() => {
                  const go = () => run('approve', { patch_sha256: task.patch_sha256 ?? '' })
                  if (!beforeApprove) return go()
                  void beforeApprove().then((ok) => ok && go())
                }}
              >
                {actionLabel(a, task)}
              </Button>
            )
          }
          if (a === 'undo_approve') {
            return (
              <span key={a} className="undo">
                <span role="status">{approvedText(task)} in {left ?? 0} s</span>
                <Button busy={m.isPending} onClick={() => run(NO_BODY[a]!)}>
                  Undo
                </Button>
              </span>
            )
          }
          if (a === 'send_back') {
            return (
              <Button key={a} aria-expanded={panel === a} onClick={() => { setConfirmCancel(false); setPanel(panel === a ? null : a) }}>
                {actionLabel(a, task)}
              </Button>
            )
          }
          if (a === 'cancel') {
            return (
              <Button key={a} variant="text" aria-expanded={confirmCancel} onClick={() => { setPanel(null); setConfirmCancel(!confirmCancel) }}>
                {actionLabel(a, task)}
              </Button>
            )
          }
          if (a === 'wait_for_worker') {
            return (
              <Button key={a} busy={m.isPending} onClick={() => run('worker-lost', { action: 'wait' })}>
                {actionLabel(a, task)}
              </Button>
            )
          }
          if (a === 'retry_elsewhere') {
            return (
              <Button key={a} variant="primary" busy={m.isPending} onClick={() => run('worker-lost', { action: 'retry' })}>
                {actionLabel(a, task)}
              </Button>
            )
          }
          return (
            <Button key={a} variant="primary" busy={m.isPending} onClick={() => run(NO_BODY[a] ?? a)}>
              {actionLabel(a, task)}
            </Button>
          )
        })}
      </div>
      {confirmCancel && actions.includes('cancel') && (
        <Notice tone="warning" role="alertdialog" title="Cancel this task?">
          <p>
            The work done so far is discarded and the task cannot be restarted. This cannot be undone.
            {task.pr_url ? ' The pull request stays open.' : task.branch ? ' The branch stays in the repository.' : ''}
          </p>
          <div className="row-end">
            <Button onClick={() => setConfirmCancel(false)}>Keep task</Button>
            <Button variant="primary" busy={m.isPending} onClick={() => run('cancel')}>
              Yes, cancel task
            </Button>
          </div>
        </Notice>
      )}
      {panel && (
        <form
          className="stack action-form"
          onSubmit={(e) => {
            e.preventDefault()
            submitText(panel)
          }}
        >
          <div className="label-row">
            <label className="field-label" htmlFor="action-text">
              What should the agent change?
            </label>
            <HelpTip id="task.send_back" />
          </div>
          <textarea id="action-text" rows={3} value={text} onChange={(e) => setText(e.target.value)} autoFocus />
          <div className="row-end">
            <Button onClick={() => setPanel(null)}>Cancel</Button>
            <Button variant="primary" type="submit" busy={m.isPending} disabled={!text.trim()}>
              Send back
            </Button>
          </div>
        </form>
      )}
      {m.isError &&
        (diffChanged ? (
          <Notice tone="warning" role="alert" title="The changes were updated">
            They changed while you were reading them. Read the new changes, then press {actionLabel('approve', task)} again.
          </Notice>
        ) : (
          <Notice tone="error" role="alert">
            {errorText(m.error)}
          </Notice>
        ))}
    </div>
  )
}
