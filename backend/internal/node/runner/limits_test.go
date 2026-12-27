package runner

import (
	"path/filepath"
	"testing"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

func TestCollectorKeepsLimitLines(t *testing.T) {
	c := newCollector()
	c.Add([]byte(`{"type":"assistant"}`))
	c.Add([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed"}}`))
	for i := 0; i < 400; i++ {
		c.Add([]byte(`{"type":"assistant"}`))
	}
	if got := c.LimitLines(); len(got) != 1 {
		t.Fatalf("the event must be kept after it scrolled out of the tail: %d lines", len(got))
	}
}

func TestRecordLimitsOnlyForSubscriptionAndReportsChange(t *testing.T) {
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Unix(1_800_000_000, 0)
	changes := 0
	line := []byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","utilization":0.5,"resetsAt":1800003600}}`)
	s := &Step{r: &Runner{Deps: Deps{State: st, Now: func() time.Time { return now }, OnProfileChange: func() { changes++ }}},
		a: protocol.Assignment{Profile: "claude"}, h: harness.Claude{}, limitLines: [][]byte{line},
		cred: config.Credential{Kind: config.KindAPIKey, Value: "k"}}
	s.recordLimits()
	if !st.Limits("claude", now).Empty() || changes != 0 {
		t.Fatal("an API key has no such limits")
	}
	s.cred = config.Credential{Kind: config.KindOAuthToken, Value: "t"}
	s.recordLimits()
	got := st.Limits("claude", now)
	if len(got.Windows) != 1 || *got.Windows[0].Percent != 50 || changes != 1 {
		t.Fatalf("%+v changes=%d", got, changes)
	}
	s.recordLimits()
	if changes != 1 {
		t.Error("the same data must not trigger another hello")
	}
}

// When the agent names no reset time, the latest used-up window that applies to the model
// decides when the step may go back to this sign-in; the worker waits for it (or for "Try
// again now" from the farm).
func TestExhaustedUntilTakesTheLatestUsedUpWindow(t *testing.T) {
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Unix(1_800_000_000, 0)
	lines := [][]byte{
		[]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","utilization":0.4,"resetsAt":1800003600}}`),
		[]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day","resetsAt":1800259200}}`),
	}
	s := &Step{r: &Runner{Deps: Deps{State: st, Now: func() time.Time { return now }, OnProfileChange: func() {}}},
		a: protocol.Assignment{Profile: "claude"}, h: harness.Claude{}, limitLines: lines,
		cred: config.Credential{Kind: config.KindOAuthToken, Value: "t"}}
	if !s.exhaustedUntil(now).IsZero() {
		t.Fatal("nothing is known yet")
	}
	s.recordLimits()
	if got := s.exhaustedUntil(now); got.Unix() != 1800259200 {
		t.Fatalf("until %v, want the weekly reset (3 days away)", got)
	}
}

// A used-up week of one model family does not stop another one, and the reset the
// agent named is not replaced by a later one of some other window.
func TestExhaustedUntilCountsAModelWindowOnlyForItsModel(t *testing.T) {
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Unix(1_800_000_000, 0)
	lines := [][]byte{[]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day_opus","resetsAt":1800259200}}`)}
	mk := func(model string) *Step {
		s := &Step{r: &Runner{Deps: Deps{State: st, Now: func() time.Time { return now }, OnProfileChange: func() {}}},
			a: protocol.Assignment{Profile: "claude", Model: model}, h: harness.Claude{}, limitLines: lines,
			cred: config.Credential{Kind: config.KindOAuthToken, Value: "t"}}
		return s
	}
	mk("").recordLimits()
	if got := mk("claude-sonnet-4-5").exhaustedUntil(now); !got.IsZero() {
		t.Errorf("Opus's week blocks Sonnet until %v", got)
	}
	if got := mk("claude-opus-4-1").exhaustedUntil(now); got.Unix() != 1800259200 {
		t.Errorf("Opus is blocked until its reset, got %v", got)
	}
	if got := mk("").exhaustedUntil(now); !got.IsZero() {
		t.Errorf("a step whose model is not known is not blocked by a family window: %v", got)
	}
}
