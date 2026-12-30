import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { ApiError, errorText, stepIssues, type StepIssue } from '../api/client'
import { useAgents, useCommitAuthors, useCreateTask, usePipelines, usePreview, useProjects, useWorkers } from '../api/hooks'
import type { NodeLostPolicy, Pipeline, PipelineStep, Project, Spec } from '../api/types'
import { Button, Dot, Empty, ErrorState, Field, HelpTip, LinkButton, Loading, PageTitle, ProjectMarker, type HelpId } from '../ui'
import { hours } from '../lib/format'
import { POLICY_LABEL, TIME_LIMITS } from '../lib/labels'
import { useLeaveGuard } from '../lib/leaveGuard'
import { pipelineAsks, setPipelineAsks, specChanged } from '../lib/pipelineEdit'
import { componentOf } from '../api/models'
import { pushOnly as isPushOnly } from '../lib/status'
import { StepEditor } from '../components/StepEditor'
import { TaskSidePanel } from '../components/TaskSidePanel'

const clone = <T,>(v: T): T => JSON.parse(JSON.stringify(v)) as T

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

function Section({ title, help, children }: { title: string; help?: HelpId; children: React.ReactNode }) {
  return (
    <div className="form-section">
      <div className="form-section-label title-row">
        <h3>{title}</h3>
        {help && <HelpTip id={help} />}
      </div>
      <div className="form-section-body">{children}</div>
    </div>
  )
}

function Form({ projects, pipelines }: { projects: Project[]; pipelines: Pipeline[] }) {
  const nav = useNavigate()
  const [params] = useSearchParams()
  const workers = useWorkers()
  const create = useCreateTask()
  const authors = useCommitAuthors()

  const initial = projects.find((p) => p.id === Number(params.get('project'))) ?? projects[0]!
  const [projectId, setProjectId] = useState(initial.id)
  const project = projects.find((p) => p.id === projectId) ?? initial

  const [repoId, setRepoId] = useState<number | null>(project.repositories[0]?.id ?? null)
  const repo = project.repositories.find((r) => r.id === repoId) ?? null
  const [branch, setBranch] = useState(project.repositories[0]?.base_branch ?? 'main')
  const [description, setDescription] = useState('')
  const [doneWhen, setDoneWhen] = useState('')
  // None is a real choice: a project without a default pipeline starts with nothing chosen
  const defaultPipeline = pipelines.find((p) => p.id === project.default_pipeline_id) ?? null
  const [pipelineId, setPipelineId] = useState<number | null>(defaultPipeline?.id ?? null)
  const saved = pipelines.find((p) => p.id === pipelineId) ?? null
  const [spec, setSpec] = useState<Spec | null>(saved ? clone(saved.spec) : null)
  const [selected, setSelected] = useState(spec?.steps[0]?.id ?? '')
  /** texts in the step settings that cannot be a value: the task would start without them */
  const [unfinished, setUnfinished] = useState<StepIssue[]>([])
  const [workerId, setWorkerId] = useState<number | null>(null)
  // null: nothing chosen here, so the pipeline's value counts, else the project's (the order of the server)
  const [chosenPolicy, setPolicy] = useState<NodeLostPolicy | null>(null)
  const policy = chosenPolicy ?? (spec?.on_node_lost || project.on_node_lost)
  const [limit, setLimit] = useState(project.time_limit_s)
  const [repoFilter, setRepoFilter] = useState('')
  // null: the project's default (the box shows it). Set once the person touches the box.
  const [suggestFacts, setSuggestFacts] = useState<boolean | null>(null)
  /** null = the farm's own author */
  const [authorId, setAuthorId] = useState<number | null>(null)

  /** when the server refused the task: a newer preview knows better than that answer */
  const [refusedAt, setRefusedAt] = useState(0)
  /** The answer to an earlier try says nothing about what is chosen now. */
  function forget() {
    if (create.isError) create.reset()
  }
  /** counts "Undo changes" */
  const [undone, setUndone] = useState(0)

  function chooseProject(p: Project) {
    forget()
    setProjectId(p.id)
    setRepoId(p.repositories[0]?.id ?? null)
    setBranch(p.repositories[0]?.base_branch ?? 'main')
    const pl = pipelines.find((x) => x.id === p.default_pipeline_id) ?? null
    setPipelineId(pl?.id ?? null)
    setSpec(pl ? clone(pl.spec) : null)
    setSelected(pl?.spec.steps[0]?.id ?? '')
    setWorkerId(null)
    setPolicy(null)
    setLimit(p.time_limit_s)
    setSuggestFacts(null)
  }
  function choosePipeline(pl: Pipeline | null) {
    forget()
    setPipelineId(pl?.id ?? null)
    setSpec(pl ? clone(pl.spec) : null)
    setSelected(pl?.spec.steps[0]?.id ?? '')
    setPolicy(null)
  }

  const previewReq = useMemo(
    () => (spec && repoId ? { project_id: projectId, repository_id: repoId, pipeline: spec, worker_id: workerId } : null),
    [spec, repoId, projectId, workerId],
  )
  const debounced = useDebounced(previewReq, 300)
  const preview = usePreview(debounced)
  // a refused task names its problems in the same way as the preview
  const refused = stepIssues(create.error)
  const settled = refused.length > 0 && preview.dataUpdatedAt > refusedAt
  const problems = preview.isError ? stepIssues(preview.error) : settled ? [] : refused
  function changeSpec(s: Spec) {
    forget()
    setSpec(s)
  }

  const agents = useAgents(projectId)
  const usualAsks = (s: PipelineStep) => componentOf(s, agents.data ?? [])?.asks ?? ''
  const canAsk = !!spec && !!agents.data && spec.steps.some((s) => s.type === 'plan' || s.type === 'agent')

  const profiles = useMemo(() => {
    const names = new Set<string>()
    for (const w of workers.data ?? []) for (const p of w.profiles) names.add(p.name)
    return names.size ? [...names] : ['claude', 'codex']
  }, [workers.data])
  const harnesses = useMemo(() => {
    const m: Record<string, string> = { claude: 'claude', codex: 'codex' }
    for (const w of workers.data ?? []) for (const p of w.profiles) m[p.name] = p.local ? 'local' : p.harness
    return m
  }, [workers.data])

  const blocked = (preview.data?.blocked_steps ?? []).map((b) => ({ step: b.step_id, field: b.field, message: b.text }))
  const changed = !!(spec && saved && specChanged(spec, saved.spec))
  // half-written work is not lost to a link without asking (a created task goes on by itself)
  useLeaveGuard(!create.isSuccess && (description.trim() !== '' || doneWhen.trim() !== '' || changed))
  const visibleRepos = project.repositories.filter((r) => r.name.toLowerCase().includes(repoFilter.toLowerCase()) || r.url.toLowerCase().includes(repoFilter.toLowerCase()))

  // the server refuses a worker the project may not use
  const allowed = (workers.data ?? []).filter((w) => project.all_workers || project.worker_ids.includes(w.id))

  const provider = project.repositories.find((r) => r.id === repoId)?.provider ?? 'github'
  const pushOnly = isPushOnly(provider)
  // the author matters only when a pull request step commits, and there is a choice
  const authorList = authors.data?.authors ?? []
  const showAuthor = !!spec?.steps.some((x) => x.type === 'pull_request') && authorList.length > 0

  function submit() {
    if (!spec || !repoId || !description.trim() || unfinished.length > 0) return
    create.mutate(
      {
        project_id: projectId,
        repository_id: repoId,
        base_branch: branch.trim() || repo?.base_branch || 'main',
        description: description.trim(),
        done_when: doneWhen.trim(),
        pipeline_name: saved?.name ?? spec.name,
        pipeline: spec,
        worker_id: workerId,
        on_node_lost: policy,
        time_limit_s: limit,
        suggest_facts: suggestFacts,
        commit_author_id: showAuthor ? authorId : null,
      },
      { onSuccess: (t) => nav(`/tasks/${t.id}`), onError: () => setRefusedAt(Date.now()) },
    )
  }

  if (pipelines.length === 0)
    return <Empty title="No pipeline is available" action={<LinkButton to="/pipelines">Open Pipelines</LinkButton>}>A task needs a pipeline. Create one on the Pipelines page.</Empty>

  const createErr = create.error instanceof ApiError ? create.error : null
  return (
    <div className="two-col">
      <form
        className="card form-card"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <Section title="Project" help="newtask.project">
          <div className="toggle-row" role="radiogroup" aria-label="Project">
            {projects.map((p) => (
              <button key={p.id} type="button" role="radio" aria-checked={p.id === projectId} className={`toggle${p.id === projectId ? ' is-on' : ''}`} onClick={() => chooseProject(p)}>
                <ProjectMarker name={p.name} color={p.color} />
              </button>
            ))}
            <Link to="/projects/new" className="text-link">
              New project
            </Link>
          </div>
        </Section>

        <Section title="Task">
          <Field label="What should be done, and why?" htmlFor="task-desc" error={createErr?.fields.description}>
            <textarea id="task-desc" rows={4} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="For example: The settings page crashes when the name is empty. Show an error instead." />
          </Field>
          <Field label="Done when (optional)" htmlFor="task-done" hint="How will you know it works?">
            <input id="task-done" value={doneWhen} onChange={(e) => setDoneWhen(e.target.value)} />
          </Field>
          {spec && canAsk && (
            <div className="label-row">
              <label className="check-row">
                <input type="checkbox" checked={!pipelineAsks(spec, usualAsks)} onChange={(e) => changeSpec(setPipelineAsks(spec, !e.target.checked, saved?.spec ?? null, usualAsks))} />
                <span className="strong">Do not ask me questions</span>
              </label>
              <HelpTip id="newtask.no_questions" />
            </div>
          )}
        </Section>

        <Section title="Repository" help="newtask.repository">
          {project.repositories.length === 0 ? (
            <Empty title="This project has no repository" action={<LinkButton to={`/projects/${project.id}/settings`}>Add a repository</LinkButton>}>
              Add the repository address and an access token in the project settings.
            </Empty>
          ) : (
            <>
              {project.repositories.length > 6 && (
                <input type="search" aria-label={`Find in ${project.repositories.length} repositories`} placeholder={`Find in ${project.repositories.length} repositories`} value={repoFilter} onChange={(e) => setRepoFilter(e.target.value)} />
              )}
              <div className="tiles" role="radiogroup" aria-label="Repository">
                {visibleRepos.map((r) => (
                  <label key={r.id} className={`tile-choice${r.id === repoId ? ' is-on' : ''}`}>
                    <input
                      type="radio"
                      name="repo"
                      checked={r.id === repoId}
                      onChange={() => {
                        forget()
                        setRepoId(r.id)
                        setBranch(r.base_branch)
                      }}
                    />
                    <span>
                      <span className="strong">{r.name}</span> <span className="muted">from {r.base_branch}</span>
                    </span>
                  </label>
                ))}
              </div>
              <Field label="Branch to start from" htmlFor="task-branch" help="task.branch">
                <input id="task-branch" className="mono" value={branch} onChange={(e) => setBranch(e.target.value)} />
              </Field>
            </>
          )}
        </Section>

        <div className="form-section form-section-wide">
          <div className="form-section-label title-row">
            <h3>Pipeline</h3>
            <HelpTip id="newtask.pipeline" />
          </div>
          <div className="pipeline-select">
            <label className="visually-hidden" htmlFor="pipeline-select">Pipeline</label>
            <select id="pipeline-select" value={pipelineId ?? ''} onChange={(e) => choosePipeline(pipelines.find((p) => p.id === Number(e.target.value)) ?? null)}>
              {pipelineId === null && <option value="">Choose a pipeline</option>}
              {pipelines.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
          {spec ? (
          <StepEditor
            key={`${projectId}:${pipelineId}`}
            spec={spec}
            onChange={changeSpec}
            selected={selected}
            onSelect={setSelected}
            project={project}
            profiles={profiles}
            harnesses={harnesses}
            blocked={preview.isError ? [] : blocked}
            errors={problems}
            warnings={preview.data?.warnings ?? []}
            onUnfinished={setUnfinished}
            undone={undone}
          />
          ) : (
            <p className="muted" role="status">
              No pipeline is chosen. Choose one above: it decides which steps the task goes through.
            </p>
          )}
          {changed && saved && (
            <div className="changed-note">
              <span>
                <Dot tone="warning" /> Changed for this task only. The saved pipeline stays as it is.
              </span>
              <Button
                small
                variant="text"
                onClick={() => {
                  changeSpec(clone(saved.spec))
                  setUndone((n) => n + 1)
                  setSelected(saved.spec.steps[0]?.id ?? '')
                }}
              >
                Undo changes
              </Button>
            </div>
          )}
        </div>

        <Section title="Run" help="newtask.project">
          <Field label="Worker" htmlFor="task-worker">
            <select id="task-worker" value={workerId ?? ''} onChange={(e) => {
                forget()
                setWorkerId(e.target.value ? Number(e.target.value) : null)
              }}>
              <option value="">Any suitable worker</option>
              {allowed.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="If the worker disappears" htmlFor="task-policy" help="pipeline.lost">
            <select id="task-policy" value={policy} onChange={(e) => setPolicy(e.target.value as NodeLostPolicy)}>
              {(Object.keys(POLICY_LABEL) as NodeLostPolicy[]).map((k) => (
                <option key={k} value={k}>
                  {POLICY_LABEL[k]}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Time limit" htmlFor="task-limit" help="task.time_limit">
            <select id="task-limit" value={limit} onChange={(e) => setLimit(Number(e.target.value))}>
              {[...new Set([...TIME_LIMITS, project.time_limit_s])].sort((a, b) => a - b).map((s) => (
                <option key={s} value={s}>
                  {hours(s)}
                </option>
              ))}
            </select>
          </Field>
          {showAuthor && (
            <Field label="Commit author" htmlFor="task-author" help="newtask.commit_author" error={createErr?.fields.commit_author_id}>
              <select id="task-author" value={authorId !== null && authorList.some((a) => a.id === authorId) ? authorId : ''} onChange={(e) => setAuthorId(e.target.value ? Number(e.target.value) : null)}>
                <option value="">{authors.data?.bot.name} (bot)</option>
                {authorList.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name} ({a.email})
                  </option>
                ))}
              </select>
            </Field>
          )}
          <div className="label-row">
            <label className="check-row">
              <input type="checkbox" checked={suggestFacts ?? project.suggest_facts} onChange={(e) => setSuggestFacts(e.target.checked)} />
              <span className="strong">Suggest facts for project memory</span>
            </label>
            <HelpTip id="memory.suggest" />
          </div>
        </Section>
      </form>

      <TaskSidePanel
        description={description}
        hasRepo={repoId !== null}
        hasPipeline={spec !== null}
        preview={preview.data}
        loading={preview.isFetching && !preview.data}
        failed={preview.isError}
        failure={preview.isError && problems.length === 0 ? errorText(preview.error) : undefined}
        problems={problems.length + unfinished.length}
        project={project}
        steps={spec?.steps ?? []}
        workersConnected={workers.data?.length ?? 0}
        pushOnly={pushOnly}
        submitting={create.isPending}
        error={create.isError && !settled && !createErr?.fields.description ? errorText(create.error) : null}
        onSubmit={submit}
      />
    </div>
  )
}

export function NewTaskPage() {
  const projects = useProjects()
  const pipelines = usePipelines()
  return (
    <>
      <PageTitle title="New task" />
      {projects.isPending || pipelines.isPending ? (
        <Loading />
      ) : projects.isError ? (
        <ErrorState error={projects.error} onRetry={() => void projects.refetch()} />
      ) : pipelines.isError ? (
        <ErrorState error={pipelines.error} onRetry={() => void pipelines.refetch()} />
      ) : projects.data.length === 0 ? (
        <Empty title="Create a project first" action={<LinkButton to="/projects/new" variant="primary">New project</LinkButton>}>
          A project tells the farm which repository to work in, how to test it and which workers may be used. It takes about a minute.
        </Empty>
      ) : (
        <Form projects={projects.data} pipelines={pipelines.data} />
      )}
    </>
  )
}
