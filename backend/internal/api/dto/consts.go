package dto

// Task statuses (spec section 5).
const (
	TaskQueued     = "queued"
	TaskRunning    = "running"
	TaskNeedsHuman = "needs_human"
	TaskCompleted  = "completed"
	TaskFailed     = "failed"
	TaskCanceled   = "canceled"
)

// Step statuses.
const (
	StepPending  = "pending"
	StepQueued   = "queued"
	StepRunning  = "running"
	StepPassed   = "passed"
	StepRejected = "rejected"
	StepError    = "error"
	StepLost     = "lost"
	StepSkipped  = "skipped" // held no slot, never claimed, not a failure (round 1)
)

// Task human_reason values (set while status is needs_human).
const (
	HumanApproval   = "approval"
	HumanQuestion   = "question"
	HumanWorkerLost = "worker_lost"
)

// Task failure codes (set while status is failed). Others are the node's
// reason codes (protocol.Reason*).
const (
	FailNoChanges  = "no_changes"
	FailRoundLimit = "round_limit"
	FailTimeLimit  = "time_limit"
	// Round 1. blocked: the agent could not continue and asked a question it
	// was not allowed to ask. no_plan: the plan step wrote no plan.
	// skill_missing: a skill of the step was deleted from the project.
	FailBlocked      = "blocked"
	FailNoPlan       = "no_plan"
	FailSkillMissing = "skill_missing"
	// Round 3. component_missing: the agent of the step was deleted or works as
	// something else now. no_report: an agent whose result is a text wrote none.
	FailComponentMissing = "component_missing"
	FailNoReport         = "no_report"
)

// TaskRow.segments values.
const (
	SegPassed  = "passed"
	SegRunning = "running"
	SegWaiting = "waiting"
	SegFailed  = "failed"
	SegPending = "pending"
	SegSkipped = "skipped"
)

// TaskDetail.actions values: the UI shows exactly these.
const (
	ActionApprove        = "approve"
	ActionUndoApprove    = "undo_approve"
	ActionSendBack       = "send_back"
	ActionAnswer         = "answer"
	ActionRetry          = "retry"
	ActionWaitForWorker  = "wait_for_worker"
	ActionRetryElsewhere = "retry_elsewhere"
	ActionCancel         = "cancel"
)

// POST .../worker-lost actions.
const (
	WorkerLostWait  = "wait"
	WorkerLostRetry = "retry"
)

// Session states, preview states, worker-token states.
const (
	SessionSetup     = "setup"
	SessionSignedOut = "signed_out"
	SessionSignedIn  = "signed_in"

	PreviewStartsNow = "starts_now"
	PreviewWillQueue = "will_queue"
	PreviewBlocked   = "blocked"

	TokenWaiting = "waiting"
	TokenUsed    = "used"
	TokenExpired = "expired"
)

// Worker statuses (spec 6.4) and who paused it.
const (
	WorkerWorking        = "working"
	WorkerIdle           = "idle"
	WorkerPaused         = "paused"
	WorkerNeedsAttention = "needs_attention"
	WorkerOffline        = "offline"

	PausedByDashboard = "dashboard"
	PausedByMachine   = "machine"
)

// Alert severities, repository providers, diff file statuses.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"

	ProviderGitHub = "github"
	ProviderGitLab = "gitlab"
	ProviderGit    = "git"
	ProviderLocal  = "local"

	FileAdded    = "added"
	FileModified = "modified"
	FileDeleted  = "deleted"
	FileRenamed  = "renamed"
)

// SSE event names (GET /api/events).
const (
	EventTask     = "task"
	EventWorker   = "worker"
	EventProject  = "project"
	EventPipeline = "pipeline"
	EventLog      = "log"
)

// Sort values and limits.
const (
	SortNewest          = "newest"
	SortOldest          = "oldest"
	DefaultTaskPageSize = 8
	MaxDiffBytesPerFile = 500 << 10
	TitleMaxLen         = 80
	LoginPerMinute      = 10
	MinPasswordLen      = 10
	MinSecretLen        = 4
	SessionCookie       = "farm_session"
	DefaultProjectColor = "#4C66F0"
	DefaultMaxTasks     = 3
	DefaultTimeLimitS   = 28800     // 8 hours
	MaxTimeLimitS       = 72 * 3600 // 72 hours: the highest limit of a project or a task
	MinTimeLimitS       = 60
	DefaultOnNodeLost   = "ask"
)

// Eligibility codes (spec 5.2): dispatcher, preview and "why queued" text.
const (
	EligOK                = "ok"
	EligOffline           = "offline"
	EligPaused            = "paused"
	EligNotAllowed        = "not_allowed"
	EligNotSelected       = "not_selected"
	EligMissingCapability = "missing_capability"
	EligNoProfile         = "no_profile"
	EligSignInRequired    = "sign_in_required"
	EligLimitReached      = "limit_reached"
	EligUnreachable       = "unreachable"
	EligModelMissing      = "model_missing"
	EligTooSmall          = "too_small"
	EligNeedsAttention    = "needs_attention"
	EligBusy              = "busy"
	EligReserved          = "reserved"
	EligProjectLimit      = "project_limit"
	EligProfileBusy       = "profile_busy"
	// EligUpdateRequired: the worker runs an older farm-node (protocol
	// revision < 2). It gets no new steps; its claim returns needs_attention.
	EligUpdateRequired = "update_required"
	// Model machine steps. They
	// come from a pure MachineCode after the worker checks. A step's worker pin
	// that is not this worker is EligNotSelected, explained "This step runs on W".
	EligMachineOffline = "machine_offline" // "<m> is offline"
	EligMachineBusy    = "machine_busy"    // "<m> is in use by task #N"
	EligModelLoading   = "model_loading"   // "Loading X on <m>"
	// EligMissingService: a service the project needs is not on this worker (revision 9).
	EligMissingService   = "missing_service"
	EligModelUnavailable = "model_unavailable" // not installed / not in the list / cannot switch / sharing is off / needs a key
)

// Alert codes the server composes itself (node problems keep their own codes).
const (
	AlertWorkerUpdateRequired = "worker_update_required"
	// AlertTextOutdated: a shared text the user changed lacks something this
	// version of the farm needs, so the built-in text is used (round 3).
	AlertTextOutdated = "text_outdated"
)

// HeaderTruncated is set to "true" on GET /api/git-accounts/{id}/repositories
// when the list was cut at MaxGitRepos.
const HeaderTruncated = "X-Farm-Truncated"

// Limits added in round 1.
const (
	MaxSkillBytes       = 64 << 10 // one skill text
	MaxSkillsPerProject = 50
	SkillDescriptionMax = 200
	MinWorkerSlots      = 1
	MaxWorkerSlots      = 64
	MaxGitRepos         = 1000 // the repository list of a git account stops here
	MaxAnswerQuestions  = 10   // questions.Parse keeps the first 10
	QuestionTitleMax    = 80
	ReportTitleMax      = 70
)

// API error codes (ErrorBody.Error).
const (
	ErrInvalid           = "invalid"
	ErrUnauthorized      = "unauthorized"
	ErrNotFound          = "not_found"
	ErrTooLarge          = "too_large"
	ErrUpgradeRequired   = "upgrade_required"
	ErrRateLimited       = "rate_limited"
	ErrWrongState        = "wrong_state"
	ErrDiffChanged       = "diff_changed"
	ErrHasActiveTasks    = "has_active_tasks"
	ErrVersionConflict   = "version_conflict"
	ErrStaleAttempt      = "stale_attempt"
	ErrSetupDone         = "setup_done"          // 409: an admin already exists
	ErrDefaultPipeline   = "default_pipeline"    // 409: a project's default cannot be deleted
	ErrBadOrigin         = "bad_origin"          // 403: Origin header differs from PUBLIC_URL
	ErrInvalidCredential = "invalid_credentials" // 401 on login
	ErrBadSetupCode      = "bad_setup_code"      // 400 on setup
	ErrGitAccountInUse   = "git_account_in_use"  // 409: DELETE /api/git-accounts/{id}, message names the projects
)

// Round 2: error codes.
const (
	ErrInUse          = "in_use"          // 409: DELETE of a farm agent a saved pipeline uses; the message names the pipelines
	ErrAlreadyDecided = "already_decided" // 409: a suggestion was approved or rejected already
	ErrCannotEdit     = "cannot_edit"     // 422: POST /api/pipelines/edit cannot change this YAML
	ErrAlreadyRunning = "already_running" // 409: a project function is already active ("Set up project is already running: task #40.")
)

// Round 3: error codes.
const ErrFarmChanged = "farm_changed" // 409: POST /api/farm-files/apply, the farm changed after the comparison

// FarmFilesSource.kind values.
const (
	FarmFilesZIP        = "zip"
	FarmFilesRepoSource = "repository"
)

// Limits of the farm files routes.
const (
	MaxFarmFilesZIP   = 2 << 20  // body of POST /api/farm-files/check
	MaxFarmFilesApply = 12 << 20 // body of POST /api/farm-files/apply
)

// PromptPart.source values.
const (
	PromptSourceRules  = "rules"
	PromptSourceTask   = "task"
	PromptSourceMemory = "memory"
	PromptSourceSkills = "skills"
	PromptSourceStep   = "step"
	PromptSourceRole   = "role"
	PromptSourceFarm   = "farm"
)

// Proposal.status values.
const (
	ProposalProposed = "proposed"
	ProposalApproved = "approved"
	ProposalRejected = "rejected"
)

// Agent.kind and Agent.source values.
const (
	AgentComponent = "component"
	AgentHelper    = "helper"
	AgentBuiltin   = "builtin"
	AgentFarm      = "farm"
	AgentProject   = "project"
)

// Limits added in round 2.
const (
	MaxFactChars   = 1000 // one fact
	MemoryPageSize = 20   // facts and finished tasks on the Memory tab, per page
	MaxActionNotes = 4000 // "Anything to add?" of a project function
)
