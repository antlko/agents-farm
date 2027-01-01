import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { api, ApiError, download, getWithHeaders, upload } from './client'
import {
  HEADER_TRUNCATED,
  type ActionStart,
  type Agent,
  type AgentConvert,
  type AgentConverted,
  type AgentInput,
  type AnswerRequest,
  type CreateProjectRequest,
  type CommitAuthor,
  type CommitAuthorCreate,
  type CommitAuthors,
  type CreateTaskRequest,
  type EditResponse,
  type Fact,
  type FarmFilesApplied,
  type FarmFilesApply,
  type FarmFilesPlan,
  type FarmFilesRepository,
  type GitAccount,
  type GitAccountCreate,
  type GitAccountPatch,
  type GitRepo,
  type Memory,
  type ModelInfo,
  type Overview,
  type Pipeline,
  type PreviewRequest,
  type PreviewResponse,
  type Project,
  type ProjectAction,
  type ProjectCache,
  type ProjectServices,
  type Service,
  type ServiceInput,
  type ServicePreset,
  type CacheClear,
  type WorkerStorage,
  type StorageKind,
  type StorageClear,
  type ProjectPatch,
  type PromptPreview,
  type PromptPreviewRequest,
  type PRText,
  type PRTextUpdate,
  type Proposal,
  type ProposalImportResult,
  type RepoCheckRequest,
  type RepoCheckResponse,
  type RepositoryInput,
  type RepositoryPatch,
  type SecretLogRow,
  type SessionResponse,
  type SharedText,
  type Skill,
  type Spec,
  type TaskDetail,
  type TaskDiff,
  type TaskList,
  type TaskListQuery,
  type WorkerServiceNames,
  type ValidateResponse,
  type LlmLoadRequest,
  type LlmModelContextInput,
  type LlmNode,
  type LlmTokenCreated,
  type LlmTokenStatus,
  type LlmUnloadRequest,
  type WorkerLocalModelInput,
  type TryAgainResponse,
  type Worker,
  type WorkerPatch,
  type WorkerTokenCreated,
  type WorkerTokenStatus,
} from './types'

/** Safety net next to SSE: lease expiry and similar changes send no event. */
export const REFRESH_MS = 15_000

export const keys = {
  session: ['session'] as const,
  overview: ['overview'] as const,
  tasks: (q: TaskListQuery) => ['tasks', q] as const,
  task: (id: number) => ['task', id] as const,
  diff: (id: number) => ['diff', id] as const,
  projects: ['projects'] as const,
  project: (id: number) => ['project', id] as const,
  secretLog: (id: number) => ['secret-log', id] as const,
  workers: ['workers'] as const,
  worker: (id: number) => ['worker', id] as const,
  llmNodes: ['llm-nodes'] as const,
  llmNode: (id: number) => ['llm-node', id] as const,
  llmToken: (id: number) => ['llm-token', id] as const,
  pipelines: ['pipelines'] as const,
  pipeline: (id: number) => ['pipeline', id] as const,
  token: (id: number) => ['worker-token', id] as const,
  gitAccounts: ['git-accounts'] as const,
  commitAuthors: ['commit-authors'] as const,
  prText: (id: number) => ['pr-text', id] as const,
  gitRepos: (id: number) => ['git-repos', id] as const,
  skill: (projectId: number, name: string) => ['skill', projectId, name] as const,
  // round 2
  models: ['models'] as const,
  /** projectId null = the farm's agents. Prefix ['agents'] covers every scope. */
  agents: (projectId: number | null) => ['agents', projectId ?? 'farm'] as const,
  /** prefix ['memory', projectId] covers every search and page of one project */
  memory: (projectId: number, q = '', factsOffset = 0, tasksOffset = 0) => ['memory', projectId, q, factsOffset, tasksOffset] as const,
  proposals: (projectId: number) => ['proposals', projectId] as const,
  actions: (projectId: number) => ['actions', projectId] as const,
  cache: (projectId: number) => ['cache', projectId] as const,
  /** the disk of a whole worker; prefix ['storage'] covers every worker */
  storage: (workerId: number) => ['storage', workerId] as const,
  /** prefix ['services'] covers every owner */
  services: (owner: 'projects' | 'workers', id: number) => ['services', owner, id] as const,
  servicePresets: ['service-presets'] as const,
  promptPreview: (req: PromptPreviewRequest | null) => ['prompt-preview', req] as const,
  // round 3
  texts: ['texts'] as const,
}

export function taskListPath(q: TaskListQuery): string {
  const p = new URLSearchParams()
  if (q.status) p.set('status', q.status)
  if (q.project_id) p.set('project_id', String(q.project_id))
  if (q.worker_id) p.set('worker_id', String(q.worker_id))
  if (q.q) p.set('q', q.q)
  if (q.sort) p.set('sort', q.sort)
  p.set('limit', String(q.limit ?? 8))
  p.set('offset', String(q.offset ?? 0))
  return `/api/tasks?${p.toString()}`
}

export const useSession = () =>
  useQuery({ queryKey: keys.session, queryFn: () => api.get<SessionResponse>('/api/session'), staleTime: 60_000, retry: false })
export const useOverview = () => useQuery({ queryKey: keys.overview, queryFn: () => api.get<Overview>('/api/overview'), refetchInterval: REFRESH_MS })
export const useTasks = (q: TaskListQuery) =>
  useQuery({ queryKey: keys.tasks(q), queryFn: () => api.get<TaskList>(taskListPath(q)), placeholderData: (prev) => prev, refetchInterval: REFRESH_MS })
export const useTask = (id: number, enabled = true) =>
  useQuery({ queryKey: keys.task(id), queryFn: () => api.get<TaskDetail>(`/api/tasks/${id}`), refetchInterval: REFRESH_MS, enabled })
export const useDiff = (id: number, enabled = true) =>
  useQuery({ queryKey: keys.diff(id), queryFn: () => api.get<TaskDiff>(`/api/tasks/${id}/diff`), enabled })
export const useProjects = () => useQuery({ queryKey: keys.projects, queryFn: () => api.get<Project[]>('/api/projects') })
export const useProject = (id: number) =>
  useQuery({ queryKey: keys.project(id), queryFn: () => api.get<Project>(`/api/projects/${id}`), enabled: id !== 0 })
export const useSecretLog = (id: number) =>
  useQuery({ queryKey: keys.secretLog(id), queryFn: () => api.get<SecretLogRow[]>(`/api/projects/${id}/secret-log`) })
export const useWorkers = () => useQuery({ queryKey: keys.workers, queryFn: () => api.get<Worker[]>('/api/workers'), refetchInterval: REFRESH_MS })
export const useWorker = (id: number) =>
  useQuery({ queryKey: keys.worker(id), queryFn: () => api.get<Worker>(`/api/workers/${id}`), refetchInterval: REFRESH_MS })
export const useLlmNodes = () => useQuery({ queryKey: keys.llmNodes, queryFn: () => api.get<LlmNode[]>('/api/llm-nodes'), refetchInterval: REFRESH_MS })
/** Looks again every 3 s while a load goes on, so its progress shows. */
export const useLlmNode = (id: number) =>
  useQuery({
    queryKey: keys.llmNode(id),
    queryFn: () => api.get<LlmNode>(`/api/llm-nodes/${id}`),
    refetchInterval: (q) => (q.state.data?.command && (q.state.data.command.state === 'pending' || q.state.data.command.state === 'running') ? 3000 : REFRESH_MS),
  })
export const useLlmTokenStatus = (id: number | null) =>
  useQuery({
    queryKey: keys.llmToken(id ?? 0),
    queryFn: () => api.get<LlmTokenStatus>(`/api/llm-tokens/${id}`),
    enabled: id !== null,
    refetchInterval: (q) => (q.state.data && q.state.data.status !== 'waiting' ? false : 2000),
  })
export const useCreateLlmToken = () => useMutation({ mutationFn: () => api.post<LlmTokenCreated>('/api/llm-tokens') })
export function useLlmMutations(id: number) {
  const qc = useQueryClient()
  const done = () => {
    void qc.invalidateQueries({ queryKey: keys.llmNode(id) })
    void qc.invalidateQueries({ queryKey: keys.llmNodes })
  }
  return {
    rename: useMutation({ mutationFn: (name: string) => api.patch(`/api/llm-nodes/${id}`, { name }), onSuccess: done }),
    load: useMutation({ mutationFn: (b: LlmLoadRequest) => api.post<LlmNode>(`/api/llm-nodes/${id}/load`, b), onSuccess: done }),
    unload: useMutation({ mutationFn: (b: LlmUnloadRequest) => api.post<LlmNode>(`/api/llm-nodes/${id}/unload`, b), onSuccess: done }),
    remove: useMutation({ mutationFn: () => api.del(`/api/llm-nodes/${id}`), onSuccess: done }),
    setModels: useMutation({ mutationFn: (models: string[]) => api.put<LlmNode>(`/api/llm-nodes/${id}/models`, { models }), onSuccess: done }),
    setContext: useMutation({ mutationFn: (b: LlmModelContextInput) => api.put<LlmNode>(`/api/llm-nodes/${id}/model-context`, b), onSuccess: done }),
    release: useMutation({ mutationFn: () => api.post<LlmNode>(`/api/llm-nodes/${id}/release`), onSuccess: done }),
  }
}
export const usePipelines = () => useQuery({ queryKey: keys.pipelines, queryFn: () => api.get<Pipeline[]>('/api/pipelines') })
export const usePipeline = (id: number, enabled = true) =>
  useQuery({ queryKey: keys.pipeline(id), queryFn: () => api.get<Pipeline>(`/api/pipelines/${id}`), enabled })
export const useWorkerTokenStatus = (id: number | null) =>
  useQuery({
    queryKey: keys.token(id ?? 0),
    queryFn: () => api.get<WorkerTokenStatus>(`/api/worker-tokens/${id}`),
    enabled: id !== null,
    refetchInterval: (q) => (q.state.data && q.state.data.status !== 'waiting' ? false : 2000),
  })

export function usePreview(req: PreviewRequest | null) {
  return useQuery({
    queryKey: ['preview', req],
    queryFn: () => api.post<PreviewResponse>('/api/tasks/preview', req),
    enabled: req !== null,
    placeholderData: (prev) => prev,
    staleTime: 0,
    refetchInterval: REFRESH_MS,
  })
}

/** POST /api/alerts/read: the alerts with these ids are marked as read. */
export function useMarkAlertsRead() {
  const qc = useQueryClient()
  return useMutation({
    // the server takes at most 500 ids in one request
    mutationFn: async (ids: string[]) => {
      for (let i = 0; i < ids.length; i += 500) await api.post('/api/alerts/read', { ids: ids.slice(i, i + 500) })
    },
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.overview }),
  })
}

export function invalidateTask(qc: QueryClient, id: number) {
  void qc.invalidateQueries({ queryKey: keys.task(id) })
  void qc.invalidateQueries({ queryKey: keys.diff(id) })
  void qc.invalidateQueries({ queryKey: ['tasks'] })
  void qc.invalidateQueries({ queryKey: keys.overview })
}

/** POST a task action; the server answers with the new TaskDetail. */
/** "Try again now" on a task that waits for a usage limit. */
export function useTryAgain(id: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api.post<TryAgainResponse>(`/api/tasks/${id}/try-again`),
    onSuccess: () => {
      invalidateTask(qc, id)
      void qc.invalidateQueries({ queryKey: keys.workers })
    },
  })
}

export function useTaskAction(id: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ path, body }: { path: string; body?: unknown }) => api.post<TaskDetail>(`/api/tasks/${id}/${path}`, body),
    onSuccess: (t) => {
      qc.setQueryData(keys.task(id), t)
      invalidateTask(qc, id)
    },
    onError: () => invalidateTask(qc, id),
  })
}

export function useCreateTask() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateTaskRequest) => api.post<TaskDetail>('/api/tasks', req),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['tasks'] })
      void qc.invalidateQueries({ queryKey: keys.overview })
    },
  })
}

export function useCreateProject() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateProjectRequest) => api.post<Project>('/api/projects', req),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.projects }),
  })
}

export function useProjectMutations(id: number) {
  const qc = useQueryClient()
  const done = (p?: Project) => {
    if (p) qc.setQueryData(keys.project(id), p)
    void qc.invalidateQueries({ queryKey: keys.project(id) })
    void qc.invalidateQueries({ queryKey: keys.projects })
  }
  return {
    patch: useMutation({ mutationFn: (b: ProjectPatch) => api.patch<Project>(`/api/projects/${id}`, b), onSuccess: done }),
    addRepo: useMutation({
      mutationFn: (b: RepositoryInput) => api.post(`/api/projects/${id}/repositories`, b),
      onSuccess: () => done(),
    }),
    patchRepo: useMutation({
      mutationFn: ({ rid, body }: { rid: number; body: RepositoryPatch }) =>
        api.patch(`/api/projects/${id}/repositories/${rid}`, body),
      onSuccess: () => done(),
    }),
    removeRepo: useMutation({ mutationFn: (rid: number) => api.del(`/api/projects/${id}/repositories/${rid}`), onSuccess: () => done() }),
    putSecret: useMutation({
      mutationFn: ({ name, value }: { name: string; value: string }) => api.put(`/api/projects/${id}/secrets/${name}`, { value }),
      onSuccess: () => {
        done()
        void qc.invalidateQueries({ queryKey: keys.secretLog(id) })
      },
    }),
    removeSecret: useMutation({ mutationFn: (name: string) => api.del(`/api/projects/${id}/secrets/${name}`), onSuccess: () => done() }),
    archive: useMutation({
      mutationFn: () => api.del(`/api/projects/${id}`),
      onSuccess: () => void qc.invalidateQueries({ queryKey: keys.projects }),
    }),
  }
}

export function useWorkerMutations(id: number) {
  const qc = useQueryClient()
  const done = () => {
    void qc.invalidateQueries({ queryKey: keys.worker(id) })
    void qc.invalidateQueries({ queryKey: keys.workers })
    void qc.invalidateQueries({ queryKey: keys.overview })
  }
  return {
    rename: useMutation({ mutationFn: (name: string) => api.patch(`/api/workers/${id}`, { name }), onSuccess: done }),
    /** PATCH name and/or slots (1..64); slots take effect on the next claim */
    patch: useMutation({ mutationFn: (b: WorkerPatch) => api.patch<Worker>(`/api/workers/${id}`, b), onSuccess: done }),
    pause: useMutation({ mutationFn: () => api.post(`/api/workers/${id}/pause`), onSuccess: done }),
    resume: useMutation({ mutationFn: () => api.post(`/api/workers/${id}/resume`), onSuccess: done }),
    remove: useMutation({ mutationFn: () => api.del(`/api/workers/${id}`), onSuccess: done }),
  }
}

/** Local models of a worker, from the dashboard: the farm tells the worker to add or remove an OpenCode profile. */
export function useLocalModelMutations() {
  const qc = useQueryClient()
  const done = () => {
    void qc.invalidateQueries({ queryKey: keys.workers })
    void qc.invalidateQueries({ queryKey: ['worker'] })
  }
  return {
    install: useMutation({
      mutationFn: ({ workerId, ...b }: WorkerLocalModelInput & { workerId: number }) => api.post<Worker>(`/api/workers/${workerId}/local-models`, b),
      onSuccess: done,
    }),
    remove: useMutation({
      mutationFn: ({ workerId, profile }: { workerId: number; profile: string }) => api.del<Worker>(`/api/workers/${workerId}/local-models/${encodeURIComponent(profile)}`),
      onSuccess: done,
    }),
    cancel: useMutation({
      mutationFn: ({ workerId, instruction }: { workerId: number; instruction: number }) => api.del<Worker>(`/api/workers/${workerId}/instructions/${instruction}`),
      onSuccess: done,
    }),
  }
}

export const useCreateWorkerToken = () => useMutation({ mutationFn: () => api.post<WorkerTokenCreated>('/api/worker-tokens') })

export const validatePipeline = (yaml: string) => api.post<ValidateResponse>('/api/pipelines/validate', { yaml })

/**
 * POST /api/pipelines/edit: the current YAML and the wanted spec; the answer has the YAML in which only the difference
 * changed. The change is written also when it breaks a rule: then ok is false and errors say where, with step and field.
 * spec null: the YAML as sent cannot be read and nothing was written. A YAML the form cannot change rejects with an
 * ApiError whose code is `cannot_edit` (422): see isCannotEdit.
 */
export const editPipeline = (yaml: string, spec: Spec) => api.post<EditResponse>('/api/pipelines/edit', { yaml, spec })
export const isCannotEdit = (e: unknown): boolean => e instanceof ApiError && e.status === 422 && e.code === 'cannot_edit'

// ---- round 1 ----

/** POST /api/tasks/{id}/answer: exactly one of text or answers. The server answers with the new TaskDetail. */
export function useAnswer(id: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: AnswerRequest) => api.post<TaskDetail>(`/api/tasks/${id}/answer`, b),
    onSuccess: (t) => {
      qc.setQueryData(keys.task(id), t)
      invalidateTask(qc, id)
    },
    onError: () => invalidateTask(qc, id),
  })
}

/** URL of a task screenshot (an <img src>; the session cookie is sent). */
export const artifactUrl = (taskId: number, artifactId: number) => `/api/tasks/${taskId}/artifacts/${artifactId}`

export const checkRepository = (req: RepoCheckRequest) => api.post<RepoCheckResponse>('/api/repositories/check', req)

export const useGitAccounts = () => useQuery({ queryKey: keys.gitAccounts, queryFn: () => api.get<GitAccount[]>('/api/git-accounts') })

/** The repositories an account can see, sorted by owner then name. truncated: the list stopped at 1,000. */
export const useGitAccountRepos = (id: number | null) =>
  useQuery({
    queryKey: keys.gitRepos(id ?? 0),
    enabled: id !== null,
    staleTime: 60_000,
    queryFn: async () => {
      const r = await getWithHeaders<GitRepo[]>(`/api/git-accounts/${id}/repositories`)
      return { repos: r.body, truncated: r.headers.get(HEADER_TRUNCATED) === 'true' }
    },
  })

export function useCreateGitAccount() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: GitAccountCreate) => api.post<GitAccount>('/api/git-accounts', b),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.gitAccounts }),
  })
}

export const useCommitAuthors = () => useQuery({ queryKey: keys.commitAuthors, queryFn: () => api.get<CommitAuthors>('/api/commit-authors') })

export function useCommitAuthorMutations() {
  const qc = useQueryClient()
  const done = () => void qc.invalidateQueries({ queryKey: keys.commitAuthors })
  return {
    add: useMutation({ mutationFn: (b: CommitAuthorCreate) => api.post<CommitAuthor>('/api/commit-authors', b), onSuccess: done }),
    remove: useMutation({
      mutationFn: (id: number) => api.del(`/api/commit-authors/${id}`),
      onSuccess: () => {
        done()
        void qc.invalidateQueries({ queryKey: ['pr-text'] }) // a task that used it falls back to the farm's author
      },
    }),
  }
}

/** The text of the pull request and the commit of a task, and who commits. Only for a task whose pipeline has a pull request step. */
export const usePRText = (id: number, enabled = true) =>
  useQuery({ queryKey: keys.prText(id), queryFn: () => api.get<PRText>(`/api/tasks/${id}/pr-text`), enabled, retry: false })

export function usePRTextMutations(id: number) {
  const qc = useQueryClient()
  const done = (t: PRText) => {
    qc.setQueryData(keys.prText(id), t)
    void qc.invalidateQueries({ queryKey: keys.task(id) })
  }
  return {
    save: useMutation({ mutationFn: (b: PRTextUpdate) => api.put<PRText>(`/api/tasks/${id}/pr-text`, b), onSuccess: done }),
    reset: useMutation({ mutationFn: () => api.del<PRText>(`/api/tasks/${id}/pr-text`), onSuccess: done }),
  }
}

export function useGitAccountMutations(id: number) {
  const qc = useQueryClient()
  const done = () => {
    void qc.invalidateQueries({ queryKey: keys.gitAccounts })
    void qc.invalidateQueries({ queryKey: keys.gitRepos(id) })
    void qc.invalidateQueries({ queryKey: keys.projects })
  }
  return {
    /** rename and/or replace the token (the token is checked before it is saved) */
    patch: useMutation({ mutationFn: (b: GitAccountPatch) => api.patch<GitAccount>(`/api/git-accounts/${id}`, b), onSuccess: done }),
    /** 409 git_account_in_use names the projects that use it */
    remove: useMutation({ mutationFn: () => api.del(`/api/git-accounts/${id}`), onSuccess: done }),
  }
}

export const useSkill = (projectId: number, name: string | null) =>
  useQuery({
    queryKey: keys.skill(projectId, name ?? ''),
    queryFn: () => api.get<Skill>(`/api/projects/${projectId}/skills/${name}`),
    enabled: name !== null,
  })

export function useSkillMutations(projectId: number) {
  const qc = useQueryClient()
  const done = (name: string) => {
    void qc.invalidateQueries({ queryKey: keys.skill(projectId, name) })
    void qc.invalidateQueries({ queryKey: keys.project(projectId) })
    void qc.invalidateQueries({ queryKey: keys.projects })
  }
  return {
    /** create or replace; the description comes from the text. offer omitted = keep (a new skill gets true) */
    put: useMutation({
      mutationFn: ({ name, body, offer }: { name: string; body: string; offer?: boolean }) =>
        api.put<Skill>(`/api/projects/${projectId}/skills/${name}`, offer === undefined ? { body } : { body, offer }),
      onSuccess: (_s, v) => done(v.name),
    }),
    remove: useMutation({ mutationFn: (name: string) => api.del(`/api/projects/${projectId}/skills/${name}`), onSuccess: (_r, name) => done(name) }),
  }
}

// ---- round 2 ----

/** The model catalogue (the same for every user; it changes only with a farm release). */
export const useModels = () => useQuery({ queryKey: keys.models, queryFn: () => api.get<ModelInfo[]>('/api/models'), staleTime: 5 * 60_000 })

/** Components and helpers, resolved field by field. Without a project: the farm's; with one: the project's rows over the farm's. */
export const useAgents = (projectId: number | null = null) =>
  useQuery({
    queryKey: keys.agents(projectId),
    queryFn: () => api.get<Agent[]>(projectId === null ? '/api/agents' : `/api/projects/${projectId}/agents`),
  })

/** One agent out of the same list (no request of its own). */
export const useAgent = (name: string, projectId: number | null = null) =>
  useQuery({
    queryKey: keys.agents(projectId),
    queryFn: () => api.get<Agent[]>(projectId === null ? '/api/agents' : `/api/projects/${projectId}/agents`),
    select: (list) => list.find((a) => a.name === name) ?? null,
  })

/**
 * put (PUT) creates or changes an agent; remove (DELETE) resets a changed one or deletes an added one (409 `in_use` names
 * the pipelines). setEnabled switches an agent on or off in the project; it needs a projectId.
 */
export function useAgentMutations(projectId: number | null = null) {
  const qc = useQueryClient()
  const base = projectId === null ? '/api/agents' : `/api/projects/${projectId}/agents`
  const done = () => {
    void qc.invalidateQueries({ queryKey: ['agents'] })
    void qc.invalidateQueries({ queryKey: ['prompt-preview'] })
    void qc.invalidateQueries({ queryKey: ['preview'] })
    void qc.invalidateQueries({ queryKey: keys.pipelines })
  }
  return {
    put: useMutation({ mutationFn: ({ name, input }: { name: string; input: AgentInput }) => api.put<Agent>(`${base}/${name}`, input), onSuccess: done }),
    remove: useMutation({ mutationFn: (name: string) => api.del(`${base}/${name}`), onSuccess: done }),
    setEnabled: useMutation({ mutationFn: ({ name, enabled }: { name: string; enabled: boolean }) => api.put<Agent>(`${base}/${name}/enabled`, { enabled }), onSuccess: done }),
  }
}

/**
 * POST /api/agents/convert: the file of an agent from its form, or the form from the file; saves nothing. ok false is an
 * answer, not an error of the call: `errors` hold the line and the field.
 */
export const convertAgent = (req: AgentConvert) => api.post<AgentConverted>('/api/agents/convert', req)

export interface MemoryQuery {
  q?: string
  factsOffset?: number
  tasksOffset?: number
}
export function memoryPath(projectId: number, m: MemoryQuery = {}): string {
  const p = new URLSearchParams()
  if (m.q) p.set('q', m.q)
  if (m.factsOffset) p.set('facts_offset', String(m.factsOffset))
  if (m.tasksOffset) p.set('tasks_offset', String(m.tasksOffset))
  const s = p.toString()
  return `/api/projects/${projectId}/memory${s ? `?${s}` : ''}`
}
/** Rules, facts, finished tasks and repository file copies; q filters facts and tasks. */
export const useMemory = (projectId: number, m: MemoryQuery = {}) =>
  useQuery({
    queryKey: keys.memory(projectId, m.q ?? '', m.factsOffset ?? 0, m.tasksOffset ?? 0),
    queryFn: () => api.get<Memory>(memoryPath(projectId, m)),
    placeholderData: (prev) => prev,
  })

export function useMemoryMutations(projectId: number) {
  const qc = useQueryClient()
  const done = () => {
    void qc.invalidateQueries({ queryKey: ['memory', projectId] })
    void qc.invalidateQueries({ queryKey: keys.project(projectId) })
  }
  return {
    addFact: useMutation({ mutationFn: (body: string) => api.post<Fact>(`/api/projects/${projectId}/facts`, { body }), onSuccess: done }),
    putFact: useMutation({ mutationFn: ({ id, body }: { id: number; body: string }) => api.put<Fact>(`/api/projects/${projectId}/facts/${id}`, { body }), onSuccess: done }),
    deleteFact: useMutation({ mutationFn: (id: number) => api.del(`/api/projects/${projectId}/facts/${id}`), onSuccess: done }),
    /** "Remove from memory": the task's summary is hidden and not built again */
    removeSummary: useMutation({ mutationFn: (taskId: number) => api.del(`/api/projects/${projectId}/summaries/${taskId}`), onSuccess: done }),
    removeFile: useMutation({ mutationFn: (id: number) => api.del(`/api/projects/${projectId}/files/${id}`), onSuccess: done }),
  }
}

/** The project's undecided suggestions of completed tasks. */
export const useProposals = (projectId: number) =>
  useQuery({ queryKey: keys.proposals(projectId), queryFn: () => api.get<Proposal[]>(`/api/projects/${projectId}/proposals`) })

/**
 * Decide suggestions. approve takes the edited text (and name); 409 `already_decided`, 409 `wrong_state` (the task is not
 * completed or waiting for approval), 404 "replaced by a newer one" and a 400 on the item are errors of the call: show them
 * on the item. Every outcome refreshes the lists, because the answer changes what the project holds.
 */
export function useProposalMutations() {
  const qc = useQueryClient()
  const refresh = () => {
    for (const key of ['proposals', 'memory', 'projects', 'project', 'agents', 'skill', 'task', 'tasks', 'actions']) void qc.invalidateQueries({ queryKey: [key] })
  }
  return {
    approve: useMutation({
      mutationFn: ({ id, body, name }: { id: number; body?: string; name?: string }) => {
        const b: { body?: string; name?: string } = {}
        if (body !== undefined) b.body = body
        if (name !== undefined) b.name = name
        return api.post<Proposal>(`/api/proposals/${id}/approve`, b)
      },
      onSettled: refresh,
    }),
    reject: useMutation({ mutationFn: (id: number) => api.post<Proposal>(`/api/proposals/${id}/reject`), onSettled: refresh }),
    /** "Import 12 files": unchanged imports (kinds repo_rules and skill with a path) in one request */
    importMany: useMutation({
      mutationFn: ({ projectId, ids }: { projectId: number; ids: number[] }) =>
        api.post<ProposalImportResult>(`/api/projects/${projectId}/proposals/import`, { ids }),
      onSettled: refresh,
    }),
  }
}

/** What the project takes on each worker (the copy of the repository and the folders of failed steps). */
export const useProjectCache = (projectId: number) =>
  useQuery({ queryKey: keys.cache(projectId), queryFn: () => api.get<ProjectCache>(`/api/projects/${projectId}/cache`) })

/** Clear it on one worker (`workerId`) or on every worker that holds something (null). The answer is the new list. */
/** What each kind of thing takes on the whole worker (protocol revision 13). */
export const useWorkerStorage = (workerId: number) =>
  useQuery({ queryKey: keys.storage(workerId), queryFn: () => api.get<WorkerStorage>(`/api/workers/${workerId}/storage`) })

/** Clear some kinds on the whole worker; the answer is the new state of the card. */
export function useClearStorage(workerId: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (kinds: StorageKind[]) => api.post<WorkerStorage>(`/api/workers/${workerId}/storage/clear`, { kinds } satisfies StorageClear),
    onSuccess: (s) => qc.setQueryData(keys.storage(workerId), s),
    onError: () => void qc.invalidateQueries({ queryKey: keys.storage(workerId) }),
  })
}

export function useClearCache(projectId: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (workerId: number | null) => api.post<ProjectCache>(`/api/projects/${projectId}/cache/clear`, { worker_id: workerId } satisfies CacheClear),
    onSuccess: (list) => qc.setQueryData(keys.cache(projectId), list),
    onError: () => void qc.invalidateQueries({ queryKey: keys.cache(projectId) }),
  })
}

/** The project's own services (id 0 asks nothing), the worker services it can switch on, and what would make a step wait. */
export const useProjectServices = (projectId: number) =>
  useQuery({ queryKey: keys.services('projects', projectId), queryFn: () => api.get<ProjectServices>(`/api/projects/${projectId}/services`), enabled: projectId > 0 })

/** The services of one worker. */
export const useWorkerServices = (workerId: number) =>
  useQuery({ queryKey: keys.services('workers', workerId), queryFn: () => api.get<Service[]>(`/api/workers/${workerId}/services`), enabled: workerId > 0 })

/** Ready compose texts for Postgres, MySQL and Redis. */
export const useServicePresets = () =>
  useQuery({ queryKey: keys.servicePresets, queryFn: () => api.get<ServicePreset[]>('/api/service-presets'), staleTime: Infinity })

/** Add, change and remove services of a project or a worker. A worker's change also moves what projects see. */
export function useServiceMutations(owner: 'projects' | 'workers', id: number) {
  const qc = useQueryClient()
  const refresh = () => void qc.invalidateQueries({ queryKey: ['services'] })
  return {
    create: useMutation({ mutationFn: (input: ServiceInput) => api.post<Service>(`/api/${owner}/${id}/services`, input), onSuccess: refresh }),
    update: useMutation({ mutationFn: ({ sid, input }: { sid: number; input: ServiceInput }) => api.put<Service>(`/api/${owner}/${id}/services/${sid}`, input), onSuccess: refresh }),
    remove: useMutation({ mutationFn: (sid: number) => api.del(`/api/${owner}/${id}/services/${sid}`), onSuccess: refresh }),
  }
}

/** The worker service names a project switches on (the whole list). */
export function useSetWorkerServices(projectId: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (names: string[]) => api.put<ProjectServices>(`/api/projects/${projectId}/worker-services`, { names } satisfies WorkerServiceNames),
    onSettled: () => void qc.invalidateQueries({ queryKey: ['services'] }),
  })
}

/** The project's functions with what runs now and what ran last. */
export const useActions = (projectId: number) =>
  useQuery({ queryKey: keys.actions(projectId), queryFn: () => api.get<ProjectAction[]>(`/api/projects/${projectId}/actions`) })

/** Start a project function as a task; the answer is the new TaskDetail (201). 409 `already_running` names the task. */
export function useStartAction(projectId: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ action, input }: { action: string; input: ActionStart }) => api.post<TaskDetail>(`/api/projects/${projectId}/actions/${action}`, input),
    onSuccess: (t) => {
      qc.setQueryData(keys.task(t.id), t)
      void qc.invalidateQueries({ queryKey: keys.actions(projectId) })
      void qc.invalidateQueries({ queryKey: ['tasks'] })
      void qc.invalidateQueries({ queryKey: keys.overview })
      void qc.invalidateQueries({ queryKey: keys.project(projectId) })
    },
    onError: () => void qc.invalidateQueries({ queryKey: keys.actions(projectId) }),
  })
}

/** The prompt the agent of a step of this pipeline would get, in parts. null = do not ask. */
export const usePromptPreview = (req: PromptPreviewRequest | null) =>
  useQuery({
    queryKey: keys.promptPreview(req),
    queryFn: () => api.post<PromptPreview>('/api/prompts/preview', req),
    enabled: req !== null,
    placeholderData: (prev) => prev,
  })

// ---- round 3 ----

/** The texts the farm adds to prompts, in display order. */
export const useTexts = () => useQuery({ queryKey: keys.texts, queryFn: () => api.get<SharedText[]>('/api/texts') })

/** put saves the user's version (400 `fields.body` when a needed word is missing); reset goes back to the built-in text. */
export function useTextMutations() {
  const qc = useQueryClient()
  const done = () => {
    void qc.invalidateQueries({ queryKey: keys.texts })
    void qc.invalidateQueries({ queryKey: ['prompt-preview'] })
    void qc.invalidateQueries({ queryKey: keys.overview }) // an outdated text is an alert
  }
  return {
    put: useMutation({ mutationFn: ({ key, body }: { key: string; body: string }) => api.put<SharedText>(`/api/texts/${key}`, { body }), onSuccess: done }),
    reset: useMutation({ mutationFn: (key: string) => api.del(`/api/texts/${key}`), onSuccess: done }),
  }
}

/** The changes of a task as a patch file; the mutation answers with the name of the file. 404 when there are none. */
export const useDownloadPatch = (taskId: number) => useMutation({ mutationFn: () => download(`/api/tasks/${taskId}/patch`, `task-${taskId}.patch`) })

/** The pipelines, agents and texts of the farm as a ZIP; the mutation answers with the name of the file. */
export const useDownloadFarmFiles = () => useMutation({ mutationFn: () => download('/api/farm-files', 'farm-files.zip') })

/** Compares the farm with a ZIP (a File) or with a repository. Nothing changes; the server keeps nothing. */
export const useCheckFarmFiles = () =>
  useMutation({
    mutationFn: (from: { zip: Blob } | { repository: FarmFilesRepository }) =>
      'zip' in from ? upload<FarmFilesPlan>('/api/farm-files/check', from.zip, 'application/zip') : api.post<FarmFilesPlan>('/api/farm-files/check-repository', from.repository),
  })

/**
 * Applies the chosen items of a comparison: send back its files and state with the ids. 409 `farm_changed`: compare again.
 * 400: `fields` hold the reason by item id, and nothing was written.
 */
export function useApplyFarmFiles() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: FarmFilesApply) => api.post<FarmFilesApplied>('/api/farm-files/apply', b),
    onSuccess: () => {
      for (const key of ['pipelines', 'pipeline', 'agents', 'texts', 'prompt-preview', 'preview', 'overview']) void qc.invalidateQueries({ queryKey: [key] })
    },
  })
}
