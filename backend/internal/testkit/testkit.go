// Package testkit builds a real-Postgres server core (store, flow, dispatcher)
// with an injected clock for the server tests. It is imported by tests only.
package testkit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/crypt"
	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/events"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Clock is a manual clock.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// Now returns the current fake time.
func (c *Clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

// Advance moves time forward.
func (c *Clock) Advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

// Kit is the test fixture.
type Kit struct {
	T     *testing.T
	Ctx   context.Context
	Pool  *pgxpool.Pool
	DSN   string
	St    *store.Store
	Files *files.Store
	Hub   *events.Hub
	F     *flow.Flow
	D     *dispatch.Dispatcher
	Box   *crypt.Box
	Clock *Clock
	Set   flow.Settings
}

// New creates the fixture on a private migrated database (skips without
// TEST_DATABASE_URL).
func New(t *testing.T) *Kit {
	t.Helper()
	pool, dsn := dbtest.New(t)
	fs, err := files.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	box, err := crypt.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	clk := &Clock{t: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)}
	set := flow.Settings{Lease: 60 * time.Second, Undo: 10 * time.Second, SlotCPUs: 2, SlotMemoryMB: 4096,
		CommitName: "Agent Farm", CommitEmail: "agent-farm@localhost"}
	hub := events.NewHub()
	st := store.New(pool)
	f := flow.New(st, fs, hub, set, clk.Now)
	return &Kit{T: t, Ctx: context.Background(), Pool: pool, DSN: dsn, St: st, Files: fs, Hub: hub, F: f,
		D: dispatch.New(f), Box: box, Clock: clk, Set: set}
}

// Must fails the test on error.
func (k *Kit) Must(err error) {
	k.T.Helper()
	if err != nil {
		k.T.Fatal(err)
	}
}

// Project creates a project with one https repository and returns both.
func (k *Kit) Project(name string, mutate func(*store.Project)) (store.Project, store.Repository) {
	k.T.Helper()
	p := store.Project{Name: name, Color: "#4C66F0", AllWorkers: true, MaxTasks: 3, TimeLimitS: 7200, OnNodeLost: "ask",
		TestCommand: "make test", SetupScript: "make deps"}
	if mutate != nil {
		mutate(&p)
	}
	p, err := k.St.Q().CreateProject(k.Ctx, p, k.Clock.Now())
	k.Must(err)
	r, err := k.St.Q().CreateRepository(k.Ctx, store.Repository{ProjectID: p.ID, Name: "repo", URL: "https://example.com/org/" + name + ".git",
		Provider: "git", BaseBranch: "main"}, k.Clock.Now())
	k.Must(err)
	return p, r
}

// Spec parses pipeline YAML.
func (k *Kit) Spec(y string) pipeline.Spec {
	k.T.Helper()
	s, errs := pipeline.Parse(y)
	if len(errs) > 0 {
		k.T.Fatalf("pipeline: %v", errs)
	}
	return *s
}

// DefaultSpec is the seeded Default pipeline (round 1: code, review, approve,
// pull request; no check step).
func (k *Kit) DefaultSpec() pipeline.Spec { return k.Spec(pipeline.Seeds()[0].YAML) }

// FullSpec is the pipeline the farm shipped as Default before round 1: code,
// a check step "test" (2 slots, loops back to code 3 times), review, approve,
// pull request. Tests of the check and review loops use it, because it
// exercises every step type.
func (k *Kit) FullSpec() pipeline.Spec { return k.Spec(pipeline.OldDefaultYAML) }

// Task creates a task with a description.
func (k *Kit) Task(p store.Project, r store.Repository, spec pipeline.Spec, mutate func(*flow.NewTaskInput)) store.Task {
	k.T.Helper()
	in := flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "Add a card limit\nand tests", Spec: spec}
	if mutate != nil {
		mutate(&in)
	}
	t, err := k.F.CreateTask(k.Ctx, in)
	k.Must(err)
	return t
}

// Worker registers a worker that said hello with the given slots and a
// `claude` profile (max_concurrent = slots), and is live now.
func (k *Kit) Worker(name string, slots int, mutate func(*store.WorkerInfo)) store.Worker {
	k.T.Helper()
	w, err := k.St.Q().CreateWorker(k.Ctx, name, crypt.Hash("fnk_"+name), k.Clock.Now())
	k.Must(err)
	info := store.WorkerInfo{HelloRequest: protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8,
		RAMTotalMB: 16000, Slots: slots, Revision: protocol.Revision, Capabilities: []string{"docker"},
		Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: slots}}},
		HelloAt: k.Clock.Now(), AvailableAt: map[string]time.Time{}}
	if mutate != nil {
		mutate(&info)
	}
	k.Must(k.St.Q().SaveHello(k.Ctx, w.ID, info.Marshal(), k.Clock.Now()))
	if slots > 0 {
		k.Must(k.St.Q().SetWorkerSlots(k.Ctx, w.ID, slots))
	}
	k.Beat(w, nil)
	w, err = k.St.Q().WorkerByID(k.Ctx, w.ID)
	k.Must(err)
	return w
}

// Beat sends a heartbeat listing steps.
func (k *Kit) Beat(w store.Worker, steps []protocol.RunningStep) protocol.HeartbeatResponse {
	k.T.Helper()
	resp, err := k.F.Heartbeat(k.Ctx, w.ID, protocol.HeartbeatRequest{State: "ready", Steps: steps, Problems: []protocol.Problem{}})
	k.Must(err)
	return resp
}

// Claim runs the dispatcher for a worker.
func (k *Kit) Claim(w store.Worker) protocol.ClaimResponse {
	k.T.Helper()
	r, err := k.D.Claim(k.Ctx, w.ID)
	k.Must(err)
	return r
}

// MustClaim claims and requires an assignment.
func (k *Kit) MustClaim(w store.Worker) protocol.Assignment {
	k.T.Helper()
	r := k.Claim(w)
	if r.Assignment == nil {
		reason := ""
		if r.IdleReason != nil {
			reason = *r.IdleReason
		}
		k.T.Fatalf("expected an assignment for %s, got idle %q", w.Name, reason)
	}
	return *r.Assignment
}

// Upload stores a patch for the assignment's attempt, under the name made from
// its content (what the server does now), and returns its sha.
func (k *Kit) Upload(a protocol.Assignment, patch string) string {
	k.T.Helper()
	rel, sum, _, err := k.Files.WriteAddressed(fmt.Sprintf("tasks/%d", a.TaskID),
		func(sum string) string { return files.DiffPathSHA(a.TaskID, a.StepID, a.Attempt, sum) }, bytes.NewReader([]byte(patch)), protocol.MaxPatchBytes)
	k.Must(err)
	run, err := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	k.Must(err)
	k.Must(k.St.Q().SetRunPatch(k.Ctx, run.ID, rel, sum))
	return sum
}

// UploadLegacy stores a patch under the attempt-based name that servers used
// before patches were named by their content.
func (k *Kit) UploadLegacy(a protocol.Assignment, patch string) string {
	k.T.Helper()
	rel := files.DiffPath(a.TaskID, a.StepID, a.Attempt)
	sum, _, err := k.Files.Write(rel, bytes.NewReader([]byte(patch)), protocol.MaxPatchBytes)
	k.Must(err)
	run, err := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	k.Must(err)
	k.Must(k.St.Q().SetRunPatch(k.Ctx, run.ID, rel, sum))
	return sum
}

// SamplePatch is a small valid patch that touches one source and one test file.
const SamplePatch = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n x\n+y\n" +
	"diff --git a/a_test.go b/a_test.go\nnew file mode 100644\n--- /dev/null\n+++ b/a_test.go\n@@ -0,0 +1 @@\n+z\n"

// Result sends a result for the assignment as the worker.
func (k *Kit) Result(w store.Worker, a protocol.Assignment, req protocol.ResultRequest) error {
	return k.F.Result(k.Ctx, w.ID, a.StepID, a.Attempt, req)
}

// Pass uploads SamplePatch (agent steps) and reports success.
func (k *Kit) Pass(w store.Worker, a protocol.Assignment) {
	k.T.Helper()
	req := protocol.ResultRequest{Outcome: "passed", DurationS: 5}
	switch a.Step.Type {
	case "plan":
		k.report(&req, "# The plan\n## Summary\nDo it.")
	case "agent":
		if a.Workspace != protocol.WorkspaceKeep { // the result is a text
			k.report(&req, "# The answer\n## Summary\nIt works.")
			break
		}
		sum := k.Upload(a, SamplePatch)
		req.Patch = &protocol.PatchInfo{SHA256: sum, Additions: 2, Deletions: 0}
	case "check":
		if a.Prompt != "" { // a test with a prompt answers like a reviewer
			req.Review = &protocol.Review{Verdict: "ok", Remarks: "works"}
		}
	case "reviewer":
		req.Review = &protocol.Review{Verdict: "ok", Remarks: "fine"}
	case "pull_request":
		req.Push = &protocol.PushResult{Branch: a.Push.Branch, HeadSHA: "abc123"}
	}
	k.Must(k.Result(w, a, req))
}

func (k *Kit) report(req *protocol.ResultRequest, text string) {
	src := protocol.ReportFile
	req.Report, req.ReportSource = &text, &src
}

// Task reloads a task.
func (k *Kit) Reload(id int64) store.Task {
	k.T.Helper()
	t, err := k.St.Q().TaskByID(k.Ctx, id)
	k.Must(err)
	return t
}

// Steps loads a task's steps.
func (k *Kit) Steps(id int64) []store.Step {
	k.T.Helper()
	s, err := k.St.Q().StepsOfTask(k.Ctx, id)
	k.Must(err)
	return s
}

// Step returns the step with the key.
func (k *Kit) Step(id int64, key string) store.Step {
	k.T.Helper()
	for _, s := range k.Steps(id) {
		if s.Key == key {
			return s
		}
	}
	k.T.Fatalf("task %d has no step %q", id, key)
	return store.Step{}
}

// JSON encodes v for assertions.
func JSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// Approve approves the task's changes and lets the undo window pass, so the
// sweeper moves the task past its approval step.
func (k *Kit) Approve(taskID int64) {
	k.T.Helper()
	sha := ""
	if t := k.Reload(taskID); t.PatchSHA256 != nil {
		sha = *t.PatchSHA256
	}
	_, err := k.F.Approve(k.Ctx, taskID, sha)
	k.Must(err)
	k.Clock.Advance(k.Set.Undo + time.Second)
	k.Must(k.F.Sweep(k.Ctx))
}

// SetupAction is the text and suggestion kinds of the project function "setup"
// that WithActions registers.
const SetupAction = "Prepare this project."

// WithActions sets Flow.ActionPrompt like cmd/server does: "setup" may suggest
// every kind, "analyse" only a report.
func (k *Kit) WithActions() {
	k.F.ActionPrompt = func(id string) (string, []string, bool) {
		switch id {
		case "setup":
			return SetupAction, []string{protocol.ProposalRules, protocol.ProposalRepoRules, protocol.ProposalSkill, protocol.ProposalAgent, protocol.ProposalSetupScript}, true
		case "analyse":
			return "Study this project.", nil, true
		}
		return "", nil, false
	}
}

// ActionSpec is the one-step pipeline of a project function (spec 5.6).
func (k *Kit) ActionSpec() pipeline.Spec {
	return pipeline.Spec{Name: "Set up project", Steps: []pipeline.Step{{ID: "study", Type: pipeline.TypeAgent, Name: "Study the project", Profile: "claude"}}}
}

// Action starts a project function.
func (k *Kit) Action(p store.Project, r store.Repository, id, title string) (store.Task, error) {
	return k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Action: id, Title: title,
		Description: title + ". " + "Notes", Spec: k.ActionSpec()})
}

// Machine registers a model machine (an LLM node) that is online now, reports
// `rep` and lists `models` for pipelines.
func (k *Kit) Machine(name string, rep protocol.LLMReportRequest, models ...string) store.LLMNode {
	k.T.Helper()
	q := k.St.Q()
	row, err := q.CreateLLMToken(k.Ctx, crypt.Hash("lreg_"+name), k.Clock.Now(), k.Clock.Now().Add(time.Hour))
	k.Must(err)
	n, err := q.RegisterLLMNode(k.Ctx, row.ID, name, crypt.Hash("flk_"+name), []byte(`{"os":"windows","arch":"amd64","version":"0.1.0"}`), k.Clock.Now())
	k.Must(err)
	if models == nil {
		models = []string{}
	}
	k.Must(q.SetLLMModels(k.Ctx, n.ID, models))
	k.MachineReport(n, rep)
	n, err = q.LLMNodeByID(k.Ctx, n.ID)
	k.Must(err)
	return n
}

// MachineReport is a report of the machine now; it returns the command the farm
// gave in the answer, if any.
func (k *Kit) MachineReport(n store.LLMNode, rep protocol.LLMReportRequest) *protocol.LLMCommand {
	k.T.Helper()
	give, err := k.St.LLMReport(k.Ctx, n.ID, protocol.EnsureLLMReport(rep), k.Clock.Now())
	k.Must(err)
	return give
}

// MachineNode reloads a machine.
func (k *Kit) MachineNode(id int64) store.LLMNode {
	k.T.Helper()
	n, err := k.St.Q().LLMNodeByID(k.Ctx, id)
	k.Must(err)
	return n
}

// StrataReport is a Strata machine that has `installed` models installed (all
// ready), `loaded` of them loaded and ready (the id on the share is "api-"+model),
// and its share on at url.
func StrataReport(url string, installed []string, loaded ...string) protocol.LLMReportRequest {
	r := protocol.LLMReportRequest{Host: protocol.HostOK, HostKind: protocol.HostStrata,
		Share: protocol.LLMShare{URL: url, State: protocol.ShareOn}}
	for _, m := range installed {
		r.Installed = append(r.Installed, protocol.LLMInstalled{Model: m, Name: m, Ready: true})
	}
	for _, m := range loaded {
		ctx := 32768
		r.Loaded = append(r.Loaded, protocol.LLMLoaded{Model: m, APIModelID: "api-" + m, Status: "ready", Context: &ctx})
	}
	return protocol.EnsureLLMReport(r)
}
