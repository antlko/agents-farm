package protocol_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

var update = flag.Bool("update", false, "rewrite golden files")

func ptr[T any](v T) *T { return &v }

// golden marshals v, compares with testdata/<name>.json (-update rewrites it)
// and strictly decodes the file back into a fresh value of the same type, so a
// renamed or dropped field in either direction fails.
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
		t.Fatalf("%v (run go test -update)", err)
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

func TestGolden(t *testing.T) {
	golden(t, "register_request", protocol.RegisterRequest{Token: "reg_abc", Name: "pve-vm", OS: "linux", Arch: "arm64", NodeVersion: "0.1.0"})
	golden(t, "register_response", protocol.RegisterResponse{WorkerID: 3, Name: "pve-vm", NodeKey: "fnk_secret"})
	golden(t, "hello_request", protocol.HelloRequest{
		OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 2,
		Capabilities: []string{"docker", "local_repos"}, Revision: protocol.Revision, DockerCPUs: 8, DockerMemoryMB: 12000,
		Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Model: "", Version: "2.1.x", Auth: "api_key",
			Status: "ready", AvailableInS: ptr(3600), MaxConcurrent: 2}},
	})
	golden(t, "hello_request_limits", protocol.HelloRequest{
		OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 2,
		Capabilities: []string{"docker"}, Revision: protocol.Revision,
		Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Version: "2.1.x", Auth: "subscription", Status: "ready", MaxConcurrent: 1,
			Limits: &protocol.ProfileLimits{AgeS: 240, Windows: []protocol.LimitWindow{
				{Kind: "session", Label: "", Percent: fptr(42), Status: "ok", ResetsInS: ptr(7200)},
				{Kind: "weekly", Label: "", Percent: fptr(81.5), Status: "warning", ResetsInS: ptr(345600)},
				{Kind: "weekly_model", Label: "Opus", Percent: nil, Status: "", ResetsInS: nil}},
				Extra: &protocol.ExtraUsage{InUse: true, UsedCents: i64ptr(1250), LimitCents: i64ptr(5000), Currency: "USD"}}}},
	})
	golden(t, "hello_response", protocol.HelloResponse{WorkerID: 3, Name: "pve-vm", SlotCPUs: 2, SlotMemoryMB: 4096, HeartbeatS: 10, ClaimIntervalS: 3, LeaseS: 60, Slots: 2})
	golden(t, "heartbeat_request", protocol.HeartbeatRequest{
		State: "ready", UptimeS: 21600, RAMFreeMB: 9200, DiskFreeMB: 62400,
		Steps:    []protocol.RunningStep{{StepID: 456, Attempt: 1, Phase: "agent", Slots: 2, RunningS: 1080, IdleS: 9}},
		Problems: []protocol.Problem{{Code: "docker_down", Message: "Docker is not running", Fix: "Start Docker Desktop", Blocking: true}},
	})
	cacheMB, none := 5200, 0
	golden(t, "heartbeat_request_ram_cache", protocol.HeartbeatRequest{State: "ready", UptimeS: 60, RAMFreeMB: 9200, RAMCacheMB: &cacheMB, DiskFreeMB: 62400, Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{}})
	golden(t, "heartbeat_request_ram_cache_zero", protocol.HeartbeatRequest{State: "ready", UptimeS: 60, RAMFreeMB: 9200, RAMCacheMB: &none, DiskFreeMB: 62400, Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{}})
	golden(t, "heartbeat_response", protocol.HeartbeatResponse{Paused: false, Stop: []protocol.Stop{{StepID: 456, Attempt: 1, Reason: "canceled"}}, Slots: 2, Instructions: []protocol.Instruction{}, CacheClears: []protocol.CacheClear{}})
	golden(t, "heartbeat_response_instruction", protocol.HeartbeatResponse{Stop: []protocol.Stop{}, Slots: 2, CacheClears: []protocol.CacheClear{}, Instructions: []protocol.Instruction{
		{ID: 7, Kind: protocol.InstructionAddLocal, Name: "local-qwen3-30b", Endpoint: "http://100.64.0.5:1234", Model: "qwen3-30b-a3b", Context: 32768},
		{ID: 8, Kind: protocol.InstructionRemoveLocal, Name: "local-old"}}})
	golden(t, "heartbeat_request_instruction", protocol.HeartbeatRequest{State: "ready", Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{},
		InstructionResults: []protocol.InstructionResult{{ID: 7, State: protocol.InstructionDone}, {ID: 8, State: protocol.InstructionFailed, Message: "No such profile."}}})
	golden(t, "heartbeat_request_cache", protocol.HeartbeatRequest{State: "ready", Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{},
		Cache: &protocol.CacheReport{
			Mirrors: []protocol.CacheMirror{{Name: protocol.MirrorName("https://github.com/acme/shop.git"), Bytes: 412000000}},
			Steps:   []protocol.CacheStep{{StepID: 456, Bytes: 83000000}},
			Cleared: []int64{3}}})
	golden(t, "heartbeat_response_cache", protocol.HeartbeatResponse{Stop: []protocol.Stop{}, Slots: 2, Instructions: []protocol.Instruction{},
		CacheClears: []protocol.CacheClear{{ID: 3, Mirrors: []string{protocol.MirrorName("https://github.com/acme/shop.git")}, Steps: []int64{456}}}})
	golden(t, "heartbeat_request_storage", protocol.HeartbeatRequest{State: "ready", Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{},
		Cache: &protocol.CacheReport{Mirrors: []protocol.CacheMirror{}, Steps: []protocol.CacheStep{}, Cleared: []int64{4},
			Storage: []protocol.StorageItem{{Kind: protocol.StorageMirrors, Bytes: 412000000, Count: 3}, {Kind: protocol.StorageImages, Bytes: 2100000000, Count: 2}, {Kind: protocol.StorageBuildCache, Bytes: 20880000000, Count: 1}}}})
	golden(t, "heartbeat_response_storage", protocol.HeartbeatResponse{Stop: []protocol.Stop{}, Slots: 2, Instructions: []protocol.Instruction{},
		CacheClears: []protocol.CacheClear{{ID: 4, Mirrors: []string{}, Steps: []int64{}, Kind: protocol.StorageImages}}})
	golden(t, "claim_request", protocol.ClaimRequest{})
	golden(t, "claim_response_assignment", protocol.ClaimResponse{Assignment: &protocol.Assignment{
		StepID: 456, Attempt: 1, TaskID: 127, TaskTitle: "Card limits", Project: "payments",
		Step: protocol.AssignmentStep{Key: "code", Type: "agent", Name: "Code"}, Profile: "claude", Slots: 1,
		Limits: protocol.Limits{CPUs: 2, MemoryMB: 4096}, TimeoutS: 7200,
		Repo:     protocol.AssignmentRepo{URL: "https://github.com/acme/payments.git", BaseBranch: "main", BaseSHA: ptr("0123abc"), NeedsCredential: true},
		HasPatch: false, SetupCommand: "make deps", Run: "", Prompt: "Do the thing", Secrets: []string{"STRIPE_TEST_KEY"},
		Push:  &protocol.Push{Branch: "farm/task-127-card-limits", Message: "Card limits", AuthorName: "Agent Farm", AuthorEmail: "agent-farm@localhost"},
		Model: "opus", Effort: "high",
		Skills: []protocol.SkillFile{{Name: "style-guide", Body: "# Style\nUse tabs.\n"}},
		Subagents: []protocol.Subagent{{Name: "researcher", Description: "Broad reading and searching", Prompt: "Answer the question.",
			Tools: []string{"Read", "Grep", "Glob"}, Model: "claude-haiku-5-5", Effort: "medium"}},
		Needs: []string{"browser"}, ReadOnly: false, Proposals: "facts", Workspace: protocol.WorkspaceKeep,
		HelperFiles:    []protocol.HelperFile{{Name: "agents.json", Body: "{\n  \"researcher\": {}\n}\n"}},
		Local:          &protocol.AssignmentLocal{Endpoint: "http://192.168.1.20:8080", Model: "qwen3-30b-a3b", Context: 32768, Harness: "opencode"},
		Env:            map[string]string{"CRM_DB_HOST": "10.0.0.5"},
		ServiceSecrets: []string{"DB_PASSWORD"},
		Services: []protocol.Service{{Name: "postgres", Image: "postgres:17", Env: map[string]string{"POSTGRES_PASSWORD": "${FARM_PASSWORD}", "POSTGRES_DB": "app"},
			Command: []string{}, Entrypoint: []string{}, Tmpfs: []string{"/var/lib/postgresql/data"},
			Health:   &protocol.ServiceHealth{Test: []string{"CMD", "pg_isready", "-h", "127.0.0.1", "-U", "postgres"}, IntervalS: 2, TimeoutS: 3, Retries: 30, StartPeriodS: 0},
			MemoryMB: 512, DependsOn: []string{}, FarmEnv: map[string]string{"DATABASE_URL": "postgres://postgres:${FARM_PASSWORD}@postgres:5432/app?sslmode=disable"}}},
	}})
	golden(t, "claim_response_assignment_minimal", protocol.ClaimResponse{Assignment: &protocol.Assignment{
		StepID: 457, Attempt: 1, TaskID: 128, TaskTitle: "Check", Project: "payments",
		Step: protocol.AssignmentStep{Key: "test", Type: "check", Name: "Tests"}, Slots: 1,
		Limits: protocol.Limits{CPUs: 2, MemoryMB: 4096}, TimeoutS: 600,
		Repo: protocol.AssignmentRepo{URL: "https://github.com/acme/payments.git", BaseBranch: "main"},
		Run:  "set -e\nmake lint\nmake test", Secrets: []string{}, Skills: []protocol.SkillFile{}, Subagents: []protocol.Subagent{},
		Needs: []string{}, ReadOnly: false, Proposals: "", Workspace: protocol.WorkspaceScratch, HelperFiles: []protocol.HelperFile{},
		Env: map[string]string{}, Services: []protocol.Service{}, ServiceSecrets: []string{},
	}})
	golden(t, "claim_response_assignment_function", protocol.ClaimResponse{Assignment: &protocol.Assignment{
		StepID: 458, Attempt: 1, TaskID: 129, TaskTitle: "Set up project", Project: "payments",
		Step: protocol.AssignmentStep{Key: "study", Type: "agent", Name: "Study"}, Profile: "claude", Slots: 1,
		Limits: protocol.Limits{CPUs: 2, MemoryMB: 4096}, TimeoutS: 7200,
		Repo:   protocol.AssignmentRepo{URL: "https://github.com/acme/payments.git", BaseBranch: "main", NeedsCredential: true},
		Prompt: "Prepare this project", Secrets: []string{}, Skills: []protocol.SkillFile{}, Subagents: []protocol.Subagent{},
		Needs: []string{}, ReadOnly: true, Proposals: "project", Workspace: protocol.WorkspaceRead, HelperFiles: []protocol.HelperFile{},
		Env: map[string]string{}, Services: []protocol.Service{}, ServiceSecrets: []string{},
	}})
	golden(t, "claim_response_idle", protocol.ClaimResponse{IdleReason: ptr("reserved"), ReservedFor: ptr(int64(128))})
	golden(t, "started_request", protocol.StartedRequest{BaseSHA: "0123abc"})
	golden(t, "secrets_response", protocol.SecretsResponse{Secrets: map[string]string{"STRIPE_TEST_KEY": "sk_test_x"}, Git: &protocol.GitCredential{Username: "x-access-token", Password: "tok"}})
	golden(t, "patch_response", protocol.PatchResponse{SHA256: "ab12"})
	golden(t, "logs_response", protocol.LogsResponse{NextOffset: 18233})
	golden(t, "result_request_usage_models", protocol.ResultRequest{Outcome: "passed", DurationS: 300, Model: ptr("claude-opus-4-7"),
		Usage: &protocol.Usage{InputTokens: 420, OutputTokens: 50, CostUSD: 1.5, Models: []protocol.ModelUsage{
			{Model: "claude-opus-4-7", InputTokens: 100, CacheReadTokens: 300, CacheWriteTokens: 20, OutputTokens: 50, ReasoningTokens: 0, CostUSD: 1.25},
			{Model: "claude-sonnet-5", InputTokens: 7, CacheReadTokens: 11, CacheWriteTokens: 13, OutputTokens: 9, ReasoningTokens: 2, CostUSD: 0.25}}}})
	golden(t, "result_request", protocol.ResultRequest{
		Outcome: "passed", ReasonCode: ptr("usage_limit"), Message: ptr("done"), ExitCode: ptr(0), DurationS: 300, PeakRAMMB: 900, LogSize: 18233,
		Usage:    &protocol.Usage{InputTokens: 10, OutputTokens: 20, CostUSD: 0.5},
		Patch:    &protocol.PatchInfo{SHA256: "ab12", Additions: 10, Deletions: 2},
		Review:   &protocol.Review{Verdict: "ok", Remarks: "fine"},
		Question: ptr("How long?"),
		Push:     &protocol.PushResult{Branch: "farm/task-127-x", HeadSHA: "deadbeef"},
		Report:   ptr("# Added card limits\n## Summary\nDone."), ReportSource: ptr(protocol.ReportFile), Model: ptr("claude-opus-4-7"),
	})
	golden(t, "result_request_proposals", protocol.ResultRequest{
		Outcome: "passed", DurationS: 12, LogSize: 100,
		Proposals: []protocol.Proposal{
			{Kind: "fact", Name: "", Body: "Migrations run with make migrate; the app does not run them at start.", Path: "", Note: "", Description: "", Model: "", Effort: "", Tools: []string{}, Updates: 0},
			{Kind: "agent", Name: "db-expert", Body: "You know the schema.", Path: ".claude/agents/db-expert.md", Note: "narrow job", Description: "Use for schema questions", Model: "claude-sonnet-5-6", Effort: "medium", Tools: []string{"Read", "Grep"}, Updates: 0},
		},
	})
	golden(t, "result_request_minimal", protocol.ResultRequest{Outcome: "released", ReasonCode: ptr("draining")})
	golden(t, "error_offset_mismatch", protocol.ErrorBody{Error: "offset_mismatch", Message: "Wrong offset", NextOffset: ptr(int64(100))})
}

func TestCatalogAndCodes(t *testing.T) {
	for code, def := range protocol.ProblemCatalog {
		if def.Message == "" || def.Fix == "" {
			t.Errorf("catalog %s incomplete", code)
		}
	}
	if len(protocol.ReasonCodes) != 15 {
		t.Errorf("spec 6.6 and revision 9 list 15 reason codes, have %d", len(protocol.ReasonCodes))
	}
}

// Old workers and old servers: a missing new field decodes as its zero value,
// and an old assignment.json stays readable (spec 3.6).
func TestOldJSONStillDecodes(t *testing.T) {
	var h protocol.HelloRequest
	if err := json.Unmarshal([]byte(`{"os":"linux","arch":"arm64","node_version":"0.1.0","cores":4,"ram_total_mb":8000,"slots":2,"capabilities":[],"profiles":[]}`), &h); err != nil {
		t.Fatal(err)
	}
	if h.Revision != 0 || h.DockerCPUs != 0 || h.Slots != 2 {
		t.Errorf("old hello: %+v", h)
	}
	var r protocol.HelloResponse
	if err := json.Unmarshal([]byte(`{"worker_id":3,"name":"w","slot_cpus":2,"slot_memory_mb":4096,"heartbeat_s":10,"claim_interval_s":3,"lease_s":60}`), &r); err != nil || r.Slots != 0 {
		t.Errorf("old hello response: %+v %v", r, err)
	}
	var a protocol.Assignment
	if err := json.Unmarshal([]byte(`{"step_id":1,"attempt":1,"task_id":1,"task_title":"t","project":"p","step":{"key":"code","type":"agent","name":"Code"},
	  "profile":"claude","slots":1,"limits":{"cpus":2,"memory_mb":4096},"timeout_s":60,"repo":{"url":"u","base_branch":"main","base_sha":null,"needs_credential":false},
	  "has_patch":false,"setup_command":"make","run":"","prompt":"p","secrets":[],"push":null}`), &a); err != nil {
		t.Fatal(err)
	}
	if a.Model != "" || a.Effort != "" || len(a.Skills) != 0 || len(a.Subagents) != 0 {
		t.Errorf("old assignment: %+v", a)
	}
	var res protocol.ResultRequest
	if err := json.Unmarshal([]byte(`{"outcome":"passed","reason_code":null,"message":null,"exit_code":0,"duration_s":1,"peak_ram_mb":1,"log_size":0,"usage":null,"patch":null,"review":null,"question":null,"push":null}`), &res); err != nil || res.Report != nil {
		t.Errorf("old result: %+v %v", res, err)
	}
}

func TestRevisionConstants(t *testing.T) {
	if protocol.Version != 1 || protocol.Revision != 13 || protocol.RevisionServiceSecrets != 10 || protocol.RevisionTesters != 3 || protocol.MinRevision != 2 || protocol.FileReport != "report.md" || protocol.DirArtifacts != "artifacts" ||
		protocol.SuffixArtifacts != "/artifacts" || protocol.MaxReportBytes != 32<<10 || protocol.MaxArtifacts != 10 ||
		protocol.MaxArtifactBytes != 5<<20 || protocol.MaxArtifactsTotal != 20<<20 || protocol.LogMark != "\x1e" {
		t.Fatal("round 1 constant changed")
	}
}

// A revision 2 worker writes an assignment.json without the round 2 fields and
// a result without proposals; both must still decode and run (spec 3.7).
func TestRevision2JSONStillDecodes(t *testing.T) {
	var a protocol.Assignment
	if err := json.Unmarshal([]byte(`{"step_id":1,"attempt":1,"task_id":1,"task_title":"t","project":"p","step":{"key":"code","type":"agent","name":"Code"},
	  "profile":"claude","slots":1,"limits":{"cpus":2,"memory_mb":4096},"timeout_s":60,"repo":{"url":"u","base_branch":"main","base_sha":null,"needs_credential":false},
	  "has_patch":false,"setup_command":"make","run":"","prompt":"p","secrets":[],"push":null,"model":"opus","effort":"high","skills":[],
	  "subagents":[{"name":"researcher","description":"d","prompt":"p","tools":["Read"],"model":"haiku"}]}`), &a); err != nil {
		t.Fatal(err)
	}
	if a.Needs != nil || a.ReadOnly || a.Proposals != "" || a.Subagents[0].Effort != "" {
		t.Errorf("revision 2 assignment: %+v", a)
	}
	b, err := json.Marshal(protocol.ResultRequest{Outcome: "passed"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("proposals")) {
		t.Errorf("a result without suggestions must not carry the key: %s", b)
	}
}

// A revision 3 server and a revision 3 worker's assignment.json know nothing of
// Workspace and HelperFiles: both decode as "decide as before" (round 3, 3.5).
func TestRevision3JSONStillDecodes(t *testing.T) {
	var a protocol.Assignment
	if err := json.Unmarshal([]byte(`{"step_id":1,"attempt":1,"task_id":1,"task_title":"t","project":"p","step":{"key":"study","type":"agent","name":"Study"},
	  "profile":"claude","slots":1,"limits":{"cpus":2,"memory_mb":4096},"timeout_s":60,"repo":{"url":"u","base_branch":"main","base_sha":null,"needs_credential":false},
	  "has_patch":false,"setup_command":"","run":"","prompt":"p","secrets":[],"push":null,"model":"opus","effort":"high","skills":[],"subagents":[],
	  "needs":[],"read_only":true,"proposals":"project"}`), &a); err != nil {
		t.Fatal(err)
	}
	if a.Workspace != "" || len(a.HelperFiles) != 0 || !a.ReadOnly || a.Local != nil {
		t.Errorf("revision 3 assignment: %+v", a)
	}
}

func TestRevision5Constants(t *testing.T) {
	if protocol.Revision != 13 || protocol.RevisionServiceSecrets != 10 || protocol.RevisionServices != 9 || protocol.LabelService != "farm.service" || protocol.EnvFarmPassword != "FARM_PASSWORD" || protocol.ReasonServiceFailed != "service_failed" || protocol.RevisionCache != 8 || protocol.RevisionStorage != 13 || protocol.RevisionMachine != 5 || protocol.RevisionMachineEffort != 6 || protocol.RevisionLocalEffort != 11 || protocol.RevisionCancelPatch != 12 || protocol.RevisionInstall != 7 {
		t.Fatal("revision constants changed")
	}
	b, _ := json.Marshal(protocol.Assignment{})
	if !strings.Contains(string(b), `"local":null`) {
		t.Errorf("an unused local is null: %s", b)
	}
}

// A revision 8 worker's assignment.json has no env and no services: it decodes
// (nil) and a step with none still marshals them as {} and [].
func TestRevision8JSONStillDecodes(t *testing.T) {
	var a protocol.Assignment
	if err := json.Unmarshal([]byte(`{"step_id":1,"attempt":1,"task_id":1,"task_title":"t","project":"p","step":{"key":"code","type":"agent","name":"Code"},
	  "profile":"claude","slots":1,"limits":{"cpus":2,"memory_mb":4096},"timeout_s":60,"repo":{"url":"u","base_branch":"main","base_sha":null,"needs_credential":false},
	  "has_patch":false,"setup_command":"","run":"","prompt":"p","secrets":[],"push":null,"model":"","effort":"","skills":[],"subagents":[],
	  "needs":[],"read_only":false,"proposals":"","workspace":"keep","helper_files":[],"local":null}`), &a); err != nil {
		t.Fatal(err)
	}
	if a.Env != nil || a.Services != nil {
		t.Errorf("revision 8 assignment: %+v", a)
	}
}

func TestRound3Constants(t *testing.T) {
	if protocol.WorkspaceRead != "read" || protocol.WorkspaceScratch != "scratch" || protocol.WorkspaceKeep != "keep" || protocol.MaxHelperFilesBytes != 1<<20 {
		t.Fatal("round 3 constant changed")
	}
}

func TestRound2Constants(t *testing.T) {
	if protocol.MinRevision != 2 || protocol.CapBrowser != "browser" || protocol.FileFacts != "facts.json" || protocol.FileProposals != "proposals.json" ||
		protocol.MaxFactsPerTask != 3 || protocol.MaxFactBytes != 1000 || protocol.MaxFactsFileBytes != 16<<10 ||
		protocol.MaxProposals != 40 || protocol.MaxProposalsFileBytes != 256<<10 || protocol.MaxProposalsTotal != 768<<10 ||
		protocol.MaxResultBytes != 2<<20 {
		t.Fatal("round 2 constant changed")
	}
	for _, k := range protocol.ProposalKinds {
		if k == "" {
			t.Fatal("empty kind")
		}
	}
	if len(protocol.ProposalKinds) != 6 {
		t.Fatalf("kinds: %v", protocol.ProposalKinds)
	}
}

func fptr(f float64) *float64 { return &f }
func i64ptr(n int64) *int64   { return &n }
