package flow_test

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func sp(s string) *string { return &s }

const codeApproveYAML = `name: Small
steps:
  - {id: code, type: agent, profile: claude}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

const testStepYAML = `name: T
steps:
  - {id: code, type: agent, profile: claude}
  - id: look
    type: check
    name: Look at the site
    profile: claude
    prompt: Open the page and add a note.
    on_fail: {goto: code, max: 2}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

const reportingStepYAML = `name: T
steps:
  - {id: code, type: agent, profile: claude}
  - id: look
    type: check
    name: Look at the site
    run: make deploy
    profile: claude
    prompt: Open the page.
    blocking: false
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

func kitWith(t *testing.T, yaml string, mutate func(*flow.NewTaskInput)) (*testkit.Kit, store.Worker, store.Task) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 4, nil)
	return k, w, k.Task(p, r, k.Spec(yaml), mutate)
}

func changes(remarks string) protocol.ResultRequest {
	return protocol.ResultRequest{Outcome: "passed", DurationS: 3, Review: &protocol.Review{Verdict: "changes", Remarks: remarks}}
}

func okVerdict() protocol.ResultRequest {
	return protocol.ResultRequest{Outcome: "passed", DurationS: 3, Review: &protocol.Review{Verdict: "ok", Remarks: "I tried it"}}
}

func runsOf(k *testkit.Kit, taskID int64, key string) []store.StepRun {
	k.T.Helper()
	st := k.Step(taskID, key)
	all, err := k.St.Q().RunsOfTask(k.Ctx, taskID)
	k.Must(err)
	var out []store.StepRun
	for _, r := range all {
		if r.StepID == st.ID {
			out = append(out, r)
		}
	}
	return out
}

func events(k *testkit.Kit, taskID int64) string {
	ev, err := k.St.Q().EventsOfTask(k.Ctx, taskID)
	k.Must(err)
	var out []string
	for _, e := range ev {
		out = append(out, e.Text)
	}
	return strings.Join(out, "\n")
}

// ---- 5.5 the test step ----

func TestTesterOkPassesAndChangesGoBackWithTheRemarks(t *testing.T) {
	k, w, task := kitWith(t, testStepYAML, nil)
	k.Pass(w, k.MustClaim(w))
	look := k.MustClaim(w)
	if look.Step.Type != "check" || look.Run != "" || look.SetupCommand != "make deps" || !strings.Contains(look.Prompt, "# What to test") {
		t.Fatalf("a test with a prompt only: no script (the project's legacy command must not fill it), the setup script, a prompt: %+v", look)
	}
	k.Must(k.Result(w, look, changes("The note is gone after a reload.")))
	k.Must(k.Result(w, look, changes("The note is gone after a reload."))) // a repeat is a no-op
	if got := k.Step(task.ID, "look"); got.Status != "pending" || got.LoopsUsed != 1 {
		t.Fatalf("look %+v", got)
	}
	if k.Step(task.ID, "code").Status != "queued" {
		t.Fatal("back to Code")
	}
	if rs := runsOf(k, task.ID, "look"); len(rs) != 1 || rs[0].Status != "rejected" {
		t.Fatalf("the run keeps the true outcome: %+v", rs)
	}
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	if len(notes) != 1 || notes[0].Kind != "check_failed" || notes[0].Body != "The test \"Look at the site\" found problems:\n\nThe note is gone after a reload." {
		t.Fatalf("notes %+v", notes)
	}
	code := k.MustClaim(w)
	if !strings.Contains(code.Prompt, "The last check failed") || !strings.Contains(code.Prompt, "The note is gone after a reload.") {
		t.Error("the Code prompt carries the tester's remarks")
	}
	k.Pass(w, code)
	look = k.MustClaim(w)
	k.Must(k.Result(w, look, okVerdict()))
	k.Must(k.Result(w, look, okVerdict()))
	if got := k.Step(task.ID, "look"); got.Status != "passed" {
		t.Fatalf("look %+v", got)
	}
	if got := k.Reload(task.ID); got.Status != "needs_human" {
		t.Fatalf("task %s", got.Status)
	}
}

func TestTesterScriptFailureNoteUsesTheTextOfTheMarkedLog(t *testing.T) {
	k, w, task := kitWith(t, strings.Replace(testStepYAML, "prompt: Open", "run: make deploy\n    prompt: Open", 1), nil)
	k.Pass(w, k.MustClaim(w))
	look := k.MustClaim(w)
	if look.Run != "make deploy" {
		t.Fatalf("run %q", look.Run)
	}
	log := protocol.LogRecord("x", "deploying...") + protocol.LogRecord("x", `{"type":"not an event"}`) + protocol.LogRecord("f", "[farm] The script failed with exit code 2") +
		protocol.LogRecord("m", "agent talk that must not appear")
	k.Must(k.Files.Append(files.LogPath(task.ID, look.StepID, 1), []byte(log)))
	two := 2
	k.Must(k.Result(w, look, protocol.ResultRequest{Outcome: "rejected", ExitCode: &two, Message: sp("The script exited with code 2."), DurationS: 3}))
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	if len(notes) != 1 {
		t.Fatalf("notes %+v", notes)
	}
	b := notes[0].Body
	if strings.ContainsRune(b, '\x1e') || !strings.Contains(b, "deploying...") || !strings.Contains(b, "The script failed with exit code 2") ||
		!strings.Contains(b, "(exit code 2): The script exited with code 2.") || strings.Contains(b, "agent talk") {
		t.Fatalf("note %q", b)
	}
}

func TestTesterWithoutAVerdictIsAnErrorAndARepeatIsQuiet(t *testing.T) {
	k, w, task := kitWith(t, testStepYAML, nil)
	k.Pass(w, k.MustClaim(w))
	look := k.MustClaim(w)
	req := protocol.ResultRequest{Outcome: "passed", DurationS: 3}
	k.Must(k.Result(w, look, req))
	k.Must(k.Result(w, look, req))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != protocol.ReasonNoVerdict || str(got.FailureMessage) != "The tester did not write a valid /farm/out/review.json." {
		t.Fatalf("%s %s %q", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	if rs := runsOf(k, task.ID, "look"); rs[0].Status != "error" || str(rs[0].ReasonCode) != protocol.ReasonNoVerdict {
		t.Fatalf("the run says what happened: %+v", rs[0])
	}
}

func TestReviewerWithoutAVerdictLeavesAnErrorRun(t *testing.T) {
	k, w, task := defaultFarm(t, "")
	k.Pass(w, k.MustClaim(w))
	rv := k.MustClaim(w)
	k.Must(k.Result(w, rv, protocol.ResultRequest{Outcome: "passed", DurationS: 1}))
	if k.Reload(task.ID).Status != "failed" {
		t.Fatal("the task fails")
	}
	if rs := runsOf(k, task.ID, "review"); rs[0].Status != "error" {
		t.Fatalf("the run is %q, not passed", rs[0].Status)
	}
}

func TestBlockingTestStopsOnError(t *testing.T) {
	k, w, task := kitWith(t, testStepYAML, nil)
	k.Pass(w, k.MustClaim(w))
	look := k.MustClaim(w)
	k.Must(k.Result(w, look, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), DurationS: 1}))
	if got := k.Reload(task.ID); got.Status != "failed" || str(got.FailureCode) != protocol.ReasonHarnessFailed {
		t.Fatalf("%s %s", got.Status, str(got.FailureCode))
	}
}

func TestOnlyReportingTestRecordsAndTheTaskGoesOn(t *testing.T) {
	for name, req := range map[string]protocol.ResultRequest{
		"tester says changes": changes("The button is gone."),
		"script fails":        {Outcome: "rejected", ExitCode: new(int), Message: sp("The script exited with code 1."), DurationS: 2},
		"no verdict":          {Outcome: "passed", DurationS: 2},
		"harness failed":      {Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), DurationS: 2},
	} {
		t.Run(name, func(t *testing.T) {
			k, w, task := kitWith(t, reportingStepYAML, nil)
			k.Pass(w, k.MustClaim(w))
			look := k.MustClaim(w)
			k.Must(k.Result(w, look, req))
			k.Must(k.Result(w, look, req)) // a repeat compares with the run, not the step
			st := k.Step(task.ID, "look")
			if st.Status != "passed" || st.LoopsUsed != 0 {
				t.Fatalf("the step passes: %+v", st)
			}
			if got := k.Reload(task.ID); got.Status != "needs_human" {
				t.Fatalf("the task goes on to approval, got %s", got.Status)
			}
			rs := runsOf(k, task.ID, "look")
			if len(rs) != 1 || rs[0].Status == "passed" {
				t.Fatalf("the run keeps the true outcome: %+v", rs)
			}
			if !flow.FoundProblems(st, &rs[0]) {
				t.Error("found problems")
			}
			if !strings.Contains(events(k, task.ID), "Look at the site found problems (it only reports)") {
				t.Errorf("events:\n%s", events(k, task.ID))
			}
			if notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID); len(notes) != 0 {
				t.Errorf("nothing goes back to Code: %+v", notes)
			}
		})
	}
}

func TestOnlyReportingTestThatPassesHasNoProblems(t *testing.T) {
	k, w, task := kitWith(t, reportingStepYAML, nil)
	k.Pass(w, k.MustClaim(w))
	look := k.MustClaim(w)
	k.Must(k.Result(w, look, okVerdict()))
	rs := runsOf(k, task.ID, "look")
	if flow.FoundProblems(k.Step(task.ID, "look"), &rs[0]) || flow.FoundProblems(k.Step(task.ID, "look"), nil) {
		t.Fatal("no problems")
	}
}

func TestOnlyReportingTestStillFailsOnSetupAndTimeout(t *testing.T) {
	for _, code := range []string{protocol.ReasonSetupFailed, protocol.ReasonTimeout, protocol.ReasonOutOfMemory} {
		k, w, task := kitWith(t, reportingStepYAML, nil)
		k.Pass(w, k.MustClaim(w))
		look := k.MustClaim(w)
		k.Must(k.Result(w, look, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(code), DurationS: 1}))
		if got := k.Reload(task.ID); got.Status != "failed" || str(got.FailureCode) != code {
			t.Fatalf("%s: %s %s", code, got.Status, str(got.FailureCode))
		}
	}
}

func TestUsageLimitReleaseOfATesterRequeuesIt(t *testing.T) {
	k, w, task := kitWith(t, testStepYAML, nil)
	k.Pass(w, k.MustClaim(w))
	look := k.MustClaim(w)
	k.Must(k.Result(w, look, protocol.ResultRequest{Outcome: "released", ReasonCode: sp(protocol.ReasonUsageLimit), DurationS: 1}))
	if got := k.Step(task.ID, "look"); got.Status != "queued" || got.Attempt != 2 {
		t.Fatalf("%+v", got)
	}
}

// ---- 5.5 and the CheckSpec rules ----

func TestCheckNeedsAScriptOrAPrompt(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.TestCommand = "" })
	bare := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: test, type: check}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: bare})
	if fe, ok := err.(*flow.Error); !ok || fe.Msg != "The step Tests needs a script or a prompt." {
		t.Fatalf("%v", err)
	}
	k.Task(p, r, k.Spec(testStepYAML), nil) // a prompt is enough
	p2, r2 := k.Project("legacy", func(p *store.Project) { p.TestCommand = "make legacy" })
	task := k.Task(p2, r2, bare, nil)
	spec, _ := flow.SpecOf(task)
	if spec.Steps[spec.Index("test")].Run != "make legacy" {
		t.Error("an empty check still gets the legacy command")
	}
	task = k.Task(p2, r2, k.Spec(testStepYAML), nil)
	spec, _ = flow.SpecOf(task)
	if got := spec.Steps[spec.Index("look")].Run; got != "" {
		t.Errorf("a test with a prompt does not run an old script: %q", got)
	}
}

func TestMissingHelperIsNamedBeforeTheTaskIsCreated(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	spec := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, name: Code, profile: claude, subagents: [researcher, reviewer-db]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: spec})
	want := "The helper reviewer-db does not exist in this project. Add it on the Agents tab or remove it from the step Code."
	if fe, ok := err.(*flow.Error); !ok || fe.Msg != want {
		t.Fatalf("%v", err)
	}
	pid := p.ID
	_, err = k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{ProjectID: &pid, Name: "reviewer-db", Title: "R", Tools: []string{"Read"}, Instructions: "x"}, k.Clock.Now())
	k.Must(err)
	k.Task(p, r, spec, nil)
	_, err = k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: "farm-helper", Title: "F", Tools: []string{"Read"}, Instructions: "x"}, k.Clock.Now())
	k.Must(err)
	farmSpec := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, subagents: [farm-helper]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	k.Task(p, r, farmSpec, nil)
}

// ---- 5.2 summaries ----

const fullReport = "# Added the card limit\n## Summary\nLimit is 10.\n## Decisions\n- chose 10\n- kept the old API\n## Checks run\n`make test`: passed\n## Not done\nThe docs are not updated.\n## Details\nlong text\n"

func summaryOf(k *testkit.Kit, id int64) store.TaskSummary {
	k.T.Helper()
	s, err := k.St.Q().SummaryOfTask(k.Ctx, id)
	k.Must(err)
	return s
}

// finish approves the task and runs its pull request step to the end.
func finish(k *testkit.Kit, w store.Worker, taskID int64) {
	k.T.Helper()
	k.Approve(taskID)
	k.Pass(w, k.MustClaim(w))
}

func TestSummaryOfAnApprovedTask(t *testing.T) {
	k, w, task := kitWith(t, codeApproveYAML, nil)
	a := k.MustClaim(w)
	k.Upload(a, testkit.SamplePatch)
	req := rep(fullReport, protocol.ReportFile)
	req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}
	k.Must(k.Result(w, a, req))
	if _, err := k.St.Q().SummaryOfTask(k.Ctx, task.ID); err == nil {
		t.Fatal("no summary before the task is completed")
	}
	finish(k, w, task.ID)
	if k.Reload(task.ID).Status != "completed" {
		t.Fatal("not completed")
	}
	s := summaryOf(k, task.ID)
	if s.Title != "Added the card limit" || !s.InPrompts || s.Hidden {
		t.Fatalf("%+v", s)
	}
	if s.Body != "Limit is 10.\n\nDecisions:\n- chose 10\n- kept the old API\n\nNot done:\n- The docs are not updated." {
		t.Fatalf("body %q", s.Body)
	}
}

func TestSummaryLeavesOutNothingAndCountsTheLoops(t *testing.T) {
	yaml := "name: L\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: test, type: check, name: Tests, run: make test, on_fail: {goto: code, max: 3}}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
	k, w, task := kitWith(t, yaml, nil)
	for i := 0; i < 2; i++ {
		k.Pass(w, k.MustClaim(w))
		k.Must(k.Result(w, k.MustClaim(w), fail("", "red")))
	}
	a := k.MustClaim(w)
	req := rep(strings.Replace(fullReport, "The docs are not updated.", "Nothing", 1), protocol.ReportFile)
	req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}
	k.Must(k.Result(w, a, req))
	k.Pass(w, k.MustClaim(w))
	finish(k, w, task.ID)
	s := summaryOf(k, task.ID)
	if strings.Contains(s.Body, "Not done") || !strings.HasSuffix(s.Body, "On the way: Tests failed 2 times.") {
		t.Fatalf("body %q", s.Body)
	}
}

func TestSummaryFromFinalMessageAndFreeFormReports(t *testing.T) {
	k, w, task := kitWith(t, codeApproveYAML, nil)
	a := k.MustClaim(w)
	long := "# Done\n" + strings.Repeat("ééééé ", 300)
	req := rep(long, protocol.ReportFinalMessage)
	req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}
	k.Must(k.Result(w, a, req))
	finish(k, w, task.ID)
	s := summaryOf(k, task.ID)
	if len([]rune(s.Body)) > 600 || !s.InPrompts || s.Title != "Done" || !strings.HasPrefix(s.Body, "ééééé") {
		t.Fatalf("a final message is cut to 600 characters: %d %+v", len([]rune(s.Body)), s)
	}
	k2, w2, task2 := defaultFarm(t, "")
	k2.Must(k2.Result(w2, k2.MustClaim(w2), rep("# Only a title\nSome words without sections.\n", protocol.ReportFile)))
	if s := summaryOf(k2, task2.ID); s.Body != "Some words without sections." || s.Title != "Only a title" {
		t.Fatalf("%+v", s)
	}
}

func TestSummaryReopenedKeepsHiddenAndFailedTasksHaveNone(t *testing.T) {
	k, w, task := defaultFarm(t, "")
	k.Must(k.Result(w, k.MustClaim(w), rep(reportMD, protocol.ReportFile)))
	first := summaryOf(k, task.ID)
	ok, err := k.St.Q().HideSummary(k.Ctx, task.ProjectID, task.ID)
	k.Must(err)
	if !ok {
		t.Fatal("hide")
	}
	k.Must(k.F.SendBack(k.Ctx, task.ID, "more"))
	k.Must(k.Result(w, k.MustClaim(w), rep(strings.Replace(reportMD, "Limit is 10.", "Limit is 12.", 1), protocol.ReportFile)))
	again := summaryOf(k, task.ID)
	if !strings.Contains(again.Body, "Limit is 12.") || strings.Contains(first.Body, "12") || !again.Hidden {
		t.Fatalf("the row is replaced and stays hidden: %+v", again)
	}
	k3, w3, task3 := defaultFarm(t, "")
	k3.Must(k3.Result(w3, k3.MustClaim(w3), protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), DurationS: 1}))
	if _, err := k3.St.Q().SummaryOfTask(k3.Ctx, task3.ID); err == nil {
		t.Error("a failed task has no summary")
	}
	k4, _, task4 := defaultFarm(t, "")
	k4.Must(k4.F.Cancel(k4.Ctx, task4.ID))
	if _, err := k4.St.Q().SummaryOfTask(k4.Ctx, task4.ID); err == nil {
		t.Error("a canceled task has no summary")
	}
}

func TestBackfillSummariesIsIdempotent(t *testing.T) {
	k, w, task := defaultFarm(t, "")
	k.Must(k.Result(w, k.MustClaim(w), rep(reportMD, protocol.ReportFile)))
	_, err := k.Pool.Exec(k.Ctx, `DELETE FROM task_summaries`)
	k.Must(err)
	k.Must(k.F.BackfillSummaries(k.Ctx))
	k.Must(k.F.BackfillSummaries(k.Ctx))
	var n int
	k.Must(k.Pool.QueryRow(k.Ctx, `SELECT count(*) FROM task_summaries WHERE task_id=$1`, task.ID).Scan(&n))
	if n != 1 || summaryOf(k, task.ID).Title != "Added the card limit" {
		t.Fatalf("%d rows", n)
	}
}

// ---- 5.4 suggestions ----

func suggestingTask(t *testing.T) (*testkit.Kit, store.Worker, store.Task) {
	yes := true
	return kitWith(t, codeApproveYAML, func(in *flow.NewTaskInput) { in.SuggestFacts = &yes })
}

func fact(body string) protocol.Proposal {
	return protocol.Proposal{Kind: "fact", Body: body, Tools: []string{}}
}

func withProposals(k *testkit.Kit, a protocol.Assignment, ps ...protocol.Proposal) protocol.ResultRequest {
	req := rep(reportMD, protocol.ReportFile)
	req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}
	req.Proposals = ps
	return req
}

func proposalsOf(k *testkit.Kit, id int64) []store.Proposal {
	k.T.Helper()
	ps, err := k.St.Q().ProposalsOfTask(k.Ctx, id)
	k.Must(err)
	return ps
}

func TestFactsAreAskedOnlyOfTheLastAgentStepOfATaskThatSuggests(t *testing.T) {
	yes := true
	yaml := "name: Two\nsteps:\n  - {id: one, type: agent, profile: claude}\n  - {id: two, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
	k, w, _ := kitWith(t, yaml, func(in *flow.NewTaskInput) { in.SuggestFacts = &yes })
	first := k.MustClaim(w)
	k.Pass(w, first)
	second := k.MustClaim(w)
	if first.Proposals != "" || second.Proposals != protocol.ProposalsFacts {
		t.Fatalf("%q %q", first.Proposals, second.Proposals)
	}
	if !strings.Contains(second.Prompt, "# Notes for later tasks") || strings.Contains(first.Prompt, "# Notes for later tasks") {
		t.Error("the prompt asks the same step")
	}
	k2, w2, _ := kitWith(t, yaml, nil) // the project default is true; tasks created without the box follow it
	k2.Pass(w2, k2.MustClaim(w2))
	if a := k2.MustClaim(w2); a.Proposals != protocol.ProposalsFacts {
		t.Errorf("default %q", a.Proposals)
	}
	no := false
	k3, w3, _ := kitWith(t, yaml, func(in *flow.NewTaskInput) { in.SuggestFacts = &no })
	k3.Pass(w3, k3.MustClaim(w3))
	if a := k3.MustClaim(w3); a.Proposals != "" || strings.Contains(a.Prompt, "Notes for later tasks") {
		t.Errorf("off %q", a.Proposals)
	}
}

func TestSuggestionsAreCleanedLimitedAndFiltered(t *testing.T) {
	k, w, task := suggestingTask(t)
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, withProposals(k, a,
		fact("Migrations run with make migrate; the app does not run them at start."),
		fact("Hidden \u202eevil\u202c text \U000E0041 with \x07 a bell and a trojan\u2066 mark"),
		protocol.Proposal{Kind: "rules", Body: "Use tabs."}, // not asked for
		protocol.Proposal{Kind: "fact", Body: "  "},         // empty
		fact("Tests live in the test directory next to the code they check."),
		fact("A fourth fact is over the limit of three per task."),
	)))
	ps := proposalsOf(k, task.ID)
	if len(ps) != 3 {
		t.Fatalf("at most 3 facts, wrong kinds and empty ones dropped: %d", len(ps))
	}
	for _, p := range ps {
		if p.Kind != "fact" || p.Status != "proposed" || p.ProjectID != task.ProjectID {
			t.Errorf("%+v", p)
		}
	}
	if got := ps[1].Body; got != "Hidden evil text with a bell and a trojan mark" && !strings.Contains(got, "Hidden evil") {
		t.Errorf("hidden characters are removed: %q", got)
	}
	for _, r := range ps[1].Body {
		if r == 0x202e || r == 0x202c || r == 0x2066 || r == 0x7 || (r >= 0xE0000 && r <= 0xE007F) {
			t.Errorf("hidden character %U kept", r)
		}
	}
	if !strings.Contains(events(k, task.ID), "The agent suggested 3 facts for the project memory") {
		t.Errorf("events:\n%s", events(k, task.ID))
	}
	big := fact(strings.Repeat("é", 1200))
	k2, w2, task2 := suggestingTask(t)
	a2 := k2.MustClaim(w2)
	k2.Must(k2.Result(w2, a2, withProposals(k2, a2, big)))
	if ps := proposalsOf(k2, task2.ID); len(ps) != 1 || len(ps[0].Body) > protocol.MaxFactBytes {
		t.Errorf("a long fact is cut to the limit: %d", len(ps))
	}
}

func TestSuggestionsNotAskedForAreIgnored(t *testing.T) {
	no := false
	k, w, task := kitWith(t, codeApproveYAML, func(in *flow.NewTaskInput) { in.SuggestFacts = &no })
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, withProposals(k, a, fact("An unasked fact about migrations and docker."))))
	if len(proposalsOf(k, task.ID)) != 0 {
		t.Fatal("the assignment did not ask")
	}
}

func TestEmptyListKeepsTheOldOnesAndANewListReplacesThem(t *testing.T) {
	k, w, task := suggestingTask(t)
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, withProposals(k, a, fact("The first idea about migrations and containers."))))
	k.Must(k.F.SendBack(k.Ctx, task.ID, "fix a remark"))
	a = k.MustClaim(w)
	k.Must(k.Result(w, a, withProposals(k, a)))
	ps := proposalsOf(k, task.ID)
	if len(ps) != 1 || !strings.Contains(ps[0].Body, "first idea") {
		t.Fatalf("a retry that only fixed a remark keeps the list: %+v", ps)
	}
	k.Must(k.F.SendBack(k.Ctx, task.ID, "again"))
	a = k.MustClaim(w)
	k.Must(k.Result(w, a, withProposals(k, a, fact("A different idea about linting and formatting the sources."))))
	ps = proposalsOf(k, task.ID)
	if len(ps) != 1 || !strings.Contains(ps[0].Body, "different idea") {
		t.Fatalf("a new list replaces the open ones: %+v", ps)
	}
}

func TestNearDuplicateBecomesAnUpdateAndAnIdenticalOneIsDropped(t *testing.T) {
	k, w, task := suggestingTask(t)
	q := k.St.Q()
	old, err := q.InsertFact(k.Ctx, task.ProjectID, "Migrations run with make migrate; the app does not run them at start.", nil, k.Clock.Now())
	k.Must(err)
	other, _ := k.Project("other", nil)
	foreign, err := q.InsertFact(k.Ctx, other.ID, "A fact of another project about kubernetes ingress.", nil, k.Clock.Now())
	k.Must(err)
	a := k.MustClaim(w)
	req := withProposals(k, a,
		fact("Migrations run with make migrate; the app never runs them at start."),
		fact("Migrations run with make migrate; the app does not run them at start."), // identical to a fact
		protocol.Proposal{Kind: "fact", Body: "Something about kubernetes ingress that is new here.", Updates: foreign.ID},
	)
	k.Must(k.Result(w, a, req))
	ps := proposalsOf(k, task.ID)
	if len(ps) != 2 {
		t.Fatalf("the identical text is dropped: %+v", ps)
	}
	if ps[0].UpdatesID == nil || *ps[0].UpdatesID != old.ID {
		t.Errorf("a near duplicate points to the fact it replaces: %+v", ps[0])
	}
	if ps[1].UpdatesID != nil {
		t.Errorf("a fact of another project is never an update target: %+v", ps[1])
	}
	k.Must(k.F.SendBack(k.Ctx, task.ID, "again"))
	a = k.MustClaim(w)
	k.Must(k.Result(w, a, withProposals(k, a,
		protocol.Proposal{Kind: "fact", Body: "Lint with golangci-lint before every push to the repository.", Updates: 999999})))
	if ps := proposalsOf(k, task.ID); len(ps) != 1 || ps[0].UpdatesID != nil {
		t.Errorf("an unknown id is no update: %+v", ps)
	}
}

func TestRejectedSuggestionIsNotSuggestedAgainAndCancelDeletesTheOpenOnes(t *testing.T) {
	k, w, task := suggestingTask(t)
	q := k.St.Q()
	ins, err := q.InsertProposals(k.Ctx, []store.NewProposal{{ProjectID: task.ProjectID, TaskID: task.ID, Kind: "fact", Body: "Never use sudo in the setup scripts of this project."}}, k.Clock.Now())
	k.Must(err)
	if ok, err := q.DecideProposal(k.Ctx, ins[0].ID, "rejected", k.Clock.Now()); err != nil || !ok {
		t.Fatal(err)
	}
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, withProposals(k, a,
		fact("Never use sudo in the setup scripts of this project, ever."),
		fact("Build the web UI with npm run build before the Go server."))))
	open := 0
	for _, p := range proposalsOf(k, task.ID) {
		if p.Status == "proposed" {
			open++
			if !strings.Contains(p.Body, "npm run build") {
				t.Errorf("a text like a rejected one is not suggested again: %q", p.Body)
			}
		}
	}
	if open != 1 {
		t.Fatalf("%d open", open)
	}
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	ps := proposalsOf(k, task.ID)
	if len(ps) != 1 || ps[0].Status != "rejected" {
		t.Fatalf("cancel deletes the open ones and keeps the rejected: %+v", ps)
	}
}

// ---- 5.6 project functions ----

func TestProjectFunctionRunsReadOnlyAndCompletesOnAReport(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	task, err := k.Action(p, r, "setup", "Set up project")
	k.Must(err)
	if task.Action != "setup" || task.SuggestFacts || task.Title != "Set up project" {
		t.Fatalf("%+v", task)
	}
	_, err = k.Action(p, r, "setup", "Set up project")
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrAlreadyRunning || fe.Msg != "Set up project is already running: task #"+itoa(task.ID)+"." {
		t.Fatalf("a second start is refused: %v", err)
	}
	if _, err := k.Action(p, r, "analyse", "Analyse project"); err != nil {
		t.Fatalf("another function may run: %v", err)
	}
	if _, err := k.Action(p, r, "nope", "Nope"); err == nil {
		t.Fatal("an unknown function")
	}
	a := k.MustClaim(w)
	if a.TaskID != task.ID || !a.ReadOnly || a.Proposals != protocol.ProposalsProject || a.SetupCommand != "" || a.Secrets == nil || len(a.Secrets) != 0 {
		t.Fatalf("assignment %+v", a)
	}
	if !strings.Contains(a.Prompt, testkit.SetupAction) || !strings.Contains(a.Prompt, "The workspace is read-only. You are studying the project") || strings.Contains(a.Prompt, "# How to work") {
		t.Fatalf("prompt:\n%s", a.Prompt)
	}
	// the report is the result: no patch, and no "agent finished without changing any files"
	k.Must(k.Result(w, a, rep("# What I found\n## Summary\nA Go service.\n", protocol.ReportFile)))
	got := k.Reload(task.ID)
	if got.Status != "completed" || got.PatchPath != nil {
		t.Fatalf("%s", got.Status)
	}
	if acts := flow.ActionsFor(got, k.Steps(task.ID), 0); len(acts) != 1 || acts[0] != dto.ActionSendBack {
		t.Fatalf("send back works as for any report: %v", acts)
	}
	if _, err := k.Action(p, r, "setup", "Set up project"); err != nil {
		t.Fatalf("a finished function can start again: %v", err)
	}
}

func TestProjectFunctionCompletesOnSuggestionsAloneAndFailsOnNothing(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	task, err := k.Action(p, r, "setup", "Set up project")
	k.Must(err)
	a := k.MustClaim(w)
	req := protocol.ResultRequest{Outcome: "passed", DurationS: 4, Proposals: []protocol.Proposal{
		{Kind: "repo_rules", Path: "AGENTS.md", Body: "# Rules\nBe nice.\n", Note: "already there", Tools: []string{}},
		{Kind: "repo_rules", Path: "../../etc/passwd", Body: "root:x:0:0", Tools: []string{}},
		{Kind: "repo_rules", Body: "no path", Tools: []string{}},
		{Kind: "skill", Name: "go-style", Path: ".claude/skills/go-style/SKILL.md", Body: "---\nname: go-style\ndescription: how Go is written\n---\nUse tabs.", Tools: []string{}},
		{Kind: "skill", Name: "Bad Name", Body: "x", Tools: []string{}},
		{Kind: "agent", Name: "reviewer-db", Body: "Review SQL.", Description: "Checks SQL", Tools: []string{"Read", "Rm"}, Model: "claude-haiku-5-5", Effort: "medium"},
		{Kind: "agent", Name: "planner", Body: "a role name", Tools: []string{"Read"}},
		{Kind: "rules", Body: "Run make test.", Note: "short"},
		{Kind: "setup_script", Body: "npm ci", Tools: []string{}},
		{Kind: "fact", Body: "facts are not asked for here", Tools: []string{}},
		{Kind: "rules", Path: "AGENTS.md", Body: "a path on a kind that cannot import", Tools: []string{}},
	}}
	k.Must(k.Result(w, a, req))
	if got := k.Reload(task.ID); got.Status != "completed" {
		t.Fatalf("a function that only suggested completes: %s %q", got.Status, str(got.FailureMessage))
	}
	var kinds []string
	for _, p := range proposalsOf(k, task.ID) {
		kinds = append(kinds, p.Kind+":"+p.Name+":"+p.Path)
	}
	if got := strings.Join(kinds, " "); got != "repo_rules::AGENTS.md skill:go-style:.claude/skills/go-style/SKILL.md agent:reviewer-db: rules:: setup_script::" {
		t.Fatalf("kept %s", got)
	}
	if !strings.Contains(events(k, task.ID), "The agent suggested 5 items for the project") {
		t.Errorf("events:\n%s", events(k, task.ID))
	}
	var meta string
	for _, p := range proposalsOf(k, task.ID) {
		if p.Kind == "agent" {
			meta = string(p.Meta)
		}
	}
	if !strings.Contains(meta, `"tools": ["Read"]`) && !strings.Contains(meta, `"tools":["Read"]`) {
		t.Errorf("unknown tools are dropped: %s", meta)
	}

	task2, err := k.Action(p, r, "analyse", "Analyse project")
	k.Must(err)
	a2 := k.MustClaim(w)
	k.Must(k.Result(w, a2, protocol.ResultRequest{Outcome: "passed", DurationS: 1}))
	got := k.Reload(task2.ID)
	if got.Status != "failed" || str(got.FailureMessage) != "The agent finished without a report or suggestions." {
		t.Fatalf("%s %q", got.Status, str(got.FailureMessage))
	}
}

func TestProjectFunctionCannotAsk(t *testing.T) {
	k := testkit.New(t)
	k.WithActions()
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	task, err := k.Action(p, r, "analyse", "Analyse project")
	k.Must(err)
	a := k.MustClaim(w)
	if !strings.Contains(a.Prompt, "You cannot ask questions in this step.") || strings.Contains(a.Prompt, "You can ask once") {
		t.Error("the prompt says there are no questions")
	}
	q := "## Which database?\nOptions:\n- a\n- b\n"
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "question", Question: &q, DurationS: 1}))
	if got := k.Reload(task.ID); got.Status != "failed" || str(got.FailureCode) != dto.FailBlocked {
		t.Fatalf("a question never waits for an answer: %s %s", got.Status, str(got.FailureCode))
	}
}
