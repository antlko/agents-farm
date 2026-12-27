package janitor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/state"
)

func setup(t *testing.T) (Deps, config.Paths) {
	home := t.TempDir()
	p := config.Paths{Home: home}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(p.StateDB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Default()
	return Deps{Paths: p, Cfg: cfg, State: st, Now: time.Now()}, p
}

func mk(t *testing.T, path string, size int, age time.Duration) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-age)
	for q := path; strings.Contains(q, "step-") || q == path; q = filepath.Dir(q) {
		os.Chtimes(q, old, old)
		if strings.HasPrefix(filepath.Base(q), "step-") {
			break
		}
	}
}

func TestPlanRespectsRunningAndRetention(t *testing.T) {
	d, p := setup(t)
	d.State.PutStep(state.Step{StepID: 1, Attempt: 1, Status: state.StatusRunning})
	mk(t, filepath.Join(p.StepDir(1, 1), "repo", "f"), 1000, 100*time.Hour) // running: never
	mk(t, filepath.Join(p.StepDir(2, 1), "repo", "f"), 2000, 48*time.Hour)  // old failed: goes
	mk(t, filepath.Join(p.StepDir(3, 1), "repo", "f"), 3000, time.Hour)     // fresh failed: kept
	mk(t, p.StepLog(4, 1), 500, 10*24*time.Hour)                            // old log: goes
	mk(t, p.StepLog(5, 1), 500, time.Hour)                                  // new log: kept
	mk(t, p.StepLog(1, 1), 500, 10*24*time.Hour)                            // running step's log: kept

	items, err := Plan(context.Background(), d, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, i := range items {
		got[i.Name] = true
	}
	if !got["step-2-1"] || !got["4-1.log"] || got["step-1-1"] || got["step-3-1"] || got["5-1.log"] || got["1-1.log"] {
		t.Fatalf("plan: %+v", items)
	}

	manual, _ := Plan(context.Background(), d, Options{Manual: true})
	names := map[string]bool{}
	for _, i := range manual {
		names[i.Name] = true
	}
	if !names["step-3-1"] || names["step-1-1"] {
		t.Fatalf("manual plan must include fresh folders but never running ones: %+v", manual)
	}
}

func TestApplyFreesAndHandlesReadOnlyDirs(t *testing.T) {
	d, p := setup(t)
	f := filepath.Join(p.StepDir(9, 1), "ro", "x")
	mk(t, f, 100, 48*time.Hour)
	os.Chmod(filepath.Dir(f), 0o555) // like a Go module cache
	items, _ := Plan(context.Background(), d, Options{Manual: true})
	freed, err := Apply(context.Background(), d, items)
	if err != nil || freed < 100 {
		t.Fatalf("freed %d err %v", freed, err)
	}
	if _, err := os.Stat(p.StepDir(9, 1)); err == nil {
		t.Fatal("folder still there")
	}
}

func TestCacheOnlyWhenManualOrDiskFull(t *testing.T) {
	d, p := setup(t)
	d.Cfg.Retention.CacheMaxDiskPercent = 100 // never "full", whatever this disk looks like
	mk(t, filepath.Join(p.CacheGitDir(), "abc.git", "HEAD"), 10, 0)
	auto, _ := Plan(context.Background(), d, Options{})
	for _, i := range auto {
		if i.Kind == KindCache {
			t.Fatalf("cache must stay while the disk is not over the limit: %+v", i)
		}
	}
	manual, _ := Plan(context.Background(), d, Options{Manual: true})
	found := false
	for _, i := range manual {
		found = found || i.Kind == KindCache
	}
	if !found {
		t.Fatal("manual clean removes the cache")
	}
}

// A step whose result was accepted is cleaned up in the background; the janitor
// must not remove its folder or log meanwhile (it would race with the cleanup).
func TestPlanLeavesAStepBeingCleanedUpAlone(t *testing.T) {
	d, p := setup(t)
	d.State.PutStep(state.Step{StepID: 1, Attempt: 1})
	d.State.SetCleanup(1, 1, "passed", time.Now().Unix())
	mk(t, filepath.Join(p.StepDir(1, 1), "repo", "f"), 1000, 100*time.Hour)
	mk(t, p.StepLog(1, 1), 500, 10*24*time.Hour)
	for _, o := range []Options{{}, {Manual: true}} {
		items, _ := Plan(context.Background(), d, o)
		for _, i := range items {
			if strings.Contains(i.Name, "1-1") {
				t.Fatalf("manual=%v: %+v", o.Manual, i)
			}
		}
	}
	d.State.Finish(1, 1, "passed", time.Now().Unix())
	items, _ := Plan(context.Background(), d, Options{Manual: true})
	found := false
	for _, i := range items {
		found = found || i.Name == "step-1-1"
	}
	if !found {
		t.Fatal("once the cleanup is done the leftovers are fair game")
	}
}

// fakeImages is a docker stand-in that lists these images and removes none.
func fakeImages(t *testing.T, images ...string) *container.Docker {
	t.Helper()
	body := "#!/bin/sh\ncase \"$1\" in\n images) printf '%s\\n' " + "'" + strings.Join(images, "' '") + "' ;;\n *) exit 0 ;;\nesac\n"
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return &container.Docker{Bin: p}
}

func imagePlan(t *testing.T, d Deps) map[string]string {
	items, err := Plan(context.Background(), d, Options{Manual: true})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, i := range items {
		if i.Kind == KindImage {
			got[i.Name] = i.Reason
		}
	}
	return got
}

// A manual clean keeps both current images and removes the others (spec 7.3).
func TestManualCleanKeepsBothCurrentImages(t *testing.T) {
	d, _ := setup(t)
	d.Docker = fakeImages(t, "agent-farm-runner:cur", "agent-farm-runner:old", "agent-farm-runner:cur-browser", "agent-farm-runner:old-browser", "agent-farm-runner:<none>")
	d.Image, d.BrowserImage = "agent-farm-runner:cur", "agent-farm-runner:cur-browser"
	got := imagePlan(t, d)
	if len(got) != 2 || got["agent-farm-runner:old"] != "an older runner image" || got["agent-farm-runner:old-browser"] != "a browser image that is not in use" {
		t.Fatalf("%v", got)
	}
	// the browser is off: its image is not current any more
	d.BrowserImage = ""
	got = imagePlan(t, d)
	if len(got) != 3 || got["agent-farm-runner:cur-browser"] == "" || got["agent-farm-runner:cur"] != "" {
		t.Fatalf("%v", got)
	}
	// the automatic clean never removes images
	auto, _ := Plan(context.Background(), d, Options{})
	for _, i := range auto {
		if i.Kind == KindImage {
			t.Fatalf("%+v", i)
		}
	}
}

// A running service container of a step that is not active is removed by the
// automatic clean, a running step container is not. A network that an active step
// recorded (before its container exists) is in use.
func TestAutomaticCleanRemovesARunningServiceOfAnInactiveStep(t *testing.T) {
	d, _ := setup(t)
	body := `#!/bin/sh
case "$1" in
 ps) printf '%s\n' 'aaa|farm-x-step-7-1-db|7|1|db' 'bbb|farm-x-step-7-1|7|1|' 'ccc|farm-x-step-8-1-db|8|1|db' ;;
 inspect) printf '%s\n' '{"Running":true,"Status":"running","ExitCode":0}' ;;
 network) printf '%s\n' 'n1|farm-x-step-8-1' 'n2|farm-x-step-7-1' ;;
 *) exit 0 ;;
esac
`
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	d.Docker = &container.Docker{Bin: p}
	// step 8 is active; its network is recorded as soon as it is made, before any container is
	d.State.PutStep(state.Step{StepID: 8, Attempt: 1, Status: state.StatusRunning})
	if err := d.State.SetNetwork(8, 1, "farm-x-step-8-1"); err != nil {
		t.Fatal(err)
	}
	items, err := Plan(context.Background(), d, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range items {
		if i.Kind == KindContainer || i.Kind == KindNetwork {
			got = append(got, i.Kind+":"+i.Name)
		}
	}
	want := []string{"container:farm-x-step-7-1-db", "network:farm-x-step-7-1"}
	if len(got) != 2 || !(got[0] == want[0] && got[1] == want[1] || got[0] == want[1] && got[1] == want[0]) {
		t.Fatalf("got %v want %v", got, want)
	}
}
