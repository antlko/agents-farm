package store

import "time"

// Rows of the schema (spec section 3). jsonb columns are raw JSON bytes.

type User struct {
	ID           int64     `db:"id"`
	CreatedAt    time.Time `db:"created_at"`
	Email        string    `db:"email"`
	Name         string    `db:"name"`
	PasswordHash string    `db:"password_hash"`
	Role         string    `db:"role"`
}

type Session struct {
	TokenHash  []byte    `db:"token_hash"`
	UserID     int64     `db:"user_id"`
	ExpiresAt  time.Time `db:"expires_at"`
	LastSeenAt time.Time `db:"last_seen_at"`
}

type Pipeline struct {
	ID        int64     `db:"id"`
	Name      string    `db:"name"`
	YAML      string    `db:"yaml"`
	Version   int       `db:"version"`
	UpdatedAt time.Time `db:"updated_at"`
}

type Project struct {
	ID                int64      `db:"id"`
	CreatedAt         time.Time  `db:"created_at"`
	Name              string     `db:"name"`
	Color             string     `db:"color"`
	Instructions      string     `db:"instructions"`
	SetupScript       string     `db:"setup_script"`
	SetupSecrets      []string   `db:"setup_secrets"` // secret names the setup script may use
	TestCommand       string     `db:"test_command"`  // read only for tasks created before round 1
	AllWorkers        bool       `db:"all_workers"`
	DefaultPipelineID *int64     `db:"default_pipeline_id"`
	MaxTasks          int        `db:"max_tasks"`
	TimeLimitS        int        `db:"time_limit_s"`
	OnNodeLost        string     `db:"on_node_lost"`
	ArchivedAt        *time.Time `db:"archived_at"`
	// Round 2. SuggestFacts is the default of the "Suggest facts" box of a new
	// task; FactsInstructions is the project's own text for it ('' = the
	// shared text 'facts').
	SuggestFacts      bool   `db:"suggest_facts"`
	FactsInstructions string `db:"facts_instructions"`
}

type Repository struct {
	ID         int64  `db:"id"`
	ProjectID  int64  `db:"project_id"`
	Name       string `db:"name"`
	URL        string `db:"url"`
	Provider   string `db:"provider"`
	BaseBranch string `db:"base_branch"`
	TokenEnc   []byte `db:"token_enc"`
	// GitAccountID links the repository to a git account (nil = none).
	GitAccountID *int64 `db:"git_account_id"`
}

type Secret struct {
	ID        int64     `db:"id"`
	ProjectID int64     `db:"project_id"`
	Name      string    `db:"name"`
	ValueEnc  []byte    `db:"value_enc"`
	UpdatedAt time.Time `db:"updated_at"`
}

type Worker struct {
	ID         int64      `db:"id"`
	CreatedAt  time.Time  `db:"created_at"`
	Name       string     `db:"name"`
	KeyHash    []byte     `db:"key_hash"`
	RevokedAt  *time.Time `db:"revoked_at"`
	Paused     bool       `db:"paused"`
	LastSeenAt *time.Time `db:"last_seen_at"`
	State      string     `db:"state"`
	Info       []byte     `db:"info"`
	Heartbeat  []byte     `db:"heartbeat"`
	Problems   []byte     `db:"problems"`
	// Slots is the number set on the dashboard (nil = never set: 1 is used).
	Slots *int `db:"slots"`
}

// EffectiveSlots is COALESCE(slots, 1): the number every part of the server
// uses (dispatch, dashboard, hello and heartbeat responses).
func (w Worker) EffectiveSlots() int {
	if w.Slots != nil && *w.Slots >= 1 {
		return *w.Slots
	}
	return 1
}

type WorkerToken struct {
	ID        int64      `db:"id"`
	TokenHash []byte     `db:"token_hash"`
	ExpiresAt time.Time  `db:"expires_at"`
	UsedAt    *time.Time `db:"used_at"`
	WorkerID  *int64     `db:"worker_id"`
}

type Task struct {
	ID             int64      `db:"id"`
	CreatedAt      time.Time  `db:"created_at"`
	ProjectID      int64      `db:"project_id"`
	RepositoryID   int64      `db:"repository_id"`
	CreatedBy      *int64     `db:"created_by"`
	Title          string     `db:"title"`
	Description    string     `db:"description"`
	DoneWhen       string     `db:"done_when"`
	BaseBranch     string     `db:"base_branch"`
	WorkerID       *int64     `db:"worker_id"`
	OnNodeLost     string     `db:"on_node_lost"`
	TimeLimitS     int        `db:"time_limit_s"`
	PipelineName   string     `db:"pipeline_name"`
	Pipeline       []byte     `db:"pipeline"`
	Status         string     `db:"status"`
	HumanReason    *string    `db:"human_reason"`
	FailureCode    *string    `db:"failure_code"`
	FailureMessage *string    `db:"failure_message"`
	CurrentStepID  *int64     `db:"current_step_id"`
	BaseSHA        *string    `db:"base_sha"`
	PatchPath      *string    `db:"patch_path"`
	PatchSHA256    *string    `db:"patch_sha256"`
	Additions      int        `db:"additions"`
	Deletions      int        `db:"deletions"`
	TestsChanged   bool       `db:"tests_changed"`
	ApproveAt      *time.Time `db:"approve_at"`
	Branch         *string    `db:"branch"`
	HeadSHA        *string    `db:"head_sha"`
	PRURL          *string    `db:"pr_url"`
	StartedAt      *time.Time `db:"started_at"`
	FinishedAt     *time.Time `db:"finished_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
	// Round 2. SuggestFacts: the last agent step asks for facts. Action is the
	// project function id ('' = a normal task).
	SuggestFacts bool   `db:"suggest_facts"`
	Action       string `db:"action"`
	// Migration 0016. The text a person edited for the pull request ("" = the
	// server writes it) and the commit author chosen (nil = the farm's own).
	// SaveTask never writes these columns: SetPRText and SetCommitAuthor do.
	CommitAuthorID *int64 `db:"commit_author_id"`
	PRTitle        string `db:"pr_title"`
	PRBody         string `db:"pr_body"`
	CommitMessage  string `db:"commit_message"`
}

// CommitAuthor is a row of commit_authors.
type CommitAuthor struct {
	ID        int64     `db:"id"`
	CreatedAt time.Time `db:"created_at"`
	Name      string    `db:"name"`
	Email     string    `db:"email"`
}

type Step struct {
	ID               int64      `db:"id"`
	TaskID           int64      `db:"task_id"`
	Position         int        `db:"position"`
	Key              string     `db:"key"`
	Type             string     `db:"type"`
	Name             string     `db:"name"`
	Status           string     `db:"status"`
	Attempt          int        `db:"attempt"`
	LoopsUsed        int        `db:"loops_used"`
	Slots            int        `db:"slots"`
	QueuedAt         *time.Time `db:"queued_at"`
	WorkerID         *int64     `db:"worker_id"`
	LeaseExpiresAt   *time.Time `db:"lease_expires_at"`
	ReservedWorkerID *int64     `db:"reserved_worker_id"`
	Phase            *string    `db:"phase"`
}

type StepRun struct {
	ID           int64      `db:"id"`
	StepID       int64      `db:"step_id"`
	Attempt      int        `db:"attempt"`
	WorkerID     *int64     `db:"worker_id"`
	Status       string     `db:"status"`
	StartedAt    *time.Time `db:"started_at"`
	FinishedAt   *time.Time `db:"finished_at"`
	DurationS    *int       `db:"duration_s"`
	LostS        int        `db:"lost_s"` // seconds spent lost, not charged to the time budget
	ExitCode     *int       `db:"exit_code"`
	ReasonCode   *string    `db:"reason_code"`
	Message      *string    `db:"message"`
	Review       []byte     `db:"review"`
	Question     *string    `db:"question"`
	Answer       *string    `db:"answer"`
	PeakRAMMB    *int       `db:"peak_ram_mb"`
	Usage        []byte     `db:"usage"`
	PatchPath    *string    `db:"patch_path"`
	PatchSHA256  *string    `db:"patch_sha256"`
	LogPath      *string    `db:"log_path"`
	LogSize      int64      `db:"log_size"`
	LogTruncated bool       `db:"log_truncated"`
	// Report is the agent's markdown report; ReportSource is "file" or
	// "final_message". Model is the model the agent said it used.
	Report       *string `db:"report"`
	ReportSource *string `db:"report_source"`
	Model        *string `db:"model"`
	// Round 3. Files is the file right of the component when the step was handed
	// out (read, scratch, keep; '' = started before round 3) and MayAsk whether it
	// could end with a question (nil = started before round 3). Both are written
	// once, so a later change of the component does not touch a running step.
	Files  string `db:"files"`
	MayAsk *bool  `db:"may_ask"`
}

type Note struct {
	ID        int64     `db:"id"`
	CreatedAt time.Time `db:"created_at"`
	TaskID    int64     `db:"task_id"`
	Kind      string    `db:"kind"`
	StepKey   string    `db:"step_key"`
	Body      string    `db:"body"`
}

type TaskEvent struct {
	At      time.Time `db:"at"`
	Status  string    `db:"status"`
	StepKey string    `db:"step_key"`
	Text    string    `db:"text"`
}

type SecretLog struct {
	At         time.Time `db:"at"`
	SecretName string    `db:"secret_name"`
	TaskID     *int64    `db:"task_id"`
	StepKey    *string   `db:"step_key"`
	Attempt    int       `db:"attempt"`
	WorkerID   *int64    `db:"worker_id"`
	WorkerName *string   `db:"worker_name"`
}

// GitAccount is a connected GitHub or GitLab account. TokenEnc is sealed with
// crypt.GitAccountAAD(ID); it is empty only inside the transaction that
// creates the account.
type GitAccount struct {
	ID         int64      `db:"id"`
	CreatedAt  time.Time  `db:"created_at"`
	Provider   string     `db:"provider"`
	BaseURL    string     `db:"base_url"`
	Name       string     `db:"name"`
	Username   string     `db:"username"`
	TokenEnc   []byte     `db:"token_enc"`
	CheckedAt  *time.Time `db:"checked_at"`
	CheckError string     `db:"check_error"`
}

// GitAccountUse is a project that links one of its repositories to an account.
type GitAccountUse struct {
	ProjectID int64  `db:"project_id"`
	Name      string `db:"name"`
	Archived  bool   `db:"archived"`
}

// ProjectSkill is one text file of guidance attached to steps by name.
type ProjectSkill struct {
	ID          int64     `db:"id"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
	ProjectID   int64     `db:"project_id"`
	Name        string    `db:"name"`
	Description string    `db:"description"`
	Body        string    `db:"body"`
	// Round 2. Offer: every step that runs an agent is told the skill exists.
	// SourcePath is the repository file an unchanged import came from ('' =
	// written in the farm); SourceTaskID the task that suggested it.
	Offer        bool   `db:"offer"`
	SourcePath   string `db:"source_path"`
	SourceTaskID *int64 `db:"source_task_id"`
}

// Artifact is a screenshot an agent step uploaded. Path is built by the
// server from ids and the hash, never from Name.
type Artifact struct {
	ID          int64     `db:"id"`
	CreatedAt   time.Time `db:"created_at"`
	TaskID      int64     `db:"task_id"`
	StepID      int64     `db:"step_id"`
	Attempt     int       `db:"attempt"`
	Name        string    `db:"name"`
	ContentType string    `db:"content_type"`
	Size        int64     `db:"size"`
	SHA256      string    `db:"sha256"`
	Path        string    `db:"path"`
}
