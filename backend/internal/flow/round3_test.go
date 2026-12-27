package flow_test

import (
	"strings"
	"testing"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func TestAgentProblems(t *testing.T) {
	rows := []store.AgentRow{
		{Name: "coder-2", Kind: "component", StepType: "reviewer", Title: "Coder 2.0", Instructions: "x"},
		{Name: "writer", Kind: "component", StepType: "agent", Title: "Writer", Instructions: "x"},
	}
	list := agents.Resolve(rows, []string{"writer", "coder", "adviser"})
	spec := func(steps string) pipeline.Spec {
		sp, _ := pipeline.Read("name: T\nsteps:\n" + steps)
		if sp == nil {
			t.Fatalf("not readable: %s", steps)
		}
		return *sp
	}
	const code = "  - {id: code, type: agent, name: Code, profile: claude"
	for _, c := range []struct {
		steps, scope string
		want         []string // field: message
	}{
		{code + "}\n", "", nil},
		{code + ", component: analyst, subagents: [researcher, adviser]}\n", "", nil},
		{code + ", component: nobody}\n", "", []string{"component: The component nobody does not exist. Add it on the Agents page or choose another one for the step Code."}},
		{code + ", component: adviser}\n", "", []string{"component: adviser is a helper, not a component. Choose a component for the step Code."}},
		{code + ", component: coder-2}\n", "", []string{"component: The component coder-2 works as a reviewer, so the step Code must have type: reviewer."}},
		{"  - {id: r, type: reviewer, name: R, profile: claude, component: writer}\n", "", []string{"component: The component writer works as an agent, so the step R must have type: agent."}},
		{code + ", subagents: [nobody]}\n", "", []string{"subagents: The helper nobody does not exist. Add it on the Agents page or remove it from the step Code."}},
		{code + ", component: analyst, subagents: [nobody]}\n", "project", []string{"subagents: The helper nobody does not exist in this project. Add it on the Agents tab or remove it from the step Code."}},
		{code + ", subagents: [writer]}\n", "", []string{"subagents: The helper writer does not exist. Add it on the Agents page or remove it from the step Code."}},
		// switched off in the project: named, and the built-in one of a step that names none
		{code + ", component: writer}\n", "project", []string{"component: Writer is switched off in this project. Switch it on (project, Agents) or choose another component for the step Code."}},
		{code + "}\n", "project", []string{"component: Coder is switched off in this project. Switch it on (project, Agents) or choose another component for the step Code."}},
		{code + ", component: writer}\n", "", nil},
		{code + ", component: analyst, subagents: [adviser]}\n", "project", nil}, // a helper that is off is left out when the step runs
		// several, in step order; steps that run no agent and names the parser refuses are left out
		{code + ", component: x, subagents: [y]}\n  - {id: t, type: check, run: make, component: z}\n  - {id: ok, type: approval}\n  - {id: b, type: agent, component: Not Valid, subagents: [No]}\n", "",
			[]string{"component: The component x does not exist. Add it on the Agents page or choose another one for the step Code.", "subagents: The helper y does not exist. Add it on the Agents page or remove it from the step Code."}},
	} {
		got := flow.AgentProblems(spec(c.steps), list, c.scope)
		var texts []string
		for _, e := range got {
			texts = append(texts, e.Field+": "+e.Message)
			if e.Step == "" || e.Line != 0 {
				t.Errorf("every problem names its step and has no line: %+v", e)
			}
		}
		if got == nil || strings.Join(texts, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s scope %q\n got %s\nwant %s", c.steps, c.scope, strings.Join(texts, "\n"), strings.Join(c.want, "\n"))
		}
	}
	for _, sd := range pipeline.Seeds() {
		sp, _ := pipeline.Parse(sd.YAML)
		for _, scope := range []string{flow.ScopeFarm, flow.ScopeProject} {
			if got := flow.AgentProblems(*sp, agents.Resolve(nil, nil), scope); len(got) != 0 {
				t.Errorf("%s: %+v", sd.Name, got)
			}
		}
	}
}

// A task is refused when a component of its pipeline is switched off in the
// project; a task that exists goes on.
func TestATaskIsRefusedForAComponentThatIsOff(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	running := k.Task(p, r, k.DefaultSpec(), nil)
	k.Must(k.St.Q().SetAgentOff(k.Ctx, p.ID, "reviewer", true))
	_, err := k.F.CreateTask(k.Ctx, flow.NewTaskInput{ProjectID: p.ID, RepositoryID: r.ID, Description: "x", Spec: k.DefaultSpec()})
	if err == nil || !strings.Contains(err.Error(), "Reviewer is switched off in this project.") {
		t.Fatalf("%v", err)
	}
	if a := k.MustClaim(k.Worker("w", 2, nil)); a.TaskID != running.ID {
		t.Fatalf("%+v", a)
	}
	other, or := k.Project("other", nil)
	k.Task(other, or, k.DefaultSpec(), nil) // the switch belongs to one project
}

// The pull request describes what the changes are, so it uses the report of a
// step whose changes were kept.
func TestPRTextUsesTheReportOfKeptChanges(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	task := k.Task(p, r, k.Spec("name: X\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: look, type: agent, profile: claude}\n"), nil)
	src := "file"
	for _, x := range []struct{ key, files, report string }{{"code", "keep", "# Added limits\n## Summary\nLimits."}, {"look", "read", "# Looked at it\n## Summary\nFine."}} {
		run, err := k.St.Q().InsertRun(k.Ctx, k.Step(task.ID, x.key).ID, 9, w.ID, "x.log", x.files, nil, k.Clock.Now())
		k.Must(err)
		end := k.Clock.Now()
		run.Status, run.FinishedAt, run.Report, run.ReportSource = "passed", &end, &x.report, &src
		k.Must(k.St.Q().SaveRun(k.Ctx, run))
		k.Clock.Advance(time.Minute)
	}
	text, err := k.F.PRTextFor(k.Ctx, k.St.Q(), k.Reload(task.ID))
	k.Must(err)
	if text.Title != "Added limits" {
		t.Errorf("title %q", text.Title)
	}
}

// The summary of a task that only planned is its last plan. Other tasks get it in
// their prompts only when a person approved that one, not an earlier one.
func TestSummaryOfPlansNeedsTheApprovalOfTheLastOne(t *testing.T) {
	const plan, approval = "  - {id: %s, type: plan, name: Plan, profile: claude}\n", "  - {id: %s, type: approval, name: OK}\n"
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("w", 2, nil)
	for _, c := range []struct {
		steps string // p = plan, o = approval
		want  bool
	}{{"po", true}, {"pop", false}, {"popo", true}} {
		y, last := "name: P\nsteps:\n", ""
		for i, s := range c.steps {
			key := string(s) + string(rune('0'+i))
			if s == 'p' {
				y, last = y+strings.Replace(plan, "%s", key, 1), key
			} else {
				y += strings.Replace(approval, "%s", key, 1)
			}
		}
		task := k.Task(p, r, k.Spec(y), nil)
		for _, s := range c.steps {
			if s == 'o' {
				k.Approve(task.ID)
				continue
			}
			a := k.MustClaim(w)
			k.Must(k.Result(w, a, withReport("file", "# Plan\n## Summary\nWritten by "+a.Step.Key)))
		}
		if st := k.Reload(task.ID).Status; st != "completed" {
			t.Fatalf("%s: the task is %s", c.steps, st)
		}
		if s := summaryOf(k, task.ID); s.InPrompts != c.want || !strings.Contains(s.Body, "Written by "+last) {
			t.Errorf("%s: in prompts %v, body %q", c.steps, s.InPrompts, s.Body)
		}
	}
}
