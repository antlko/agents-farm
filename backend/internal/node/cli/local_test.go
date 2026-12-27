package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/nodetest"
)

// localDocker answers `docker run` (the probe of the model server) with a server
// that lists two models; everything else works as in fakeDocker.
func localDocker(t *testing.T, probe string) string {
	t.Helper()
	body := "#!/bin/sh\ncase \"$1\" in\n  info) echo '{\"NCPU\":8,\"MemTotal\":8589934592,\"ServerVersion\":\"27.0.0-fake\"}' ;;\n  run) printf '%s' '" + probe + "' ;;\n  *) exit 0 ;;\nesac\n"
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

const probeOK = `{"object":"list","data":[{"id":"qwen3-coder"},{"id":"other"}]}
@@200
@@curl=0
`

func loadCfg(t *testing.T, h *th) config.Config {
	t.Helper()
	c, err := config.Load(config.Paths{Home: h.worker})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSetupAddsALocalModelToAConnectedWorker(t *testing.T) {
	fake := nodetest.New()
	defer fake.Close()
	h := newTH(t)
	h.setupDone(fake)
	h.env.Docker = &container.Docker{Bin: localDocker(t, probeOK)}
	// no token: the worker is already connected
	code := h.run("setup", "--yes", "--no-service", "--local-url", "http://host.docker.internal:8791/", "--local-harness", "opencode", "--local-context", "32768")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
	}
	cfg := loadCfg(t, h)
	p := cfg.Profiles["local"]
	if p.Harness != "opencode" || p.Endpoint != "http://host.docker.internal:8791" || p.Model != "qwen3-coder" || p.Context != 32768 {
		t.Errorf("local profile: %+v", p)
	}
	if _, ok := cfg.Profiles["demo"]; !ok {
		t.Error("the other profile must stay")
	}
	if !strings.Contains(h.out.String(), "the first the server lists") {
		t.Errorf("setup should say where the model came from:\n%s", h.out)
	}
	// a second run with another model keeps the rest
	if code := h.run("setup", "--yes", "--no-service", "--local-model", "other"); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
	}
	if p := loadCfg(t, h).Profiles["local"]; p.Model != "other" || p.Endpoint == "" || p.Context != 32768 {
		t.Errorf("after change: %+v", p)
	}
	// the key is stored under the profile's name
	h.env.Stdin = strings.NewReader("my-local-key-123\n")
	if code := h.run("login", "local", "--key-from-stdin"); code != 0 {
		t.Fatalf("login exit %d\n%s\n%s", code, h.out, h.errb)
	}
	b, err := os.ReadFile(filepath.Join(h.worker, "credentials", "local.json"))
	if err != nil || !strings.Contains(string(b), "my-local-key-123") {
		t.Errorf("credential: %v %s", err, b)
	}
	if strings.Contains(h.out.String()+h.errb.String(), "my-local-key-123") {
		t.Error("the key must not be printed")
	}
}

func TestSetupRejectsBadLocalFlags(t *testing.T) {
	fake := nodetest.New()
	defer fake.Close()
	h := newTH(t)
	h.setupDone(fake)
	for _, args := range [][]string{
		{"--local-url", "http://user:pw@host:8080"},
		{"--local-url", "ftp://host"},
		{"--local-url", "http://host:8080", "--local-harness", "gemini"},
		{"--local-url", "http://host:8080", "--local-model", "a b;rm"},
		{"--local-url", "http://host:8080", "--local-name", "claude"},
		{"--local-model", "x"}, // nothing to change yet
	} {
		if code := h.run(append([]string{"setup", "--yes", "--no-service"}, args...)...); code != ExitUsage {
			t.Errorf("%v: exit %d\n%s", args, code, h.errb)
		}
	}
	if _, ok := loadCfg(t, h).Profiles["local"]; ok {
		t.Error("nothing may be stored after a bad flag")
	}
}

func TestLoginForAnUnknownNameStillSaysSo(t *testing.T) {
	fake := nodetest.New()
	defer fake.Close()
	h := newTH(t)
	h.setupDone(fake)
	if code := h.run("login", "local", "--key-from-stdin"); code != ExitUsage || !strings.Contains(h.errb.String(), "local model profile") {
		t.Errorf("%d %s", code, h.errb)
	}
}
