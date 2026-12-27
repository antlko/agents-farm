package actions

import (
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/texts"
)

func TestRegistryEntriesAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range All {
		if a.ID == "" || seen[a.ID] || !pipeline.SkillNamePattern.MatchString(a.ID) {
			t.Errorf("id %q is empty, repeated or not a url-safe word", a.ID)
		}
		seen[a.ID] = true
		if a.Prompt != texts.Default("function-"+a.ID) {
			t.Errorf("%s: the text is the shared text of the function", a.ID)
		}
		if a.Title == "" || a.Description == "" || a.Button == "" || a.StepName == "" || strings.TrimSpace(a.Prompt) == "" {
			t.Errorf("%s misses a text: %+v", a.ID, a)
		}
		for _, k := range a.Kinds {
			if !slices.Contains(protocol.ProposalKinds, k) || k == protocol.ProposalFact {
				t.Errorf("%s: kind %q is not one a function may suggest", a.ID, k)
			}
		}
		if m := a.Model["claude"]; m != "" && !pipeline.ModelPattern.MatchString(m) {
			t.Errorf("%s: model %q", a.ID, m)
		}
	}
	for _, id := range []string{"setup", "analyse"} {
		if !seen[id] {
			t.Errorf("%s is missing", id)
		}
	}
}

func TestSetupMayMakeEveryKindAndAnalyseOnlyReports(t *testing.T) {
	text, kinds, ok := Lookup("setup")
	if !ok || !strings.Contains(text, "Prepare this project for coding agents.") || !strings.Contains(text, "/farm/out/proposals.json") {
		t.Fatalf("setup: %v %q", ok, text)
	}
	want := []string{"rules", "repo_rules", "skill", "agent", "setup_script"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("kinds %v", kinds)
	}
	kinds[0] = "changed" // a copy: the registry is not changed through it
	if _, k2, _ := Lookup("setup"); k2[0] != "rules" {
		t.Fatal("Lookup returns the registry's own slice")
	}
	text, kinds, ok = Lookup("analyse")
	if !ok || len(kinds) != 0 || !strings.Contains(text, "at most 7 findings") {
		t.Fatalf("analyse: %v %v %q", ok, kinds, text)
	}
	if _, _, ok := Lookup("nope"); ok {
		t.Fatal("unknown id")
	}
}

func TestSpecAndDescription(t *testing.T) {
	a, _ := Find("setup")
	s := a.Spec("claude", "claude-sonnet-5-6", "medium")
	if len(s.Steps) != 1 || s.Steps[0].ID != StepKey || s.Steps[0].Type != pipeline.TypeAgent || s.Steps[0].Name != "Study the project" ||
		s.Steps[0].Profile != "claude" || s.Steps[0].Model != "claude-sonnet-5-6" || s.Steps[0].Blocking == nil {
		t.Fatalf("spec %+v", s.Steps)
	}
	if got := a.Describe("  "); got != a.Description {
		t.Fatalf("no notes: %q", got)
	}
	if got := a.Describe("Look at db/"); got != a.Description+"\n\nLook at db/" {
		t.Fatalf("notes: %q", got)
	}
	if m, e := a.DefaultModel("claude"); m != "claude-sonnet-5-6" || e != "medium" {
		t.Fatalf("claude default %q %q", m, e)
	}
	if m, e := a.DefaultModel("codex"); m != "gpt-6.2-sol" || e != "medium" {
		t.Fatalf("codex default %q %q", m, e)
	}
	if m, e := a.DefaultModel("script"); m != "" || e != "" {
		t.Fatalf("a program without models: %q %q", m, e)
	}
	if m, e := (Action{Effort: "max"}).DefaultModel("claude"); m != "claude-sonnet-5-6" || e != "medium" {
		t.Fatalf("a function without a model runs on the farm's default: %q %q", m, e)
	}
}
