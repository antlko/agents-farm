import { useState, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { Trash2 } from 'lucide-react'
import { ApiError, errorText } from '../api/client'
import { useCreateProject, useGitAccounts, usePipelines, useProjects, useWorkers } from '../api/hooks'
import type { Project } from '../api/types'
import { Async, Button, Card, CardHeader, Dot, Empty, HelpTip, LinkButton, Notice, PageTitle, ProjectMarker, type HelpId } from '../ui'
import { plural } from '../lib/format'
import {
  COLORS,
  DEFAULT_VALUES,
  instructionsSummary,
  limitsSummary,
  pipelineSummary,
  SECRET_NAME,
  setupSummary,
  workersSummary,
  type ProjectValues,
} from '../lib/projectForm'
import { InstructionsField, LimitsField, NameField, RepoFields, RepoPicker, SetupScriptField, WorkersField, type PickedRepo, type RepoValues } from '../components/ProjectFields'

function workersLabel(p: Project): string {
  return p.all_workers ? 'All workers' : plural(p.worker_ids.length, 'selected worker')
}

export function ProjectsPage() {
  const q = useProjects()
  return (
    <>
      <PageTitle title="Projects">
        <LinkButton to="/projects/new" variant="primary">
          New project
        </LinkButton>
      </PageTitle>
      <Async query={q}>
        {(projects) =>
          projects.length === 0 ? (
            <Card>
              <Empty title="No projects yet" action={<LinkButton to="/projects/new" variant="primary">New project</LinkButton>}>
                A project is one or more git repositories plus how to set them up. Tasks always belong to a project.
              </Empty>
            </Card>
          ) : (
            <Card>
              <div className="table-scroll">
                <table className="table projects-table">
                  <thead>
                    <tr>
                      <th>Project</th>
                      <th>Repositories</th>
                      <th>Workers</th>
                      <th>Active tasks</th>
                      <th>
                        <span className="visually-hidden">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {projects.map((p) => (
                      <tr key={p.id}>
                        <td className="cell-task">
                          <Link to={`/projects/${p.id}`} className="task-title">
                            <ProjectMarker name={p.name} color={p.color} />
                          </Link>
                        </td>
                        <td data-label="Repositories">{p.repositories.length === 0 ? <span className="text-red">None, add one</span> : p.repositories.map((r) => r.name).join(', ')}</td>
                        <td data-label="Workers">{workersLabel(p)}</td>
                        <td data-label="Active tasks">{p.active_tasks}</td>
                        <td className="cell-action">
                          <span className="row-gap">
                            <LinkButton small to={`/tasks/new?project=${p.id}`}>
                              New task
                            </LinkButton>
                            <LinkButton small to={`/projects/${p.id}/settings`}>
                              Settings
                            </LinkButton>
                          </span>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
          )
        }
      </Async>
    </>
  )
}

function Row({ title, help, summary, children, open, onToggle }: { title: string; help?: HelpId; summary: string; children: ReactNode; open: boolean; onToggle: () => void }) {
  return (
    <div className="form-row">
      <div className="form-row-head">
        <div>
          <div className="title-row">
            <h3>{title}</h3>
            {help && <HelpTip id={help} />}
          </div>
          <p className="muted">{summary}</p>
        </div>
        <Button variant="text" aria-expanded={open} onClick={onToggle}>
          {open ? 'Close' : 'Change'}
        </Button>
      </div>
      {open && <div className="form-row-body">{children}</div>}
    </div>
  )
}

interface SecretDraft {
  name: string
  value: string
}

export function NewProjectPage() {
  const nav = useNavigate()
  const workers = useWorkers()
  const pipelines = usePipelines()
  const projects = useProjects()
  const create = useCreateProject()
  const [v, setV] = useState<ProjectValues>({ ...DEFAULT_VALUES })
  const accounts = useGitAccounts()
  const [picked, setPicked] = useState<PickedRepo[]>([])
  const [repos, setRepos] = useState<RepoValues[]>([{ url: '', base_branch: 'main', token: '' }])
  const [showUrl, setShowUrl] = useState(false)
  const [pipelineTouched, setPipelineTouched] = useState(false)
  const [secrets, setSecrets] = useState<SecretDraft[]>([])
  const [open, setOpen] = useState<string | null>(null)
  const set = (patch: Partial<ProjectValues>) => {
    if ('default_pipeline_id' in patch) setPipelineTouched(true)
    setV((x) => ({ ...x, ...patch }))
  }
  const w = workers.data ?? []
  // E4: new projects preselect Default until the user chooses something else (None included)
  const defaultId = pipelines.data?.find((p) => p.name === 'Default')?.id ?? null
  const pipelineId = pipelineTouched ? v.default_pipeline_id : defaultId
  const noAccounts = accounts.data !== undefined && accounts.data.length === 0
  const urlVisible = noAccounts || showUrl || repos.some((r) => r.url.trim())

  const usedRepos = repos.filter((r) => r.url.trim())
  const repoCount = usedRepos.length + picked.length
  const secretNames = secrets.filter((s) => SECRET_NAME.test(s.name)).map((s) => s.name)
  const secretErr = secrets.find((s) => (s.name || s.value) && (!SECRET_NAME.test(s.name) || s.value.length < 4))
  const name = v.name.trim()
  const ready = !!name && repoCount > 0 && !secretErr
  const err = create.error instanceof ApiError ? create.error : null

  // pick the next palette colour once the list is known, without overriding a choice
  const colorHint = projects.data ? COLORS[projects.data.length % COLORS.length] : undefined

  function submit() {
    if (!ready) return
    create.mutate(
      {
        ...v,
        name,
        default_pipeline_id: pipelineId,
        setup_secrets: v.setup_secrets.filter((n) => secretNames.includes(n)),
        color: v.color === DEFAULT_VALUES.color && colorHint ? colorHint : v.color,
        repositories: [
          ...picked.map((p) => ({ url: p.url, base_branch: p.base_branch, token: '', git_account_id: p.account_id })),
          ...usedRepos.map((r) => ({ url: r.url.trim(), base_branch: r.base_branch.trim() || 'main', token: r.token, git_account_id: null })),
        ],
        secrets: secrets.filter((s) => s.name && s.value).map((s) => ({ name: s.name, value: s.value })),
        worker_ids: v.all_workers ? [] : v.worker_ids,
      },
      { onSuccess: (p) => nav(`/tasks/new?project=${p.id}`) },
    )
  }

  const title = !name ? 'Give the project a name' : repoCount === 0 ? 'Choose a repository' : 'Ready to create'
  const text = !name ? 'Then add a repository.' : repoCount === 0 ? 'A project needs at least one.' : `${plural(repoCount, 'repository', 'repositories')}, ${v.all_workers ? 'all workers' : `${v.worker_ids.length} of ${w.length} workers`}`

  return (
    <>
      <PageTitle title="New project" />
      <div className="two-col">
        <form className="card form-card" onSubmit={(e) => { e.preventDefault(); submit() }}>
          <div className="form-section">
            <div className="form-section-label">
              <h3>Name</h3>
            </div>
            <div className="form-section-body">
              <NameField v={{ ...v, color: v.color === DEFAULT_VALUES.color && colorHint ? colorHint : v.color }} set={set} error={err?.fields.name} />
            </div>
          </div>
          <div className="form-section">
            <div className="form-section-label title-row">
              <h3>Repositories</h3>
              <HelpTip id="project.repositories" />
            </div>
            <div className="form-section-body stack">
              <RepoPicker picked={picked} onChange={setPicked} />
              {urlVisible ? (
                <>
                  {!noAccounts && <h4 className="subhead">Use a repository URL</h4>}
                  {repos.map((r, i) => (
                    <div key={i} className="repo-box">
                      <RepoFields idPrefix={`repo${i}`} value={r} onChange={(nv) => setRepos(repos.map((x, j) => (j === i ? nv : x)))} />
                      {repos.length > 1 && (
                        <Button small variant="danger-text" onClick={() => setRepos(repos.filter((_, j) => j !== i))}>
                          Remove
                        </Button>
                      )}
                    </div>
                  ))}
                  <div>
                    <Button small onClick={() => setRepos([...repos, { url: '', base_branch: 'main', token: '' }])}>
                      Add another repository
                    </Button>
                  </div>
                </>
              ) : (
                <div>
                  <Button small onClick={() => setShowUrl(true)}>Use a repository URL</Button>
                </div>
              )}
            </div>
          </div>
          <Row title="Workers" help="project.workers" summary={workersSummary(v, w)} open={open === 'workers'} onToggle={() => setOpen(open === 'workers' ? null : 'workers')}>
            <WorkersField v={v} set={set} workers={w} />
          </Row>
          <Row title="Setup script" help="project.setup_script" summary={setupSummary(v)} open={open === 'setup'} onToggle={() => setOpen(open === 'setup' ? null : 'setup')}>
            <SetupScriptField v={v} set={set} secretNames={secretNames} />
          </Row>
          <Row title="Rules" help="memory.rules" summary={instructionsSummary(v)} open={open === 'instr'} onToggle={() => setOpen(open === 'instr' ? null : 'instr')}>
            <InstructionsField v={v} set={set} />
          </Row>
          <Row title="Secrets" help="project.secrets" summary={secrets.length === 0 ? 'None' : plural(secrets.length, 'secret')} open={open === 'secrets'} onToggle={() => setOpen(open === 'secrets' ? null : 'secrets')}>
            <div className="stack">
              <p className="muted">Use test keys only. A value is never shown again after you save it.</p>
              {secrets.map((s, i) => (
                <div key={i} className="secret-row">
                  <input aria-label="Secret name" className="mono" placeholder="STRIPE_TEST_KEY" value={s.name} onChange={(e) => setSecrets(secrets.map((x, j) => (j === i ? { ...x, name: e.target.value.toUpperCase() } : x)))} />
                  <input aria-label="Secret value" type="password" autoComplete="off" placeholder="Value" value={s.value} onChange={(e) => setSecrets(secrets.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))} />
                  <Button small variant="danger-text" aria-label="Remove secret" onClick={() => setSecrets(secrets.filter((_, j) => j !== i))}>
                    <Trash2 size={14} aria-hidden="true" /> Remove
                  </Button>
                </div>
              ))}
              {secretErr && <p className="field-error">Names use capital letters, digits and underscores, starting with a letter. Values need at least 4 characters.</p>}
              <div>
                <Button small onClick={() => setSecrets([...secrets, { name: '', value: '' }])}>
                  Add secret
                </Button>
              </div>
            </div>
          </Row>
          <Row title="Limits" summary={`${limitsSummary(v)}. Default pipeline: ${pipelineSummary({ default_pipeline_id: pipelineId }, pipelines.data ?? [])}`} open={open === 'limits'} onToggle={() => setOpen(open === 'limits' ? null : 'limits')}>
            <LimitsField v={{ ...v, default_pipeline_id: pipelineId }} set={set} pipelines={pipelines.data ?? []} />
          </Row>
        </form>

        <aside className="side-panel" aria-label="Project summary">
          <Card className="side-card">
            <div className="side-status" role="status">
              <Dot tone={ready ? 'success' : 'neutral'} />
              <div>
                <p className="side-title">{title}</p>
                <p className="muted">{text}</p>
              </div>
            </div>
            {create.isError && !err?.fields.name && <Notice tone="error" role="alert">{errorText(create.error)}</Notice>}
            <Button variant="primary" className="btn-block" busy={create.isPending} disabled={!ready} onClick={submit}>
              Create project
            </Button>
            <Link to="/projects" className="side-link">
              Cancel
            </Link>
          </Card>
          <Card className="side-card">
            <CardHeader title="What happens next" />
            <ol className="steps pad">
              <li>The server checks the repositories when you start a task.</li>
              <li>You create a task. Its pipeline decides which agents work on it.</li>
              <li>You look at the result. With the Default pipeline nothing is pushed before you approve it.</li>
            </ol>
          </Card>
        </aside>
      </div>
    </>
  )
}
