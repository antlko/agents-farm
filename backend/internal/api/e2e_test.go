package api_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/testkit"
)

const patchV1 = "diff --git a/limits.go b/limits.go\nnew file mode 100644\n--- /dev/null\n+++ b/limits.go\n@@ -0,0 +1,2 @@\n+package main\n+var limit = 3\n"
const patchV2 = patchV1 + "diff --git a/limits_test.go b/limits_test.go\nnew file mode 100644\n--- /dev/null\n+++ b/limits_test.go\n@@ -0,0 +1 @@\n+package main\n"

// TestWorkerOverHTTPTakesATaskFromCreationToCompleted is the acceptance test of
// contract B: a worker that only speaks HTTP runs a task through a rejected
// check and a rejected review to a pull request.
func TestWorkerOverHTTPTakesATaskFromCreationToCompleted(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var tokenCreated dto.WorkerTokenCreated
	e.mustStatus(e.browser("POST", "/api/worker-tokens", nil), 201).JSON(&tokenCreated)
	if want := "curl -fsSL " + e.srv.URL + "/install.sh | sh -s -- --token " + tokenCreated.Token; tokenCreated.Command != want {
		t.Fatalf("command %q want %q", tokenCreated.Command, want)
	}
	var ts dto.WorkerTokenStatus
	e.mustStatus(e.browser("GET", "/api/worker-tokens/"+itoa(tokenCreated.ID), nil), 200).JSON(&ts)
	if ts.Status != "waiting" || ts.Worker != nil {
		t.Fatalf("token status %+v", ts)
	}
	n := e.newWorker("pve-vm")
	if n.name != "pve-vm" {
		t.Fatal(n.name)
	}

	// a project with a GitHub repository and a token
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "payments", AllWorkers: true, SetupScript: "make deps",
		Instructions: "Use tabs.", Repositories: []dto.RepositoryInput{{URL: "https://github.com/acme/payments", Token: "ghp_testtoken"}}}), 201).JSON(&proj)
	if len(proj.Repositories) != 1 || !proj.Repositories[0].HasToken || proj.Repositories[0].Provider != "github" || proj.Repositories[0].BaseBranch != "main" || proj.DefaultPipelineID != nil {
		t.Fatalf("project %+v", proj)
	}

	// round 1: the built-in pipelines have no check step, so the test brings
	// its own pipeline with a check (2 slots) and a review
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: "name: Full\nsteps:\n  - {id: code, type: agent, profile: claude}\n" +
		"  - {id: test, type: check, slots: 2, run: make test, on_fail: {goto: code, max: 3}}\n" +
		"  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}), 201)
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
		Description: "Add card limits\nPer-card monthly limits.", DoneWhen: "tests pass", PipelineName: "Full"}), 201).JSON(&task)
	if task.Status != "queued" || task.Title != "Add card limits" || len(task.Steps) != 5 || task.Actions[0] != "cancel" || task.QueueReason == nil {
		t.Fatalf("task %+v", task.TaskRow)
	}
	id := itoa(task.ID)

	// ---- code, attempt 1 ----
	c := n.claim()
	if c.Assignment == nil {
		t.Fatal("no assignment")
	}
	code1 := *c.Assignment
	if code1.Step.Key != "code" || !strings.Contains(code1.Prompt, "Use tabs.") || !code1.Repo.NeedsCredential || code1.Repo.URL != "https://github.com/acme/payments" {
		t.Fatalf("code1 %+v", code1)
	}
	n.started(code1, "base123")
	var sec protocol.SecretsResponse
	e.mustStatus(n.call("POST", stepURL(code1, "/secrets", ""), nil), 200).JSON(&sec)
	if sec.Git == nil || sec.Git.Password != "ghp_testtoken" || sec.Git.Username != "x-access-token" {
		t.Fatalf("git credential %+v", sec.Git)
	}
	off := n.logs(code1, 0, "agent: reading the repo\n")
	n.logs(code1, off, "agent: done\n")
	info := n.patch(code1, patchV1)
	e.mustStatus(n.result(code1, protocol.ResultRequest{Outcome: "passed", DurationS: 30, Patch: &info, Model: ptr("claude-opus-5"), Usage: &protocol.Usage{InputTokens: 1000, OutputTokens: 200}}), 200) // an older worker: sums only
	n.beat()                                                                                                                                                                                              // a quiet heartbeat

	// ---- tests fail once ----
	chk1 := *n.claim().Assignment
	if chk1.Step.Key != "test" || chk1.Run != "make test" || chk1.Slots != 2 || !chk1.HasPatch || chk1.Repo.BaseSHA == nil || *chk1.Repo.BaseSHA != "base123" {
		t.Fatalf("chk1 %+v", chk1)
	}
	n.started(chk1, "base123")
	n.logs(chk1, 0, "=== RUN TestLimit\n--- FAIL: TestLimit (0.00s)\n    limit_test.go:12: expected 3, got 4\nFAIL\n")
	e.mustStatus(n.result(chk1, protocol.ResultRequest{Outcome: "rejected", ExitCode: ptr(1), DurationS: 4}), 200)

	var d dto.TaskDetail
	e.mustStatus(e.browser("GET", "/api/tasks/"+id, nil), 200).JSON(&d)
	if d.Status != "queued" || d.Steps[1].LoopsUsed != 1 || d.Steps[0].Attempt != 2 || d.Steps[1].Status != "pending" {
		t.Fatalf("after reject: %s steps=%+v", d.Status, d.Steps[:2])
	}

	// ---- code again, now with the failure in the prompt ----
	code2 := *n.claim().Assignment
	if code2.Step.Key != "code" || code2.Attempt != 2 || !code2.HasPatch || !strings.Contains(code2.Prompt, "expected 3, got 4") {
		t.Fatalf("code2 %+v", code2)
	}
	n.started(code2, "base123")
	info = n.patch(code2, patchV2)
	e.mustStatus(n.result(code2, protocol.ResultRequest{Outcome: "passed", DurationS: 20, Patch: &info, Model: ptr("claude-opus-5"), Usage: &protocol.Usage{InputTokens: 70, OutputTokens: 30, CostUSD: 0.5,
		Models: []protocol.ModelUsage{{Model: "claude-opus-5", InputTokens: 10, CacheReadTokens: 50, CacheWriteTokens: 10, OutputTokens: 20, ReasoningTokens: 5, CostUSD: 0.4}, {Model: "claude-haiku-5", InputTokens: 1, OutputTokens: 10, CostUSD: 0.1}}}}), 200)
	chk2 := *n.claim().Assignment
	n.started(chk2, "base123")
	e.mustStatus(n.result(chk2, protocol.ResultRequest{Outcome: "passed", ExitCode: ptr(0), DurationS: 5}), 200)

	// ---- review asks for changes once ----
	rev1 := *n.claim().Assignment
	if rev1.Step.Key != "review" || !strings.Contains(rev1.Prompt, "limits_test.go") || !strings.Contains(rev1.Prompt, "Tests: passed") {
		t.Fatalf("rev1 %+v", rev1)
	}
	n.started(rev1, "base123")
	e.mustStatus(n.result(rev1, protocol.ResultRequest{Outcome: "rejected", DurationS: 10, Review: &protocol.Review{Verdict: "changes", Remarks: "Rename limit to monthlyLimit"}}), 200)
	code3 := *n.claim().Assignment
	if code3.Step.Key != "code" || code3.Attempt != 3 || !strings.Contains(code3.Prompt, "Rename limit to monthlyLimit") {
		t.Fatalf("code3 %+v", code3)
	}
	n.started(code3, "base123")
	info = n.patch(code3, strings.ReplaceAll(patchV2, "limit = 3", "monthlyLimit = 3"))
	e.mustStatus(n.result(code3, protocol.ResultRequest{Outcome: "passed", DurationS: 8, Patch: &info}), 200)
	for _, key := range []string{"test", "review"} {
		a := *n.claim().Assignment
		if a.Step.Key != key {
			t.Fatalf("want %s, got %s", key, a.Step.Key)
		}
		n.started(a, "base123")
		req := protocol.ResultRequest{Outcome: "passed", DurationS: 6}
		if key == "review" {
			req.Review = &protocol.Review{Verdict: "ok", Remarks: "Looks good."}
		}
		e.mustStatus(n.result(a, req), 200)
	}

	// ---- waiting for approval ----
	e.mustStatus(e.browser("GET", "/api/tasks/"+id, nil), 200).JSON(&d)
	if d.Status != "needs_human" || *d.HumanReason != "approval" || d.StageLabel != "Waiting for approval" || !d.TestsChanged ||
		strings.Join(d.Actions, ",") != "approve,send_back,cancel" || d.PatchSHA256 == nil {
		t.Fatalf("approval wait: %+v actions=%v", d.TaskRow, d.Actions)
	}
	if d.Subtitle != "Checks and review passed, tests were changed" || strings.Join(d.Segments, ",") != "passed,passed,passed,waiting,pending" {
		t.Fatalf("subtitle=%q segments=%v", d.Subtitle, d.Segments)
	}
	runs := []int{len(d.Steps[0].Runs), len(d.Steps[1].Runs), len(d.Steps[2].Runs)}
	if runs[0] != 3 || runs[1] != 3 || runs[2] != 2 || d.Steps[1].Runs[0].Status != "rejected" || d.Steps[2].Runs[0].Review.Remarks != "Rename limit to monthlyLimit" {
		t.Fatalf("runs %v %+v", runs, d.Steps[1].Runs)
	}
	if d.Tokens.Input != 1070 || d.Tokens.Output != 230 {
		t.Fatalf("tokens %+v", d.Tokens)
	}
	// by model over every run of the task: the run with no split (an older worker) is its own
	// row, flagged, and the run with a split is added as it is
	wantModels := []dto.ModelTokens{
		{Model: "claude-opus-5", Input: 1000, Output: 200},
		{Model: "claude-opus-5", Split: true, Input: 10, CacheRead: 50, CacheWrite: 10, Output: 20, Reasoning: 5, CostUSD: 0.4},
		{Model: "claude-haiku-5", Split: true, Input: 1, Output: 10, CostUSD: 0.1},
	}
	if !reflect.DeepEqual(d.Tokens.Models, wantModels) {
		t.Fatalf("models %+v\nwant %+v", d.Tokens.Models, wantModels)
	}
	var diff dto.TaskDiff
	e.mustStatus(e.browser("GET", "/api/tasks/"+id+"/diff", nil), 200).JSON(&diff)
	if diff.BaseSHA != "base123" || diff.PatchSHA256 != *d.PatchSHA256 || len(diff.Files) != 2 || diff.Files[0].Path != "limits.go" || !diff.Files[1].IsTest || !strings.Contains(diff.Files[0].Patch, "monthlyLimit") {
		t.Fatalf("diff %+v", diff)
	}
	// the dashboard reads the log of an earlier attempt, complete
	lg := e.mustStatus(e.browser("GET", "/api/tasks/"+id+"/steps/"+itoa(code1.StepID)+"/log?attempt=1&offset=0", nil), 200)
	if string(lg.Body) != "agent: reading the repo\nagent: done\n" || lg.Header.Get("X-Log-Size") != "36" || lg.Header.Get("X-Log-Complete") != "true" {
		t.Fatalf("log %q %v", lg.Body, lg.Header)
	}
	if lg := e.mustStatus(e.browser("GET", "/api/tasks/"+id+"/steps/"+itoa(code1.StepID)+"/log?attempt=1&offset=24", nil), 200); string(lg.Body) != "agent: done\n" {
		t.Fatalf("offset read %q", lg.Body)
	}

	// ---- approval ----
	if r := e.browser("POST", "/api/tasks/"+id+"/approve", dto.ApproveRequest{PatchSHA256: "stale"}); r.StatusCode != 409 || !strings.Contains(string(r.Body), "diff_changed") {
		t.Fatalf("stale approve: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("POST", "/api/tasks/"+id+"/approve", dto.ApproveRequest{PatchSHA256: *d.PatchSHA256}), 200).JSON(&d)
	if d.Status != "queued" || strings.Join(d.Actions, ",") != "cancel" {
		t.Fatalf("approved: %s %v", d.Status, d.Actions)
	}

	// ---- pull request ----
	pr := *n.claim().Assignment
	wantBranch := "farm/task-" + id + "-add-card-limits"
	if pr.Step.Type != "pull_request" || pr.Push == nil || pr.Push.Branch != wantBranch || !strings.Contains(pr.Push.Message, "Add card limits") || !pr.HasPatch {
		t.Fatalf("pr %+v", pr)
	}
	n.started(pr, "base123")
	e.mustStatus(n.result(pr, protocol.ResultRequest{Outcome: "passed", DurationS: 3, Push: &protocol.PushResult{Branch: wantBranch, HeadSHA: "feed123"}}), 200)
	e.mustStatus(e.browser("GET", "/api/tasks/"+id, nil), 200).JSON(&d)
	if d.Status != "running" || d.StageLabel != "Opening pull request" {
		t.Fatalf("open_pr phase: %s %s", d.Status, d.StageLabel)
	}
	e.k.Must(e.k.F.ProcessOpenPR(e.k.Ctx))
	e.mustStatus(e.browser("GET", "/api/tasks/"+id, nil), 200).JSON(&d)
	if d.Status != "completed" || d.PRURL == nil || *d.PRURL != "https://github.com/acme/payments/pull/84" || *d.Branch != wantBranch || d.StageLabel != "All steps passed" {
		t.Fatalf("completed: %+v", d.TaskRow)
	}
	if len(e.gh.calls) != 1 || !strings.Contains(e.gh.calls[0], `"head":"`+wantBranch+`"`) || !strings.Contains(e.gh.calls[0], `"base":"main"`) || e.gh.auth[0] != "Bearer ghp_testtoken" {
		t.Fatalf("github calls %v %v", e.gh.calls, e.gh.auth)
	}
	for _, s := range d.Steps {
		if s.Status != "passed" {
			t.Fatalf("step %s is %s", s.Key, s.Status)
		}
	}
	if len(d.Events) < 10 || d.Events[0].Text != "Task created" || d.Events[len(d.Events)-1].Status != "completed" {
		t.Fatalf("events %+v", d.Events)
	}

	// the dashboard's lists agree
	var list dto.TaskList
	e.mustStatus(e.browser("GET", "/api/tasks?status=completed", nil), 200).JSON(&list)
	if list.Total != 1 || list.StatusCounts.Completed != 1 || list.StatusCounts.All != 1 || list.Items[0].Worker == nil || list.Items[0].Worker.Name != "pve-vm" {
		t.Fatalf("list %+v", list)
	}
	var ov dto.Overview
	e.mustStatus(e.browser("GET", "/api/overview", nil), 200).JSON(&ov)
	if ov.Counters.Queued.Count != 0 || ov.Counters.Running.Count != 0 || len(ov.Counters.NeedsHuman.Series) != 12 || ov.Alerts == nil {
		t.Fatalf("overview %+v", ov)
	}
	e.mustStatus(e.browser("GET", "/api/worker-tokens/"+itoa(tokenCreated.ID), nil), 200).JSON(&ts)
	if ts.Status != "waiting" { // the token created at the top was never used; newWorker made its own
		t.Fatalf("unused token %+v", ts)
	}
	e.k.Clock.Advance(2 * time.Hour)
	e.mustStatus(e.browser("GET", "/api/worker-tokens/"+itoa(tokenCreated.ID), nil), 200).JSON(&ts)
	if ts.Status != "expired" {
		t.Fatalf("expired token %+v", ts)
	}
	_ = testkit.SamplePatch
}
