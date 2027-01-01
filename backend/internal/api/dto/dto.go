// Package dto holds the dashboard API types (spec section 6.1-6.5). Every
// struct maps 1:1 to web-ui/src/api/types.ts; golden files in testdata tie the
// two together. It is frozen after contract A.
//
// Conventions: snake_case JSON; no omitempty on responses (nullable values are
// pointers and marshal as null); slices are never nil (use make or []T{});
// timestamps are UTC (call .UTC() before marshalling). Request types that
// support partial updates use pointers with omitempty.
package dto

import (
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/farmfiles"
	"agent-farm/internal/pipeline"
)

// ErrorBody is the JSON error shape: {"error","message","fields"}.
// Fields is omitted when empty (only validation errors fill it).
type ErrorBody struct {
	Error   string            `json:"error"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// ---- 6.1 Session ----

// User is the signed-in account.
type User struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// SessionResponse is GET /api/session (also the 201 of POST /api/setup).
type SessionResponse struct {
	State     string `json:"state"`
	User      *User  `json:"user"`
	PublicURL string `json:"public_url"`
	Version   string `json:"version"`
}

// SetupRequest is POST /api/setup.
type SetupRequest struct {
	SetupCode string `json:"setup_code"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	Password  string `json:"password"`
}

// LoginRequest is POST /api/login.
type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// PasswordRequest is POST /api/account/password.
type PasswordRequest struct {
	Current string `json:"current"`
	New     string `json:"new"`
}

// ---- 6.2 Overview and tasks ----

// Counter is one overview card. Since is the oldest task (latest for failed),
// or null. Series is 12 hourly samples.
type Counter struct {
	Count  int        `json:"count"`
	Since  *time.Time `json:"since"`
	Series []int      `json:"series"`
}

// Counters has the four overview counters (all the same shape).
type Counters struct {
	NeedsHuman Counter `json:"needs_human"`
	Failed     Counter `json:"failed"`
	Running    Counter `json:"running"`
	Queued     Counter `json:"queued"`
}

// Alert is one row of the Alerts card.
type Alert struct {
	// ID is the same while the same problem persists; Read says the user marked it as read.
	ID       string    `json:"id"`
	Read     bool      `json:"read"`
	Code     string    `json:"code"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Detail   string    `json:"detail"`
	Fix      string    `json:"fix"`
	WorkerID *int64    `json:"worker_id"`
	Since    time.Time `json:"since"`
}

// AlertsRead is the body of POST /api/alerts/read.
type AlertsRead struct {
	IDs []string `json:"ids"`
}

// Overview is GET /api/overview.
type Overview struct {
	Counters Counters `json:"counters"`
	Alerts   []Alert  `json:"alerts"`
}

// ProjectRef is the project as shown on a task row.
type ProjectRef struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// WorkerRef is a worker id and name.
type WorkerRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TaskRow is one row of the task list (and the head of TaskDetail).
type TaskRow struct {
	ID          int64      `json:"id"`
	Title       string     `json:"title"`
	Subtitle    string     `json:"subtitle"`
	Project     ProjectRef `json:"project"`
	Status      string     `json:"status"`
	HumanReason *string    `json:"human_reason"`
	FailureCode *string    `json:"failure_code"`
	StageLabel  string     `json:"stage_label"`
	Segments    []string   `json:"segments"`
	Additions   int        `json:"additions"`
	Deletions   int        `json:"deletions"`
	Worker      *WorkerRef `json:"worker"`
	PRURL       *string    `json:"pr_url"`
	Branch      *string    `json:"branch"`
	UpdatedAt   time.Time  `json:"updated_at"`
	// StartedAt is when the first step began (nil = it never ran), FinishedAt when the
	// task ended (nil = it has not). RunTimeS is the time agents and scripts worked on it,
	// waiting not counted (what the time limit counts).
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	RunTimeS   int        `json:"run_time_s"`
}

// StatusCounts follow the project filter only.
type StatusCounts struct {
	All        int `json:"all"`
	NeedsHuman int `json:"needs_human"`
	Failed     int `json:"failed"`
	Running    int `json:"running"`
	Queued     int `json:"queued"`
	Completed  int `json:"completed"`
	Canceled   int `json:"canceled"`
}

// TaskList is GET /api/tasks.
type TaskList struct {
	Items        []TaskRow    `json:"items"`
	Total        int          `json:"total"`
	StatusCounts StatusCounts `json:"status_counts"`
}

// RepositoryRef is the repository a task works in.
type RepositoryRef struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Provider   string `json:"provider"`
	BaseBranch string `json:"base_branch"`
}

// Review is a reviewer verdict.
type Review struct {
	Verdict string `json:"verdict"`
	Remarks string `json:"remarks"`
}

// StepRun is one attempt of a step.
type StepRun struct {
	Attempt      int        `json:"attempt"`
	Worker       *WorkerRef `json:"worker"`
	Status       string     `json:"status"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
	DurationS    *int       `json:"duration_s"`
	ExitCode     *int       `json:"exit_code"`
	ReasonCode   *string    `json:"reason_code"`
	Message      *string    `json:"message"`
	Review       *Review    `json:"review"`
	Question     *string    `json:"question"`
	Answer       *string    `json:"answer"`
	LogSize      int64      `json:"log_size"`
	LogTruncated bool       `json:"log_truncated"`
	// Model is the model the agent said it used (null if it did not say).
	Model *string `json:"model"`
}

// StepDetail is one pipeline step of a task with its runs. Profile is "" for
// steps without one; IdleS is the seconds since the last output (running only).
type StepDetail struct {
	ID        int64     `json:"id"`
	Key       string    `json:"key"`
	Type      string    `json:"type"`
	Name      string    `json:"name"`
	Profile   string    `json:"profile"`
	Status    string    `json:"status"`
	Attempt   int       `json:"attempt"`
	LoopsUsed int       `json:"loops_used"`
	Phase     *string   `json:"phase"`
	IdleS     *int      `json:"idle_s"`
	Runs      []StepRun `json:"runs"`
	// Round 2. Blocking is the step's blocking flag (always a boolean).
	// FoundProblems is true for a check that only reports (blocking false)
	// when its newest run ended badly: the dashboard shows the amber mark
	// from this field alone (it never reads Status for that).
	Blocking      bool `json:"blocking"`
	FoundProblems bool `json:"found_problems"`
	// Round 3. Component is the title of the agent that runs the step ("" for a
	// step without one). Files is what it may do with the files: read, scratch,
	// keep, or "".
	Component string `json:"component"`
	Files     string `json:"files"`
	// MachineRuns are the loads of a model on a model machine that were made for
	// this step (oldest first, never null): each is shown before the step's run of
	// the same attempt.
	MachineRuns []MachineRun `json:"machine_runs"`
}

// MachineRun statuses.
const (
	MachineRunRunning = "running"
	MachineRunDone    = "done"
	MachineRunFailed  = "failed"
	MachineRunStopped = "stopped" // the task let go of the machine before the load ended
)

// MachineRun is the switch of the model on a model machine for a step: the models
// it replaced (unloaded) and the one it loaded. Machine is null when the machine
// was removed since; Name is kept in MachineName.
type MachineRun struct {
	Attempt     int        `json:"attempt"`
	Machine     *LLMRef    `json:"machine"`
	MachineName string     `json:"machine_name"`
	Model       string     `json:"model"`
	Replaced    []string   `json:"replaced"`
	Status      string     `json:"status"`
	Message     string     `json:"message"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	DurationS   *int       `json:"duration_s"`
}

// TimelineEvent is a row of task_events.
type TimelineEvent struct {
	At      time.Time `json:"at"`
	Status  string    `json:"status"`
	StepKey string    `json:"step_key"`
	Text    string    `json:"text"`
}

// Tokens is the summed usage of a task. CostUSD is at API prices (0 = not
// reported); the dashboard shows it only when it is above 0.
type Tokens struct {
	Input   int64   `json:"input"`
	Output  int64   `json:"output"`
	CostUSD float64 `json:"cost_usd"`
	// Models is the same usage by model and by kind of token, over every run of the task
	// including retries, the biggest first (never null). Input, Output and CostUSD above
	// are the sums the runs reported for themselves; a run may leave out what its
	// subagents used, so they can be smaller than the sums of Models.
	Models []ModelTokens `json:"models"`
}

// ModelTokens is what one model used in a task. With Split, Input is the prompt that was
// not cached and CacheRead and CacheWrite are the cached parts. Without it (a run stored
// before the split existed, or sent by an older worker) Input is the whole prompt and the
// cache columns are 0: the split was not recorded. Reasoning is a part of Output (0 when
// unknown). Model is "" when the run did not say.
type ModelTokens struct {
	Model      string  `json:"model"`
	Split      bool    `json:"split"`
	Input      int64   `json:"input"`
	CacheRead  int64   `json:"cache_read"`
	CacheWrite int64   `json:"cache_write"`
	Output     int64   `json:"output"`
	Reasoning  int64   `json:"reasoning"`
	CostUSD    float64 `json:"cost_usd"`
}

// Question is one question of an agent, parsed from question.md.
// Recommended is the index into Options, or null.
type Question struct {
	Title       string   `json:"title"`
	Details     string   `json:"details"`
	Options     []string `json:"options"`
	Recommended *int     `json:"recommended"`
}

// Report is the agent's report (or the plan) with where it came from.
// Source is "file" or "final_message".
type Report struct {
	Title   string    `json:"title"`
	Body    string    `json:"body"`
	Details string    `json:"details"`
	Source  string    `json:"source"`
	StepKey string    `json:"step_key"`
	Attempt int       `json:"attempt"`
	At      time.Time `json:"at"`
}

// Artifact is a screenshot of the newest agent run that has any. It is
// downloaded from GET /api/tasks/{id}/artifacts/{id}.
type Artifact struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	StepKey     string `json:"step_key"`
	Attempt     int    `json:"attempt"`
}

// TaskDetail is GET /api/tasks/{id}: TaskRow plus the fields below.
// QueueReason is set only while queued. WorkerPin is the pinned worker.
type TaskDetail struct {
	TaskRow
	Description  string          `json:"description"`
	DoneWhen     string          `json:"done_when"`
	Repository   RepositoryRef   `json:"repository"`
	BaseSHA      *string         `json:"base_sha"`
	PipelineName string          `json:"pipeline_name"`
	Pipeline     pipeline.Spec   `json:"pipeline"`
	OnNodeLost   string          `json:"on_node_lost"`
	TimeLimitS   int             `json:"time_limit_s"`
	WorkerPin    *WorkerRef      `json:"worker_pin"`
	QueueReason  *string         `json:"queue_reason"`
	FailureMsg   *string         `json:"failure_message"`
	Question     *string         `json:"question"`
	Questions    []Question      `json:"questions"` // filled while the task waits for an answer or is blocked
	Report       *Report         `json:"report"`    // newest finished agent run that has one
	Plan         *Report         `json:"plan"`      // the same for the plan step
	Artifacts    []Artifact      `json:"artifacts"`
	PatchSHA256  *string         `json:"patch_sha256"`
	TestsChanged bool            `json:"tests_changed"`
	Tokens       Tokens          `json:"tokens"`
	Steps        []StepDetail    `json:"steps"`
	Events       []TimelineEvent `json:"events"`
	Actions      []string        `json:"actions"`
	// Round 2. Action is the project function id ("" = a normal task).
	// SuggestFacts: the last Code step was asked for facts. Proposals are the
	// task's suggestions for the project memory in every status, oldest first.
	Action       string     `json:"action"`
	SuggestFacts bool       `json:"suggest_facts"`
	Proposals    []Proposal `json:"proposals"`
	// Round 3. EarlierReports is the newest report of every agent step except the
	// one in Report, in step order.
	EarlierReports []Report `json:"earlier_reports"`
	// RetryFrom are the steps a retry may start from (RetryRequest.From), in step
	// order; empty when the task cannot be retried. CommitAuthorID is the profile the
	// commits are made as (nil = the farm's own). RetryMessages are the messages the
	// user added when restarting the task, oldest first.
	RetryFrom      []string       `json:"retry_from"`
	CommitAuthorID *int64         `json:"commit_author_id"`
	RetryMessages  []RetryMessage `json:"retry_messages"`
}

// CreateTaskRequest is POST /api/tasks.
type CreateTaskRequest struct {
	ProjectID    int64         `json:"project_id"`
	RepositoryID int64         `json:"repository_id"`
	BaseBranch   string        `json:"base_branch"`
	Description  string        `json:"description"`
	DoneWhen     string        `json:"done_when"`
	PipelineName string        `json:"pipeline_name"`
	Pipeline     pipeline.Spec `json:"pipeline"`
	WorkerID     *int64        `json:"worker_id"`
	OnNodeLost   string        `json:"on_node_lost"`
	TimeLimitS   int           `json:"time_limit_s"`
	// SuggestFacts: null = the project's default (round 2).
	SuggestFacts *bool `json:"suggest_facts"`
	// CommitAuthorID: null = the farm's own author (migration 0016).
	CommitAuthorID *int64 `json:"commit_author_id"`
}

// PreviewRequest is POST /api/tasks/preview.
type PreviewRequest struct {
	ProjectID    int64         `json:"project_id"`
	RepositoryID int64         `json:"repository_id"`
	Pipeline     pipeline.Spec `json:"pipeline"`
	WorkerID     *int64        `json:"worker_id"`
}

// BlockedStep is a step that cannot run. Field is the YAML key to change
// ("component", "secrets", "slots" ...); "" when it is not about one key.
type BlockedStep struct {
	StepID string `json:"step_id"`
	Field  string `json:"field"`
	Text   string `json:"text"`
}

// PreviewWorker is one worker's eligibility for the first step.
type PreviewWorker struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
	Text string `json:"text"`
}

// PreviewResponse is the New task side panel.
type PreviewResponse struct {
	State        string          `json:"state"`
	Text         string          `json:"text"`
	BlockedSteps []BlockedStep   `json:"blocked_steps"`
	Workers      []PreviewWorker `json:"workers"`
	// Warnings (round 3) never block starting.
	Warnings []pipeline.Warning `json:"warnings"`
}

// ApproveRequest is POST /api/tasks/{id}/approve. PatchSHA256 is "" when the
// task has no changes. Step is the key of the approval step the user saw, so a
// second click cannot approve the next approval too ("" = not checked).
type ApproveRequest struct {
	PatchSHA256 string `json:"patch_sha256"`
	Step        string `json:"step"`
}

// TextRequest is the body of send-back and answer.
type TextRequest struct {
	Text string `json:"text"`
}

// AnswerRequest is POST /api/tasks/{id}/answer: exactly one of Text (one free
// answer, the old form) or Answers (one non-empty entry per question).
type AnswerRequest struct {
	Text    *string  `json:"text,omitempty"`
	Answers []string `json:"answers,omitempty"`
}

// WorkerLostRequest is POST /api/tasks/{id}/worker-lost.
type WorkerLostRequest struct {
	Action string `json:"action"`
}

// MaxRetryTextLen is the most characters of the message of a retry.
const MaxRetryTextLen = 20000

// RetryRequest is the optional body of POST /api/tasks/{id}/retry (an empty body is a
// plain retry of the step the task stands at). From is the step key to start from ("" =
// the step the task stands at; never after it). Text is a message for the agents. Pipeline,
// when given, is the task's own copy with changed step settings (the same steps in the
// same order). TimeLimitS, when above 0, is a new time limit for the task.
type RetryRequest struct {
	From       string         `json:"from"`
	Text       string         `json:"text"`
	Pipeline   *pipeline.Spec `json:"pipeline"`
	TimeLimitS int            `json:"time_limit_s"`
}

// RetryMessage is a message the user added when a task was started again.
type RetryMessage struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// LogTimes is GET /api/tasks/{id}/steps/{step_id}/log-times: pairs of [byte offset in
// the stored log, unix seconds], ascending. From that byte on the log was written at about
// that time. Empty for a log without times.
type LogTimes struct {
	Times [][2]int64 `json:"times"`
}

// DiffFile is one changed file. Patch is truncated to MaxDiffBytesPerFile.
type DiffFile struct {
	Path      string  `json:"path"`
	OldPath   *string `json:"old_path"`
	Status    string  `json:"status"`
	Additions int     `json:"additions"`
	Deletions int     `json:"deletions"`
	IsTest    bool    `json:"is_test"`
	Binary    bool    `json:"binary"`
	Patch     string  `json:"patch"`
	Truncated bool    `json:"truncated"`
}

// TaskDiff is GET /api/tasks/{id}/diff.
type TaskDiff struct {
	BaseSHA     string     `json:"base_sha"`
	PatchSHA256 string     `json:"patch_sha256"`
	Files       []DiffFile `json:"files"`
}

// ---- 6.3 Projects, secrets, pipelines ----

// Repository is a project repository (tokens are write-only).
type Repository struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Provider   string `json:"provider"`
	BaseBranch string `json:"base_branch"`
	HasToken   bool   `json:"has_token"`
	// GitAccountID is the linked git account (null = none).
	GitAccountID *int64 `json:"git_account_id"`
}

// SecretInfo lists a secret without its value.
type SecretInfo struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Project is GET /api/projects[/{id}] (a bare array for the list).
type Project struct {
	ID                int64        `json:"id"`
	Name              string       `json:"name"`
	Color             string       `json:"color"`
	Instructions      string       `json:"instructions"`
	SetupScript       string       `json:"setup_script"`
	SetupSecrets      []string     `json:"setup_secrets"` // secret names the setup script may use
	AllWorkers        bool         `json:"all_workers"`
	WorkerIDs         []int64      `json:"worker_ids"`
	DefaultPipelineID *int64       `json:"default_pipeline_id"`
	MaxTasks          int          `json:"max_tasks"`
	TimeLimitS        int          `json:"time_limit_s"`
	OnNodeLost        string       `json:"on_node_lost"`
	Repositories      []Repository `json:"repositories"`
	Secrets           []SecretInfo `json:"secrets"`
	Skills            []SkillInfo  `json:"skills"`
	ActiveTasks       int          `json:"active_tasks"`
	// Round 2. Instructions is shown as "Rules". SuggestFacts is the default
	// of the box on New task. FactsInstructions is the project's own text of
	// the facts request ("" = the built-in text, which is FactsInstructionsDefault).
	// OpenProposals counts undecided suggestions of completed tasks.
	SuggestFacts             bool   `json:"suggest_facts"`
	FactsInstructions        string `json:"facts_instructions"`
	FactsInstructionsDefault string `json:"facts_instructions_default"`
	OpenProposals            int    `json:"open_proposals"`
}

// SkillInfo lists a project skill without its text. Offer: agents are told
// the skill exists in every step. SourcePath is the repository file an
// unchanged import came from ("" = written in the farm) and SourceTask the
// task that suggested it.
type SkillInfo struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	UpdatedAt   time.Time `json:"updated_at"`
	Offer       bool      `json:"offer"`
	SourcePath  string    `json:"source_path"`
	SourceTask  *TaskRef  `json:"source_task"`
}

// Skill is GET/PUT /api/projects/{id}/skills/{name}.
type Skill struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Body        string    `json:"body"`
	UpdatedAt   time.Time `json:"updated_at"`
	Offer       bool      `json:"offer"`
	SourcePath  string    `json:"source_path"`
	SourceTask  *TaskRef  `json:"source_task"`
}

// SkillInput is the PUT body; the description comes from the text. Offer:
// omitted = keep the stored value (a new skill gets true).
type SkillInput struct {
	Body  string `json:"body"`
	Offer *bool  `json:"offer,omitempty"`
}

// RepositoryInput adds a repository (POST .../repositories, and inside
// CreateProjectRequest). Token may be empty for public repositories.
type RepositoryInput struct {
	URL        string `json:"url"`
	BaseBranch string `json:"base_branch"`
	Token      string `json:"token"`
	// GitAccountID links a git account (null = none).
	GitAccountID *int64 `json:"git_account_id"`
}

// RepositoryPatch is PATCH .../repositories/{rid}; omitted fields are kept.
// An empty Token string clears the token.
type RepositoryPatch struct {
	URL        *string `json:"url,omitempty"`
	BaseBranch *string `json:"base_branch,omitempty"`
	Token      *string `json:"token,omitempty"`
	// GitAccountID: omitted = keep, 0 = clear, otherwise link that account.
	GitAccountID *int64 `json:"git_account_id,omitempty"`
}

// SecretInput is a secret in CreateProjectRequest.
type SecretInput struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// CreateProjectRequest is POST /api/projects. Zero values mean defaults.
type CreateProjectRequest struct {
	Name              string            `json:"name"`
	Color             string            `json:"color"`
	Instructions      string            `json:"instructions"`
	SetupScript       string            `json:"setup_script"`
	SetupSecrets      []string          `json:"setup_secrets"`
	AllWorkers        bool              `json:"all_workers"`
	WorkerIDs         []int64           `json:"worker_ids"`
	DefaultPipelineID *int64            `json:"default_pipeline_id"`
	MaxTasks          int               `json:"max_tasks"`
	TimeLimitS        int               `json:"time_limit_s"`
	OnNodeLost        string            `json:"on_node_lost"`
	Repositories      []RepositoryInput `json:"repositories"`
	Secrets           []SecretInput     `json:"secrets"`
}

// ProjectPatch is PATCH /api/projects/{id}; omitted fields are kept.
// SetupSecrets: absent = keep, an empty list = clear. DefaultPipelineID: 0
// clears it (the project then has no default pipeline).
type ProjectPatch struct {
	Name              *string  `json:"name,omitempty"`
	Color             *string  `json:"color,omitempty"`
	Instructions      *string  `json:"instructions,omitempty"`
	SetupScript       *string  `json:"setup_script,omitempty"`
	SetupSecrets      []string `json:"setup_secrets,omitempty"`
	AllWorkers        *bool    `json:"all_workers,omitempty"`
	WorkerIDs         []int64  `json:"worker_ids,omitempty"`
	DefaultPipelineID *int64   `json:"default_pipeline_id,omitempty"`
	MaxTasks          *int     `json:"max_tasks,omitempty"`
	TimeLimitS        *int     `json:"time_limit_s,omitempty"`
	OnNodeLost        *string  `json:"on_node_lost,omitempty"`
	// Round 2. An empty FactsInstructions goes back to the built-in text.
	SuggestFacts      *bool   `json:"suggest_facts,omitempty"`
	FactsInstructions *string `json:"facts_instructions,omitempty"`
}

// RepoCheckRequest is POST /api/repositories/check. A token in the request
// wins; otherwise RepositoryID (the saved repository token) or GitAccountID
// (the account token) is used, but only when the URL is that repository's own
// URL or on the account's host.
type RepoCheckRequest struct {
	URL          string `json:"url"`
	Token        string `json:"token"`
	RepositoryID *int64 `json:"repository_id"`
	GitAccountID *int64 `json:"git_account_id"`
}

// RepoCheckResponse answers it.
type RepoCheckResponse struct {
	OK            bool     `json:"ok"`
	Provider      string   `json:"provider"`
	Branches      []string `json:"branches"`
	DefaultBranch string   `json:"default_branch"`
	Message       string   `json:"message"`
	// CanRead and CanWrite: CanWrite null = could not tell. A read-only token
	// never shows as writable.
	CanRead  bool  `json:"can_read"`
	CanWrite *bool `json:"can_write"`
}

// SecretValue is PUT /api/projects/{id}/secrets/{NAME}.
type SecretValue struct {
	Value string `json:"value"`
}

// SecretLogRow is a row of GET /api/projects/{id}/secret-log (bare array,
// newest first, at most 200). TaskID/StepKey/Worker are null if deleted.
type SecretLogRow struct {
	At         time.Time  `json:"at"`
	SecretName string     `json:"secret_name"`
	TaskID     *int64     `json:"task_id"`
	StepKey    *string    `json:"step_key"`
	Attempt    int        `json:"attempt"`
	Worker     *WorkerRef `json:"worker"`
}

// Pipeline is GET /api/pipelines[/{id}] (a bare array for the list).
// Description is the one of the YAML; Warnings are about a pipeline that is
// allowed but probably not meant (round 3).
type Pipeline struct {
	ID          int64              `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	YAML        string             `json:"yaml"`
	Version     int                `json:"version"`
	Spec        pipeline.Spec      `json:"spec"`
	Warnings    []pipeline.Warning `json:"warnings"`
	UpdatedAt   time.Time          `json:"updated_at"`
}

// PipelineCreate is POST /api/pipelines (the name comes from the YAML).
type PipelineCreate struct {
	YAML string `json:"yaml"`
}

// PipelineUpdate is PUT /api/pipelines/{id}.
type PipelineUpdate struct {
	YAML    string `json:"yaml"`
	Version int    `json:"version"`
}

// ValidateRequest is POST /api/pipelines/validate.
type ValidateRequest struct {
	YAML string `json:"yaml"`
}

// ValidateResponse answers it. OK means no errors. Errors and Warnings are [],
// never null. Spec is set whenever the text is readable, also with OK false;
// null means that the text cannot be read (not YAML, an unknown key, a wrong
// type, a step without an id of its own).
type ValidateResponse struct {
	OK     bool             `json:"ok"`
	Errors []pipeline.Error `json:"errors"`
	Spec   *pipeline.Spec   `json:"spec"`
	// Ranges are the YAML lines of each step (round 2). It is [] when the
	// `steps` list cannot be read at all; it is filled also when rules fail.
	Ranges   []pipeline.StepRange `json:"ranges"`
	Warnings []pipeline.Warning   `json:"warnings"`
}

// EditRequest is POST /api/pipelines/edit: the current YAML and the wanted Spec.
type EditRequest struct {
	YAML string        `json:"yaml"`
	Spec pipeline.Spec `json:"spec"`
}

// EditResponse answers it. The wanted spec is written also when it breaks a
// rule: YAML is then the new text, Errors are its rule errors with their lines
// and OK is false. Spec null means that the YAML as sent cannot be read, and
// nothing was written. A YAML that cannot be changed from the form is not an
// answer of this kind: it is 422 cannot_edit with the usual error body.
type EditResponse struct {
	OK       bool                 `json:"ok"`
	YAML     string               `json:"yaml"`
	Errors   []pipeline.Error     `json:"errors"`
	Spec     *pipeline.Spec       `json:"spec"`
	Ranges   []pipeline.StepRange `json:"ranges"`
	Warnings []pipeline.Warning   `json:"warnings"`
}

// ---- 6.4 Workers ----

// ProfileInfo is an agent profile as the dashboard shows it.
type ProfileInfo struct {
	Name    string `json:"name"`
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Version string `json:"version"`
	Auth    string `json:"auth"`
	Status  string `json:"status"`
	// Local: the profile runs on a model served on a URL (no usage limits, no cost).
	Local bool `json:"local"`
	// Machine is the model machine the local profile was made for from the dashboard
	// ("" = not known: made by hand, or before the dashboard did it).
	Machine     string     `json:"machine"`
	AvailableAt *time.Time `json:"available_at"`
	// Limits is what this worker's own runs showed about the usage limits of the
	// sign-in; null when nothing is known (always for an API key, a script, or an
	// agent that does not report it).
	Limits *ProfileLimits `json:"limits"`
}

// LimitWindow is one usage window of a sign-in. Kind is protocol.LimitSession,
// LimitWeekly, LimitWeeklyModel or LimitOther; Label names the model or the
// window for the last two. Percent is 0..100 or null; Status is "ok",
// "warning", "rejected" or "".
type LimitWindow struct {
	Kind     string     `json:"kind"`
	Label    string     `json:"label"`
	Percent  *float64   `json:"percent"`
	Status   string     `json:"status"`
	ResetsAt *time.Time `json:"resets_at"`
}

// ExtraUsage is the paid usage credit of a Claude sign-in. The cap is monthly.
// Amounts are minor units (cents); null = not reported.
type ExtraUsage struct {
	InUse      bool   `json:"in_use"`
	UsedCents  *int64 `json:"used_cents"`
	LimitCents *int64 `json:"limit_cents"`
	Currency   string `json:"currency"`
}

// ProfileLimits is the newest limit data a worker reported for a profile.
// ObservedAt is when its run saw the newest value: the data is only as fresh
// as the last run of that sign-in.
type ProfileLimits struct {
	ObservedAt time.Time     `json:"observed_at"`
	Windows    []LimitWindow `json:"windows"`
	Extra      *ExtraUsage   `json:"extra"`
}

// WorkerCost is the farm's own estimate of what the runs of a worker cost at
// API prices (the agent's total_cost_usd). It is not the bill: a subscription
// does not pay per token.
type WorkerCost struct {
	Last24hUSD float64 `json:"last_24h_usd"`
	Last7dUSD  float64 `json:"last_7d_usd"`
}

// Problem is a worker problem with the server-set `since`.
type Problem struct {
	Code     string    `json:"code"`
	Message  string    `json:"message"`
	Fix      string    `json:"fix"`
	Blocking bool      `json:"blocking"`
	Since    time.Time `json:"since"`
}

// RunningStep is a step currently running on a worker.
type RunningStep struct {
	TaskID   int64  `json:"task_id"`
	Title    string `json:"title"`
	StepName string `json:"step_name"`
	Phase    string `json:"phase"`
	Slots    int    `json:"slots"`
	RunningS int    `json:"running_s"`
	IdleS    int    `json:"idle_s"`
}

// Worker is GET /api/workers[/{id}] (a bare array for the list). The
// free-RAM and free-disk numbers are null until the first heartbeat.
type Worker struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	StatusText string     `json:"status_text"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	PausedBy   *string    `json:"paused_by"`
	SlotsTotal int        `json:"slots_total"`
	SlotsUsed  int        `json:"slots_used"`
	OS         string     `json:"os"`
	Arch       string     `json:"arch"`
	Cores      int        `json:"cores"`
	RAMTotalMB int        `json:"ram_total_mb"`
	RAMFreeMB  *int       `json:"ram_free_mb"`
	// RAMCacheMB is the file cache inside the free memory (revision 13): RAMFreeMB counts
	// it as free, a hypervisor counts it as used. null when the worker cannot tell.
	RAMCacheMB   *int          `json:"ram_cache_mb"`
	DiskFreeMB   *int          `json:"disk_free_mb"`
	NodeVersion  string        `json:"node_version"`
	Capabilities []string      `json:"capabilities"`
	Profiles     []ProfileInfo `json:"profiles"`
	Problems     []Problem     `json:"problems"`
	Running      []RunningStep `json:"running"`
	// Cost is an estimate from the runs of this worker (see WorkerCost).
	Cost WorkerCost `json:"cost"`
	// SlotsFit is how many slots the worker's Docker CPUs and memory allow
	// with the farm's slot size (null if unknown). UpdateRequired is true for
	// a worker that runs an older farm-node; UpdateCommand is the command to
	// run on that machine ("" when UpdateRequired is false).
	SlotsFit       *int   `json:"slots_fit"`
	UpdateRequired bool   `json:"update_required"`
	UpdateCommand  string `json:"update_command"`
	// Outdated (round 2): the worker's revision is at least protocol.MinRevision
	// but below protocol.Revision. It works as before, except for some steps;
	// UpdateCommand is filled too. OutdatedText (round 3) says which steps it does
	// not run ("" when Outdated is false).
	Outdated     bool   `json:"outdated"`
	OutdatedText string `json:"outdated_text"`
	// CanInstall: the worker runs a farm-node that takes instructions (protocol
	// revision 7), so local models can be added to it and removed from the dashboard.
	// False for an older one (UpdateCommand says how to update it) and before its
	// first hello.
	CanInstall bool `json:"can_install"`
	// Instructions are the open ones and the finished ones of the last two weeks,
	// newest first. Never nil.
	Instructions []WorkerInstruction `json:"instructions"`
}

// Worker instruction kinds and states (mirror protocol.Instruction* and the store).
const (
	InstructionAddLocal    = "add_local"
	InstructionRemoveLocal = "remove_local"
	InstructionClearLimit  = "clear_limit"

	InstructionPending  = "pending" // not given to the worker yet (offline, or its next heartbeat)
	InstructionSent     = "sent"    // the worker has it and is working on it
	InstructionDone     = "done"
	InstructionFailed   = "failed"
	InstructionCanceled = "canceled"
)

// WorkerInstruction is a change asked of a worker's local models. Profile is the
// worker's profile name (local-<slug>); Machine and Model are what the person chose
// ("" Machine for a remove). Message is why it failed.
type WorkerInstruction struct {
	ID         int64      `json:"id"`
	Kind       string     `json:"kind"`
	Profile    string     `json:"profile"`
	Machine    string     `json:"machine"`
	Model      string     `json:"model"`
	State      string     `json:"state"`
	Message    string     `json:"message"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// TryAgainResponse is POST /api/tasks/{id}/try-again, the "Try again now" of a task that waits for a
// usage limit: the farm forgets the limit it holds for the profiles of the workers this task may use
// and tells those workers (Asked, by name) to try again. NeedUpdate are workers whose farm-node is too
// old to be told (the limit stays for them until it resets). 404 when no worker holds a limit.
type TryAgainResponse struct {
	Asked      []string `json:"asked"`
	NeedUpdate []string `json:"need_update"`
}

// WorkerLocalModelInput is POST /api/workers/{id}/local-models: give the worker a
// model of a model machine as a local OpenCode profile. The context is the one saved
// for the model on the machine's page, else the loaded one. 202 with the Worker. 400
// invalid with fields.model (not a model of the machine, or no way to reach it: the
// text says why) or fields.machine; 409 worker_update_required for an older farm-node.
// DELETE /api/workers/{id}/local-models/{profile} removes a local profile the same
// way (202 with the Worker; 404 when the worker has no such local profile);
// DELETE /api/workers/{id}/instructions/{instruction} cancels one that is still open
// (200 with the Worker).
type WorkerLocalModelInput struct {
	MachineID int64  `json:"machine_id"`
	Model     string `json:"model"`
}

// ErrWorkerUpdateRequired (409): the worker's farm-node is older than instructions.
const ErrWorkerUpdateRequired = "worker_update_required"

// WorkerPatch is PATCH /api/workers/{id}; at least one field is required.
// Slots is 1..64 and takes effect on the next claim.
type WorkerPatch struct {
	Name  *string `json:"name,omitempty"`
	Slots *int    `json:"slots,omitempty"`
}

// WorkerTokenCreated is the 201 of POST /api/worker-tokens (shown once).
type WorkerTokenCreated struct {
	ID        int64     `json:"id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Command   string    `json:"command"`
}

// WorkerTokenStatus is GET /api/worker-tokens/{id}.
type WorkerTokenStatus struct {
	Status string     `json:"status"`
	Worker *WorkerRef `json:"worker"`
}

// ---- 6.5 Live updates (SSE `data:` payloads) ----

// HintTask, HintWorker, HintProject and HintPipeline carry one id.
type HintTask struct {
	ID int64 `json:"id"`
}

// HintWorker is the `worker` event.
type HintWorker struct {
	ID int64 `json:"id"`
}

// HintProject is the `project` event.
type HintProject struct {
	ID int64 `json:"id"`
}

// HintPipeline is the `pipeline` event.
type HintPipeline struct {
	ID int64 `json:"id"`
}

// HintLog is the `log` event: fetch the log from your own offset.
type HintLog struct {
	TaskID  int64 `json:"task_id"`
	StepID  int64 `json:"step_id"`
	Attempt int   `json:"attempt"`
	Size    int64 `json:"size"`
}

// ---- Round 1: git accounts ----

// GitAccount is a connected GitHub or GitLab account (the token is write-only).
// Repositories counts the repositories linked to it.
type GitAccount struct {
	ID           int64      `json:"id"`
	Provider     string     `json:"provider"`
	BaseURL      string     `json:"base_url"`
	Name         string     `json:"name"`
	Username     string     `json:"username"`
	CheckedAt    *time.Time `json:"checked_at"`
	CheckError   string     `json:"check_error"`
	Repositories int        `json:"repositories"`
}

// GitAccountCreate is POST /api/git-accounts. The token is checked before the
// account is saved.
type GitAccountCreate struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	Name     string `json:"name"`
	Token    string `json:"token"`
}

// GitAccountPatch is PATCH /api/git-accounts/{id}; omitted fields are kept.
type GitAccountPatch struct {
	Name  *string `json:"name,omitempty"`
	Token *string `json:"token,omitempty"`
}

// GitRepo is one row of GET /api/git-accounts/{id}/repositories (sorted by
// owner, then name). CanPush is null when the provider did not say.
type GitRepo struct {
	FullName      string `json:"full_name"`
	Owner         string `json:"owner"`
	URL           string `json:"url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	CanPush       *bool  `json:"can_push"`
}

// ---- Round 2: memory, agents, models, project functions, prompts ----

// TaskRef names a task: "from task #31".
type TaskRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// ModelInfo is one row of GET /api/models. An alias such as `opus` is a row
// with AliasOf set to the model it stands for today; the picker offers it only
// when the current value already is one. Efforts are the valid levels.
type ModelInfo struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Harness       string   `json:"harness"`
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"default_effort"`
	Older         bool     `json:"older"`
	AliasOf       *string  `json:"alias_of"`
}

// Agent is a component or helper, resolved (project row, farm row, built-in):
// every value is the one in use. Kind is "component" or "helper"; StepType is
// what a component works as (plan, agent, reviewer, check). Model and Effort are
// for Claude, CodexModel and CodexEffort for Codex. Files, Receives and Asks are
// what a component may do; Tools limits a helper ([] = every tool the step has).
// MD is the agent as a file. Source is builtin, farm or project; Replaces says
// what a reset returns to ("" | builtin | farm) and Changed which fields differ
// from it. Enabled is false for an agent that is switched off in the project.
// UsedBy lists the saved pipelines that use it. ChangedIn names the projects
// that changed it or switched it off; it is filled in the farm's list only.
type Agent struct {
	Name         string     `json:"name"`
	Title        string     `json:"title"`
	Kind         string     `json:"kind"`
	StepType     string     `json:"step_type"`
	Description  string     `json:"description"`
	Model        string     `json:"model"`
	Effort       string     `json:"effort"`
	CodexModel   string     `json:"codex_model"`
	CodexEffort  string     `json:"codex_effort"`
	Tools        []string   `json:"tools"`
	Files        string     `json:"files"`
	Receives     []string   `json:"receives"`
	Asks         string     `json:"asks"`
	Instructions string     `json:"instructions"`
	MD           string     `json:"md"`
	Source       string     `json:"source"`
	Replaces     string     `json:"replaces"`
	Changed      []string   `json:"changed"`
	Enabled      bool       `json:"enabled"`
	SourcePath   string     `json:"source_path"`
	SourceTask   *TaskRef   `json:"source_task"`
	UsedBy       []string   `json:"used_by"`
	ChangedIn    []string   `json:"changed_in"`
	UpdatedAt    *time.Time `json:"updated_at"`
}

// AgentInput is the PUT body of /api/agents/{name} and
// /api/projects/{id}/agents/{name}. The name comes from the path. An omitted or
// empty value means "as the level below" (the farm's agent, the built-in one, or
// the usual value of the step type). For Receives that is null, while [] means
// "only the task". Tools is stored as it is: [] means every tool. Kind and
// StepType are for a new agent; those of an existing one cannot change.
type AgentInput struct {
	Title        string    `json:"title"`
	Kind         string    `json:"kind"`
	StepType     string    `json:"step_type"`
	Description  string    `json:"description"`
	Model        string    `json:"model"`
	Effort       string    `json:"effort"`
	CodexModel   string    `json:"codex_model"`
	CodexEffort  string    `json:"codex_effort"`
	Tools        []string  `json:"tools"`
	Files        string    `json:"files"`
	Receives     *[]string `json:"receives"`
	Asks         string    `json:"asks"`
	Instructions string    `json:"instructions"`
}

// AgentEnabled is the body of PUT /api/projects/{id}/agents/{name}/enabled; the
// answer is the Agent.
type AgentEnabled struct {
	Enabled bool `json:"enabled"`
}

// AgentConvert is POST /api/agents/convert: exactly one of MD (the file) and
// Input (the form). Name is the agent of the page ("" = a new one whose name is
// in the file). ProjectID picks the level below for missing values (0 = the
// farm). Nothing is saved.
type AgentConvert struct {
	Name      string      `json:"name"`
	ProjectID int64       `json:"project_id"`
	MD        *string     `json:"md,omitempty"`
	Input     *AgentInput `json:"input,omitempty"`
}

// AgentFile is what a program receives for a helper: the path in the container,
// the text, and remarks for the reader.
type AgentFile struct {
	Path  string   `json:"path"`
	Body  string   `json:"body"`
	Notes []string `json:"notes"`
}

// AgentConverted answers it. With OK, Input and MD are both filled with every
// value, and Claude and Codex are set for a helper. Without, Errors say what to
// fix, MD is the text as sent ("" for a form) and Input is null. Notes are about
// what the file says and the farm does not keep; they are no errors.
type AgentConverted struct {
	OK     bool               `json:"ok"`
	Errors []agents.FileError `json:"errors"`
	MD     string             `json:"md"`
	Input  *AgentInput        `json:"input"`
	Claude *AgentFile         `json:"claude"`
	Codex  *AgentFile         `json:"codex"`
	Notes  []string           `json:"notes"`
}

// ---- Round 3: shared texts and farm files ----

// TextToken is a piece of a shared text the program needs, with the reason.
type TextToken struct {
	Text string `json:"text"`
	Why  string `json:"why"`
}

// SharedText is one row of GET /api/texts and the answer of the PUT. Body is the
// user's text, else the built-in one, which is Default. Missing lists what the
// user's text lacks (a later version of the farm may need more): the farm then
// uses the built-in text.
type SharedText struct {
	Key      string      `json:"key"`
	Group    string      `json:"group"`
	Title    string      `json:"title"`
	When     string      `json:"when"`
	Body     string      `json:"body"`
	Default  string      `json:"default"`
	Changed  bool        `json:"changed"`
	Required []TextToken `json:"required"`
	Missing  []TextToken `json:"missing"`
}

// SharedTextInput is PUT /api/texts/{key}.
type SharedTextInput struct {
	Body string `json:"body"`
}

// FarmFilesSource says where the files of a comparison came from. Kind is "zip"
// (Name is empty) or "repository" (Name is "owner/name").
type FarmFilesSource struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Folder string `json:"folder"`
}

// FarmFilesPlan is the comparison of the farm with files. With Errors nothing
// can be applied and Items is []. Files and State go back in FarmFilesApply: the
// server keeps nothing.
type FarmFilesPlan struct {
	Source FarmFilesSource    `json:"source"`
	Errors []agents.FileError `json:"errors"`
	Notes  []farmfiles.Note   `json:"notes"`
	Items  []farmfiles.Item   `json:"items"`
	Files  []farmfiles.File   `json:"files"`
	State  string             `json:"state"`
}

// FarmFilesRepository is POST /api/farm-files/check-repository.
type FarmFilesRepository struct {
	GitAccountID int64  `json:"git_account_id"`
	URL          string `json:"url"`
	Branch       string `json:"branch"`
	Folder       string `json:"folder"`
}

// FarmFilesApply is POST /api/farm-files/apply. Select holds the ids of the
// chosen items. 409 farm_changed when the farm is no longer in State.
type FarmFilesApply struct {
	Files  []farmfiles.File `json:"files"`
	Select []string         `json:"select"`
	State  string           `json:"state"`
}

// FarmFilesApplied answers it.
type FarmFilesApplied struct {
	Applied int `json:"applied"`
}

// Fact is a short thing worth knowing about a project. Task is the task it
// came from (null = written by the user).
type Fact struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	Task      *TaskRef  `json:"task"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// FactInput is the body of POST /api/projects/{id}/facts and of the PUT.
type FactInput struct {
	Body string `json:"body"`
}

// SummaryEntry is a finished task's summary. InPrompts false: nobody approved
// the task's changes, so the text is searchable but not given to agents.
type SummaryEntry struct {
	Task      TaskRef   `json:"task"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	InPrompts bool      `json:"in_prompts"`
	CreatedAt time.Time `json:"created_at"`
}

// MemoryFile is a read-only copy of a rules file of the repository.
type MemoryFile struct {
	ID        int64     `json:"id"`
	Path      string    `json:"path"`
	Body      string    `json:"body"`
	Task      *TaskRef  `json:"task"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Memory is GET /api/projects/{id}/memory?q=&facts_offset=&tasks_offset=.
// Rules is the project's instructions. FactsTotal and SummariesTotal count what
// matches q. Files are not filtered.
type Memory struct {
	Rules          string         `json:"rules"`
	Facts          []Fact         `json:"facts"`
	FactsTotal     int            `json:"facts_total"`
	Summaries      []SummaryEntry `json:"summaries"`
	SummariesTotal int            `json:"summaries_total"`
	Files          []MemoryFile   `json:"files"`
}

// ProposalMeta is the agent-specific part of a suggestion of kind agent; it is
// {} for the other kinds.
type ProposalMeta struct {
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Model       string   `json:"model,omitempty"`
	Effort      string   `json:"effort,omitempty"`
	Tools       []string `json:"tools,omitempty"`
}

// ProposalUpdates is the fact a suggestion would replace.
type ProposalUpdates struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
}

// Proposal is something an agent suggests to save. It has no effect until a
// person approves it. Kind is fact, rules, repo_rules, skill, agent or
// setup_script. Updates is set for a fact that corrects another. Replaces is
// the current text of the skill, agent, setup script or file of the same
// name ("" if there is none). Path is the repository file of an import ("" =
// written by the agent).
type Proposal struct {
	ID        int64            `json:"id"`
	Kind      string           `json:"kind"`
	Name      string           `json:"name"`
	Body      string           `json:"body"`
	Meta      ProposalMeta     `json:"meta"`
	Path      string           `json:"path"`
	Note      string           `json:"note"`
	Updates   *ProposalUpdates `json:"updates"`
	Replaces  string           `json:"replaces"`
	Task      TaskRef          `json:"task"`
	Status    string           `json:"status"`
	CreatedAt time.Time        `json:"created_at"`
}

// ProposalApprove is the body of POST /api/proposals/{id}/approve. Body and
// Name, when given, are what is saved instead of the agent's text.
type ProposalApprove struct {
	Body *string `json:"body,omitempty"`
	Name *string `json:"name,omitempty"`
}

// ProposalImport is the body of POST /api/projects/{id}/proposals/import:
// unchanged imports (kinds repo_rules and skill with a path), approved together.
// Any other kind is refused (400).
type ProposalImport struct {
	IDs []int64 `json:"ids"`
}

// ProposalFailure says why one item of an import stayed open.
type ProposalFailure struct {
	ID      int64  `json:"id"`
	Message string `json:"message"`
}

// ProposalImportResult answers it: the ones approved and the ones that failed.
type ProposalImportResult struct {
	Approved []Proposal        `json:"approved"`
	Failed   []ProposalFailure `json:"failed"`
}

// ActionTask is a task a project function ran as, with when it ended.
type ActionTask struct {
	ID    int64     `json:"id"`
	Title string    `json:"title"`
	At    time.Time `json:"at"`
}

// ProjectAction is one function of GET /api/projects/{id}/actions. RunningTask
// is set while one is queued, running or waiting; LastTask is the newest one
// that ended.
type ProjectAction struct {
	ID          string      `json:"id"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Button      string      `json:"button"`
	RunningTask *TaskRef    `json:"running_task"`
	LastTask    *ActionTask `json:"last_task"`
}

// ProjectCache is GET /api/projects/{id}/cache: one row for each worker that serves the
// project and has something of it, a clear waiting, or is too old to say. Workers with
// nothing are not listed.
type ProjectCache struct {
	Workers []CacheWorker `json:"workers"`
}

// CacheWorker is what the project takes on one worker. Mirror is the copy of the
// repository, Steps the folders of failed steps that are kept for a day. UpdateRequired
// is true for a worker that cannot report (protocol before revision 8; the sizes are 0).
// Pending is true while a clear is stored for this project and worker and not yet done;
// Online tells whether the worker is there to do it.
type CacheWorker struct {
	WorkerID       int64  `json:"worker_id"`
	Name           string `json:"name"`
	Online         bool   `json:"online"`
	UpdateRequired bool   `json:"update_required"`
	Bytes          int64  `json:"bytes"`
	MirrorBytes    int64  `json:"mirror_bytes"`
	StepBytes      int64  `json:"step_bytes"`
	Pending        bool   `json:"pending"`
	// ReportedAt is when the worker last reported its cache (null: not yet).
	ReportedAt *time.Time `json:"reported_at"`
}

// CacheClear is the body of POST /api/projects/{id}/cache/clear: WorkerID null clears
// every worker that holds something of the project. The answer is a ProjectCache.
type CacheClear struct {
	WorkerID *int64 `json:"worker_id"`
}

// WorkerStorage is GET /api/workers/{id}/storage and the answer of POST
// /api/workers/{id}/storage/clear (protocol revision 13): what each kind of thing takes on
// the whole worker, from its latest report. Items lists only the kinds that were measured,
// in the order of protocol.StorageKinds; an item with Count 0 is measured and empty, and
// the page hides it. Bytes is their sum. DockerMeasured is false when the worker did not
// measure Docker (it is down), so the page says so instead of showing nothing. Pending is
// true while a clear of the kind is stored and not done; Online tells whether the worker is
// there to do it. UpdateRequired is true for a worker older than revision 13 (Items is
// empty). ReportedAt is null before the first report.
type WorkerStorage struct {
	Items          []StorageItem `json:"items"`
	Bytes          int64         `json:"bytes"`
	Online         bool          `json:"online"`
	UpdateRequired bool          `json:"update_required"`
	DockerMeasured bool          `json:"docker_measured"`
	ReportedAt     *time.Time    `json:"reported_at"`
}

// StorageItem is one kind of WorkerStorage: mirrors, steps, logs, containers, images or
// build_cache.
type StorageItem struct {
	Kind    string `json:"kind"`
	Bytes   int64  `json:"bytes"`
	Count   int64  `json:"count"`
	Pending bool   `json:"pending"`
}

// StorageClear is the body of POST /api/workers/{id}/storage/clear: the kinds to clear.
type StorageClear struct {
	Kinds []string `json:"kinds"`
}

// ActionStart is the body of POST /api/projects/{id}/actions/{action}: the
// answer is a TaskDetail (201). 409 already_running while one is active.
type ActionStart struct {
	RepositoryID int64  `json:"repository_id"`
	Profile      string `json:"profile"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Notes        string `json:"notes"`
	// WorkerID pins the worker that runs the function (null = any).
	WorkerID *int64 `json:"worker_id"`
}

// PromptPreviewRequest is POST /api/prompts/preview: the prompt the agent of
// the step StepID of a pipeline would get, with placeholders for what only a
// task has. ProjectID 0 = no project. Draft is the step's component as it is in
// an open editor, not saved (null = the saved one).
type PromptPreviewRequest struct {
	ProjectID int64         `json:"project_id"`
	Pipeline  pipeline.Spec `json:"pipeline"`
	StepID    string        `json:"step_id"`
	Draft     *AgentInput   `json:"draft"`
}

// PromptPart is one part of a prompt in order. Source says where it comes from
// (PromptSource*); Link is where it can be edited ("" = nowhere). Fixed is true
// for a part that is written by the farm and has no place to edit it.
type PromptPart struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	Link   string `json:"link"`
	Fixed  bool   `json:"fixed"`
}

// PromptPreview answers it. Bytes is the size of the whole prompt. Model and
// Effort are what the step runs on ("" for a program without models).
type PromptPreview struct {
	Parts  []PromptPart `json:"parts"`
	Bytes  int          `json:"bytes"`
	Model  string       `json:"model"`
	Effort string       `json:"effort"`
}

// Services (protocol revision 9). A service is something an agent may use: an
// existing one (type external: the farm only passes its address and login) or one
// the worker starts for each step (type started: a Compose text). It belongs to a
// project or to a worker.

// Service types and kinds.
const (
	ServiceExternal = "external"
	ServiceStarted  = "started"
	// Kinds of an external service; for a started one Kind is a preset id or "compose".
	ServiceKindPostgres = "postgres"
	ServiceKindMySQL    = "mysql"
	ServiceKindRedis    = "redis"
	ServiceKindHTTP     = "http"
	ServiceKindSSH      = "ssh"
	ServiceKindOther    = "other"
	ServiceKindCompose  = "compose"
)

// Limits of services.
const (
	MaxServicesPerOwner  = 20
	MaxServiceFields     = 20
	MaxServiceValueBytes = 16 << 10
	MaxServiceNoteChars  = 500
	MaxServiceCompose    = 16 << 10
	MaxStartedContainers = 8
	MinServiceSecretLen  = 4
)

// ServiceField is one value of an existing service. Key is the label shown to the
// user, Env the variable the step gets. A secret's Value is always "" in answers;
// HasValue says one is saved. In a request an empty Value on a secret keeps the saved
// value of the same Key; HasValue is ignored.
type ServiceField struct {
	Key      string `json:"key"`
	Env      string `json:"env"`
	Secret   bool   `json:"secret"`
	Value    string `json:"value"`
	HasValue bool   `json:"has_value"`
}

// Service is GET /api/projects/{id}/services and /api/workers/{id}/services (bare
// arrays). UsedBy lists the projects that use it: always empty for a project's
// own service, the projects that switched the name on for a worker's.
type Service struct {
	ID        int64          `json:"id"`
	Name      string         `json:"name"`
	Type      string         `json:"type"`
	Kind      string         `json:"kind"`
	Note      string         `json:"note"`
	Fields    []ServiceField `json:"fields"`
	Compose   string         `json:"compose"`
	UsedBy    []ProjectRef   `json:"used_by"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// ServiceInput is POST (create) and PUT (replace) of a service. Type cannot change
// after creation. For a started service Fields is empty; for an existing one Compose
// is empty. Errors: 400 invalid with fields (name, fields.N.env, compose, ...).
type ServiceInput struct {
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Kind    string         `json:"kind"`
	Note    string         `json:"note"`
	Fields  []ServiceField `json:"fields"`
	Compose string         `json:"compose"`
}

// WorkerServiceChoice is a service name offered by the workers a project may use,
// with the workers that have it. On says the project switched the name on.
type WorkerServiceChoice struct {
	Name    string      `json:"name"`
	Type    string      `json:"type"`
	Kind    string      `json:"kind"`
	Note    string      `json:"note"`
	Workers []WorkerRef `json:"workers"`
	On      bool        `json:"on"`
}

// ProjectServices is what the project's Services card shows. Problems are the
// reasons a step would wait (a name clash, a switched-on name a worker lacks).
type ProjectServices struct {
	Own         []Service             `json:"own"`
	FromWorkers []WorkerServiceChoice `json:"from_workers"`
	Problems    []string              `json:"problems"`
}

// WorkerServiceNames is PUT /api/projects/{id}/worker-services: the worker service
// names the project switches on (replaces the list).
type WorkerServiceNames struct {
	Names []string `json:"names"`
}

// ServicePreset is one item of GET /api/service-presets: a started service the
// user can add with one click. Name is the suggested service name.
type ServicePreset struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Name    string `json:"name"`
	Compose string `json:"compose"`
}

// CommitAuthor is a profile commits can be made as. The email is public in git history.
type CommitAuthor struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// CommitAuthorBot is the farm's own author, used when no profile is chosen.
type CommitAuthorBot struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// CommitAuthors is GET /api/commit-authors.
type CommitAuthors struct {
	Bot     CommitAuthorBot `json:"bot"`
	Authors []CommitAuthor  `json:"authors"`
}

// CommitAuthorCreate is POST /api/commit-authors.
type CommitAuthorCreate struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// PRText is GET /api/tasks/{id}/pr-text. Edited: a person wrote it (else the
// server did). Editable: it can still change. HasPullRequest is false for a plain
// git or local repository: only the commit message is used there. Removed lists
// the kinds of things left out of the text (never the values).
type PRText struct {
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	CommitMessage  string   `json:"commit_message"`
	Edited         bool     `json:"edited"`
	Editable       bool     `json:"editable"`
	AuthorID       *int64   `json:"author_id"`
	HasPullRequest bool     `json:"has_pull_request"`
	Removed        []string `json:"removed"`
}

// PRTextEdit is the text of PUT /api/tasks/{id}/pr-text.
type PRTextEdit struct {
	Title         string `json:"title"`
	Body          string `json:"body"`
	CommitMessage string `json:"commit_message"`
}

// PRTextUpdate is PUT /api/tasks/{id}/pr-text. Text null changes the author only.
type PRTextUpdate struct {
	AuthorID *int64      `json:"author_id"`
	Text     *PRTextEdit `json:"text"`
}
