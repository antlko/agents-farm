package daemon

import (
	"context"
	"strings"

	"agent-farm/internal/node/container"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/protocol"
)

const cacheURL = "https://example.com/acme/shop.git"

func seedCache(t *testing.T, d *Daemon) (mirror, step string) {
	t.Helper()
	mirror = filepath.Join(d.Paths.CacheGitDir(), protocol.MirrorName(cacheURL))
	step = d.Paths.StepDir(9, 1)
	for _, p := range []string{filepath.Join(mirror, "objects", "pack"), filepath.Join(step, "repo")} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "f"), make([]byte, 4096), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return mirror, step
}

func gone(p string) bool { _, err := os.Lstat(p); return err != nil }

func TestTheWorkerReportsItsCacheAfterStartNotInEveryHeartbeat(t *testing.T) {
	r, _ := newRigWith(t, "/definitely/not/docker", func(d *Daemon, _ *nodetest.Fake) { seedCache(t, d) })
	eventually(t, 15*time.Second, "a cache report", func() bool { _, ok := r.fake.LastCacheReport(); return ok })
	rep, _ := r.fake.LastCacheReport()
	if len(rep.Mirrors) != 1 || rep.Mirrors[0].Name != protocol.MirrorName(cacheURL) || rep.Mirrors[0].Bytes < 4096 {
		t.Fatalf("mirrors: %+v", rep.Mirrors)
	}
	if len(rep.Steps) != 1 || rep.Steps[0].StepID != 9 || rep.Steps[0].Bytes < 4096 {
		t.Fatalf("steps: %+v", rep.Steps)
	}
	time.Sleep(3500 * time.Millisecond) // a few more heartbeats (one a second in the fake)
	if n := len(r.fake.CacheReportsSent()); n != 1 || r.fake.HeartbeatCount() < 4 {
		t.Errorf("%d reports in %d heartbeats; want exactly one", len(r.fake.CacheReportsSent()), r.fake.HeartbeatCount())
	}
}

func TestAClearIsDoneAcknowledgedAndNotAppliedTwice(t *testing.T) {
	var mirror, step string
	r, _ := newRigWith(t, "/definitely/not/docker", func(d *Daemon, f *nodetest.Fake) { mirror, step = seedCache(t, d) })
	eventually(t, 15*time.Second, "a report", func() bool { _, ok := r.fake.LastCacheReport(); return ok })
	r.fake.SetCacheClears(protocol.CacheClear{ID: 4, Mirrors: []string{protocol.MirrorName(cacheURL)}, Steps: []int64{9}})
	eventually(t, 15*time.Second, "the folders gone", func() bool { return gone(mirror) && gone(step) })
	eventually(t, 15*time.Second, "an acknowledgement", func() bool {
		rep, _ := r.fake.LastCacheReport()
		return len(rep.Cleared) == 1 && rep.Cleared[0] == 4 && len(rep.Mirrors) == 0 && len(rep.Steps) == 0
	})
	// the farm stopped sending it: the worker forgets the id, in memory and in state.db
	eventually(t, 15*time.Second, "the id forgotten", func() bool {
		r.d.cache.mu.Lock()
		defer r.d.cache.mu.Unlock()
		return len(r.d.cache.done) == 0 && len(r.d.cache.todo) == 0
	})
	if v, _, _ := r.st.Get(keyCacheDone); v != "[]" {
		t.Errorf("state.db: %q", v)
	}
}

func TestALostAcknowledgementIsReportedAgainWithoutClearingTwice(t *testing.T) {
	var mirror string
	r, _ := newRigWith(t, "/definitely/not/docker", func(d *Daemon, f *nodetest.Fake) { mirror, _ = seedCache(t, d) })
	eventually(t, 15*time.Second, "a report", func() bool { _, ok := r.fake.LastCacheReport(); return ok })
	// the clear finished earlier (the ack was lost): the farm still sends it
	r.d.cache.mu.Lock()
	r.d.cacheLoad()
	r.d.cache.done[6] = true
	r.d.cache.mu.Unlock()
	if err := os.MkdirAll(mirror, 0o700); err != nil { // a mirror made since: it is not this request's
		t.Fatal(err)
	}
	r.fake.SetCacheClears(protocol.CacheClear{ID: 6, Mirrors: []string{protocol.MirrorName(cacheURL)}})
	eventually(t, 15*time.Second, "a report that names the id", func() bool {
		rep, _ := r.fake.LastCacheReport()
		return len(rep.Cleared) == 1 && rep.Cleared[0] == 6
	})
	if gone(mirror) {
		t.Error("a clear that was finished was applied again")
	}
}

func TestAClearWaitsForAMirrorAStepHolds(t *testing.T) {
	var mirror string
	r, _ := newRigWith(t, "/definitely/not/docker", func(d *Daemon, f *nodetest.Fake) { mirror, _ = seedCache(t, d) })
	release := r.d.Git.Hold(r.d.Paths.CacheGitDir(), cacheURL)
	r.fake.SetCacheClears(protocol.CacheClear{ID: 8, Mirrors: []string{protocol.MirrorName(cacheURL)}})
	time.Sleep(3500 * time.Millisecond)
	if gone(mirror) {
		t.Fatal("a mirror a step holds was removed")
	}
	for _, rep := range r.fake.CacheReportsSent() {
		if len(rep.Cleared) > 0 {
			t.Fatal("acknowledged before it was done")
		}
	}
	release()
	eventually(t, 15*time.Second, "the mirror gone after the step let go", func() bool { return gone(mirror) })
	eventually(t, 15*time.Second, "the acknowledgement", func() bool {
		rep, _ := r.fake.LastCacheReport()
		return len(rep.Cleared) == 1 && rep.Cleared[0] == 8
	})
}

func TestAClearOfAKindIsDoneAndReportedWithTheStorage(t *testing.T) {
	var mirror, step string
	r, _ := newRigWith(t, "/definitely/not/docker", func(d *Daemon, f *nodetest.Fake) { mirror, step = seedCache(t, d) })
	eventually(t, 15*time.Second, "a report", func() bool { _, ok := r.fake.LastCacheReport(); return ok })
	rep, _ := r.fake.LastCacheReport()
	var m, s protocol.StorageItem
	for _, it := range rep.Storage {
		switch it.Kind {
		case protocol.StorageMirrors:
			m = it
		case protocol.StorageSteps:
			s = it
		case protocol.StorageImages:
			t.Errorf("Docker is not there: images are not measured: %+v", it)
		}
	}
	if m.Count != 1 || m.Bytes < 4096 || s.Count != 1 {
		t.Fatalf("storage: %+v", rep.Storage)
	}
	r.fake.SetCacheClears(protocol.CacheClear{ID: 5, Mirrors: []string{}, Steps: []int64{}, Kind: protocol.StorageMirrors})
	eventually(t, 15*time.Second, "the mirror gone and acknowledged", func() bool {
		rep, _ := r.fake.LastCacheReport()
		return gone(mirror) && len(rep.Cleared) == 1 && rep.Cleared[0] == 5
	})
	if gone(step) {
		t.Error("a clear of mirrors leaves the step folders")
	}
}

func TestAClearOfADockerKindStaysOpenWhileDockerIsDown(t *testing.T) {
	r, _ := newRigWith(t, "/definitely/not/docker", func(d *Daemon, f *nodetest.Fake) { seedCache(t, d) })
	r.fake.SetCacheClears(protocol.CacheClear{ID: 9, Mirrors: []string{}, Steps: []int64{}, Kind: protocol.StorageBuildCache})
	time.Sleep(3500 * time.Millisecond)
	for _, rep := range r.fake.CacheReportsSent() {
		if len(rep.Cleared) > 0 {
			t.Fatal("acknowledged although Docker never answered")
		}
	}
	r.d.cache.mu.Lock()
	_, open := r.d.cache.todo[9]
	r.d.cache.mu.Unlock()
	if !open {
		t.Error("the clear stays open to be retried")
	}
	if r.fake.HeartbeatCount() < 3 {
		t.Error("heartbeats go on")
	}
}

func TestTheBuildCacheIsReadOnceAnHourAndAgainAfterAClear(t *testing.T) {
	log := filepath.Join(t.TempDir(), "calls")
	bin := filepath.Join(t.TempDir(), "docker")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\necho '{\"Type\":\"Build Cache\",\"Reclaimable\":\"2GB (100%)\",\"TotalCount\":\"4\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{Docker: &container.Docker{Bin: bin}, Now: time.Now} // not started: no other goroutine touches it
	calls := func() int { b, _ := os.ReadFile(log); return strings.Count(string(b), "system df") }
	for i := 0; i < 3; i++ {
		if b, n, ok := d.buildCache(context.Background()); !ok || b != 2000000000 || n != 4 {
			t.Fatalf("%d %d %v", b, n, ok)
		}
	}
	if calls() != 1 {
		t.Fatalf("docker system df ran %d times in a row", calls())
	}
	d.cache.mu.Lock()
	d.cache.bcStale = true
	d.cache.mu.Unlock()
	d.buildCache(context.Background())
	if calls() != 2 {
		t.Fatalf("after a clear it is read again: %d", calls())
	}
}
