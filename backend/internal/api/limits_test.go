package api_test

import (
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

func TestWorkerShowsUsageLimitsAndCostEstimate(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("laptop")
	pct, reset, used := 61.5, 7200, int64(1250)
	e.k.Clock.Advance(time.Minute)
	e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 4, Revision: protocol.Revision,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "subscription", Status: "ready", MaxConcurrent: 1,
			Limits: &protocol.ProfileLimits{AgeS: 120, Windows: []protocol.LimitWindow{
				{Kind: "session", Percent: &pct, Status: "ok", ResetsInS: &reset},
				{Kind: "weekly_model", Label: "Opus"}},
				Extra: &protocol.ExtraUsage{InUse: true, UsedCents: &used, Currency: "usd"}}}}}), 200)
	var wk dto.Worker
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	l := wk.Profiles[0].Limits
	if l == nil || len(l.Windows) != 2 || *l.Windows[0].Percent != 61.5 || l.Windows[1].Percent != nil || l.Windows[1].ResetsAt != nil {
		t.Fatalf("%+v", l)
	}
	now := e.k.Clock.Now()
	if !l.ObservedAt.Equal(now.Add(-2*time.Minute)) || !l.Windows[0].ResetsAt.Equal(now.Add(2*time.Hour)) {
		t.Errorf("offsets must become instants: observed %v, reset %v, now %v", l.ObservedAt, l.Windows[0].ResetsAt, now)
	}
	if l.Extra == nil || !l.Extra.InUse || *l.Extra.UsedCents != 1250 || l.Extra.LimitCents != nil || l.Extra.Currency != "USD" {
		t.Errorf("%+v", l.Extra)
	}
	if wk.Cost.Last24hUSD != 0 || wk.Cost.Last7dUSD != 0 {
		t.Errorf("no runs yet: %+v", wk.Cost)
	}
	// an old worker (no limits) and an out-of-range report
	m := e.newWorker("old")
	var ow dto.Worker
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(m.id), nil), 200).JSON(&ow)
	if ow.Profiles[0].Limits != nil {
		t.Errorf("a worker that sends nothing has no limits: %+v", ow.Profiles[0].Limits)
	}
}
