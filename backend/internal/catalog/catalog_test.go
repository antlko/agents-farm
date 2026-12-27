package catalog_test

import (
	"regexp"
	"testing"

	"agent-farm/internal/catalog"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

func TestCatalogContents(t *testing.T) {
	all := catalog.All()
	if len(all) != 17 {
		t.Fatalf("spec 4.5 lists 11 Claude and 6 Codex models, got %d", len(all))
	}
	idRe := regexp.MustCompile(`^(claude-(opus|sonnet|haiku|fable)-\d+(-\d+)?|gpt-[0-9.]+-[a-z]+)$`)
	seen := map[string]bool{}
	var claudeCurrent, codex int
	for _, m := range all {
		if !idRe.MatchString(m.ID) || seen[m.ID] || m.Label == "" || m.DefaultEffort == "" {
			t.Errorf("bad entry %+v", m)
		}
		seen[m.ID] = true
		if !pipeline.ModelPattern.MatchString(m.ID) {
			t.Errorf("%s is refused by the pipeline parser", m.ID)
		}
		if len(m.Efforts) != 5 || m.Efforts[0] != "low" || m.Efforts[4] != "max" {
			t.Errorf("%s efforts %v", m.ID, m.Efforts)
		}
		for _, e := range m.Efforts {
			found := false
			for _, p := range pipeline.Efforts {
				found = found || p == e
			}
			if !found {
				t.Errorf("effort %q of %s is refused by the pipeline parser", e, m.ID)
			}
		}
		if !catalog.ValidEffort(m.ID, m.DefaultEffort) {
			t.Errorf("%s: default effort %q is not valid", m.ID, m.DefaultEffort)
		}
		if m.Harness == protocol.HarnessClaude && !m.Older {
			claudeCurrent++
		}
		if m.Harness == protocol.HarnessCodex {
			codex++
			if m.Older {
				t.Errorf("no older Codex models are offered")
			}
		}
	}
	if claudeCurrent != 4 || codex != 6 {
		t.Errorf("current Claude %d, Codex %d", claudeCurrent, codex)
	}
	for _, e := range []string{"ultra", "persistent", "ultracode"} {
		if catalog.ValidEffort("claude-opus-5-6", e) {
			t.Errorf("%s must not be offered", e)
		}
	}
	// the order the picker shows: current first
	if all[0].ID != "claude-opus-5-6" || all[3].ID != "claude-fable-5-2" || all[11].ID != "gpt-6.3-astra" {
		t.Errorf("order: %s %s %s", all[0].ID, all[3].ID, all[11].ID)
	}
	// All returns a copy
	all[0].Efforts[0] = "changed"
	if catalog.All()[0].Efforts[0] != "low" {
		t.Error("All must return a copy")
	}
}

func TestDefaultsFromResearch(t *testing.T) {
	for id, want := range map[string]string{
		"claude-opus-5-6": "medium", "claude-haiku-5-5": "medium", "claude-opus-4-7": "xhigh", "claude-opus-5": "high",
		"claude-sonnet-5": "high", "gpt-6.3-astra": "low", "gpt-6-luna": "medium", "gpt-6.1-terra": "low",
	} {
		if got := catalog.DefaultEffort(id); got != want {
			t.Errorf("%s default %q, want %q", id, got, want)
		}
	}
}

func TestDefault(t *testing.T) {
	for harness, want := range map[string][2]string{"claude": {"claude-sonnet-5-6", "medium"}, "codex": {"gpt-6.2-sol", "medium"}, "script": {"", ""}, "": {"", ""}} {
		m, e := catalog.Default(harness)
		if m != want[0] || e != want[1] {
			t.Errorf("Default(%q) = %q %q", harness, m, e)
		}
		if m != "" {
			if f, ok := catalog.Find(m); !ok || f.ID != m || f.Harness != harness || f.Older || !catalog.ValidEffort(m, e) {
				t.Errorf("%s: the default must be a current exact ID with a valid effort", harness)
			}
		}
	}
}

func TestAliasesAndHarness(t *testing.T) {
	for alias, target := range map[string]string{"opus": "claude-opus-5-6", "sonnet": "claude-sonnet-5-6", "haiku": "claude-haiku-5-5", "fable": "claude-fable-5-2", "opus[1m]": "claude-opus-5-6"} {
		m, ok := catalog.Find(alias)
		if !ok || m.ID != target || !catalog.IsAlias(alias) {
			t.Errorf("%s: %+v %v", alias, m, ok)
		}
		if catalog.HarnessOf(alias) != "claude" {
			t.Errorf("%s harness", alias)
		}
	}
	if catalog.IsAlias("claude-opus-5-6") || catalog.IsAlias("opusx") || catalog.IsAlias("") {
		t.Error("not aliases")
	}
	for id, want := range map[string]string{
		"claude-opus-5-6": "claude", "gpt-6.2-sol": "codex", "claude-opus-9": "claude", "gpt-9": "codex", "o3": "codex",
		"llama": "", "": "", "anthropic/claude:v1": "",
	} {
		if got := catalog.HarnessOf(id); got != want {
			t.Errorf("HarnessOf(%q) = %q, want %q", id, got, want)
		}
	}
	if _, ok := catalog.Find("claude-opus-9"); ok {
		t.Error("an unknown ID is not found")
	}
	if got := catalog.Label("opus"); got != "Opus, newest (Opus 5.6 today)" {
		t.Errorf("alias label %q", got)
	}
	if catalog.Label("claude-sonnet-5-6") != "Sonnet 5.6" || catalog.Label("my-model") != "my-model" {
		t.Error("labels")
	}
	if len(catalog.EffortsFor("my-model")) != 5 || len(catalog.EffortsFor("")) != 5 || !catalog.ValidEffort("anything", "max") || catalog.ValidEffort("claude-opus-5-6", "huge") || !catalog.ValidEffort("x", "") {
		t.Error("efforts for unknown models")
	}
}
