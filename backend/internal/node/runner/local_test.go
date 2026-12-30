package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

func localStep(t *testing.T, h harness.Harness, name, key string) *Step {
	t.Helper()
	e := newEnv(t)
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Profile, a.Model, a.Effort = "local", "claude-opus-5-6", "high" })
	s.h, s.profile = h, config.Profile{Harness: name, Endpoint: "http://host.docker.internal:8791", Model: "qwen3-coder", Context: 65536}
	if key != "" {
		s.cred = config.Credential{Kind: config.KindAPIKey, Value: key}
	}
	return s
}

func TestLocalOpenCodeStepGetsItsConfigEnvAndImage(t *testing.T) {
	s := localStep(t, harness.OpenCode{}, "opencode", "localkey-123456")
	if err := s.writeInputs(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(s.dir, "home", ".config", "opencode", "opencode.json"))
	if err != nil || !strings.Contains(string(b), "http://host.docker.internal:8791/v1") || strings.Contains(string(b), "localkey-123456") {
		t.Fatalf("config (the key must not be in it): %v\n%s", err, b)
	}
	spec, err := s.buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Env[harness.LocalKeyEnv] != "localkey-123456" || len(spec.AddHosts) != 1 {
		t.Errorf("env %v hosts %v", spec.Env, spec.AddHosts)
	}
	if !strings.HasSuffix(spec.Image, "-opencode") {
		t.Errorf("image %s", spec.Image)
	}
	run, _ := os.ReadFile(filepath.Join(s.dir, "in", "run.sh"))
	if !strings.Contains(string(run), "'opencode' 'run' '--standalone'") || !strings.Contains(string(run), "'local/qwen3-coder'") || strings.Contains(string(run), "opus") {
		t.Errorf("run.sh: %s", run)
	}
}

func TestLocalClaudeStepUsesTheLocalEnvAndNoOtherKeys(t *testing.T) {
	s := localStep(t, harness.Claude{}, "claude", "")
	spec, err := s.buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Env["ANTHROPIC_BASE_URL"] != "http://host.docker.internal:8791" || spec.Env["ANTHROPIC_AUTH_TOKEN"] != harness.LocalPlaceholderKey || spec.Env["ANTHROPIC_API_KEY"] != "" {
		t.Errorf("env %v", spec.Env)
	}
	if strings.HasSuffix(spec.Image, "-opencode") {
		t.Error("only OpenCode steps use the OpenCode image")
	}
	if _, ok := spec.Env["CLAUDE_CODE_SIMPLE"]; ok {
		t.Error("simple mode must stay off")
	}
}

func TestLocalOutcomeCostsNothingAndNamesTheServer(t *testing.T) {
	s := localStep(t, harness.Claude{}, "claude", "")
	u := &protocol.Usage{InputTokens: 5, CostUSD: 1.5}
	if out := s.localOutcome(harness.Outcome{Kind: harness.OK, Usage: u}); out.Usage.CostUSD != 0 || u.CostUSD != 1.5 || out.Usage.InputTokens != 5 {
		t.Errorf("%+v", out.Usage)
	}
	si := s.localOutcome(harness.Outcome{Kind: harness.SignIn, Message: "Claude is not signed in."})
	if !strings.Contains(si.Message, "http://host.docker.internal:8791") || strings.Contains(si.Message, "Claude") {
		t.Errorf("%q", si.Message)
	}
	li := s.localOutcome(harness.Outcome{Kind: harness.Limit, Message: "Claude hit its usage limit."})
	if li.Kind != harness.Failed || strings.Contains(li.Message, "Claude") {
		t.Errorf("a local server has no usage limit: %+v", li)
	}
	f := s.localOutcome(harness.Outcome{Kind: harness.Failed, Message: "OpenCode failed: ECONNREFUSED"})
	if !strings.Contains(f.Message, "farm-node doctor") || !strings.Contains(f.Message, "http://host.docker.internal:8791") {
		t.Errorf("%q", f.Message)
	}
}

func TestLocalProfileNeedsNoKeyToStart(t *testing.T) {
	e := newEnv(t)
	e.cfg.Profiles["local"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8791", Model: "m1"}
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Profile = "local" })
	if f, ok := s.loadHarness(); !ok || f != nil {
		t.Fatalf("a local profile is ready without a key: %+v", f)
	}
	if s.profile.Model != "m1" || s.cred.Value != "" {
		t.Errorf("%+v %+v", s.profile, s.cred)
	}
	e.cfg.Profiles["local"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8791"}
	s = unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Profile = "local" })
	if f, ok := s.loadHarness(); ok || f == nil || f.res.Message == nil || !strings.Contains(*f.res.Message, "--local-model") {
		t.Fatalf("no model must fail with the fix: %+v", f)
	}
}

// The effort of the step reaches the program of a local profile; an unknown level is refused.
func TestALocalProfileTakesTheEffortOfTheStep(t *testing.T) {
	for _, h := range []string{"opencode", "claude", "codex"} {
		e := newEnv(t)
		e.cfg.Profiles["local"] = config.Profile{Harness: h, Endpoint: "http://host.docker.internal:8791", Model: "m1"}
		s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Profile, a.Effort = "local", "high" })
		if f, ok := s.loadHarness(); !ok || f != nil {
			t.Fatalf("%s: %+v", h, f)
		}
		cmd := strings.Join(s.h.Command(s.a, s.profile), " ")
		files := harness.LocalFiles(s.profile)
		got := map[string]bool{
			"opencode": strings.Contains(files[".config/opencode/opencode.json"], `"reasoningEffort": "high"`),
			"claude":   harness.LocalEnv(s.profile, "")["CLAUDE_CODE_EFFORT_LEVEL"] == "high" && !strings.Contains(cmd, "--effort"),
			"codex":    strings.Contains(cmd, `model_reasoning_effort="high"`),
		}
		if !got[h] {
			t.Errorf("%s: %s / %v", h, cmd, files)
		}
		if e.cfg.Profiles["local"].Effort != "" {
			t.Errorf("%s: the effort of one step must not stay in the worker's config", h)
		}
		s = unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Profile, a.Effort = "local", "extreme" })
		if f, ok := s.loadHarness(); ok || f == nil || f.res.Message == nil || !strings.Contains(*f.res.Message, "effort") {
			t.Errorf("%s: an unknown level must be refused: %+v", h, f)
		}
	}
}

func TestAConnectionFailureMarksTheLocalProfileUnreachable(t *testing.T) {
	s := localStep(t, harness.OpenCode{}, "opencode", "")
	s.a.Profile = "local"
	out := s.localOutcome(harness.Outcome{Kind: harness.Failed, Message: "OpenCode failed: The model server did not answer (ECONNREFUSED)"})
	if !s.r.State.Unreachable("local") || !strings.Contains(out.Message, "Is the server running") {
		t.Errorf("%q", out.Message)
	}
	s2 := localStep(t, harness.OpenCode{}, "opencode", "")
	s2.a.Profile = "local"
	out = s2.localOutcome(harness.Outcome{Kind: harness.Failed, Message: "OpenCode failed: context length exceeded"})
	if s2.r.State.Unreachable("local") || strings.Contains(out.Message, "Is the server running") || !strings.Contains(out.Message, "Local model:") {
		t.Errorf("only a connection error says so: %q", out.Message)
	}
}

func TestAutoModelIsResolvedBeforeTheStep(t *testing.T) {
	e := newEnv(t)
	e.cfg.Profiles["local"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8791", Model: config.LocalModelAuto}
	var probe doctor.Probe
	e.r.Probe = func(context.Context, string, config.Profile, string) doctor.Probe { return probe }
	mk := func() *Step {
		s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Profile = "local" })
		if f, ok := s.loadHarness(); !ok || f != nil {
			t.Fatalf("the profile loads with auto: %+v", f)
		}
		return s
	}
	probe = doctor.Probe{Ran: true, Reached: true, Status: 200, Models: []string{"qwen3-coder", "other"}}
	s := mk()
	if f := s.resolveAutoModel(context.Background()); f != nil || s.profile.Model != "qwen3-coder" {
		t.Fatalf("first listed model: %+v %q", f, s.profile.Model)
	}
	if cmd := s.h.Command(s.a, s.profile); !strings.Contains(strings.Join(cmd, " "), "qwen3-coder") {
		t.Errorf("the command must use the resolved model: %v", cmd)
	}
	// the server switched its model: the next step follows, nothing was stored
	probe.Models = []string{"llama3"}
	s = mk()
	if f := s.resolveAutoModel(context.Background()); f != nil || s.profile.Model != "llama3" {
		t.Fatalf("second step: %+v %q", f, s.profile.Model)
	}
	// the list could not be read: a clear failure, nothing is flagged
	probe.Models = nil
	s = mk()
	f := s.resolveAutoModel(context.Background())
	if f == nil || f.res.Message == nil || !strings.Contains(*f.res.Message, "no model loaded") || f.res.Outcome != protocol.OutcomeError {
		t.Fatalf("no model loaded must fail clearly: %+v", f)
	}
	if s.r.State.ModelMissing("local") {
		t.Error("an unreadable list says nothing about the model")
	}
	// the server lists nothing: the profile is flagged and the step is released, no attempt used
	probe = doctor.Probe{Ran: true, Reached: true, Status: 200, Listed: true}
	s = mk()
	f = s.resolveAutoModel(context.Background())
	if f == nil || f.res.Outcome != protocol.OutcomeReleased || f.res.ReasonCode == nil || *f.res.ReasonCode != protocol.ReasonModelMissing {
		t.Fatalf("nothing loaded must release: %+v", f)
	}
	if !s.r.State.ModelMissing("local") {
		t.Error("the profile must be flagged model_missing before the release")
	}
	// server down
	probe = doctor.Probe{Ran: true, Err: "connection refused"}
	s = mk()
	if f := s.resolveAutoModel(context.Background()); f == nil || f.res.Message == nil || !strings.Contains(*f.res.Message, "Cannot reach") {
		t.Fatalf("unreachable: %+v", f)
	}
	// a fixed model is left alone and the probe is not asked
	s.r.State.SetModelMissing("local", false)
	e.cfg.Profiles["local"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8791", Model: "m1"}
	s = mk()
	if f := s.resolveAutoModel(context.Background()); f != nil || s.profile.Model != "m1" {
		t.Fatalf("fixed model: %+v %q", f, s.profile.Model)
	}
	// a fixed model the daemon's probe found missing: released, not failed
	s.r.State.SetModelMissing("local", true)
	s = mk()
	if f := s.resolveAutoModel(context.Background()); f == nil || f.res.Outcome != protocol.OutcomeReleased {
		t.Fatalf("fixed model that is missing: %+v", f)
	}
}
