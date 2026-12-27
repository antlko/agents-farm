package cli

import (
	"strings"
	"testing"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/node/state"
)

// Switching to another subscription must not inherit the old one's usage limit.
func TestLoginAndLogoutForgetLimitOfOldAccount(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	paths := config.Paths{Home: h.worker}
	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Profiles["mine"] = config.Profile{Harness: "claude"}
	if err := config.Save(paths, cfg); err != nil {
		t.Fatal(err)
	}
	limit := func(set bool) int64 {
		st, err := state.Open(paths.StateDB())
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if set {
			_ = st.SetLimitUntil("mine", 4_000_000_000)
		}
		return st.LimitUntil("mine")
	}

	limit(true)
	h.env.Stdin = strings.NewReader("sk-ant-api03-" + strings.Repeat("a", 95))
	if code := h.run("login", "claude", "--key-from-stdin"); code != 0 {
		t.Fatalf("login %d: %s%s", code, h.out, h.errb)
	}
	if got := limit(false); got != 0 {
		t.Errorf("limit after login = %d", got)
	}
	limit(true)
	if code := h.run("logout", "claude"); code != 0 {
		t.Fatalf("logout %d: %s%s", code, h.out, h.errb)
	}
	if got := limit(false); got != 0 {
		t.Errorf("limit after logout = %d", got)
	}
}

func TestServiceDisableIsRemembered(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	paths := config.Paths{Home: h.worker}
	off := func() bool {
		cfg, err := config.Load(paths)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.NoService
	}
	for _, c := range []struct {
		sub  string
		want bool
	}{{"enable", false}, {"disable", true}, {"install", false}, {"uninstall", true}} {
		if code := h.run("service", c.sub); code != 0 {
			t.Fatalf("service %s: %d %s%s", c.sub, code, h.out, h.errb)
		}
		if off() != c.want {
			t.Errorf("after service %s: no_service = %v", c.sub, off())
		}
	}
}
