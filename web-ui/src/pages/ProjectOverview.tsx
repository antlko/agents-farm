import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { useActions, useMemory, useProject, useTasks, useWorkers } from '../api/hooks'
import type { Project, ProjectAction } from '../api/types'
import { Async, Button, Card, CardHeader, Empty, HelpTip, Notice, StatusMarker } from '../ui'
import { ago } from '../lib/format'
import { rowAction, taskStatus } from '../lib/status'
import { useNow } from '../lib/useNow'
import { ActionDialog, ACTION_HELP } from '../components/ActionDialog'
import { NO_FILTERS, TasksCard, type TaskFilters } from '../components/TasksCard'

/** Tasks that wait for a person, then one row for the suggestions to the project memory. Absent when empty. */
function NeedsYou({ project }: { project: Project }) {
  const q = useTasks({ project_id: project.id, status: 'needs_human', limit: 20 })
  const tasks = q.data?.items ?? []
  const open = project.open_proposals
  if (tasks.length === 0 && open === 0) return null
  return (
    <Card>
      <CardHeader title="Needs you" />
      <ul className="needs-list">
        {tasks.map((t) => {
          const st = taskStatus(t)
          const act = rowAction(t)
          return (
            <li key={t.id}>
              <span>
                <Link to={`/tasks/${t.id}`} className="task-title">
                  {t.title}
                </Link>
                <span className="sub">
                  <StatusMarker label={t.stage_label} tone={st.tone} />
                </span>
              </span>
              <Link className="btn btn-secondary btn-small" to={act.to}>
                {act.label}
              </Link>
            </li>
          )
        })}
        {open > 0 && (
          <li>
            <span>
              <span className="task-title">{`${open} ${open === 1 ? 'suggestion' : 'suggestions'} for the project memory`}</span>
              <span className="sub">Nothing is saved until you approve it.</span>
            </span>
            <Link className="btn btn-secondary btn-small" to={`/projects/${project.id}/memory`}>
              Review
            </Link>
          </li>
        )}
      </ul>
    </Card>
  )
}

/** The first sentence; the rest is behind the "?" button. */
const firstSentence = (s: string) => /^.*?[.!?](?=\s|$)/s.exec(s)?.[0] ?? s

function ActionRow({ action, onStart }: { action: ProjectAction; onStart: () => void }) {
  const last = action.last_task
  const help = ACTION_HELP[action.id]
  return (
    <li className="function-row">
      <div>
        <div className="title-row">
          <p className="strong">{action.title}</p>
          {help && <HelpTip id={help} />}
        </div>
        <p className="muted">{firstSentence(action.description)}</p>
        {last && !action.running_task && (
          <p className="sub">
            Last run: <Link to={`/tasks/${last.id}`}>task #{last.id}</Link>, {ago(last.at)}
          </p>
        )}
      </div>
      {action.running_task ? (
        <Link className="btn btn-secondary btn-small" to={`/tasks/${action.running_task.id}`}>
          Running: task #{action.running_task.id}
        </Link>
      ) : (
        <Button small onClick={onStart} aria-label={`${action.button}: ${action.title}`}>
          {action.button}
        </Button>
      )}
    </li>
  )
}

/** The project has nothing yet and nobody set it up: say so, with the same button as the function row. */
function SetupNotice({ project, setup }: { project: Project; setup: ProjectAction }) {
  const mem = useMemory(project.id)
  const empty = project.instructions.trim() === '' && project.skills.length === 0 && mem.data !== undefined && mem.data.facts_total === 0
  if (!empty || setup.last_task || setup.running_task) return null
  return (
    <Notice tone="neutral" title="This project has no rules, notes or skills yet">
      {setup.title} reads the repository and suggests what is missing. You approve each item. Start it under Project functions.
    </Notice>
  )
}

function Overview({ project }: { project: Project }) {
  const now = useNow()
  const workers = useWorkers()
  const actions = useActions(project.id)
  const [filters, setFilters] = useState<TaskFilters>({ ...NO_FILTERS, projectId: project.id })
  const [dialog, setDialog] = useState<string | null>(null)
  const open = actions.data?.find((a) => a.id === dialog) ?? null
  const setup = actions.data?.find((a) => a.id === 'setup')
  return (
    <div className="overview">
      <div className="overview-main">
        {setup && <SetupNotice project={project} setup={setup} />}
        <NeedsYou project={project} />
        <TasksCard
          filters={filters}
          setFilters={setFilters}
          projects={[project]}
          workers={workers.data ?? []}
          now={now}
          hasProjects
          inProject={project.id}
          footer={
            <Link to={`/?project=${project.id}`} className="text-link">
              All tasks of this project
            </Link>
          }
        />
      </div>
      <aside className="overview-side" aria-label="Project functions">
        <Card>
          <CardHeader title="Project functions" help="project.functions" note="Nothing is written to the repository." />
          <Async query={actions} loading="Loading the functions...">
            {(list) =>
              list.length === 0 ? (
                <Empty title="No functions yet" />
              ) : (
                <ul className="action-list">
                  {list.map((a) => (
                    <ActionRow key={a.id} action={a} onStart={() => setDialog(a.id)} />
                  ))}
                </ul>
              )
            }
          </Async>
        </Card>
      </aside>
      {open && <ActionDialog project={project} action={open} onClose={() => setDialog(null)} />}
    </div>
  )
}

export function ProjectOverviewPage() {
  const id = Number(useParams().id)
  const q = useProject(id)
  if (!Number.isFinite(id)) return <Empty title="This project does not exist" />
  return <Async query={q}>{(p) => <Overview project={p} />}</Async>
}
