package api

import "testing"

func TestProfileHarnessKnowsOpenCode(t *testing.T) {
	for in, want := range map[string]string{"claude": "claude", "codex": "codex", "opencode": "opencode", "local": "", "demo": ""} {
		if got := profileHarness(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
