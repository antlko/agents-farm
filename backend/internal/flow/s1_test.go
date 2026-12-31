package flow_test

import (
	"context"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

const planFirstYAML = `name: Plan first
steps:
  - {id: plan, type: plan, profile: claude, asks: once}
  - {id: code, type: agent, profile: claude}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

const reportMD = "# Added the card limit\n## Summary\nLimit is 10.\n## Decisions\n- chose 10\n## Checks run\n`make test`: passed\n## Not done\nNothing\n## Details\nlong text\n"

func rep(md, source string) protocol.ResultRequest {
	return protocol.ResultRequest{Outcome: "passed", DurationS: 4, Report: &md, ReportSource: &source}
}

func ask(q string) protocol.ResultRequest {
	return protocol.ResultRequest{Outcome: "question", DurationS: 2, Question: &q}
}

func defaultFarm(t *testing.T, yaml string) (*testkit.Kit, store.Worker, store.Task) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	spec := k.DefaultSpec()
	if yaml != "" {
		spec = k.Spec(yaml)
	}
	return k, w, k.Task(p, r, spec, nil)
}

// askCodeYAML is a pipeline whose agent step may ask once (no built-in component asks).
const askCodeYAML = `name: Ask code
steps:
  - {id: code, type: agent, profile: claude, asks: once}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

func stepStatuses(k *testkit.Kit, id int64) string {
	var out []string
	for _, s := range k.Steps(id) {
		out = append(out, s.Key+"="+s.Status)
	}
	return strings.Join(out, " ")
}

// ---- creation (5.7, amendment 4) ----

func TestCreateTaskNeedsAPipeline(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x"})
	fe, ok := err.(*flow.Error)
	if !ok || fe.Msg != "Choose a pipeline." || fe.Fields["pipeline"] == "" {
		t.Fatalf("got %v", err)
	}
}

func TestLegacyTestCommandFillsAnEmptyCheck(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.TestCommand = "make legacy" })
	task := k.Task(p, r, k.FullSpec(), nil)
	spec, err := flow.SpecOf(task)
	k.Must(err)
	if got := spec.Steps[spec.Index("test")].Run; got != "make legacy" {
		t.Fatalf("the check's script is %q", got)
	}
}

func TestMissingSkillAndSetupSecretAreNamed(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.SetupSecrets = []string{"NPM_TOKEN"} })
	spec := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, skills: [style]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: spec})
	_, problems, perr := flow.CheckSpec(k.Ctx, k.St.Q(), p, spec)
	k.Must(perr)
	var texts []string
	for _, pr := range problems {
		texts = append(texts, pr.Text)
	}
	all := strings.Join(texts, "|")
	if err == nil || !strings.Contains(all, "skill style") || !strings.Contains(all, "NPM_TOKEN") {
		t.Fatalf("err=%v problems=%v", err, texts)
	}
}

// ---- plan step (5.1) ----

func TestPlanReportMovesOnAndIsStored(t *testing.T) {
	k, w, task := defaultFarm(t, planFirstYAML)
	a := k.MustClaim(w)
	if a.Step.Type != "plan" {
		t.Fatalf("first step is %s", a.Step.Type)
	}
	model := "claude-opus-x"
	req := rep("# The plan\n## Steps\n1. do it\n", protocol.ReportFile)
	req.Model = &model
	k.Must(k.Result(w, a, req))
	got := k.Reload(task.ID)
	if got.Status != "queued" || k.Step(task.ID, "code").Status != "queued" {
		t.Fatalf("after plan: %s / %s", got.Status, stepStatuses(k, task.ID))
	}
	run, err := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	k.Must(err)
	if str(run.Report) == "" || str(run.ReportSource) != "file" || str(run.Model) != model {
		t.Fatalf("run %+v", run)
	}
}

func TestPlanWithoutReportFailsNoPlan(t *testing.T) {
	k, w, task := defaultFarm(t, planFirstYAML)
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 1}))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailNoPlan || str(got.FailureMessage) != "The agent finished without writing a plan." {
		t.Fatalf("%s %s %s", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	if acts := flow.ActionsFor(got, k.Steps(task.ID), 0); len(acts) != 1 || acts[0] != dto.ActionRetry {
		t.Fatalf("actions %v", acts)
	}
	// retry leaves a note with the failure message and queues the plan again
	k.Must(k.F.Retry(k.Ctx, task.ID))
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	// the failure, and the (empty) message of the restart
	if len(notes) != 2 || notes[0].Kind != "retry" || notes[0].StepKey != "plan" || !strings.Contains(notes[0].Body, "without writing a plan") ||
		notes[1].Kind != "restart" || notes[1].StepKey != "plan" || notes[1].Body != "" {
		t.Fatalf("notes %+v", notes)
	}
	if k.Step(task.ID, "plan").Status != "queued" {
		t.Fatal(stepStatuses(k, task.ID))
	}
}

// ---- questions (5.2) ----

func TestPlanAsksOnceThenAnswersReachTheNotes(t *testing.T) {
	k, w, task := defaultFarm(t, planFirstYAML)
	a := k.MustClaim(w)
	q := "## Which DB?\nI read go.mod.\nOptions:\n- Postgres (recommended)\n- SQLite\n## Which port?\nx"
	k.Must(k.Result(w, a, ask(q)))
	got := k.Reload(task.ID)
	if got.Status != "needs_human" || str(got.HumanReason) != "question" {
		t.Fatalf("%s", got.Status)
	}
	// the slot is free while the question is open
	if r := k.Claim(w); r.Assignment != nil {
		t.Fatalf("nothing else should be queued: %+v", r.Assignment)
	}
	// a wrong number of answers, and an empty one, are refused with the field
	for _, bad := range [][]string{{"Postgres"}, {"Postgres", "  "}} {
		err := k.F.AnswerQuestions(k.Ctx, task.ID, bad)
		if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid || fe.Fields["answers"] == "" {
			t.Fatalf("answers %v: %v", bad, err)
		}
	}
	k.Must(k.F.AnswerQuestions(k.Ctx, task.ID, []string{"Postgres", "8080"}))
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	want := "Question: Which DB?\nAnswer: Postgres\n\nQuestion: Which port?\nAnswer: 8080"
	if len(notes) != 1 || notes[0].Kind != "answer" || notes[0].Body != want {
		t.Fatalf("notes %+v", notes)
	}
	if k.Step(task.ID, "plan").Status != "queued" {
		t.Fatal(stepStatuses(k, task.ID))
	}
	// the plan asks a second time: blocked
	a2 := k.MustClaim(w)
	k.Must(k.Result(w, a2, ask("## Still unsure?\nbody")))
	got = k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailBlocked || str(got.FailureMessage) != "The agent could not continue: Still unsure?" {
		t.Fatalf("%s %s %s", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	run, _ := k.St.Q().RunByStepAttempt(k.Ctx, a2.StepID, a2.Attempt)
	if run.Status != "question" || str(run.Question) == "" {
		t.Fatalf("the run keeps its question: %+v", run)
	}
	if acts := flow.ActionsFor(got, k.Steps(task.ID), 0); len(acts) != 2 || acts[0] != dto.ActionSendBack || acts[1] != dto.ActionRetry {
		t.Fatalf("actions %v", acts)
	}
}

func TestAnswerAsPlainTextKeepsTheOldNoteFormat(t *testing.T) {
	k, w, task := defaultFarm(t, askCodeYAML)
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, ask("Which DB?")))
	k.Must(k.F.Answer(k.Ctx, task.ID, "Postgres"))
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	if len(notes) != 1 || notes[0].Body != "Question: Which DB?\nAnswer: Postgres" {
		t.Fatalf("%+v", notes)
	}
}

func TestAgentWithoutPlanMayAskOnce(t *testing.T) {
	k, w, task := defaultFarm(t, askCodeYAML)
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, ask("Which DB?")))
	if got := k.Reload(task.ID); got.Status != "needs_human" {
		t.Fatalf("first question is allowed: %s", got.Status)
	}
	k.Must(k.F.Answer(k.Ctx, task.ID, "Postgres"))
	a2 := k.MustClaim(w)
	sum := k.Upload(a2, testkit.SamplePatch)
	q := "Another one?"
	req := ask(q)
	req.Patch = &protocol.PatchInfo{SHA256: sum, Additions: 2}
	k.Must(k.Result(w, a2, req))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != "blocked" || got.PatchPath == nil {
		t.Fatalf("second question blocks and keeps the patch so far: %s %s patch=%v", got.Status, str(got.FailureCode), got.PatchPath)
	}
	if st := k.Step(task.ID, "code"); st.Status != "error" {
		t.Fatalf("step %s", st.Status)
	}
}

func TestAgentAfterAPlanStepCannotAsk(t *testing.T) {
	k, w, task := defaultFarm(t, planFirstYAML)
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, rep("# Plan\nx", protocol.ReportFile)))
	c := k.MustClaim(w)
	k.Must(k.Result(w, c, ask("## Which DB?\nx")))
	got := k.Reload(task.ID)
	if str(got.FailureCode) != "blocked" {
		t.Fatalf("a question after a plan step must block: %s %s", got.Status, str(got.FailureCode))
	}
	// Send back requeues the blocked agent step, with the user's text as a note
	k.Must(k.F.SendBack(k.Ctx, task.ID, "Use Postgres"))
	if st := k.Step(task.ID, "code"); st.Status != "queued" || st.Attempt != 2 {
		t.Fatalf("step %+v", st)
	}
	if k.Step(task.ID, "plan").Status != "passed" {
		t.Fatal("the plan stays done")
	}
}

func TestSendBackFromABlockedReviewerGoesToTheAgent(t *testing.T) {
	k, w, task := defaultFarm(t, "")
	a := k.MustClaim(w)
	k.Pass(w, a)
	r := k.MustClaim(w)
	if r.Step.Type != "reviewer" {
		t.Fatal(r.Step.Type)
	}
	k.Must(k.Result(w, r, ask("Cannot review")))
	if got := k.Reload(task.ID); str(got.FailureCode) != "blocked" {
		t.Fatalf("%s", str(got.FailureCode))
	}
	k.Must(k.F.SendBack(k.Ctx, task.ID, "please continue"))
	if got := stepStatuses(k, task.ID); !strings.Contains(got, "code=queued") || !strings.Contains(got, "review=pending") {
		t.Fatal(got)
	}
}

// ---- no code changes (5.3, amendment 8) ----

func TestReportOnlyTaskCompletesAndSendBackReopensIt(t *testing.T) {
	k, w, task := defaultFarm(t, "")
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, rep(reportMD, protocol.ReportFile)))
	got := k.Reload(task.ID)
	if got.Status != "completed" || got.Branch != nil || got.PRURL != nil || got.PatchPath != nil || got.FinishedAt == nil {
		t.Fatalf("%s", got.Status)
	}
	if s := stepStatuses(k, task.ID); s != "code=passed review=skipped approve=skipped pr=skipped" {
		t.Fatal(s)
	}
	ev, _ := k.St.Q().EventsOfTask(k.Ctx, task.ID)
	if last := ev[len(ev)-1]; last.Text != "Code finished with a report and no code changes" {
		t.Fatalf("last event %q", last.Text)
	}
	if acts := flow.ActionsFor(got, k.Steps(task.ID), 0); len(acts) != 1 || acts[0] != dto.ActionSendBack {
		t.Fatalf("actions %v", acts)
	}
	// skipped steps hold no slot and are never claimed
	if r := k.Claim(w); r.Assignment != nil {
		t.Fatal("a skipped step was claimed")
	}
	k.Must(k.F.SendBack(k.Ctx, task.ID, "also check the docs"))
	got = k.Reload(task.ID)
	if got.Status != "queued" || got.FinishedAt != nil {
		t.Fatalf("%s finished=%v", got.Status, got.FinishedAt)
	}
	if s := stepStatuses(k, task.ID); s != "code=queued review=pending approve=pending pr=pending" {
		t.Fatal(s)
	}
	notes, _ := k.St.Q().NotesOfTask(k.Ctx, task.ID)
	if len(notes) != 1 || notes[0].Kind != "send_back" || notes[0].Body != "also check the docs" {
		t.Fatalf("%+v", notes)
	}
}

func TestEmptyPatchWithoutAFileReportFails(t *testing.T) {
	for _, tc := range []struct{ name, source string }{{"no report", ""}, {"final message", protocol.ReportFinalMessage}} {
		t.Run(tc.name, func(t *testing.T) {
			k, w, task := defaultFarm(t, "")
			a := k.MustClaim(w)
			req := protocol.ResultRequest{Outcome: "passed", DurationS: 1}
			if tc.source != "" {
				req = rep("last words", tc.source)
			}
			k.Must(k.Result(w, a, req))
			got := k.Reload(task.ID)
			if got.Status != "failed" || str(got.FailureCode) != dto.FailNoChanges {
				t.Fatalf("%s %s", got.Status, str(got.FailureCode))
			}
			acts := flow.ActionsFor(got, k.Steps(task.ID), 0)
			if len(acts) != 2 || acts[0] != dto.ActionRetry || acts[1] != dto.ActionSendBack {
				t.Fatalf("actions %v", acts)
			}
		})
	}
}

func TestReportOnlyWithAFollowingAgentStepQueuesIt(t *testing.T) {
	k, w, task := defaultFarm(t, `name: Two
steps:
  - {id: study, type: agent, profile: claude}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: study, max: 1}}
  - {id: code, type: agent, profile: claude}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`)
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, rep(reportMD, protocol.ReportFile)))
	if s := stepStatuses(k, task.ID); s != "study=passed review=skipped code=queued approve=pending pr=pending" {
		t.Fatal(s)
	}
	if got := k.Reload(task.ID); got.Status != "queued" {
		t.Fatal(got.Status)
	}
}

func TestEmptyPatchAfterAFailedCheckIsNotACompletion(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	k.Pass(w, a)
	c := k.MustClaim(w)
	k.Must(k.Result(w, c, fail("", "tests failed")))
	// the agent reverts all its work and writes a report: that is no completion
	a2 := k.MustClaim(w)
	k.Must(k.Result(w, a2, func() protocol.ResultRequest {
		sum := k.Upload(a2, "")
		r := rep(reportMD, protocol.ReportFile)
		r.Patch = &protocol.PatchInfo{SHA256: sum}
		return r
	}()))
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailNoChanges {
		t.Fatalf("%s %s", got.Status, str(got.FailureCode))
	}
}

func TestCompletedTaskWithAPatchCannotBeSentBack(t *testing.T) {
	k, w, task := toApproval(t)
	_, pass := approveAndClaimPR(t, k, w, task)
	pass()
	got := k.Reload(task.ID)
	if got.Status != "completed" {
		t.Fatal(got.Status)
	}
	if err := k.F.SendBack(k.Ctx, task.ID, "more"); err == nil {
		t.Fatal("send back of a task with code changes must be refused")
	}
	for _, a := range flow.ActionsFor(got, k.Steps(task.ID), 0) {
		if a == dto.ActionSendBack {
			t.Fatal("no send_back action")
		}
	}
}

// ---- the worker is not told to stop a run it just finished (5.12) ----

func TestHeartbeatDoesNotStopAFinishedRun(t *testing.T) {
	k, w, task := farm(t)
	a := k.MustClaim(w)
	k.Pass(w, a)
	rs := protocol.RunningStep{StepID: a.StepID, Attempt: a.Attempt, Slots: 1}
	if resp := k.Beat(w, []protocol.RunningStep{rs}); len(resp.Stop) != 0 {
		t.Fatalf("the worker is only cleaning up: %+v", resp.Stop)
	}
	// a canceled task still stops its runs
	c := k.MustClaim(w)
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	resp := k.Beat(w, []protocol.RunningStep{{StepID: c.StepID, Attempt: c.Attempt}})
	if len(resp.Stop) != 1 || resp.Stop[0].Reason != protocol.StopCanceled {
		t.Fatalf("%+v", resp.Stop)
	}
}

// ---- report storage ----

func TestReportIsCutAndSourceChecked(t *testing.T) {
	k, w, _ := defaultFarm(t, "")
	a := k.MustClaim(w)
	r := rep("text", "nonsense")
	if err := k.Result(w, a, r); err == nil {
		t.Fatal("an unknown report_source must be refused")
	}
	big := strings.Repeat("é", protocol.MaxReportBytes) // 2 bytes each
	k.Must(k.Result(w, a, rep(big, protocol.ReportFile)))
	run, _ := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, a.Attempt)
	if len(*run.Report) > protocol.MaxReportBytes || strings.ContainsRune(*run.Report, '\uFFFD') {
		t.Fatalf("report has %d bytes", len(*run.Report))
	}
}

// ---- pull request text (5.4) ----

func TestPRTextFromTheReportFile(t *testing.T) {
	task := store.Task{ID: 7, Title: "Task title", Description: "Do the thing", DoneWhen: "tests pass"}
	got := flow.BuildPRText(task, reportMD)
	if got.Title != "Added the card limit" {
		t.Fatal(got.Title)
	}
	want := "## Task\n\nTask title\n\nDo the thing\n\nDone when: tests pass\n\n## Summary\n\nLimit is 10.\n\nCreated by Agent Farm (task #7)."
	if got.Body != want {
		t.Fatalf("body:\n%s", got.Body)
	}
	for _, no := range []string{"Decisions", "Checks run", "Not done", "long text", "Details", "http"} {
		if strings.Contains(got.Body, no) {
			t.Errorf("the body has %q:\n%s", no, got.Body)
		}
	}
	if got.CommitMessage != "Added the card limit\n\n"+got.Body {
		t.Fatal(got.CommitMessage)
	}
	plain := flow.BuildPRText(task, "")
	if plain.Title != "Task title" || plain.Body != "## Task\n\nTask title\n\nDo the thing\n\nDone when: tests pass\n\nCreated by Agent Farm (task #7)." {
		t.Fatalf("%+v", plain)
	}
	// the title that starts the description is not said twice
	same := flow.BuildPRText(store.Task{ID: 8, Title: "Add limits", Description: "Add limits to cards"}, "")
	if same.Body != "## Task\n\nAdd limits to cards\n\nCreated by Agent Farm (task #8)." {
		t.Fatalf("%q", same.Body)
	}
	// a project function does not put its long text in
	act := flow.BuildPRText(store.Task{ID: 9, Title: "Review", Description: "Long internal text", Action: "review"}, "")
	if strings.Contains(act.Body, "internal") {
		t.Fatalf("%q", act.Body)
	}
}

func TestPullRequestTextUsesFileReportNotFinalMessage(t *testing.T) {
	k, w, task := defaultFarm(t, "")
	repo, _ := k.St.Q().RepositoryByID(k.Ctx, task.RepositoryID)
	repo.Provider, repo.URL = "gitlab", "https://gitlab.com/acme/shop"
	k.Must(k.St.Q().UpdateRepository(k.Ctx, repo))
	var seen flow.PRInput
	k.F.OpenPR = func(_ context.Context, in flow.PRInput) (string, error) {
		seen = in
		return "https://gitlab.com/acme/shop/-/merge_requests/1", nil
	}
	a := k.MustClaim(w)
	sum := k.Upload(a, testkit.SamplePatch)
	r := rep(reportMD, protocol.ReportFile)
	r.Patch = &protocol.PatchInfo{SHA256: sum, Additions: 2}
	k.Must(k.Result(w, a, r))
	rv := k.MustClaim(w)
	k.Pass(w, rv)
	_, pass := approveAndClaimPR(t, k, w, task)
	pass()
	k.Must(k.F.ProcessOpenPR(k.Ctx))
	got := k.Reload(task.ID)
	if got.Status != "completed" || str(got.PRURL) == "" {
		t.Fatalf("a gitlab repository goes through the background job: %s", got.Status)
	}
	if seen.Title != "Added the card limit" || !strings.Contains(seen.Body, "Limit is 10.") {
		t.Fatalf("PR input %+v", seen)
	}
}

func TestSkillMissingFailsAtClaim(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	_, err := k.St.Q().UpsertSkill(k.Ctx, p.ID, "style", "d", "body", k.Clock.Now())
	k.Must(err)
	task := k.Task(p, r, k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, skills: [style]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	_, err = k.St.Q().DeleteSkill(k.Ctx, p.ID, "style")
	k.Must(err)
	if resp := k.Claim(w); resp.Assignment != nil {
		t.Fatal("must not start")
	}
	got := k.Reload(task.ID)
	if got.Status != "failed" || str(got.FailureCode) != dto.FailSkillMissing || str(got.FailureMessage) != "The skill style no longer exists in this project." {
		t.Fatalf("%s %s %s", got.Status, str(got.FailureCode), str(got.FailureMessage))
	}
	if acts := flow.ActionsFor(got, k.Steps(task.ID), 0); len(acts) != 1 || acts[0] != dto.ActionRetry {
		t.Fatalf("actions %v", acts)
	}
	_ = pipeline.TypeAgent
}
