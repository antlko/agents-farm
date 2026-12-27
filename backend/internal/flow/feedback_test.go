package flow_test

import (
	"strings"
	"testing"
)

// A remark of a check or a review reaches the prompts while its loop is open and no
// longer once that step has passed. What the user wrote always stays.
func TestSettledRemarksLeaveThePrompt(t *testing.T) {
	const reviewer, check, user = "## The reviewer asked for changes", "## The last check failed", "## The user sent the work back"
	testFix := strings.Replace(sTestBack, "goto: code", "goto: fix", 1)
	for _, c := range []struct {
		name, steps, moves, key string
		want                    []string
	}{
		{"review open, at its target", sCode + backTo("review", "code"), "code ok,review no", "code", []string{reviewer}},
		{"check open, at its target", sCode + sTestBack, "code ok,test no", "code", []string{check}},
		{"open, at a step between the target and the review", sCode + sFix + backTo("review", "code"), "code ok,fix ok,review no,code ok", "fix", []string{reviewer}},
		{"open, at a plan between the target and the check", sCode + sPlan + sTestBack, "code ok,plan ok,test no,code ok", "plan", []string{check}},
		{"review settled, at a later step", sCode + backTo("review", "code") + sApprove + sPR + sDeploy, "code ok,review no,code ok,review ok,approve,pr ok", "deploy", nil},
		{"check settled, at a later step", sCode + sTestBack + sDeploy, "code ok,test no,code ok,test ok", "deploy", nil},
		{"check settled, at a later plan", sCode + sTestBack + sPlan, "code ok,test no,code ok,test ok", "plan", nil},
		{"check settled, a later review open", sCode + sTestBack + sFix + backTo("review", "fix"), "code ok,test no,code ok,test ok,fix ok,review no", "fix", []string{reviewer}},
		{"an earlier review settled, a later check open", sCode + backTo("review", "code") + sFix + testFix, "code ok,review no,code ok,review ok,fix ok,test no", "fix", []string{check}},
		{"a send-back stays, the remark before it does not", sCode + backTo("review", "code") + sApprove + sFix, "code ok,review no,code ok,review ok,back code,code ok,review ok,approve", "fix", []string{user}},
		{"check settled, a later review sends back to the same step", sCode + sTestBack + backTo("review", "code"), "code ok,test no,code ok,test ok,review no", "code", []string{reviewer}},
		{"check settled and then failed again", sCode + sTestBack + backTo("review", "code"), "code ok,test no,code ok,test ok,review no,code ok,test no", "code", []string{check, reviewer}},
		{"both settled, then sent back by the user", sCode + sTestBack + backTo("review", "code") + sApprove + sPR, "code ok,test no,code ok,test ok,review no,code ok,test ok,review ok,back code", "code", []string{user}},
		{"review skipped, because its changes are gone", sCode + backTo("review", "code") + sFix, "code ok,review no,code empty,back code,code file", "fix", []string{user}},
		{"after the round limit the remark is still open", sCode + sTest, "code ok,test no,back code", "code", []string{check, user}},
	} {
		t.Run(c.name, func(t *testing.T) {
			k, w, task := stateKit(t, c.steps)
			for _, m := range strings.Split(c.moves, ",") {
				play(k, w, task.ID, m)
			}
			a := k.MustClaim(w)
			if a.Step.Key != c.key {
				t.Fatalf("the worker got %s", a.Step.Key)
			}
			for _, h := range []string{reviewer, check, user} {
				want := false
				for _, x := range c.want {
					want = want || x == h
				}
				if got := strings.Contains(a.Prompt, h); got != want {
					t.Errorf("%q in the prompt of %s: %v, want %v", h, c.key, got, want)
				}
			}
		})
	}
}
