package flow_test

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

// steps of the pipelines below
const (
	sPlan     = "  - {id: plan, type: plan, name: Plan, profile: claude}\n"
	sCode     = "  - {id: code, type: agent, name: Code, profile: claude}\n"
	sFix      = "  - {id: fix, type: agent, name: Fix, profile: claude}\n"
	sResearch = "  - {id: research, type: agent, name: Research, component: analyst, profile: claude}\n"
	sTry      = "  - {id: try, type: agent, name: Try, component: trier, profile: claude}\n"
	sTest     = "  - {id: test, type: check, name: Tests, run: make test}\n"
	sTestBack = "  - {id: test, type: check, name: Tests, run: make test, on_fail: {goto: code, max: 2}}\n"
	sReview   = "  - {id: review, type: reviewer, name: Review, profile: claude}\n"
	sApprove  = "  - {id: approve, type: approval, name: Approve}\n"
	sApprove2 = "  - {id: approve2, type: approval, name: Approve 2}\n"
	sPR       = "  - {id: pr, type: pull_request, name: Pull request}\n"
	sDeploy   = "  - {id: deploy, type: agent, name: Deploy, component: analyst, profile: claude}\n"
)

func backTo(step, goTo string) string {
	return "  - {id: " + step + ", type: reviewer, name: Review, profile: claude, on_reject: {goto: " + goTo + ", max: 2}}\n"
}

// stateKit has the component `trier`: an agent whose changes are thrown away.
func stateKit(t *testing.T, steps string) (*testkit.Kit, store.Worker, store.Task) {
	k := testkit.New(t)
	_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: "trier", Kind: "component", StepType: "agent", Files: "scratch", Asks: "once", Title: "Trier", Description: "d", Instructions: "Try it."}, k.Clock.Now())
	k.Must(err)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 4, nil)
	return k, w, k.Task(p, r, k.Spec("name: T\nsteps:\n"+steps), nil)
}

func withReport(source, text string) protocol.ResultRequest {
	return protocol.ResultRequest{Outcome: "passed", DurationS: 5, Report: &text, ReportSource: &source}
}

// play does one move and fails the test when the farm is somewhere else.
//
//	"code ok"       the worker gets this step and it passes: with changes, a verdict or a report
//	"code file"     it ends with a report file and no changes
//	"code says"     it ends with a last message only
//	"code nothing"  it ends with nothing at all
//	"code empty"    it took its changes back: an empty patch and a report file
//	"code patch"    it uploads a patch and names it, without a report
//	"review no"     changes wanted; for a script the check fails
//	"approve"       the user approves and the next step starts
//	"back code"     the user sends the work back and it must arrive at this step
func play(k *testkit.Kit, w store.Worker, id int64, move string) {
	k.T.Helper()
	word, how, _ := strings.Cut(move, " ")
	switch word {
	case "approve":
		k.Approve(id)
		return
	case "back":
		if acts := flow.Actions(k.Reload(id), k.Steps(id)); !hasAction(acts, dto.ActionSendBack) {
			k.T.Fatalf("%q: Send back is not offered: %v", move, acts)
		}
		k.Must(k.F.SendBack(k.Ctx, id, "Once more, please."))
		if s := k.Step(id, how); s.Status != "queued" {
			k.T.Fatalf("%q: the step is %s; %s", move, s.Status, statuses(k, id))
		}
		return
	}
	a := k.MustClaim(w)
	if a.Step.Key != word {
		k.T.Fatalf("%q: the worker got %s; %s", move, a.Step.Key, statuses(k, id))
	}
	switch how {
	case "ok":
		k.Pass(w, a)
	case "file":
		k.Must(k.Result(w, a, withReport("file", "# Title\n## Summary\nText.")))
	case "says":
		k.Must(k.Result(w, a, withReport("final_message", "I am done.")))
	case "nothing":
		k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 5}))
	case "empty":
		req := withReport("file", "# Title\n## Summary\nThe change was wrong, so it is gone.")
		req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, "")}
		k.Must(k.Result(w, a, req))
	case "patch":
		k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 5, Patch: &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}}))
	case "no":
		req := protocol.ResultRequest{Outcome: "rejected", DurationS: 5}
		if a.Step.Type == "reviewer" {
			req = changes("Not yet.")
		}
		k.Must(k.Result(w, a, req))
	default:
		k.T.Fatalf("unknown move %q", move)
	}
}

func hasAction(l []string, a string) bool {
	for _, x := range l {
		if x == a {
			return true
		}
	}
	return false
}

func statuses(k *testkit.Kit, id int64) string {
	var out []string
	for _, s := range k.Steps(id) {
		out = append(out, s.Key+"="+s.Status)
	}
	return strings.Join(out, " ")
}

// One row per line of the specification.
func TestStateMachine(t *testing.T) {
	const noChanges = "The agent finished without changing any files"
	for _, c := range []struct {
		name, steps string
		moves       string // separated by commas
		status      string // completed, needs_human, queued or failed:<code>
		want        string // the statuses of the steps
		text        string // a timeline line or the failure
	}{
		// 5.1: what follows a passed step
		{"one plan", sPlan, "plan ok", "completed", "plan=passed", "Plan finished"},
		{"two plans", sPlan + sCode + strings.Replace(sPlan, "id: plan", "id: plan2", 1), "plan ok,code ok", "queued", "plan=passed code=passed plan2=queued", "Code finished"},
		{"one agent that only reads", sResearch, "research file", "completed", "research=passed", "Research finished"},
		{"its last message is a report too", sResearch, "research says", "completed", "research=passed", ""},
		{"it said nothing", sResearch, "research nothing", "failed:no_report", "research=error", "The agent finished without a report."},
		{"a patch of an agent that only reads is ignored", sResearch, "research patch", "failed:no_report", "research=error", ""},
		{"one agent whose changes are thrown away", sTry, "try file", "completed", "try=passed", ""},
		{"it said nothing either", sTry, "try nothing", "failed:no_report", "try=error", ""},
		{"one agent that keeps its changes", sCode, "code patch", "completed", "code=passed", "Code finished"},
		{"the steps after a text run", sResearch + sTest + sReview + sApprove, "research file,test ok,review ok", "needs_human", "research=passed test=passed review=passed approve=queued", "Waiting for your approval"},
		{"research, review with remarks, research again", sResearch + backTo("review", "research"), "research file,review no,research file,review ok", "completed", "research=passed review=passed", "back to Research (round 2 of 3)"},
		{"pull request without approval", sCode + sPR, "code patch,pr ok", "completed", "code=passed pr=passed", "Branch pushed"},
		{"a pull request with nothing to push is skipped", sResearch + sPR, "research file", "completed", "research=passed pr=skipped", "Pull request skipped: there are no code changes to push"},
		{"and the steps after it run", sResearch + sApprove + sPR + sDeploy, "research file,approve", "queued", "research=passed approve=passed pr=skipped deploy=queued", "Pull request skipped"},
		{"steps after the pull request", sCode + sPR + sDeploy + sApprove2, "code patch,pr ok,deploy file", "needs_human", "code=passed pr=passed deploy=passed approve2=queued", ""},
		{"a first approval", sApprove + sCode, "approve,code patch", "completed", "approve=passed code=passed", ""},

		// 5.2: an agent that may change files but did not
		{"a report file, nothing after it", sCode, "code file", "completed", "code=passed", "Code finished with a report and no code changes"},
		{"a report file skips what works on changes", sCode + sReview + sApprove + sPR, "code file", "completed", "code=passed review=skipped approve=skipped pr=skipped", ""},
		{"the skipping stops at the next agent", sCode + sReview + sFix + sPR, "code file", "queued", "code=passed review=skipped fix=queued pr=pending", ""},
		{"and at the next plan", sCode + sTest + sPlan + sFix, "code file", "queued", "code=passed test=skipped plan=queued fix=pending", ""},
		{"it stops at an approval that guards an agent", sCode + sApprove + sDeploy, "code file", "needs_human", "code=passed approve=queued deploy=pending", "Waiting for your approval"},
		{"also after a last message only", sCode + sApprove + sDeploy, "code says", "needs_human", "code=passed approve=queued deploy=pending", ""},
		{"at an approval that guards a plan", sCode + sApprove + sPlan, "code file", "needs_human", "code=passed approve=queued plan=pending", ""},
		{"what stands before that approval is skipped", sCode + sReview + sApprove + sPR + sDeploy, "code file", "needs_human", "code=passed review=skipped approve=queued pr=pending deploy=pending", ""},
		{"approved without changes, the agent starts", sCode + sReview + sApprove + sPR + sDeploy, "code file,approve", "queued", "code=passed review=skipped approve=passed pr=skipped deploy=queued", "Pull request skipped"},
		{"a check between the approval and the agent runs after it", sCode + sApprove + sTest + sDeploy, "code file,approve,test ok", "queued", "code=passed approve=passed test=passed deploy=queued", ""},
		{"every approval before the agent asks", sCode + sApprove + sApprove2 + sDeploy, "code file,approve", "needs_human", "code=passed approve=passed approve2=queued deploy=pending", ""},
		{"an approval behind the agent does not stop it", sCode + sTest + sFix + sApprove + sDeploy, "code file", "queued", "code=passed test=skipped fix=queued approve=pending deploy=pending", ""},
		{"an approval with only a script after it is skipped with the script", sCode + sApprove + sTest, "code file", "completed", "code=passed approve=skipped test=skipped", ""},
		{"only a last message, nothing after it", sCode, "code says", "completed", "code=passed", ""},
		{"only a last message before an approval", sCode + sApprove, "code says", "completed", "code=passed approve=skipped", ""},
		{"only a last message before an agent and its check", sCode + sFix + sTest, "code says", "queued", "code=passed fix=queued test=pending", ""},
		{"only a last message before a script check", sCode + sTest, "code says", "failed:no_changes", "code=error test=pending", noChanges},
		{"only a last message before a reviewer", sCode + sReview, "code says", "failed:no_changes", "code=error review=pending", noChanges},
		{"only a last message and a pull request later", sCode + sFix + sPR, "code says", "failed:no_changes", "code=error fix=pending pr=pending", noChanges},
		{"nothing at all", sCode, "code nothing", "failed:no_changes", "code=error", noChanges + " and without a report"},
		{"nothing at all before a check", sCode + sTest, "code nothing", "failed:no_changes", "code=error test=pending", noChanges},
		{"nothing new after a failed check keeps the earlier changes", sCode + sTestBack, "code ok,test no,code nothing", "queued", "code=passed test=queued", ""},

		// 5.3: two approvals and the way back
		{"plan, approve, code, approve, pull request", sPlan + sApprove + sCode + sApprove2 + sPR, "plan ok,approve,code ok,approve,pr ok", "completed", "plan=passed approve=passed code=passed approve2=passed pr=passed", ""},
		{"back at the first approval", sPlan + sApprove + sCode + sApprove2 + sPR, "plan ok,back plan,plan ok", "needs_human", "plan=passed approve=queued code=pending approve2=pending pr=pending", "Sent back to Plan: Once more, please."},
		{"back at the second approval", sPlan + sApprove + sCode + sApprove2 + sPR, "plan ok,approve,code ok,back code,code ok", "needs_human", "plan=passed approve=passed code=passed approve2=queued pr=pending", "Sent back to Code"},
		{"back from a completed report", sResearch, "research file,back research,research file", "completed", "research=passed", ""},
		{"back from a completed plan", sPlan, "plan ok,back plan", "queued", "plan=queued", ""},
		{"back with changes that were not pushed", sCode + sTest, "code ok,test ok,back code", "queued", "code=queued test=pending", ""},
		{"back after the pull request, to the agent after it", sCode + sPR + sDeploy, "code ok,pr ok,deploy file,back deploy", "queued", "code=passed pr=passed deploy=queued", ""},
		{"back after a failure without changes", sCode + sTest, "code nothing,back code", "queued", "code=queued test=pending", ""},
		{"back after the round limit", sPlan + sApprove + sCode + sTest, "plan ok,approve,code ok,test no,back code", "queued", "plan=passed approve=passed code=queued test=pending", ""},
		{"a check that fails asks for the approval again", sCode + sApprove + sTestBack, "code ok,approve,test no,code ok", "needs_human", "code=passed approve=queued test=pending", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			k, w, task := stateKit(t, c.steps)
			for _, m := range strings.Split(c.moves, ",") {
				play(k, w, task.ID, m)
			}
			got := k.Reload(task.ID)
			status := got.Status
			if status == "failed" {
				status += ":" + str(got.FailureCode)
			}
			if status != c.status || statuses(k, task.ID) != c.want {
				t.Errorf("%s, %s\nwant %s, %s\n%s", status, statuses(k, task.ID), c.status, c.want, events(k, task.ID))
			}
			switch log := events(k, task.ID); {
			case got.Status == "failed" && c.text != "" && str(got.FailureMessage) != c.text:
				t.Errorf("failure %q, want %q", str(got.FailureMessage), c.text)
			case !strings.Contains(log, c.text):
				t.Errorf("the timeline lacks %q:\n%s", c.text, log)
			}
		})
	}
}

// Send back is offered exactly when it is accepted.
func TestSendBackIsOfferedOnlyWhenItWorks(t *testing.T) {
	for _, c := range []struct {
		name, steps, moves string
		want               bool
	}{
		{"pushed, nothing after it", sCode + sPR, "code ok,pr ok", false},
		{"pushed, only a check after it", sCode + sPR + sTest, "code ok,pr ok,test ok", false},
		{"pushed, approval after it", sCode + sPR + sApprove, "code ok,pr ok", false},
		{"only a check", sTest, "test ok", false},
		{"a check that failed first", sTest + sCode, "test no", false},
		{"a text that failed", sResearch, "research nothing", false}, // Retry is there
		{"waiting for approval", sCode + sApprove, "code ok", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			k, w, task := stateKit(t, c.steps)
			for _, m := range strings.Split(c.moves, ",") {
				play(k, w, task.ID, m)
			}
			offered := hasAction(flow.Actions(k.Reload(task.ID), k.Steps(task.ID)), dto.ActionSendBack)
			err := k.F.SendBack(k.Ctx, task.ID, "x")
			if offered != c.want || (err == nil) != c.want {
				t.Errorf("offered %v, accepted %v (%v), want %v", offered, err == nil, err, c.want)
			}
		})
	}
}

func TestApproveSaysWhatRunsNext(t *testing.T) {
	for _, c := range []struct{ steps, moves, want string }{
		{sCode + sApprove + sPR, "code ok", "Approved, the pull request starts"},
		{sPlan + sApprove + sCode, "plan ok", "Approved, Code starts"},
		{sResearch + sApprove, "research file", "Approved, the task completes"},
		{sResearch + sApprove + sPR, "research file", "Approved, the task completes"}, // the pull request will be skipped
		{sResearch + sApprove + sPR + sDeploy, "research file", "Approved, Deploy starts"},
	} {
		k, w, task := stateKit(t, c.steps)
		for _, m := range strings.Split(c.moves, ",") {
			play(k, w, task.ID, m)
		}
		sha := str(k.Reload(task.ID).PatchSHA256)
		if _, err := k.F.Approve(k.Ctx, task.ID, sha+"0"); err == nil || !strings.Contains(err.Error(), "The changes were updated") {
			t.Errorf("a wrong checksum: %v", err)
		}
		if sha != "" {
			if _, err := k.F.Approve(k.Ctx, task.ID, ""); err == nil {
				t.Error("there are changes: the checksum is needed")
			}
		}
		_, err := k.F.Approve(k.Ctx, task.ID, sha)
		k.Must(err)
		if log := events(k, task.ID); !strings.Contains(log, c.want) {
			t.Errorf("%s\nwant %q", log, c.want)
		}
	}
}

// A task whose code was written after the approval is not a source for prompts.
func TestInPromptsNeedsAnApprovalOfTheResult(t *testing.T) {
	for _, c := range []struct {
		steps, moves, body string
		want               bool
	}{
		{sResearch + sApprove, "research file,approve", "Text.", true},
		{sPlan + sApprove + sResearch, "plan ok,approve,research file", "Text.", false},
		{sResearch, "research file", "Text.", false},
		{sPlan + sApprove, "plan ok,approve", "Do it.", true}, // only a plan: it is the result
		{sPlan, "plan ok", "Do it.", false},
	} {
		k, w, task := stateKit(t, c.steps)
		for _, m := range strings.Split(c.moves, ",") {
			play(k, w, task.ID, m)
		}
		var in bool
		var body string
		k.Must(k.Pool.QueryRow(k.Ctx, `SELECT in_prompts, body FROM task_summaries WHERE task_id=$1`, task.ID).Scan(&in, &body))
		if in != c.want || !strings.Contains(body, c.body) {
			t.Errorf("%s: in_prompts %v, body %q", c.moves, in, body)
		}
	}
}

// ---- questions ----

func question() protocol.ResultRequest {
	return protocol.ResultRequest{Outcome: "question", Question: sp("## Which one?\nOptions:\n- a\n- b\n"), DurationS: 2}
}

func TestAsksDecidesWhoMayAsk(t *testing.T) {
	for _, c := range []struct {
		steps, moves, key, asks string
		want                    bool
	}{
		{sCode, "", "code", "", false},                                            // no component asks unless it says so
		{sPlan, "", "plan", "", false},                                            //
		{sPlan + sCode, "plan ok", "code", "", false},                             //
		{sCode, "", "code", "unless_planned", true},                               // unless_planned, no plan
		{sPlan + sCode, "plan ok", "code", "unless_planned", false},               // a plan stands before it
		{sCode + sPlan, "", "code", "unless_planned", true},                       // the plan comes later
		{sPlan + sCode, "plan ok", "code", "once", true},                          // once, whatever was planned
		{sCode, "", "code", "never", false},                                       // never
		{sPlan, "", "plan", "once", true},                                         // a plan asks once
		{sPlan, "", "plan", "never", false},                                       //
		{sResearch + sTest, "", "research", "once", true},                         // also a component that only reads
		{sCode + sReview, "code ok", "review", "", false},                         // a reviewer cannot ask at all
		{sCode + sPlan + sFix, "code ok,plan ok", "fix", "unless_planned", false}, // any plan before it counts
		{sCode + sPlan + sFix, "code ok,plan ok", "fix", "once", true},            //
	} {
		k, w, task := stateKit(t, c.steps)
		if c.asks != "" {
			name := map[string]string{"code": "coder", "fix": "coder", "plan": "planner", "research": "analyst"}[c.key]
			_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: name, Kind: "component", Asks: c.asks}, k.Clock.Now())
			k.Must(err)
		}
		if c.moves != "" {
			for _, m := range strings.Split(c.moves, ",") {
				play(k, w, task.ID, m)
			}
		}
		a := k.MustClaim(w)
		if a.Step.Key != c.key {
			t.Fatalf("got %s", a.Step.Key)
		}
		run := runsOf(k, task.ID, c.key)[0]
		if run.MayAsk == nil || *run.MayAsk != c.want {
			t.Errorf("%s asks %q: the run says %v", c.steps, c.asks, run.MayAsk)
		}
		if a.Step.Type != "reviewer" && strings.Contains(a.Prompt, "You cannot ask questions in this step") == c.want {
			t.Errorf("%s asks %q: the prompt says something else", c.steps, c.asks)
		}
		k.Must(k.Result(w, a, question()))
		got := k.Reload(task.ID)
		if c.want && (got.Status != "needs_human" || str(got.HumanReason) != "question") {
			t.Errorf("%s asks %q: %s", c.steps, c.asks, got.Status)
		}
		if !c.want && (got.Status != "failed" || str(got.FailureCode) != "blocked") {
			t.Errorf("%s asks %q: %s", c.steps, c.asks, got.Status)
		}
		if c.want { // once: the second time it is told that it cannot
			k.Must(k.F.Answer(k.Ctx, task.ID, "a"))
			a = k.MustClaim(w)
			if !strings.Contains(a.Prompt, "You cannot ask questions in this step") || !strings.Contains(a.Prompt, "Your question was answered") {
				t.Errorf("%s: the second attempt", c.steps)
			}
			k.Must(k.Result(w, a, question()))
			if got := k.Reload(task.ID); str(got.FailureCode) != "blocked" {
				t.Errorf("%s: a second question blocks the task: %s", c.steps, got.Status)
			}
		}
	}
}

// The step's own asks wins over its component's: a step that says once asks when its
// component never does, and one that says never does not when its component asks.
func TestAsksOfTheStepWinsOverTheComponent(t *testing.T) {
	for _, c := range []struct {
		step, component string
		want            bool
	}{{"once", "never", true}, {"never", "once", false}, {"", "once", true}, {"", "", false}, {"unless_planned", "never", true}} {
		stepYAML := "  - {id: code, type: agent, profile: claude"
		if c.step != "" {
			stepYAML += ", asks: " + c.step
		}
		k, w, task := stateKit(t, stepYAML+"}\n")
		if c.component != "" {
			_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: "coder", Kind: "component", Asks: c.component}, k.Clock.Now())
			k.Must(err)
		}
		a := k.MustClaim(w)
		if run := runsOf(k, task.ID, "code")[0]; run.MayAsk == nil || *run.MayAsk != c.want {
			t.Errorf("step %q component %q: the run says %v", c.step, c.component, run.MayAsk)
		}
		if strings.Contains(a.Prompt, "You cannot ask questions in this step") == c.want {
			t.Errorf("step %q component %q: the prompt says something else", c.step, c.component)
		}
	}
}

// ---- runs in flight ----

// oldRun makes the running step look as if it had started before round 3.
func oldRun(k *testkit.Kit, a protocol.Assignment) {
	k.T.Helper()
	_, err := k.Pool.Exec(k.Ctx, `UPDATE step_runs SET files='', may_ask=NULL WHERE step_id=$1 AND attempt=$2`, a.StepID, a.Attempt)
	k.Must(err)
}

func TestARunThatStartedBeforeRound3EndsAsBefore(t *testing.T) {
	// code with a patch, a report file, nothing
	for _, c := range []struct{ how, status, code string }{{"ok", "needs_human", ""}, {"file", "completed", ""}, {"nothing", "failed", "no_changes"}, {"says", "failed", "no_changes"}} {
		k, w, task := stateKit(t, sCode+sApprove+sPR)
		a := k.MustClaim(w)
		oldRun(k, a)
		switch c.how {
		case "ok":
			k.Pass(w, a)
		case "file":
			k.Must(k.Result(w, a, withReport("file", "# T\n## Summary\nx")))
		case "says":
			k.Must(k.Result(w, a, withReport("final_message", "done")))
		default:
			k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "passed", DurationS: 1}))
		}
		if got := k.Reload(task.ID); got.Status != c.status || str(got.FailureCode) != c.code {
			t.Errorf("code %s: %s %s", c.how, got.Status, str(got.FailureCode))
		}
	}
	// questions: asked by a Code step without a plan and by a plan, not by Code after a plan
	for _, c := range []struct {
		steps, moves string
		asked        bool
	}{{sCode, "", true}, {sPlan + sCode, "", true}, {sPlan + sCode, "plan ok", false}} {
		k, w, task := stateKit(t, c.steps)
		if c.moves != "" {
			play(k, w, task.ID, c.moves)
		}
		a := k.MustClaim(w)
		oldRun(k, a)
		req := question()
		if a.Step.Type == "agent" { // the work done so far is kept
			req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}
		}
		k.Must(k.Result(w, a, req))
		got := k.Reload(task.ID)
		if (got.Status == "needs_human") != c.asked || (!c.asked && str(got.FailureCode) != "blocked") {
			t.Errorf("%s after %q: %s %s", c.steps, c.moves, got.Status, str(got.FailureCode))
		}
		if a.Step.Type == "agent" && got.PatchPath == nil {
			t.Error("the changes of the question are kept")
		}
	}
	// a plan, a script check and a function that were running
	k, w, task := stateKit(t, sPlan+sTest)
	for range 2 {
		a := k.MustClaim(w)
		oldRun(k, a)
		k.Pass(w, a)
	}
	if got := k.Reload(task.ID); got.Status != "completed" {
		t.Errorf("plan and check: %s", got.Status)
	}
	k.WithActions()
	p, r := k.Project("other", nil)
	fn, err := k.Action(p, r, "analyse", "Analyse project")
	k.Must(err)
	a := k.MustClaim(w)
	oldRun(k, a)
	k.Must(k.Result(w, a, withReport("final_message", "seven findings")))
	if got := k.Reload(fn.ID); got.Status != "completed" {
		t.Errorf("function: %s", got.Status)
	}
}

// files and may_ask of the run count, not the component as it is now.
func TestChangingAComponentDoesNotTouchARunningStep(t *testing.T) {
	for _, gone := range []bool{false, true} {
		k, w, task := stateKit(t, sTry)
		a := k.MustClaim(w)
		if gone {
			_, err := k.St.Q().DeleteFarmAgent(k.Ctx, "trier")
			k.Must(err)
		} else {
			_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: "trier", Kind: "component", StepType: "agent", Files: "keep", Asks: "never", Title: "Trier", Description: "d", Instructions: "x"}, k.Clock.Now())
			k.Must(err)
		}
		req := question()
		req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch), Additions: 2}
		k.Must(k.Result(w, a, req))
		if got := k.Reload(task.ID); got.Status != "needs_human" || got.PatchPath != nil {
			t.Errorf("gone %v: %s, patch %v", gone, got.Status, got.PatchPath)
		}
	}
}

// ---- creation ----

func TestCreateTaskNamesEveryProblemAtItsField(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	create := func(steps string) *flow.Error {
		t.Helper()
		spec, _ := pipeline.Read("name: T\nsteps:\n" + steps)
		_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: *spec})
		fe, ok := err.(*flow.Error)
		if !ok || fe.Code != dto.ErrInvalid {
			t.Fatalf("%v", err)
		}
		return fe
	}
	fe := create("  - {id: code, type: agent, name: Code, profile: claude, secrets: [NOPE], skills: [gone], component: nobody}\n")
	if len(fe.Fields) != 4 || fe.Fields["pipeline"] != fe.Msg || !strings.Contains(fe.Fields["steps.code.secrets"], "NOPE") ||
		!strings.Contains(fe.Fields["steps.code.skills"], "gone") || !strings.Contains(fe.Fields["steps.code.component"], "nobody") {
		t.Errorf("%v", fe.Fields)
	}
	fe = create("  - {id: code, type: agent, name: Code}\n  - {id: look, type: check, name: Look, profile: claude}\n  - {id: pr, type: pull_request, component: coder}\n")
	for _, f := range []string{"pipeline", "steps.code.profile", "steps.pr.component"} {
		if fe.Fields[f] == "" {
			t.Errorf("no error for %s: %v", f, fe.Fields)
		}
	}
}

func TestATaskCannotBePinnedToAWorkerTheProjectDoesNotUse(t *testing.T) {
	k := testkit.New(t)
	mine, other := k.Worker("office", 2, nil), k.Worker("pve", 2, nil)
	p, r := k.Project("shop", func(p *store.Project) { p.AllWorkers = false })
	k.Must(k.St.Q().SetProjectWorkers(k.Ctx, p.ID, []int64{mine.ID}))
	in := flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: k.DefaultSpec(), WorkerID: &other.ID}
	_, err := k.F.CreateTask(k.Ctx, in)
	fe, ok := err.(*flow.Error)
	if !ok || fe.Fields["worker_id"] != "This project does not use pve. Choose another worker, or allow it in the project settings." {
		t.Fatalf("%v", err)
	}
	in.WorkerID = &mine.ID
	if _, err := k.F.CreateTask(k.Ctx, in); err != nil {
		t.Error(err)
	}
	// a project function too
	k.WithActions()
	_, err = k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Action: "setup", Title: "Set up", Description: "d", Spec: k.ActionSpec(), WorkerID: &other.ID})
	if err == nil || !strings.Contains(err.Error(), "does not use pve") {
		t.Errorf("%v", err)
	}
}

// Two approvals in a row: the second click of a double click still names the first one.
func TestADoubleClickPassesOneApproval(t *testing.T) {
	for _, c := range []struct{ steps, moves string }{
		{sCode + sApprove + sApprove2 + sPR, "code ok"},
		{sPlan + sApprove + sApprove2 + sCode, "plan ok"}, // no changes: the checksum is ""
	} {
		k, w, task := stateKit(t, c.steps)
		play(k, w, task.ID, c.moves)
		sha := str(k.Reload(task.ID).PatchSHA256)
		_, err := k.F.ApproveStep(k.Ctx, task.ID, sha, "approve")
		k.Must(err)
		if _, err := k.F.ApproveStep(k.Ctx, task.ID, sha, "approve"); err == nil {
			t.Fatal("the second click passed the next approval")
		}
		if got := k.Reload(task.ID); str(got.HumanReason) != "approval" || k.Step(task.ID, "approve2").Status != "queued" {
			t.Fatalf("not at the second approval: %+v", got)
		}
		_, err = k.F.ApproveStep(k.Ctx, task.ID, sha, "approve2")
		k.Must(err)
		if got := k.Reload(task.ID); got.Status != "queued" {
			t.Fatalf("after both: %s", got.Status)
		}
	}
}
