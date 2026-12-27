package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/nodetest"
)

// A server that wants a key: setup leaves the profile without a model, and login
// with the key asks again and picks it.
func TestLoginOfAKeyProtectedLocalModelPicksTheModel(t *testing.T) {
	fake := nodetest.New()
	defer fake.Close()
	h := newTH(t)
	h.setupDone(fake)
	flag := filepath.Join(t.TempDir(), "keyed")
	body := "#!/bin/sh\ncase \"$1\" in\n  info) echo '{\"NCPU\":8,\"MemTotal\":8589934592,\"ServerVersion\":\"27\"}' ;;\n  run) if [ -f " + flag + " ]; then printf '%s' '{\"data\":[{\"id\":\"qwen3-coder\"}]}\n@@200\n@@curl=0\n'; else printf '%s' '@@401\n@@curl=0\n'; fi ;;\n  *) exit 0 ;;\nesac\n"
	p := filepath.Join(t.TempDir(), "docker")
	os.WriteFile(p, []byte(body), 0o755)
	h.env.Docker = &container.Docker{Bin: p}
	if code := h.run("setup", "--yes", "--no-service", "--local-url", "http://gpu.tail1.ts.net:8792", "--local-harness", "opencode"); code != 0 {
		t.Fatalf("setup %d\n%s\n%s", code, h.out, h.errb)
	}
	if loadCfg(t, h).Profiles["local"].Model != "" {
		t.Fatal("no model can be asked without the key")
	}
	if !strings.Contains(h.out.String(), "farm-node login local") {
		t.Errorf("setup must say what to do:\n%s", h.out)
	}
	os.WriteFile(flag, nil, 0o600)
	h.env.Stdin = strings.NewReader("my-local-key-123\n")
	if code := h.run("login", "local", "--key-from-stdin"); code != 0 {
		t.Fatalf("login %d\n%s\n%s", code, h.out, h.errb)
	}
	if m := loadCfg(t, h).Profiles["local"].Model; m != "qwen3-coder" || !strings.Contains(h.out.String(), "qwen3-coder") {
		t.Errorf("model %q\n%s", m, h.out)
	}
}
