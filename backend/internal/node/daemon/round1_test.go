package daemon

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// scriptDocker answers `info` with 8 CPUs and 16 GB, says every image exists and
// fails everything while the file "down" exists.
func scriptDocker(t *testing.T) (bin, down string) {
	t.Helper()
	dir := t.TempDir()
	down = filepath.Join(dir, "down")
	bin = filepath.Join(dir, "docker")
	body := "#!/bin/sh\nif [ -e '" + down + "' ]; then echo 'Cannot connect to the Docker daemon' >&2; exit 1; fi\n" +
		"case \"$1\" in\n info) echo '{\"NCPU\":8,\"MemTotal\":17179869184,\"ServerVersion\":\"27\"}' ;;\n *) exit 0 ;;\nesac\n"
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, down
}

type capture struct {
	mu   sync.Mutex
	msgs []string
}

func (c *capture) Enabled(context.Context, slog.Level) bool { return true }
func (c *capture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	c.msgs = append(c.msgs, r.Level.String()+" "+r.Message)
	c.mu.Unlock()
	return nil
}
func (c *capture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *capture) WithGroup(string) slog.Handler      { return c }
func (c *capture) has(sub string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func newRigWith(t *testing.T, bin string, mod func(*Daemon, *nodetest.Fake)) (*rig, *capture) {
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
	cap := &capture{}
	d := &Daemon{Paths: paths, Cfg: cfg, Version: "test", Client: client.New(fake.URL, nodetest.Key, "test"), Docker: &container.Docker{Bin: bin},
		Git: &gitx.Git{}, State: st, Log: slog.New(cap), Geteuid: func() int { return 1000 }}
	if mod != nil {
		mod(d, fake)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &rig{t: t, d: d, fake: fake, st: st, stop: cancel, done: make(chan struct{})}
	go func() { _ = d.Run(ctx); close(r.done) }()
	t.Cleanup(func() { cancel(); <-r.done })
	return r, cap
}

func snapSlots(r *rig) int {
	s, ok, _ := r.st.LoadSnapshot()
	if !ok {
		return -1
	}
	return s.SlotsTotal
}

func TestHelloSendsRevisionDockerNumbersAndTheConfigSlots(t *testing.T) {
	bin, _ := scriptDocker(t)
	r, _ := newRigWith(t, bin, nil)
	eventually(t, 10*time.Second, "hello", func() bool { return r.fake.HelloCount() >= 1 && r.fake.HeartbeatCount() >= 1 })
	h, _ := r.fake.LastHello()
	if h.Revision != protocol.Revision || h.DockerCPUs != 8 || h.DockerMemoryMB != 16384 {
		t.Fatalf("%+v", h)
	}
	if h.Slots != 0 {
		t.Fatalf("auto is sent as 0, the farm decides: %d", h.Slots)
	}
	if r.fake.HelloCount() != 1 {
		t.Fatalf("a new farm needs one hello, got %d", r.fake.HelloCount())
	}
}

func TestSlotsExplicitInConfigAreSent(t *testing.T) {
	bin, _ := scriptDocker(t)
	r, _ := newRigWith(t, bin, func(d *Daemon, _ *nodetest.Fake) { d.Cfg.Slots = 3 })
	eventually(t, 10*time.Second, "hello", func() bool { return r.fake.HelloCount() >= 1 })
	if h, _ := r.fake.LastHello(); h.Slots != 3 {
		t.Fatalf("%+v", h)
	}
}

// The slot count comes from the farm (hello, then every heartbeat), without a restart.
func TestSlotsFollowTheFarm(t *testing.T) {
	bin, _ := scriptDocker(t)
	r, _ := newRigWith(t, bin, func(_ *Daemon, f *nodetest.Fake) { f.SetFarmSlots(3) })
	eventually(t, 10*time.Second, "3 slots in the snapshot", func() bool { return snapSlots(r) == 3 })
	r.fake.SetFarmSlots(2)
	eventually(t, 10*time.Second, "2 slots after a heartbeat", func() bool { return snapSlots(r) == 2 })
	if v, ok, _ := r.st.Get(state.KeyFarmSlots); !ok || v != "2" {
		t.Fatalf("doctor and status read the farm's number from state.db: %q", v)
	}
	if r.fake.HelloCount() != 1 {
		t.Fatalf("a slot change does not need a new hello: %d", r.fake.HelloCount())
	}
}

// A farm without an answer for slots (0) and the local rule: 8 CPUs / 2 = 4, 16 GB / 4 GB = 4.
func TestOldFarmGetsASecondHelloWithTheLocalNumber(t *testing.T) {
	bin, _ := scriptDocker(t)
	r, _ := newRigWith(t, bin, func(_ *Daemon, f *nodetest.Fake) { f.OldServer = true })
	eventually(t, 10*time.Second, "second hello", func() bool { return r.fake.HelloCount() >= 2 && r.fake.HeartbeatCount() >= 1 })
	hs := r.fake.HelloList()
	if hs[0].Slots != 0 || hs[1].Slots != 4 || hs[1].Revision != protocol.Revision {
		t.Fatalf("%+v", hs)
	}
	eventually(t, 10*time.Second, "local slots in the snapshot", func() bool { return snapSlots(r) == 4 })
	n := r.fake.HelloCount()
	time.Sleep(3 * time.Second) // the dirty check runs every 10 s; there must be no hello loop
	if r.fake.HelloCount() != n {
		t.Fatalf("hellos kept coming: %d -> %d", n, r.fake.HelloCount())
	}
	// and it still claims work
	eventually(t, 10*time.Second, "claims", func() bool { return r.fake.Claims > 0 })
}

func TestProblemsAreLoggedAndRecheckedQuicklyWhileBlocking(t *testing.T) {
	bin, down := scriptDocker(t)
	os.WriteFile(down, nil, 0o600) // Docker is down from the start
	r, cap := newRigWith(t, bin, nil)
	eventually(t, 10*time.Second, "heartbeat", func() bool { return r.fake.HeartbeatCount() >= 1 })
	hasProblem := func(code string) bool {
		hb, _ := r.fake.LastHeartbeat()
		for _, p := range hb.Problems {
			if p.Code == code {
				return true
			}
		}
		return false
	}
	eventually(t, 10*time.Second, "docker_down reported", func() bool { return hasProblem(protocol.ProblemDockerDown) })
	if !cap.has("problem found") {
		t.Fatal("a line is logged when a problem appears")
	}
	os.Remove(down)
	// while the problem blocks, it is rechecked about every 5 s (not every 30 s)
	start := time.Now()
	eventually(t, 15*time.Second, "docker_down gone", func() bool { return !hasProblem(protocol.ProblemDockerDown) })
	if d := time.Since(start); d > 12*time.Second {
		t.Fatalf("took %v: a blocking problem must be rechecked about every 5 s", d)
	}
	eventually(t, 5*time.Second, "log line", func() bool { return cap.has("problem gone") })
}

func TestNextStartFinishesAnInterruptedCleanup(t *testing.T) {
	bin, _ := scriptDocker(t)
	r, _ := newRigWith(t, bin, nil)
	eventually(t, 10*time.Second, "running", func() bool { return r.fake.HeartbeatCount() >= 1 })
	// a step in the cleanup state is picked up by the next start
	dir := r.d.Paths.StepDir(7, 1)
	os.MkdirAll(filepath.Join(dir, "repo"), 0o700)
	r.st.PutStep(state.Step{StepID: 7, Attempt: 1, Dir: dir})
	r.st.SetCleanup(7, 1, protocol.OutcomePassed, time.Now().Unix())
	r.stop()
	<-r.done

	// a new daemon over the same home finishes the removal at start
	d2 := &Daemon{Paths: r.d.Paths, Cfg: r.d.Cfg, Version: "test", Client: r.d.Client, Docker: r.d.Docker, Git: &gitx.Git{}, State: r.st,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Geteuid: func() int { return 1000 }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = d2.Run(ctx); close(done) }()
	eventually(t, 10*time.Second, "interrupted cleanup finished", func() bool {
		row, ok, _ := r.st.Step(7, 1)
		_, err := os.Stat(dir)
		return ok && row.Status == state.StatusDone && err != nil
	})
	cancel()
	<-done
}
