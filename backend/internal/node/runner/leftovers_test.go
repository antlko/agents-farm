package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

// ---- 7.5 rule 1: the agent key of a container that outlived a restart ----------

// The container was started with an agent key that has been replaced on the
// worker since (the worker's stored key is not the one the container prints).
func TestRotatedAgentKeyIsMaskedAfterARestart(t *testing.T) {
	for name, tc := range map[string]struct {
		h   harness.Harness
		env string
	}{
		"claude api key":    {harness.Claude{}, `["PATH=/bin","ANTHROPIC_API_KEY=OLDANTHROPICKEY111"]`},
		"claude oauth":      {harness.Claude{}, `["CLAUDE_CODE_OAUTH_TOKEN=OLDANTHROPICKEY111"]`},
		"codex api key":     {harness.Codex{}, `["CODEX_API_KEY=OLDANTHROPICKEY111"]`},
		"codex openai key":  {harness.Codex{}, `["OPENAI_API_KEY=OLDANTHROPICKEY111"]`},
		"with step secrets": {harness.Claude{}, `["SECRET_0=OLDSTEPSECRET22","ANTHROPIC_API_KEY=OLDANTHROPICKEY111"]`},
	} {
		for _, withSecrets := range []bool{false, true} {
			t.Run(name+map[bool]string{false: ", no secrets", true: ", with secrets"}[withSecrets], func(t *testing.T) {
				c := leakCase{typ: "plan", h: tc.h, env: tc.env, exit: 0,
					out: "the key is OLDANTHROPICKEY111 and OLDSTEPSECRET22\n"}
				if withSecrets {
					c.secrets = []string{"NEWSTEPSECRET33"}
				}
				log, res := c.play(t)
				for _, leak := range []string{"OLDANTHROPICKEY111"} {
					if strings.Contains(log, leak) {
						t.Errorf("%s is readable in the log: %s", leak, log)
					}
					if b := msg(res); strings.Contains(b, leak) {
						t.Errorf("%s is readable in the message: %s", leak, b)
					}
				}
				if withSecrets && strings.Contains(log, "OLDSTEPSECRET22") && strings.Contains(tc.env, "SECRET_0") {
					t.Errorf("the old value of a step secret is hidden too: %s", log)
				}
			})
		}
	}
}

func TestContainerCredentialsAreAddedAndNeverReplaceTheLocalOne(t *testing.T) {
	e := newEnv(t)
	ef := filepath.Join(t.TempDir(), "env.json")
	os.WriteFile(ef, []byte(`["ANTHROPIC_API_KEY=OLDANTHROPICKEY111","HOME=/farm/home"]`), 0o600)
	bin := filepath.Join(t.TempDir(), "docker")
	os.WriteFile(bin, []byte("#!/bin/sh\ncat '"+ef+"'\n"), 0o755)
	e.r.Docker = &container.Docker{Bin: bin}
	s := unitStep(t, e, "plan", nil)
	s.h = harness.Claude{}
	s.cred = config.Credential{Kind: config.KindAPIKey, Value: "sk-ant-LOCALNEWKEY9999"}
	s.updateMasker()
	if f := s.secretsFromContainer(context.Background(), "cid"); f != nil {
		t.Fatalf("%+v", f)
	}
	for _, v := range []string{"OLDANTHROPICKEY111", "sk-ant-LOCALNEWKEY9999"} {
		if got := s.log.Mask("x " + v); got != "x ***" {
			t.Errorf("%s: %q", v, got)
		}
	}
	if s.cred.Value != "sk-ant-LOCALNEWKEY9999" {
		t.Error("the stored credential of the step is never replaced")
	}
	if got := s.log.Mask("home /farm/home"); got != "home /farm/home" {
		t.Errorf("other variables are not secret: %q", got)
	}
}

func TestAStepWithNoSecretsAndNoAgentReadsNothingFromTheContainer(t *testing.T) {
	e := newEnv(t)
	e.r.Docker = &container.Docker{Bin: filepath.Join(t.TempDir(), "missing-docker")} // any call would fail and wait
	s := unitStep(t, e, "check", func(a *protocol.Assignment) { a.Run = "true" })
	s.h = nil
	done := make(chan *finish, 1)
	go func() { done <- s.secretsFromContainer(context.Background(), "cid") }()
	select {
	case f := <-done:
		if f != nil {
			t.Fatalf("%+v", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it asked Docker for nothing")
	}
}

// ---- 7.5 rule 2: the Codex subscription login -------------------------------------

func TestCodexAuthStringsAreTheLongValues(t *testing.T) {
	got := codexAuthStrings([]byte(`{"OPENAI_API_KEY":null,"tokens":{"id_token":"eyJhbGciOiJSUzI1NiJ9.AAAA.BBBB","access_token":"ACCESS-TOKEN-0123456789","refresh_token":"short","list":["LONG-VALUE-IN-A-LIST-123","x"]},"n":12345678901234567890123}`))
	want := []string{"ACCESS-TOKEN-0123456789", "LONG-VALUE-IN-A-LIST-123", "eyJhbGciOiJSUzI1NiJ9.AAAA.BBBB"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q, want %q", got, want)
	}
	if codexAuthStrings([]byte("not json")) != nil {
		t.Error("an unreadable file gives nothing")
	}
}

func codexStep(t *testing.T, e *env, typ string) *Step {
	s := unitStep(t, e, typ, nil)
	s.cred = config.Credential{Kind: config.KindCodexAuth}
	return s
}

func TestCodexTokensAreHiddenFromTheStartAndWhenTheyAreRefreshed(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(e.paths.CodexHomeDir(), 0o700)
	writeFile(t, filepath.Join(e.paths.CodexHomeDir(), "auth.json"), `{"tokens":{"access_token":"STORED-ACCESS-TOKEN-0001"}}`)
	s := codexStep(t, e, "reviewer")
	if !s.refreshCodexTokens() { // at start: the stored login, the step has no copy yet
		t.Fatal("the stored login is read")
	}
	s.updateMasker()
	if got := s.log.Mask("t STORED-ACCESS-TOKEN-0001"); got != "t ***" {
		t.Errorf("at start: %q", got)
	}
	// Codex refreshes the tokens inside the container
	writeFile(t, filepath.Join(s.dir, "codex-home", "auth.json"), `{"tokens":{"access_token":"REFRESHED-ACCESS-TOKEN-02"}}`)
	writeFile(t, filepath.Join(s.dir, "out", "review.json"), `{"verdict":"changes","remarks":"I saw REFRESHED-ACCESS-TOKEN-02 and STORED-ACCESS-TOKEN-0001 in the output"}`)
	f := s.classify(context.Background(), container.State{ExitCode: 0}, nil)
	if f.res.Review == nil || strings.Contains(f.res.Review.Remarks, "TOKEN") {
		t.Fatalf("the final texts are masked with the tokens read again: %+v", f.res.Review)
	}
	if got := s.log.Mask("old STORED-ACCESS-TOKEN-0001"); got != "old ***" {
		t.Errorf("a token that was replaced stays hidden: %q", got)
	}
	// a step that is not a Codex login reads nothing
	other := unitStep(t, e, "reviewer", nil)
	if other.refreshCodexTokens() {
		t.Error("only a Codex login has tokens")
	}
}

func TestCodexLoginLinkIsNotFollowed(t *testing.T) {
	e := newEnv(t)
	s := codexStep(t, e, "reviewer")
	os.MkdirAll(filepath.Join(s.dir, "codex-home"), 0o700)
	hostFile := filepath.Join(t.TempDir(), "x.json")
	writeFile(t, hostFile, `{"a":"HOST-FILE-VALUE-0123456789"}`)
	os.Symlink(hostFile, filepath.Join(s.dir, "codex-home", "auth.json"))
	if s.refreshCodexTokens() {
		t.Error("an auth.json that is a link is not read")
	}
}

// After a restart the tokens are hidden before the log of the container is replayed.
func TestResumedCodexStepHidesTheLoginTokensInTheReplayedLog(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(e.paths.CodexHomeDir(), 0o700)
	writeFile(t, filepath.Join(e.paths.CodexHomeDir(), "auth.json"), `{"tokens":{"refresh_token":"RT-REFRESH-0123456789-ABCDEF"}}`)
	if err := config.SaveCredential(e.paths, "codex", config.Credential{Kind: config.KindCodexAuth}); err != nil {
		t.Fatal(err)
	}
	e.cfg.Profiles["demo"] = config.Profile{Harness: protocol.HarnessCodex}
	e.r.Docker = logDocker(t, "{\"type\":\"turn.started\"}\nthe refresh token is RT-REFRESH-0123456789-ABCDEF\n")
	e.r.ReviveDelay = 10 * time.Millisecond
	s := resumeWith(t, e, e.assign(1, "plan"))
	if _, err := e.fake.WaitResult(1, 1, 30*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, e.fake.Log(1, 1))
	}
	<-s.Done()
	if log := e.fake.Log(1, 1); strings.Contains(log, "RT-REFRESH") || !strings.Contains(log, "the refresh token is ***") {
		t.Errorf("log:\n%s", log)
	}
}
