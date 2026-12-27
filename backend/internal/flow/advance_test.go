package flow

import (
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

// stepsOf builds steps from "code:agent" or "pr:pull_request:passed".
func stepsOf(defs ...[3]string) []store.Step {
	out := make([]store.Step, len(defs))
	for i, d := range defs {
		out[i] = store.Step{ID: int64(i + 1), Position: i, Key: d[0], Type: d[1], Name: d[0], Status: d[2]}
	}
	return out
}

func seedSteps(t *testing.T, name string) []store.Step {
	t.Helper()
	for _, sd := range pipeline.Seeds() {
		if sd.Name != name {
			continue
		}
		spec, errs := pipeline.Parse(sd.YAML)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		var defs [][3]string
		for _, s := range spec.Steps {
			defs = append(defs, [3]string{s.ID, s.Type, dto.StepPassed})
		}
		return stepsOf(defs...)
	}
	t.Fatalf("no seed %s", name)
	return nil
}

// oldTarget is the rule of round 2: the first agent step from an approval and after
// the round limit, the last one of a completed task.
func oldTarget(steps []store.Step, completed bool) int {
	target := -1
	for i, s := range steps {
		if s.Type == pipeline.TypeAgent && (target < 0 || completed) {
			target = i
		}
	}
	return target
}

func TestBackTargetOfTheOldPipelinesIsAsBefore(t *testing.T) {
	for _, name := range []string{"Default", "Quick fix", "Plan first"} {
		steps := seedSteps(t, name)
		for i, s := range steps {
			switch s.Type {
			case pipeline.TypeApproval, pipeline.TypeReviewer:
				if got, want := backTarget(steps, i), oldTarget(steps, false); got != want {
					t.Errorf("%s from %s: %d, was %d", name, s.Key, got, want)
				}
			case pipeline.TypePlan, pipeline.TypeAgent: // after "blocked": the step itself
				if got := backTarget(steps, i); got != i {
					t.Errorf("%s from %s: %d", name, s.Key, got)
				}
			}
		}
		// completed with a pull request: not offered; with a report only: the last agent step
		if got := backTarget(steps, len(steps)); got != -1 {
			t.Errorf("%s, pushed: %d", name, got)
		}
		steps[len(steps)-1].Status = dto.StepSkipped
		if got, want := backTarget(steps, len(steps)), oldTarget(steps, true); got != want {
			t.Errorf("%s, report only: %d, was %d", name, got, want)
		}
	}
	research := seedSteps(t, "Research")
	if got := backTarget(research, len(research)); got != 0 {
		t.Errorf("Research: %d", got)
	}
}

func TestBackTarget(t *testing.T) {
	const p = dto.StepPassed
	plan, code, fix := [3]string{"plan", "plan", p}, [3]string{"code", "agent", p}, [3]string{"fix", "agent", p}
	approve, check, review := [3]string{"approve", "approval", p}, [3]string{"test", "check", p}, [3]string{"review", "reviewer", p}
	pr, skipped, deploy := [3]string{"pr", "pull_request", p}, [3]string{"pr", "pull_request", dto.StepSkipped}, [3]string{"deploy", "agent", p}
	for name, c := range map[string]struct {
		steps []store.Step
		from  int
		want  int
	}{
		"first approval, plan only":                    {stepsOf(plan, approve, code, approve, pr), 1, 0},
		"second approval: the code since the first":    {stepsOf(plan, approve, code, approve, pr), 3, 2},
		"first agent of several since the approval":    {stepsOf(code, approve, fix, deploy, approve), 4, 2},
		"a plan since the approval before older code":  {stepsOf(code, approve, plan, approve), 3, 2},
		"nothing since the approval: the nearest step": {stepsOf(plan, code, approve, approve), 3, 1},
		"round limit of a review":                      {stepsOf(plan, approve, code, check, review), 4, 2},
		"a check first: nothing to go back to":         {stepsOf(check, code), 0, -1},
		"approval alone":                               {stepsOf(approve, code), 0, -1},
		"never across a pushed pull request":           {stepsOf(code, approve, pr, approve), 3, -1},
		"after the pull request":                       {stepsOf(code, pr, deploy, approve), 3, 2},
		"across a pull request that was skipped":       {stepsOf(code, skipped, approve), 2, 0},
		"completed and pushed, agent after it":         {stepsOf(plan, code, pr, deploy, check), 5, 3},
		"completed and pushed, plan after it":          {stepsOf(code, pr, plan, check), 4, 2},
		"completed and pushed, nothing after it":       {stepsOf(code, pr, check), 3, -1},
		"completed, not pushed: the last agent":        {stepsOf(plan, code, fix, plan, check), 5, 2},
		"completed, only a plan":                       {stepsOf(plan, check), 2, 0},
		"completed, only a check":                      {stepsOf(check), 1, -1},
		"no steps":                                     {nil, 0, -1},
	} {
		if got := backTarget(c.steps, c.from); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

func TestNextStepPassesOverAPullRequestWithoutChanges(t *testing.T) {
	steps := stepsOf([3]string{"code", "agent", ""}, [3]string{"pr", "pull_request", ""}, [3]string{"deploy", "agent", ""})
	for _, c := range []struct {
		steps   []store.Step
		i       int
		changes bool
		want    int
	}{{steps, -1, false, 0}, {steps, 0, true, 1}, {steps, 0, false, 2}, {steps, 1, true, 2}, {steps, 2, true, 3}, {steps[:2], 0, false, 2}} {
		if got := NextStep(c.steps, c.i, c.changes); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

func TestRunFilesOfRunsBeforeAndSinceRound3(t *testing.T) {
	for _, c := range []struct {
		action, typ, files, want string
		keeps                    bool
	}{
		{"", "agent", "", "keep", true}, {"", "agent", "keep", "keep", true}, {"", "agent", "read", "read", false}, {"", "agent", "scratch", "scratch", false},
		{"", "plan", "", "read", false}, {"", "reviewer", "", "read", false}, {"", "check", "", "scratch", false}, {"", "plan", "scratch", "scratch", false},
		{"", "pull_request", "", "", false}, {"setup", "agent", "", "read", false}, {"setup", "agent", "keep", "read", false},
	} {
		task, step, run := store.Task{Action: c.action}, store.Step{Type: c.typ}, store.StepRun{Files: c.files}
		if got := RunFiles(task, step, run); got != c.want || KeepsChanges(task, step, run) != c.keeps {
			t.Errorf("%+v: %q %v", c, got, KeepsChanges(task, step, run))
		}
	}
}
