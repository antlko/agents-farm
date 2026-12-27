package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

// golden compares got with testdata/<name>; UPDATE_GOLDEN=1 rewrites the file.
func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("missing %s (UPDATE_GOLDEN=1 go test ./internal/node/runner -run <test> writes it): %v", p, err)
	}
	if string(want) != got {
		t.Errorf("%s differs.\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

func runShOf(t *testing.T, s *Step) string {
	t.Helper()
	if err := s.writeInputs(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(s.dir, "in", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A check without a prompt generates exactly the run.sh of round 1 (spec 7.2).
func TestRunShOfAScriptOnlyCheckIsUnchanged(t *testing.T) {
	e := newEnv(t)
	plain := unitStep(t, e, "check", func(a *protocol.Assignment) { a.Run = "make test" })
	golden(t, "run_check_script.golden", runShOf(t, plain))
	setup := unitStep(t, e, "check", func(a *protocol.Assignment) { a.Run = "make test"; a.SetupCommand = "npm ci" })
	golden(t, "run_check_script_setup.golden", runShOf(t, setup))
}

func claudeTester(t *testing.T, e *env, mod func(*protocol.Assignment)) *Step {
	t.Helper()
	s := unitStep(t, e, "check", func(a *protocol.Assignment) {
		a.Prompt, a.Profile = "Open the page and look.", "claude"
		if mod != nil {
			mod(a)
		}
	})
	s.h, s.profile = harness.Claude{}, config.Profile{Harness: protocol.HarnessClaude}
	s.cred = config.Credential{Kind: config.KindAPIKey, Value: "sk-ant-TESTKEY12345678"}
	return s
}

func TestRunShOfAScriptAndPromptCheckRunsTheScriptThenTheAgent(t *testing.T) {
	e := newEnv(t)
	both := claudeTester(t, e, func(a *protocol.Assignment) { a.Run = "./scripts/deploy-staging.sh"; a.SetupCommand = "npm ci" })
	got := runShOf(t, both)
	golden(t, "run_check_script_prompt.golden", got)
	// The properties the golden file must keep (they are the reasons for its shape).
	for _, want := range []string{
		"unset ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN; run_script /farm/in/check.sh", // the script has no agent credential
		">&3 2>&3 3>&- 4>&-",                           // the script writes to the pipe of script.log, never to a file it could truncate
		"exit 198",                                     // the script failed: the agent does not start
		"'{'*) printf ' %s\\n' \"$l\"",                 // a JSON line is never an event of the agent
		"exec 'claude' '-p'",                           // then the agent
		"/farm/out/script.exit",                        // the script's exit code
		"exec 3>\"$F\" 4>\"$F\"",                       // the script and the end line have their own open files
		"printf '\\n%s\\n' \"$M\" >&4 ) 2>/dev/null &", // the reader is told where the output ends; a full pipe cannot block run.sh
		"cat >> \"$S\" 2>/dev/null < \"$F\"",           // the reader has its own open file, not the script's (Node makes that one non-blocking)
		"wait $P 2>/dev/null; seen=$?",                 // the reader says whether it reached the end line
		"rm -f /farm/out/review.json\nexec 'claude'",   // only the tester writes the verdict
	} {
		if !strings.Contains(got, want) {
			t.Errorf("run.sh lacks %q", want)
		}
	}
	if strings.Contains(got, "<&3") {
		t.Error("the reader of the pipe must not share the script's open file")
	}
	if strings.Contains(got, "sed ") || strings.Contains(got, "env -u") {
		t.Error("run.sh must work with BusyBox: no sed -u and no env -u on a shell function")
	}
	if b, _ := os.ReadFile(filepath.Join(both.dir, "in", "check.sh")); string(b) != "./scripts/deploy-staging.sh\n" {
		t.Errorf("check.sh %q", b)
	}
	if _, err := os.Stat(filepath.Join(both.dir, "in", "setup.sh")); err != nil {
		t.Error("a tester runs the project's setup script first")
	}
}

func TestRunShOfAPromptOnlyCheckStartsTheAgentAtOnce(t *testing.T) {
	e := newEnv(t)
	s := claudeTester(t, e, nil)
	got := runShOf(t, s)
	golden(t, "run_check_prompt.golden", got)
	if strings.Contains(got, "script.log") || strings.Contains(got, "check.sh") {
		t.Errorf("no script, no script log:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "in", "check.sh")); err == nil {
		t.Error("no check.sh without a script")
	}
}

func TestACheckWithNeitherScriptNorPromptIsRefused(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "check", nil)
	if err := s.writeInputs(); err == nil || !strings.Contains(err.Error(), "has no script") {
		t.Fatalf("%v", err)
	}
}

// The credential of the agent reaches a check only when it has a prompt (spec 9.2).
func TestTesterGetsTheAgentCredentialButAScriptCheckDoesNot(t *testing.T) {
	e := newEnv(t)
	s := claudeTester(t, e, func(a *protocol.Assignment) { a.Run = "true" })
	spec, err := s.buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Env["ANTHROPIC_API_KEY"] != "sk-ant-TESTKEY12345678" {
		t.Errorf("the tester needs the agent credential: %v", spec.Env)
	}
	if spec.Mounts[0].ReadOnly {
		t.Error("a tester may build and run things in the workspace")
	}
	_, env := specFor(t, "check")
	if env["ANTHROPIC_API_KEY"] != "" {
		t.Error("a check without a prompt gets no credential")
	}
}

func TestProjectFunctionIsReadOnlyWithoutSetupAndPatch(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.ReadOnly, a.SetupCommand = true, "npm ci" })
	if err := s.writeInputs(); err != nil {
		t.Fatal(err)
	}
	spec, err := s.buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	if !spec.Mounts[0].ReadOnly || spec.Mounts[0].Container != protocol.ContainerWorkspace {
		t.Errorf("the workspace of a project function is read-only: %+v", spec.Mounts[0])
	}
	if _, err := os.Stat(filepath.Join(s.dir, "in", "setup.sh")); err == nil {
		t.Error("a project function runs no setup script")
	}
	if b, _ := os.ReadFile(filepath.Join(s.dir, "in", "run.sh")); strings.Contains(string(b), "setup") {
		t.Errorf("run.sh mentions setup:\n%s", b)
	}
	if collectsPatch(s.a) {
		t.Error("a project function collects no patch")
	}
	if !collectsPatch(protocol.Assignment{Step: protocol.AssignmentStep{Type: "agent"}}) {
		t.Error("an agent step still collects its patch")
	}
}

// ---- the browser image ---------------------------------------------------------

func TestOnlyAStepThatNeedsABrowserUsesTheBrowserImage(t *testing.T) {
	e := newEnv(t)
	e.r.Image = func() string { return "base:1" }
	e.r.BrowserImage = func() string { return "base:1-browser" }
	for needs, want := range map[string]string{"": "base:1", "browser": "base:1-browser"} {
		s := unitStep(t, e, "agent", func(a *protocol.Assignment) {
			if needs != "" {
				a.Needs = []string{"x", needs}
			}
		})
		spec, err := s.buildSpec("net")
		if err != nil {
			t.Fatal(err)
		}
		if spec.Image != want {
			t.Errorf("needs %q: image %q, want %q", needs, spec.Image, want)
		}
	}
	// without an explicit function the browser image is derived from the runner image
	e.r.BrowserImage = nil
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Needs = []string{"browser"} })
	if got, want := s.image(), container.BrowserTag("base:1"); got != want {
		t.Errorf("%q != %q", got, want)
	}
}

func TestAStepThatNeedsABrowserFailsClearlyWhenTheImageIsGone(t *testing.T) {
	e := newEnv(t)
	bin := filepath.Join(t.TempDir(), "docker")
	os.WriteFile(bin, []byte("#!/bin/sh\necho 'Error: No such image: x' >&2\nexit 1\n"), 0o755)
	e.r.Docker = &container.Docker{Bin: bin}
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Needs = []string{"browser"} })
	f := s.checkImage(context.Background())
	if f == nil || f.res.Outcome != protocol.OutcomeError || !strings.Contains(*f.res.Message, "farm-node setup --browser") {
		t.Fatalf("%+v", f)
	}
	plain := unitStep(t, e, "agent", nil)
	if plain.checkImage(context.Background()) != nil {
		t.Error("a step without the need is not checked")
	}
}
