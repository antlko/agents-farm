package protocol

// RegisterRequest is POST /api/node/register (one-time token, no bearer).
type RegisterRequest struct {
	Token       string `json:"token"`
	Name        string `json:"name"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	NodeVersion string `json:"node_version"`
}

// RegisterResponse is the 201 body.
type RegisterResponse struct {
	WorkerID int64  `json:"worker_id"`
	Name     string `json:"name"`
	NodeKey  string `json:"node_key"`
}

// Profile is one agent profile in the hello.
type Profile struct {
	Name          string `json:"name"`
	Harness       string `json:"harness"`
	Model         string `json:"model"`
	Version       string `json:"version"`
	Auth          string `json:"auth"`
	Status        string `json:"status"`
	AvailableInS  *int   `json:"available_in_s"`
	MaxConcurrent int    `json:"max_concurrent"`
	// Limits is what this worker's own runs showed about the usage limits of the
	// sign-in (nil: nothing known). Additive: an old server ignores it.
	Limits *ProfileLimits `json:"limits,omitempty"`
	// Local says the profile runs on a model served on a URL (an endpoint in the
	// worker's config), not on a subscription or an API key. The URL and its key
	// stay on the worker. Additive: an old server ignores it.
	Local bool `json:"local,omitempty"`
}

// Limit window kinds and statuses (ProfileLimits).
const (
	LimitSession     = "session"      // the short window (Claude: five hours)
	LimitWeekly      = "weekly"       // all models, one week
	LimitWeeklyModel = "weekly_model" // one model family, one week; Label names it
	LimitOther       = "other"        // anything else; Label says what
	LimitOK          = "ok"
	LimitWarning     = "warning"
	LimitRejected    = "rejected"
)

// LimitWindow is one usage window. Percent is 0..100, nil when the agent did not
// say; Status is "ok", "warning", "rejected" or "" (unknown); ResetsInS is the
// offset from the moment of the hello (like AvailableInS: no clocks compared).
type LimitWindow struct {
	Kind      string   `json:"kind"`
	Label     string   `json:"label"`
	Percent   *float64 `json:"percent"`
	Status    string   `json:"status"`
	ResetsInS *int     `json:"resets_in_s"`
}

// ExtraUsage is the paid usage credit of the sign-in (Claude: monthly cap, in
// minor units such as cents). Nil values are unknown.
type ExtraUsage struct {
	InUse      bool   `json:"in_use"`
	UsedCents  *int64 `json:"used_cents"`
	LimitCents *int64 `json:"limit_cents"`
	Currency   string `json:"currency"`
}

// ProfileLimits is the newest limit data of a profile. AgeS is how long before
// the hello the newest value was seen.
type ProfileLimits struct {
	AgeS    int           `json:"age_s"`
	Windows []LimitWindow `json:"windows"`
	Extra   *ExtraUsage   `json:"extra,omitempty"`
}

// HelloRequest is POST /api/node/hello.
type HelloRequest struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	NodeVersion string `json:"node_version"`
	Cores       int    `json:"cores"`
	RAMTotalMB  int    `json:"ram_total_mb"`
	// Slots is the value in the worker's own config (0 = not set, "auto").
	// With Revision >= 2 the farm decides the number; this is only the
	// starting value for a worker the farm has not seen set yet.
	Slots        int       `json:"slots"`
	Capabilities []string  `json:"capabilities"`
	Profiles     []Profile `json:"profiles"`
	// Revision is protocol.Revision of the worker (missing = 0 = old worker).
	Revision int `json:"revision"`
	// DockerCPUs and DockerMemoryMB are what Docker can give containers
	// (0 = unknown). The dashboard uses them to suggest a slot count.
	DockerCPUs     int `json:"docker_cpus"`
	DockerMemoryMB int `json:"docker_memory_mb"`
}

// HelloResponse carries farm-wide settings back to the node.
type HelloResponse struct {
	WorkerID       int64  `json:"worker_id"`
	Name           string `json:"name"`
	SlotCPUs       int    `json:"slot_cpus"`
	SlotMemoryMB   int    `json:"slot_memory_mb"`
	HeartbeatS     int    `json:"heartbeat_s"`
	ClaimIntervalS int    `json:"claim_interval_s"`
	LeaseS         int    `json:"lease_s"`
	// Slots is the number of slots to use (0 or missing from an old server:
	// use the local value).
	Slots int `json:"slots"`
}

// Problem is a node-reported problem (the server adds `since`).
type Problem struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
	Blocking bool   `json:"blocking"`
}

// RunningStep is one step a node says it is running.
type RunningStep struct {
	StepID   int64  `json:"step_id"`
	Attempt  int    `json:"attempt"`
	Phase    string `json:"phase"`
	Slots    int    `json:"slots"`
	RunningS int    `json:"running_s"`
	IdleS    int    `json:"idle_s"`
}

// HeartbeatRequest is POST /api/node/heartbeat (every 10 s).
type HeartbeatRequest struct {
	State     string `json:"state"`
	UptimeS   int    `json:"uptime_s"`
	RAMFreeMB int    `json:"ram_free_mb"`
	// RAMCacheMB (revision 13) is the part of RAMFreeMB that is file cache: MemAvailable
	// minus MemFree on Linux, never below 0. Absent when the worker cannot tell (macOS, an
	// older worker); that is not the same as 0, which says there is no cache.
	RAMCacheMB *int          `json:"ram_cache_mb,omitempty"`
	DiskFreeMB int           `json:"disk_free_mb"`
	Steps      []RunningStep `json:"steps"`
	Problems   []Problem     `json:"problems"`
	// InstructionResults report the instructions the worker finished (revision 7).
	// Omitted when empty, so an old server never sees the key.
	InstructionResults []InstructionResult `json:"instruction_results,omitempty"`
	// Cache is what the worker keeps on disk (revision 8). It is sent only now and
	// then, never in every heartbeat; omitted otherwise, so an old server never sees it.
	Cache *CacheReport `json:"cache,omitempty"`
}

// Instruction kinds. A worker accepts only these two, and only for a local
// OpenCode profile: never a cloud profile, a key or a path.
const (
	InstructionAddLocal    = "add_local"    // add or update the local profile Name
	InstructionRemoveLocal = "remove_local" // remove the local profile Name
	// InstructionClearLimit makes the worker forget the usage limit of the profile Name (any
	// profile it has) and try it again: "Try again now" on a task that waits for a limit. It
	// changes no file; endpoint, model and context are empty.
	InstructionClearLimit = "clear_limit"
)

// Instruction results (InstructionResult.State).
const (
	InstructionDone   = "done"
	InstructionFailed = "failed"
)

// Instruction is a request from the farm to change the worker's local models
// (revision 7). Name is the profile name (local-<slug>); Endpoint is the model
// machine's share address without /v1, Model the id on the share and Context the
// window in tokens (0 = the worker's default); all three are empty for a remove.
// The worker repeats nothing it has done: both kinds are safe to apply twice.
type Instruction struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Context  int    `json:"context"`
}

// InstructionResult is what the worker says about an instruction it finished.
// Message is the reason of a failure (shown in the dashboard), "" otherwise.
type InstructionResult struct {
	ID      int64  `json:"id"`
	State   string `json:"state"`
	Message string `json:"message"`
}

// Stop tells the node to kill a step and send no result.
type Stop struct {
	StepID  int64  `json:"step_id"`
	Attempt int    `json:"attempt"`
	Reason  string `json:"reason"`
}

// HeartbeatResponse answers a heartbeat.
type HeartbeatResponse struct {
	Paused bool   `json:"paused"`
	Stop   []Stop `json:"stop"`
	// Slots is the number of slots to use now (0 or missing: keep the last).
	Slots int `json:"slots"`
	// Instructions are the changes the farm asks of this worker (revision 7), every
	// one until its result arrives. Never nil.
	Instructions []Instruction `json:"instructions"`
	// CacheClears are the requests to clear the cache (revision 8), every one until
	// the worker's report names its id in Cleared. Never nil.
	CacheClears []CacheClear `json:"cache_clears"`
}

// ClaimRequest is the (empty) body of POST /api/node/claim.
type ClaimRequest struct{}

// ClaimResponse: exactly one of Assignment / IdleReason is non-null.
// ReservedFor is the task id holding the reservation (idle_reason=reserved).
type ClaimResponse struct {
	Assignment  *Assignment `json:"assignment"`
	IdleReason  *string     `json:"idle_reason"`
	ReservedFor *int64      `json:"reserved_for"`
}

// AssignmentStep identifies the pipeline step.
type AssignmentStep struct {
	Key  string `json:"key"`
	Type string `json:"type"`
	Name string `json:"name"`
}

// Limits are the container limits for the whole step (slot size x Slots).
type Limits struct {
	CPUs     int `json:"cpus"`
	MemoryMB int `json:"memory_mb"`
}

// AssignmentRepo describes the repository to clone.
type AssignmentRepo struct {
	URL             string  `json:"url"`
	BaseBranch      string  `json:"base_branch"`
	BaseSHA         *string `json:"base_sha"`
	NeedsCredential bool    `json:"needs_credential"`
}

// Push is set only for pull_request steps.
type Push struct {
	Branch      string `json:"branch"`
	Message     string `json:"message"`
	AuthorName  string `json:"author_name"`
	AuthorEmail string `json:"author_email"`
}

// SkillFile is one project skill written to /farm/in/skills/<name>/SKILL.md.
type SkillFile struct {
	Name string `json:"name"`
	Body string `json:"body"`
}

// Subagent is a delegate definition for the Claude harness (written to
// /farm/in/agents.json). Model may be empty. Tools is never nil.
type Subagent struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Prompt      string   `json:"prompt"`
	Tools       []string `json:"tools"`
	Model       string   `json:"model"`
	// Effort is "" or a valid effort level (round 2; an old worker ignores it).
	Effort string `json:"effort"`
}

// HelperFile is one file with the step's helpers, written by the worker as it
// is: agents.json for Claude (passed with --agents), or one <name>.toml for each
// helper for Codex. The server decides the format; the worker accepts only these
// names and at most MaxHelperFilesBytes together.
type HelperFile struct {
	Name string `json:"name"`
	Body string `json:"body"`
}

// Assignment is one claimed step. Slots is the concrete slot count held
// (a whole-worker step, stored as -1, is resolved to the worker's total).
type Assignment struct {
	StepID       int64          `json:"step_id"`
	Attempt      int            `json:"attempt"`
	TaskID       int64          `json:"task_id"`
	TaskTitle    string         `json:"task_title"`
	Project      string         `json:"project"`
	Step         AssignmentStep `json:"step"`
	Profile      string         `json:"profile"`
	Slots        int            `json:"slots"`
	Limits       Limits         `json:"limits"`
	TimeoutS     int            `json:"timeout_s"`
	Repo         AssignmentRepo `json:"repo"`
	HasPatch     bool           `json:"has_patch"`
	SetupCommand string         `json:"setup_command"` // the project's setup script (multi-line)
	Run          string         `json:"run"`
	Prompt       string         `json:"prompt"`
	Secrets      []string       `json:"secrets"`
	Push         *Push          `json:"push"`
	// Round 1 (missing in an assignment.json written by an old worker = empty).
	Model     string      `json:"model"`
	Effort    string      `json:"effort"`
	Skills    []SkillFile `json:"skills"`
	Subagents []Subagent  `json:"subagents"`
	// Round 2 (revision 3; missing in an assignment.json written by an old
	// worker = empty).
	// Needs is the step's needs; "browser" selects the browser image.
	Needs []string `json:"needs"`
	// ReadOnly: read-only workspace, no setup script, no patch. It is set for
	// project functions and, since revision 4, for an agent or check step whose
	// Workspace is WorkspaceRead.
	ReadOnly bool `json:"read_only"`
	// Proposals is ProposalsNone, ProposalsFacts (read facts.json) or
	// ProposalsProject (read proposals.json).
	Proposals string `json:"proposals"`
	// Round 3 (revision 4; missing in an assignment.json written by an old worker
	// = empty).
	// Workspace is one of Workspace*, or "" from an old server.
	Workspace string `json:"workspace"`
	// HelperFiles are the step's helpers as files, written as they are. Never
	// nil. When it is empty the worker builds the file from Subagents.
	HelperFiles []HelperFile `json:"helper_files"`
	// Round 4 (revision 5; missing in an older assignment.json = nil).
	// Local is the model the step runs on when it names a model machine: the
	// worker needs no profile, sign-in or command for it. null when unused. Last.
	Local *AssignmentLocal `json:"local"`
	// Round 5 (revision 9; missing in an older assignment.json = nil/empty). Last.
	// Env are non-secret values of existing services, set in the step container. Never nil.
	// Secret names of services go into Secrets, their values come through /secrets.
	Env map[string]string `json:"env"`
	// Services are the containers the worker starts next to the step. Never nil.
	Services []Service `json:"services"`
	// Round 6 (revision 10; missing = empty). Last.
	// ServiceSecrets are names of project secrets that only the services use (${NAME} in
	// their environment). Their values come through /secrets with the ones of Secrets, but the
	// worker expands them into the service containers (and the x-farm-env values) and does
	// not set them as variables of the step. Never nil.
	ServiceSecrets []string `json:"service_secrets"`
}

// Service is one container the worker starts in the step's private network, under
// the network alias Name (revision 9). The worker validates it again (compose.Validate)
// and runs it with docker run. Values travel raw: the worker expands "$$" to "$" and
// "${FARM_PASSWORD}" to the password of the attempt (compose.Expand). Env and FarmEnv
// are never nil; FarmEnv is set in the step container, not in the service.
type Service struct {
	Name       string            `json:"name"`
	Image      string            `json:"image"`
	Env        map[string]string `json:"env"`
	Command    []string          `json:"command"`
	Entrypoint []string          `json:"entrypoint"`
	User       string            `json:"user"`
	Workdir    string            `json:"workdir"`
	Tmpfs      []string          `json:"tmpfs"`
	Health     *ServiceHealth    `json:"health"`
	MemoryMB   int               `json:"memory_mb"`
	DependsOn  []string          `json:"depends_on"`
	FarmEnv    map[string]string `json:"farm_env"`
}

// ServiceHealth is the health check of a service. Test is the Docker form: first
// element "CMD", "CMD-SHELL" or "NONE", then the arguments. Times are in seconds
// (0 = Docker's own value). Disable turns the image's check off.
type ServiceHealth struct {
	Test         []string `json:"test"`
	IntervalS    int      `json:"interval_s"`
	TimeoutS     int      `json:"timeout_s"`
	Retries      int      `json:"retries"`
	StartPeriodS int      `json:"start_period_s"`
	Disable      bool     `json:"disable"`
}

// AssignmentLocal is the model a step runs on, from a model machine's share.
// Endpoint is the share URL without /v1; Model is the id the share serves
// (api_model_id); Context is the loaded entry's context, 0 = the worker's
// default (65536); Harness is the profile the step uses (opencode, claude or
// codex). Effort (revision 6) is "" (the server's choice) or one of LLMEfforts.
type AssignmentLocal struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Context  int    `json:"context"`
	Harness  string `json:"harness"`
	Effort   string `json:"effort"`
}

// StartedRequest is POST /api/steps/{id}/started (204 response).
type StartedRequest struct {
	BaseSHA string `json:"base_sha"`
}

// GitCredential is handed out with the secrets (never put in a URL or file).
type GitCredential struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// SecretsResponse is POST /api/steps/{id}/secrets (Cache-Control: no-store).
type SecretsResponse struct {
	Secrets map[string]string `json:"secrets"`
	Git     *GitCredential    `json:"git"`
}

// PatchResponse is the PUT /api/steps/{id}/patch response.
type PatchResponse struct {
	SHA256 string `json:"sha256"`
}

// LogsResponse is the POST /api/steps/{id}/logs response.
type LogsResponse struct {
	NextOffset int64 `json:"next_offset"`
}

// Usage is the optional token/cost report. InputTokens counts the whole prompt, the
// cached part included; that meaning does not change. Models (revision 13) splits the
// same run by model and by kind of token; omitted by an older worker.
type Usage struct {
	InputTokens  int64        `json:"input_tokens"`
	OutputTokens int64        `json:"output_tokens"`
	CostUSD      float64      `json:"cost_usd"`
	Models       []ModelUsage `json:"models,omitempty"`
}

// Limits of Usage.Models: the farm keeps this many models of one run, and this many
// bytes of a model name.
const (
	MaxUsageModels    = 20
	MaxUsageModelName = 100
)

// ModelUsage is what one model used in a run (revision 13). InputTokens is the prompt
// that was NOT served from the cache; CacheReadTokens and CacheWriteTokens are the
// cached parts, so the whole prompt is the three together. ReasoningTokens is a part of
// OutputTokens (0 when the agent does not say). Model is empty when the worker does not
// know it. CostUSD is at API prices (0 = not reported).
type ModelUsage struct {
	Model            string  `json:"model"`
	InputTokens      int64   `json:"input_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// PatchInfo describes the uploaded cumulative patch.
type PatchInfo struct {
	SHA256    string `json:"sha256"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// Review is a reviewer verdict (also the content of /farm/out/review.json).
type Review struct {
	Verdict string `json:"verdict"`
	Remarks string `json:"remarks"`
}

// PushResult reports a successful push.
type PushResult struct {
	Branch  string `json:"branch"`
	HeadSHA string `json:"head_sha"`
}

// ResultRequest is POST /api/steps/{id}/result. Unused objects are null.
// Question is the text of question.md for outcome=question.
type ResultRequest struct {
	Outcome    string      `json:"outcome"`
	ReasonCode *string     `json:"reason_code"`
	Message    *string     `json:"message"`
	ExitCode   *int        `json:"exit_code"`
	DurationS  int         `json:"duration_s"`
	PeakRAMMB  int         `json:"peak_ram_mb"`
	LogSize    int64       `json:"log_size"`
	Usage      *Usage      `json:"usage"`
	Patch      *PatchInfo  `json:"patch"`
	Review     *Review     `json:"review"`
	Question   *string     `json:"question"`
	Push       *PushResult `json:"push"`
	// Report is the agent's markdown report (at most MaxReportBytes after
	// cleaning). ReportSource is ReportFile or ReportFinalMessage. Model is
	// the model the agent said it used. All null when there is none.
	Report       *string `json:"report"`
	ReportSource *string `json:"report_source"`
	Model        *string `json:"model"`
	// Proposals are the agent's suggestions for the project memory (revision
	// 3). Sent only when the assignment asked for them; omitted otherwise, so
	// an old server never sees the key.
	Proposals []Proposal `json:"proposals,omitempty"`
	// LimitResetsInS (outcome released, reason usage_limit): in how many seconds the
	// worker expects the usage limit to reset; it is the latest reset of every window
	// that is used up when it knows them, else a guess. The offset from the moment of
	// the result, like AvailableInS. Additive: an old server ignores it, an old worker
	// leaves it out.
	LimitResetsInS *int `json:"limit_resets_in_s,omitempty"`
}

// Proposal is one suggestion read from facts.json or proposals.json, after the
// worker decoded it, masked every text field and cut it to the limits. An item
// with Path is an import: the worker read the file and put its text in Body.
// Updates is the id of the fact it corrects (0 = a new one). Description,
// Model, Effort and Tools are for kind agent only.
type Proposal struct {
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Body        string   `json:"body"`
	Path        string   `json:"path"`
	Note        string   `json:"note"`
	Description string   `json:"description"`
	Model       string   `json:"model"`
	Effort      string   `json:"effort"`
	Tools       []string `json:"tools"`
	Updates     int64    `json:"updates"`
}

// EmptyObject is the `{}` body of an accepted result (200).
type EmptyObject struct{}
