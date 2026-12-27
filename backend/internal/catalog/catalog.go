// Package catalog is the list of models the dashboard offers, with the effort
// levels each one accepts (spec round 2, section 4.5). It is one Go file on
// purpose: a farm release bumps it together with the CLI versions in
// runner.Dockerfile. Between releases the dashboard's "Other model" accepts any
// ID. There is no automatic refresh: listing models officially needs an API
// key, and subscription tokens are not documented for it.
//
// Research with sources: docs/research/round2-models-agents.md.
package catalog

import (
	"strings"

	"agent-farm/internal/protocol"
)

// Model is one model of the catalogue.
type Model struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`   // "Opus 5.6"
	Harness       string   `json:"harness"` // "claude" or "codex"
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"default_effort"`
	Older         bool     `json:"older"` // shown under "Older" in the picker
}

// Alias is a short model name that Claude Code resolves to the newest model of
// a family. It stays valid everywhere; the dashboard offers it only when the
// current value already is one.
type Alias struct {
	Name   string // "opus"
	Target string // "claude-opus-5-6"
	Label  string // "Opus, newest"
}

// Efforts are the levels offered for every model of the catalogue. `ultra`,
// `persistent` and `ultracode` are not offered: they start extra agents or
// workflows and can use up a subscription.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

func mk(id, label, harness, def string, older bool) Model {
	return Model{ID: id, Label: label, Harness: harness, Efforts: append([]string{}, Efforts...), DefaultEffort: def, Older: older}
}

var models = []Model{
	mk("claude-opus-5-6", "Opus 5.6", protocol.HarnessClaude, "medium", false),
	mk("claude-sonnet-5-6", "Sonnet 5.6", protocol.HarnessClaude, "medium", false),
	mk("claude-haiku-5-5", "Haiku 5.5", protocol.HarnessClaude, "medium", false),
	mk("claude-fable-5-2", "Fable 5.2", protocol.HarnessClaude, "medium", false),
	mk("claude-opus-5-5", "Opus 5.5", protocol.HarnessClaude, "medium", true),
	mk("claude-opus-5", "Opus 5", protocol.HarnessClaude, "high", true),
	mk("claude-opus-4-8", "Opus 4.8", protocol.HarnessClaude, "high", true),
	mk("claude-opus-4-7", "Opus 4.7", protocol.HarnessClaude, "xhigh", true),
	mk("claude-sonnet-5-5", "Sonnet 5.5", protocol.HarnessClaude, "medium", true),
	mk("claude-sonnet-5", "Sonnet 5", protocol.HarnessClaude, "high", true),
	mk("claude-fable-5-1", "Fable 5.1", protocol.HarnessClaude, "high", true),
	mk("gpt-6.3-astra", "GPT-6.3 Astra", protocol.HarnessCodex, "low", false),
	mk("gpt-6.2-sol", "GPT-6.2 Sol", protocol.HarnessCodex, "low", false),
	mk("gpt-6.2-astra", "GPT-6.2 Astra", protocol.HarnessCodex, "low", false),
	mk("gpt-6.1-sol", "GPT-6.1 Sol", protocol.HarnessCodex, "low", false),
	mk("gpt-6.1-terra", "GPT-6.1 Terra", protocol.HarnessCodex, "low", false),
	mk("gpt-6-luna", "GPT-6 Luna", protocol.HarnessCodex, "medium", false),
}

var aliases = []Alias{
	{"opus", "claude-opus-5-6", "Opus, newest"},
	{"sonnet", "claude-sonnet-5-6", "Sonnet, newest"},
	{"haiku", "claude-haiku-5-5", "Haiku, newest"},
	{"fable", "claude-fable-5-2", "Fable, newest"},
}

func copyModel(m Model) Model {
	m.Efforts = append([]string{}, m.Efforts...)
	return m
}

// All returns the models in display order: the current Claude models, the
// older ones, then Codex. The result is a copy.
func All() []Model {
	out := make([]Model, len(models))
	for i, m := range models {
		out[i] = copyModel(m)
	}
	return out
}

// Aliases returns the short names Claude Code accepts.
func Aliases() []Alias { return append([]Alias{}, aliases...) }

// ResolveAlias returns the model ID an alias stands for (`opus` gives
// `claude-opus-5-6`; the suffix of `opus[1m]` is dropped). Any other value is
// returned as given, and ok is false.
func ResolveAlias(id string) (target string, ok bool) {
	base := id
	if i := strings.IndexByte(base, '['); i > 0 {
		base = base[:i]
	}
	for _, a := range aliases {
		if a.Name == base {
			return a.Target, true
		}
	}
	return id, false
}

// IsAlias reports whether id is an alias such as `opus` or `opus[1m]`.
func IsAlias(id string) bool {
	_, ok := ResolveAlias(id)
	return ok
}

// Find returns the catalogue entry for id; an alias resolves to the entry it
// points to. ok is false for any other text.
func Find(id string) (Model, bool) {
	if t, ok := ResolveAlias(id); ok {
		id = t
	}
	for _, m := range models {
		if m.ID == id {
			return copyModel(m), true
		}
	}
	return Model{}, false
}

// HarnessOf returns "claude" or "codex" for a known model or alias, and by
// prefix for an ID that is not in the list (`claude-...`, `gpt-...`, `o3...`,
// `codex-...`). It returns "" when it cannot tell.
func HarnessOf(id string) string {
	if m, ok := Find(id); ok {
		return m.Harness
	}
	switch {
	case strings.HasPrefix(id, "claude-"):
		return protocol.HarnessClaude
	case strings.HasPrefix(id, "gpt-"), strings.HasPrefix(id, "codex-"), strings.HasPrefix(id, "o1"), strings.HasPrefix(id, "o3"), strings.HasPrefix(id, "o4"):
		return protocol.HarnessCodex
	}
	return ""
}

// EffortsFor returns the levels valid for a model. For text the catalogue does
// not know (and for an empty model, the worker's default) it returns all
// levels, because the worker clamps an unsupported one itself.
func EffortsFor(id string) []string {
	if m, ok := Find(id); ok {
		return m.Efforts
	}
	return append([]string{}, Efforts...)
}

// ValidEffort reports whether effort is "" (the default) or valid for model.
func ValidEffort(model, effort string) bool {
	if effort == "" {
		return true
	}
	for _, e := range EffortsFor(model) {
		if e == effort {
			return true
		}
	}
	return false
}

// DefaultEffort returns the effort a model uses when none is set ("" for a
// model the catalogue does not know).
func DefaultEffort(id string) string {
	if m, ok := Find(id); ok {
		return m.DefaultEffort
	}
	return ""
}

// Default returns the model and effort used for a program when nothing else
// names one (an agent the user added without a model, a project function). It
// is ("", "") for a program without models.
func Default(harness string) (model, effort string) {
	switch harness {
	case protocol.HarnessClaude:
		return "claude-sonnet-5-6", "medium"
	case protocol.HarnessCodex:
		return "gpt-6.2-sol", "medium"
	}
	return "", ""
}

// Label returns the display name of a model ("Opus 5.6"). An alias is written
// as its family and the version it stands for ("Opus, newest (Opus 5.6 today)");
// unknown text is returned as it is.
func Label(id string) string {
	if t, ok := ResolveAlias(id); ok {
		var a Alias
		for _, x := range aliases {
			if strings.HasPrefix(id, x.Name) {
				a = x
			}
		}
		m, _ := Find(t)
		return a.Label + " (" + m.Label + " today)"
	}
	if m, ok := Find(id); ok {
		return m.Label
	}
	return id
}
