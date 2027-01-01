// A typed in-memory implementation of the dashboard API (docs/ARCHITECTURE.md section 6).
// Used ONLY by tests and `npm run dev:mock`; main.tsx imports it behind a build-time MODE check,
// so it is not in the production bundle. All data below is invented.
//
// Parts: agents.ts, texts.ts, farmFiles.ts, prompt.ts, round2.ts (memory, suggestions, functions), pipeline.ts (rules and
// text of a pipeline), demo.ts (the larger data set of `seed: 'demo'`).
import type {
  Alert,
  ModelTokens,
  CreateTaskRequest,
  Counter,
  DiffFile,
  GitAccount,
  GitRepo,
  Overview,
  Pipeline,
  PreviewResponse,
  Project,
  SessionResponse,
  Skill,
  Spec,
  StepDetail,
  TaskAction,
  TaskDetail,
  TaskRow,
  TaskStatus,
  ValidateResponse,
  Worker,
  LlmNode,
  LimitWindow,
  WorkerTokenCreated,
} from '../api/types'
import { MockAgents } from './agents'
import { DEFAULT_YAML, PLAN_YAML, QUICK_YAML, RESEARCH_YAML } from './builtin'
import { seedDemo, setAlerts } from './demo'
import { MockFarmFiles } from './farmFiles'
import { llmNode, MockLlm, ollamaNode, openaiNode } from './llm'
import { agentProblems, applySpec, CANNOT_EDIT, checkSpec, filesOf, makeStep, pipelineWarnings, readPipeline, stepRunsAgent, validatePipelineText } from './pipeline'
import { promptPreview } from './prompt'
import { detailExtras, QUESTIONS_TWO, REPORT_FILE } from './taskFixtures'
import { Round2 } from './round2'
import { MockAuthors } from './authors'
import { MockCache } from './cache'
import { MockStorage } from './storage'
import { MockServices } from './services'
import { MockTexts } from './texts'
import { componentOf } from '../api/models'

export interface MockResponse {
  status: number
  body?: unknown
  text?: string
  bytes?: Uint8Array<ArrayBuffer>
  headers?: Record<string, string>
}
export type MockEmit = (name: string, data: unknown) => void

export interface MockOptions {
  /**
   * 'full' = a small invented farm; 'empty' = a fresh server (only the seeded pipelines); 'demo' = 'full' and more:
   * pipelines of 1, 4, 10 and 40 steps, a component of the user, changed and outdated texts, a project that changed and
   * switched off agents, a git account, and tasks that end without a pull request (demo.ts)
   */
  seed?: 'full' | 'empty' | 'demo'
  /** make this many alerts, spread over extra workers */
  alerts?: number
  session?: SessionResponse['state']
  now?: () => Date
  emit?: MockEmit
  /** how many polls before a worker token is reported as used */
  tokenUsedAfter?: number
  publicUrl?: string
  /** model machines to start with; 'demo' has one */
  llmNodes?: LlmNode[]
  /** change the seeded workers (a test gives them local models, or an old farm-node) */
  workers?: (workers: Worker[]) => void
  /** change the seeded tasks */
  tasks?: (tasks: TaskDetail[]) => void
  /** return a response to simulate a failing endpoint */
  fail?: (method: string, path: string) => MockResponse | null
}

/** a customised pipeline that keeps a check step */
const FULL_YAML = `name: Full
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: test, type: check, on_fail: {goto: code, max: 3}, run: make test}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

/** the pipeline of the task fixtures */
export const DEFAULT_SPEC: Spec = {
  name: 'Default',
  description: '',
  on_node_lost: 'ask',
  steps: [
    makeStep('code', 'agent', { profile: 'claude' }),
    makeStep('test', 'check', { slots: 2, on_fail: { goto: 'code', max: 3 }, run: 'make test' }),
    makeStep('review', 'reviewer', { profile: 'claude', on_fail: { goto: 'code', max: 2 } }),
    makeStep('approve', 'approval'),
    makeStep('pr', 'pull_request'),
  ],
}

const specOf = (yaml: string): Spec => readPipeline(yaml).spec!
/** The built-in pipelines of a new farm, and "Full". */
export const SEED_DEFAULT_SPEC: Spec = specOf(DEFAULT_YAML)
export const SEED_QUICK_SPEC: Spec = specOf(QUICK_YAML)
export const SEED_PLAN_SPEC: Spec = specOf(PLAN_YAML)
export const SEED_RESEARCH_SPEC: Spec = specOf(RESEARCH_YAML)
export const FULL_SPEC: Spec = specOf(FULL_YAML)

function ago(now: Date, sec: number): string {
  return new Date(now.getTime() - sec * 1000).toISOString()
}

const SAMPLE_PATCH = `@@ -10,7 +10,12 @@ func Limit(card Card) int {
 	if card.Frozen {
 		return 0
 	}
-	return card.Limit
+	limit := card.Limit
+	if limit < 0 {
+		return 0
+	}
+	return limit
 }
 
 func Allowed(card Card, amount int) bool {
`
const TEST_PATCH = `@@ -1,4 +1,9 @@
 package cards
 
+func TestLimitNegative(t *testing.T) {
+	if Limit(Card{Limit: -5}) != 0 {
+		t.Fatal("negative limit must be zero")
+	}
+}
+
 func TestLimit(t *testing.T) {
`

export class MockServer {
  now: () => Date
  emit: MockEmit
  sessionState: SessionResponse['state']
  user = { id: 1, email: 'admin@example.com', name: 'Alex Admin' }
  projects: Project[] = []
  workers: Worker[] = []
  pipelines: Pipeline[] = []
  tasks: TaskDetail[] = []
  diffs = new Map<number, DiffFile[]>()
  secretLog: { at: string; secret_name: string; task_id: number | null; step_key: string | null; attempt: number; worker: { id: number; name: string } | null }[] = []
  tokens = new Map<number, { token: string; polls: number; workerName: string | null }>()
  /** connected git accounts (none by default) and the repositories each one lists */
  gitAccounts: GitAccount[] = []
  gitRepos = new Map<number, GitRepo[]>()
  /** project skills by "projectId/name" */
  skillBodies = new Map<string, Skill>()
  private nextId = { task: 200, project: 10, worker: 100, pipeline: 100, token: 1, instruction: 1 }
  private tokenUsedAfter: number
  private publicUrl: string
  private fail: MockOptions['fail']
  startedAt: Date
  /** ids of the alerts marked as read */
  readAlerts = new Set<string>()
  /** models, memory, suggestions, project functions */
  r2: Round2
  agents: MockAgents
  texts: MockTexts
  llm: MockLlm
  farmFiles: MockFarmFiles
  cache: MockCache
  storage: MockStorage
  services: MockServices
  authors: MockAuthors
  /** requests seen, for tests */
  calls: { method: string; path: string; body: unknown }[] = []

  constructor(opts: MockOptions = {}) {
    this.now = opts.now ?? (() => new Date())
    this.emit = opts.emit ?? (() => {})
    this.sessionState = opts.session ?? 'signed_in'
    this.tokenUsedAfter = opts.tokenUsedAfter ?? 3
    this.publicUrl = opts.publicUrl ?? 'https://farm.example.ts.net'
    this.fail = opts.fail
    this.startedAt = this.now()
    this.r2 = new Round2(this)
    this.agents = new MockAgents(this)
    this.texts = new MockTexts(this)
    this.llm = new MockLlm(this)
    this.farmFiles = new MockFarmFiles(this)
    this.cache = new MockCache(this)
    this.storage = new MockStorage(this)
    this.services = new MockServices(this)
    this.authors = new MockAuthors(this)
    for (const [i, yaml] of [DEFAULT_YAML, QUICK_YAML, PLAN_YAML, FULL_YAML, RESEARCH_YAML].entries()) this.addPipeline(yaml, i + 1)
    const seed = opts.seed ?? 'full'
    if (seed !== 'empty') this.seedFull()
    if (seed === 'demo') seedDemo(this)
    if (seed === 'demo') this.llm.nodes = [
      llmNode(50, 'gaming-pc', {
        models: [{ model: 'qwen3-coder-30b', state: 'loaded', context: 32768, efforts: ['low', 'medium', 'high'], saved: true, disk_gb: null, install: true, install_note: '' }, { model: 'gpt-oss-20b', state: 'installed', context: null, efforts: ['low', 'medium', 'high'], saved: true, disk_gb: null, install: true, install_note: '' }, { model: 'qwen3-30b-a3b-2507', state: 'missing', context: null, efforts: ['low', 'medium', 'high'], saved: true, disk_gb: null, install: true, install_note: '' }],
        held_by: { task_id: 162, title: 'Split the ledger package', since: new Date(Date.now() - 12 * 60_000).toISOString() },
        waiting: [{ task_id: 161, title: 'Round fees half to even' }],
      }),
      ollamaNode(51, 'mac-studio', { models: [{ model: 'llama3.1:8b', state: 'loaded', context: null, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }, { model: 'qwen2.5-coder:14b', state: 'installed', context: 16384, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }] }),
      openaiNode(52, 'lmstudio-pc', { models: [{ model: 'qwen2.5-coder-7b-instruct', state: 'loaded', context: null, efforts: [], saved: true, disk_gb: null, install: true, install_note: '' }] }),
    ]
    if (opts.llmNodes) this.llm.nodes = opts.llmNodes
    if (opts.alerts) setAlerts(this, opts.alerts)
    opts.workers?.(this.workers)
    opts.tasks?.(this.tasks)
  }

  /** A worker as the API gives it: each read moves its requests on (pending, sent, done) and puts the profile in or takes it out. */
  private tickInstructions(w: Worker, advance = true): Worker {
    for (const i of [...w.instructions].reverse()) {
      if (!advance || (i.state !== 'pending' && i.state !== 'sent')) continue
      if (i.state === 'pending') {
        i.state = 'sent'
        continue
      }
      i.state = 'done'
      i.finished_at = this.now().toISOString()
      if (i.kind === 'add_local')
        w.profiles = [...w.profiles.filter((p) => p.name !== i.profile), { name: i.profile, harness: 'opencode', model: i.model, local: true, machine: i.machine, version: '1.2.0', auth: 'none', status: 'ready', available_at: null, limits: null }]
      else w.profiles = w.profiles.filter((p) => p.name !== i.profile)
    }
    return w
  }

  /** Saves a new pipeline; the text must be readable. */
  addPipeline(yaml: string, id = this.nextId.pipeline++): Pipeline {
    const spec = specOf(yaml)
    const p: Pipeline = { id, name: spec.name, description: spec.description, yaml, version: 1, spec, warnings: [], updated_at: ago(this.now(), 86400 * 3) }
    this.pipelines.push(p)
    return p
  }

  /** Adds or changes the pipeline with this name; '' deletes it (farm files). */
  savePipeline(name: string, yaml: string): void {
    const p = this.pipelines.find((x) => x.name === name)
    if (!yaml) this.pipelines = this.pipelines.filter((x) => x !== p)
    else if (!p) this.addPipeline(yaml).updated_at = this.now().toISOString()
    else {
      const spec = specOf(yaml)
      Object.assign(p, { yaml, spec, name: spec.name, description: spec.description, version: p.version + 1, updated_at: this.now().toISOString() })
    }
  }

  /** A pipeline as the API gives it: the warnings follow the agents of the farm. */
  private pipelineOut(p: Pipeline): Pipeline {
    return { ...p, warnings: pipelineWarnings(p.spec, readPipeline(p.yaml).pos, filesOf(this.agents.resolve(null))) }
  }

  // ---- seed ----
  private seedFull() {
    const now = this.now()
    const at = (min: number) => new Date(now.getTime() + min * 60000).toISOString()
    const win = (kind: LimitWindow['kind'], percent: number | null, status: LimitWindow['status'], resetMin: number | null, label = ''): LimitWindow =>
      ({ kind, label, percent, status, resets_at: resetMin == null ? null : at(resetMin) })
    const w = (id: number, name: string, over: Partial<Worker>): Worker => ({
      id, name, status: 'idle', status_text: 'Ready for a task', last_seen_at: ago(now, 4), paused_by: null,
      slots_total: 4, slots_used: 0, os: 'linux', arch: 'amd64', cores: 8, ram_total_mb: 32000, ram_free_mb: 21000, ram_cache_mb: 14000, disk_free_mb: 180000,
      node_version: '0.1.0', capabilities: ['docker', 'local_repos'],
      profiles: [
        { name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '2.1.4', auth: 'api_key', status: 'ready', available_at: null, limits: null },
        { name: 'codex', harness: 'codex', model: '', local: false, machine: '', version: '0.40.0', auth: 'api_key', status: 'ready', available_at: null, limits: null },
      ],
      cost: { last_24h_usd: 0, last_7d_usd: 0 },
      problems: [], running: [], slots_fit: 4, update_required: false, update_command: '', outdated: false, outdated_text: '', can_install: true, instructions: [], ...over,
    })
    this.workers = [
      w(1, 'pve-vm', { status: 'working', status_text: 'Working', slots_used: 3, cost: { last_24h_usd: 6.4, last_7d_usd: 38.15 },
        profiles: [
          { name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '2.1.4', auth: 'subscription', status: 'ready', available_at: null, limits: {
            observed_at: ago(now, 4), extra: { in_use: true, used_cents: 1250, limit_cents: 5000, currency: 'USD' },
            windows: [win('session', 42, 'ok', 130), win('weekly', 81.5, 'warning', 4 * 1440 + 200), win('weekly_model', 23, 'ok', 4 * 1440 + 200, 'Opus')] } },
          { name: 'codex', harness: 'codex', model: '', local: false, machine: '', version: '0.40.0', auth: 'subscription', status: 'ready', available_at: null, limits: null },
        ],
        running: [
        { task_id: 127, title: 'Card spending limits', step_name: 'Tests', phase: 'check', slots: 2, running_s: 840, idle_s: 9 },
        { task_id: 131, title: 'Pause menu', step_name: 'Code', phase: 'agent', slots: 1, running_s: 1500, idle_s: 760 },
      ] }),
      w(2, 'windows', { os: 'linux', slots_total: 2, ram_total_mb: 16000, profiles: [
        { name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '2.1.4', auth: 'subscription', status: 'limit_reached', available_at: new Date(now.getTime() + 2 * 3600 * 1000).toISOString(), limits: {
          observed_at: ago(now, 12), extra: null,
          windows: [win('session', 100, 'rejected', 110), win('weekly', 64, 'ok', 3 * 1440)] } },
      ] }),
      w(3, 'ubuntu-laptop', { status: 'needs_attention', status_text: 'Docker is not running', slots_total: 2, profiles: [
        { name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '2.1.4', auth: 'api_key', status: 'ready', available_at: null, limits: null },
        { name: 'codex', harness: 'codex', model: '', local: false, machine: '', version: '0.40.0', auth: 'none', status: 'sign_in_required', available_at: null, limits: null },
      ], problems: [{ code: 'docker_down', message: 'Docker is not running', fix: 'sudo systemctl start docker', blocking: true, since: ago(now, 5 * 3600) }] }),
      w(4, 'office-linux', { status: 'offline', status_text: 'Offline', last_seen_at: ago(now, 3 * 3600), slots_total: 4, disk_free_mb: 6000 }),
      w(5, 'macbook', { status: 'paused', status_text: 'Paused', paused_by: 'dashboard', os: 'darwin', arch: 'arm64', slots_total: 2, profiles: [
        { name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '2.1.4', auth: 'subscription', status: 'ready', available_at: null, limits: {
          observed_at: ago(now, 95), extra: null, windows: [win('session', 18, 'ok', 200), win('weekly', null, 'ok', null)] } },
      ] }),
    ]
    const proj = (id: number, name: string, color: string, over: Partial<Project> = {}): Project => ({
      id, name, color, instructions: '', setup_script: 'make deps', setup_secrets: [], all_workers: true, worker_ids: [],
      default_pipeline_id: 1, max_tasks: 3, time_limit_s: 7200, on_node_lost: 'ask', repositories: [], secrets: [], skills: [], active_tasks: 0,
      suggest_facts: true, facts_instructions: '', facts_instructions_default: '', open_proposals: 0, ...over,
    })
    this.projects = [
      proj(1, 'payments', '#4C66F0', {
        repositories: [
          { id: 1, name: 'payments-api', url: 'https://github.com/example/payments-api', provider: 'github', base_branch: 'main', has_token: true, git_account_id: null },
          { id: 2, name: 'payments-web', url: 'https://github.com/example/payments-web', provider: 'github', base_branch: 'develop', has_token: true, git_account_id: null },
        ],
        secrets: [{ name: 'STRIPE_TEST_KEY', updated_at: ago(now, 86400 * 2) }],
      }),
      proj(2, 'game', '#D0528F', {
        all_workers: false, worker_ids: [1, 2],
        repositories: [{ id: 3, name: 'pause-menu', url: 'https://git.example.com/team/pause-menu', provider: 'git', base_branch: 'main', has_token: true, git_account_id: null }],
      }),
      proj(3, 'homelab', '#1C8F61', {
        repositories: [{ id: 4, name: 'dotfiles', url: 'file:///home/me/dotfiles', provider: 'local', base_branch: 'main', has_token: false, git_account_id: null }],
      }),
    ]
    this.secretLog = [
      { at: ago(now, 3600), secret_name: 'STRIPE_TEST_KEY', task_id: 127, step_key: 'code', attempt: 1, worker: { id: 1, name: 'pve-vm' } },
    ]
    const t = (id: number, title: string, pid: number, status: TaskStatus, stage: number, over: Partial<TaskArgs> = {}) =>
      this.tasks.push(this.buildTask({ id, title, projectId: pid, status, stage, ...over }))
    t(127, 'Card spending limits', 1, 'running', 1, { age: 840, worker: 1, additions: 214, deletions: 38, loops: 1 })
    t(128, 'Refund endpoint returns 500 on empty cart', 1, 'needs_human', 3, { age: 80000, additions: 54, deletions: 6, testsChanged: true, repoId: 1 })
    t(129, 'Add rate limiting to the login route', 1, 'needs_human', 0, { age: 3600, question: 'How long should rate-limit counters be kept: 1 hour or 24 hours?', reason: 'question', worker: 1 })
    t(130, 'Fix flaky invoice test', 1, 'failed', 1, { age: 2400, failure: 'round_limit', message: 'Tests failed 4 times, agent stopped', worker: 2 })
    t(131, 'Pause menu', 2, 'running', 0, { age: 1500, worker: 1, additions: 120 })
    t(132, 'Gamepad rumble setting', 2, 'queued', 0, { age: 600, queueReason: 'Starts when macbook is online' })
    t(133, 'Update dotfiles for new terminal', 3, 'completed', 4, { age: 86400, additions: 12, deletions: 3, pr: 'https://github.com/example/dotfiles/pull/84', worker: 2 })
    t(134, 'Rename config keys', 3, 'needs_human', 1, { age: 7200, reason: 'worker_lost', worker: 4 })
    for (let i = 0; i < 9; i++) t(135 + i, `Housekeeping task ${i + 1}`, (i % 3) + 1, 'completed', 4, { age: 86400 * (i + 2), additions: i * 5, deletions: i, worker: 1 })
    // old ones, at the end of the list: a canceled task that was retried before, a long text, a task whose time is used up
    t(144, 'Cache the exchange rates', 1, 'canceled', 1, {
      age: 86400 * 20, worker: 1, runS: 4380, additions: 40, deletions: 2,
      retryMessages: [{ at: ago(now, 86400 * 20 + 3600), text: 'Also cover the case where the rates service is down.' }],
    })
    t(145, 'Migrate the settings page to the new form library', 1, 'completed', 4, {
      age: 86400 * 21, worker: 1, runS: 5400, additions: 310, deletions: 190,
      description: Array.from({ length: 14 }, (_, i) => `${i + 1}. Move the "${['profile', 'billing', 'security', 'alerts', 'API keys', 'team'][i % 6]}" form to the new library and keep its validation messages.`).join('\n'),
      doneWhen: 'Every form saves, shows its errors next to the field, and the old library is no longer imported.\nThe tests for each form pass.\nNothing else on the page changed.\nThe bundle did not grow.\nThe pages look the same on a phone.\nThe keyboard order is the same as before.\nThe loading states are still shown.\nThe error pages are the same.\nThe docs name the new library.',
    })
    t(146, 'Import the whole customer archive', 1, 'failed', 1, { age: 86400 * 22, worker: 1, runS: 7200, timeLimit: 7200, failure: 'time_limit', message: 'The task used all of its time limit (2 h)' })
    // round 1 data on two seeded tasks: a question set and a finished report
    const withData = (id: number, patch: Partial<TaskDetail>) => Object.assign(this.tasks.find((x) => x.id === id)!, patch)
    withData(129, { questions: QUESTIONS_TWO })
    withData(133, { report: REPORT_FILE })
    this.diffs.set(128, [
      { path: 'internal/refunds/handler.go', old_path: null, status: 'modified', additions: 8, deletions: 1, is_test: false, binary: false, patch: SAMPLE_PATCH, truncated: false },
      { path: 'internal/refunds/handler_test.go', old_path: null, status: 'modified', additions: 5, deletions: 0, is_test: true, binary: false, patch: TEST_PATCH, truncated: false },
      { path: 'docs/logo.png', old_path: null, status: 'added', additions: 0, deletions: 0, is_test: false, binary: true, patch: '', truncated: false },
    ])
    this.r2.seed()
    this.recount()
  }

  /** the next free task number */
  takeTaskId(): number {
    return this.nextId.task++
  }

  repoFor(projectId: number, repoId?: number) {
    const p = this.projects.find((x) => x.id === projectId)!
    const r = p.repositories.find((x) => x.id === repoId) ?? p.repositories[0]!
    return { id: r.id, name: r.name, url: r.url, provider: r.provider, base_branch: r.base_branch }
  }

  buildTask(a: TaskArgs): TaskDetail {
    const now = this.now()
    const age = a.age ?? 60
    const runS = a.runS ?? Math.min(age, 3000)
    const p = this.projects.find((x) => x.id === a.projectId)!
    const spec = structuredCloneSpec(a.spec ?? DEFAULT_SPEC)
    const stageStep = Math.min(a.stage, spec.steps.length - 1)
    const agents = this.agents.resolve(a.projectId)
    const files = filesOf(agents)
    const worker = a.worker ? { id: a.worker, name: this.workers.find((w) => w.id === a.worker)?.name ?? 'worker' } : null
    const steps: StepDetail[] = spec.steps.map((s, i) => {
      let status: StepDetail['status'] = 'pending'
      if (a.status === 'completed' || i < stageStep) status = 'passed'
      else if (i === stageStep) {
        status = a.status === 'running' ? 'running' : a.status === 'queued' ? 'queued' : a.status === 'failed' ? 'rejected' : a.status === 'needs_human' ? (a.reason === 'worker_lost' ? 'lost' : 'running') : 'pending'
        if (a.status === 'canceled') status = 'pending'
      }
      const ran = status !== 'pending' && status !== 'queued' && s.type !== 'approval' && s.type !== 'pull_request'
      return {
        id: a.id * 10 + i, key: s.id, type: s.type, name: s.name, profile: s.profile, status, attempt: ran ? 1 : 0,
        loops_used: a.loops && s.type === 'agent' ? a.loops : 0, phase: status === 'running' ? 'agent' : null, idle_s: status === 'running' && a.status === 'running' ? (a.id === 131 ? 760 : 9) : null,
        blocking: s.blocking !== false, found_problems: false, component: stepRunsAgent(s) ? (componentOf(s, agents)?.title ?? s.component) : '', files: files(s), machine_runs: [],
        runs: ran ? [{
          attempt: 1, worker, status: status === 'running' ? 'running' : status === 'passed' ? 'passed' : status === 'rejected' ? 'rejected' : 'lost',
          started_at: ago(now, age), finished_at: status === 'running' || status === 'lost' ? null : ago(now, 60), duration_s: status === 'running' ? null : 300,
          exit_code: status === 'passed' ? 0 : null, reason_code: null, message: status === 'rejected' ? a.message ?? 'Tests failed' : null,
          review: s.type === 'reviewer' && status === 'passed' ? { verdict: 'ok', remarks: 'Looks correct, the new test covers the edge case.' } : null,
          question: a.question && i === stageStep ? a.question : null, answer: null, log_size: 1200, log_truncated: false, model: null,
        }] : [],
      }
    })
    const segments = steps.map((st, i): TaskRow['segments'][number] => {
      if (st.status === 'passed') return 'passed'
      if (a.status === 'needs_human' && i === stageStep) return 'waiting'
      if (st.status === 'running') return 'running'
      if (a.status === 'failed' && i === stageStep) return 'failed'
      return 'pending'
    })
    const cur = steps[stageStep]!
    const stage =
      a.status === 'completed' ? 'All steps passed'
      : a.status === 'queued' ? 'Not started'
      : a.status === 'canceled' ? 'Canceled'
      : a.reason === 'approval' || (a.status === 'needs_human' && !a.reason) ? 'Waiting for approval'
      : a.reason === 'question' ? `${cur.name}, has a question`
      : a.reason === 'worker_lost' ? `${cur.name}, worker lost`
      : `${cur.name}, ${a.status === 'failed' ? 'failed' : 'running'}`
    const reason = a.status === 'needs_human' ? (a.reason ?? 'approval') : null
    const subtitle = a.message ?? (a.loops ? `Round ${a.loops + 1} of 3` : a.status === 'running' ? (cur.component ? `${cur.component} is working` : 'Running') : a.status === 'completed' ? 'PR merged' : reason === 'approval' ? (a.testsChanged ? 'Checks passed, tests were changed' : 'Checks and review passed') : a.queueReason ?? '')
    const detail: TaskDetail = {
      id: a.id, title: a.title, subtitle, project: { id: p.id, name: p.name, color: p.color }, status: a.status, human_reason: reason as TaskRow['human_reason'],
      failure_code: a.failure ?? null, stage_label: stage, segments, additions: a.additions ?? 0, deletions: a.deletions ?? 0, worker,
      pr_url: a.pr ?? null, branch: a.pr ? `farm/task-${a.id}-change` : null, updated_at: ago(now, age),
      started_at: a.status === 'queued' ? null : ago(now, age + runS), finished_at: a.status === 'completed' || a.status === 'failed' || a.status === 'canceled' ? ago(now, age) : null, run_time_s: a.status === 'queued' ? 0 : runS,
      description: a.description ?? `${a.title}.\n\nPlease keep the change small and add a test.`, done_when: a.doneWhen ?? 'The new test passes', repository: this.repoFor(a.projectId, a.repoId),
      base_sha: 'a1b2c3d4e5f6', pipeline_name: spec.name, pipeline: spec, on_node_lost: 'ask', time_limit_s: 7200,
      worker_pin: null, queue_reason: a.queueReason ?? null, failure_message: a.message && a.status === 'failed' ? a.message : null, question: a.question ?? null,
      patch_sha256: a.status === 'needs_human' && reason === 'approval' ? 'sha-' + a.id : null, tests_changed: !!a.testsChanged, tokens: { input: 12000, output: 3400, cost_usd: 0, models: mockTokenModels(a.id) },
      ...detailExtras(),
      steps,
      action: '', suggest_facts: p.suggest_facts, proposals: [], earlier_reports: [], retry_from: [], commit_author_id: null, retry_messages: a.retryMessages ?? [],
      events: [
        { at: ago(now, age + 120), status: 'queued', step_key: 'code', text: 'Task created' },
        { at: ago(now, age), status: 'running', step_key: cur.key, text: `${cur.name} started` },
      ],
      actions: [],
    }
    if (a.timeLimit) detail.time_limit_s = a.timeLimit
    detail.retry_from = this.retryFrom(detail)
    detail.actions = this.actionsFor(detail)
    return detail
  }

  /** the step keys a retry may start from: all steps up to the one the task stands at (the mock has no passed pull request) */
  retryFrom(t: TaskDetail): string[] {
    const lost = t.status === 'needs_human' && t.human_reason === 'worker_lost'
    if (t.status !== 'failed' && t.status !== 'canceled' && !lost) return []
    let cur = t.steps.findIndex((s) => s.status !== 'passed' && s.status !== 'skipped')
    if (cur < 0) cur = t.steps.length - 1
    return t.steps.slice(0, cur + 1).map((s) => s.key)
  }

  actionsFor(t: TaskDetail): TaskAction[] {
    if (t.status === 'needs_human') {
      if (t.human_reason === 'approval') return ['approve', 'send_back', 'cancel']
      if (t.human_reason === 'question') return ['answer', 'cancel']
      return ['wait_for_worker', 'retry_elsewhere', 'cancel']
    }
    if (t.status === 'failed' && t.failure_code === 'push_failed') return ['retry', 'send_back']
    if (t.status === 'failed') return t.failure_code === 'round_limit' ? ['send_back', 'retry', 'cancel'] : ['retry', 'cancel']
    if (t.status === 'running' || t.status === 'queued') return ['cancel']
    if (t.status === 'canceled') return t.retry_from.length > 0 ? ['retry'] : []
    // nothing was pushed: an agent or plan step can go on
    if (t.status === 'completed' && !t.action && !t.pr_url && !t.branch && !t.pipeline.steps.some((s) => s.type === 'pull_request') && t.pipeline.steps.some((s) => s.type === 'agent' || s.type === 'plan')) return ['send_back']
    return []
  }

  /** the step a task waits at for your approval, and the next one that will really run (-1 = none) */
  private approvalOf(t: TaskDetail): { at: number; next: number } {
    const at = t.steps.findIndex((s) => s.type === 'approval' && s.status === 'running')
    const next = t.steps.findIndex((s, i) => i > at && !(s.type === 'pull_request' && !t.patch_sha256))
    return { at, next }
  }

  tick() {
    this.r2.refreshCounts()
  }

  /** the user approved: the next step starts, or the task completes */
  private passApproval(t: TaskDetail) {
    const { at, next } = this.approvalOf(t)
    const step = t.steps[next]
    t.human_reason = null
    if (step && step.type !== 'pull_request') {
      for (let i = at; i < next; i++) t.steps[i]!.status = i === at ? 'passed' : 'skipped'
      step.status = 'running'
      step.attempt = 1
      t.status = 'running'
      t.stage_label = `${step.name}, running`
      t.subtitle = step.component ? `${step.component} is working` : 'Running'
      t.segments = t.segments.map((s, i) => (i < next ? (t.steps[i]!.status === 'skipped' ? 'skipped' : 'passed') : i === next ? 'running' : s))
    } else {
      t.status = 'completed'
      t.stage_label = 'All steps passed'
      if (step) t.pr_url = `https://github.com/example/${t.repository.name}/pull/${t.id}`
      t.segments = t.segments.map(() => 'passed')
      t.steps.forEach((s) => (s.status = 'passed'))
    }
    t.actions = this.actionsFor(t)
    this.recount()
    this.emit('task', { id: t.id })
  }

  recount() {
    for (const p of this.projects) p.active_tasks = this.tasks.filter((t) => t.project.id === p.id && ['queued', 'running', 'needs_human'].includes(t.status)).length
  }

  private counter(status: TaskStatus): Counter {
    const rows = this.tasks.filter((t) => t.status === status)
    const times = rows.map((t) => t.updated_at).sort()
    const since = rows.length === 0 ? null : status === 'failed' ? times[times.length - 1]! : times[0]!
    return { count: rows.length, since, series: Array.from({ length: 12 }, (_, i) => (rows.length === 0 ? 0 : Math.max(0, Math.round(rows.length * (0.3 + (i % 5) / 6))))) }
  }

  overview(): Overview {
    const alerts: Alert[] = []
    for (const w of this.workers) {
      for (const p of w.problems) alerts.push({ id: `${w.id}:${p.code}:${p.since}`, read: false, code: p.code, severity: p.blocking ? 'error' : 'warning', title: p.message, detail: w.name, fix: p.fix, worker_id: w.id, since: p.since })
      if (w.update_required) alerts.push({ id: `${w.id}:update_required`, read: false, code: 'update_required', severity: 'warning', title: 'Update this worker', detail: w.name, fix: w.update_command, worker_id: w.id, since: ago(this.now(), 3600) })
      if (w.disk_free_mb != null && w.disk_free_mb < 10000)
        alerts.push({ id: `${w.id}:low_disk`, read: false, code: 'low_disk', severity: 'error', title: 'Low disk space', detail: `${w.name}, ${Math.round(w.disk_free_mb / 1000)} GB left`, fix: 'farm-node clean', worker_id: w.id, since: ago(this.now(), 3 * 3600) })
    }
    alerts.push(...this.texts.alerts())
    for (const a of alerts) a.read = this.readAlerts.has(a.id)
    return { counters: { needs_human: this.counter('needs_human'), failed: this.counter('failed'), running: this.counter('running'), queued: this.counter('queued') }, alerts }
  }

  // ---- HTTP surface ----
  handle(method: string, rawPath: string, body: unknown): MockResponse {
    this.calls.push({ method, path: rawPath, body })
    this.tick()
    const failed = this.fail?.(method, rawPath)
    if (failed) return failed
    const url = new URL(rawPath, 'http://mock.local')
    const path = url.pathname
    const q = url.searchParams
    const err = (status: number, error: string, message: string, fields?: Record<string, string>): MockResponse => ({ status, body: { error, message, ...(fields ? { fields } : {}) } })
    const b = (body ?? {}) as Record<string, unknown>
    let m: RegExpMatchArray | null

    // public
    if (path === '/api/session' && method === 'GET') return { status: 200, body: this.session() }
    if (path === '/api/setup' && method === 'POST') {
      if (this.sessionState !== 'setup') return err(409, 'already_setup', 'An admin account already exists. Sign in instead.')
      if (b.setup_code !== 'letmein') return err(400, 'invalid', 'The setup code is wrong. Run docker compose logs server and copy it from there.', { setup_code: 'Wrong setup code' })
      this.user = { id: 1, email: String(b.email), name: String(b.name) }
      this.sessionState = 'signed_in'
      return { status: 201, body: this.session() }
    }
    if (path === '/api/login' && method === 'POST') {
      if (b.password !== 'correct-horse-battery') return err(401, 'unauthorized', 'Wrong email or password.')
      this.sessionState = 'signed_in'
      return { status: 200, body: this.session() }
    }
    if (this.sessionState !== 'signed_in') return err(401, 'unauthorized', 'Sign in to continue.')
    if (path === '/api/logout' && method === 'POST') {
      this.sessionState = 'signed_out'
      return { status: 204 }
    }
    if (path === '/api/alerts/read' && method === 'POST') {
      const ids = Array.isArray(b.ids) ? (b.ids as unknown[]).filter((x): x is string => typeof x === 'string') : []
      if (ids.length === 0) return err(422, 'invalid', 'Send at least one alert id.')
      for (const id of ids) this.readAlerts.add(id)
      return { status: 204 }
    }
    if (path === '/api/account/password' && method === 'POST') return b.current === 'correct-horse-battery' ? { status: 204 } : err(400, 'invalid', 'The current password is wrong.')

    const part = this.agents.handle(method, path, b) ?? this.llm.handle(method, path, b) ?? this.texts.handle(method, path, b) ?? this.farmFiles.handle(method, path, b) ?? this.cache.handle(method, path, b) ?? this.storage.handle(method, path, b) ?? this.services.handle(method, path, b) ?? this.authors.handle(method, path, b) ?? this.r2.handle(method, path, q, b)
    if (part) return part
    if (path === '/api/prompts/preview' && method === 'POST') return promptPreview(this, b)

    if (path === '/api/overview') return { status: 200, body: this.overview() }

    if (path === '/api/tasks' && method === 'GET') return { status: 200, body: this.taskList(q) }
    if (path === '/api/tasks' && method === 'POST') return this.createTask(b as unknown as CreateTaskRequest)
    if (path === '/api/tasks/preview' && method === 'POST') return this.preview(b)
    if ((m = path.match(/^\/api\/tasks\/(\d+)$/)) && method === 'GET') {
      const t = this.task(Number(m[1]))
      return t ? { status: 200, body: t } : err(404, 'not_found', 'There is no task with this number.')
    }
    if ((m = path.match(/^\/api\/tasks\/(\d+)\/diff$/))) {
      const t = this.task(Number(m[1]))
      if (!t) return err(404, 'not_found', 'There is no task with this number.')
      const files = this.diffs.get(t.id)
      if (!files) return err(404, 'not_found', 'No diff yet.')
      return { status: 200, body: { base_sha: t.base_sha, patch_sha256: t.patch_sha256, files } }
    }
    if ((m = path.match(/^\/api\/tasks\/(\d+)\/patch$/)) && method === 'GET') {
      const files = this.diffs.get(Number(m[1])) ?? []
      if (files.length === 0) return err(404, 'not_found', 'This task has no changes.')
      const text = files.map((f) => `diff --git a/${f.old_path ?? f.path} b/${f.path}\n${f.binary ? 'Binary files differ\n' : `--- a/${f.old_path ?? f.path}\n+++ b/${f.path}\n${f.patch}`}`).join('')
      return { status: 200, text, headers: { 'Content-Type': 'text/plain; charset=utf-8', 'Content-Disposition': `attachment; filename="task-${m[1]}.patch"` } }
    }
    if ((m = path.match(/^\/api\/tasks\/(\d+)\/steps\/(\d+)\/log$/))) return this.log(Number(m[1]), Number(m[2]), Number(q.get('offset') ?? 0))
    if ((m = path.match(/^\/api\/tasks\/(\d+)\/steps\/(\d+)\/log-times$/))) return this.logTimes(Number(m[1]), Number(m[2]), Number(q.get('offset') ?? 0))
    if ((m = path.match(/^\/api\/tasks\/(\d+)\/try-again$/)) && method === 'POST') {
      const held = this.workers.filter((w) => w.profiles.some((p) => p.status === 'limit_reached'))
      if (held.length === 0) return err(404, 'not_found', 'No worker of this project holds a usage limit now.')
      for (const w of held) for (const p of w.profiles) if (p.status === 'limit_reached') (p.status = 'ready'), (p.available_at = null)
      return { status: 200, body: { asked: held.map((w) => w.name), need_update: [] } }
    }
    if ((m = path.match(/^\/api\/tasks\/(\d+)\/([a-z-]+)$/)) && method === 'POST') return this.taskAction(Number(m[1]), m[2]!, b)

    if (path === '/api/projects' && method === 'GET') return { status: 200, body: this.projects }
    if (path === '/api/projects' && method === 'POST') return this.createProject(b)
    if ((m = path.match(/^\/api\/projects\/(\d+)$/))) return this.projectCall(method, Number(m[1]), b)
    if ((m = path.match(/^\/api\/projects\/(\d+)\/secret-log$/))) return { status: 200, body: this.secretLog }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/repositories$/)) && method === 'POST') {
      const p = this.projects.find((x) => x.id === Number(m![1]))
      if (!p) return err(404, 'not_found', 'No such project.')
      const url2 = String(b.url)
      const acct = this.gitAccounts.find((a) => a.id === Number(b.git_account_id))
      p.repositories.push({ id: this.nextId.project++ + 100, name: url2.split('/').pop() || 'repo', url: url2, provider: acct ? acct.provider : url2.startsWith('file://') ? 'local' : url2.includes('github.com') ? 'github' : 'git', base_branch: String(b.base_branch || 'main'), has_token: !!b.token, git_account_id: acct?.id ?? null })
      return { status: 201, body: p }
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/repositories\/(\d+)$/))) {
      const p = this.projects.find((x) => x.id === Number(m![1]))
      if (!p) return err(404, 'not_found', 'No such project.')
      if (method === 'DELETE') p.repositories = p.repositories.filter((r) => r.id !== Number(m![2]))
      else {
        const r = p.repositories.find((x) => x.id === Number(m![2]))
        if (r) {
          // a new address drops the saved token and the account link unless the request brings new ones (amendment 5)
          const moved = b.url !== undefined && b.url !== r.url
          const gid = b.git_account_id === undefined ? (moved ? null : r.git_account_id) : Number(b.git_account_id) === 0 ? null : Number(b.git_account_id)
          Object.assign(r, { url: b.url ?? r.url, base_branch: b.base_branch ?? r.base_branch, has_token: b.token ? true : moved ? false : r.has_token, git_account_id: gid })
        }
      }
      return { status: method === 'DELETE' ? 204 : 200, body: method === 'DELETE' ? undefined : p }
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/secrets\/([A-Z0-9_]+)$/))) {
      const p = this.projects.find((x) => x.id === Number(m![1]))
      if (!p) return err(404, 'not_found', 'No such project.')
      p.secrets = p.secrets.filter((s) => s.name !== m![2])
      if (method === 'PUT') p.secrets.push({ name: m![2]!, updated_at: this.now().toISOString() })
      return { status: 204 }
    }
    if (path === '/api/repositories/check' && method === 'POST') {
      const u = String(b.url)
      if (u.startsWith('git@') || u.startsWith('ssh://')) return { status: 200, body: { ok: false, provider: 'git', branches: [], default_branch: '', message: 'Use the https address. SSH keys are not used by the farm.', can_read: false, can_write: null } }
      if (u.startsWith('file://')) return { status: 200, body: { ok: true, provider: 'local', branches: [], default_branch: '', message: 'The worker checks this path when a task starts.', can_read: true, can_write: null } }
      if (b.token === 'read-only') return { status: 200, body: { ok: true, provider: 'github', branches: ['main'], default_branch: 'main', message: 'The farm can read this repository but cannot push. Give the token write access to contents.', can_read: true, can_write: false } }
      if (b.token === 'unsure') return { status: 200, body: { ok: true, provider: 'github', branches: ['main'], default_branch: 'main', message: 'The farm can read this repository. It could not confirm that it can push.', can_read: true, can_write: null } }
      if (!b.token && !b.repository_id && !b.git_account_id) return { status: 200, body: { ok: false, provider: 'github', branches: [], default_branch: '', message: 'The server could not read this repository. If it is private, add an access token.', can_read: false, can_write: null } }
      return { status: 200, body: { ok: true, provider: u.includes('github.com') ? 'github' : 'git', branches: ['main', 'develop'], default_branch: 'main', message: 'Access works. Found 2 branches.', can_read: true, can_write: true } }
    }

    if (path === '/api/git-accounts' && method === 'GET') return { status: 200, body: this.gitAccounts.map((a) => this.gitAccountOut(a)) }
    if (path === '/api/git-accounts' && method === 'POST') {
      const token = String(b.token ?? '')
      if (!token) return err(400, 'invalid', 'Paste the access token.', { token: 'Required' })
      if (token === 'bad') return err(400, 'invalid', 'GitHub rejected the token (401). Check that it is current and has the permissions listed above.', { token: 'Rejected' })
      if (this.gitAccounts.some((a) => a.name === b.name)) return err(409, 'invalid', 'Another account already has that name.', { name: 'Already used' })
      const provider = b.provider === 'gitlab' ? 'gitlab' : 'github'
      const a: GitAccount = {
        id: this.nextId.project++ + 500, provider, base_url: String(b.base_url || (provider === 'github' ? 'https://github.com' : '')), name: String(b.name || 'account'),
        username: 'mock-user', checked_at: this.now().toISOString(), check_error: '', repositories: 0,
      }
      this.gitAccounts.push(a)
      this.gitRepos.set(a.id, [
        { full_name: 'acme/payments', owner: 'acme', url: `${a.base_url}/acme/payments`, default_branch: 'main', private: true, can_push: true },
        { full_name: 'acme/web', owner: 'acme', url: `${a.base_url}/acme/web`, default_branch: 'develop', private: false, can_push: false },
      ])
      return { status: 201, body: a }
    }
    if ((m = path.match(/^\/api\/git-accounts\/(\d+)$/))) {
      const a = this.gitAccounts.find((x) => x.id === Number(m![1]))
      if (!a) return err(404, 'not_found', 'There is no such git account.')
      if (method === 'DELETE') {
        const users = this.projects.filter((p) => p.repositories.some((r) => r.git_account_id === a.id)).map((p) => p.name)
        if (users.length) return err(409, 'git_account_in_use', `${a.name} is used by: ${users.join(', ')}. Unlink it there first.`)
        this.gitAccounts = this.gitAccounts.filter((x) => x.id !== a.id)
        return { status: 204 }
      }
      if (b.name !== undefined) a.name = String(b.name)
      if (b.token !== undefined) { a.check_error = ''; a.checked_at = this.now().toISOString() }
      return { status: 200, body: this.gitAccountOut(a) }
    }
    if ((m = path.match(/^\/api\/git-accounts\/(\d+)\/repositories$/))) {
      const list = this.gitRepos.get(Number(m[1]))
      return list ? { status: 200, body: [...list].sort((x, y) => x.owner.localeCompare(y.owner) || x.full_name.localeCompare(y.full_name)) } : err(404, 'not_found', 'There is no such git account.')
    }
    if ((m = path.match(/^\/api\/projects\/(\d+)\/skills\/([a-z][a-z0-9-]*)$/))) {
      const p = this.projects.find((x) => x.id === Number(m![1]))
      if (!p) return err(404, 'not_found', 'No such project.')
      const key = `${p.id}/${m[2]}`
      if (method === 'GET') {
        const s = this.skillBodies.get(key)
        return s ? { status: 200, body: s } : err(404, 'not_found', 'There is no such skill.')
      }
      if (method === 'DELETE') {
        this.skillBodies.delete(key)
        p.skills = p.skills.filter((s) => s.name !== m![2])
        return { status: 204 }
      }
      const body = String(b.body ?? '')
      if (!body.trim()) return err(400, 'invalid', 'The skill is empty.', { body: 'Required' })
      const description = /^description:\s*(.+)$/m.exec(body)?.[1]?.trim() ?? body.split('\n').find((l) => l.trim() && !l.startsWith('---'))?.trim().slice(0, 200) ?? ''
      const old = this.skillBodies.get(key)
      const offer = typeof b.offer === 'boolean' ? b.offer : old ? old.offer : true
      // an edit in the farm makes an imported skill the farm's own
      const skill: Skill = { name: m[2]!, description, body, updated_at: this.now().toISOString(), offer, source_path: old && old.body === body ? old.source_path : '', source_task: old && old.body === body ? old.source_task : null }
      this.skillBodies.set(key, skill)
      p.skills = [...p.skills.filter((s) => s.name !== skill.name), { name: skill.name, description, updated_at: skill.updated_at, offer, source_path: skill.source_path, source_task: skill.source_task }].sort((x, y) => x.name.localeCompare(y.name))
      return { status: 200, body: skill }
    }

    if (path === '/api/workers' && method === 'GET') return { status: 200, body: this.workers.map((w) => this.tickInstructions(w)) }
    if ((m = path.match(/^\/api\/workers\/(\d+)\/local-models(?:\/([^/]+))?$/))) {
      const w = this.workers.find((x) => x.id === Number(m![1]))
      if (!w) return err(404, 'not_found', 'There is no worker with this number.')
      if (!w.can_install) return err(409, 'worker_update_required', 'Update farm-node on this worker first.')
      const open = (profile: string) => w.instructions.forEach((i) => i.profile === profile && (i.state === 'pending' || i.state === 'sent') && ((i.state = 'canceled'), (i.message = 'Replaced by a newer request.')))
      const add = (kind: 'add_local' | 'remove_local', profile: string, machine: string, model: string) => {
        open(profile)
        const id = this.nextId.instruction++
        w.instructions.unshift({ id, kind, profile, machine, model, state: 'pending', message: '', created_at: this.now().toISOString(), finished_at: null })
        this.emit('worker', { id: w.id })
        return { status: 202, body: this.tickInstructions(w, false) }
      }
      if (method === 'POST') {
        const node = this.llm.nodes.find((x) => x.id === Number(b.machine_id))
        if (!node) return err(400, 'invalid', 'Choose a model machine.', { machine: 'Choose a model machine.' })
        const model = String(b.model ?? '')
        if (!this.llm.view(node).models.some((e) => e.model === model)) return err(400, 'invalid', `Choose a model of ${node.name}.`, { model: `Choose a model of ${node.name}.` })
        const t = this.llm.shareTarget(node, model)
        if (t.why) return err(400, 'invalid', t.why, { model: t.why })
        return add('add_local', `local-${t.id.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 26)}`, node.name, model)
      }
      if (method === 'DELETE' && m[2]) {
        const p = w.profiles.find((x) => x.name === m![2] && x.local && x.harness === 'opencode')
        if (!p) return err(404, 'not_found', 'This worker has no local model by that name. Hand-made profiles are removed in the worker\'s config.')
        return add('remove_local', p.name, p.machine, p.model)
      }
      return err(405, 'method_not_allowed', 'Not allowed.')
    }
    if ((m = path.match(/^\/api\/workers\/(\d+)\/instructions\/(\d+)$/)) && method === 'DELETE') {
      const w = this.workers.find((x) => x.id === Number(m![1]))
      const i = w?.instructions.find((x) => x.id === Number(m![2]) && x.state === 'pending')
      if (!w || !i) return err(404, 'not_found', 'That request is already finished.')
      i.state = 'canceled'
      i.finished_at = this.now().toISOString()
      this.emit('worker', { id: w.id })
      return { status: 200, body: this.tickInstructions(w, false) }
    }
    if ((m = path.match(/^\/api\/workers\/(\d+)$/))) {
      const w = this.workers.find((x) => x.id === Number(m![1]))
      if (!w) return err(404, 'not_found', 'There is no worker with this number.')
      if (method === 'PATCH') {
        if (b.name === undefined && b.slots === undefined) return err(400, 'invalid', 'Send a new name or a new number of slots.')
        if (b.name !== undefined) w.name = String(b.name)
        if (b.slots !== undefined) {
          const n = Number(b.slots)
          if (!Number.isInteger(n) || n < 1 || n > 64) return err(400, 'invalid', 'Use a whole number of slots from 1 to 64.', { slots: 'Use 1 to 64' })
          w.slots_total = n
        }
        this.emit('worker', { id: w.id })
      }
      if (method === 'DELETE') {
        this.workers = this.workers.filter((x) => x.id !== w.id)
        return { status: 204 }
      }
      return { status: 200, body: this.tickInstructions(w) }
    }
    if ((m = path.match(/^\/api\/workers\/(\d+)\/(pause|resume)$/))) {
      const w = this.workers.find((x) => x.id === Number(m![1]))
      if (!w) return err(404, 'not_found', 'There is no worker with this number.')
      w.status = m[2] === 'pause' ? 'paused' : 'idle'
      w.paused_by = m[2] === 'pause' ? 'dashboard' : null
      w.status_text = m[2] === 'pause' ? 'Paused' : 'Ready for a task'
      this.emit('worker', { id: w.id })
      return { status: 204 }
    }
    if (path === '/api/worker-tokens' && method === 'POST') {
      const id = this.nextId.token++
      const token = `reg_mock${String(id).padStart(4, '0')}abcdef`
      this.tokens.set(id, { token, polls: 0, workerName: null })
      const res: WorkerTokenCreated = {
        id, token, expires_at: new Date(this.now().getTime() + 59 * 60 * 1000).toISOString(),
        command: `curl -fsSL http://localhost:5173/install.sh | sh -s -- --token ${token}`,
      }
      return { status: 201, body: res }
    }
    if ((m = path.match(/^\/api\/worker-tokens\/(\d+)$/))) {
      const tk = this.tokens.get(Number(m[1]))
      if (!tk) return err(404, 'not_found', 'Unknown token.')
      tk.polls++
      if (tk.polls > this.tokenUsedAfter) {
        if (!tk.workerName) {
          tk.workerName = 'new-worker'
          const id = this.nextId.worker++
          this.workers.push({ ...this.workers[0] ?? blankWorker(), id, name: 'new-worker', status: 'idle', status_text: 'Ready for a task', slots_used: 0, running: [], problems: [] } as Worker)
          this.emit('worker', { id })
        }
        const w = this.workers.find((x) => x.name === tk.workerName)!
        return { status: 200, body: { status: 'used', worker: { id: w.id, name: w.name } } }
      }
      return { status: 200, body: { status: 'waiting', worker: null } }
    }

    if (path === '/api/pipelines' && method === 'GET') return { status: 200, body: this.pipelines.map((p) => this.pipelineOut(p)) }
    if (path === '/api/pipelines/validate' && method === 'POST') return { status: 200, body: this.validate(String(b.yaml)) }
    if (path === '/api/pipelines/edit' && method === 'POST') return this.edit(String(b.yaml ?? ''), b.spec as Spec | undefined)
    /** the first error of a text that cannot be saved, or the name is taken */
    const refused = (yaml: string, id: number): MockResponse | null => {
      const v = this.validate(yaml)
      const e = v.errors[0]
      if (e) return err(400, 'invalid', e.line ? `Line ${e.line}: ${e.message}` : e.message, { yaml: e.message })
      if (this.pipelines.some((x) => x.id !== id && x.name.toLowerCase() === v.spec!.name.toLowerCase())) return err(400, 'invalid', `A pipeline named ${v.spec!.name} already exists. Change the name in the YAML.`, { yaml: 'A pipeline with this name already exists.' })
      return null
    }
    if (path === '/api/pipelines' && method === 'POST') {
      const yaml = String(b.yaml)
      const no = refused(yaml, 0)
      if (no) return no
      const p = this.addPipeline(yaml)
      p.updated_at = this.now().toISOString()
      return { status: 201, body: this.pipelineOut(p) }
    }
    if ((m = path.match(/^\/api\/pipelines\/(\d+)$/))) {
      const p = this.pipelines.find((x) => x.id === Number(m![1]))
      if (!p) return err(404, 'not_found', 'There is no pipeline with this number.')
      if (method === 'DELETE') {
        if (this.projects.some((pr) => pr.default_pipeline_id === p.id)) return err(409, 'default_pipeline', 'A project uses this pipeline as its default. Choose another default in the project settings first.')
        this.pipelines = this.pipelines.filter((x) => x.id !== p.id)
        return { status: 204 }
      }
      if (method === 'PUT') {
        if (b.version !== p.version) return err(409, 'version_conflict', 'Someone else changed this pipeline. Reload it and apply your edit again.')
        const no = refused(String(b.yaml), p.id)
        if (no) return no
        this.savePipeline(p.name, String(b.yaml))
      }
      return { status: 200, body: this.pipelineOut(p) }
    }
    return err(404, 'not_found', `No such API path: ${path}`)
  }

  private gitAccountOut(a: GitAccount): GitAccount {
    return { ...a, repositories: this.projects.reduce((n, p) => n + p.repositories.filter((r) => r.git_account_id === a.id).length, 0) }
  }

  session(): SessionResponse {
    return { state: this.sessionState, user: this.sessionState === 'signed_in' ? this.user : null, public_url: this.publicUrl, version: '0.1.0' }
  }

  task(id: number): TaskDetail | undefined {
    const t = this.tasks.find((x) => x.id === id)
    if (t) t.proposals = this.r2.proposalsOfTask(id)
    return t
  }

  private taskList(q: URLSearchParams) {
    const pid = Number(q.get('project_id') ?? 0)
    const wid = Number(q.get('worker_id') ?? 0)
    const status = q.get('status')
    const text = (q.get('q') ?? '').toLowerCase()
    const inProject = this.tasks.filter((t) => !pid || t.project.id === pid)
    const counts = {
      all: inProject.length,
      needs_human: inProject.filter((t) => t.status === 'needs_human').length,
      failed: inProject.filter((t) => t.status === 'failed').length,
      running: inProject.filter((t) => t.status === 'running').length,
      queued: inProject.filter((t) => t.status === 'queued').length,
      completed: inProject.filter((t) => t.status === 'completed').length,
      canceled: inProject.filter((t) => t.status === 'canceled').length,
    }
    let rows = inProject.filter((t) => (!status || t.status === status) && (!wid || t.worker?.id === wid) && (!text || (t.title + t.subtitle).toLowerCase().includes(text)))
    rows = rows.sort((a, b) => (q.get('sort') === 'oldest' ? -1 : 1) * b.updated_at.localeCompare(a.updated_at))
    const limit = Number(q.get('limit') ?? 8)
    const offset = Number(q.get('offset') ?? 0)
    return { items: rows.slice(offset, offset + limit).map(toRow), total: rows.length, status_counts: counts }
  }

  private createTask(r: CreateTaskRequest): MockResponse {
    const p = this.projects.find((x) => x.id === r.project_id)
    if (!p) return { status: 400, body: { error: 'invalid', message: 'Pick a project.' } }
    if (!r.description.trim()) return { status: 400, body: { error: 'invalid', message: 'Describe the task.', fields: { description: 'Required' } } }
    const no = this.specRefused(r.pipeline)
    if (no) return no
    const problem = this.taskProblems(p, r.pipeline)[0]
    if (problem) return { status: 400, body: { error: 'invalid', message: problem.text, fields: { pipeline: problem.text, ...(problem.field ? { [`steps.${problem.step_id}.${problem.field}`]: problem.text } : {}) } } }
    const pin = r.worker_id ? this.workers.find((w) => w.id === r.worker_id) : undefined
    if (pin && !p.all_workers && !p.worker_ids.includes(pin.id)) {
      const message = `This project does not use ${pin.name}. Choose another worker, or allow it in the project settings.`
      return { status: 400, body: { error: 'invalid', message, fields: { worker_id: message } } }
    }
    const t = this.buildTask({ id: this.nextId.task++, title: r.description.split('\n')[0]!.slice(0, 80), projectId: r.project_id, status: 'queued', stage: 0, age: 1, spec: r.pipeline, repoId: r.repository_id, queueReason: 'Starts when a worker is free' })
    t.description = r.description
    t.done_when = r.done_when
    t.suggest_facts = r.suggest_facts ?? p.suggest_facts
    if (r.commit_author_id !== null && r.commit_author_id !== undefined) {
      if (!this.authors.hasAuthor(r.commit_author_id)) return { status: 400, body: { error: 'invalid', message: 'That author does not exist.', fields: { commit_author_id: 'That author does not exist.' } } }
      this.authors.setAuthor(t.id, r.commit_author_id)
    }
    this.tasks.unshift(t)
    this.recount()
    this.emit('task', { id: t.id })
    return { status: 201, body: t }
  }

  /** A pipeline sent as JSON that breaks a rule: 400 with every field, `steps.<id>.<field>`. */
  private specRefused(spec: Spec): MockResponse | null {
    const errors = checkSpec(spec)
    if (errors.length === 0) return null
    const fields: Record<string, string> = { pipeline: errors[0]!.message }
    for (const e of errors) if (e.step && e.field) fields[`steps.${e.step}.${e.field}`] ??= e.message
    return { status: 400, body: { error: 'invalid', message: errors[0]!.message, fields } }
  }

  /** What stops a task with this pipeline in this project (the server's flow.CheckSpec). */
  private taskProblems(p: Project, spec: Spec): PreviewResponse['blocked_steps'] {
    const out: PreviewResponse['blocked_steps'] = []
    for (const s of spec.steps) if (s.type === 'check' && !s.run.trim() && !s.prompt.trim()) out.push({ step_id: s.id, field: 'run', text: `The step ${s.name} needs a script or a prompt.` })
    out.push(...agentProblems(spec, this.agents.resolve(p.id), true).map((e) => ({ step_id: e.step, field: e.field, text: e.message })))
    for (const s of spec.steps) {
      for (const n of s.secrets) if (!p.secrets.some((x) => x.name === n)) out.push({ step_id: s.id, field: 'secrets', text: `The secret ${n} is not set in this project. Add it in the project settings.` })
      for (const n of s.skills) if (!p.skills.some((x) => x.name === n)) out.push({ step_id: s.id, field: 'skills', text: `The skill ${n} does not exist in this project. Add it in the project settings or remove it from the step ${s.name}.` })
    }
    return out
  }

  private preview(b: Record<string, unknown>): MockResponse {
    const spec = b.pipeline as Spec
    const pid = Number(b.project_id)
    const p = this.projects.find((x) => x.id === pid)
    if (!p) return { status: 400, body: { error: 'invalid', message: 'Choose a project.', fields: { project_id: 'Choose a project.' } } }
    const no = this.specRefused(spec)
    if (no) return no
    const warnings = pipelineWarnings(spec, null, filesOf(this.agents.resolve(pid)))
    const problems = this.taskProblems(p, spec)
    const answer = (body: Omit<PreviewResponse, 'warnings'>): MockResponse => ({ status: 200, body: { ...body, warnings } satisfies PreviewResponse })
    const allowed = this.workers.filter((w) => (p.all_workers || p.worker_ids.includes(w.id)) && (!b.worker_id || w.id === b.worker_id))
    const workers = allowed.map((w) => {
      const first = spec.steps.find((s) => s.type !== 'approval')!
      const prof = w.profiles.find((x) => x.name === first.profile)
      let code: PreviewResponse['workers'][number]['code'] = 'ok'
      let text = 'Free now'
      if (w.status === 'offline') { code = 'offline'; text = 'Offline' }
      else if (w.status === 'paused') { code = 'paused'; text = 'Paused' }
      else if (w.status === 'needs_attention') { code = 'needs_attention'; text = 'Needs attention' }
      else if (!prof && first.profile) { code = 'no_profile'; text = `No ${first.profile}` }
      else if (prof?.status === 'limit_reached') { code = 'limit_reached'; text = 'Limit reached' }
      else if (w.slots_used >= w.slots_total) { code = 'busy'; text = 'Busy, would wait' }
      return { id: w.id, name: w.name, code, text }
    })
    const blocked_steps = [
      ...problems,
      ...spec.steps
        .filter((s) => !problems.some((x) => x.step_id === s.id) && stepRunsAgent(s) && !allowed.some((w) => w.status !== 'offline' && w.profiles.some((x) => x.name === s.profile && x.status === 'ready')))
        .map((s) => ({ step_id: s.id, field: '', text: `No worker can run ${s.name || s.type}` })),
      ...spec.steps
        .filter((s) => s.slots > 1 && !problems.some((x) => x.step_id === s.id) && !allowed.some((w) => w.status !== 'offline' && w.slots_total >= s.slots))
        .map((s) => ({ step_id: s.id, field: 'slots', text: `No worker can run ${s.name}: it needs ${s.slots} slots` })),
    ]
    if (blocked_steps.length) return answer({ state: 'blocked', text: 'Some steps have no worker.', blocked_steps, workers })
    const free = workers.find((w) => w.code === 'ok')
    if (free) return answer({ state: 'starts_now', text: `First step runs on ${free.name}.`, blocked_steps: [], workers })
    return answer({ state: 'will_queue', text: 'Starts when a worker has a free slot.', blocked_steps: [], workers })
  }

  private taskAction(id: number, action: string, b: Record<string, unknown>): MockResponse {
    const t = this.task(id)
    if (!t) return { status: 404, body: { error: 'not_found', message: 'There is no task with this number.' } }
    const wrong = (): MockResponse => ({ status: 409, body: { error: 'wrong_state', message: 'The task changed. Reload to see what you can do now.' } })
    const need = (a: TaskAction) => t.actions.includes(a)
    switch (action) {
      case 'approve':
        if (!need('approve')) return wrong()
        // '' when the task has no changes
        if (b.patch_sha256 !== (t.patch_sha256 ?? '')) return { status: 409, body: { error: 'diff_changed', message: 'The diff changed.' } }
        this.passApproval(t)
        break
      case 'send-back':
        if (!need('send_back')) return wrong()
        if (!String(b.text ?? '').trim()) return { status: 400, body: { error: 'invalid', message: 'Say what to change.' } }
        t.status = 'queued'; t.human_reason = null; t.stage_label = 'Not started'; t.queue_reason = 'Starts when a worker is free'
        this.authors.resetText(t.id)
        break
      case 'answer': {
        if (!need('answer')) return wrong()
        const hasText = typeof b.text === 'string'
        const answers = Array.isArray(b.answers) ? (b.answers as unknown[]) : null
        if (hasText === (answers !== null)) return { status: 400, body: { error: 'invalid', message: 'Send either text or answers.', fields: { text: 'Send either text or answers.' } } }
        if (answers && (answers.length !== t.questions.length || answers.some((x) => !String(x).trim()))) {
          return { status: 400, body: { error: 'invalid', message: 'Answer every question.', fields: { answers: 'Answer every question.' } } }
        }
        t.questions = []
        t.status = 'running'; t.human_reason = null; t.question = null; t.stage_label = 'Code, running'
        break
      }
      case 'retry': {
        if (!need('retry') && !need('retry_elsewhere')) return wrong()
        const bad = this.retry(t, b)
        if (bad) return bad
        break
      }
      case 'cancel':
        if (!need('cancel')) return wrong()
        t.status = 'canceled'; t.human_reason = null; t.stage_label = 'Canceled'; t.finished_at = this.now().toISOString()
        break
      case 'worker-lost':
        t.status = 'queued'; t.human_reason = null; t.stage_label = 'Not started'
        break
      default:
        return { status: 404, body: { error: 'not_found', message: 'Unknown action.' } }
    }
    t.updated_at = this.now().toISOString()
    t.retry_from = this.retryFrom(t)
    t.actions = this.actionsFor(t)
    this.recount()
    this.emit('task', { id })
    return { status: 200, body: t }
  }

  /** POST /api/tasks/{id}/retry (the server's rules: from, text, pipeline, time_limit_s). Answers an error, or null when it is done. */
  private retry(t: TaskDetail, b: Record<string, unknown>): MockResponse | null {
    const invalid = (field: string, message: string): MockResponse => ({ status: 400, body: { error: 'invalid', message, fields: { [field]: message } } })
    const standsAt = t.retry_from[t.retry_from.length - 1] ?? ''
    const from = typeof b.from === 'string' && b.from !== '' ? b.from : standsAt
    if (!t.retry_from.includes(from)) return invalid('from', 'The task cannot start again from this step.')
    const text = typeof b.text === 'string' ? b.text.trim() : ''
    if ([...text].length > 20000) return invalid('text', 'Write at most 20000 characters.')
    if (b.pipeline) {
      if (t.action) return invalid('pipeline', 'A project function has no steps to change.')
      const spec = b.pipeline as Spec
      const same = spec.steps.length === t.pipeline.steps.length && spec.steps.every((s, i) => s.id === t.pipeline.steps[i]!.id && s.type === t.pipeline.steps[i]!.type)
      if (!same) return invalid('pipeline', 'The steps must stay the same: same number, same order.')
      const no = this.specRefused(spec)
      if (no) return no
    }
    const wanted = typeof b.time_limit_s === 'number' ? b.time_limit_s : 0
    if (wanted > 0 && (wanted <= t.run_time_s || wanted > 259200)) return invalid('time_limit_s', wanted > 259200 ? 'The limit is at most 72 hours.' : 'Choose more than the time already used.')
    if (t.run_time_s >= t.time_limit_s && wanted === 0) return invalid('time_limit_s', 'The time is used up. Choose a larger limit.')
    // done: the checks above are all there is to refuse
    const names: string[] = []
    if (b.pipeline) {
      const spec = b.pipeline as Spec
      spec.steps.forEach((s, i) => {
        if (JSON.stringify(s) !== JSON.stringify(t.pipeline.steps[i])) names.push(s.name || t.steps[i]!.name)
        t.steps[i]!.name = s.name || t.steps[i]!.name
        t.steps[i]!.profile = s.profile
      })
      t.pipeline = JSON.parse(JSON.stringify(spec)) as Spec
    }
    if (wanted > 0) t.time_limit_s = wanted
    const at = t.steps.findIndex((s) => s.key === from)
    const now = this.now().toISOString()
    t.steps.forEach((s, i) => {
      s.loops_used = 0
      if (i === at) s.status = 'queued'
      else if (i > at && s.status !== 'pending') s.status = 'pending'
    })
    t.segments = t.steps.map((_, i) => (i < at ? 'passed' : 'pending'))
    const name = t.steps[at]!.name
    const clip = text.length > 80 ? text.slice(0, 79) + '…' : text
    const line = from === standsAt ? `Retry: ${name} queued again` : `Retry from ${name}`
    t.events.push({ at: now, status: 'queued', step_key: from, text: text ? `${line}: ${clip}` : line })
    if (names.length) t.events.push({ at: now, status: 'queued', step_key: from, text: `Changed for this task: ${names.join(', ')}` })
    if (text) t.retry_messages = [...t.retry_messages, { at: now, text }]
    t.status = 'queued'; t.human_reason = null; t.failure_code = null; t.failure_message = null; t.stage_label = 'Not started'; t.queue_reason = 'Starts when a worker is free'
    t.finished_at = null
    return null
  }

  /** the text of a mock step log, and where its lines begin */
  private logText(t: TaskDetail, s: StepDetail): { full: string; starts: number[] } {
    const live = s.status === 'running'
    const elapsed = Math.floor((this.now().getTime() - this.startedAt.getTime()) / 1000)
    const count = live ? Math.min(6 + elapsed, 400) : 12
    const lines: string[] = [`$ ${s.name} step started`]
    for (let i = 1; i < count; i++) lines.push(`[${String(i).padStart(3, '0')}] working on ${t.repository.name}: step ${i} ok`)
    if (!live) lines.push(`${s.name} finished`)
    const starts: number[] = []
    let at = 0
    for (const l of lines) {
      starts.push(at)
      at += l.length + 1
    }
    return { full: lines.join('\n') + '\n', starts }
  }

  private log(taskId: number, stepId: number, offset: number): MockResponse {
    const t = this.task(taskId)
    const s = t?.steps.find((x) => x.id === stepId)
    if (!t || !s) return { status: 404, body: { error: 'not_found', message: 'No such step.' } }
    const { full } = this.logText(t, s)
    return { status: 200, text: full.slice(offset), headers: { 'X-Log-Size': String(full.length), 'X-Log-Complete': s.status === 'running' ? 'false' : 'true' } }
  }

  /** GET .../log-times: a time for every third line, two seconds apart, ending now for a live log (ASCII text: offsets are bytes) */
  private logTimes(taskId: number, stepId: number, offset: number): MockResponse {
    const t = this.task(taskId)
    const s = t?.steps.find((x) => x.id === stepId)
    if (!t || !s) return { status: 404, body: { error: 'not_found', message: 'No such step.' } }
    const { starts } = this.logText(t, s)
    const first = Math.floor(this.now().getTime() / 1000) - starts.length * 2
    const all: [number, number][] = starts.flatMap((o, i): [number, number][] => (i % 3 === 0 ? [[o, first + i * 2]] : []))
    const before = all.filter(([o]) => o <= offset)
    const times = [...before.slice(-1), ...all.filter(([o]) => o > offset)]
    return { status: 200, body: { times } }
  }

  private createProject(b: Record<string, unknown>): MockResponse {
    if (!String(b.name ?? '').trim()) return { status: 400, body: { error: 'invalid', message: 'Give the project a name.', fields: { name: 'Required' } } }
    if (this.projects.some((p) => p.name === b.name)) return { status: 409, body: { error: 'name_taken', message: 'A project with this name exists.', fields: { name: 'Already used' } } }
    const id = this.nextId.project++
    const repos = (b.repositories as { url: string; base_branch: string; token: string; git_account_id?: number | null }[]) ?? []
    const p: Project = {
      id, name: String(b.name), color: String(b.color || '#4C66F0'), instructions: String(b.instructions ?? ''), setup_script: String(b.setup_script ?? ''), setup_secrets: (b.setup_secrets as string[]) ?? [],
      all_workers: b.all_workers !== false, worker_ids: (b.worker_ids as number[]) ?? [], default_pipeline_id: (b.default_pipeline_id as number | null) || null,
      max_tasks: Number(b.max_tasks) || 3, time_limit_s: Number(b.time_limit_s) || 28800, on_node_lost: (b.on_node_lost as Project['on_node_lost']) || 'ask',
      repositories: repos.map((r, i) => ({ id: id * 100 + i, name: r.url.split('/').pop() || 'repo', url: r.url, provider: r.url.startsWith('file://') ? 'local' : r.url.includes('github.com') ? 'github' : 'git', base_branch: r.base_branch || 'main', has_token: !!r.token, git_account_id: r.git_account_id ?? null })),
      secrets: ((b.secrets as { name: string }[]) ?? []).map((s) => ({ name: s.name, updated_at: this.now().toISOString() })), skills: [], active_tasks: 0,
      suggest_facts: true, facts_instructions: '', facts_instructions_default: '', open_proposals: 0,
    }
    this.projects.push(p)
    this.emit('project', { id })
    return { status: 201, body: p }
  }

  private projectCall(method: string, id: number, b: Record<string, unknown>): MockResponse {
    const p = this.projects.find((x) => x.id === id)
    if (!p) return { status: 404, body: { error: 'not_found', message: 'There is no project with this number.' } }
    if (method === 'DELETE') {
      if (p.active_tasks > 0) return { status: 409, body: { error: 'has_active_tasks', message: 'This project has active tasks. Cancel or finish them first.' } }
      this.projects = this.projects.filter((x) => x.id !== id)
      return { status: 204 }
    }
    if (method === 'PATCH') {
      const { default_pipeline_id, ...rest } = b
      Object.assign(p, rest)
      if (default_pipeline_id !== undefined) p.default_pipeline_id = Number(default_pipeline_id) || null
    }
    return { status: 200, body: p }
  }

  validate(yaml: string): ValidateResponse {
    return validatePipelineText(yaml, this.agents.resolve(null))
  }

  private edit(yaml: string, spec: Spec | undefined): MockResponse {
    if (!spec) return { status: 400, body: { error: 'invalid', message: 'Send the wanted spec.' } }
    const r = applySpec(yaml, spec)
    if (!r) return { status: 422, body: { error: 'cannot_edit', message: CANNOT_EDIT } }
    const v = this.validate(r.yaml)
    return { status: 200, body: { ...v, yaml: r.yaml } }
  }
}

export interface TaskArgs {
  id: number
  title: string
  projectId: number
  status: TaskStatus
  stage: number
  age?: number
  worker?: number
  additions?: number
  deletions?: number
  loops?: number
  testsChanged?: boolean
  repoId?: number
  question?: string
  reason?: 'approval' | 'question' | 'worker_lost'
  failure?: string
  message?: string
  pr?: string
  queueReason?: string
  spec?: Spec
  /** seconds the agents worked; the default follows the age */
  runS?: number
  description?: string
  doneWhen?: string
  timeLimit?: number
  retryMessages?: TaskDetail['retry_messages']
}
/** Tokens of a mock task by model: every third task has a run from an older worker (no split), the others two models. */
function mockTokenModels(id: number): ModelTokens[] {
  if (id % 3 === 0) return [{ model: 'claude-opus-4-7', split: false, input: 12000, cache_read: 0, cache_write: 0, output: 3400, reasoning: 0, cost_usd: 0 }]
  const cost = id % 2 === 0
  return [
    { model: 'claude-opus-4-7', split: true, input: 2100, cache_read: 8000, cache_write: 1500, output: 2900, reasoning: 400, cost_usd: cost ? 0.84 : 0 },
    { model: 'claude-haiku-4-5', split: true, input: 300, cache_read: 0, cache_write: 100, output: 500, reasoning: 0, cost_usd: cost ? 0.03 : 0 },
  ]
}

const blankWorker = (): Worker => ({
  id: 0, name: '', status: 'idle', status_text: '', last_seen_at: null, paused_by: null, slots_total: 2, slots_used: 0, os: 'linux', arch: 'amd64', cores: 4, ram_total_mb: 8000, ram_free_mb: 4000, ram_cache_mb: null,
  disk_free_mb: 100000, node_version: '0.1.0', capabilities: ['docker'], profiles: [], problems: [], running: [], cost: { last_24h_usd: 0, last_7d_usd: 0 },
  slots_fit: null, update_required: false, update_command: '', outdated: false, outdated_text: '', can_install: true, instructions: [],
})

function structuredCloneSpec(s: Spec): Spec {
  return JSON.parse(JSON.stringify(s)) as Spec
}

export function toRow(t: TaskDetail): TaskRow {
  return {
    id: t.id, title: t.title, subtitle: t.subtitle, project: t.project, status: t.status, human_reason: t.human_reason, failure_code: t.failure_code, stage_label: t.stage_label,
    segments: t.segments, additions: t.additions, deletions: t.deletions, worker: t.worker, pr_url: t.pr_url, branch: t.branch, updated_at: t.updated_at,
    started_at: t.started_at, finished_at: t.finished_at, run_time_s: t.run_time_s,
  }
}
