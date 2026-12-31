package flow_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

// guardPipeline is a random pipeline of 2 to 6 steps with many approvals.
func guardPipeline(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString("name: T\nsteps:\n")
	var agents []string
	for i := range 2 + r.Intn(5) {
		back := func(key string) string {
			if len(agents) == 0 || r.Intn(2) == 0 {
				return ""
			}
			return fmt.Sprintf(", %s: {goto: %s, max: 1}", key, agents[r.Intn(len(agents))])
		}
		id := fmt.Sprintf("s%d", i)
		switch r.Intn(9) {
		case 0:
			fmt.Fprintf(&b, "  - {id: %s, type: plan, profile: claude}\n", id)
		case 1, 2:
			fmt.Fprintf(&b, "  - {id: %s, type: agent, profile: claude}\n", id)
			agents = append(agents, id)
		case 3:
			fmt.Fprintf(&b, "  - {id: %s, type: agent, component: analyst, profile: claude}\n", id)
			agents = append(agents, id)
		case 4:
			fmt.Fprintf(&b, "  - {id: %s, type: check, run: make deploy, secrets: [DEPLOY_KEY]%s}\n", id, back("on_fail"))
		case 5:
			fmt.Fprintf(&b, "  - {id: %s, type: reviewer, profile: claude%s}\n", id, back("on_reject"))
		case 6, 7:
			fmt.Fprintf(&b, "  - {id: %s, type: approval}\n", id)
		case 8:
			fmt.Fprintf(&b, "  - {id: %s, type: pull_request}\n", id)
		}
	}
	return b.String()
}

// The barrier of the specification: a worker never gets a step while an approval
// before it was not given by a person, whatever the steps before it answered. The
// test keeps its own list of what the person approved and does not trust the
// statuses of the steps.
func TestNoStepRunsPastAnApprovalNobodyGave(t *testing.T) {
	const parts, seeds = 4, 35 // each part has its own database, so they run at the same time
	for part := range parts {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			guardSeeds(t, part*1000, seeds)
		})
	}
}

func guardSeeds(t *testing.T, first, count int) {
	k := testkit.New(t)
	p, repo := k.Project("shop", func(p *store.Project) { p.MaxTasks = 50 })
	k.Must(k.St.Q().UpsertSecret(k.Ctx, p.ID, "DEPLOY_KEY", []byte("x"), k.Clock.Now()))
	w := k.Worker("office", 4, nil)
	seen := map[string]int{}
	for seed := first; seed < first+count; seed++ {
		r := rand.New(rand.NewSource(int64(seed)))
		y := guardPipeline(r)
		spec, errs := pipeline.Parse(y)
		if len(errs) > 0 {
			seen["invalid"]++
			continue
		}
		task := k.Task(p, repo, *spec, nil)
		approved := map[int]bool{} // by position
		var log []string
		fail := func(format string, a ...any) {
			t.Helper()
			t.Fatalf("seed %d: %s\n%smoves: %s\n%s", seed, fmt.Sprintf(format, a...), y, strings.Join(log, ", "), statuses(k, task.ID))
		}
		for range 12 {
			tk, steps := k.Reload(task.ID), k.Steps(task.ID)
			acts := flow.Actions(tk, steps)
			for i, s := range steps {
				if s.Type != pipeline.TypeApproval || s.Status != dto.StepSkipped {
					continue
				}
				seen["approval skipped"]++
				for _, later := range steps[i+1:] {
					if later.Status != dto.StepSkipped {
						fail("the approval %s was skipped and %s after it was not", s.Key, later.Key)
					}
				}
			}
			ended := tk.Status == dto.TaskCompleted || tk.Status == dto.TaskFailed
			if hasAction(acts, dto.ActionSendBack) && r.Intn(4) == 0 {
				k.Must(k.F.SendBack(k.Ctx, task.ID, "Again."))
				log = append(log, "back")
				continue
			}
			if ended && hasAction(acts, dto.ActionRetry) && str(tk.FailureCode) != dto.FailRoundLimit {
				k.Must(k.F.Retry(k.Ctx, task.ID))
				log = append(log, "retry")
				continue
			}
			// a task at its round limit is retried from a step of choice half of the time: it
			// must never go past an approval nobody gave again
			if ended && hasAction(acts, dto.ActionRetry) && r.Intn(2) == 0 {
				from := flow.RetryFrom(tk, steps)
				k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{From: from[r.Intn(len(from))]}))
				log = append(log, "retry from")
				seen["retry from"]++
				continue
			}
			if ended {
				seen[tk.Status]++
				break
			}
			if tk.Status == dto.TaskNeedsHuman {
				if str(tk.HumanReason) != dto.HumanApproval {
					fail("waits for %s", str(tk.HumanReason))
				}
				for i, s := range steps {
					if s.ID == *tk.CurrentStepID {
						approved[i] = true
						log = append(log, "approve "+s.Key)
						if !flow.HasChanges(tk) {
							seen["approved without changes"]++
						}
					}
				}
				k.Approve(task.ID)
				k.Beat(w, nil) // the clock has moved
				continue
			}
			a := k.MustClaim(w)
			if a.TaskID != task.ID {
				fail("the worker got a step of task %d", a.TaskID)
			}
			at := spec.Index(a.Step.Key)
			for i, s := range steps {
				if i < at && s.Type == pipeline.TypeApproval && !approved[i] {
					fail("%s (%s) was handed to a worker, nobody approved %s", a.Step.Key, a.Step.Type, s.Key)
				}
				if i > at { // the work is done again: it needs a new approval
					delete(approved, i)
				}
			}
			req, word := guardAnswer(k, r, a)
			log = append(log, a.Step.Key+" "+word)
			k.Must(k.Result(w, a, req))
		}
		if s := k.Reload(task.ID).Status; s != dto.TaskCompleted && s != dto.TaskFailed {
			k.Must(k.F.Cancel(k.Ctx, task.ID))
		}
	}
	for _, what := range []string{"approval skipped", "approved without changes", dto.TaskCompleted, dto.TaskFailed} {
		if seen[what] == 0 {
			t.Errorf("the random pipelines never reached %q: %v", what, seen)
		}
	}
}

// guardAnswer is a random result of the step.
func guardAnswer(k *testkit.Kit, r *rand.Rand, a protocol.Assignment) (protocol.ResultRequest, string) {
	req := protocol.ResultRequest{Outcome: protocol.OutcomePassed, DurationS: 1}
	switch a.Step.Type {
	case pipeline.TypePlan, pipeline.TypeAgent:
		switch n := r.Intn(8); {
		case n == 0:
			return req, "nothing"
		case n <= 2:
			return withReport("final_message", "I am done."), "says"
		case n <= 5 || a.Workspace != protocol.WorkspaceKeep:
			return withReport("file", "# Title\n## Summary\nText."), "file"
		}
		req.Patch = &protocol.PatchInfo{SHA256: k.Upload(a, testkit.SamplePatch+strings.Repeat("\n", r.Intn(50))), Additions: 2}
		return req, "patch"
	case pipeline.TypeCheck:
		if r.Intn(4) == 0 {
			req.Outcome = protocol.OutcomeRejected
		}
	case pipeline.TypeReviewer:
		if r.Intn(4) == 0 {
			return changes("Not yet."), "no"
		}
		req.Review = &protocol.Review{Verdict: protocol.VerdictOK}
	case pipeline.TypePullRequest:
		req.Push = &protocol.PushResult{Branch: a.Push.Branch, HeadSHA: "abc"}
	}
	return req, req.Outcome
}
