package limits

import (
	"testing"
	"time"
)

var now = time.Unix(1_800_000_000, 0).UTC()

func f(v float64) *float64 { return &v }
func n(v int64) *int64     { return &v }

func TestCleanDropsPassedAndStale(t *testing.T) {
	s := Snapshot{Windows: []Window{
		{Kind: "session", ResetsAt: now.Unix() - 1, Seen: now.Unix() - 10},
		{Kind: "weekly", ResetsAt: now.Unix() + 100, Seen: now.Unix() - 10},
		{Kind: "other", Label: "x", Seen: now.Unix() - 3*3600},
		{Kind: "other", Label: "y", Seen: now.Unix() - 60},
	}}
	got := s.Clean(now)
	if len(got.Windows) != 2 || got.Windows[0].Kind != "weekly" || got.Windows[1].Label != "y" {
		t.Fatalf("%+v", got.Windows)
	}
}

func TestCleanExtraIsMonthly(t *testing.T) {
	last := now.AddDate(0, -1, 0).Unix()
	s := Snapshot{Extra: &Extra{UsedCents: n(5), Seen: last}}
	if s.Clean(now).Extra != nil {
		t.Error("an earlier month's figure must go")
	}
	s.Extra.Seen = now.Unix() - 5
	if s.Clean(now).Extra == nil {
		t.Error("this month's figure must stay")
	}
}

func TestMergeKeepsPercentWhenEventHasNone(t *testing.T) {
	r := now.Unix() + 3600
	old := Snapshot{Windows: []Window{{Kind: "session", Percent: f(40), Status: "ok", ResetsAt: r, Seen: now.Unix() - 100}}}
	obs := Snapshot{Windows: []Window{{Kind: "session", Status: "warning", ResetsAt: r, Seen: now.Unix()}}}
	got := Merge(old, obs, now)
	if len(got.Windows) != 1 || got.Windows[0].Percent == nil || *got.Windows[0].Percent != 40 || got.Windows[0].Status != "warning" || got.Windows[0].Seen != now.Unix() {
		t.Fatalf("%+v", got.Windows)
	}
}

func TestMergeNewWindowReplacesOld(t *testing.T) {
	old := Snapshot{Windows: []Window{{Kind: "session", Percent: f(90), ResetsAt: now.Unix() + 60, Seen: now.Unix() - 5}}}
	obs := Snapshot{Windows: []Window{{Kind: "session", ResetsAt: now.Unix() + 18000, Seen: now.Unix()}}}
	got := Merge(old, obs, now)
	if len(got.Windows) != 1 || got.Windows[0].Percent != nil {
		t.Fatalf("the percent of the old window must not carry over: %+v", got.Windows)
	}
}

func TestMergeExtraAndModelWindowsAreSeparate(t *testing.T) {
	old := Snapshot{Windows: []Window{{Kind: "weekly_model", Label: "Opus", Percent: f(10), ResetsAt: now.Unix() + 9, Seen: now.Unix()}},
		Extra: &Extra{InUse: true, UsedCents: n(100), LimitCents: n(500), Currency: "USD", Seen: now.Unix()}}
	obs := Snapshot{Windows: []Window{{Kind: "weekly_model", Label: "Sonnet", Percent: f(3), ResetsAt: now.Unix() + 9, Seen: now.Unix()}},
		Extra: &Extra{InUse: true, UsedCents: n(150), Seen: now.Unix()}}
	got := Merge(old, obs, now)
	if len(got.Windows) != 2 || *got.Extra.UsedCents != 150 || *got.Extra.LimitCents != 500 || got.Extra.Currency != "USD" {
		t.Fatalf("%+v %+v", got.Windows, got.Extra)
	}
}

func TestProtocolOffsetsAndAge(t *testing.T) {
	s := Snapshot{Windows: []Window{{Kind: "session", Percent: f(12), Status: "ok", ResetsAt: now.Unix() + 600, Seen: now.Unix() - 90}}}
	p := s.Protocol(now)
	if p == nil || p.AgeS != 90 || *p.Windows[0].ResetsInS != 600 {
		t.Fatalf("%+v", p)
	}
	if (Snapshot{}).Protocol(now) != nil {
		t.Error("nothing known must be nil")
	}
	if got := Decode(Encode(s)); len(got.Windows) != 1 {
		t.Error("round trip")
	}
}

func TestAgeIsThatOfTheOldestNumberShown(t *testing.T) {
	r := now.Unix() + 3600
	day := now.Unix() - 86400
	old := Snapshot{
		Windows: []Window{{Kind: "weekly", Percent: f(82), ResetsAt: r, Seen: day}},
		Extra:   &Extra{UsedCents: n(100), Currency: "USD", Seen: now.Unix() - 60},
	}
	obs := Snapshot{
		Windows: []Window{{Kind: "weekly", Status: "allowed", ResetsAt: r, Seen: now.Unix()}},
		Extra:   &Extra{InUse: true, InUseKnown: true, Seen: now.Unix()},
	}
	got := Merge(old, obs, now)
	if a := got.Protocol(now).AgeS; a != 86400 {
		t.Fatalf("a day old percent is shown with age %d s", a)
	}
	// a second event without a percent must not move it either, nor a restart
	got = Merge(Decode(Encode(got)), obs, now)
	if a := got.Protocol(now).AgeS; a != 86400 {
		t.Fatalf("age %d s after a second event", a)
	}
	// a new percent makes it new again; the amounts stay the oldest number
	got = Merge(got, Snapshot{Windows: []Window{{Kind: "weekly", Percent: f(83), ResetsAt: r, Seen: now.Unix()}}}, now)
	if a := got.Protocol(now).AgeS; a != 60 {
		t.Fatalf("age %d s, want that of the amounts", a)
	}
}
