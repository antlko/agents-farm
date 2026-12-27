import { lazy, Suspense, useEffect, type ReactNode } from 'react'
import { Navigate, Route, Routes } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { onUnauthorized } from '../api/client'
import { keys, useSession } from '../api/hooks'
import { ErrorState, Loading } from '../ui'
import { Layout } from './Layout'
import { ControlRoom } from '../pages/ControlRoom'
import { AlertsPage } from '../pages/Alerts'
import { LoginPage, SetupPage } from '../pages/Auth'
import { NewTaskPage } from '../pages/NewTask'
import { TaskPage } from '../pages/Task'
import { NewProjectPage, ProjectsPage } from '../pages/Projects'
import { ProjectSettingsPage } from '../pages/ProjectSettings'
import { WorkerPage } from '../pages/Worker'
import { LlmNodePage } from '../pages/LlmNode'
import { ConnectionsPage } from '../pages/Connections'
import { AgentsPage } from '../pages/Agents'
import { AgentPage, NewAgentPage } from '../pages/Agent'
import { ProjectAgentPage, ProjectAgentsPage } from '../pages/ProjectAgents'
import { ProjectPage } from '../pages/Project'
import { ProjectOverviewPage } from '../pages/ProjectOverview'
import { ProjectMemoryPage } from '../pages/ProjectMemory'
import { ProjectSkillsPage } from '../pages/ProjectSkills'
import { NotFound } from '../pages/NotFound'

// Loaded on demand: the pipeline pages, the files, the shared texts and the FAQ (all of its text).
const PipelinesPage = lazy(() => import('../pages/Pipelines').then((m) => ({ default: m.PipelinesPage })))
const PipelinePage = lazy(() => import('../pages/Pipelines').then((m) => ({ default: m.PipelinePage })))
const FarmFilesPage = lazy(() => import('../pages/FarmFiles').then((m) => ({ default: m.FarmFilesPage })))
const SharedTextsPage = lazy(() => import('../pages/SharedTexts').then((m) => ({ default: m.SharedTextsPage })))
const FaqPage = lazy(() => import('../pages/Faq').then((m) => ({ default: m.FaqPage })))
const load = (page: ReactNode) => <Suspense fallback={<Loading />}>{page}</Suspense>

function Protected() {
  const session = useSession()
  const qc = useQueryClient()
  useEffect(() => onUnauthorized(() => void qc.invalidateQueries({ queryKey: keys.session })), [qc])
  if (session.isPending) return <div className="full-page"><Loading label="Connecting to the farm..." /></div>
  if (session.isError) return <div className="full-page"><ErrorState error={session.error} onRetry={() => void session.refetch()} /></div>
  if (session.data.state === 'setup') return <Navigate to="/setup" replace />
  if (session.data.state === 'signed_out') return <Navigate to="/login" replace />
  return <Layout session={session.data} />
}

export function App() {
  return (
    <Routes>
      <Route path="/setup" element={<SetupPage />} />
      <Route path="/login" element={<LoginPage />} />
      <Route element={<Protected />}>
        <Route index element={<ControlRoom />} />
        <Route path="alerts" element={<AlertsPage />} />
        <Route path="tasks/new" element={<NewTaskPage />} />
        <Route path="tasks/:id" element={<TaskPage />} />
        <Route path="projects" element={<ProjectsPage />} />
        <Route path="projects/new" element={<NewProjectPage />} />
        {/* The project page: a shell with tabs and the tab's content in its outlet (spec 8.2). */}
        <Route path="projects/:id" element={<ProjectPage />}>
          <Route index element={<ProjectOverviewPage />} />
          <Route path="memory" element={<ProjectMemoryPage />} />
          <Route path="agents" element={<ProjectAgentsPage />} />
          <Route path="agents/:name" element={<ProjectAgentPage />} />
          <Route path="skills" element={<ProjectSkillsPage />} />
          <Route path="settings" element={<ProjectSettingsPage />} />
        </Route>
        <Route path="workers/:id" element={<WorkerPage />} />
        <Route path="llm-nodes/:id" element={<LlmNodePage />} />
        <Route path="agents" element={<AgentsPage />} />
        <Route path="agents/new" element={<NewAgentPage />} />
        <Route path="agents/texts" element={load(<SharedTextsPage />)} />
        <Route path="agents/:name" element={<AgentPage />} />
        <Route path="connections" element={<ConnectionsPage />} />
        <Route path="git-accounts" element={<Navigate to="/connections" replace />} />
        <Route path="pipelines" element={load(<PipelinesPage />)} />
        <Route path="pipelines/files" element={load(<FarmFilesPage />)} />
        <Route path="pipelines/:id" element={load(<PipelinePage />)} />
        <Route path="faq" element={load(<FaqPage />)} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  )
}
