package daemon

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

type rig struct {
	t    *testing.T
	d    *Daemon
	fake *nodetest.Fake
	st   *state.DB
	stop context.CancelFunc
	done chan struct{}
}

func newRig(t *testing.T, dockerBin string, key string) *rig {
	t.Helper()
	paths := config.Paths{Home: t.TempDir()}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(paths.StateDB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fake := nodetest.New()
	t.Cleanup(fake.Close)
	cfg := config.Default()
	cfg.Name, cfg.Server = "rig", "http://127.0.0.1:1"
	cfg.Profiles["demo"] = config.Profile{Harness: "script", Path: "/abs/agent.sh"}
	c := client.New(fake.URL, key, "test")
	d := &Daemon{Paths: paths, Cfg: cfg, Version: "test", Client: c, Docker: &container.Docker{Bin: dockerBin},
		Git: &gitx.Git{}, State: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Geteuid: func() int { return 1000 }}
	ctx, cancel := context.WithCancel(context.Background())
	r := &rig{t: t, d: d, fake: fake, st: st, stop: cancel, done: make(chan struct{})}
	go func() { _ = d.Run(ctx); close(r.done) }()
	t.Cleanup(func() { cancel(); <-r.done })
	return r
}

func eventually(t *testing.T, d time.Duration, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestHelloHeartbeatAndSnapshot(t *testing.T) {
	r := newRig(t, "/definitely/not/docker", nodetest.Key)
	eventually(t, 10*time.Second, "heartbeat", func() bool { return r.fake.HeartbeatCount() >= 1 })
	if len(r.fake.Hellos) == 0 || r.fake.Hellos[0].Capabilities == nil || len(r.fake.Hellos[0].Profiles) != 1 || r.fake.Hellos[0].Profiles[0].Name != "demo" {
		t.Fatalf("hello: %+v", r.fake.Hellos)
	}
	hb, _ := r.fake.LastHeartbeat()
	if hb.State != protocol.StateReady || hb.Steps == nil || hb.Problems == nil {
		t.Fatalf("heartbeat must never marshal nil slices: %+v", hb)
	}
	// Docker is missing: a blocking problem is reported and nothing is claimed.
	eventually(t, 10*time.Second, "docker_down problem", func() bool {
		hb, _ := r.fake.LastHeartbeat()
		for _, p := range hb.Problems {
			if p.Code == protocol.ProblemDockerDown && p.Blocking {
				return true
			}
		}
		return false
	})
	eventually(t, 10*time.Second, "snapshot", func() bool { s, ok, _ := r.st.LoadSnapshot(); return ok && s.Online && s.Name == "rig" })
	time.Sleep(2500 * time.Millisecond)
	if r.fake.Claims != 0 {
		t.Fatalf("a worker with a blocking problem must not claim, claims=%d", r.fake.Claims)
	}
}

func TestMachinePauseAndDashboardPauseStopClaims(t *testing.T) {
	if _, err := os.Stat("/usr/bin/true"); err != nil {
		t.Skip("needs /usr/bin/true as a stand-in docker")
	}
	r := newRig(t, "/usr/bin/true", nodetest.Key)
	if err := r.st.SetPausedByMachine(true); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "paused heartbeat", func() bool {
		hb, ok := r.fake.LastHeartbeat()
		return ok && hb.State == protocol.StatePaused
	})
	r.st.SetPausedByMachine(false)
	r.fake.SetPaused(true)
	eventually(t, 10*time.Second, "dashboard pause in snapshot", func() bool {
		s, ok, _ := r.st.LoadSnapshot()
		return ok && s.PausedDashboard
	})
}

func TestRejectedKeyIsReportedNotRetriedHot(t *testing.T) {
	r := newRig(t, "/definitely/not/docker", "fnk_wrong")
	eventually(t, 10*time.Second, "key rejected in snapshot", func() bool {
		s, ok, _ := r.st.LoadSnapshot()
		if !ok || !s.KeyRejected {
			return false
		}
		for _, p := range s.Problems {
			if p.Code == protocol.ProblemKeyRejected && p.Blocking {
				return true
			}
		}
		return false
	})
	if r.fake.Claims != 0 {
		t.Fatal("no claims with a rejected key")
	}
}

func TestLockPreventsTwoDaemons(t *testing.T) {
	p := t.TempDir() + "/node.lock"
	unlock, err := Lock(p)
	if err != nil {
		t.Fatal(err)
	}
	if !IsRunning(p) {
		t.Fatal("IsRunning should be true while locked")
	}
	if _, err := Lock(p); err == nil {
		t.Fatal("second lock must fail")
	} else if _, ok := err.(ErrAlreadyRunning); !ok {
		t.Fatalf("err type %T", err)
	}
	unlock()
	if IsRunning(p) {
		t.Fatal("not running after unlock")
	}
}

func TestRefusesToRunAsRoot(t *testing.T) {
	d := &Daemon{Geteuid: func() int { return 0 }}
	if err := d.Run(context.Background()); err == nil {
		t.Fatal("must refuse root")
	}
}

func TestRotatingFile(t *testing.T) {
	r, err := NewRotatingFile(t.TempDir() + "/node.log")
	if err != nil {
		t.Fatal(err)
	}
	r.Max = 100
	for i := 0; i < 10; i++ {
		r.Write(make([]byte, 60))
	}
	if _, err := os.Stat(r.Path + ".1"); err != nil {
		t.Fatal("expected a rotated file")
	}
	if _, err := os.Stat(r.Path + ".5"); err == nil {
		t.Fatal("at most 5 files: node.log and .1 to .4")
	}
}
