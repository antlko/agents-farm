package dispatch_test

import (
	"strings"
	"testing"
	"time"

	"agent-farm/internal/dispatch"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func limitView(harness string, windows []protocol.LimitWindow, reset time.Time) dispatch.WorkerView {
	p := protocol.Profile{Name: harness, Harness: harness, Status: protocol.ProfileLimitReached}
	if windows != nil {
		p.Limits = &protocol.ProfileLimits{Windows: windows}
	}
	info := store.WorkerInfo{AvailableAt: map[string]time.Time{}}
	info.Profiles = []protocol.Profile{p}
	if !reset.IsZero() {
		info.AvailableAt[harness] = reset
	}
	return dispatch.WorkerView{W: store.Worker{Name: "office-pc"}, Info: info}
}

func secs(n int) *int { return &n }

// The text says which sign-in reached which limit. "It resets" is written only when a used-up
// window says it; a time the worker guessed (Codex, or its 60 minutes) is "checks again", which is
// not the same thing. A model family's window is named only for a step on that family. The usage
// credits hint (with the provider's own address) only when a weekly window is the one used up.
func TestLimitText(t *testing.T) {
	at := time.Date(2027, 1, 4, 14, 5, 0, 0, time.UTC)
	rej, ok := protocol.LimitRejected, protocol.LimitOK
	cases := []struct {
		name    string
		v       dispatch.WorkerView
		model   string
		want    []string
		notWant []string
	}{
		{"session with its reset", limitView("claude", []protocol.LimitWindow{{Kind: protocol.LimitSession, Status: rej, ResetsInS: secs(3600)}, {Kind: protocol.LimitWeekly, Status: ok}}, at), "",
			[]string{"Claude on office-pc reached its session limit.", "It resets Mon 4 Jan, 14:05 UTC."}, []string{"usage credits", "checks again"}},
		{"weekly, no reset known", limitView("claude", []protocol.LimitWindow{{Kind: protocol.LimitWeekly, Status: rej}}, at), "",
			[]string{"reached its weekly limit.", "The worker checks again at Mon 4 Jan, 14:05 UTC.", "You can turn on usage credits in your provider account (https://claude.ai/settings/usage)."}, []string{"It resets"}},
		{"weekly for the model that runs", limitView("claude", []protocol.LimitWindow{{Kind: protocol.LimitWeeklyModel, Label: "Opus", Status: rej}}, at), "claude-opus-4-1",
			[]string{"reached its weekly Opus limit.", "usage credits"}, nil},
		{"weekly for another model does not apply", limitView("claude", []protocol.LimitWindow{{Kind: protocol.LimitWeeklyModel, Label: "Opus", Status: rej}}, at), "claude-sonnet-4-5",
			[]string{"reached its usage limit."}, []string{"Opus", "usage credits"}},
		{"codex weekly", limitView("codex", []protocol.LimitWindow{{Kind: protocol.LimitWeekly, Status: rej}}, time.Time{}), "",
			[]string{"Codex on office-pc reached its weekly limit.", "https://chatgpt.com/codex/settings/usage"}, []string{"resets", "checks again"}},
		{"nothing known", limitView("codex", nil, at), "",
			[]string{"Codex on office-pc reached its usage limit. The worker checks again at"}, []string{"credits", "http", "It resets"}},
	}
	for _, c := range cases {
		c.v.Info.HelloAt = at.Add(-time.Hour)
		got := dispatch.LimitText(c.v, c.v.Info.Profiles[0].Name, c.model)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", c.name, got, w)
			}
		}
		for _, w := range c.notWant {
			if strings.Contains(got, w) {
				t.Errorf("%s: %q has %q", c.name, got, w)
			}
		}
		if strings.Contains(strings.ToLower(got), "buy") {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	if got := dispatch.LimitText(limitView("claude", nil, at), "other", ""); got != "" {
		t.Errorf("unknown profile: %q", got)
	}
}
