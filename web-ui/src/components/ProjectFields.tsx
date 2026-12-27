import { useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import type { GitAccount, GitRepo, Pipeline, RepoCheckResponse, Skill, SkillInfo, Worker } from '../api/types'
import { checkRepository, keys, useGitAccountRepos, useGitAccounts, useSkill, useSkillMutations } from '../api/hooks'
import { api, errorText } from '../api/client'
import { useQueryClient } from '@tanstack/react-query'
import { Button, Card, CardHeader, ConfirmDialog, Field, LinkButton, Loading, Notice } from '../ui'
import { COLORS, colorName, MAX_TASKS, TOKEN_HELP_URL, type ProjectValues } from '../lib/projectForm'
import { ago, hours } from '../lib/format'
import { POLICY_LABEL, TIME_LIMITS } from '../lib/labels'
import { harnessLabel, programOf } from '../lib/status'
import type { NodeLostPolicy } from '../api/types'
import { useConnectWorker } from '../app/ConnectWorker'

interface VProps {
  v: ProjectValues
  set: (patch: Partial<ProjectValues>) => void
}

export function NameField({ v, set, error }: VProps & { error?: string }) {
  return (
    <div className="stack">
      <Field label="Name" htmlFor="project-name" error={error}>
        <input id="project-name" value={v.name} onChange={(e) => set({ name: e.target.value })} placeholder="For example: payments" maxLength={60} />
      </Field>
      <fieldset className="field">
        <legend className="field-label">Colour</legend>
        <div className="swatches" role="radiogroup" aria-label="Colour">
          {COLORS.map((c) => (
            <button key={c} type="button" role="radio" aria-checked={v.color === c} aria-label={colorName(c)} className={`swatch${v.color === c ? ' is-on' : ''}`} style={{ background: c }} onClick={() => set({ color: c })} />
          ))}
        </div>
      </fieldset>
    </div>
  )
}

export function WorkersField({ v, set, workers }: VProps & { workers: Worker[] }) {
  const connect = useConnectWorker()
  return (
    <div className="stack">
      <label className="radio-row">
        <input type="radio" name="workers-mode" checked={v.all_workers} onChange={() => set({ all_workers: true })} />
        <span>
          <span className="strong">All workers, also ones you connect later</span>
        </span>
      </label>
      <label className="radio-row">
        <input type="radio" name="workers-mode" checked={!v.all_workers} onChange={() => set({ all_workers: false })} />
        <span>
          <span className="strong">Only selected workers</span>
        </span>
      </label>
      {!v.all_workers &&
        (workers.length === 0 ? (
          <Notice tone="neutral" title="No workers yet">
            <Button small onClick={connect}>Connect worker</Button>
          </Notice>
        ) : (
          <ul className="checklist-plain">
            {workers.map((w) => (
              <li key={w.id}>
                <label className="check-row">
                  <input
                    type="checkbox"
                    checked={v.worker_ids.includes(w.id)}
                    onChange={(e) => set({ worker_ids: e.target.checked ? [...v.worker_ids, w.id] : v.worker_ids.filter((x) => x !== w.id) })}
                  />
                  <span>
                    <span className="strong">{w.name}</span>
                    <span className="sub">
                      {w.slots_total} {w.slots_total === 1 ? 'slot' : 'slots'}
                      {w.profiles.length > 0 ? `, ${w.profiles.map((p) => harnessLabel(programOf(p))).join(', ')}` : ''}
                    </span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
        ))}
    </div>
  )
}

/** E2: one bash script, and the project secrets it may use. The heading is the card or row around it. */
export function SetupScriptField({ v, set, secretNames }: VProps & { secretNames: string[] }) {
  const names = [...new Set([...secretNames, ...v.setup_secrets])]
  return (
    <div className="stack">
      <div className="field">
        <label className="visually-hidden" htmlFor="setup-script">
          Setup script
        </label>
        <textarea id="setup-script" className="mono" rows={6} spellCheck={false} value={v.setup_script} onChange={(e) => set({ setup_script: e.target.value })} placeholder={'npm ci\nmake deps'} />
        {v.setup_secrets.length > 0 && <div className="field-hint">The agent runs in the same container and can read these secrets.</div>}
      </div>
      <fieldset className="field">
        <legend className="field-label">Secrets the script may use</legend>
        {names.length === 0 ? (
          <p className="field-hint">This project has no secrets yet. Add one in Secrets, then choose it here.</p>
        ) : (
          names.map((n) => (
            <label key={n} className="check-row">
              <input
                type="checkbox"
                checked={v.setup_secrets.includes(n)}
                onChange={(e) => set({ setup_secrets: e.target.checked ? [...v.setup_secrets, n] : v.setup_secrets.filter((x) => x !== n) })}
              />
              <code>{n}</code>
              {!secretNames.includes(n) && <span className="text-red"> (no longer saved)</span>}
            </label>
          ))
        )}
      </fieldset>
    </div>
  )
}

/** E3: no heading of its own (the row has it), one field. */
export function InstructionsField({ v, set }: VProps) {
  return (
    <div className="field">
      <label className="visually-hidden" htmlFor="instructions">
        Project instructions
      </label>
      <textarea id="instructions" rows={5} value={v.instructions} onChange={(e) => set({ instructions: e.target.value })} placeholder="For example: Run make test before you finish. Use the existing error type. Never edit generated files." />
    </div>
  )
}

export function LimitsField({ v, set, pipelines }: VProps & { pipelines: Pipeline[] }) {
  return (
    <div className="stack">
      <Field label="Tasks at the same time" htmlFor="max-tasks" help="project.max_tasks">
        <select id="max-tasks" value={v.max_tasks} onChange={(e) => set({ max_tasks: Number(e.target.value) })}>
          {[...new Set([...MAX_TASKS, v.max_tasks])].sort((a, b) => a - b).map((n) => (
            <option key={n} value={n}>{n}</option>
          ))}
        </select>
      </Field>
      <Field label="Time per task" htmlFor="time-limit" help="task.time_limit">
        <select id="time-limit" value={v.time_limit_s} onChange={(e) => set({ time_limit_s: Number(e.target.value) })}>
          {[...new Set([...TIME_LIMITS, v.time_limit_s])].sort((a, b) => a - b).map((s) => (
            <option key={s} value={s}>{hours(s)}</option>
          ))}
        </select>
      </Field>
      <Field label="If a worker disappears" htmlFor="node-lost" help="pipeline.lost">
        <select id="node-lost" value={v.on_node_lost} onChange={(e) => set({ on_node_lost: e.target.value as NodeLostPolicy })}>
          {(Object.keys(POLICY_LABEL) as NodeLostPolicy[]).map((k) => (
            <option key={k} value={k}>{POLICY_LABEL[k]}</option>
          ))}
        </select>
      </Field>
      <Field label="Default pipeline" htmlFor="default-pipeline" help="project.default_pipeline">
        <select id="default-pipeline" value={v.default_pipeline_id ?? ''} onChange={(e) => set({ default_pipeline_id: e.target.value ? Number(e.target.value) : null })}>
          <option value="">None</option>
          {pipelines.map((p) => (
            <option key={p.id} value={p.id}>{p.name}</option>
          ))}
        </select>
      </Field>
    </div>
  )
}

// ---- repositories ----

export interface RepoValues {
  url: string
  base_branch: string
  token: string
  /** the account this repository is linked to (edit form only) */
  git_account_id?: number | null
}

function accessText(r: RepoCheckResponse, isFile: boolean) {
  return (
    <ul className="access-result" aria-label="Access">
      {!isFile && (
        <li>
          Read access: <strong className={r.can_read ? 'text-green' : 'text-red'}>{r.can_read ? 'Yes' : 'No'}</strong>
        </li>
      )}
      {!isFile && (
        <li>
          Push access:{' '}
          <strong className={r.can_write === true ? 'text-green' : r.can_write === false ? 'text-red' : 'text-amber'}>
            {r.can_write === true ? 'Yes' : r.can_write === false ? 'No' : 'Could not confirm'}
          </strong>
        </li>
      )}
    </ul>
  )
}

/** Repository address, branch and access token, with a live access check that shows read and push separately. */
export function RepoFields({
  value,
  onChange,
  idPrefix,
  tokenSet,
  repositoryId = null,
  accounts,
}: {
  value: RepoValues
  onChange: (v: RepoValues) => void
  idPrefix: string
  tokenSet?: boolean
  /** a saved repository: its saved token may be used when the address is unchanged */
  repositoryId?: number | null
  /** shows the "Git account" choice */
  accounts?: GitAccount[]
}) {
  const [result, setResult] = useState<RepoCheckResponse | null>(null)
  const [checking, setChecking] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  async function check() {
    setChecking(true)
    setErr(null)
    setResult(null)
    try {
      const r = await checkRepository({ url: value.url.trim(), token: value.token, repository_id: repositoryId, git_account_id: value.git_account_id ?? null })
      setResult(r)
      if (r.ok && r.default_branch && (!value.base_branch || value.base_branch === 'main')) onChange({ ...value, base_branch: r.default_branch })
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setChecking(false)
    }
  }
  const isFile = value.url.trim().startsWith('file://')
  return (
    <div className="stack repo-fields">
      <Field label="Repository address" htmlFor={`${idPrefix}-url`} hint="Use the https address. The farm does not use SSH keys.">
        <input id={`${idPrefix}-url`} className="mono" value={value.url} onChange={(e) => { setResult(null); onChange({ ...value, url: e.target.value }) }} placeholder="https://github.com/your-org/your-repo" />
      </Field>
      {accounts && accounts.length > 0 && (
        <Field label="Git account" htmlFor={`${idPrefix}-account`} help="project.git_account">
          <select id={`${idPrefix}-account`} value={value.git_account_id ?? ''} onChange={(e) => { setResult(null); onChange({ ...value, git_account_id: e.target.value ? Number(e.target.value) : null }) }}>
            <option value="">None</option>
            {accounts.map((a) => (
              <option key={a.id} value={a.id}>{a.name} ({a.provider === 'github' ? 'GitHub' : 'GitLab'})</option>
            ))}
          </select>
        </Field>
      )}
      {!isFile && (
        <Field
          label="Access token"
          htmlFor={`${idPrefix}-token`}
          help="project.token"
          hint={
            <>
              <a href={TOKEN_HELP_URL} target="_blank" rel="noreferrer">fine-grained token</a>, <b>Contents</b> and <b>Pull requests</b>: read, write
            </>
          }
        >
          <input id={`${idPrefix}-token`} type="password" autoComplete="off" value={value.token} onChange={(e) => { setResult(null); onChange({ ...value, token: e.target.value }) }} placeholder={tokenSet ? 'Saved. Type a new one to replace it.' : 'github_pat_...'} />
        </Field>
      )}
      {isFile && <p className="muted">A local folder works only on workers that allow it (<code>allow_local_repos: true</code> in their config). The worker checks the path when a task starts.</p>}
      <Field label="Base branch" htmlFor={`${idPrefix}-branch`} help="task.branch">
        {result?.ok && result.branches.length > 0 ? (
          <select id={`${idPrefix}-branch`} value={value.base_branch} onChange={(e) => onChange({ ...value, base_branch: e.target.value })}>
            {[...new Set([...result.branches, value.base_branch].filter(Boolean))].map((b) => (
              <option key={b} value={b}>{b}</option>
            ))}
          </select>
        ) : (
          <input id={`${idPrefix}-branch`} className="mono" value={value.base_branch} onChange={(e) => onChange({ ...value, base_branch: e.target.value })} placeholder="main" />
        )}
      </Field>
      <div className="row-gap">
        <Button small busy={checking} disabled={!value.url.trim()} onClick={() => void check()}>
          Check access
        </Button>
        {result && <span className={result.ok ? 'text-green' : 'text-red'} role="status">{result.ok ? (result.message || 'Access works.') : result.message || 'The farm cannot read this repository.'}</span>}
        {err && <span className="text-red" role="alert">{err}</span>}
      </div>
      {result && accessText(result, isFile)}
    </div>
  )
}

export interface PickedRepo {
  account_id: number
  url: string
  name: string
  base_branch: string
}

/** E1: choose a connected account, then tick repositories grouped by owner. */
export function RepoPicker({ picked, onChange, existing = [] }: { picked: PickedRepo[]; onChange: (p: PickedRepo[]) => void; existing?: string[] }) {
  const accounts = useGitAccounts()
  const [accountId, setAccountId] = useState<number | null>(null)
  const [filter, setFilter] = useState('')
  const list = accounts.data ?? []
  const current = list.find((a) => a.id === accountId) ?? list[0] ?? null
  const repos = useGitAccountRepos(current?.id ?? null)
  const groups = useMemo(() => {
    const q = filter.trim().toLowerCase()
    const m = new Map<string, GitRepo[]>()
    for (const r of repos.data?.repos ?? []) {
      if (q && !r.full_name.toLowerCase().includes(q)) continue
      m.set(r.owner, [...(m.get(r.owner) ?? []), r])
    }
    return [...m.entries()]
  }, [repos.data, filter])

  if (accounts.isPending) return <Loading label="Loading git accounts..." />
  if (accounts.isError)
    return (
      <Notice tone="error" role="alert">
        {errorText(accounts.error)}
      </Notice>
    )
  if (!current)
    return (
      <Notice tone="neutral" title="No git account is connected">
        Connect GitHub or GitLab once, then tick the repositories here without typing addresses.
        <div className="notice-action">
          <LinkButton small to="/connections">Connect GitHub or GitLab</LinkButton>
        </div>
      </Notice>
    )
  const has = (url: string) => picked.some((p) => p.url === url && p.account_id === current.id)
  const toggle = (r: GitRepo, on: boolean) =>
    onChange(on ? [...picked, { account_id: current.id, url: r.url, name: r.full_name, base_branch: r.default_branch || 'main' }] : picked.filter((p) => !(p.url === r.url && p.account_id === current.id)))
  return (
    <div className="stack repo-picker">
      <div className="row-gap">
        <Field label="Git account" htmlFor="picker-account">
          <select id="picker-account" value={current.id} onChange={(e) => { setAccountId(Number(e.target.value)); setFilter('') }}>
            {list.map((a) => (
              <option key={a.id} value={a.id}>{a.name} ({a.provider === 'github' ? 'GitHub' : 'GitLab'})</option>
            ))}
          </select>
        </Field>
        <Link to="/connections" className="text-link">Manage accounts</Link>
      </div>
      {current.check_error && (
        <Notice tone="warning" title="This account's token has a problem">
          {current.check_error} <Link to="/connections">Replace token</Link>
        </Notice>
      )}
      {repos.isPending ? (
        <Loading label="Loading repositories..." />
      ) : repos.isError ? (
        <Notice tone="error" role="alert">{errorText(repos.error)}</Notice>
      ) : (
        <>
          <input type="search" aria-label="Search repositories" placeholder={`Search ${repos.data.repos.length} repositories`} value={filter} onChange={(e) => setFilter(e.target.value)} />
          {repos.data.truncated && <p className="field-hint">The list stops at 1,000 repositories. Use the search, or "Use a repository URL" for the others.</p>}
          {groups.length === 0 ? (
            <p className="muted">{filter ? 'No repository matches the search.' : 'This account sees no repositories.'}</p>
          ) : (
            <div className="repo-groups">
              {groups.map(([owner, rs]) => (
                <fieldset key={owner} className="repo-group">
                  <legend>{owner}</legend>
                  {rs.map((r) => {
                    const already = existing.includes(r.url)
                    return (
                      <label key={r.url} className="check-row">
                        <input type="checkbox" checked={already || has(r.url)} disabled={already} onChange={(e) => toggle(r, e.target.checked)} />
                        <span>
                          <span className="strong">{r.full_name.slice(owner.length + 1) || r.full_name}</span>
                          {r.private && <span className="tag"> private</span>}
                          <span className="sub">
                            default branch {r.default_branch || 'unknown'}
                            {already ? ', already in this project' : ''}
                          </span>
                          {r.can_push === false && <span className="sub text-red">This token cannot push here. The farm could read it but not open {current.provider === 'gitlab' ? 'merge requests' : 'pull requests'}.</span>}
                        </span>
                      </label>
                    )
                  })}
                </fieldset>
              ))}
            </div>
          )}
        </>
      )}
    </div>
  )
}

// ---- skills (G4) ----

const SKILL_NAME = /^[a-z][a-z0-9-]{0,63}$/
const MAX_SKILL_BYTES = 64 * 1024
const MAX_SKILLS = 50

function SkillForm({ projectId, name: initialName, onDone }: { projectId: number; name: string | null; onDone: () => void }) {
  const m = useSkillMutations(projectId)
  const existing = useSkill(projectId, initialName)
  const [name, setName] = useState(initialName ?? '')
  const [body, setBody] = useState<string | null>(initialName ? null : '')
  const file = useRef<HTMLInputElement>(null)
  const text = body ?? existing.data?.body ?? ''
  const nameOk = SKILL_NAME.test(name)
  const size = new Blob([text]).size
  const tooBig = size > MAX_SKILL_BYTES
  const [fileErr, setFileErr] = useState<string | null>(null)
  async function upload(f: File | undefined) {
    if (!f) return
    setFileErr(null)
    if (!/\.md$/i.test(f.name)) return setFileErr('Choose one .md file.')
    if (f.size > MAX_SKILL_BYTES) return setFileErr('The file is larger than 64 KB.')
    setBody(await f.text())
    if (!name) setName(f.name.replace(/\.md$/i, '').toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64))
  }
  if (initialName && existing.isPending) return <Loading label="Loading the skill..." />
  if (initialName && existing.isError) return <Notice tone="error" role="alert">{errorText(existing.error)}</Notice>
  return (
    <form
      className="stack repo-box"
      onSubmit={(e) => {
        e.preventDefault()
        if (nameOk && text.trim() && !tooBig) m.put.mutate({ name, body: text }, { onSuccess: onDone })
      }}
    >
      <Field label="Skill name" htmlFor="skill-name" help="project.skill_name" error={name && !nameOk ? 'Start with a letter; use lowercase letters, digits and dashes.' : undefined}>
        <input id="skill-name" className="mono" value={name} disabled={initialName !== null} onChange={(e) => setName(e.target.value)} placeholder="go-style" />
      </Field>
      {existing.data?.source_path && (
        <p className="field-hint">This skill is a copy of {existing.data.source_path}. If you change it here, it becomes the farm's own text and the file in the repository is no longer used.</p>
      )}
      <Field label="Skill text" htmlFor="skill-body" help="project.skill_text">
        <textarea id="skill-body" className="mono" rows={10} spellCheck={false} value={text} onChange={(e) => setBody(e.target.value)} placeholder={'---\ndescription: How we write Go here\n---\nPrefer small functions...'} />
      </Field>
      <div className="row-gap">
        <input ref={file} type="file" accept=".md,text/markdown" className="visually-hidden" aria-label="Upload a .md file" tabIndex={-1} onChange={(e) => { void upload(e.target.files?.[0]); e.target.value = '' }} />
        <Button small onClick={() => file.current?.click()}>Upload a .md file</Button>
        <span className={`muted${tooBig ? ' text-red' : ''}`}>{Math.ceil(size / 1024)} KB of 64 KB</span>
      </div>
      {fileErr && <p className="field-error" role="alert">{fileErr}</p>}
      {m.put.isError && <Notice tone="error" role="alert">{errorText(m.put.error)}</Notice>}
      <div className="row-end">
        <Button onClick={onDone}>Cancel</Button>
        <Button variant="primary" type="submit" busy={m.put.isPending} disabled={!nameOk || !text.trim() || tooBig}>
          Save skill
        </Button>
      </div>
    </form>
  )
}

function OfferBox({ projectId, skill }: { projectId: number; skill: SkillInfo }) {
  const qc = useQueryClient()
  const m = useSkillMutations(projectId)
  const [err, setErr] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  // the server saves a skill as a whole, so the flag travels with the current text
  async function change(on: boolean) {
    setBusy(true)
    setErr(null)
    try {
      const s = await qc.fetchQuery({ queryKey: keys.skill(projectId, skill.name), queryFn: () => api.get<Skill>(`/api/projects/${projectId}/skills/${skill.name}`), staleTime: 0 })
      await m.put.mutateAsync({ name: skill.name, body: s.body, offer: on })
    } catch (e) {
      setErr(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="skill-offer">
      <label className="check-row">
        <input type="checkbox" checked={skill.offer} disabled={busy} onChange={(e) => void change(e.target.checked)} aria-label={`Offer ${skill.name} to agents`} />
        <span>Offer to agents</span>
      </label>
      {err != null && <p className="field-error" role="alert">{errorText(err)}</p>}
    </div>
  )
}

export function SkillsSection({ projectId, skills }: { projectId: number; skills: SkillInfo[] }) {
  const m = useSkillMutations(projectId)
  const [editing, setEditing] = useState<string | 'new' | null>(null)
  const [remove, setRemove] = useState<string | null>(null)
  return (
    <Card>
      <CardHeader title="Skills" help="project.skills" />
      <div className="card-body stack">
        {skills.length === 0 ? (
          <p className="muted">No skills yet.</p>
        ) : (
          <ul className="repo-list">
            {skills.map((s) => (
              <li key={s.name} className="repo-item">
                <div className="repo-item-head">
                  <div>
                    <code className="strong">{s.name}</code>
                    <span className="sub">{s.description || 'No description'}</span>
                    <span className="sub">
                      Saved {ago(s.updated_at)}
                      {s.source_path && (
                        <>
                          , from {s.source_path}
                          {s.source_task && <>, <Link to={`/tasks/${s.source_task.id}`}>task #{s.source_task.id}</Link></>}
                        </>
                      )}
                    </span>
                  </div>
                  <span className="row-gap">
                    <Button small aria-label={`Edit ${s.name}`} onClick={() => setEditing(editing === s.name ? null : s.name)}>Edit</Button>
                    <Button small variant="danger-text" aria-label={`Delete ${s.name}`} onClick={() => setRemove(s.name)}>Delete</Button>
                  </span>
                </div>
                <OfferBox projectId={projectId} skill={s} />
                {editing === s.name && <SkillForm projectId={projectId} name={s.name} onDone={() => setEditing(null)} />}
              </li>
            ))}
          </ul>
        )}
        {editing === 'new' ? (
          <SkillForm projectId={projectId} name={null} onDone={() => setEditing(null)} />
        ) : (
          <div>
            <Button disabled={skills.length >= MAX_SKILLS} onClick={() => setEditing('new')}>Add a skill</Button>
            {skills.length >= MAX_SKILLS && <span className="muted"> A project can have {MAX_SKILLS} skills.</span>}
          </div>
        )}
        {remove && (
          <ConfirmDialog
            title={`Delete ${remove}?`}
            body="Pipelines that use this skill will refuse to start tasks until you remove it from them."
            confirmLabel="Delete skill"
            busy={m.remove.isPending}
            error={m.remove.error}
            onClose={() => setRemove(null)}
            onConfirm={() => m.remove.mutate(remove, { onSuccess: () => setRemove(null) })}
          />
        )}
      </div>
    </Card>
  )
}
