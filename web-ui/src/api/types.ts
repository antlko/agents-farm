/**
 * Dashboard API types: a hand-written mirror of backend/internal/api/dto and
 * backend/internal/pipeline (spec section 6). Field names are the JSON keys.
 * Frozen. types.test.ts type-checks these against the golden
 * JSON files the Go tests write, so a drift on either side fails the build.
 *
 * Conventions: `X | null` is a nullable field that is always present.
 * Timestamps are RFC 3339 UTC strings. Lists are bare arrays unless noted.
 */

export type Timestamp = string

// ---- errors ----
export interface ErrorBody {
  error: string
  message: string
  /** only on validation errors */
  fields?: Record<string, string>
}

// ---- pipeline (internal/pipeline) ----
export type StepType = 'plan' | 'agent' | 'check' | 'reviewer' | 'approval' | 'pull_request'
export type NodeLostPolicy = 'ask' | 'wait' | 'retry'

export interface OnFail {
  goto: string
  max: number
}
export type Effort = 'low' | 'medium' | 'high' | 'xhigh' | 'max'
/** a helper name: lowercase letters, digits and '-', for example researcher or db-expert. Whether it exists is checked by the server. */
export type SubagentName = string
export interface PipelineStep {
  id: string
  type: StepType
  /** the agent that runs the step; '' = the built-in component of the type (see componentOf in api/models.ts) */
  component: string
  name: string
  profile: string
  /** the worker that runs this step; '' = the task's choice, set = wins over the task's worker. Any step type. */
  worker: string
  /** the model machine (LLM node) whose model runs this step; '' = none. Only steps that run an agent; needs `model`, profile ''|opencode|claude|codex, no effort or subagents. */
  machine: string
  prompt: string
  /** check steps: the script, possibly many lines (YAML `|`), at most 32 KB */
  run: string
  /** 1..64, -1 = the whole worker; 0 = the text has a number below 1 (sent back, 0 leaves that text alone) */
  slots: number
  needs: string[]
  secrets: string[]
  /** a reviewer's on_reject is normalised into on_fail */
  on_fail: OnFail | null
  /** steps that run an agent (plan, agent, reviewer, a check with a prompt). '' = the component's model */
  model: string
  /** '' = the component's effort */
  effort: Effort | ''
  /** plan and agent steps: whether the step may stop once with a question. '' = the component's value */
  asks: AgentAsks | ''
  /** project skill names, at most 10 */
  skills: string[]
  /** helper names, at most 10 */
  subagents: SubagentName[]
  /** check steps: false = the step only reports and the task goes on. Always a boolean (true on other steps). */
  blocking: boolean
  /** steps that run an agent: false = the step never gets the browser. Absent = it gets the browser of its worker when there is one (true is never stored). */
  browser?: boolean
}
/** Where a step sits in the YAML text. index is 0-based, start and end are 1-based and inclusive. */
export interface StepRange {
  id: string
  index: number
  start: number
  end: number
}
export interface Spec {
  name: string
  /** one line that says what the pipeline does; '' = none */
  description: string
  /** '' = not set here (use the task's or project's policy) */
  on_node_lost: NodeLostPolicy | ''
  steps: PipelineStep[]
}
/**
 * A problem of a pipeline text. `line` is 1-based, 0 = no position. `step` is the step's id and `field` the YAML key it
 * belongs to ('secrets', 'model', 'on_reject'). For a problem of the whole pipeline `step` is '' and `field` is ''
 * or 'name', 'description', 'on_node_lost'.
 */
export interface PipelineError {
  line: number
  step: string
  field: string
  message: string
}
export type PipelineWarningCode =
  | 'push_without_approval'
  | 'push_after_approval'
  | 'nothing_to_push'
  | 'after_push'
  | 'nothing_to_approve'
  | 'nothing_to_review'
/** Something about a pipeline that is allowed but probably not meant. It never blocks saving or starting. */
export interface PipelineWarning {
  line: number
  step: string
  field: string
  code: PipelineWarningCode
  message: string
}

// ---- 6.1 session ----
export type SessionState = 'setup' | 'signed_out' | 'signed_in'
export interface User {
  id: number
  email: string
  name: string
}
export interface SessionResponse {
  state: SessionState
  user: User | null
  public_url: string
  version: string
}
export interface SetupRequest {
  setup_code: string
  email: string
  name: string
  password: string
}
export interface LoginRequest {
  email: string
  password: string
}
export interface PasswordRequest {
  current: string
  new: string
}

// ---- 6.2 overview and tasks ----
export interface Counter {
  count: number
  since: Timestamp | null
  /** 12 hourly samples, oldest first */
  series: number[]
}
export interface Counters {
  needs_human: Counter
  failed: Counter
  running: Counter
  queued: Counter
}
export type AlertSeverity = 'error' | 'warning'
export interface Alert {
  /** the same while the same problem persists */
  id: string
  read: boolean
  code: string
  severity: AlertSeverity
  title: string
  detail: string
  fix: string
  worker_id: number | null
  since: Timestamp
}
/** POST /api/alerts/read */
export interface AlertsRead {
  ids: string[]
}
export interface Overview {
  counters: Counters
  alerts: Alert[]
}

export type TaskStatus = 'queued' | 'running' | 'needs_human' | 'completed' | 'failed' | 'canceled'
export type HumanReason = 'approval' | 'question' | 'worker_lost'
export type SegmentState = 'passed' | 'running' | 'waiting' | 'failed' | 'pending' | 'skipped'
export type StepStatus = 'pending' | 'queued' | 'running' | 'passed' | 'rejected' | 'error' | 'lost' | 'skipped'

export interface ProjectRef {
  id: number
  name: string
  color: string
}
export interface WorkerRef {
  id: number
  name: string
}
export interface TaskRow {
  id: number
  title: string
  subtitle: string
  project: ProjectRef
  status: TaskStatus
  human_reason: HumanReason | null
  /** no_changes, no_report, round_limit, time_limit, blocked, no_plan, skill_missing, component_missing or a node reason code */
  failure_code: string | null
  stage_label: string
  segments: SegmentState[]
  additions: number
  deletions: number
  worker: WorkerRef | null
  pr_url: string | null
  branch: string | null
  updated_at: Timestamp
  /** when the first step began; null = not started */
  started_at: Timestamp | null
  /** when the task ended; null while it is open */
  finished_at: Timestamp | null
  /** seconds the agents worked in all, not counting the waiting */
  run_time_s: number
}
export interface StatusCounts {
  all: number
  needs_human: number
  failed: number
  running: number
  queued: number
  completed: number
  canceled: number
}
export interface TaskList {
  items: TaskRow[]
  total: number
  status_counts: StatusCounts
}
export interface TaskListQuery {
  status?: TaskStatus
  project_id?: number
  worker_id?: number
  q?: string
  sort?: 'newest' | 'oldest'
  limit?: number
  offset?: number
}

export type Provider = 'github' | 'gitlab' | 'git' | 'local'
export interface RepositoryRef {
  id: number
  name: string
  url: string
  provider: Provider
  base_branch: string
}
export interface Review {
  verdict: 'ok' | 'changes'
  remarks: string
}
export type RunStatus = 'running' | 'passed' | 'rejected' | 'error' | 'lost' | 'released' | 'question' | 'canceled'
export interface StepRun {
  attempt: number
  worker: WorkerRef | null
  status: RunStatus
  started_at: Timestamp | null
  finished_at: Timestamp | null
  duration_s: number | null
  exit_code: number | null
  reason_code: string | null
  message: string | null
  review: Review | null
  question: string | null
  answer: string | null
  log_size: number
  log_truncated: boolean
  /** the model the agent said it used */
  model: string | null
}
export type Phase = 'prepare' | 'agent' | 'check' | 'upload' | 'open_pr'
export interface StepDetail {
  id: number
  key: string
  type: StepType
  name: string
  /** '' for steps without a profile */
  profile: string
  status: StepStatus
  attempt: number
  loops_used: number
  phase: Phase | null
  /** seconds since the last output, running steps only */
  idle_s: number | null
  runs: StepRun[]
  blocking: boolean
  /** a check that only reports and whose newest run ended badly: show the amber mark from this alone */
  found_problems: boolean
  /** the title of the agent that runs the step; '' for a step without one */
  component: string
  files: AgentFiles | ''
  /** the loads of a model on a model machine made for this step, oldest first; each shows before the run of the same attempt */
  machine_runs: MachineRun[]
}
export type MachineRunStatus = 'running' | 'done' | 'failed' | 'stopped'
/** The switch of the model on a model machine for a step: what it unloaded (replaced) and what it loaded. */
export interface MachineRun {
  attempt: number
  /** null when the machine was removed since; machine_name is kept */
  machine: { id: number; name: string } | null
  machine_name: string
  model: string
  replaced: string[]
  status: MachineRunStatus
  message: string
  started_at: Timestamp
  finished_at: Timestamp | null
  duration_s: number | null
}
export interface TimelineEvent {
  at: Timestamp
  status: string
  step_key: string
  text: string
}
export type TaskAction =
  | 'approve'
  | 'send_back'
  | 'answer'
  | 'retry'
  | 'wait_for_worker'
  | 'retry_elsewhere'
  | 'cancel'
export interface TaskDetail extends TaskRow {
  description: string
  done_when: string
  repository: RepositoryRef
  base_sha: string | null
  pipeline_name: string
  pipeline: Spec
  on_node_lost: NodeLostPolicy
  time_limit_s: number
  worker_pin: WorkerRef | null
  queue_reason: string | null
  failure_message: string | null
  question: string | null
  patch_sha256: string | null
  tests_changed: boolean
  /** filled while the task waits for an answer or is blocked; `question` stays the raw text */
  questions: Question[]
  /** the newest finished agent run that has a report */
  report: Report | null
  /** the same for the plan step */
  plan: Report | null
  /** screenshots of the newest agent run that has any */
  artifacts: Artifact[]
  /** cost_usd is at API prices; 0 = not reported */
  tokens: { input: number; output: number; cost_usd: number; models: ModelTokens[] }
  steps: StepDetail[]
  events: TimelineEvent[]
  /** the UI shows exactly these buttons */
  actions: TaskAction[]
  /** the project function id ('setup', 'analyse'); '' = a normal task */
  action: string
  suggest_facts: boolean
  /** the task's suggestions for the project memory, every status, oldest first */
  proposals: Proposal[]
  /** the newest report of every agent step except the one in `report`, in step order */
  earlier_reports: Report[]
  /** the step keys a retry may start from, in step order; [] = no retry */
  retry_from: string[]
  commit_author_id: number | null
  /** the messages added on retry, oldest first */
  retry_messages: RetryMessage[]
}
export interface RetryMessage {
  at: Timestamp
  text: string
}
export interface Question {
  title: string
  details: string
  options: string[]
  /** index into options */
  recommended: number | null
}
export interface Report {
  title: string
  body: string
  details: string
  source: 'file' | 'final_message'
  step_key: string
  attempt: number
  at: Timestamp
}
export interface Artifact {
  id: number
  name: string
  content_type: string
  size: number
  step_key: string
  attempt: number
}
/** exactly one of text (one free answer) or answers (one non-empty entry per question) */
export interface AnswerRequest {
  text?: string
  answers?: string[]
}
export interface CreateTaskRequest {
  project_id: number
  repository_id: number
  base_branch: string
  description: string
  done_when: string
  pipeline_name: string
  pipeline: Spec
  worker_id: number | null
  on_node_lost: NodeLostPolicy
  time_limit_s: number
  /** null = the project's default */
  suggest_facts: boolean | null
  /** null = the farm's own author */
  commit_author_id: number | null
}
export interface PreviewRequest {
  project_id: number
  repository_id: number
  pipeline: Spec
  worker_id: number | null
}
export type EligibilityCode =
  | 'ok'
  | 'offline'
  | 'paused'
  | 'not_allowed'
  | 'not_selected'
  | 'missing_capability'
  | 'no_profile'
  | 'sign_in_required'
  | 'limit_reached'
  | 'unreachable'
  | 'model_missing'
  | 'too_small'
  | 'needs_attention'
  | 'busy'
  | 'reserved'
  | 'project_limit'
  | 'profile_busy'
  | 'update_required'
  | 'machine_offline'
  | 'machine_busy'
  | 'model_loading'
  | 'missing_service'
  | 'model_unavailable'
export interface PreviewResponse {
  state: 'starts_now' | 'will_queue' | 'blocked'
  text: string
  /** field: the YAML key to change ('component', 'secrets', 'slots'), '' when it is not about one key */
  blocked_steps: { step_id: string; field: string; text: string }[]
  workers: { id: number; name: string; code: EligibilityCode; text: string }[]
  warnings: PipelineWarning[]
}
export interface ApproveRequest {
  /** '' when the task has no changes */
  patch_sha256: string
  /** key of the approval step shown; '' = not checked */
  step: string
}
export interface TextRequest {
  text: string
}
export interface WorkerLostRequest {
  action: 'wait' | 'retry'
}
/** The optional body of POST /api/tasks/{id}/retry; an empty body is the plain retry of the step the task stands at. */
export interface RetryRequest {
  /** step key; absent = the step the task stands at */
  from?: string
  /** a message for the agents, at most 20000 characters */
  text?: string
  /** the task's own copy with changed step settings (same steps, same order) */
  pipeline?: Spec | null
  /** absent = unchanged; more than the time used */
  time_limit_s?: number
}
/** GET /api/tasks/{id}/steps/{step}/log-times: [byte offset, unix seconds], ascending */
export interface LogTimes {
  times: [number, number][]
}
export interface DiffFile {
  path: string
  old_path: string | null
  status: 'added' | 'modified' | 'deleted' | 'renamed'
  additions: number
  deletions: number
  is_test: boolean
  binary: boolean
  patch: string
  truncated: boolean
}
export interface TaskDiff {
  base_sha: string
  patch_sha256: string
  files: DiffFile[]
}

// ---- 6.3 projects, secrets, pipelines ----
export interface Repository {
  id: number
  name: string
  url: string
  provider: Provider
  base_branch: string
  has_token: boolean
  git_account_id: number | null
}
export interface SecretInfo {
  name: string
  updated_at: Timestamp
}
export interface Project {
  id: number
  name: string
  color: string
  instructions: string
  /** runs before Code and check steps, bash, many lines */
  setup_script: string
  /** names of project secrets the setup script may use */
  setup_secrets: string[]
  all_workers: boolean
  worker_ids: number[]
  default_pipeline_id: number | null
  max_tasks: number
  time_limit_s: number
  on_node_lost: NodeLostPolicy
  repositories: Repository[]
  secrets: SecretInfo[]
  skills: SkillInfo[]
  active_tasks: number
  /** the default of the "Suggest facts" box on New task */
  suggest_facts: boolean
  /** the project's own text of the facts request; '' = the built-in text */
  facts_instructions: string
  facts_instructions_default: string
  /** undecided suggestions of completed tasks */
  open_proposals: number
}
export interface SkillInfo {
  name: string
  description: string
  updated_at: Timestamp
  /** agents are told the skill exists in every step */
  offer: boolean
  /** the repository file an unchanged import came from; '' = written in the farm */
  source_path: string
  source_task: TaskRef | null
}
export interface Skill {
  name: string
  description: string
  body: string
  updated_at: Timestamp
  offer: boolean
  source_path: string
  source_task: TaskRef | null
}
export interface SkillInput {
  body: string
  /** omitted = keep (a new skill gets true) */
  offer?: boolean
}
export interface RepositoryInput {
  url: string
  base_branch: string
  token: string
  /** null = no git account */
  git_account_id: number | null
}
export interface RepositoryPatch {
  url?: string
  base_branch?: string
  /** empty string clears the token */
  token?: string
  /** 0 clears the link */
  git_account_id?: number
}
export interface SecretInput {
  name: string
  value: string
}
/** zero values mean defaults */
export interface CreateProjectRequest {
  name: string
  color: string
  instructions: string
  setup_script: string
  setup_secrets: string[]
  all_workers: boolean
  worker_ids: number[]
  default_pipeline_id: number | null
  max_tasks: number
  time_limit_s: number
  on_node_lost: NodeLostPolicy | ''
  repositories: RepositoryInput[]
  secrets: SecretInput[]
}
/** omitted fields are kept */
export interface ProjectPatch {
  name?: string
  color?: string
  instructions?: string
  setup_script?: string
  /** an empty list clears it */
  setup_secrets?: string[]
  all_workers?: boolean
  worker_ids?: number[]
  /** 0 clears it (the project then has no default pipeline) */
  default_pipeline_id?: number
  max_tasks?: number
  time_limit_s?: number
  on_node_lost?: NodeLostPolicy
  suggest_facts?: boolean
  /** '' goes back to the built-in text */
  facts_instructions?: string
}
/**
 * A token in the request wins. Otherwise repository_id (the saved repository
 * token) or git_account_id (the account token) is used, but only when `url` is
 * that repository's own URL or on the account's host.
 */
export interface RepoCheckRequest {
  url: string
  token: string
  repository_id: number | null
  git_account_id: number | null
}
export interface RepoCheckResponse {
  ok: boolean
  provider: Provider
  branches: string[]
  default_branch: string
  message: string
  can_read: boolean
  /** null = could not tell */
  can_write: boolean | null
}
export interface SecretValue {
  value: string
}
export interface SecretLogRow {
  at: Timestamp
  secret_name: string
  task_id: number | null
  step_key: string | null
  attempt: number
  worker: WorkerRef | null
}
export interface Pipeline {
  id: number
  name: string
  /** the `description:` line of the YAML; '' = none */
  description: string
  yaml: string
  version: number
  spec: Spec
  warnings: PipelineWarning[]
  updated_at: Timestamp
}
export interface PipelineCreate {
  yaml: string
}
export interface PipelineUpdate {
  yaml: string
  version: number
}
export interface ValidateRequest {
  yaml: string
}
export interface ValidateResponse {
  /** no errors */
  ok: boolean
  errors: PipelineError[]
  /** set whenever the text is readable, also with ok false; null = not YAML, an unknown key, a wrong type, a step without an id of its own */
  spec: Spec | null
  /** the YAML lines of each step; [] when the steps list cannot be read, filled also when rules fail */
  ranges: StepRange[]
  warnings: PipelineWarning[]
}
export interface EditRequest {
  yaml: string
  spec: Spec
}
/**
 * The wanted spec is written also when it breaks a rule: then ok is false, yaml is the new text and errors are its rule
 * errors with their lines. spec null: the YAML as sent cannot be read and nothing was written. A YAML the form cannot
 * change is 422 `cannot_edit`, not this.
 */
export interface EditResponse {
  ok: boolean
  yaml: string
  errors: PipelineError[]
  spec: Spec | null
  ranges: StepRange[]
  warnings: PipelineWarning[]
}

// ---- 6.4 workers ----
export type WorkerStatus = 'working' | 'idle' | 'paused' | 'needs_attention' | 'offline'
export type ProfileAuth = 'api_key' | 'subscription' | 'none'
export type ProfileStatus = 'ready' | 'sign_in_required' | 'limit_reached' | 'unreachable' | 'model_missing'
export interface ProfileInfo {
  name: string
  harness: string
  model: string
  version: string
  auth: ProfileAuth
  status: ProfileStatus
  /** runs on a model served on a URL: no usage limits, no cost */
  local: boolean
  /** the model machine the local profile was made for from the dashboard; '' = not known (made by hand) */
  machine: string
  available_at: Timestamp | null
  /** what this worker's own runs showed about the usage limits of the sign-in; null = nothing known */
  limits: ProfileLimits | null
}
export type LimitKind = 'session' | 'weekly' | 'weekly_model' | 'other'
export type LimitStatus = 'ok' | 'warning' | 'rejected' | ''
export interface LimitWindow {
  kind: LimitKind
  /** the model (weekly_model) or what the window is (other); '' otherwise */
  label: string
  /** 0..100, null = the agent did not say */
  percent: number | null
  status: LimitStatus
  resets_at: Timestamp | null
}
/** the usage-credit cap is monthly; amounts are minor units (cents); null = not reported */
export interface ExtraUsage {
  in_use: boolean
  used_cents: number | null
  limit_cents: number | null
  currency: string
}
export interface ProfileLimits {
  /** when a run last saw a value: the data is only as fresh as the last run of that sign-in */
  observed_at: Timestamp
  windows: LimitWindow[]
  extra: ExtraUsage | null
}
/** the farm's own estimate from this worker's runs at API prices, not a bill */
export interface WorkerCost {
  last_24h_usd: number
  last_7d_usd: number
}
export interface WorkerProblem {
  code: string
  message: string
  fix: string
  blocking: boolean
  since: Timestamp
}
export interface RunningStep {
  task_id: number
  title: string
  step_name: string
  phase: string
  slots: number
  running_s: number
  idle_s: number
}
export interface Worker {
  id: number
  name: string
  status: WorkerStatus
  status_text: string
  last_seen_at: Timestamp | null
  paused_by: 'dashboard' | 'machine' | null
  slots_total: number
  slots_used: number
  os: string
  arch: string
  cores: number
  ram_total_mb: number
  ram_free_mb: number | null
  /** The file cache inside ram_free_mb (revision 13); null when the worker cannot tell. */
  ram_cache_mb: number | null
  disk_free_mb: number | null
  node_version: string
  capabilities: string[]
  profiles: ProfileInfo[]
  problems: WorkerProblem[]
  running: RunningStep[]
  cost: WorkerCost
  /** slots the machine's Docker CPUs and memory allow; null = unknown */
  slots_fit: number | null
  update_required: boolean
  /** the command to run on that machine; '' unless update_required or outdated */
  update_command: string
  /** revision at least MinRevision but below the current one: it works as before, except for some steps */
  outdated: boolean
  /** which steps an outdated worker does not run, in a sentence; '' unless outdated */
  outdated_text: string
  /** the worker's farm-node takes instructions, so local models can be added and removed from the dashboard */
  can_install: boolean
  /** requests to add or remove a local model: the open ones and those of the last two weeks, newest first */
  instructions: WorkerInstruction[]
}
export type InstructionState = 'pending' | 'sent' | 'done' | 'failed' | 'canceled'
export interface WorkerInstruction {
  id: number
  kind: 'add_local' | 'remove_local' | 'clear_limit'
  /** the worker's profile name, local-<slug> */
  profile: string
  machine: string
  model: string
  state: InstructionState
  /** why it failed */
  message: string
  created_at: Timestamp
  finished_at: Timestamp | null
}
/** POST /api/tasks/{id}/try-again: the workers told to forget their usage limit, and those too old to be told; 404 when none holds one */
export interface TryAgainResponse {
  asked: string[]
  need_update: string[]
}
/** POST /api/workers/{id}/local-models: 202 Worker; 400 fields.model|machine; 409 worker_update_required */
export interface WorkerLocalModelInput {
  machine_id: number
  model: string
}
/** at least one field is required; slots is 1..64 */
export interface WorkerPatch {
  name?: string
  slots?: number
}
export interface WorkerTokenCreated {
  id: number
  /** shown once */
  token: string
  expires_at: Timestamp
  command: string
}
export interface WorkerTokenStatus {
  status: 'waiting' | 'used' | 'expired'
  worker: WorkerRef | null
}

// ---- round 1: git accounts ----
export type GitProvider = 'github' | 'gitlab'
export interface GitAccount {
  id: number
  provider: GitProvider
  base_url: string
  name: string
  username: string
  checked_at: Timestamp | null
  /** shown with "Replace token" */
  check_error: string
  /** repositories linked to this account */
  repositories: number
}
export interface GitAccountCreate {
  provider: GitProvider
  base_url: string
  name: string
  token: string
}
export interface GitAccountPatch {
  name?: string
  token?: string
}
// ---- commit authors and the pull request text (migration 0016) ----
export interface CommitAuthor {
  id: number
  name: string
  email: string
}
export interface CommitAuthors {
  /** the farm's own author, used when none is chosen */
  bot: { name: string; email: string }
  authors: CommitAuthor[]
}
export interface CommitAuthorCreate {
  name: string
  email: string
}
/** GET /api/tasks/{id}/pr-text. `removed` names kinds ("secret", "address"), never values. */
export interface PRText {
  title: string
  body: string
  commit_message: string
  /** a person wrote it */
  edited: boolean
  editable: boolean
  author_id: number | null
  /** false for a plain git or local repository: only the commit message is used */
  has_pull_request: boolean
  removed: string[]
}
export interface PRTextEdit {
  title: string
  body: string
  commit_message: string
}
/** PUT /api/tasks/{id}/pr-text. text null changes the author only. */
export interface PRTextUpdate {
  author_id: number | null
  text: PRTextEdit | null
}
export interface GitRepo {
  full_name: string
  owner: string
  url: string
  default_branch: string
  private: boolean
  /** null = the provider did not say */
  can_push: boolean | null
}
/** GET /api/git-accounts/{id}/repositories sets this header to "true" when the list was cut at 1000. */
export const HEADER_TRUNCATED = 'X-Farm-Truncated'

// ---- 6.5 live updates (SSE `data:` payloads, keyed by event name) ----
export interface SseEvents {
  task: { id: number }
  worker: { id: number }
  project: { id: number }
  pipeline: { id: number }
  llm_node: { id: number }
  log: { task_id: number; step_id: number; attempt: number; size: number }
}
export type SseEventName = keyof SseEvents


// ---- round 2: models, agents, memory, suggestions, project functions, prompts ----
export interface TaskRef {
  id: number
  title: string
}
/** One row of GET /api/models. An alias such as `opus` has alias_of set; the picker offers it only when the current value already is one. */
export interface ModelInfo {
  id: string
  label: string
  harness: string
  /** the valid effort levels */
  efforts: Effort[]
  default_effort: Effort
  older: boolean
  alias_of: string | null
}
export type AgentKind = 'component' | 'helper'
export type AgentSource = 'builtin' | 'farm' | 'project'
/** what a component works as: the step type it runs */
export type ComponentType = 'plan' | 'agent' | 'reviewer' | 'check'
/** read: cannot change files; scratch: may change files, nothing is kept; keep: its changes are the result (only `agent`) */
export type AgentFiles = 'read' | 'scratch' | 'keep'
export type ReceiveKey = 'rules' | 'memory' | 'plan' | 'reports' | 'diff' | 'checks'
/** unless_planned: once, but not if a plan step ran before it. Only plan and agent can ask. */
export type AgentAsks = 'never' | 'once' | 'unless_planned'
/** The JSON names of the fields that `changed` lists, in the order of the form. */
export type AgentField = 'title' | 'description' | 'model' | 'effort' | 'codex_model' | 'codex_effort' | 'tools' | 'files' | 'receives' | 'asks' | 'instructions'
/** A component or a helper, resolved field by field (the project's row, the farm's row, the built-in): every value is the one in use. */
export interface Agent {
  name: string
  title: string
  kind: AgentKind
  /** components: what it works as; '' for a helper */
  step_type: ComponentType | ''
  description: string
  /** Claude; never '' */
  model: string
  effort: Effort | ''
  codex_model: string
  codex_effort: Effort | ''
  /** helpers: [] = every tool the step has. Always [] for a component */
  tools: string[]
  /** components only, '' for a helper */
  files: AgentFiles | ''
  receives: ReceiveKey[]
  asks: AgentAsks | ''
  instructions: string
  /** the agent as a file (agents/<name>.md) */
  md: string
  source: AgentSource
  /** what a reset returns to: '' | 'builtin' | 'farm' */
  replaces: '' | 'builtin' | 'farm'
  /** the fields that differ from what a reset returns to */
  changed: AgentField[]
  /** false: switched off in this project */
  enabled: boolean
  source_path: string
  source_task: TaskRef | null
  /** saved pipelines that use it */
  used_by: string[]
  /** projects that changed it or switched it off; filled in the farm's list only */
  changed_in: string[]
  updated_at: Timestamp | null
}
/**
 * PUT of an agent. An empty value means "as the level below" (the farm's agent, the built-in one, the usual value of the
 * step type). For `receives` that is null, while [] means "only the task". `tools` is stored as it is. `kind` and
 * `step_type` are for a new agent: those of an existing one cannot change.
 */
export interface AgentInput {
  title: string
  kind: AgentKind | ''
  step_type: ComponentType | ''
  description: string
  model: string
  effort: Effort | ''
  codex_model: string
  codex_effort: Effort | ''
  tools: string[]
  files: AgentFiles | ''
  receives: ReceiveKey[] | null
  asks: AgentAsks | ''
  instructions: string
}
/** PUT /api/projects/{id}/agents/{name}/enabled; the answer is the Agent */
export interface AgentEnabled {
  enabled: boolean
}
/**
 * POST /api/agents/convert: exactly one of md (the file) and input (the form). `name` is the agent of the page ('' = a new
 * one whose name is in the file); `project_id` picks the level below for missing values (0 = the farm). Nothing is saved.
 */
export interface AgentConvert {
  name: string
  project_id: number
  md?: string
  input?: AgentInput
}
/** A problem in a file of the farm. `file` is '' when there is only one; `line` 0 = the whole file; `field` is the JSON name of the value. */
export interface FileError {
  file: string
  line: number
  field: string
  message: string
}
/** What a program receives for a helper: the path in the container, the text, and remarks for the reader. */
export interface AgentFile {
  path: string
  body: string
  notes: string[]
}
/** ok: input and md are both filled with every value, and claude and codex are set for a helper. Notes ("Line 6: 'color' is ignored...") are no errors. */
export interface AgentConverted {
  ok: boolean
  errors: FileError[]
  md: string
  input: AgentInput | null
  claude: AgentFile | null
  codex: AgentFile | null
  notes: string[]
}
export interface Fact {
  id: number
  body: string
  /** null = written by the user */
  task: TaskRef | null
  created_at: Timestamp
  updated_at: Timestamp
}
export interface FactInput {
  body: string
}
export interface SummaryEntry {
  task: TaskRef
  title: string
  body: string
  /** false: nobody approved the task's changes, so agents do not get the text */
  in_prompts: boolean
  created_at: Timestamp
}
export interface MemoryFile {
  id: number
  path: string
  body: string
  task: TaskRef | null
  updated_at: Timestamp
}
/** GET /api/projects/{id}/memory?q=&facts_offset=&tasks_offset= */
export interface Memory {
  /** the project's instructions */
  rules: string
  facts: Fact[]
  facts_total: number
  summaries: SummaryEntry[]
  summaries_total: number
  files: MemoryFile[]
}
export type ProposalKind = 'fact' | 'rules' | 'repo_rules' | 'skill' | 'agent' | 'setup_script'
export type ProposalStatus = 'proposed' | 'approved' | 'rejected'
/** {} for every kind except agent */
export interface ProposalMeta {
  title?: string
  description?: string
  model?: string
  effort?: string
  tools?: string[]
}
export interface Proposal {
  id: number
  kind: ProposalKind
  /** skill or agent name */
  name: string
  body: string
  meta: ProposalMeta
  /** the repository file of an import; '' = written by the agent */
  path: string
  /** why, in the agent's words */
  note: string
  /** the fact this one corrects */
  updates: { id: number; body: string } | null
  /** the current text of the skill, agent, setup script or file of the same name; '' = none */
  replaces: string
  task: TaskRef
  status: ProposalStatus
  created_at: Timestamp
}
/** the edited text is what gets saved */
export interface ProposalApprove {
  body?: string
  name?: string
}
/** unchanged imports (kinds repo_rules and skill with a path); any other kind is refused */
export interface ProposalImport {
  ids: number[]
}
export interface ProposalImportResult {
  approved: Proposal[]
  failed: { id: number; message: string }[]
}
export interface ActionTask {
  id: number
  title: string
  at: Timestamp
}
export interface ProjectAction {
  id: string
  title: string
  description: string
  button: string
  running_task: TaskRef | null
  last_task: ActionTask | null
}
/** What a project takes on the workers (GET /api/projects/{id}/cache); workers with nothing are left out. */
export interface CacheWorker {
  worker_id: number
  name: string
  online: boolean
  /** the worker is too old to report its cache; the sizes are 0 */
  update_required: boolean
  bytes: number
  /** the copy of the repository */
  mirror_bytes: number
  /** the folders of failed steps */
  step_bytes: number
  /** a clear is stored and not done yet */
  pending: boolean
  reported_at: Timestamp | null
}
export interface ProjectCache {
  workers: CacheWorker[]
}
/** POST /api/projects/{id}/cache/clear; worker_id null = every worker that holds something. */
export interface CacheClear {
  worker_id: number | null
}
/**
 * What one model used in a task, over every run including retries (biggest first). With split, input is the prompt that
 * was not cached. Without it (a run from an older worker or stored before) input is the whole prompt and the cache
 * columns are 0: the split was not recorded. reasoning is a part of output. model is '' when the run did not say.
 */
export interface ModelTokens {
  model: string
  split: boolean
  input: number
  cache_read: number
  cache_write: number
  output: number
  reasoning: number
  cost_usd: number
}
/** The kinds of the disk of a whole worker (GET /api/workers/{id}/storage), in the order a page shows them. */
export type StorageKind = 'mirrors' | 'steps' | 'logs' | 'containers' | 'images' | 'build_cache'
/** One kind of the disk of a worker. count 0 = measured and empty; a kind that could not be measured is absent. */
export interface StorageItem {
  kind: StorageKind
  bytes: number
  count: number
  pending: boolean
}
/** GET /api/workers/{id}/storage and the answer of POST .../storage/clear. docker_measured false = Docker was not measured. */
export interface WorkerStorage {
  items: StorageItem[]
  bytes: number
  online: boolean
  update_required: boolean
  docker_measured: boolean
  reported_at: Timestamp | null
}
/** POST /api/workers/{id}/storage/clear */
export interface StorageClear {
  kinds: StorageKind[]
}
export interface ActionStart {
  repository_id: number
  /** null = any free worker */
  worker_id: number | null
  profile: string
  model: string
  effort: Effort | ''
  notes: string
}
export interface PromptPreviewRequest {
  /** 0 = no project */
  project_id: number
  pipeline: Spec
  /** the step whose prompt is wanted; it must run an agent */
  step_id: string
  /** the step's component as it is in an open editor, not saved; null = the saved one */
  draft: AgentInput | null
}
export type PromptSource = 'rules' | 'task' | 'memory' | 'skills' | 'step' | 'role' | 'farm'
export interface PromptPart {
  source: PromptSource
  title: string
  text: string
  /** where it can be edited; '' = nowhere */
  link: string
  /** written by the farm, with no place to edit it */
  fixed: boolean
}
/** The parts' texts joined without anything between them are the prompt. */
export interface PromptPreview {
  parts: PromptPart[]
  bytes: number
  /** what the step runs on; '' for a program without models */
  model: string
  effort: Effort | ''
}

// ---- round 3: shared texts and farm files ----
/** A piece of a shared text the program needs, with the reason. */
export interface TextToken {
  text: string
  why: string
}
export interface SharedText {
  key: string
  /** heading of the list */
  group: string
  title: string
  /** printed after "Used in:" */
  when: string
  /** the user's text, else the built-in one */
  body: string
  default: string
  changed: boolean
  required: TextToken[]
  /** what the user's text lacks: the farm then uses the built-in text */
  missing: TextToken[]
}
export interface SharedTextInput {
  body: string
}
export interface FarmFilesSource {
  kind: 'zip' | 'repository'
  /** "owner/name"; '' for a ZIP */
  name: string
  branch: string
  commit: string
  folder: string
}
export interface FarmFile {
  path: string
  body: string
}
export type FarmItemKind = 'pipeline' | 'agent' | 'text'
/** what applying does to the farm. remove: for a built-in agent and a text it means "back to the built-in one" */
export type FarmItemAction = 'add' | 'change' | 'remove' | 'same'
export interface FarmItemWarning {
  code: string
  message: string
}
export interface FarmItem {
  /** "<kind>:<name>" */
  id: string
  kind: FarmItemKind
  name: string
  action: FarmItemAction
  /** the path in the files; '' for a removal */
  file: string
  /** the whole texts; '' when there is none */
  current: string
  next: string
  /** what grows: rights, scripts, secrets, pushing without approval */
  warnings: FarmItemWarning[]
  /** why it cannot be applied; '' = it can */
  blocked: string
}
/** With errors nothing can be applied and items is []. files and state go back in FarmFilesApply: the server keeps nothing. */
export interface FarmFilesPlan {
  source: FarmFilesSource
  errors: FileError[]
  notes: { file: string; message: string }[]
  items: FarmItem[]
  files: FarmFile[]
  state: string
}
export interface FarmFilesRepository {
  git_account_id: number
  url: string
  branch: string
  folder: string
}
export interface FarmFilesApply {
  files: FarmFile[]
  /** ids of the chosen items */
  select: string[]
  state: string
}
export interface FarmFilesApplied {
  applied: number
}

/** Limits the forms check before they send (the server checks again). */
export const LIMITS = {
  fact: 1000,
  agentInstructions: 16 << 10,
  agentDescription: 300,
  agentTitle: 60,
  actionNotes: 4000,
  memoryPage: 20,
  /** one line */
  pipelineDescription: 200,
  pipelineName: 60,
  pipelineSteps: 40,
  slots: 64,
  /** a shared text, in bytes */
  sharedText: 16 << 10,
  /** a ZIP with farm files, in bytes */
  farmFilesZip: 2 << 20,
} as const
/** The tools a helper may be limited to. */
export const HELPER_TOOLS = ['Read', 'Grep', 'Glob', 'WebFetch', 'WebSearch', 'Bash', 'Edit', 'Write'] as const
/** Every part a component may receive, in the order the server keeps them. */
export const RECEIVE_KEYS: readonly ReceiveKey[] = ['rules', 'memory', 'plan', 'reports', 'diff', 'checks']
/** The names of the built-in components: nothing else may have one of them. */
export const COMPONENT_NAMES = ['planner', 'coder', 'reviewer', 'tester', 'analyst'] as const
/** Names no agent may have, because pages use them (/agents/new, /agents/texts). */
export const RESERVED_AGENT_NAMES = ['new', 'texts'] as const

// ---- LLM nodes: a machine that only serves a local model (not a worker) ----
export type LlmStatus = 'online' | 'offline'
/** '' = no report yet */
export type LlmHost = '' | 'ok' | 'not_running' | 'unexpected' | 'needs_key'
/** the kind of model server on the machine; '' = no report yet */
export type LlmHostKind = '' | 'strata' | 'ollama' | 'openai'
/** What the server on the machine can do; all false before the first report. A thing it cannot do is not offered. */
export interface LlmCan {
  installed: boolean
  load: boolean
  unload: boolean
  memory: boolean
  /** a load can be given a context length; false for a farm-llm that cannot apply one (an older version) */
  context: boolean
}
export type LlmCommandState = 'pending' | 'running' | 'done' | 'failed'
export interface LlmRef {
  id: number
  name: string
}
export interface LlmLoaded {
  /** the id POST /api/llm-nodes/{id}/load takes */
  model: string
  /** the id on the share's /v1; '' = not said */
  api_model_id: string
  label: string
  status: string
  context: number | null
  /** ready `farm-node setup ...` line for a local profile on exactly this model; '' = none (share off, no id, or an id that is not a safe shell word) */
  local_command: string
}
export interface LlmInstalled {
  model: string
  name: string
  /** only a ready model can be loaded */
  ready: boolean
  disk_gb: number | null
}
export interface LlmShare {
  /** base address without /v1; '' = unknown */
  url: string
  state: 'on' | 'off'
}
export interface LlmCommandInfo {
  id: number
  kind: 'load' | 'unload'
  model: string
  /** a load that keeps the loaded models */
  keep: boolean
  state: LlmCommandState
  /** the machine's own text, shown as is; '' = none */
  message: string
  created_at: Timestamp
  finished_at: Timestamp | null
}
/** The memory numbers, loaded, installed and share are the last report; null = not said, never zero. */
export interface LlmNode {
  id: number
  name: string
  status: LlmStatus
  status_text: string
  last_seen_at: Timestamp | null
  os: string
  arch: string
  version: string
  /** '' = no report yet */
  host: LlmHost
  host_kind: LlmHostKind
  can: LlmCan
  vram_used_gb: number | null
  vram_total_gb: number | null
  ram_used_gb: number | null
  ram_total_gb: number | null
  loaded: LlmLoaded[]
  installed: LlmInstalled[]
  share: LlmShare
  /** `farm-node setup ... --local-model auto` for a worker machine; '' unless the share is on, has an address and exactly one model is loaded */
  local_command: string
  command: LlmCommandInfo | null
  /** one list: loaded, installed and ready, and the names added by hand; pipelines may use every one */
  models: LlmModelEntry[]
  /** the task whose pipeline has the machine now; null = free */
  held_by: LlmHeldBy | null
  /** the tasks that wait for the machine, in queue order; never null */
  waiting: LlmWaiting[]
}
export interface LlmWaiting {
  task_id: number
  title: string
}
/** loaded: a ready loaded entry; installed: installed and ready; missing: strata/ollama has neither; unchecked: openai, not in /v1/models */
export type LlmModelState = 'loaded' | 'installed' | 'missing' | 'unchecked'
export interface LlmModelEntry {
  model: string
  state: LlmModelState
  /** the context length (tokens) pipelines ask for when the farm loads this model here; null = the server's choice */
  context: number | null
  /** the reasoning levels this model takes on this machine, as the machine reports them; [] = none known (nothing is offered) */
  efforts: Effort[]
  /** added by hand on the machine's page (it can be removed there); the machine's own models are not */
  saved: boolean
  /** size on disk as the model server says it; null = not known. It can be wrong */
  disk_gb: number | null
  /** a worker can be given this model now */
  install: boolean
  /** when install is false: why, in a few words */
  install_note: string
}
export interface LlmHeldBy {
  task_id: number
  title: string
  since: Timestamp
}
/** PUT /api/llm-nodes/{id}/models: the whole list; 200 LlmNode, 400 invalid with fields.models */
export interface LlmModelsInput {
  models: string[]
}
/** PUT /api/llm-nodes/{id}/model-context: context null = the server's choice; 200 LlmNode, 400 invalid with fields.context (1024 to 1048576) or fields.model */
export interface LlmModelContextInput {
  model: string
  context: number | null
}
export interface LlmNodePatch {
  name: string
}
export interface LlmTokenCreated {
  id: number
  /** shown once */
  token: string
  expires_at: Timestamp
  /** the PowerShell line for Windows */
  command: string
  /** the shell line for Linux and macOS */
  command_sh: string
}
export interface LlmTokenStatus {
  status: 'waiting' | 'used' | 'expired'
  node: LlmRef | null
}
export interface LlmLoadRequest {
  model: string
  /** true: load alongside the loaded models; false: replace them */
  keep: boolean
  /** the context length in tokens for this load only (nothing is saved); 0 = the server's choice. 400 invalid with fields.context */
  context: number
}
export interface LlmUnloadRequest {
  model: string
}

// Services (protocol revision 9).
export type ServiceType = 'external' | 'started'
export interface ServiceField {
  /** the label the user sees */
  key: string
  /** the variable the step gets */
  env: string
  secret: boolean
  /** always '' for a secret in answers; '' on a secret in a request keeps the saved value of the same key */
  value: string
  /** a value is saved (ignored in requests) */
  has_value: boolean
}
export interface Service {
  id: number
  name: string
  type: ServiceType
  /** external: postgres, mysql, redis, http, ssh, other; started: the preset id or 'compose' */
  kind: string
  note: string
  fields: ServiceField[]
  compose: string
  /** projects that switched a worker's service on; empty for a project's own */
  used_by: ProjectRef[]
  updated_at: Timestamp
}
/** POST create, PUT replace. type cannot change after creation. 400 invalid with fields */
export interface ServiceInput {
  name: string
  type: ServiceType
  kind: string
  note: string
  fields: ServiceField[]
  compose: string
}
export interface WorkerServiceChoice {
  name: string
  type: ServiceType
  kind: string
  note: string
  workers: WorkerRef[]
  on: boolean
}
/** GET /api/projects/{id}/services */
export interface ProjectServices {
  own: Service[]
  from_workers: WorkerServiceChoice[]
  /** why a step would wait (a name clash, a switched-on name a worker lacks) */
  problems: string[]
}
/** PUT /api/projects/{id}/worker-services */
export interface WorkerServiceNames {
  names: string[]
}
/** GET /api/service-presets (a bare array) */
export interface ServicePreset {
  id: string
  title: string
  name: string
  compose: string
}
