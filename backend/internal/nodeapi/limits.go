package nodeapi

import (
	"math"
	"strings"
	"unicode"

	"agent-farm/internal/protocol"
)

// Bounds on the usage-limit data a worker sends in the hello. The data is only
// shown, never trusted for decisions, but it is stored and rendered.
const (
	maxLimitWindows = 8
	maxLimitLabel   = 60
	maxLimitSecs    = 400 * 24 * 3600
	maxCents        = 1_000_000_000_000
)

// cleanLimits returns a bounded copy of what a worker reported, or nil when
// nothing usable is left. A window that already reset (negative offset) is dropped.
func cleanLimits(in *protocol.ProfileLimits) *protocol.ProfileLimits {
	if in == nil {
		return nil
	}
	out := &protocol.ProfileLimits{AgeS: min(max(in.AgeS, 0), maxLimitSecs), Windows: []protocol.LimitWindow{}}
	for _, w := range in.Windows {
		if len(out.Windows) >= maxLimitWindows {
			break
		}
		c := protocol.LimitWindow{Kind: w.Kind, Label: cleanLabel(w.Label, maxLimitLabel), Status: w.Status}
		switch c.Kind {
		case protocol.LimitSession, protocol.LimitWeekly, protocol.LimitWeeklyModel, protocol.LimitOther:
		default:
			c.Kind = protocol.LimitOther
		}
		switch c.Status {
		case protocol.LimitOK, protocol.LimitWarning, protocol.LimitRejected:
		default:
			c.Status = ""
		}
		if p := w.Percent; p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) && *p >= 0 {
			v := math.Min(*p, 100)
			c.Percent = &v
		}
		if r := w.ResetsInS; r != nil {
			if *r < 0 {
				continue
			}
			v := min(*r, maxLimitSecs)
			c.ResetsInS = &v
		}
		out.Windows = append(out.Windows, c)
	}
	if e := in.Extra; e != nil {
		x := &protocol.ExtraUsage{InUse: e.InUse, UsedCents: cleanCents(e.UsedCents), LimitCents: cleanCents(e.LimitCents)}
		for _, r := range strings.ToUpper(cleanLabel(e.Currency, 8)) {
			if r >= 'A' && r <= 'Z' {
				x.Currency += string(r)
			}
		}
		out.Extra = x
	}
	if len(out.Windows) == 0 && out.Extra == nil {
		return nil
	}
	return out
}

func cleanCents(n *int64) *int64 {
	if n == nil || *n < 0 || *n > maxCents {
		return nil
	}
	v := *n
	return &v
}

// cleanLabel removes control characters, collapses spaces and cuts to max characters.
func cleanLabel(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, protocol.CleanText(s))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}
