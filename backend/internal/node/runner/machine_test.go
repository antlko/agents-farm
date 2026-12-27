package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

func machineStep(t *testing.T, e *env, harnessName string) *Step {
	t.Helper()
	e.cfg.Profiles = nil // the worker has no profile at all
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) {
		a.Profile, a.Model = "opencode", "ignored"
		a.Local = &protocol.AssignmentLocal{Endpoint: "http://192.168.1.20:11434", Model: "qwen3-30b", Context: 32768, Harness: harnessName}
	})
	return s
}

func TestMachineStepNeedsNoProfileOrSignIn(t *testing.T) {
	for _, h := range []string{"opencode", "claude", "codex", ""} {
		e := newEnv(t)
		s := machineStep(t, e, h)
		if f, ok := s.loadHarness(); !ok || f != nil {
			t.Fatalf("%q: %+v", h, f)
		}
		if s.profile.Model != "qwen3-30b" || s.profile.Endpoint != "http://192.168.1.20:11434" || s.profile.ContextTokens() != 32768 || s.cred.Value != "" {
			t.Errorf("%q: %+v", h, s.profile)
		}
		if !strings.Contains(logText(s), "Local model: qwen3-30b on http://192.168.1.20:11434") {
			t.Errorf("log: %s", logText(s))
		}
		if err := s.writeInputs(); err != nil {
			t.Fatal(err)
		}
		spec, err := s.buildSpec("net")
		if err != nil {
			t.Fatal(err)
		}
		switch s.profile.Harness {
		case "claude":
			if spec.Env["ANTHROPIC_BASE_URL"] != "http://192.168.1.20:11434" || spec.Env["ANTHROPIC_AUTH_TOKEN"] != harness.LocalPlaceholderKey || spec.Env["ANTHROPIC_MODEL"] != "qwen3-30b" {
				t.Errorf("claude env %v", spec.Env)
			}
		case "codex":
			if spec.Env[harness.LocalKeyEnv] != harness.LocalPlaceholderKey {
				t.Errorf("codex env %v", spec.Env)
			}
		case "opencode":
			b, err := os.ReadFile(filepath.Join(s.dir, "home", ".config", "opencode", "opencode.json"))
			if err != nil || !strings.Contains(string(b), "http://192.168.1.20:11434/v1") || !strings.Contains(string(b), "qwen3-30b") {
				t.Errorf("opencode config: %v %s", err, b)
			}
			if spec.Env[harness.LocalKeyEnv] != harness.LocalPlaceholderKey {
				t.Errorf("opencode env %v", spec.Env)
			}
		default:
			t.Errorf("harness %q", s.profile.Harness)
		}
	}
}

func TestMachineStepDoesNotFlagAProfileOfTheWorker(t *testing.T) {
	e := newEnv(t)
	s := machineStep(t, e, "opencode")
	if _, ok := s.loadHarness(); !ok {
		t.Fatal("load")
	}
	s.localOutcome(harness.Outcome{Kind: harness.Failed, Message: "OpenCode failed: The model server did not answer (ECONNREFUSED)"})
	if s.r.State.Unreachable("opencode") {
		t.Error("a machine step must not mark a worker profile unreachable")
	}
}

func TestMachineStepBuildsAMissingOpenCodeImage(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	body := "#!/bin/sh\necho \"$@\" >> '" + log + "'\ncase \"$1\" in\n image) echo 'Error: No such image' >&2; exit 1 ;;\n build) cat >/dev/null; echo 'step 1/3'; exit 0 ;;\n *) exit 0 ;;\nesac\n"
	p := filepath.Join(dir, "docker")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	e.r.Docker = &container.Docker{Bin: p}
	s := machineStep(t, e, "opencode")
	if _, ok := s.loadHarness(); !ok {
		t.Fatal("load")
	}
	if f := s.ensureOpenCodeImage(context.Background()); f != nil {
		t.Fatalf("build must pass: %+v", f)
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "build") || !strings.Contains(logText(s), "Preparing OpenCode for the first time") {
		t.Errorf("calls %s log %s", calls, logText(s))
	}
	// a failing build fails the step with the tail of the log
	fail := "#!/bin/sh\ncase \"$1\" in\n image) echo 'Error: No such image' >&2; exit 1 ;;\n build) cat >/dev/null; echo 'npm ERR boom'; exit 1 ;;\n *) exit 0 ;;\nesac\n"
	os.WriteFile(p, []byte(fail), 0o755)
	f := s.ensureOpenCodeImage(context.Background())
	if f == nil || f.res.Message == nil || !strings.Contains(*f.res.Message, "npm ERR boom") {
		t.Fatalf("failed build: %+v", f)
	}
}

// The server's model address is checked here too: a bad one fails the step, it is never run.
func TestMachineStepRefusesWhatTheServerSentThatIsNotPlain(t *testing.T) {
	for _, c := range []struct{ endpoint, model, harness string }{
		{"http://user:pw@host:8080", "m", "opencode"},
		{"ftp://host", "m", "opencode"},
		{"http://host:8080/?x=1", "m", "opencode"},
		{"http://host:8080", "bad name; rm", "opencode"},
		{"http://host:8080", "m", "script"},
		{"http://host:8080", "m", "nope"},
	} {
		e := newEnv(t)
		s := machineStep(t, e, c.harness)
		s.a.Local.Endpoint, s.a.Local.Model = c.endpoint, c.model
		f, ok := s.loadHarness()
		if ok || f == nil {
			t.Errorf("%+v was accepted", c)
		}
	}
}

// The effort the server names reaches the program of the step, each in its own way.
func TestMachineStepPassesItsEffortToEachProgram(t *testing.T) {
	for _, h := range []string{"opencode", "claude", "codex"} {
		e := newEnv(t)
		s := machineStep(t, e, h)
		s.a.Local.Effort = "high"
		if f, ok := s.loadHarness(); !ok || f != nil {
			t.Fatalf("%s: %+v", h, f)
		}
		if s.profile.Effort != "high" || !strings.Contains(logText(s), "Local model: qwen3-30b on http://192.168.1.20:11434, effort high") {
			t.Errorf("%s: %+v / %s", h, s.profile, logText(s))
		}
		if err := s.writeInputs(); err != nil {
			t.Fatal(err)
		}
		spec, err := s.buildSpec("net")
		if err != nil {
			t.Fatal(err)
		}
		run, _ := os.ReadFile(filepath.Join(s.dir, "in", "run.sh"))
		switch h {
		case "claude":
			if spec.Env["CLAUDE_CODE_EFFORT_LEVEL"] != "high" || spec.Env["CLAUDE_CODE_ALWAYS_ENABLE_EFFORT"] != "1" {
				t.Errorf("claude env %v", spec.Env)
			}
		case "codex":
			if !strings.Contains(string(run), `'model_reasoning_effort="high"'`) {
				t.Errorf("codex run.sh: %s", run)
			}
		case "opencode":
			b, _ := os.ReadFile(filepath.Join(s.dir, "home", ".config", "opencode", "opencode.json"))
			if !strings.Contains(string(b), `"reasoningEffort": "high"`) {
				t.Errorf("opencode config: %s", b)
			}
		}
	}
}

func TestMachineStepWithoutAnEffortSendsNone(t *testing.T) {
	for _, h := range []string{"opencode", "claude", "codex"} {
		e := newEnv(t)
		s := machineStep(t, e, h)
		if f, ok := s.loadHarness(); !ok || f != nil {
			t.Fatalf("%s: %+v", h, f)
		}
		if err := s.writeInputs(); err != nil {
			t.Fatal(err)
		}
		spec, err := s.buildSpec("net")
		if err != nil {
			t.Fatal(err)
		}
		run, _ := os.ReadFile(filepath.Join(s.dir, "in", "run.sh"))
		cfg, _ := os.ReadFile(filepath.Join(s.dir, "home", ".config", "opencode", "opencode.json"))
		settings, _ := os.ReadFile(filepath.Join(s.dir, "home", ".farm-local", "claude-settings.json"))
		all := string(run) + string(cfg) + string(settings) + strings.Join(mapKeys(spec.Env), " ")
		for _, w := range []string{"effort", "EFFORT", "reasoning"} {
			if strings.Contains(all, w) {
				t.Errorf("%s: %q in the step's files or environment", h, w)
			}
		}
		if strings.Contains(logText(s), "effort") {
			t.Errorf("%s: %s", h, logText(s))
		}
	}
}

func TestMachineStepRefusesAnEffortItDoesNotKnow(t *testing.T) {
	for _, bad := range []string{"extreme", "HIGH", "high\"; rm", "none"} {
		e := newEnv(t)
		s := machineStep(t, e, "codex")
		s.a.Local.Effort = bad
		if f, ok := s.loadHarness(); ok || f == nil || f.res.Message == nil || !strings.Contains(*f.res.Message, "effort") {
			t.Errorf("%q: %+v", bad, f)
		}
	}
}

func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
