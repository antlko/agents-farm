package dispatch_test

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

const richYAML = `name: Rich
steps:
  - {id: plan, type: plan, profile: claude, asks: once, model: opus, effort: high, skills: [style], subagents: [researcher]}
  - {id: code, type: agent, profile: claude, model: sonnet, effort: low, skills: [style], subagents: [researcher, adviser], secrets: [STRIPE_KEY]}
  - {id: test, type: check, run: "make a\nmake b"}
  - {id: review, type: reviewer, profile: claude, subagents: [adviser]}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

func seedSecrets(k *testkit.Kit, projectID int64) {
	for _, n := range []string{"NPM_TOKEN", "STRIPE_KEY"} {
		k.Must(k.St.Q().UpsertSecret(k.Ctx, projectID, n, k.Box.Seal("v", crypt.SecretAAD(projectID, n)), k.Clock.Now()))
	}
}

func TestAssignmentCarriesRound1Fields(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.SetupSecrets = []string{"NPM_TOKEN", "STRIPE_KEY"} })
	seedSecrets(k, p.ID)
	_, err := k.St.Q().UpsertSkill(k.Ctx, p.ID, "style", "d", "# Style\nuse tabs", k.Clock.Now())
	k.Must(err)
	w := k.Worker("office", 2, nil)
	k.Task(p, r, k.Spec(richYAML), nil)

	plan := k.MustClaim(w)
	if plan.Step.Type != "plan" || plan.Model != "opus" || plan.Effort != "high" || plan.SetupCommand != "" || len(plan.Skills) != 1 || plan.Skills[0].Body != "# Style\nuse tabs" {
		t.Fatalf("plan assignment %+v", plan)
	}
	if len(plan.Subagents) != 1 || plan.Subagents[0].Name != "researcher" || plan.Subagents[0].Model != "claude-haiku-5-5" {
		t.Fatalf("subagents %+v", plan.Subagents)
	}
	for _, want := range []string{"You are planning, not coding", "/farm/in/skills/style/SKILL.md", "- researcher:", "This is the only moment to ask"} {
		if !strings.Contains(plan.Prompt, want) {
			t.Errorf("plan prompt misses %q", want)
		}
	}
	if strings.Contains(plan.Prompt, "- adviser:") {
		t.Error("only the subagents of the step are mentioned")
	}
	k.Must(k.Result(w, plan, rep("# The plan\n## Steps\n1. use tabs\n")))

	code := k.MustClaim(w)
	if code.Model != "sonnet" || code.Effort != "low" || code.SetupCommand != "make deps" || len(code.Subagents) != 2 {
		t.Fatalf("code assignment %+v", code)
	}
	if got := strings.Join(code.Secrets, ","); got != "STRIPE_KEY,NPM_TOKEN" {
		t.Fatalf("secrets %s (own first, then setup secrets, no duplicates)", got)
	}
	for _, want := range []string{"# The plan", "1. use tabs", "You cannot ask questions in this step", "You can delegate to subagents", "- adviser:"} {
		if !strings.Contains(code.Prompt, want) {
			t.Errorf("code prompt misses %q", want)
		}
	}
	k.Pass(w, code)

	check := k.MustClaim(w)
	if check.Run != "make a\nmake b" || check.SetupCommand != "make deps" || strings.Join(check.Secrets, ",") != "NPM_TOKEN,STRIPE_KEY" || check.Model != "" {
		t.Fatalf("check %+v", check)
	}
	k.Pass(w, check)

	rv := k.MustClaim(w)
	if rv.SetupCommand != "" || len(rv.Secrets) != 0 || len(rv.Subagents) != 1 || rv.Subagents[0].Name != "adviser" {
		t.Fatalf("reviewer %+v", rv)
	}
}

func TestSubagentsOnlyForClaudeProfiles(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, func(i *store.WorkerInfo) {
		i.Profiles[0].Name, i.Profiles[0].Harness = "codex", "codex"
	})
	k.Task(p, r, k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: codex, subagents: [researcher]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	a := k.MustClaim(w)
	if len(a.Subagents) != 0 || strings.Contains(a.Prompt, "delegate") {
		t.Fatalf("a codex step gets no subagents: %+v", a.Subagents)
	}
}

func TestLegacyCheckRunFallsBackOnOldTasks(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.TestCommand = "make legacy" })
	w := k.Worker("office", 4, nil)
	task := k.Task(p, r, k.FullSpec(), nil)
	// a task that predates this round stores the check without a script
	spec, _ := flow.SpecOf(task)
	for i := range spec.Steps {
		spec.Steps[i].Run = ""
	}
	k.Must(setPipeline(k, task.ID, testkit.JSON(spec)))
	k.Pass(w, k.MustClaim(w))
	c := k.MustClaim(w)
	if c.Step.Type != "check" || c.Run != "make legacy" {
		t.Fatalf("%+v", c)
	}
}

func TestNeedsCredentialForGitAccountRepository(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	w := k.Worker("office", 2, nil)
	acc, err := k.St.CreateGitAccount(k.Ctx, store.GitAccount{Provider: "github", BaseURL: "https://github.com", Name: "me", Username: "me"}, "tok",
		func(id int64, tok string) []byte { return []byte(tok) }, k.Clock.Now())
	k.Must(err)
	k.Task(p, r, k.DefaultSpec(), nil)
	if a := k.MustClaim(w); a.Repo.NeedsCredential {
		t.Fatal("a public repository needs no credential")
	}
	// the clone of the next task, linked to the account only (no token of its own)
	r.GitAccountID = &acc.ID
	k.Must(k.St.Q().UpdateRepository(k.Ctx, r))
	k.Task(p, r, k.DefaultSpec(), nil)
	w2 := k.Worker("second", 2, nil)
	if a := k.MustClaim(w2); !a.Repo.NeedsCredential {
		t.Fatal("a repository linked to a git account needs the credential for clone and push")
	}
}

func TestExplainTexts(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	spec := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, name: Code, profile: claude, slots: 2}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	task := k.Task(p, r, spec, nil)
	w := k.Worker("vm-1", 1, func(i *store.WorkerInfo) { i.Profiles[0].MaxConcurrent = 4 })
	views, _ := dispatch.Views(k.Ctx, k.St.Q(), k.Clock.Now(), k.Set.Lease)
	var v dispatch.WorkerView
	for _, x := range views {
		if x.W.ID == w.ID {
			v = x
		}
	}
	st := k.Step(task.ID, "code")
	c := dispatch.Candidate{Step: st, Spec: spec.Normalize().Steps[0], Task: k.Reload(task.ID)}
	if got := dispatch.Explain(v, c, dto.EligTooSmall); got != "Step Code needs 2 slots, vm-1 has 1. Change slots on the worker's page or in the step." {
		t.Fatal(got)
	}
	v.Problems = []store.ProblemRec{{Problem: protocol.Problem{Code: "docker_down", Message: "Docker is not running.", Blocking: true}}}
	if got := dispatch.Explain(v, c, dto.EligNeedsAttention); got != "vm-1 needs attention: Docker is not running." {
		t.Fatal(got)
	}
	if got := dispatch.Explain(v, c, dto.EligUpdateRequired); got != dispatch.UpdateRequiredText {
		t.Fatal(got)
	}
}

func rep(md string) protocol.ResultRequest {
	src := protocol.ReportFile
	return protocol.ResultRequest{Outcome: "passed", DurationS: 1, Report: &md, ReportSource: &src}
}

func setPipeline(k *testkit.Kit, id int64, js string) error {
	_, err := k.Pool.Exec(k.Ctx, `UPDATE tasks SET pipeline=$2::jsonb WHERE id=$1`, id, js)
	return err
}
