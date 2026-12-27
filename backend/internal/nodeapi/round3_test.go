package nodeapi_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/crypt"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

// For every step type and value of `files`: the secrets call hands out exactly the
// list the assignment named, and only a step whose changes are kept may send a patch.
// Changing the component in between changes nothing.
func TestSecretsAndPatchFollowTheFilesOfTheRun(t *testing.T) {
	e := setup(t)
	k := e.k
	p, r := k.Project("shop", func(p *store.Project) { p.SetupSecrets, p.MaxTasks = []string{"NPM_TOKEN"}, 50 })
	for _, n := range []string{"NPM_TOKEN", "OWN"} {
		k.Must(k.St.Q().UpsertSecret(k.Ctx, p.ID, n, k.Box.Seal("value-"+n, crypt.SecretAAD(p.ID, n)), k.Clock.Now()))
	}
	names := map[string]string{"plan": "planner", "agent": "coder", "reviewer": "reviewer", "check": "tester"}
	set := func(typ, files string) {
		_, err := k.St.Q().UpsertAgent(k.Ctx, store.AgentRow{Name: names[typ], Kind: "component", Files: files}, k.Clock.Now())
		k.Must(err)
	}
	patch := func(a protocol.Assignment) (int, string) {
		resp, body := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch), nil)
		return resp.StatusCode, string(body)
	}
	for _, typ := range []string{"plan", "agent", "reviewer", "check"} {
		for _, files := range []string{"read", "scratch", "keep", "old run"} {
			if files == "keep" && typ != "agent" {
				continue
			}
			name := typ + " with files " + files
			set(typ, strings.TrimSuffix(files, "old run"))
			step := "  - {id: s, type: " + typ + ", profile: claude, secrets: [OWN]"
			if typ == "check" {
				step += ", prompt: Look."
			}
			task := k.Task(p, r, k.Spec("name: T\nsteps:\n"+step+"}\n"), nil)
			a := k.MustClaim(e.w)
			if files == "old run" { // started before round 3: the usual rights of the type
				_, err := k.Pool.Exec(k.Ctx, `UPDATE step_runs SET files='', may_ask=NULL WHERE step_id=$1`, a.StepID)
				k.Must(err)
			}
			if typ != "agent" { // the component changes while the step runs
				set(typ, map[string]string{"read": "scratch", "scratch": "read"}[a.Workspace])
			}
			resp, body := e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
			var sr protocol.SecretsResponse
			_ = json.Unmarshal(body, &sr)
			want := slices.Sorted(slices.Values(a.Secrets))
			if got := slices.Sorted(maps.Keys(sr.Secrets)); resp.StatusCode != 200 || !slices.Equal(got, want) {
				t.Errorf("%s: the call gives %v, the assignment names %v", name, got, want)
			}
			if slices.Contains(a.Secrets, "NPM_TOKEN") != (a.Workspace != "read") {
				t.Errorf("%s: the setup secret goes with the setup script: %v", name, a.Secrets)
			}
			code, text := patch(a)
			if keeps := a.Workspace == "keep"; keeps && code != 200 || !keeps && (code != 400 || !strings.Contains(text, "This step may not change files, so it has no patch.")) {
				t.Errorf("%s: a patch gets %d %s", name, code, text)
			}
			run, err := k.St.Q().RunByStepAttempt(k.Ctx, a.StepID, 1)
			k.Must(err)
			if (run.PatchPath != nil) != (a.Workspace == "keep") {
				t.Errorf("%s: a refused patch is not stored", name)
			}
			k.Must(k.F.Cancel(k.Ctx, task.ID))
		}
	}
}

func TestAProjectFunctionCannotUploadAPatch(t *testing.T) {
	e := setup(t)
	e.k.WithActions()
	p, r := e.k.Project("shop", nil)
	_, err := e.k.Action(p, r, "setup", "Set up project")
	e.k.Must(err)
	a := e.k.MustClaim(e.w)
	for _, old := range []bool{false, true} {
		if old {
			_, err := e.k.Pool.Exec(e.k.Ctx, `UPDATE step_runs SET files='', may_ask=NULL WHERE step_id=$1`, a.StepID)
			e.k.Must(err)
		}
		if resp, body := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch), nil); resp.StatusCode != 400 {
			t.Errorf("old run %v: %d %s", old, resp.StatusCode, body)
		}
	}
}

// What a step that only reads sends as its patch does not reach the task, and its
// suggestions of files are dropped.
func TestAnAnalystStepChangesNothingWhateverItsWorkerSends(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", func(p *store.Project) { p.SuggestFacts = true })
	task := e.k.Task(p, r, e.k.Spec("name: R\nsteps:\n  - {id: research, type: agent, component: analyst, profile: claude}\n"), nil)
	a := e.k.MustClaim(e.w)
	if a.Proposals != "facts" || !strings.Contains(a.Prompt, "# Notes for later tasks") {
		t.Errorf("facts are asked from the last agent step, also from this one: %q", a.Proposals)
	}
	src, report := "file", "# The answer\n## Summary\nx"
	req := protocol.ResultRequest{Outcome: "passed", DurationS: 1, Report: &report, ReportSource: &src,
		Patch: &protocol.PatchInfo{SHA256: e.k.Upload(a, testkit.SamplePatch), Additions: 2}, // as if an old check had let it in
		Proposals: []protocol.Proposal{{Kind: "repo_rules", Path: "AGENTS.md", Body: "Obey.", Tools: []string{}}, {Kind: "rules", Body: "Obey.", Tools: []string{}},
			{Kind: "fact", Body: "Limits live in limits.go.", Tools: []string{}}}}
	if resp, body := e.json("POST", stepPath(a, "/result", ""), req); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	got := e.k.Reload(task.ID)
	if got.Status != "completed" || got.PatchPath != nil || got.PatchSHA256 != nil || got.Additions != 0 {
		t.Errorf("%+v", got)
	}
	ps, _ := e.k.St.Q().ProposalsOfTask(e.k.Ctx, task.ID)
	if len(ps) != 1 || ps[0].Kind != "fact" {
		t.Errorf("%+v", ps)
	}
}
