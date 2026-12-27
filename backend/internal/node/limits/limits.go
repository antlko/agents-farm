// Package limits holds what a worker has learned about the usage limits of an
// agent sign-in from its own runs. Times are absolute (unix seconds) here; the
// hello carries offsets (protocol.ProfileLimits). Nothing here holds a token.
package limits

import (
	"encoding/json"
	"strings"
	"time"

	"agent-farm/internal/protocol"
)

const (
	// UnknownResetTTL is how long a window with no reset time is kept.
	UnknownResetTTL = 2 * time.Hour
	maxWindows      = 8
	maxLabel        = 60
)

// Window is one usage window. Seen is when a run last saw the window;
// PercentSeen is when its percent was reported, which may be much earlier.
type Window struct {
	Kind     string   `json:"kind"`
	Label    string   `json:"label,omitempty"`
	Percent  *float64 `json:"percent,omitempty"`
	Status   string   `json:"status,omitempty"`
	ResetsAt int64    `json:"resets_at,omitempty"` // unix seconds, 0 = unknown
	Seen     int64    `json:"seen"`
	// PercentSeen is 0 for a percent that came with this Seen.
	PercentSeen int64 `json:"percent_seen,omitempty"`
}

// Extra is the paid usage credit. Nil amounts are unknown.
type Extra struct {
	InUse bool `json:"in_use"`
	// InUseKnown marks an observation that says whether the credits pay now;
	// without it the stored answer stays. Not stored.
	InUseKnown bool   `json:"-"`
	UsedCents  *int64 `json:"used_cents,omitempty"`
	LimitCents *int64 `json:"limit_cents,omitempty"`
	Currency   string `json:"currency,omitempty"`
	Seen       int64  `json:"seen"`
	// AmountsSeen is 0 for amounts that came with this Seen.
	AmountsSeen int64 `json:"amounts_seen,omitempty"`
}

// numberSeen is when the number shown was reported.
func numberSeen(number, seen int64) int64 {
	if number != 0 {
		return number
	}
	return seen
}

// Snapshot is what is known about one profile.
type Snapshot struct {
	Windows []Window `json:"windows"`
	Extra   *Extra   `json:"extra,omitempty"`
}

// Empty reports whether nothing is known.
func (s Snapshot) Empty() bool { return len(s.Windows) == 0 && s.Extra == nil }

func (w Window) key() string { return w.Kind + "\x00" + strings.ToLower(w.Label) }

// Clean returns the snapshot without what is no longer true at now: a window
// whose reset time has passed, one with no reset time seen too long ago, and
// an extra-usage figure from an earlier calendar month (its cap is monthly).
func (s Snapshot) Clean(now time.Time) Snapshot {
	out := Snapshot{Windows: []Window{}}
	for _, w := range s.Windows {
		switch {
		case w.ResetsAt > 0 && w.ResetsAt <= now.Unix():
			continue
		case w.ResetsAt == 0 && now.Sub(time.Unix(w.Seen, 0)) > UnknownResetTTL:
			continue
		}
		out.Windows = append(out.Windows, w)
	}
	if e := s.Extra; e != nil {
		seen := time.Unix(e.Seen, 0).UTC()
		if n := now.UTC(); seen.Year() == n.Year() && seen.Month() == n.Month() {
			c := *e
			out.Extra = &c
		}
	}
	return out
}

// Merge combines the stored snapshot with a newer observation: per window the
// newer values win, but a value the observation does not carry (a percent the
// event left out) stays when the window is the same one (same reset time or
// none given). Expired parts are dropped from both.
func Merge(old, obs Snapshot, now time.Time) Snapshot {
	old, obs = old.Clean(now), obs.Clean(now)
	out := Snapshot{Windows: append([]Window{}, old.Windows...), Extra: old.Extra}
	for _, n := range obs.Windows {
		found := false
		for i, o := range out.Windows {
			if o.key() != n.key() {
				continue
			}
			found = true
			if n.ResetsAt != 0 && o.ResetsAt != 0 && n.ResetsAt != o.ResetsAt {
				out.Windows[i] = n // a new window: nothing of the old one applies
				break
			}
			m := o
			m.Seen = n.Seen
			switch {
			case n.Percent != nil:
				m.Percent, m.PercentSeen = n.Percent, 0
			case o.Percent != nil: // kept: it must not look as new as this observation
				m.PercentSeen = numberSeen(o.PercentSeen, o.Seen)
			}
			if n.Status != "" {
				m.Status = n.Status
			}
			if n.ResetsAt != 0 {
				m.ResetsAt = n.ResetsAt
			}
			out.Windows[i] = m
			break
		}
		if !found {
			out.Windows = append(out.Windows, n)
		}
	}
	if len(out.Windows) > maxWindows {
		out.Windows = out.Windows[len(out.Windows)-maxWindows:]
	}
	if e := obs.Extra; e != nil {
		m := *e
		if o := out.Extra; o != nil {
			if !m.InUseKnown {
				m.InUse, m.InUseKnown = o.InUse, o.InUseKnown
			}
			if m.UsedCents == nil && m.LimitCents == nil && (o.UsedCents != nil || o.LimitCents != nil) {
				m.AmountsSeen = numberSeen(o.AmountsSeen, o.Seen)
			}
			if m.UsedCents == nil {
				m.UsedCents = o.UsedCents
			}
			if m.LimitCents == nil {
				m.LimitCents = o.LimitCents
			}
			if m.Currency == "" {
				m.Currency = o.Currency
			}
		}
		out.Extra = &m
	}
	return out
}

// Encode and Decode keep a snapshot in the state database.
func Encode(s Snapshot) string { b, _ := json.Marshal(s); return string(b) }

func Decode(v string) Snapshot {
	var s Snapshot
	_ = json.Unmarshal([]byte(v), &s)
	return s
}

// Protocol converts the snapshot to the hello form at now; nil when nothing
// is known.
func (s Snapshot) Protocol(now time.Time) *protocol.ProfileLimits {
	c := s.Clean(now)
	if c.Empty() {
		return nil
	}
	out := &protocol.ProfileLimits{Windows: []protocol.LimitWindow{}}
	// the age is that of the oldest number shown, so no number looks newer than it
	// is; with no numbers it is that of the latest observation
	oldest, newest := int64(0), int64(0)
	number := func(seen int64) {
		if oldest == 0 || seen < oldest {
			oldest = seen
		}
	}
	for _, w := range c.Windows {
		if w.Percent != nil {
			number(numberSeen(w.PercentSeen, w.Seen))
		}
		pw := protocol.LimitWindow{Kind: w.Kind, Label: w.Label, Percent: w.Percent, Status: w.Status}
		if w.ResetsAt > 0 {
			n := int(w.ResetsAt - now.Unix())
			pw.ResetsInS = &n
		}
		newest = max(newest, w.Seen)
		out.Windows = append(out.Windows, pw)
	}
	if e := c.Extra; e != nil {
		out.Extra = &protocol.ExtraUsage{InUse: e.InUse, UsedCents: e.UsedCents, LimitCents: e.LimitCents, Currency: e.Currency}
		if e.UsedCents != nil || e.LimitCents != nil {
			number(numberSeen(e.AmountsSeen, e.Seen))
		}
		newest = max(newest, e.Seen)
	}
	if oldest == 0 {
		oldest = newest
	}
	out.AgeS = max(int(now.Unix()-oldest), 0)
	return out
}

// Label cuts a window label to something fit for storage.
func Label(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxLabel {
		s = string(r[:maxLabel])
	}
	return s
}
