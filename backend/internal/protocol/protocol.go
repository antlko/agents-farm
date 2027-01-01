// Package protocol holds the worker protocol (spec section 6.6): DTOs,
// codes and container paths shared by the server (internal/nodeapi) and the
// worker (internal/node). It is frozen after contract A.
//
// Conventions: JSON is snake_case, every field is always present (no
// omitempty) and "unused" objects are explicit nulls (pointers). Slices are
// never nil when marshalled: use Ensure* helpers or make([]T, 0).
package protocol

// Version is the worker protocol version sent in X-Farm-Protocol.
const Version = 1

// Revision is the additive revision of protocol 1. A worker sends it as
// HelloRequest.Revision. Revision 2 is round 1, revision 3 is round 2 (tests
// with a prompt, project functions, suggestions, the browser), revision 4 is
// round 3 (the file rights of a component, helper files written by the server),
// revision 5 is the model machine (Assignment.Local), revision 6 the reasoning
// effort of a step on a model machine (AssignmentLocal.Effort), revision 7 the
// instructions the farm gives a worker through the heartbeat (add or remove a local
// model profile). Revision 8 is the worker cache: the worker reports what it keeps
// for each repository and kept step folders, and the farm can ask it to clear them.
// Revision 9 is services: the assignment carries plain environment values and a list
// of containers the worker starts next to the step. Revision 10: those containers may take
// project secrets (${NAME} in their environment); the names travel in
// Assignment.ServiceSecrets. Revision 11: the worker uses Assignment.Effort for a step on
// one of its own local profiles. Revision 12: a step that keeps its changes sends them also
// when it ends in an error or is canceled (PUT patch is accepted for a canceled run), so a
// retry goes on from them. Revision 13: the disk of the whole worker: the cache report
// lists what each kind of thing takes (CacheReport.Storage) and the farm can ask to clear
// a kind on the whole worker (CacheClear.Kind). The same revision adds
// HeartbeatRequest.RAMCacheMB (the file cache inside the free memory) and Usage.Models
// (the tokens of a run by model and by kind).
const Revision = 13

// RevisionStorage is the revision from which a worker reports CacheReport.Storage and
// understands CacheClear.Kind. An older worker would take such a clear for an empty one
// and call it done, so the farm never sends it one.
const RevisionStorage = 13

// RevisionCancelPatch is the revision from which a worker uploads the changes of a step
// that was canceled or ended in an error. An older worker sends none.
const RevisionCancelPatch = 12

// RevisionLocalEffort is the revision a worker needs for a step that sets an effort and
// runs on a local profile of the worker: an older worker would run it without one.
const RevisionLocalEffort = 11

// RevisionServices is the revision a worker needs for a step that has services
// (Assignment.Env or Assignment.Services). An older worker would run the step
// without them, so it gets "must be updated".
const RevisionServices = 9

// RevisionServiceSecrets is the revision a worker needs for a step whose services use
// project secrets (Assignment.ServiceSecrets). An older worker would start them with
// the text "${NAME}" instead of the value.
const RevisionServiceSecrets = 10

// RevisionInstall is the revision a worker needs to be given instructions
// (HeartbeatResponse.Instructions). An older worker is shown "Update farm-node".
const RevisionInstall = 7

// RevisionCache is the revision a worker needs to report its cache (HeartbeatRequest.Cache)
// and to be asked to clear it (HeartbeatResponse.CacheClears).
const RevisionCache = 8

// RevisionMachine is the revision a worker needs for a step that runs on a model
// machine (the assignment has Local). An older worker gets "must be updated".
const RevisionMachine = 5

// RevisionMachineEffort is the revision a worker needs for a step on a model
// machine that sets an effort: an older worker would run it without one.
const RevisionMachineEffort = 6

// RevisionTesters is the revision a worker needs for a check with a prompt and
// for a project function. It is a constant of its own: the newest revision must
// not take these steps away from the workers that already run them.
const RevisionTesters = 3

// MinRevision is the oldest revision the server still gives steps to. The
// server gives no new steps to a worker below it, but still accepts its
// heartbeats, logs, patches and results. A worker between MinRevision and
// Revision keeps working, except for steps that need a newer one
// (dispatch.minRevision decides which).
const MinRevision = 2

// HTTP headers and token prefixes.
const (
	HeaderProtocol = "X-Farm-Protocol"
	HeaderLogSize  = "X-Log-Size"
	HeaderLogDone  = "X-Log-Complete"
	KeyPrefix      = "fnk_" // node key (bearer)
	TokenPrefix    = "reg_" // one-time registration token
)

// Routes (relative to the server's PUBLIC_URL). Step routes take {id}.
const (
	PathRegister  = "/api/node/register"
	PathHello     = "/api/node/hello"
	PathHeartbeat = "/api/node/heartbeat"
	PathClaim     = "/api/node/claim"
	// Step routes: PathStepPrefix + "{id}" + suffix, always with ?attempt=N.
	PathStepPrefix  = "/api/steps/"
	SuffixStarted   = "/started"
	SuffixSecrets   = "/secrets"
	SuffixPatch     = "/patch"
	SuffixLogs      = "/logs"
	SuffixResult    = "/result"
	SuffixArtifacts = "/artifacts" // PUT {id}/artifacts/{name}?attempt=N, raw body, 204
	PathInstall     = "/install.sh"
	PathDownloads   = "/dl/"
	PathSHA256Sums  = "/dl/SHA256SUMS"
	MaxPatchBytes   = 20 << 20
	MaxReportBytes  = 32 << 10
	// Screenshots an agent step may upload (the server enforces these too).
	MaxArtifacts      = 10
	MaxArtifactBytes  = 5 << 20
	MaxArtifactsTotal = 20 << 20
	MaxLogChunk       = 256 << 10
	// Suggestions (round 2, revision 3). The worker cuts to these and the
	// server checks them again.
	MaxFactsPerTask       = 3
	MaxFactBytes          = 1000
	MaxFactsFileBytes     = 16 << 10
	MaxProposals          = 40
	MaxProposalsFileBytes = 256 << 10
	MaxProposalsTotal     = 768 << 10
	MaxImportFileBytes    = 64 << 10 // one repository file read by the worker for an import
	// MaxResultBytes is the size limit of the result request body (was 1 MB).
	MaxResultBytes  = 2 << 20
	MaxLogTotal     = 50 << 20
	HeartbeatEveryS = 10
)

// Error codes returned by the node API in ErrorBody.Error.
const (
	ErrInvalid         = "invalid"
	ErrUnauthorized    = "unauthorized"
	ErrNotFound        = "not_found"
	ErrTokenExpired    = "token_expired"
	ErrTokenUsed       = "token_used"
	ErrStaleAttempt    = "stale_attempt"
	ErrOffsetMismatch  = "offset_mismatch"
	ErrUpgradeRequired = "upgrade_required"
	ErrTooLarge        = "too_large"
)

// ErrorBody is the JSON error shape of the node API. NextOffset is set only
// for offset_mismatch. Fields and NextOffset are omitted when empty.
type ErrorBody struct {
	Error      string            `json:"error"`
	Message    string            `json:"message"`
	Fields     map[string]string `json:"fields,omitempty"`
	NextOffset *int64            `json:"next_offset,omitempty"`
}

// Container paths and file names (spec 7.2, 7.3).
const (
	ContainerWorkspace = "/workspace"
	ContainerIn        = "/farm/in"
	ContainerOut       = "/farm/out"
	ContainerHome      = "/farm/home"
	ContainerHarness   = "/farm/harness/agent"
	FilePrompt         = "prompt.md"
	FileAssignment     = "assignment.json"
	FileQuestion       = "question.md"
	FileReport         = "report.md"
	DirArtifacts       = "artifacts" // /farm/out/artifacts
	DirSkills          = "skills"    // /farm/in/skills/<name>/SKILL.md
	FileSkill          = "SKILL.md"
	FileAgents         = "agents.json" // /farm/in/agents.json
	FileReview         = "review.json"
	FileFacts          = "facts.json"     // /farm/out/facts.json: notes the agent suggests for the project memory
	FileProposals      = "proposals.json" // /farm/out/proposals.json: suggestions of a project function
	LabelHome          = "farm.home"
	LabelStep          = "farm.step"
	LabelAttempt       = "farm.attempt"
	LabelService       = "farm.service" // revision 9: set on a service container, value is its name
	// EnvFarmPassword is the variable holding the one-time password of the started
	// services of this attempt (revision 9).
	EnvFarmPassword = "FARM_PASSWORD"
	// BranchPrefix: the node refuses to push any ref not starting with it.
	BranchPrefix = "farm/"
)

// Report sources in ResultRequest.ReportSource.
const (
	ReportFile         = "file"
	ReportFinalMessage = "final_message"
)

// Step outcomes reported in ResultRequest.Outcome.
const (
	OutcomePassed   = "passed"
	OutcomeRejected = "rejected"
	OutcomeError    = "error"
	OutcomeQuestion = "question"
	OutcomeReleased = "released"
)

// Reason codes for ResultRequest.ReasonCode.
const (
	ReasonSetupFailed     = "setup_failed"
	ReasonTimeout         = "timeout"
	ReasonHarnessFailed   = "harness_failed"
	ReasonNoVerdict       = "no_verdict"
	ReasonCloneFailed     = "clone_failed"
	ReasonPatchFailed     = "patch_failed"
	ReasonPushFailed      = "push_failed"
	ReasonOutOfMemory     = "out_of_memory"
	ReasonStoppedOnWorker = "stopped_on_worker"
	ReasonContainerGone   = "container_gone"
	ReasonUsageLimit      = "usage_limit"
	ReasonSignInRequired  = "sign_in_required"
	ReasonModelMissing    = "model_missing" // a release: the local server does not list the model
	ReasonDraining        = "draining"
	// ReasonServiceFailed: a service container did not start or did not become ready
	// (revision 9).
	ReasonServiceFailed = "service_failed"
)

// ReasonCodes lists every valid reason code (for validation).
var ReasonCodes = []string{
	ReasonSetupFailed, ReasonTimeout, ReasonHarnessFailed, ReasonNoVerdict,
	ReasonCloneFailed, ReasonPatchFailed, ReasonPushFailed, ReasonOutOfMemory,
	ReasonStoppedOnWorker, ReasonContainerGone, ReasonUsageLimit,
	ReasonSignInRequired, ReasonModelMissing, ReasonDraining, ReasonServiceFailed,
}

// Outcomes lists every valid outcome.
var Outcomes = []string{OutcomePassed, OutcomeRejected, OutcomeError, OutcomeQuestion, OutcomeReleased}

// Node states (heartbeat.state).
const (
	StateReady    = "ready"
	StatePaused   = "paused"
	StateDraining = "draining"
)

// Step phases reported by the node. PhaseOpenPR is server-only (spec 5.1).
const (
	PhasePrepare = "prepare"
	PhaseAgent   = "agent"
	PhaseCheck   = "check"
	PhaseUpload  = "upload"
	PhaseOpenPR  = "open_pr"
)

// Claim idle reasons.
const (
	IdleNoWork         = "no_work"
	IdlePaused         = "paused"
	IdleNeedsAttention = "needs_attention"
	IdleReserved       = "reserved"
	IdleNoMatch        = "no_match"
)

// Stop reasons in HeartbeatResponse.
const (
	StopCanceled = "canceled"
	StopStale    = "stale"
)

// Capabilities a worker may advertise (and a step may need).
const (
	CapDocker     = "docker"
	CapLocalRepos = "local_repos"
	CapBrowser    = "browser" // revision 3: the browser image is built; a step with needs: [browser] uses it
)

// Profile auth and status values.
const (
	AuthAPIKey       = "api_key"
	AuthSubscription = "subscription"
	AuthNone         = "none"

	ProfileReady          = "ready"
	ProfileSignInRequired = "sign_in_required"
	ProfileLimitReached   = "limit_reached"
	// ProfileUnreachable: a local model server did not answer the worker's probe. The
	// worker gets no steps for the profile until it answers again.
	ProfileUnreachable = "unreachable"
	// ProfileModelMissing: the local model server answers and lists its models, but
	// not the model of the profile (a pinned one), or no model at all (auto). The
	// worker gets no steps for the profile until the model is loaded again.
	ProfileModelMissing = "model_missing"
)

// Harness names.
const (
	HarnessClaude = "claude"
	HarnessCodex  = "codex"
	// HarnessOpenCode runs steps on a model served on a URL; it needs an endpoint.
	HarnessOpenCode = "opencode"
	HarnessScript   = "script"
)

// Review verdicts.
const (
	VerdictOK      = "ok"
	VerdictChanges = "changes"
)

// Problem codes in the shared catalogue (daemon problems, doctor lines and
// dashboard alerts). The server treats unknown codes generically, so a node
// may send any other lowercase_snake code with its own message and fix.
const (
	ProblemDockerDown         = "docker_down"
	ProblemRunnerImageMissing = "runner_image_missing"
	ProblemLowDisk            = "low_disk"
	ProblemGitMissing         = "git_missing"
	ProblemDockerMemoryLow    = "docker_memory_low"
	ProblemRunningAsRoot      = "running_as_root"
	ProblemSignInRequired     = "sign_in_required"
	ProblemLimitReached       = "limit_reached"
	ProblemKeyRejected        = "key_rejected"
	// ProblemBrowserMissing: the worker is set up for the browser but its
	// image does not exist (revision 3). It does not block other steps.
	ProblemBrowserMissing = "browser_missing"
)

// Suggestion kinds (Proposal.Kind). A normal task may only suggest ProposalFact.
const (
	ProposalFact        = "fact"
	ProposalRules       = "rules"
	ProposalRepoRules   = "repo_rules"
	ProposalSkill       = "skill"
	ProposalAgent       = "agent"
	ProposalSetupScript = "setup_script"
)

// ProposalKinds lists every valid Proposal.Kind.
var ProposalKinds = []string{ProposalFact, ProposalRules, ProposalRepoRules, ProposalSkill, ProposalAgent, ProposalSetupScript}

// Assignment.Proposals values: which suggestions file the worker reads.
const (
	ProposalsNone    = ""
	ProposalsFacts   = "facts"
	ProposalsProject = "project"
)

// Assignment.Workspace values: what the step may do with the files. "" comes
// from an old server and means "decide by the step type".
const (
	WorkspaceRead    = "read"    // read-only; no setup script, no patch
	WorkspaceScratch = "scratch" // writable, nothing is kept: no patch
	WorkspaceKeep    = "keep"    // the changes are the result of the step
)

// MaxHelperFilesBytes is the most text Assignment.HelperFiles holds together.
const MaxHelperFilesBytes = 1 << 20

// Needs values with a meaning to the worker (Assignment.Needs).
const NeedBrowser = "browser"

// ProblemDef is a catalogue entry: default message, fix and whether it blocks.
type ProblemDef struct {
	Message  string
	Fix      string
	Blocking bool
}

// ProblemCatalog is the single source for problem text. Message and Fix may
// contain no placeholders; nodes add detail by overriding Problem.Message.
var ProblemCatalog = map[string]ProblemDef{
	ProblemDockerDown:         {"Docker is not running", "Start Docker Desktop, then run: farm-node doctor", true},
	ProblemRunnerImageMissing: {"The runner image is not built", "Run: farm-node setup", true},
	ProblemLowDisk:            {"Low disk space", "Run: farm-node clean", true},
	ProblemGitMissing:         {"git is not installed", "Install git, then run: farm-node doctor", true},
	ProblemDockerMemoryLow:    {"Docker has too little memory for the configured slots", "Give Docker more memory, or lower the slots on the worker's page in the dashboard", false},
	ProblemRunningAsRoot:      {"farm-node refuses to run as root", "Run it as a normal user", true},
	ProblemSignInRequired:     {"An agent needs signing in", "Run: farm-node login <agent>", false},
	ProblemLimitReached:       {"An agent hit its usage limit", "It resumes by itself after the reset time", false},
	ProblemKeyRejected:        {"The server rejected this worker's key", "Reconnect with a new token: farm-node setup --server URL --token reg_...", true},
	ProblemBrowserMissing:     {"The browser image is not built. Steps that need a browser go to other workers.", "Run: farm-node setup", false},
}
