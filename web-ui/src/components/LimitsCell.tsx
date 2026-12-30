import { useState } from 'react'
import type { ProfileInfo, ProfileLimits, Worker } from '../api/types'
import { Dialog, HelpTip } from '../ui'
import { ago } from '../lib/format'
import { harnessLabel, profileCell } from '../lib/status'
import { barTone, cellBars, cellLabel, cellNotes, creditsText, creditsUsed, hasReset, noLimitsText, percentText, resetText, statusText, usdText, windowName } from '../lib/limits'

const OLD_AFTER_MS = 60 * 60 * 1000

/** A thin bar: grey below 60%, amber below 80%, red from 80%. */
export function LimitBar({ percent, label }: { percent: number; label: string }) {
  return (
    <span className="limit-bar" role="img" aria-label={label}>
      <i className={`limit-fill tone-${barTone(percent)}`} style={{ width: `${Math.min(100, Math.max(0, percent))}%` }} />
    </span>
  )
}

/**
 * The Claude / Codex cell of a worker. A ready or limited profile is a button that opens what the farm knows about the
 * limits of that sign-in; the cell keeps "Ready" when nothing is known. The numbers come from this farm's own runs only.
 * An offline worker is never "Ready": its sign-in was true when it was last seen.
 */
export function LimitsCell({ worker, profile, now }: { worker: Worker; profile: ProfileInfo | undefined; now: Date }) {
  const [open, setOpen] = useState(false)
  const harness = profile?.harness === 'codex' ? 'codex' : 'claude'
  const known = profileCell({ profiles: profile ? [profile] : [] }, harness, now)
  const c = profile && worker.status === 'offline' ? { text: 'Offline', tone: 'neutral' as const } : known
  if (!profile || (profile.status !== 'ready' && profile.status !== 'limit_reached')) {
    return <span className={`profile-cell tone-${c.tone}`}>{c.text}</span>
  }
  const bars = cellBars(profile.limits, now)
  const notes = cellNotes(profile.limits, now)
  // a figure from an earlier run is drawn faded, so it is not read as a live one
  const seen = profile.limits?.observed_at
  const age = seen && now.getTime() - Date.parse(seen) > OLD_AFTER_MS ? `As of ${ago(seen, now)}` : ''
  const said = [bars.length ? cellLabel(bars) : '', ...notes.map((n) => `${n.name} ${n.text}`)].filter(Boolean).join(', ')
  return (
    <>
      <button
        type="button"
        className="limit-cell"
        aria-haspopup="dialog"
        aria-label={`${harnessLabel(profile.harness)}: ${c.text}${said ? `. ${said}` : ''}${said && age ? `. ${age}` : ''}. Show details`}
        title={said && age ? age : undefined}
        onClick={() => setOpen(true)}
      >
        <span className={`profile-cell tone-${c.tone}`}>{c.text}</span>
        {bars.map((b) => (
          <span className={age ? 'limit-line is-old' : 'limit-line'} key={b.name}>
            <span className="limit-name">{b.name}</span>
            <LimitBar percent={b.percent} label={`${b.name} ${percentText(b.percent)}`} />
            <span className="limit-pct">{percentText(b.percent)}</span>
          </span>
        ))}
        {notes.map((n) => (
          <span className="limit-note" key={n.name}>
            {n.name} {n.text}
          </span>
        ))}
      </button>
      {open && <LimitsDialog worker={worker} profile={profile} now={now} onClose={() => setOpen(false)} />}
    </>
  )
}

export function LimitsDialog({ worker, profile, now, onClose }: { worker: Worker; profile: ProfileInfo; now: Date; onClose: () => void }) {
  const l: ProfileLimits | null = profile.limits
  // an older farm-node does not read the numbers Claude sends in normal use
  const missing = profile.harness === 'claude' && profile.auth === 'subscription' && !l?.windows.some((w) => w.percent != null && !hasReset(w, now))
  const costed = worker.cost.last_24h_usd > 0 || worker.cost.last_7d_usd > 0
  return (
    <Dialog title={`${harnessLabel(profile.harness)} on ${worker.name}`} onClose={onClose}>
      <div className="limits-dialog">
        {l && l.windows.length > 0 ? (
          <ul className="limit-list">
            {l.windows.map((w) => hasReset(w, now) ? (
              <li key={`${w.kind}:${w.label}`}>
                <div className="limit-head">
                  <span className="strong">{windowName(w)}</span>
                </div>
                <div className="sub">Reset since it was reported. New numbers after the next run.</div>
              </li>
            ) : (
              <li key={`${w.kind}:${w.label}`}>
                <div className="limit-head">
                  <span className="strong">{windowName(w)}</span>
                  <span className="limit-now">
                    <span className="muted">{resetText(w.resets_at, now)}</span>
                    {w.percent != null && <span className="limit-pct">{percentText(w.percent)}</span>}
                  </span>
                </div>
                {w.percent != null && <LimitBar percent={w.percent} label={`${windowName(w)} ${percentText(w.percent)}`} />}
                {w.percent == null && <div className="sub">No number reported</div>}
                {statusText(w.status) && <div className="sub">{statusText(w.status)}</div>}
              </li>
            ))}
          </ul>
        ) : (
          !creditsUsed(l?.extra ?? null) && <p className="muted">{noLimitsText(profile)}</p>
        )}
        {l?.extra && creditsUsed(l.extra) && (
          <div className="limit-credits">
            <span className="strong">Usage credits, monthly cap</span>
            <span>{creditsText(l.extra)}</span>
          </div>
        )}
        {missing && (worker.outdated || worker.update_required) && (
          <p className="limit-asof">Update this worker to see how much is used: an older one misses the number. The command is on its page.</p>
        )}
        {l && (
          <p className="sub limit-asof">
            As of {ago(l.observed_at, now)}. <HelpTip id="worker.limits" />
          </p>
        )}
        {profile.status === 'limit_reached' && profile.available_at && <p className="sub">{resetText(profile.available_at, now).replace('Resets', 'This worker uses it again')}</p>}
        <div className="limit-credits">
          <span className="strong">Farm estimate for this worker</span>
          <span>{costed ? `${usdText(worker.cost.last_24h_usd)} in 24 h, ${usdText(worker.cost.last_7d_usd)} in 7 days` : 'No cost reported in 7 days'}</span>
          <span className="sub">At API prices, all agents of this worker. Not a bill.</span>
        </div>
      </div>
    </Dialog>
  )
}
