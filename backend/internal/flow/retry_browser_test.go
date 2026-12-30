package flow_test

import (
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func bp(b bool) *bool { return &b }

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

func TestRetryWithoutTheBrowserChangesOnlyTheTasksCopy(t *testing.T) {
	k, w, task := failedFirstStep(t, "name: B\nsteps:\n  - {id: code, type: agent, profile: claude, needs: [browser, docker]}\n  - {id: approve, type: approval}\n")
	before := string(k.Reload(task.ID).Pipeline)
	k.Must(k.F.RetryWith(k.Ctx, task.ID, bp(false)))
	spec, err := flow.SpecOf(k.Reload(task.ID))
	k.Must(err)
	st := spec.Steps[0]
	if st.Browser == nil || *st.Browser || !slices.Equal(st.Needs, []string{"docker"}) {
		t.Fatalf("copy: browser %v needs %v", st.Browser, st.Needs)
	}
	if !strings.Contains(events(k, task.ID), "queued again, without the browser") {
		t.Errorf("timeline: %s", events(k, task.ID))
	}
	a := k.MustClaim(w)
	if slices.Contains(a.Needs, protocol.NeedBrowser) || strings.Contains(a.Prompt, "playwright-cli") {
		t.Errorf("the retry has no browser: %v", a.Needs)
	}
	// the other step and the rest of the copy are as they were
	if string(k.Reload(task.ID).Pipeline) == before || len(spec.Steps) != 2 {
		t.Errorf("copy not changed or damaged")
	}
	// and back: the field goes, needs stay
	k.Must(k.Result(w, a, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), DurationS: 1}))
	k.Must(k.F.RetryWith(k.Ctx, task.ID, bp(true)))
	spec, _ = flow.SpecOf(k.Reload(task.ID))
	if spec.Steps[0].Browser != nil || !slices.Equal(spec.Steps[0].Needs, []string{"docker"}) {
		t.Fatalf("on again: %v %v", spec.Steps[0].Browser, spec.Steps[0].Needs)
	}
	if !strings.Contains(events(k, task.ID), "queued again, with the browser") {
		t.Errorf("timeline: %s", events(k, task.ID))
	}
	if a := k.MustClaim(w); !slices.Contains(a.Needs, protocol.NeedBrowser) {
		t.Errorf("the browser is back: %v", a.Needs)
	}
}

func TestRetryBrowserSameValueSaysNothingAndNoValueChangesNothing(t *testing.T) {
	k, _, task := failedFirstStep(t, codeApproveYAML)
	before := string(k.Reload(task.ID).Pipeline)
	k.Must(k.F.RetryWith(k.Ctx, task.ID, bp(true)))
	if string(k.Reload(task.ID).Pipeline) != before {
		t.Error("true on a step that has the browser changes nothing")
	}
	if ev := events(k, task.ID); strings.Contains(ev, "browser") {
		t.Errorf("no words when the value is the same: %s", ev)
	}
	k2, _, task2 := failedFirstStep(t, codeApproveYAML)
	k2.Must(k2.F.Retry(k2.Ctx, task2.ID))
	if got := k2.Reload(task2.ID); got.Status != "queued" || string(got.Pipeline) != before {
		t.Errorf("a plain retry is as before: %s", got.Status)
	}
}

func TestRetryBrowserIsRefusedForAStepWithoutAnAgentAndForWait(t *testing.T) {
	k2, w, task2 := kitWith(t, "name: B\nsteps:\n  - {id: t, type: check, run: make}\n  - {id: approve, type: approval}\n", nil)
	a := k2.MustClaim(w)
	k2.Must(k2.Result(w, a, protocol.ResultRequest{Outcome: "error", ReasonCode: sp(protocol.ReasonHarnessFailed), Message: sp("boom"), DurationS: 1}))
	err := k2.F.RetryWith(k2.Ctx, task2.ID, bp(false))
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid || fe.Fields["browser"] == "" {
		t.Fatalf("a script-only check: %v", err)
	}
	if got := k2.Reload(task2.ID); got.Status != "failed" {
		t.Errorf("the refused retry changed nothing: %s", got.Status)
	}
	err = k2.F.WorkerLostWith(k2.Ctx, task2.ID, dto.WorkerLostWait, bp(true))
	if fe, ok := err.(*flow.Error); !ok || fe.Code != dto.ErrInvalid || fe.Fields["browser"] == "" {
		t.Fatalf("wait with a browser: %v", err)
	}
}
