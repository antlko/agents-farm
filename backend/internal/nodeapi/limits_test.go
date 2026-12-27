package nodeapi

import (
	"math"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

func TestCleanLimitsBoundsEverything(t *testing.T) {
	big, neg, over, nan := 9_999_999_999, -5, 250.0, math.NaN()
	cents, badCents := int64(1250), int64(-1)
	in := &protocol.ProfileLimits{AgeS: -3, Windows: []protocol.LimitWindow{
		{Kind: "session", Percent: &over, Status: "ok", ResetsInS: &big},
		{Kind: "weird", Label: "Op\x00us\n" + strings.Repeat("x", 200), Percent: &nan, Status: "<b>"},
		{Kind: "weekly", ResetsInS: &neg}, // already reset: dropped
	}, Extra: &protocol.ExtraUsage{InUse: true, UsedCents: &cents, LimitCents: &badCents, Currency: "us$d<>"}}
	for i := 0; i < 20; i++ {
		in.Windows = append(in.Windows, protocol.LimitWindow{Kind: "other", Label: "n"})
	}
	got := cleanLimits(in)
	if got.AgeS != 0 || len(got.Windows) != maxLimitWindows {
		t.Fatalf("%+v", got)
	}
	w := got.Windows[0]
	if *w.Percent != 100 || *w.ResetsInS != maxLimitSecs {
		t.Errorf("%+v", w)
	}
	w = got.Windows[1]
	if w.Kind != "other" || w.Percent != nil || w.Status != "" || len([]rune(w.Label)) != maxLimitLabel || strings.ContainsAny(w.Label, "\x00\n") {
		t.Errorf("%+v", w)
	}
	if e := got.Extra; *e.UsedCents != 1250 || e.LimitCents != nil || e.Currency != "USD" {
		t.Errorf("%+v", e)
	}
	if cleanLimits(nil) != nil || cleanLimits(&protocol.ProfileLimits{}) != nil {
		t.Error("nothing usable must be nil")
	}
}
