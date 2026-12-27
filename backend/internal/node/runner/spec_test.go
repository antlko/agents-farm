package runner

import (
	"strings"
	"testing"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

func specFor(t *testing.T, typ string) (string, map[string]string) {
	t.Helper()
	e := newEnv(t)
	a := e.assign(1, typ)
	a.Limits = protocol.Limits{CPUs: 3, MemoryMB: 6144}
	s := e.r.newStep(a)
	s.secretVals = map[string]string{"STRIPE_TEST_KEY": "sk_test_VALUE123456"}
	if runsAgent(a) {
		s.h = harness.Claude{}
		s.profile = config.Profile{Harness: "claude"}
		s.cred = config.Credential{Kind: config.KindAPIKey, Value: "sk-ant-SECRETKEY1234"}
	}
	spec, err := s.buildSpec("farm-net-x")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(spec.Argv(true), " "), spec.Env
}

func TestContainerFlagsFollowSpec(t *testing.T) {
	argv, _ := specFor(t, "agent")
	for _, want := range []string{"run --init -d", "--user ", "--cpus 3", "--memory 6144m", "--pids-limit 1024", "--cap-drop ALL",
		"--security-opt no-new-privileges", "--network farm-net-x", "--label farm.home=", "--label farm.step=1", "--label farm.attempt=1",
		":/workspace", ":/farm/in:ro", ":/farm/out", ":/farm/home"} {
		if !strings.Contains(argv, want) {
			t.Errorf("docker argv lacks %q:\n%s", want, argv)
		}
	}
	for _, never := range []string{"docker.sock", "node.key", "credentials", ".ssh", ".claude", ".codex"} {
		if strings.Contains(argv, never) {
			t.Errorf("docker argv must never mention %q:\n%s", never, argv)
		}
	}
}

func TestSecretValuesNeverOnTheCommandLine(t *testing.T) {
	argv, env := specFor(t, "agent")
	for _, v := range []string{"sk_test_VALUE123456", "sk-ant-SECRETKEY1234"} {
		if strings.Contains(argv, v) {
			t.Errorf("value %q is on the docker command line", v)
		}
	}
	if !strings.Contains(argv, "--env-file") || strings.Contains(argv, "-e STRIPE_TEST_KEY") || !strings.Contains(argv, "-e HOME=/farm/home") {
		t.Errorf("values must go through the env file, HOME on argv:\n%s", argv)
	}
	if env["STRIPE_TEST_KEY"] == "" || env["ANTHROPIC_API_KEY"] == "" {
		t.Error("values must be in the spec")
	}
}

func TestHarnessCredentialsOnlyReachAgentAndReviewer(t *testing.T) {
	for _, typ := range []string{"agent", "reviewer"} {
		if _, env := specFor(t, typ); env["ANTHROPIC_API_KEY"] == "" {
			t.Errorf("%s needs its credential", typ)
		}
	}
	_, env := specFor(t, "check")
	for k := range env {
		if strings.Contains(k, "ANTHROPIC") || strings.Contains(k, "CODEX") || strings.Contains(k, "OPENAI") || strings.Contains(k, "OAUTH") {
			t.Errorf("a check must not get the harness credential %s", k)
		}
	}
	if env["STRIPE_TEST_KEY"] == "" {
		t.Error("a check that names a secret still gets it")
	}
}

func TestReviewerWorkspaceIsReadOnly(t *testing.T) {
	argv, _ := specFor(t, "reviewer")
	if !strings.Contains(argv, "/repo:/workspace:ro") {
		t.Errorf("reviewer workspace must be read-only:\n%s", argv)
	}
	argv, _ = specFor(t, "agent")
	if strings.Contains(argv, "/repo:/workspace:ro") {
		t.Error("agent workspace must be writable")
	}
}
