package harness

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"agent-farm/internal/node/limits"
	"agent-farm/internal/protocol"
)

// LimitReader is implemented by an adapter that can read usage-limit data from
// the raw lines of a run. Lines are in the order they were read.
type LimitReader interface {
	Limits(lines [][]byte, now time.Time) limits.Snapshot
}

// IsLimitLine reports whether a raw line may carry usage-limit data.
func IsLimitLine(line []byte) bool {
	s := string(line)
	return strings.Contains(s, "rate_limit_event") || strings.Contains(s, "usage_report")
}

// Limits reads the rate_limit_event and usage_report data of a run. Every field
// is optional and loosely typed: what is absent or odd is left out, never
// guessed. Only these two sources are read (no usage endpoint is called).
func (Claude) Limits(lines [][]byte, now time.Time) limits.Snapshot {
	var acc limits.Snapshot
	for _, l := range lines {
		if len(l) == 0 || l[0] != '{' || !IsLimitLine(l) {
			continue
		}
		var ev struct {
			Type      string          `json:"type"`
			Info      json.RawMessage `json:"rate_limit_info"`
			Report    json.RawMessage `json:"usage_report"`
			RateLimit json.RawMessage `json:"rate_limits"`
			Message   json.RawMessage `json:"message"`
		}
		if json.Unmarshal(l, &ev) != nil {
			continue
		}
		var obs limits.Snapshot
		if ev.Type == "rate_limit_event" {
			obs = rateInfoObs(ev.Info, now)
		}
		rep := ev.Report
		if len(rep) == 0 && len(ev.Message) > 0 {
			var m struct {
				Report json.RawMessage `json:"usage_report"`
			}
			if json.Unmarshal(ev.Message, &m) == nil {
				rep = m.Report
			}
		}
		if len(rep) > 0 {
			obs = limits.Merge(obs, usageReportObs(rep, now), now)
		}
		if !obs.Empty() {
			acc = limits.Merge(acc, obs, now)
		}
	}
	return acc.Clean(now)
}

// percentOf reads a 0..100 percent; nil when absent or not a sane number.
func percentOf(raw json.RawMessage) *float64 {
	var v float64
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return nil
	}
	return &v
}

// utilization reads rate_limit_info.utilization. The scale is not documented:
// a value below 1 is read as a fraction (0.42 is 42 percent), one above 1 as a
// percent already, cut at 100. Exactly 1 could be 1 or 100 percent: it counts
// as 100 only when the window is rejected, otherwise no number is shown.
func utilization(raw json.RawMessage, status string) *float64 {
	p := percentOf(raw)
	if p == nil {
		return nil
	}
	v := *p
	if v == 1 && status != protocol.LimitRejected {
		return nil
	}
	if v <= 1 {
		v *= 100
	}
	v = math.Min(v, 100)
	return &v
}

func statusOf(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "allowed", "ok", "normal", "info":
		return protocol.LimitOK
	case "allowed_warning", "warning", "warn", "critical":
		// "critical" may mean nearly full, not used up: only rejected and exceeded block
		return protocol.LimitWarning
	case "rejected", "error", "exceeded":
		return protocol.LimitRejected
	}
	return ""
}

func rateInfoObs(raw json.RawMessage, now time.Time) limits.Snapshot {
	var info struct {
		Status      string          `json:"status"`
		Type        string          `json:"rateLimitType"`
		ResetsAt    json.RawMessage `json:"resetsAt"`
		Utilization json.RawMessage `json:"utilization"`
		UsingOver   *bool           `json:"isUsingOverage"`
		Windows     json.RawMessage `json:"unifiedWindows"`
	}
	var obs limits.Snapshot
	if json.Unmarshal(raw, &info) != nil {
		return obs
	}
	if info.UsingOver != nil {
		obs.Extra = &limits.Extra{InUse: *info.UsingOver, InUseKnown: true, Seen: now.Unix()}
	}
	obs.Windows = unifiedWindows(info.Windows, now)
	kind, label, ok := windowKind(info.Type)
	if !ok {
		return obs
	}
	w := limits.Window{Kind: kind, Label: label, Percent: utilization(info.Utilization, statusOf(info.Status)), Status: statusOf(info.Status), Seen: now.Unix()}
	if t := parseResetAt(info.ResetsAt); !t.IsZero() {
		w.ResetsAt = t.Unix()
	}
	if w.Percent != nil || w.Status != "" || w.ResetsAt != 0 {
		obs = limits.Merge(obs, limits.Snapshot{Windows: []limits.Window{w}}, now)
	}
	return obs
}

// windowKind names the window of a rateLimitType or of a key of unifiedWindows;
// ok is false when it is not a plan window (or not said).
func windowKind(t string) (kind, label string, ok bool) {
	switch t = strings.ToLower(t); t {
	case "", "overage":
		return "", "", false
	case "five_hour":
		return protocol.LimitSession, "", true
	case "seven_day":
		return protocol.LimitWeekly, "", true
	case "seven_day_opus":
		return protocol.LimitWeeklyModel, "Opus", true
	case "seven_day_sonnet":
		return protocol.LimitWeeklyModel, "Sonnet", true
	}
	return protocol.LimitOther, limits.Label(strings.ReplaceAll(t, "_", " ")), true
}

// unifiedWindows reads rate_limit_info.unifiedWindows: every window of the plan
// with its utilization, a fraction (0.24 is 24 percent, above 1 is over the
// limit). It is the only place with a number while the status is "allowed".
// Claude Code sends it but does not document it, so anything odd is left out.
func unifiedWindows(raw json.RawMessage, now time.Time) []limits.Window {
	var in map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []limits.Window
	for _, k := range slices.Sorted(maps.Keys(in)) {
		var v struct {
			Utilization json.RawMessage `json:"utilization"`
			ResetsAt    json.RawMessage `json:"resetsAt"`
		}
		kind, label, ok := windowKind(k)
		if !ok || json.Unmarshal(in[k], &v) != nil {
			continue
		}
		p := percentOf(v.Utilization)
		if p == nil {
			continue
		}
		*p = math.Min(math.Round(*p*1000)/10, 100)
		w := limits.Window{Kind: kind, Label: label, Percent: p, Seen: now.Unix()}
		if t := parseResetAt(v.ResetsAt); !t.IsZero() {
			w.ResetsAt = t.Unix()
		}
		out = append(out, w)
	}
	return out
}

func usageReportObs(raw json.RawMessage, now time.Time) limits.Snapshot {
	var rep struct {
		RateLimits struct {
			Limits []struct {
				Kind     string          `json:"kind"`
				Percent  json.RawMessage `json:"percent"`
				ResetsAt json.RawMessage `json:"resets_at"`
				Severity string          `json:"severity"`
				Scope    struct {
					Model struct {
						Display string `json:"display_name"`
					} `json:"model"`
				} `json:"scope"`
			} `json:"limits"`
			Extra *struct {
				Enabled bool            `json:"is_enabled"`
				Monthly json.RawMessage `json:"monthly_limit"`
				Used    json.RawMessage `json:"used_credits"`
				Cur     string          `json:"currency"`
			} `json:"extra_usage"`
		} `json:"rate_limits"`
	}
	var obs limits.Snapshot
	// the report may be the rate_limits object itself
	if json.Unmarshal(raw, &rep) != nil {
		return obs
	}
	for _, l := range rep.RateLimits.Limits {
		kind, label := "", ""
		switch k := strings.ToLower(l.Kind); k {
		case "session":
			kind = protocol.LimitSession
		case "weekly_all", "weekly":
			kind = protocol.LimitWeekly
		case "weekly_scoped":
			kind, label = protocol.LimitWeeklyModel, limits.Label(l.Scope.Model.Display)
		case "":
			continue
		default:
			kind, label = protocol.LimitOther, limits.Label(strings.ReplaceAll(k, "_", " "))
		}
		w := limits.Window{Kind: kind, Label: label, Percent: percentOf(l.Percent), Status: statusOf(l.Severity), Seen: now.Unix()}
		if w.Percent != nil && *w.Percent > 100 {
			*w.Percent = 100
		}
		if t := parseResetAt(l.ResetsAt); !t.IsZero() {
			w.ResetsAt = t.Unix()
		}
		obs.Windows = append(obs.Windows, w)
	}
	if e := rep.RateLimits.Extra; e != nil && e.Enabled {
		// is_enabled says the credits may pay, not that they are paying now
		x := &limits.Extra{Currency: strings.ToUpper(limits.Label(e.Cur)), Seen: now.Unix()}
		x.UsedCents, x.LimitCents = centsOf(e.Used), centsOf(e.Monthly)
		obs.Extra = x
	}
	return obs
}

func centsOf(raw json.RawMessage) *int64 {
	var v float64
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil || math.IsNaN(v) || v < 0 || v > 1e12 {
		return nil
	}
	n := int64(math.Round(v))
	return &n
}
