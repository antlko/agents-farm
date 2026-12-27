import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ApiError, errorText } from '../api/client'
import { useAgents, useApplyFarmFiles, useCheckFarmFiles, useDownloadFarmFiles, useGitAccountRepos, useGitAccounts, useTexts } from '../api/hooks'
import { LIMITS, type FarmFilesPlan, type FarmFilesRepository, type FarmItem, type FarmItemAction, type FarmItemKind, type FileError } from '../api/types'
import { LineDiff } from '../components/LineDiff'
import { fieldsOf } from '../lib/agentSync'
import { Button, Card, CardHeader, Field, LinkButton, Loading, Notice, PageTitle } from '../ui'

type Source = { zip: File } | { repository: FarmFilesRepository }

const KIND: Record<FarmItemKind, string> = { pipeline: 'Pipeline', agent: 'Agent', text: 'Text' }
const ACTION: Record<Exclude<FarmItemAction, 'same'>, string> = { add: 'Adds', change: 'Changes', remove: 'Removes' }
/** A warning in a few words, for the row; the whole sentence stands above the difference. */
const SHORT: Record<string, string> = {
  push_without_approval: 'pushes without your approval',
  push_after_approval: 'pushes changes made after your approval',
  runs_script: 'runs a script',
  uses_secrets: 'uses secrets',
  files: 'can now change files',
  receives: 'receives more',
  tools: 'may use more tools',
  protective_text: 'protects against hidden instructions',
  removes_versions: 'also removes versions of projects',
}
const count = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`

/** The title in the file of an agent; '' when it cannot be told. */
export function titleIn(md: string): string {
  const raw = /^ {2}title: *(.+)$/m.exec(md)?.[1]?.trim() ?? ''
  if (raw.startsWith("'")) return raw.slice(1, -1).replaceAll("''", "'")
  if (!raw.startsWith('"')) return raw
  try {
    return String(JSON.parse(raw))
  } catch {
    return ''
  }
}

/** `/pipelines/files`: the farm as files, to download and to load (spec 8.8). */
export function FarmFilesPage() {
  const check = useCheckFarmFiles()
  const [from, setFrom] = useState<Source | null>(null)
  const [applied, setApplied] = useState<number | null>(null)
  const result = useRef<HTMLDivElement>(null)

  function compare(source: Source, after: number | null = null) {
    setFrom(source)
    setApplied(after)
    check.mutate(source, { onSuccess: () => setTimeout(() => result.current?.focus(), 0) })
  }
  const fields = fieldsOf(check.error)
  const shownAtField = fields !== null && Object.keys(fields).some((k) => ['git_account_id', 'url', 'branch', 'folder'].includes(k))
  return (
    <div className="files-page">
      <p className="back-link">
        <Link to="/pipelines">All pipelines</Link>
      </p>
      <PageTitle title="Files" help="files.page" />
      <div className="files-top">
        <Download />
        <Load busy={check.isPending} errors={fields ?? {}} onCompare={(s) => compare(s)} onChange={() => check.isError && check.reset()} />
      </div>
      <div ref={result} tabIndex={-1} className="files-result" aria-label="Comparison" role="region">
        {applied !== null && (
          <Notice tone="success" role="status">
            {count(applied, 'change')} applied.
          </Notice>
        )}
        {check.isPending && <Loading label="Comparing..." />}
        {check.isError && !shownAtField && (
          <Notice tone="error" role="alert">
            {errorText(check.error)}
          </Notice>
        )}
        {check.data && from && (
          <Comparison key={`${check.submittedAt}`} plan={check.data} name={'zip' in from ? from.zip.name : ''} onApplied={(n) => compare(from, n)} onAgain={() => compare(from)} />
        )}
      </div>
    </div>
  )
}

function Download() {
  const d = useDownloadFarmFiles()
  return (
    <Card>
      <CardHeader title="Download" />
      <div className="card-body stack">
        <div>
          <Button busy={d.isPending} onClick={() => d.mutate()}>
            Download ZIP
          </Button>
        </div>
        {d.isError && (
          <p className="field-error" role="alert">
            {errorText(d.error)}
          </p>
        )}
        {d.isSuccess && (
          <p className="muted" role="status">
            Saved as {d.data}
          </p>
        )}
      </div>
    </Card>
  )
}

const OTHER = '__other__'

function Load({ busy, errors, onCompare, onChange }: { busy: boolean; errors: Record<string, string>; onCompare: (s: Source) => void; onChange: () => void }) {
  const [kind, setKind] = useState<'zip' | 'repository'>('zip')
  const [zip, setZip] = useState<File | null>(null)
  const input = useRef<HTMLInputElement>(null)
  const accounts = useGitAccounts()
  const [accountId, setAccountId] = useState<number | null>(null)
  const account = accounts.data?.find((a) => a.id === accountId) ?? accounts.data?.[0] ?? null
  const repos = useGitAccountRepos(kind === 'repository' ? (account?.id ?? null) : null)
  const [url, setUrl] = useState('')
  const [other, setOther] = useState(false)
  const [branch, setBranch] = useState('main')
  const [folder, setFolder] = useState('')
  const [tried, setTried] = useState(false)

  const list = repos.data?.repos ?? []
  const zipProblem = !zip ? 'Choose a ZIP file.' : !/\.zip$/i.test(zip.name) ? 'This file is not a ZIP archive.' : zip.size > LIMITS.farmFilesZip ? 'The ZIP is too large (at most 2 MB).' : ''
  const urlProblem = url.trim() ? '' : 'Choose a repository.'
  const branchProblem = branch.trim() ? '' : 'Name the branch.'

  function go() {
    setTried(true)
    if (kind === 'zip') {
      if (!zipProblem) onCompare({ zip: zip! })
    } else if (account && !urlProblem && !branchProblem) {
      onCompare({ repository: { git_account_id: account.id, url: url.trim(), branch: branch.trim(), folder: folder.trim().replace(/^\/+|\/+$/g, '') } })
    }
  }
  function choose(k: 'zip' | 'repository') {
    setKind(k)
    setTried(false)
    onChange()
  }
  return (
    <Card>
      <CardHeader title="Load" help="files.load" />
      <form
        className="card-body stack"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          go()
        }}
      >
        <div className="files-from" role="radiogroup" aria-label="Load from">
          <label className="radio-row">
            <input type="radio" name="files-from" checked={kind === 'zip'} onChange={() => choose('zip')} />
            <span>A ZIP file</span>
          </label>
          <label className="radio-row">
            <input type="radio" name="files-from" checked={kind === 'repository'} onChange={() => choose('repository')} />
            <span>A repository</span>
          </label>
        </div>
        {kind === 'zip' ? (
          <div className="field">
            <div className="row-gap">
              <input
                ref={input}
                type="file"
                accept=".zip,application/zip"
                className="visually-hidden"
                aria-label="ZIP file"
                tabIndex={-1}
                onChange={(e) => {
                  const f = e.target.files?.[0]
                  e.target.value = '' // choosing the same file again counts as a choice
                  if (!f) return
                  setZip(f)
                  setTried(true)
                  onChange()
                }}
              />
              <Button onClick={() => input.current?.click()}>Choose file</Button>
              <span className={zip ? 'mono' : 'muted'}>{zip ? zip.name : 'No file chosen'}</span>
            </div>
            {tried && zipProblem && (
              <p className="field-error" role="alert">
                {zipProblem}
              </p>
            )}
          </div>
        ) : accounts.isPending ? (
          <Loading label="Loading git accounts..." />
        ) : accounts.isError ? (
          <Notice tone="error" role="alert">
            {errorText(accounts.error)}
          </Notice>
        ) : !account ? (
          <Notice title="Connect GitHub or GitLab first">
            <LinkButton small to="/connections">
              Connections
            </LinkButton>
          </Notice>
        ) : (
          <div className="files-repo">
            <Field label="Git account" htmlFor="files-account" error={errors.git_account_id}>
              <select
                id="files-account"
                value={account.id}
                onChange={(e) => {
                  setAccountId(Number(e.target.value))
                  setUrl('')
                  onChange()
                }}
              >
                {accounts.data.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name} ({a.provider === 'github' ? 'GitHub' : 'GitLab'})
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Repository" htmlFor="files-repo" error={repos.isError ? errorText(repos.error) : other ? undefined : (errors.url ?? (tried && urlProblem ? urlProblem : undefined))}>
              <select
                id="files-repo"
                value={other ? OTHER : url}
                disabled={repos.isPending}
                onChange={(e) => {
                  onChange()
                  setOther(e.target.value === OTHER)
                  if (e.target.value === OTHER) return setUrl('')
                  setUrl(e.target.value)
                  setBranch(list.find((r) => r.url === e.target.value)?.default_branch || 'main')
                }}
              >
                <option value="">{repos.isPending ? 'Loading...' : 'Choose a repository'}</option>
                {list.map((r) => (
                  <option key={r.url} value={r.url}>
                    {r.full_name}
                  </option>
                ))}
                <option value={OTHER}>Another address...</option>
              </select>
            </Field>
            {other && (
              <Field label="Address" htmlFor="files-url" error={errors.url ?? (tried && urlProblem ? 'Write the https address of the repository.' : undefined)}>
                <input id="files-url" className="mono" spellCheck={false} value={url} placeholder={`${account.base_url}/owner/name`} onChange={(e) => { onChange(); setUrl(e.target.value) }} />
              </Field>
            )}
            <Field label="Branch" htmlFor="files-branch" error={errors.branch ?? (tried && branchProblem ? branchProblem : undefined)}>
              <input id="files-branch" className="mono" spellCheck={false} value={branch} onChange={(e) => { onChange(); setBranch(e.target.value) }} />
            </Field>
            <Field label="Folder" htmlFor="files-folder" help="files.folder" error={errors.folder}>
              <input id="files-folder" className="mono" spellCheck={false} value={folder} onChange={(e) => { onChange(); setFolder(e.target.value) }} />
            </Field>
          </div>
        )}
        <div>
          <Button variant="primary" type="submit" busy={busy} disabled={kind === 'repository' && !account}>
            Compare
          </Button>
        </div>
      </form>
    </Card>
  )
}

function Problems({ list }: { list: FileError[] }) {
  return (
    <ul className="files-errors">
      {list.map((e, i) => (
        <li key={i}>
          {e.file && (
            <>
              <code>{e.file}</code>
              {e.line > 0 ? `, line ${e.line}: ` : ': '}
            </>
          )}
          {e.message}
        </li>
      ))}
    </ul>
  )
}

function Comparison({ plan, name, onApplied, onAgain }: { plan: FarmFilesPlan; name: string; onApplied: (n: number) => void; onAgain: () => void }) {
  const apply = useApplyFarmFiles()
  const texts = useTexts().data
  const agents = useAgents().data
  const items = plan.items.filter((i) => i.action !== 'same')
  const same = plan.items.filter((i) => i.action === 'same')
  const [chosen, setChosen] = useState<ReadonlySet<string>>(() => new Set(items.filter((i) => i.blocked === '' && i.action !== 'remove').map((i) => i.id)))
  const titles = useMemo(() => {
    const m = new Map<string, string>()
    for (const i of plan.items) {
      const title = i.kind === 'text' ? texts?.find((t) => t.key === i.name)?.title : i.kind === 'agent' ? titleIn(i.next || i.current) : ''
      m.set(i.id, title || i.name)
    }
    return m
  }, [plan, texts])
  /** what is built in is not gone after a removal */
  const returns = (i: FarmItem) => i.action === 'remove' && (i.kind === 'text' || (i.kind === 'agent' && agents?.find((a) => a.name === i.name)?.replaces === 'builtin'))

  const { source } = plan
  const where = source.kind === 'zip' ? name || 'the ZIP' : [source.name, source.folder && `folder ${source.folder}`, source.branch, source.commit && `commit ${source.commit.slice(0, 7)}`].filter(Boolean).join(', ')
  const fields = fieldsOf(apply.error) ?? {}
  const rest = Object.entries(fields).filter(([id]) => !items.some((i) => i.id === id))
  const changed = apply.error instanceof ApiError && apply.error.code === 'farm_changed'
  const n = items.filter((i) => chosen.has(i.id)).length

  return (
    <Card>
      <CardHeader title={`Compared with ${where}`} />
      {plan.notes.length > 0 && (
        <ul className="files-notes muted">
          {plan.notes.map((x, i) => (
            <li key={i}>
              {x.file && <code>{x.file}</code>} {x.message}
            </li>
          ))}
        </ul>
      )}
      {plan.errors.length > 0 ? (
        <div className="card-body stack" role="alert">
          <p className="strong text-red">Nothing can be applied. Fix these in the files:</p>
          <Problems list={plan.errors} />
        </div>
      ) : (
        <>
          {items.length === 0 ? (
            <p className="card-body">The farm and these files are the same.</p>
          ) : (
            <ul className="files-items" aria-label="Differences">
              {items.map((i) => (
                <Item
                  key={i.id}
                  item={i}
                  title={titles.get(i.id)!}
                  returns={returns(i)}
                  checked={chosen.has(i.id)}
                  error={fields[i.id]}
                  onCheck={(on) => {
                    if (apply.isError && !changed) apply.reset()
                    setChosen((c) => new Set(on ? [...c, i.id] : [...c].filter((x) => x !== i.id)))
                  }}
                />
              ))}
            </ul>
          )}
          {same.length > 0 && (
            <details className="files-same">
              <summary>Same: {same.length}</summary>
              <p className="muted">{same.map((i) => titles.get(i.id)).join(', ')}</p>
            </details>
          )}
          {apply.isError && (
            <div className="pad">
              <Notice tone="error" role="alert" title={changed ? undefined : 'Nothing was applied'}>
                {rest.length > 0 ? rest.map(([id, message]) => <p key={id}>{`${id.replace(/^\w+:/, '')}: ${message}`}</p>) : Object.keys(fields).length > 0 ? 'See the marked rows.' : errorText(apply.error)}
                {changed && (
                  <div className="notice-action">
                    <Button small onClick={onAgain}>
                      Compare again
                    </Button>
                  </div>
                )}
              </Notice>
            </div>
          )}
          {items.length > 0 && (
            <div className="files-apply">
              <span className="muted">Nothing has changed yet.</span>
              <Button
                variant="primary"
                busy={apply.isPending}
                disabled={n === 0 || changed}
                onClick={() => apply.mutate({ files: plan.files, select: items.filter((i) => chosen.has(i.id)).map((i) => i.id), state: plan.state }, { onSuccess: (r) => onApplied(r.applied) })}
              >
                {n === 0 ? 'Apply changes' : `Apply ${count(n, 'change')}`}
              </Button>
            </div>
          )}
        </>
      )}
    </Card>
  )
}

function Item({ item, title, returns, checked, error, onCheck }: { item: FarmItem; title: string; returns: boolean; checked: boolean; error?: string; onCheck: (on: boolean) => void }) {
  const [open, setOpen] = useState(false)
  const action = returns ? 'Resets' : ACTION[item.action as Exclude<FarmItemAction, 'same'>]
  const id = `item-${item.id.replace(/[^\w-]/g, '_')}`
  // a refusal is easier to understand beside the text it is about
  useEffect(() => {
    if (error) setOpen(true)
  }, [error])
  return (
    <li className="files-item">
      <div className="files-row">
        {item.blocked ? (
          <span className="files-check" aria-hidden="true" />
        ) : (
          <input type="checkbox" className="files-check" checked={checked} aria-label={`${action} ${KIND[item.kind].toLowerCase()} ${title}`} onChange={(e) => onCheck(e.target.checked)} />
        )}
        <span className="files-action">{action}</span>
        <span className="muted files-kind">{KIND[item.kind]}</span>
        <span className="files-name">
          <span className="strong">{title}</span>
          {title !== item.name && <span className="sub mono">{item.name}</span>}
        </span>
        <span className="files-warn">
          {item.blocked ? <span className="text-red">Cannot be applied: {item.blocked}</span> : <span className="text-amber">{item.warnings.map((w) => SHORT[w.code] ?? w.message).join(', ')}</span>}
        </span>
        <Button small aria-expanded={open} aria-controls={id} aria-label={`${open ? 'Hide' : 'Show'} ${title}`} onClick={() => setOpen(!open)}>
          {open ? 'Hide' : 'Show'}
        </Button>
      </div>
      {error && (
        <p className="field-error files-error" role="alert">
          {error}
        </p>
      )}
      <div id={id} hidden={!open} className="files-detail">
        {open && (
          <div className="stack">
            {item.warnings.length > 0 && (
              <Notice tone="warning">
                {item.warnings.map((w, i) => (
                  <p key={i}>{w.message}</p>
                ))}
              </Notice>
            )}
            {returns && <p>Goes back to the built-in {item.kind === 'text' ? 'text' : 'version'}. This is yours:</p>}
            {item.action === 'change' ? (
              <LineDiff before={item.current} after={item.next} />
            ) : (
              <pre className="program-text" tabIndex={0} aria-label={`Text of ${title}`}>
                {item.next || item.current}
              </pre>
            )}
            {item.file && <p className="sub mono">{item.file}</p>}
          </div>
        )}
      </div>
    </li>
  )
}
