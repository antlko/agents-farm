package dto_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/farmfiles"
	"agent-farm/internal/pipeline"
)

var update = flag.Bool("update", false, "rewrite golden files")

func ptr[T any](v T) *T { return &v }

var t0 = time.Date(2026, 12, 22, 14, 32, 0, 0, time.UTC)

// golden marshals v, compares it with testdata/<name>.json (-update rewrites
// it) and strictly decodes the file back, so a renamed or dropped field fails.
// The TS side (web-ui/src/api/types.test.ts) type-checks the same files.
func golden[T any](t *testing.T, name string, v T) {
	t.Helper()
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", name+".json")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test . -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from golden file\n got: %s\nwant: %s", name, got, want)
	}
	var back T
	dec := json.NewDecoder(bytes.NewReader(want))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&back); err != nil {
		t.Fatalf("decode golden %s: %v", name, err)
	}
	again, _ := json.MarshalIndent(back, "", "  ")
	if !bytes.Equal(append(again, '\n'), want) {
		t.Fatalf("%s does not round-trip", name)
	}
}

func spec() pipeline.Spec {
	s, errs := pipeline.Parse(pipeline.Seeds()[0].YAML)
	if len(errs) != 0 {
		panic(errs)
	}
	s.Steps[0].Needs = []string{"docker"}
	s.Steps[0].Secrets = []string{"STRIPE_TEST_KEY"}
	s.Steps[0].Skills = []string{"style-guide"}
	s.Steps[0].Model, s.Steps[0].Effort, s.Steps[0].Asks = "opus", "high", "once"
	s.Steps[0].Component = "coder-2"
	no := false
	s.Steps[0].Browser = &no
	return *s
}

func warnings() []pipeline.Warning {
	return []pipeline.Warning{{Line: 5, Step: "pr", Field: "type", Code: pipeline.WarnPushWithoutApproval,
		Message: "'Pull request' runs without your approval: the branch is pushed as soon as the steps before it pass."}}
}

func row() dto.TaskRow {
	return dto.TaskRow{
		ID: 127, Title: "Card spending limits", Subtitle: "Round 2 of 3",
		Project: dto.ProjectRef{ID: 1, Name: "payments", Color: "#4C66F0"}, Status: "failed",
		HumanReason: ptr("approval"), FailureCode: ptr("round_limit"), StageLabel: "Tests, running",
		Segments:  []string{"passed", "running", "waiting", "failed", "pending", "skipped"},
		Additions: 214, Deletions: 38, Worker: &dto.WorkerRef{ID: 3, Name: "pve-vm"},
		PRURL: ptr("https://github.com/acme/payments/pull/84"), Branch: ptr("farm/task-127-card-limits"), UpdatedAt: t0,
		StartedAt: &t0, FinishedAt: &t0, RunTimeS: 840,
	}
}

func TestGoldenSession(t *testing.T) {
	golden(t, "session", dto.SessionResponse{State: "signed_in", User: &dto.User{ID: 1, Email: "a@example.com", Name: "Ann"}, PublicURL: "https://farm.example.ts.net", Version: "0.1.0"})
	golden(t, "session_signed_out", dto.SessionResponse{State: "signed_out", PublicURL: "http://localhost:8080", Version: "dev"})
	golden(t, "setup_request", dto.SetupRequest{SetupCode: "abc", Email: "a@example.com", Name: "Ann", Password: "correct horse"})
	golden(t, "login_request", dto.LoginRequest{Email: "a@example.com", Password: "pw"})
	golden(t, "password_request", dto.PasswordRequest{Current: "a", New: "b"})
	golden(t, "error", dto.ErrorBody{Error: "invalid", Message: "Fix the name.", Fields: map[string]string{"name": "Required"}})
}

func TestGoldenOverviewAndTasks(t *testing.T) {
	c := dto.Counter{Count: 2, Since: &t0, Series: []int{0, 0, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2}}
	golden(t, "overview", dto.Overview{
		Counters: dto.Counters{NeedsHuman: c, Failed: c, Running: c, Queued: c},
		Alerts: []dto.Alert{{ID: "3f2a9c1d5e7b4a60", Read: false, Code: "low_disk", Severity: "error", Title: "Low disk space", Detail: "office-linux, 6 GB left",
			Fix: "farm-node clean", WorkerID: ptr(int64(3)), Since: t0}},
	})
	golden(t, "task_list", dto.TaskList{Items: []dto.TaskRow{row()}, Total: 31,
		StatusCounts: dto.StatusCounts{All: 31, NeedsHuman: 2, Failed: 1, Running: 3, Queued: 4, Completed: 20, Canceled: 1}})

	run := dto.StepRun{Attempt: 1, Worker: &dto.WorkerRef{ID: 3, Name: "pve-vm"}, Status: "passed", StartedAt: &t0, FinishedAt: &t0,
		DurationS: ptr(300), ExitCode: ptr(0), ReasonCode: ptr("usage_limit"), Message: ptr("m"),
		Review: &dto.Review{Verdict: "ok", Remarks: ""}, Question: ptr("q"), Answer: ptr("a"), LogSize: 18233, LogTruncated: true,
		Model: ptr("claude-opus-4-7")}
	rep := &dto.Report{Title: "Added card limits", Body: "## Summary\nDone.", Details: "More text.", Source: "file", StepKey: "code", Attempt: 1, At: t0}
	golden(t, "task_detail", dto.TaskDetail{
		TaskRow: row(), Description: "Add limits", DoneWhen: "Tests pass",
		Repository: dto.RepositoryRef{ID: 5, Name: "payments", URL: "https://github.com/acme/payments", Provider: "github", BaseBranch: "main"},
		BaseSHA:    ptr("0123abc"), PipelineName: "Default", Pipeline: spec(), OnNodeLost: "ask", TimeLimitS: 7200,
		WorkerPin: &dto.WorkerRef{ID: 3, Name: "pve-vm"}, QueueReason: ptr("Starts when windows is free"), FailureMsg: ptr("Tests failed 4 times, agent stopped"),
		Question:  ptr("How long?"),
		Questions: []dto.Question{{Title: "How long?", Details: "I checked the config.", Options: []string{"1 hour", "2 hours"}, Recommended: ptr(1)}},
		Report:    rep, Plan: &dto.Report{Title: "Plan", Body: "## Steps\n1. X", Details: "", Source: "final_message", StepKey: "plan", Attempt: 1, At: t0},
		Artifacts:   []dto.Artifact{{ID: 7, Name: "after.png", ContentType: "image/png", Size: 2048, StepKey: "code", Attempt: 1}},
		PatchSHA256: ptr("ab12"), TestsChanged: true, Tokens: dto.Tokens{Input: 10, Output: 20, CostUSD: 0.42, Models: []dto.ModelTokens{
			{Model: "claude-opus-4-7", Split: true, Input: 4, CacheRead: 5, CacheWrite: 1, Output: 15, Reasoning: 3, CostUSD: 0.4},
			{Model: "", Split: false, Input: 6, Output: 5, CostUSD: 0.02}}},
		Steps: []dto.StepDetail{{ID: 456, Key: "code", Type: "agent", Name: "Code", Profile: "claude", Status: "passed", Attempt: 2,
			LoopsUsed: 1, Phase: ptr("agent"), IdleS: ptr(9), Runs: []dto.StepRun{run}, Blocking: true, Component: "Coder 2.0", Files: "keep",
			MachineRuns: []dto.MachineRun{{Attempt: 2, Machine: &dto.LLMRef{ID: 50, Name: "gaming-pc"}, MachineName: "gaming-pc", Model: "qwen3-coder-30b",
				Replaced: []string{"gpt-oss-20b"}, Status: "done", Message: "", StartedAt: t0, FinishedAt: &t0, DurationS: ptr(48)}}},
			{ID: 457, Key: "look", Type: "check", Name: "Look at the site", Profile: "claude", Status: "passed", Attempt: 1,
				Runs: []dto.StepRun{run}, Blocking: false, FoundProblems: true, Component: "Tester", Files: "scratch", MachineRuns: []dto.MachineRun{}}},
		Events:  []dto.TimelineEvent{{At: t0, Status: "running", StepKey: "code", Text: "Agent started"}},
		Actions: []string{"approve", "send_back", "cancel"},
		Action:  "", SuggestFacts: true, Proposals: []dto.Proposal{proposalFull()},
		EarlierReports: []dto.Report{{Title: "What we have", Body: "## Summary\nRead.", Details: "", Source: "file", StepKey: "research", Attempt: 1, At: t0}},
		RetryFrom:      []string{"plan", "code"}, CommitAuthorID: ptr(int64(3)), RetryMessages: []dto.RetryMessage{{At: t0, Text: "Also cover empty cards"}},
	})
	golden(t, "create_task_request", dto.CreateTaskRequest{ProjectID: 1, RepositoryID: 5, BaseBranch: "main", Description: "Add limits", DoneWhen: "",
		PipelineName: "Default", Pipeline: spec(), WorkerID: ptr(int64(3)), OnNodeLost: "ask", TimeLimitS: 7200, SuggestFacts: ptr(false), CommitAuthorID: ptr(int64(2))})
	golden(t, "create_task_request_default_facts", dto.CreateTaskRequest{ProjectID: 1, RepositoryID: 5, BaseBranch: "main", Description: "Add limits",
		PipelineName: "Default", Pipeline: spec(), OnNodeLost: "ask", TimeLimitS: 7200})
	golden(t, "preview_request", dto.PreviewRequest{ProjectID: 1, RepositoryID: 5, Pipeline: spec(), WorkerID: ptr(int64(3))})
	golden(t, "preview_response", dto.PreviewResponse{State: "blocked", Text: "First step runs on pve-vm.",
		BlockedSteps: []dto.BlockedStep{{StepID: "review", Field: "slots", Text: "No worker can run Review"}}, Warnings: warnings(),
		Workers: []dto.PreviewWorker{{ID: 3, Name: "pve-vm", Code: "ok", Text: "Free now"}}})
	golden(t, "approve_request", dto.ApproveRequest{PatchSHA256: "ab12", Step: "approve"})
	golden(t, "approve_request_no_changes", dto.ApproveRequest{})
	golden(t, "text_request", dto.TextRequest{Text: "Please also handle X"})
	golden(t, "answer_request_text", dto.AnswerRequest{Text: ptr("Use 2 hours")})
	golden(t, "answer_request_answers", dto.AnswerRequest{Answers: []string{"1 hour", "Decide yourself"}})
	golden(t, "question", dto.Question{Title: "How long?", Details: "I checked the config.", Options: []string{"1 hour", "2 hours"}, Recommended: ptr(1)})
	golden(t, "question_minimal", dto.Question{Title: "How long?", Details: "", Options: []string{}, Recommended: nil})
	golden(t, "report", dto.Report{Title: "Added card limits", Body: "## Summary\nDone.", Details: "", Source: "file", StepKey: "code", Attempt: 2, At: t0})
	golden(t, "artifact", dto.Artifact{ID: 7, Name: "after.png", ContentType: "image/png", Size: 2048, StepKey: "code", Attempt: 1})
	golden(t, "worker_lost_request", dto.WorkerLostRequest{Action: "retry"})
	golden(t, "retry_request", dto.RetryRequest{From: "plan", Text: "Also cover empty cards", Pipeline: ptr(spec()), TimeLimitS: 14400})
	golden(t, "retry_request_plain", dto.RetryRequest{})
	golden(t, "log_times", dto.LogTimes{Times: [][2]int64{{0, 1767139200}, {5120, 1767139203}}})
	golden(t, "log_times_empty", dto.LogTimes{Times: [][2]int64{}})
	golden(t, "task_diff", dto.TaskDiff{BaseSHA: "0123abc", PatchSHA256: "ab12", Files: []dto.DiffFile{
		{Path: "a_test.go", OldPath: ptr("old_test.go"), Status: "renamed", Additions: 3, Deletions: 1, IsTest: true, Binary: false, Patch: "@@ -1 +1 @@\n", Truncated: true}}})
}

func TestGoldenProjectsAndPipelines(t *testing.T) {
	golden(t, "project", dto.Project{ID: 1, Name: "payments", Color: "#4C66F0", Instructions: "Be careful", SetupScript: "set -e\nmake deps", SetupSecrets: []string{"NPM_TOKEN"},
		AllWorkers: false, WorkerIDs: []int64{3, 4}, DefaultPipelineID: ptr(int64(1)), MaxTasks: 3, TimeLimitS: 7200, OnNodeLost: "ask",
		Repositories: []dto.Repository{{ID: 5, Name: "payments", URL: "https://github.com/acme/payments", Provider: "github", BaseBranch: "main", HasToken: true, GitAccountID: ptr(int64(2))}},
		Secrets:      []dto.SecretInfo{{Name: "STRIPE_TEST_KEY", UpdatedAt: t0}},
		Skills:       []dto.SkillInfo{{Name: "style-guide", Description: "How we write code", UpdatedAt: t0, Offer: true, SourcePath: ".claude/skills/style-guide/SKILL.md", SourceTask: &dto.TaskRef{ID: 40, Title: "Set up project"}}}, ActiveTasks: 2,
		SuggestFacts: true, FactsInstructions: "Write in Russian.", FactsInstructionsDefault: "Suggest at most 3 facts ...", OpenProposals: 4})
	golden(t, "create_project_request", dto.CreateProjectRequest{Name: "payments", Color: "#4C66F0", Instructions: "x", SetupScript: "a", SetupSecrets: []string{"NPM_TOKEN"},
		AllWorkers: true, WorkerIDs: []int64{3}, DefaultPipelineID: ptr(int64(1)), MaxTasks: 3, TimeLimitS: 7200, OnNodeLost: "ask",
		Repositories: []dto.RepositoryInput{{URL: "https://github.com/acme/payments", BaseBranch: "main", Token: "ghp_x", GitAccountID: ptr(int64(2))}},
		Secrets:      []dto.SecretInput{{Name: "STRIPE_TEST_KEY", Value: "sk_test"}}})
	golden(t, "project_patch", dto.ProjectPatch{Name: ptr("n"), Color: ptr("#fff"), Instructions: ptr("i"), SetupScript: ptr("s"), SetupSecrets: []string{"A"},
		AllWorkers: ptr(false), WorkerIDs: []int64{1}, DefaultPipelineID: ptr(int64(2)), MaxTasks: ptr(2), TimeLimitS: ptr(3600), OnNodeLost: ptr("wait"),
		SuggestFacts: ptr(false), FactsInstructions: ptr("")})
	golden(t, "repository_input", dto.RepositoryInput{URL: "https://x/y", BaseBranch: "main", Token: "t", GitAccountID: ptr(int64(2))})
	golden(t, "repository_input_no_account", dto.RepositoryInput{URL: "https://x/y", BaseBranch: "main", Token: "", GitAccountID: nil})
	golden(t, "repository_patch", dto.RepositoryPatch{URL: ptr("https://x/y"), BaseBranch: ptr("dev"), Token: ptr(""), GitAccountID: ptr(int64(0))})
	golden(t, "repo_check_request", dto.RepoCheckRequest{URL: "https://x/y", Token: "t", RepositoryID: ptr(int64(5)), GitAccountID: ptr(int64(2))})
	golden(t, "repo_check_response", dto.RepoCheckResponse{OK: true, Provider: "github", Branches: []string{"main", "dev"}, DefaultBranch: "main",
		Message: "The farm can read this repository. It could not confirm that it can push.", CanRead: true, CanWrite: ptr(true)})
	golden(t, "repo_check_response_unsure", dto.RepoCheckResponse{OK: true, Provider: "git", Branches: []string{"main"}, DefaultBranch: "main",
		Message: "The farm can read this repository. It could not confirm that it can push.", CanRead: true, CanWrite: nil})
	golden(t, "skill_info", dto.SkillInfo{Name: "style-guide", Description: "How we write code", UpdatedAt: t0, Offer: false, SourcePath: "", SourceTask: nil})
	golden(t, "skill", dto.Skill{Name: "style-guide", Description: "How we write code", Body: "---\ndescription: How we write code\n---\n# Style\n", UpdatedAt: t0,
		Offer: true, SourcePath: ".claude/skills/style-guide/SKILL.md", SourceTask: &dto.TaskRef{ID: 40, Title: "Set up project"}})
	golden(t, "skill_input", dto.SkillInput{Body: "# Style\n"})
	golden(t, "skill_input_offer", dto.SkillInput{Body: "# Style\n", Offer: ptr(true)})
	golden(t, "secret_value", dto.SecretValue{Value: "abcd"})
	golden(t, "secret_log_row", dto.SecretLogRow{At: t0, SecretName: "STRIPE_TEST_KEY", TaskID: ptr(int64(127)), StepKey: ptr("code"), Attempt: 1, Worker: &dto.WorkerRef{ID: 3, Name: "pve-vm"}})
	golden(t, "pipeline", dto.Pipeline{ID: 1, Name: "Default", Description: spec().Description, YAML: pipeline.Seeds()[0].YAML, Version: 2, Spec: spec(), Warnings: warnings(), UpdatedAt: t0})
	golden(t, "pipeline_create", dto.PipelineCreate{YAML: "name: X\n"})
	golden(t, "pipeline_update", dto.PipelineUpdate{YAML: "name: X\n", Version: 2})
	golden(t, "validate_request", dto.ValidateRequest{YAML: "name: X\n"})
	s := spec()
	ranges := []pipeline.StepRange{{ID: "code", Index: 0, Start: 4, End: 4}, {ID: "review", Index: 1, Start: 5, End: 5}}
	golden(t, "validate_response_ok", dto.ValidateResponse{OK: true, Errors: []pipeline.Error{}, Spec: &s, Ranges: ranges, Warnings: warnings()})
	golden(t, "validate_response_errors", dto.ValidateResponse{OK: false, Errors: []pipeline.Error{{Line: 3, Step: "code", Field: "modle", Message: "bad"}}, Spec: nil,
		Ranges: []pipeline.StepRange{}, Warnings: []pipeline.Warning{}})
	broken := spec()
	broken.Steps[1].Profile = ""
	ruleErrs := []pipeline.Error{{Line: 5, Step: "review", Field: "profile", Message: "The reviewer step 'review' needs a profile, for example: profile: claude"}}
	golden(t, "validate_response_rule_errors", dto.ValidateResponse{OK: false, Errors: ruleErrs, Spec: &broken, Ranges: ranges, Warnings: []pipeline.Warning{}})
	golden(t, "edit_request", dto.EditRequest{YAML: pipeline.Seeds()[0].YAML, Spec: s})
	golden(t, "edit_response", dto.EditResponse{OK: true, YAML: pipeline.Seeds()[0].YAML, Errors: []pipeline.Error{}, Spec: &s, Ranges: ranges, Warnings: warnings()})
	golden(t, "edit_response_rule_errors", dto.EditResponse{OK: false, YAML: "name: X\n", Errors: ruleErrs, Spec: &broken, Ranges: ranges, Warnings: []pipeline.Warning{}})
	golden(t, "edit_response_errors", dto.EditResponse{OK: false, YAML: "name: X\n", Errors: []pipeline.Error{{Line: 1, Message: "The pipeline has no 'steps:' list."}}, Spec: nil,
		Ranges: []pipeline.StepRange{}, Warnings: []pipeline.Warning{}})
}

func TestGoldenWorkersAndEvents(t *testing.T) {
	pct42, cents, cap := 42.0, int64(1250), int64(5000)
	golden(t, "worker", dto.Worker{ID: 3, Name: "pve-vm", Status: "working", StatusText: "Card spending limits, 1 more", LastSeenAt: &t0, PausedBy: ptr("dashboard"),
		SlotsTotal: 4, SlotsUsed: 3, OS: "linux", Arch: "arm64", Cores: 8, RAMTotalMB: 16000, RAMFreeMB: ptr(9200), RAMCacheMB: ptr(5200), DiskFreeMB: ptr(62400),
		NodeVersion: "0.1.0", Capabilities: []string{"docker"}, SlotsFit: ptr(2),
		Profiles: []dto.ProfileInfo{{Name: "claude", Harness: "claude", Model: "", Version: "2.1.x", Auth: "api_key", Status: "limit_reached", AvailableAt: &t0,
			Limits: &dto.ProfileLimits{ObservedAt: t0, Windows: []dto.LimitWindow{
				{Kind: "session", Percent: &pct42, Status: "ok", ResetsAt: &t0},
				{Kind: "weekly_model", Label: "Opus", Percent: nil, Status: "", ResetsAt: nil}},
				Extra: &dto.ExtraUsage{InUse: true, UsedCents: &cents, LimitCents: &cap, Currency: "USD"}}},
			{Name: "local-qwen3-30b", Harness: "opencode", Model: "qwen3-30b", Version: "1.2.x", Auth: "none", Status: "ready", Local: true, Machine: "gpu-box"}},
		Cost:       dto.WorkerCost{Last24hUSD: 3.5, Last7dUSD: 21.25},
		Problems:   []dto.Problem{{Code: "docker_down", Message: "Docker is not running", Fix: "Start Docker Desktop", Blocking: true, Since: t0}},
		Running:    []dto.RunningStep{{TaskID: 127, Title: "Card limits", StepName: "Code", Phase: "agent", Slots: 2, RunningS: 1080, IdleS: 9}},
		CanInstall: true, Instructions: []dto.WorkerInstruction{
			{ID: 12, Kind: dto.InstructionAddLocal, Profile: "local-qwen3-30b", Machine: "gpu-box", Model: "qwen3-30b", State: dto.InstructionDone, CreatedAt: t0, FinishedAt: &t0},
			{ID: 13, Kind: dto.InstructionRemoveLocal, Profile: "local-old", State: dto.InstructionFailed, Message: "Docker is not running on this worker.", CreatedAt: t0, FinishedAt: &t0},
			{ID: 14, Kind: dto.InstructionAddLocal, Profile: "local-gpt-oss-20b", Machine: "gpu-box", Model: "gpt-oss-20b", State: dto.InstructionPending, CreatedAt: t0}}})
	golden(t, "worker_local_model_input", dto.WorkerLocalModelInput{MachineID: 7, Model: "qwen3-30b"})
	golden(t, "alerts_read", dto.AlertsRead{IDs: []string{"3f2a9c1d5e7b4a60"}})
	golden(t, "worker_patch", dto.WorkerPatch{Name: ptr("new-name"), Slots: ptr(3)})
	golden(t, "worker_update_required", dto.Worker{ID: 4, Name: "old-vm", Status: "needs_attention",
		StatusText: "Update this worker: it runs an older farm-node and gets no new tasks.", SlotsTotal: 1, OS: "linux", Arch: "amd64", NodeVersion: "0.1.0",
		Capabilities: []string{}, Profiles: []dto.ProfileInfo{}, Problems: []dto.Problem{}, Running: []dto.RunningStep{}, Instructions: []dto.WorkerInstruction{},
		SlotsFit: nil, UpdateRequired: true, UpdateCommand: "curl -fsSL https://farm.example.ts.net/install.sh | sh"})
	golden(t, "worker_outdated", dto.Worker{ID: 5, Name: "round1-vm", Status: "idle", StatusText: "Ready for a task", SlotsTotal: 2, OS: "linux", Arch: "arm64", NodeVersion: "0.2.0",
		Capabilities: []string{"docker"}, Profiles: []dto.ProfileInfo{}, Problems: []dto.Problem{}, Running: []dto.RunningStep{}, Instructions: []dto.WorkerInstruction{},
		Outdated: true, OutdatedText: "An update is available. Until then this worker does not run steps with special file rights, such as Research.", UpdateCommand: "curl -fsSL https://farm.example.ts.net/install.sh | sh"})
	golden(t, "commit_authors", dto.CommitAuthors{Bot: dto.CommitAuthorBot{Name: "Agent Farm", Email: "agent-farm@example.com"},
		Authors: []dto.CommitAuthor{{ID: 2, Name: "Ann Example", Email: "ann@example.com"}}})
	golden(t, "commit_authors_empty", dto.CommitAuthors{Bot: dto.CommitAuthorBot{Name: "Agent Farm", Email: "agent-farm@example.com"}, Authors: []dto.CommitAuthor{}})
	golden(t, "commit_author_create", dto.CommitAuthorCreate{Name: "Ann Example", Email: "ann@example.com"})
	golden(t, "pr_text", dto.PRText{Title: "Add limits", Body: "## Task\n\nAdd limits\n\nCreated by Agent Farm (task #7).", CommitMessage: "Add limits\n\n## Task\n\nAdd limits",
		Edited: true, Editable: true, AuthorID: ptr(int64(2)), HasPullRequest: true, Removed: []string{"address", "email"}})
	golden(t, "pr_text_generated", dto.PRText{Title: "Add limits", Body: "", CommitMessage: "Add limits", Edited: false, Editable: false, AuthorID: nil, HasPullRequest: false, Removed: []string{}})
	golden(t, "pr_text_update", dto.PRTextUpdate{AuthorID: ptr(int64(2)), Text: &dto.PRTextEdit{Title: "Add limits", Body: "Body", CommitMessage: "Add limits\n\nBody"}})
	golden(t, "pr_text_update_author_only", dto.PRTextUpdate{AuthorID: nil, Text: nil})
	golden(t, "git_account", dto.GitAccount{ID: 2, Provider: "gitlab", BaseURL: "https://gitlab.example.com", Name: "work gitlab", Username: "ann",
		CheckedAt: &t0, CheckError: "", Repositories: 3})
	golden(t, "git_account_error", dto.GitAccount{ID: 3, Provider: "github", BaseURL: "https://github.com", Name: "personal", Username: "ann",
		CheckedAt: nil, CheckError: "GitHub rejected the token (401).", Repositories: 0})
	golden(t, "git_account_create", dto.GitAccountCreate{Provider: "github", BaseURL: "https://github.com", Name: "personal", Token: "github_pat_x"})
	golden(t, "git_account_patch", dto.GitAccountPatch{Name: ptr("renamed"), Token: ptr("glpat-x")})
	golden(t, "git_repo", dto.GitRepo{FullName: "acme/payments", Owner: "acme", URL: "https://github.com/acme/payments", DefaultBranch: "main", Private: true, CanPush: ptr(true)})
	golden(t, "git_repo_unknown_push", dto.GitRepo{FullName: "acme/web", Owner: "acme", URL: "https://github.com/acme/web", DefaultBranch: "develop", Private: false, CanPush: nil})
	golden(t, "worker_token_created", dto.WorkerTokenCreated{ID: 9, Token: "reg_abc", ExpiresAt: t0, Command: "curl -fsSL https://farm/install.sh | sh -s -- --token reg_abc"})
	golden(t, "worker_token_status", dto.WorkerTokenStatus{Status: "used", Worker: &dto.WorkerRef{ID: 3, Name: "pve-vm"}})
	golden(t, "hint_task", dto.HintTask{ID: 127})
	golden(t, "hint_log", dto.HintLog{TaskID: 127, StepID: 456, Attempt: 2, Size: 18233})
}

func TestConstants(t *testing.T) {
	// The UI compares against these literals; keep them in step with types.ts.
	if dto.ErrInUse != "in_use" || dto.ErrAlreadyDecided != "already_decided" || dto.ErrCannotEdit != "cannot_edit" || dto.ErrAlreadyRunning != "already_running" ||
		dto.PromptSourceRules != "rules" || dto.PromptSourceFarm != "farm" || dto.ProposalProposed != "proposed" || dto.AgentComponent != "component" || dto.MemoryPageSize != 20 {
		t.Fatal("round 2 constant changed")
	}
	if dto.SessionCookie != "farm_session" || dto.EligOK != "ok" || dto.TaskNeedsHuman != "needs_human" ||
		dto.StepSkipped != "skipped" || dto.SegSkipped != "skipped" || dto.ProviderGitLab != "gitlab" || dto.EligUpdateRequired != "update_required" ||
		dto.FailBlocked != "blocked" || dto.FailNoPlan != "no_plan" || dto.FailSkillMissing != "skill_missing" ||
		dto.AlertWorkerUpdateRequired != "worker_update_required" || dto.ErrGitAccountInUse != "git_account_in_use" ||
		dto.HeaderTruncated != "X-Farm-Truncated" {
		t.Fatal("constant changed")
	}
}

func TestRound3Constants(t *testing.T) {
	if dto.ErrFarmChanged != "farm_changed" || dto.FailComponentMissing != "component_missing" || dto.FailNoReport != "no_report" || dto.AlertTextOutdated != "text_outdated" ||
		dto.FarmFilesZIP != "zip" || dto.FarmFilesRepoSource != "repository" || dto.MaxFarmFilesZIP != 2<<20 || dto.MaxFarmFilesApply != 12<<20 {
		t.Fatal("round 3 constant changed")
	}
	if dto.AgentComponent != agents.KindComponent || dto.AgentHelper != agents.KindHelper || dto.AgentBuiltin != agents.SourceBuiltin ||
		dto.AgentFarm != agents.SourceFarm || dto.AgentProject != agents.SourceProject {
		t.Fatal("agent values differ from package agents")
	}
}

func proposal() dto.Proposal {
	return dto.Proposal{ID: 7, Kind: "fact", Name: "", Body: "Migrations run with make migrate.", Meta: dto.ProposalMeta{}, Path: "", Note: "",
		Updates: &dto.ProposalUpdates{ID: 12, Body: "Migrations run with make db."}, Replaces: "", Task: dto.TaskRef{ID: 44, Title: "Fix the seed"},
		Status: "proposed", CreatedAt: t0}
}

// proposalFull has every field filled, for the TypeScript drift check.
func proposalFull() dto.Proposal {
	p := proposal()
	p.Kind, p.Name, p.Path, p.Note, p.Replaces = "agent", "db-expert", ".claude/agents/db-expert.md", "A narrow job", "The old text."
	p.Meta = dto.ProposalMeta{Title: "DB expert", Description: "Schema questions", Model: "claude-sonnet-5-6", Effort: "medium", Tools: []string{"Read", "Grep"}}
	return p
}

// fullStep is a check step with every field filled.
func fullStep() pipeline.Step {
	f := false
	return pipeline.Step{ID: "look", Type: "check", Component: "tester-2", Name: "Look at the site", Profile: "claude", Worker: "macbook", Machine: "gaming-pc", Prompt: "Open the site.", Run: "./deploy.sh", Slots: 1,
		Needs: []string{"browser"}, Secrets: []string{"TEST_USER"}, OnFail: &pipeline.OnFail{Goto: "code", Max: 2},
		Model: "claude-sonnet-5-6", Effort: "medium", Skills: []string{"style-guide"}, Subagents: []string{"db-expert"}, Blocking: &f, Browser: &f}
}

func TestGoldenRound2(t *testing.T) {
	golden(t, "task_ref", dto.TaskRef{ID: 31, Title: "Add the notes table"})
	golden(t, "model_info", dto.ModelInfo{ID: "claude-opus-5-6", Label: "Opus 5.6", Harness: "claude", Efforts: []string{"low", "medium", "high", "xhigh", "max"},
		DefaultEffort: "medium", Older: false, AliasOf: nil})
	golden(t, "model_info_alias", dto.ModelInfo{ID: "opus", Label: "Opus, newest (Opus 5.6 today)", Harness: "claude", Efforts: []string{"low", "medium", "high", "xhigh", "max"},
		DefaultEffort: "medium", Older: false, AliasOf: ptr("claude-opus-5-6")})
	golden(t, "fact", dto.Fact{ID: 12, Body: "Migrations run with make migrate.", Task: &dto.TaskRef{ID: 31, Title: "Add the notes table"}, CreatedAt: t0, UpdatedAt: t0})
	golden(t, "fact_by_user", dto.Fact{ID: 13, Body: "Use tabs.", Task: nil, CreatedAt: t0, UpdatedAt: t0})
	golden(t, "fact_input", dto.FactInput{Body: "Use tabs."})
	golden(t, "memory", dto.Memory{Rules: "Use tabs.",
		Facts: []dto.Fact{{ID: 12, Body: "Migrations run with make migrate.", Task: &dto.TaskRef{ID: 31, Title: "Add the notes table"}, CreatedAt: t0, UpdatedAt: t0}}, FactsTotal: 1,
		Summaries: []dto.SummaryEntry{{Task: dto.TaskRef{ID: 31, Title: "Add the notes table"}, Title: "Added the notes table", Body: "...", InPrompts: true, CreatedAt: t0}}, SummariesTotal: 1,
		Files: []dto.MemoryFile{{ID: 3, Path: "AGENTS.md", Body: "...", Task: &dto.TaskRef{ID: 40, Title: "Set up project"}, UpdatedAt: t0}}})
	golden(t, "memory_empty", dto.Memory{Rules: "", Facts: []dto.Fact{}, Summaries: []dto.SummaryEntry{}, Files: []dto.MemoryFile{}})
	golden(t, "proposal", proposal())
	golden(t, "proposal_full", proposalFull())
	golden(t, "proposal_agent", dto.Proposal{ID: 8, Kind: "agent", Name: "db-expert", Body: "You know the schema.",
		Meta: dto.ProposalMeta{Title: "DB expert", Description: "Schema questions", Model: "claude-sonnet-5-6", Effort: "medium", Tools: []string{"Read", "Grep"}},
		Path: ".claude/agents/db-expert.md", Note: "Narrow job", Updates: nil, Replaces: "", Task: dto.TaskRef{ID: 40, Title: "Set up project"}, Status: "approved", CreatedAt: t0})
	golden(t, "proposal_approve", dto.ProposalApprove{Body: ptr("Edited text."), Name: ptr("db-expert")})
	golden(t, "proposal_approve_empty", dto.ProposalApprove{})
	golden(t, "proposal_import", dto.ProposalImport{IDs: []int64{3, 4, 5}})
	golden(t, "proposal_import_result", dto.ProposalImportResult{Approved: []dto.Proposal{proposalFull()}, Failed: []dto.ProposalFailure{{ID: 4, Message: "A skill with this name needs a description."}}})
	golden(t, "project_action", dto.ProjectAction{ID: "setup", Title: "Set up project", Description: "Loads rules, skills and agents ...", Button: "Set up",
		RunningTask: &dto.TaskRef{ID: 41, Title: "Set up project"}, LastTask: &dto.ActionTask{ID: 40, Title: "Set up project", At: t0}})
	golden(t, "project_action_idle", dto.ProjectAction{ID: "analyse", Title: "Analyse project", Description: "...", Button: "Analyse",
		RunningTask: nil, LastTask: nil})
	golden(t, "project_cache", dto.ProjectCache{Workers: []dto.CacheWorker{
		{WorkerID: 3, Name: "mac-mini", Online: true, Bytes: 495000000, MirrorBytes: 412000000, StepBytes: 83000000, Pending: false, ReportedAt: &t0},
		{WorkerID: 4, Name: "pve-vm", Online: false, Bytes: 120000000, MirrorBytes: 120000000, StepBytes: 0, Pending: true, ReportedAt: &t0},
	}})
	golden(t, "project_cache_update", dto.ProjectCache{Workers: []dto.CacheWorker{{WorkerID: 5, Name: "old-box", Online: true, UpdateRequired: true, ReportedAt: nil}}})
	golden(t, "cache_clear", dto.CacheClear{WorkerID: ptr(int64(3))})
	golden(t, "cache_clear_all", dto.CacheClear{})
	golden(t, "worker_storage", dto.WorkerStorage{Items: []dto.StorageItem{
		{Kind: "mirrors", Bytes: 412000000, Count: 3}, {Kind: "steps", Bytes: 83000000, Count: 2, Pending: true},
		{Kind: "containers", Bytes: 0, Count: 0}, {Kind: "images", Bytes: 2100000000, Count: 4}, {Kind: "build_cache", Bytes: 20880000000, Count: 152}},
		Bytes: 23475000000, Online: true, DockerMeasured: true, ReportedAt: &t0})
	golden(t, "worker_storage_update", dto.WorkerStorage{Items: []dto.StorageItem{}, Online: true, UpdateRequired: true})
	golden(t, "storage_clear", dto.StorageClear{Kinds: []string{"images", "build_cache"}})
	golden(t, "action_start", dto.ActionStart{RepositoryID: 2, Profile: "claude", Model: "claude-sonnet-5-6", Effort: "medium", Notes: "", WorkerID: ptr(int64(3))})
	golden(t, "action_start_any_worker", dto.ActionStart{RepositoryID: 2, Profile: "claude", Notes: "Look at db/"})
	withLook := spec()
	withLook.Steps = append(withLook.Steps, fullStep())
	golden(t, "prompt_preview_request", dto.PromptPreviewRequest{ProjectID: 1, Pipeline: withLook, StepID: "look", Draft: nil})
	draft := agentInput()
	golden(t, "prompt_preview_request_draft", dto.PromptPreviewRequest{ProjectID: 0, Pipeline: spec(), StepID: "code", Draft: &draft})
	golden(t, "prompt_preview", dto.PromptPreview{Parts: []dto.PromptPart{{Source: "rules", Title: "Project rules", Text: "...", Link: "/projects/1/memory"},
		{Source: "farm", Title: "Fixed rules", Text: "The workspace is read-only.", Link: "/agents/texts#files-read"}, {Source: "task", Title: "The task", Text: "(the task you write)", Link: "", Fixed: true}},
		Bytes: 5120, Model: "claude-sonnet-5-6", Effort: "high"})
}

// coderMD is the file of the component in the golden files.
const coderMD = "---\nname: coder-2\ndescription: Writes the change with the tests first.\nmodel: claude-sonnet-5-6\neffort: medium\nfarm:\n  title: Coder 2.0\n  component: agent\n" +
	"  files: keep\n  receives: [rules, memory, plan, reports]\n  asks: unless_planned\n  codex: {model: gpt-6.2-sol, effort: medium}\n---\n\nYou are the author ...\n"

func agentInput() dto.AgentInput {
	return dto.AgentInput{Title: "Coder 2.0", Kind: "component", StepType: "agent", Description: "Writes the change with the tests first.",
		Model: "claude-sonnet-5-6", Effort: "medium", CodexModel: "gpt-6.2-sol", CodexEffort: "medium", Tools: []string{}, Files: "keep",
		Receives: &[]string{"rules", "memory", "plan", "reports"}, Asks: "unless_planned", Instructions: "You are the author ..."}
}

func TestGoldenRound3(t *testing.T) {
	golden(t, "agent_component", dto.Agent{Name: "coder-2", Title: "Coder 2.0", Kind: "component", StepType: "agent", Description: "Writes the change with the tests first.",
		Model: "claude-sonnet-5-6", Effort: "medium", CodexModel: "gpt-6.2-sol", CodexEffort: "medium", Tools: []string{}, Files: "keep",
		Receives: []string{"rules", "memory", "plan", "reports"}, Asks: "unless_planned", Instructions: "You are the author ...", MD: coderMD,
		Source: "farm", Replaces: "", Changed: []string{}, Enabled: true, SourcePath: "", SourceTask: nil, UsedBy: []string{"Default 2"}, ChangedIn: []string{"payments"}, UpdatedAt: &t0})
	golden(t, "agent", dto.Agent{Name: "researcher", Title: "Researcher", Kind: "helper", StepType: "",
		Description: "Broad reading and searching of the code or the web. Give it one precise question.",
		Model:       "claude-haiku-5-5", Effort: "medium", CodexModel: "gpt-6-luna", CodexEffort: "medium", Tools: []string{}, Receives: []string{},
		Instructions: "Answer the question ...", MD: "---\nname: researcher\n...", Source: "builtin", Changed: []string{}, Enabled: true,
		UsedBy: []string{"Default", "Plan first"}, ChangedIn: []string{}})
	golden(t, "agent_component_project", dto.Agent{Name: "reviewer", Title: "Reviewer", Kind: "component", StepType: "reviewer", Description: "Reads the changes.",
		Model: "claude-opus-5-6", Effort: "high", CodexModel: "gpt-6.2-sol", CodexEffort: "high", Tools: []string{}, Files: "read", Receives: []string{}, Asks: "never",
		Instructions: "You are the reviewer ...", MD: "---\nname: reviewer\n...", Source: "project", Replaces: "farm", Changed: []string{"model", "receives", "instructions"}, Enabled: false,
		SourceTask: &dto.TaskRef{ID: 40, Title: "Set up project"}, UsedBy: []string{}, ChangedIn: []string{}, UpdatedAt: &t0})
	golden(t, "agent_full", dto.Agent{Name: "db-expert", Title: "DB expert", Kind: "helper", StepType: "agent", Description: "Schema questions.", Model: "claude-sonnet-5-6", Effort: "medium",
		CodexModel: "gpt-6.2-sol", CodexEffort: "medium", Tools: []string{"Read", "Grep"}, Files: "read", Receives: []string{"rules"}, Asks: "never", Instructions: "You know the schema.", MD: "---\nname: db-expert\n...",
		Source: "project", Replaces: "farm", Changed: []string{"tools"}, Enabled: true, SourcePath: ".claude/agents/db-expert.md",
		SourceTask: &dto.TaskRef{ID: 40, Title: "Set up project"}, UsedBy: []string{"Default"}, ChangedIn: []string{"payments"}, UpdatedAt: &t0})
	in := agentInput()
	golden(t, "agent_input", in)
	inherited := dto.AgentInput{Instructions: "Only the text is mine.", Tools: []string{}}
	golden(t, "agent_input_inherited", inherited) // receives: null = as the level below
	onlyTask := dto.AgentInput{Tools: []string{"Read", "Grep"}, Receives: &[]string{}}
	golden(t, "agent_input_only_task", onlyTask) // receives: [] = only the task
	golden(t, "agent_enabled", dto.AgentEnabled{Enabled: false})
	golden(t, "agent_convert_md", dto.AgentConvert{Name: "coder-2", ProjectID: 0, MD: ptr(coderMD)})
	golden(t, "agent_convert_input", dto.AgentConvert{Name: "coder-2", ProjectID: 3, Input: &in})
	golden(t, "agent_converted_errors", dto.AgentConverted{OK: false, Errors: []agents.FileError{{Line: 4, Field: "effort", Message: "effort must be one of: low, medium, high, xhigh, max (not 'hi')."}},
		MD: "---\nname: coder-2\n...", Notes: []string{}})
	golden(t, "agent_converted_component", dto.AgentConverted{OK: true, Errors: []agents.FileError{}, MD: coderMD, Input: &in, Notes: []string{"Line 6: 'color' is ignored. The farm does not keep it."}})
	helper := dto.AgentInput{Title: "DB expert", Kind: "helper", Description: "Schema questions", Model: "claude-sonnet-5-6", Effort: "medium", CodexModel: "gpt-6.2-sol", CodexEffort: "medium",
		Tools: []string{"Read"}, Receives: &[]string{}, Instructions: "You know the schema."}
	golden(t, "agent_converted_helper", dto.AgentConverted{OK: true, Errors: []agents.FileError{}, MD: "---\nname: db-expert\n...", Input: &helper,
		Claude: &dto.AgentFile{Path: "/farm/in/agents.json", Body: "{\n  \"db-expert\": {}\n}\n", Notes: []string{}},
		Codex: &dto.AgentFile{Path: "/farm/home/.codex/agents/db-expert.toml", Body: "name = \"db-expert\"\n", Notes: []string{"Codex steps run without helpers. This is the file in Codex's format.",
			"Codex has no tool list. This helper can use everything the step can."}}, Notes: []string{}})

	golden(t, "shared_text", dto.SharedText{Key: "finish", Group: "The end of a step", Title: "How to finish (changes)", When: "Steps whose changes are kept.",
		Body: "# How to finish ...", Default: "# How to finish ...", Changed: false,
		Required: []dto.TextToken{{Text: "/farm/out/report.md", Why: "the farm reads the report from this file"}}, Missing: []dto.TextToken{}})
	golden(t, "shared_text_outdated", dto.SharedText{Key: "finish", Group: "The end of a step", Title: "How to finish (changes)", When: "Steps whose changes are kept.",
		Body: "Write a report.", Default: "# How to finish ...", Changed: true,
		Required: []dto.TextToken{{Text: "/farm/out/report.md", Why: "the farm reads the report from this file"}},
		Missing:  []dto.TextToken{{Text: "/farm/out/report.md", Why: "the farm reads the report from this file"}}})
	golden(t, "shared_text_input", dto.SharedTextInput{Body: "# How to finish\n"})

	golden(t, "farm_files_plan", dto.FarmFilesPlan{
		Source: dto.FarmFilesSource{Kind: dto.FarmFilesRepoSource, Name: "acme/farm", Branch: "main", Commit: "1a2b3c4", Folder: ""}, Errors: []agents.FileError{},
		Notes: []farmfiles.Note{{File: "", Message: "2 files outside pipelines, agents and texts were left out."}},
		Items: []farmfiles.Item{
			{ID: "pipeline:Default", Kind: farmfiles.KindPipeline, Name: "Default", Action: farmfiles.ActionChange, File: "pipelines/default.yaml", Current: "name: Default...", Next: "name: Default...",
				Warnings: []farmfiles.Warning{{Code: "push_without_approval", Message: "'Pull request' runs without your approval: ..."}}},
			{ID: "agent:coder-2", Kind: farmfiles.KindAgent, Name: "coder-2", Action: farmfiles.ActionAdd, File: "agents/coder-2.md", Current: "", Next: coderMD, Warnings: []farmfiles.Warning{}},
			{ID: "text:finish", Kind: farmfiles.KindText, Name: "finish", Action: farmfiles.ActionSame, File: "texts/finish.md", Current: "# How to finish", Next: "# How to finish", Warnings: []farmfiles.Warning{}},
			{ID: "pipeline:Old one", Kind: farmfiles.KindPipeline, Name: "Old one", Action: farmfiles.ActionRemove, File: "", Current: "name: Old one...", Next: "", Warnings: []farmfiles.Warning{},
				Blocked: "The project payments uses it as its default."},
		},
		Files: []farmfiles.File{{Path: "pipelines/default.yaml", Body: "..."}}, State: "sha256:ab12"})
	golden(t, "farm_files_plan_errors", dto.FarmFilesPlan{Source: dto.FarmFilesSource{Kind: dto.FarmFilesZIP},
		Errors: []agents.FileError{{File: "agents/coder-2.md", Line: 4, Field: "effort", Message: "effort must be one of: low, medium, high, xhigh, max (not 'hi')."}},
		Notes:  []farmfiles.Note{}, Items: []farmfiles.Item{}, Files: []farmfiles.File{}, State: ""})
	golden(t, "farm_files_repository", dto.FarmFilesRepository{GitAccountID: 2, URL: "https://github.com/acme/farm", Branch: "main", Folder: "farm"})
	golden(t, "farm_files_apply", dto.FarmFilesApply{Files: []farmfiles.File{{Path: "pipelines/default.yaml", Body: "..."}}, Select: []string{"pipeline:Default"}, State: "sha256:ab12"})
	golden(t, "farm_files_applied", dto.FarmFilesApplied{Applied: 3})
}

func TestGoldenLLM(t *testing.T) {
	loaded := []dto.LLMLoaded{{Model: "qwen3-coder-30b", APIModelID: "qwen3-coder-30b", Label: "Qwen3 Coder", Status: "ready", Context: ptr(32768),
		LocalCommand: "farm-node setup --local-url http://192.168.1.20:8792 --local-harness opencode --local-model qwen3-coder-30b --local-name local-qwen3-coder-30b"}}
	installed := []dto.LLMInstalled{{Model: "qwen3-coder-30b", Name: "Qwen3 Coder 30B", Ready: true, DiskGB: ptr(17.5)},
		{Model: "gemma-3-12b", Name: "", Ready: false, DiskGB: nil}}
	golden(t, "llm_node", dto.LLMNode{ID: 2, Name: "gaming-pc", Status: dto.LLMOnline, StatusText: "Online", LastSeenAt: &t0,
		OS: "windows", Arch: "amd64", Version: "0.1.0", Host: dto.LLMHostOK, HostKind: dto.LLMHostStrata,
		Can:        dto.LLMCan{Installed: true, Load: true, Unload: true, Memory: true, Context: true},
		VRAMUsedGB: ptr(9.4), VRAMTotalGB: ptr(12.0), RAMUsedGB: ptr(18.2), RAMTotalGB: ptr(32.0),
		Loaded: loaded, Installed: installed, Share: dto.LLMShare{URL: "http://192.168.1.20:8792", State: dto.LLMShareOn},
		LocalCommand: "farm-node setup --local-url http://192.168.1.20:8792 --local-model auto",
		Command: &dto.LLMCommandInfo{ID: 4, Kind: "load", Model: "gemma-3-12b", Keep: true, State: dto.LLMCmdFailed,
			Message: "Finish or cancel native requests before switching models.", CreatedAt: t0, FinishedAt: &t0},
		Models:  []dto.LLMModelEntry{{Model: "qwen3-coder-30b", State: dto.LLMModelLoaded, Context: ptr(32768), Efforts: []string{"low", "medium", "high"}, DiskGB: ptr(17.5), Install: true}, {Model: "gemma-3-12b", State: dto.LLMModelInstalled, Efforts: []string{}, DiskGB: ptr(8.1), InstallNote: "Load it once so the farm learns its id."}, {Model: "llama-4", State: dto.LLMModelMissing, Efforts: []string{}, Saved: true}, {Model: "gpt-x", State: dto.LLMModelUnchecked, Efforts: []string{}, Saved: true}},
		HeldBy:  &dto.LLMHeldBy{TaskID: 128, Title: "Fix the login bug", Since: t0},
		Waiting: []dto.LLMWaiting{{TaskID: 131, Title: "Add card limits"}, {TaskID: 133, Title: "Update the docs"}}})
	golden(t, "llm_node_new", dto.LLMNode{ID: 3, Name: "laptop", Status: dto.LLMOffline, StatusText: "Waiting for the first report", LastSeenAt: nil,
		OS: "windows", Arch: "amd64", Version: "0.1.0", Host: dto.LLMHostUnknown, HostKind: "", Can: dto.LLMCan{},
		Loaded: []dto.LLMLoaded{}, Installed: []dto.LLMInstalled{}, Share: dto.LLMShare{URL: "", State: dto.LLMShareOff}, Models: []dto.LLMModelEntry{}, Waiting: []dto.LLMWaiting{}})
	golden(t, "llm_node_patch", dto.LLMNodePatch{Name: "garage-pc"})
	golden(t, "llm_token_created", dto.LLMTokenCreated{ID: 5, Token: "lreg_abc", ExpiresAt: t0,
		Command:   "irm https://farm/install-llm.ps1 | iex; farm-llm setup --token lreg_abc",
		CommandSh: "curl -fsSL https://farm/install-llm.sh | sh -s -- --token lreg_abc"})
	golden(t, "llm_token_status", dto.LLMTokenStatus{Status: "used", Node: &dto.LLMRef{ID: 2, Name: "gaming-pc"}})
	golden(t, "llm_token_status_waiting", dto.LLMTokenStatus{Status: "waiting", Node: nil})
	golden(t, "llm_load_request", dto.LLMLoadRequest{Model: "gemma-3-12b", Keep: true})
	golden(t, "llm_load_request_context", dto.LLMLoadRequest{Model: "gemma-3-12b", Context: 32768})
	golden(t, "llm_model_context_input", dto.LLMModelContextInput{Model: "gemma-3-12b", Context: ptr(65536)})
	golden(t, "llm_model_context_input_clear", dto.LLMModelContextInput{Model: "gemma-3-12b"})
	golden(t, "llm_models_input", dto.LLMModelsInput{Models: []string{"qwen3-coder-30b", "gemma-3-12b"}})
	golden(t, "llm_unload_request", dto.LLMUnloadRequest{Model: "qwen3-coder-30b"})
}

func TestGoldenServices(t *testing.T) {
	ext := dto.Service{ID: 4, Name: "crm-db", Type: dto.ServiceExternal, Kind: dto.ServiceKindPostgres, Note: "Test copy of the CRM, reset every night.",
		Fields: []dto.ServiceField{
			{Key: "Host", Env: "CRM_DB_HOST", Secret: false, Value: "10.0.0.5", HasValue: true},
			{Key: "Password", Env: "CRM_DB_PASSWORD", Secret: true, Value: "", HasValue: true}},
		Compose: "", UsedBy: []dto.ProjectRef{{ID: 1, Name: "payments", Color: "#4C66F0"}}, UpdatedAt: t0}
	started := dto.Service{ID: 5, Name: "postgres", Type: dto.ServiceStarted, Kind: "postgres", Note: "",
		Fields: []dto.ServiceField{}, Compose: "services:\n  postgres:\n    image: postgres:17\n", UsedBy: []dto.ProjectRef{}, UpdatedAt: t0}
	golden(t, "service", ext)
	golden(t, "service_started", started)
	golden(t, "service_input", dto.ServiceInput{Name: "crm-db", Type: dto.ServiceExternal, Kind: dto.ServiceKindPostgres, Note: "Test copy.",
		Fields: []dto.ServiceField{{Key: "Host", Env: "CRM_DB_HOST", Value: "10.0.0.5"}, {Key: "Password", Env: "CRM_DB_PASSWORD", Secret: true, Value: "s3cret-test"}}, Compose: ""})
	golden(t, "service_input_started", dto.ServiceInput{Name: "postgres", Type: dto.ServiceStarted, Kind: "postgres", Note: "",
		Fields: []dto.ServiceField{}, Compose: "services:\n  postgres:\n    image: postgres:17\n"})
	golden(t, "project_services", dto.ProjectServices{Own: []dto.Service{ext, started},
		FromWorkers: []dto.WorkerServiceChoice{{Name: "shared-redis", Type: dto.ServiceStarted, Kind: "redis", Note: "Cache", Workers: []dto.WorkerRef{{ID: 3, Name: "mac-mini"}, {ID: 4, Name: "pve-vm"}}, On: true}},
		Problems:    []string{"mac-mini has no service crm-db. Add it on the worker's page or switch it off in the project."}})
	golden(t, "project_services_empty", dto.ProjectServices{Own: []dto.Service{}, FromWorkers: []dto.WorkerServiceChoice{}, Problems: []string{}})
	golden(t, "worker_service_names", dto.WorkerServiceNames{Names: []string{"shared-redis"}})
	golden(t, "service_preset", dto.ServicePreset{ID: "postgres", Title: "Postgres", Name: "postgres", Compose: "services:\n  postgres:\n    image: postgres:17\n"})
}
