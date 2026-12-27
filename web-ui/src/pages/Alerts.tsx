import { useState } from 'react'
import { Link } from 'react-router'
import { AlertTriangle, ChevronRight, CircleAlert, Search } from 'lucide-react'
import { useMarkAlertsRead, useOverview, useWorkers } from '../api/hooks'
import type { Alert } from '../api/types'
import { errorText } from '../api/client'
import { Button, Card, CopyCommand, Empty, ErrorState, FixHint, Loading, PageTitle } from '../ui'
import { alertDetail, alertGroups, type AlertFilter, type AlertGroup } from '../lib/alerts'
import { relativeTime } from '../lib/format'
import { useNow } from '../lib/useNow'

/** with more alerts than this, only the groups with an error start open */
const FEW = 10

/** "Run on that machine: curl ... | sh": the prose, then the command in a copy box. */
function Fix({ fix }: { fix: string }) {
  const m = /^(.*?)\s*(curl\s.+)$/.exec(fix.trim())
  if (!m) return <FixHint fix={fix} />
  return (
    <>
      {m[1] && <p className="fix-text">{m[1]}</p>}
      <CopyCommand command={m[2]!} />
    </>
  )
}

function Row({ a, name, now, onRead }: { a: Alert; name: string; now: Date; onRead?: (ids: string[]) => void }) {
  const error = a.severity === 'error'
  const detail = alertDetail(a, name)
  const age = relativeTime(a.since, now)
  return (
    <li>
      <span className={`alert-icon tone-${error ? 'error' : 'warning'}`}>
        {error ? <CircleAlert size={18} aria-hidden="true" /> : <AlertTriangle size={18} aria-hidden="true" />}
        <span className="visually-hidden">{error ? 'Error' : 'Warning'}</span>
      </span>
      <div className="alert-what">
        <p className="alert-title">{a.title}</p>
        {detail && <p className="sub">{detail}</p>}
        <p className="sub">{age === 'now' ? 'just now' : `since ${age}`}</p>
      </div>
      <div className="alert-fix">{a.fix && <Fix fix={a.fix} />}</div>
      {onRead && (
        <div className="alert-read">
          <Button small onClick={() => onRead([a.id])} aria-label={`Mark as read: ${a.title}`}>
            Mark as read
          </Button>
        </div>
      )}
    </li>
  )
}

function Group({ g, startOpen, now, onRead }: { g: AlertGroup; startOpen: boolean; now: Date; onRead?: (ids: string[]) => void }) {
  // what the person opened or closed wins over where the group started
  const [open, setOpen] = useState(startOpen)
  return (
    <Card className="alert-group-box">
      <details className="alert-group" open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
        <summary>
          <ChevronRight size={16} aria-hidden="true" />
          <h2>{g.name}</h2>
          <span className="muted">{g.alerts.length}</span>
        </summary>
        <ul className="alerts" aria-label={`Alerts of ${g.name}`}>
          {g.alerts.map((a, i) => (
            <Row key={`${a.id}-${i}`} a={a} name={g.name} now={now} onRead={onRead} />
          ))}
        </ul>
      </details>
      {g.workerId !== null && (
        <Link to={`/workers/${g.workerId}`} className="alert-group-link" aria-label={`Open worker ${g.name}`}>
          Open worker
        </Link>
      )}
    </Card>
  )
}

/** `/alerts`: every problem of the workers and of the farm that a person can fix, in one group for each worker. */
export function AlertsPage() {
  const now = useNow()
  const overview = useOverview()
  const workers = useWorkers()
  const [filter, setFilter] = useState<AlertFilter>('all')
  const [find, setFind] = useState('')
  const mark = useMarkAlertsRead()

  const failed = overview.isError && !overview.data ? overview : workers.isError && !workers.data ? workers : null
  if (failed || !overview.data || !workers.data)
    return (
      <>
        <PageTitle title="Alerts" help="control.alerts" />
        {failed ? <ErrorState error={failed.error} onRetry={() => void failed.refetch()} /> : <Loading />}
      </>
    )

  const every = overview.data.alerts
  const all = every.filter((a) => !a.read)
  const readCount = every.length - all.length
  const errors = all.filter((a) => a.severity === 'error').length
  const groups = alertGroups(every, workers.data, filter, find)
  const shown = groups.reduce((n, g) => n + g.alerts.length, 0)
  const searching = find.trim() !== ''
  const reading = filter === 'read'
  const chips: { key: AlertFilter; label: string; count: number }[] = [
    { key: 'all', label: 'All', count: all.length },
    { key: 'error', label: 'Errors', count: errors },
    { key: 'warning', label: 'Warnings', count: all.length - errors },
    ...(readCount > 0 ? [{ key: 'read' as const, label: 'Read', count: readCount }] : []),
  ]
  const onRead = (ids: string[]) => mark.mutate(ids)
  const markShown = () => onRead(groups.flatMap((g) => g.alerts.map((a) => a.id)))
  return (
    <>
      <PageTitle title="Alerts" help="control.alerts" />
      {every.length === 0 ? (
        <Card>
          <Empty title="Nothing needs attention." />
        </Card>
      ) : (
        <div className="alerts-page">
          <div className="alerts-tools">
            <div className="row-gap" role="group" aria-label="Kind">
              {chips.map((c) => (
                <button key={c.key} type="button" className="chip" aria-pressed={filter === c.key} onClick={() => setFilter(c.key)}>
                  {c.label} <span className="chip-count">{c.count}</span>
                </button>
              ))}
            </div>
            <label className="search">
              <Search size={15} aria-hidden="true" />
              <input type="search" placeholder="Find a worker or a problem" aria-label="Find in alerts" value={find} onChange={(e) => setFind(e.target.value)} />
            </label>
            {!reading && shown > 0 && (
              <Button small busy={mark.isPending} onClick={markShown}>
                Mark all as read
              </Button>
            )}
            {mark.isError && (
              <p className="field-error" role="alert">
                {errorText(mark.error)}
              </p>
            )}
            <span className="visually-hidden" role="status">
              {shown === (reading ? readCount : all.length) ? '' : `${shown} of ${reading ? readCount : all.length} alerts`}
            </span>
          </div>
          {groups.length === 0 ? (
            <Card>
              {all.length === 0 && !reading && !searching ? (
                <Empty title="Everything is read." />
              ) : (
                <Empty
                  title="No alerts match."
                  action={
                    <Button
                      onClick={() => {
                        setFind('')
                        setFilter(reading ? 'read' : 'all')
                      }}
                    >
                      Show all
                    </Button>
                  }
                />
              )}
            </Card>
          ) : (
            // a search opens what it found; without it the groups go back to where they started
            groups.map((g) => (
              <Group key={`${g.workerId ?? 'farm'}-${searching}`} g={g} startOpen={searching || g.hasError || shown <= FEW} now={now} onRead={reading ? undefined : onRead} />
            ))
          )}
        </div>
      )}
    </>
  )
}
