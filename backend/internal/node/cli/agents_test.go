package cli

import (
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/nodetest"
)

// firstSetup runs an interactive first setup; answers start with the agents question.
func firstSetup(t *testing.T, answers ...string) *th {
	t.Helper()
	fake := nodetest.New()
	t.Cleanup(fake.Close)
	h := newTH(t)
	h.env.Docker = &container.Docker{Bin: localDocker(t, probeOK)}
	h.ask(answers...)
	if code := h.run("setup", "--server", fake.URL, "--token", "reg_good", "--runner-image", "my-small-image:1", "--no-service"); code != 0 {
		t.Fatalf("exit %d\n%s\n%s\ntty:\n%s", code, h.out, h.errb, h.tty.out.String())
	}
	return h
}

func names(t *testing.T, h *th) string { return strings.Join(profileNames(loadCfg(t, h)), ",") }

func TestSetupAsksForAgentsAndTheAddressOfOpenCode(t *testing.T) {
	// a typo in the agents and two addresses a container cannot use are asked again
	h := firstSetup(t, "claude codex", "Claude, Open Code", "nonsense", "http://localhost:11434", "http://host.docker.internal:11434/v1", "n", "n")
	if got := names(t, h); got != "claude,opencode" {
		t.Fatalf("profiles %s", got)
	}
	p := loadCfg(t, h).Profiles["opencode"]
	if p.Harness != "opencode" || p.Endpoint != "http://host.docker.internal:11434" || p.Model != "qwen3-coder" {
		t.Errorf("opencode profile: %+v", p)
	}
	tty := h.tty.out.String()
	for _, want := range []string{"Agents: claude, codex, opencode. Separate several with commas", "Agents for this worker [claude]: ",
		`Unknown agent "claude codex"`, "is not a model address", "use host.docker.internal"} {
		if !strings.Contains(tty, want) {
			t.Errorf("tty lacks %q:\n%s", want, tty)
		}
	}
	// codex is added later; the others stay
	if code := h.run("setup", "--yes", "--no-service", "--agents", "codex"); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
	}
	if got := names(t, h); got != "claude,codex,opencode" {
		t.Errorf("after adding codex: %s", got)
	}
}

func TestSetupEnterTakesClaude(t *testing.T) {
	if got := names(t, firstSetup(t, "", "n", "n")); got != "claude" {
		t.Errorf("profiles %s", got)
	}
}

func TestSetupOpenCodeWithoutAnAddress(t *testing.T) {
	h := firstSetup(t, "claude,opencode", "", "n", "n")
	if got := names(t, h); got != "claude" {
		t.Errorf("profiles %s", got)
	}
	if !strings.Contains(h.out.String(), "only for steps on a model machine") || !strings.Contains(h.out.String(), "--agents opencode --local-url") {
		t.Errorf("setup must say what opencode can do now:\n%s", h.out)
	}
	// with flags: the profile is named like the agent, and asking again changes nothing
	for _, args := range [][]string{{"--agents", "opencode", "--local-url", "http://pc:1234"}, {"--agents", "opencode"}} {
		if code := h.run(append([]string{"setup", "--yes", "--no-service"}, args...)...); code != 0 {
			t.Fatalf("%v: exit %d\n%s\n%s", args, code, h.out, h.errb)
		}
		if got := names(t, h); got != "claude,opencode" || loadCfg(t, h).Profiles["opencode"].Endpoint != "http://pc:1234" {
			t.Errorf("%v: %s %+v", args, got, loadCfg(t, h).Profiles["opencode"])
		}
	}
}
