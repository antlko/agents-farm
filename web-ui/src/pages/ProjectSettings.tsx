import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { useUnsaved } from './Project'
import { ApiError, errorText } from '../api/client'
import { useGitAccounts, usePipelines, useProject, useProjectMutations, useSecretLog, useWorkers } from '../api/hooks'
import type { Project, Repository } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog, Empty, HelpTip, LinkButton, Loading, Notice, ErrorState } from '../ui'
import { ago, dateTime } from '../lib/format'
import { SECRET_NAME, type ProjectValues } from '../lib/projectForm'
import { CacheCard } from '../components/CacheCard'
import { ServicesCard } from '../components/ServicesCard'
import { LimitsField, NameField, RepoFields, RepoPicker, SetupScriptField, WorkersField, type PickedRepo, type RepoValues } from '../components/ProjectFields'

function toValues(p: Project): ProjectValues {
  return {
    name: p.name,
    color: p.color,
    instructions: p.instructions,
    setup_script: p.setup_script,
    setup_secrets: p.setup_secrets,
    all_workers: p.all_workers,
    worker_ids: p.worker_ids,
    default_pipeline_id: p.default_pipeline_id,
    max_tasks: p.max_tasks,
    time_limit_s: p.time_limit_s,
    on_node_lost: p.on_node_lost,
  }
}

function RepoRow({ repo, projectId }: { repo: Repository; projectId: number }) {
  const m = useProjectMutations(projectId)
  const accounts = useGitAccounts()
  const [edit, setEdit] = useState(false)
  const [confirm, setConfirm] = useState(false)
  const [val, setVal] = useState<RepoValues>({ url: repo.url, base_branch: repo.base_branch, token: '', git_account_id: repo.git_account_id })
  const account = accounts.data?.find((a) => a.id === repo.git_account_id)
  const moved = val.url.trim() !== repo.url
  return (
    <li className="repo-item">
      <div className="repo-item-head">
        <div>
          <span className="strong">{repo.name}</span>
          <span className="sub mono">{repo.url}</span>
          <span className="sub">
            from {repo.base_branch}, {repo.provider === 'local' ? 'local folder' : repo.has_token ? 'token saved' : repo.git_account_id ? `account ${account?.name ?? `#${repo.git_account_id}`}` : 'no token'}
          </span>
        </div>
        <span className="row-gap">
          <Button small onClick={() => setEdit(!edit)} aria-expanded={edit}>
            {edit ? 'Close' : 'Edit'}
          </Button>
          <Button small variant="danger-text" onClick={() => setConfirm(true)}>
            Remove
          </Button>
        </span>
      </div>
      {edit && (
        <div className="repo-item-edit">
          <RepoFields idPrefix={`edit-${repo.id}`} value={val} tokenSet={repo.has_token} repositoryId={repo.id} accounts={accounts.data} onChange={setVal} />
          {moved && (
            <Notice tone="warning" title="The address changed">
              The saved token and the account link are removed unless you set them again here.
            </Notice>
          )}
          {m.patchRepo.isError && <Notice tone="error" role="alert">{errorText(m.patchRepo.error)}</Notice>}
          <div className="row-end">
            <Button
              variant="primary"
              busy={m.patchRepo.isPending}
              onClick={() =>
                m.patchRepo.mutate(
                  {
                    rid: repo.id,
                    body: {
                      url: val.url.trim(),
                      base_branch: val.base_branch.trim(),
                      ...(val.token ? { token: val.token } : {}),
                      ...((val.git_account_id ?? null) !== repo.git_account_id ? { git_account_id: val.git_account_id ?? 0 } : {}),
                    },
                  },
                  { onSuccess: () => setEdit(false) },
                )
              }
            >
              Save repository
            </Button>
          </div>
        </div>
      )}
      {confirm && (
        <ConfirmDialog
          title={`Remove ${repo.name}?`}
          body="The repository is removed from this project. Existing tasks keep their history. Nothing in the repository itself changes."
          confirmLabel="Remove repository"
          busy={m.removeRepo.isPending}
          error={m.removeRepo.error}
          onClose={() => setConfirm(false)}
          onConfirm={() => m.removeRepo.mutate(repo.id, { onSuccess: () => setConfirm(false) })}
        />
      )}
    </li>
  )
}

function Repositories({ project }: { project: Project }) {
  const m = useProjectMutations(project.id)
  const accounts = useGitAccounts()
  const [adding, setAdding] = useState(project.repositories.length === 0)
  const [showUrl, setShowUrl] = useState(false)
  const [picked, setPicked] = useState<PickedRepo[]>([])
  const [val, setVal] = useState<RepoValues>({ url: '', base_branch: 'main', token: '' })
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<unknown>(null)
  const noAccounts = accounts.data !== undefined && accounts.data.length === 0
  const urlVisible = noAccounts || showUrl || !!val.url.trim()
  async function addAll() {
    setBusy(true)
    setErr(null)
    try {
      for (const p of picked) await m.addRepo.mutateAsync({ url: p.url, base_branch: p.base_branch, token: '', git_account_id: p.account_id })
      if (val.url.trim()) await m.addRepo.mutateAsync({ url: val.url.trim(), base_branch: val.base_branch.trim() || 'main', token: val.token, git_account_id: val.git_account_id ?? null })
      setPicked([])
      setVal({ url: '', base_branch: 'main', token: '' })
      setAdding(false)
    } catch (e) {
      setErr(e)
    } finally {
      setBusy(false)
    }
  }
  const count = picked.length + (val.url.trim() ? 1 : 0)
  return (
    <Card>
      <CardHeader title="Repositories" help="project.repositories" />
      <div className="card-body stack">
        {project.repositories.length === 0 && <Notice tone="warning" title="This project has no repository">Tasks cannot start until you add one.</Notice>}
        <ul className="repo-list">
          {project.repositories.map((r) => (
            <RepoRow key={r.id} repo={r} projectId={project.id} />
          ))}
        </ul>
        {adding ? (
          <div className="repo-box">
            <RepoPicker picked={picked} onChange={setPicked} existing={project.repositories.map((r) => r.url)} />
            {urlVisible ? (
              <>
                {!noAccounts && <h4 className="subhead">Use a repository URL</h4>}
                <RepoFields idPrefix="add" value={val} accounts={accounts.data} onChange={setVal} />
              </>
            ) : (
              <div>
                <Button small onClick={() => setShowUrl(true)}>Use a repository URL</Button>
              </div>
            )}
            {err != null && <Notice tone="error" role="alert">{errorText(err)}</Notice>}
            <div className="row-end">
              {project.repositories.length > 0 && <Button onClick={() => setAdding(false)}>Cancel</Button>}
              <Button variant="primary" busy={busy} disabled={count === 0} onClick={() => void addAll()}>
                {count > 1 ? `Add ${count} repositories` : 'Add repository'}
              </Button>
            </div>
          </div>
        ) : (
          <div>
            <Button onClick={() => setAdding(true)}>Add repository</Button>
          </div>
        )}
      </div>
    </Card>
  )
}

function Secrets({ project }: { project: Project }) {
  const m = useProjectMutations(project.id)
  const log = useSecretLog(project.id)
  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const [replace, setReplace] = useState<string | null>(null)
  const [replaceValue, setReplaceValue] = useState('')
  const [remove, setRemove] = useState<string | null>(null)
  const [confirmReplace, setConfirmReplace] = useState(false)
  const nameOk = SECRET_NAME.test(name)
  const exists = nameOk && project.secrets.some((s) => s.name === name)
  return (
    <Card>
      <CardHeader title="Secrets" help="project.secrets" />
      <div className="card-body stack">
        <p className="muted">Use test keys only. A value is never shown again after you save it.</p>
        {project.secrets.length === 0 ? (
          <p className="muted">No secrets yet.</p>
        ) : (
          <ul className="repo-list">
            {project.secrets.map((s) => (
              <li key={s.name} className="repo-item">
                <div className="repo-item-head">
                  <div>
                    <code className="strong">{s.name}</code>
                    <span className="sub">Saved {ago(s.updated_at)}</span>
                  </div>
                  <span className="row-gap">
                    <Button small onClick={() => { setReplace(replace === s.name ? null : s.name); setReplaceValue('') }}>Replace</Button>
                    <Button small variant="danger-text" onClick={() => setRemove(s.name)}>Remove</Button>
                  </span>
                </div>
                {replace === s.name && (
                  <form
                    className="secret-row"
                    onSubmit={(e) => {
                      e.preventDefault()
                      m.putSecret.mutate({ name: s.name, value: replaceValue }, { onSuccess: () => setReplace(null) })
                    }}
                  >
                    <input aria-label={`New value for ${s.name}`} type="password" autoComplete="off" placeholder="New value" value={replaceValue} onChange={(e) => setReplaceValue(e.target.value)} />
                    <Button variant="primary" type="submit" busy={m.putSecret.isPending} disabled={replaceValue.length < 4}>Save value</Button>
                  </form>
                )}
              </li>
            ))}
          </ul>
        )}
        <form
          className="stack"
          onSubmit={(e) => {
            e.preventDefault()
            if (!nameOk || value.length < 4) return
            if (exists && !confirmReplace) {
              setConfirmReplace(true)
              return
            }
            m.putSecret.mutate({ name, value }, { onSuccess: () => { setName(''); setValue(''); setConfirmReplace(false) } })
          }}
        >
          <div className="secret-row">
            <input aria-label="Secret name" className="mono" placeholder="STRIPE_TEST_KEY" value={name} onChange={(e) => { setName(e.target.value.toUpperCase()); setConfirmReplace(false) }} />
            <input aria-label="Secret value" type="password" autoComplete="off" placeholder="Value" value={value} onChange={(e) => setValue(e.target.value)} />
            {confirmReplace && exists ? (
              <Button type="submit" variant="primary" busy={m.putSecret.isPending && replace === null}>Replace value</Button>
            ) : (
              <Button type="submit" busy={m.putSecret.isPending && replace === null} disabled={!nameOk || value.length < 4}>{exists ? 'Replace secret' : 'Add secret'}</Button>
            )}
          </div>
          {exists && (
            <Notice tone="warning" role="status" title={`${name} already exists`}>
              Saving will replace its current value. The old value cannot be recovered.
              {confirmReplace && (
                <>
                  {' '}Press <b>Replace value</b> to confirm.
                  <Button small variant="text" onClick={() => setConfirmReplace(false)}>Keep the old value</Button>
                </>
              )}
            </Notice>
          )}
          {name && !nameOk && <p className="field-error">Use capital letters, digits and underscores, starting with a letter.</p>}
          {m.putSecret.isError && <Notice tone="error" role="alert">{errorText(m.putSecret.error)}</Notice>}
        </form>
        {remove && (
          <ConfirmDialog
            title={`Remove ${remove}?`}
            body="Steps that use it will run without it. This cannot be undone."
            confirmLabel="Remove secret"
            busy={m.removeSecret.isPending}
            error={m.removeSecret.error}
            onClose={() => setRemove(null)}
            onConfirm={() => m.removeSecret.mutate(remove, { onSuccess: () => setRemove(null) })}
          />
        )}
        <div className="title-row">
          <h3 className="subhead">Access log</h3>
          <HelpTip id="project.secrets_log" />
        </div>
        <Async query={log} loading="Loading the access log...">
          {(rows) =>
            rows.length === 0 ? (
              <p className="muted">No step has read a secret yet.</p>
            ) : (
              <div className="table-scroll">
                <table className="table stack-table">
                  <thead>
                    <tr>
                      <th>When</th>
                      <th>Secret</th>
                      <th>Task</th>
                      <th>Step</th>
                      <th>Worker</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((r, i) => (
                      <tr key={i}>
                        <td data-label="When">{dateTime(r.at)}</td>
                        <td data-label="Secret"><code>{r.secret_name}</code></td>
                        <td data-label="Task">{r.task_id ? <Link to={`/tasks/${r.task_id}`}>#{r.task_id}</Link> : ''}</td>
                        <td data-label="Step">{r.step_key ? `${r.step_key}, attempt ${r.attempt}` : ''}</td>
                        <td data-label="Worker">{r.worker?.name ?? ''}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )
          }
        </Async>
      </div>
    </Card>
  )
}

function Settings({ project }: { project: Project }) {
  const nav = useNavigate()
  const m = useProjectMutations(project.id)
  const workers = useWorkers()
  const pipelines = usePipelines()
  const [v, setV] = useState<ProjectValues>(toValues(project))
  const [saved, setSaved] = useState(false)
  const [archive, setArchive] = useState(false)
  useEffect(() => setV(toValues(project)), [project])
  const set = (patch: Partial<ProjectValues>) => {
    setSaved(false)
    setV((x) => ({ ...x, ...patch }))
  }
  const dirty = JSON.stringify(v) !== JSON.stringify(toValues(project))
  const err = m.patch.error instanceof ApiError ? m.patch.error : null

  function save() {
    // the rules are edited on the Memory tab and are not part of this form
    const { instructions: _rules, default_pipeline_id, ...rest } = v
    // 0 clears the default pipeline: None
    m.patch.mutate({ ...rest, default_pipeline_id: default_pipeline_id ?? 0, setup_secrets: v.setup_secrets.filter((n) => project.secrets.some((x) => x.name === n)), worker_ids: v.all_workers ? [] : v.worker_ids }, { onSuccess: () => setSaved(true) })
  }

  useUnsaved('settings', dirty)

  return (
    <>
      <div className="stack-cards">
        <Repositories project={project} />
        <form
          className="stack-cards"
          onSubmit={(e) => {
            e.preventDefault()
            save()
          }}
        >
          <Card>
            <CardHeader title="Name" />
            <div className="card-body">
              <NameField v={v} set={set} error={err?.fields.name} />
            </div>
          </Card>
          <Card>
            <CardHeader title="Workers" help="project.workers" />
            <div className="card-body">
              <WorkersField v={v} set={set} workers={workers.data ?? []} />
            </div>
          </Card>
          <Card>
            <CardHeader title="Setup script" help="project.setup_script" />
            <div className="card-body">
              <SetupScriptField v={v} set={set} secretNames={project.secrets.map((x) => x.name)} />
            </div>
          </Card>
          <Card>
            <CardHeader title="Limits" />
            <div className="card-body">
              <LimitsField v={v} set={set} pipelines={pipelines.data ?? []} />
            </div>
          </Card>
          <div className="save-bar">
            {m.patch.isError && <span className="text-red" role="alert">{errorText(m.patch.error)}</span>}
            {saved && !dirty && <span className="text-green" role="status">Saved</span>}
            <Button variant="primary" type="submit" busy={m.patch.isPending} disabled={!dirty}>
              Save changes
            </Button>
          </div>
        </form>
        <Secrets project={project} />
        <ServicesCard owner="projects" id={project.id} />
        <CacheCard projectId={project.id} />
        <Card>
          <CardHeader title="Archive project" />
          <div className="card-body stack">
            <p className="muted">Hides the project from lists. Its tasks and history are kept. It is not possible while tasks are active.</p>
            <div>
              <Button variant="danger-text" onClick={() => setArchive(true)}>Archive project</Button>
            </div>
          </div>
        </Card>
      </div>
      {archive && (
        <ConfirmDialog
          title={`Archive ${project.name}?`}
          body="You can no longer start tasks in it. Finished tasks stay available."
          confirmLabel="Archive project"
          busy={m.archive.isPending}
          error={m.archive.error}
          onClose={() => setArchive(false)}
          onConfirm={() => m.archive.mutate(undefined, { onSuccess: () => nav('/projects') })}
        />
      )}
    </>
  )
}

export function ProjectSettingsPage() {
  const id = Number(useParams().id)
  const q = useProject(id)
  if (!Number.isFinite(id)) return <Empty title="This project does not exist" action={<LinkButton to="/projects">All projects</LinkButton>} />
  if (q.isPending) return <Loading label="Loading the project..." />
  if (q.isError) {
    if (q.error instanceof ApiError && q.error.status === 404)
      return <Empty title="This project does not exist" action={<LinkButton to="/projects">All projects</LinkButton>}>It may have been archived.</Empty>
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  }
  return <Settings project={q.data} />
}
