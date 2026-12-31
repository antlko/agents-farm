package flow_test

import (
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func failedFirstStep(t *testing.T, yaml string) (*testkit.Kit, store.Worker, store.Task) {
	k, _, task := kitWith(t, yaml, nil)
	w := k.Worker("web", 2, func(i *store.WorkerInfo) { i.Capabilities = append(i.Capabilities, protocol.CapBrowser) })
	a := k.MustClaim(w)
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), Message: sp("boom"), DurationS: 1}))
	if got := k.Reload(task.ID); got.Status != "failed" {
		t.Fatalf("%s", got.Status)
	}
	return k, w, task
}

// copyWith is the task's own pipeline copy after change, ready to send with a retry.
func copyWith(t *testing.T, k *testkit.Kit, task store.Task, change func(*pipeline.Spec)) *pipeline.Spec {
	t.Helper()
	spec, err := flow.SpecOf(k.Reload(task.ID))
	k.Must(err)
	change(&spec)
	return &spec
}

func browserOff(i int) func(*pipeline.Spec) {
	return func(s *pipeline.Spec) {
		off := false
		s.Steps[i].Browser = &off
		s.Steps[i].Needs = slices.DeleteFunc(slices.Clone(s.Steps[i].Needs), func(n string) bool { return n == protocol.NeedBrowser })
	}
}

// The browser of a step can be switched for this task only: the copy changes, the
// timeline says so, and the next claim has no browser.
func TestRetryWithoutTheBrowserChangesOnlyTheTasksCopy(t *testing.T) {
	k, w, task := failedFirstStep(t, "name: B\nsteps:\n  - {id: code, type: agent, profile: claude, needs: [browser, docker]}\n  - {id: approve, type: approval}\n")
	before := string(k.Reload(task.ID).Pipeline)
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Pipeline: copyWith(t, k, task, browserOff(0))}))
	spec, err := flow.SpecOf(k.Reload(task.ID))
	k.Must(err)
	st := spec.Steps[0]
	if st.Browser == nil || *st.Browser || !slices.Equal(st.Needs, []string{"docker"}) {
		t.Fatalf("copy: browser %v needs %v", st.Browser, st.Needs)
	}
	if ev := events(k, task.ID); !strings.Contains(ev, "Retry: Code queued again") || !strings.Contains(ev, "Changed for this task: Code") {
		t.Errorf("timeline: %s", ev)
	}
	a := k.MustClaim(w)
	if slices.Contains(a.Needs, protocol.NeedBrowser) || strings.Contains(a.Prompt, "playwright-cli") {
		t.Errorf("the retry has no browser: %v", a.Needs)
	}
	if string(k.Reload(task.ID).Pipeline) == before || len(spec.Steps) != 2 {
		t.Errorf("copy not changed or damaged")
	}
	// the saved pipeline is untouched: it is a row of its own
	p, err := k.St.Q().PipelineByName(k.Ctx, "B")
	if err == nil && strings.Contains(p.YAML, "browser: false") {
		t.Errorf("the saved pipeline was changed: %s", p.YAML)
	}
	// and back: the field goes, the browser is in the claim again
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), DurationS: 1}))
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Pipeline: copyWith(t, k, task, func(s *pipeline.Spec) {
		s.Steps[0].Browser = nil
		s.Steps[0].Needs = []string{"browser", "docker"}
	})}))
	if a := k.MustClaim(w); !slices.Contains(a.Needs, protocol.NeedBrowser) {
		t.Errorf("the browser is back: %v", a.Needs)
	}
}

func TestRetryWithTheSameCopyOrNoneChangesNothingAndSaysNothing(t *testing.T) {
	k, _, task := failedFirstStep(t, codeApproveYAML)
	before := string(k.Reload(task.ID).Pipeline)
	k.Must(k.F.RetryWith(k.Ctx, task.ID, flow.RetryInput{Pipeline: copyWith(t, k, task, func(*pipeline.Spec) {})}))
	if string(k.Reload(task.ID).Pipeline) != before {
		t.Error("the same copy changes nothing")
	}
	if ev := events(k, task.ID); strings.Contains(ev, "Changed for this task") {
		t.Errorf("no line when nothing changed: %s", ev)
	}
	k2, _, task2 := failedFirstStep(t, codeApproveYAML)
	k2.Must(k2.F.Retry(k2.Ctx, task2.ID))
	if got := k2.Reload(task2.ID); got.Status != "queued" || string(got.Pipeline) != before {
		t.Errorf("a plain retry is as before: %s", got.Status)
	}
}

// A step that runs no agent has no browser to change; the old browser flag is gone, a
// retry changes settings only through the pipeline, and a step list that differs is refused.
func TestRetryRefusesAScriptOnlyBrowserAndAChangedStepList(t *testing.T) {
	k2, w, task2 := kitWith(t, "name: B\nsteps:\n  - {id: t, type: check, run: make}\n  - {id: approve, type: approval}\n", nil)
	a := k2.MustClaim(w)
	k2.Must(k2.Result(w, a, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), Message: sp("boom"), DurationS: 1}))
	err := k2.F.RetryWith(k2.Ctx, task2.ID, flow.RetryInput{Pipeline: copyWith(t, k2, task2, func(s *pipeline.Spec) {
		off := false
		s.Steps[0].Browser = &off
	})})
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid || fe.Fields["steps.t.browser"] == "" {
		t.Fatalf("a script-only check with a browser setting: %#v", err)
	}
	err = k2.F.RetryWith(k2.Ctx, task2.ID, flow.RetryInput{Pipeline: copyWith(t, k2, task2, func(s *pipeline.Spec) { s.Steps = s.Steps[:1] })})
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid || fe.Fields["pipeline"] == "" {
		t.Fatalf("a removed step: %#v", err)
	}
	if got := k2.Reload(task2.ID); got.Status != "failed" {
		t.Errorf("the refused retries changed nothing: %s", got.Status)
	}
	err = k2.F.WorkerLost(k2.Ctx, task2.ID, dto.WorkerLostWait)
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrWrongState {
		t.Fatalf("wait on a failed task: %v", err)
	}
}
