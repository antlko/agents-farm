package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/state"
)

// A step that was stopped or taken away still saves the Codex login its agent
// refreshed: the old refresh token is spent.
func TestSilentEndSavesTheRefreshedCodexLogin(t *testing.T) {
	fresh := `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"id_token":"ID-NEW","access_token":"ACCESS-NEW","refresh_token":"REFRESH-NEW","account_id":"acct-1"},"last_refresh":"2026-02-01T00:00:00Z"}`
	s, stored := codexLoginStep(t, storedChatGPT, fresh)
	_ = s.r.State.PutStep(state.Step{StepID: s.a.StepID, Attempt: s.a.Attempt, Dir: s.dir})
	s.endSilently()
	if b, _ := os.ReadFile(stored); string(b) != fresh {
		t.Errorf("the refreshed login was lost: %s", b)
	}
	if _, err := os.Stat(s.dir); err == nil {
		t.Error("the step folder was not removed")
	}
}

// When the worker shuts down after the container has ended, the login is saved;
// while the container still runs it is left for the next start.
func TestInterruptedStepSavesTheLoginOnlyWhenTheContainerEnded(t *testing.T) {
	fresh := `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"id_token":"ID-NEW","access_token":"ACCESS-NEW","refresh_token":"REFRESH-NEW","account_id":"acct-1"},"last_refresh":"2026-02-01T00:00:00Z"}`
	for running, want := range map[bool]string{true: storedChatGPT, false: fresh} {
		s, stored := codexLoginStep(t, storedChatGPT, fresh)
		state := `{"Running":false,"ExitCode":0}`
		if running {
			state = `{"Running":true,"ExitCode":0}`
		}
		bin := filepath.Join(t.TempDir(), "docker")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho '"+state+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		s.r.Docker = &container.Docker{Bin: bin}
		_ = s.r.State.PutStep(stateStep(s))
		_ = s.r.State.SetContainer(s.a.StepID, s.a.Attempt, "cid", "net", 1)
		s.copyBackIfContainerEnded()
		if b, _ := os.ReadFile(stored); string(b) != want {
			t.Errorf("running=%v: stored login is %s", running, b)
		}
	}
}

func stateStep(s *Step) state.Step {
	return state.Step{StepID: s.a.StepID, Attempt: s.a.Attempt, TaskID: s.a.TaskID, Dir: s.dir}
}

// A failed step's folder stays for debugging, without the credential copy.
func TestFailedStepFolderKeepsNoCredentialCopy(t *testing.T) {
	s, _ := codexLoginStep(t, storedChatGPT, storedChatGPT)
	write := func(rel string) {
		writeFile(t, filepath.Join(s.dir, rel), "x")
	}
	write("home/.codex/auth.json")
	write("home/.codex/config.toml")
	write("in/run.sh")
	write("in/secrets.env")
	write("repo/main.go")
	write("out/report.md")
	s.r.cleanupStep(s.a.StepID, s.a.Attempt, s.dir, false)
	for _, gone := range []string{"codex-home", "home/.codex/auth.json", "in/secrets.env"} {
		if _, err := os.Stat(filepath.Join(s.dir, gone)); err == nil {
			t.Errorf("%s was kept", gone)
		}
	}
	for _, kept := range []string{"home/.codex/config.toml", "in/run.sh", "repo/main.go", "out/report.md"} {
		if _, err := os.Stat(filepath.Join(s.dir, kept)); err != nil {
			t.Errorf("%s was removed", kept)
		}
	}
}

const secretPatch = "diff --git a/cfg.go b/cfg.go\n--- a/cfg.go\n+++ b/cfg.go\n@@ -1 +1,2 @@\n x\n+const key = \"%s\"\n"

func TestPatchWithAStepSecretIsRefusedByName(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "agent", nil)
	s.secretVals = map[string]string{"STRIPE_KEY": "sk_live_ABCDEF123456", "TINY": "ab"}
	const value = "sk_live_ABCDEF123456"
	if why := s.patchSecretProblem([]byte(fmt.Sprintf(secretPatch, value))); !strings.Contains(why, "STRIPE_KEY") || strings.Contains(why, value) {
		t.Errorf("%q", why)
	}
	// the JSON-escaped form the masker knows (a quote in the value)
	s.secretVals = map[string]string{"QUOTED": `ab"cd"efgh`}
	if why := s.patchSecretProblem([]byte(fmt.Sprintf(secretPatch, `ab\"cd\"efgh`))); !strings.Contains(why, "QUOTED") {
		t.Errorf("an encoded form was not found: %q", why)
	}
	// a value below the masker's minimum is not looked for
	s.secretVals = map[string]string{"TINY": "ab"}
	if why := s.patchSecretProblem([]byte(fmt.Sprintf(secretPatch, "about"))); why != "" {
		t.Errorf("a two-letter secret made a false alarm: %q", why)
	}
	// a secret that is only in unchanged or removed lines is not new
	s.secretVals = map[string]string{"STRIPE_KEY": "sk_live_ABCDEF123456"}
	old := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,2 +1,2 @@\n sk_live_ABCDEF123456\n-sk_live_ABCDEF123456\n+other\n"
	if why := s.patchSecretProblem([]byte(old)); why != "" {
		t.Errorf("a secret that was already in the repository blocked the step: %q", why)
	}
}

func TestPatchWithTheRepositoryTokenIsRefused(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "agent", nil)
	s.gitCred = &gitx.Cred{Username: "x", Password: "ghp_TOKEN0123456789"}
	if why := s.patchSecretProblem([]byte(fmt.Sprintf(secretPatch, "ghp_TOKEN0123456789"))); !strings.Contains(why, "token") || strings.Contains(why, "ghp_") {
		t.Errorf("%q", why)
	}
}
