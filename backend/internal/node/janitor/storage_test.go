package janitor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

// rule is one answer of the fake docker: a command that starts with prefix gets out (or,
// with fail, the message on stderr and exit 1).
type rule struct {
	prefix string
	out    string
	fail   string
}

// fakeDocker is a shell script that answers like Docker and writes every command to a
// log. No real Docker is ever called: a prune or an image removal here is text in a file.
func fakeDocker(t *testing.T, rules ...rule) (*container.Docker, func() string) {
	t.Helper()
	dir := t.TempDir()
	logf := filepath.Join(dir, "calls.log")
	var b strings.Builder
	b.WriteString("#!/bin/sh\necho \"$*\" >> '" + logf + "'\ncase \"$*\" in\n")
	for _, r := range rules {
		b.WriteString("'" + r.prefix + "'*)\n")
		if r.fail != "" {
			b.WriteString("echo '" + r.fail + "' >&2; exit 1;;\n")
		} else {
			b.WriteString("cat <<'FARM_EOF'\n" + r.out + "\nFARM_EOF\nexit 0;;\n")
		}
	}
	b.WriteString("esac\nexit 0\n")
	bin := filepath.Join(dir, "docker")
	if err := os.WriteFile(bin, []byte(b.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	return &container.Docker{Bin: bin}, func() string { b, _ := os.ReadFile(logf); return string(b) }
}

func storageOf(items []protocol.StorageItem, kind string) (protocol.StorageItem, bool) {
	for _, it := range items {
		if it.Kind == kind {
			return it, true
		}
	}
	return protocol.StorageItem{}, false
}

func TestScanCacheMeasuresTheFileKinds(t *testing.T) {
	d, p := setup(t)
	mirror(t, p.CacheGitDir(), "https://example.com/a.git", 3000)
	mirror(t, p.CacheGitDir(), "https://example.com/b.git", 1000)
	mk(t, filepath.Join(p.WorkDir(), "step-7-1", "repo", "f"), 2000, 0)
	mk(t, filepath.Join(p.WorkDir(), "step-7-2", "repo", "f"), 1000, 0)
	mk(t, filepath.Join(p.WorkDir(), "step-8-1", "repo", "f"), 4000, 0) // runs
	mk(t, p.StepLog(7, 1), 700, 0)
	mk(t, p.StepLog(8, 1), 900, 0) // runs: not counted
	mk(t, filepath.Join(p.StepLogsDir(), "other.log"), 900, 0)
	d.State.PutStep(state.Step{StepID: 8, Attempt: 1, Status: state.StatusRunning})

	rep := ScanCache(d)
	m, _ := storageOf(rep.Storage, protocol.StorageMirrors)
	s, _ := storageOf(rep.Storage, protocol.StorageSteps)
	l, _ := storageOf(rep.Storage, protocol.StorageLogs)
	if m.Count != 2 || m.Bytes < 4000 || s.Count != 2 || s.Bytes < 3000 || s.Bytes >= 7000 || l.Count != 1 || l.Bytes != 700 {
		t.Fatalf("storage: %+v", rep.Storage)
	}
	for _, k := range []string{protocol.StorageContainers, protocol.StorageImages, protocol.StorageBuildCache} {
		if _, ok := storageOf(rep.Storage, k); ok {
			t.Errorf("ScanCache does not measure %s", k)
		}
	}
}

func TestClearKindFileKinds(t *testing.T) {
	d, p := setup(t)
	git := &gitx.Git{}
	a := mirror(t, p.CacheGitDir(), "https://example.com/a.git", 100)
	busyURL := "https://example.com/b.git"
	b := mirror(t, p.CacheGitDir(), busyURL, 100)
	mk(t, filepath.Join(p.StepDir(7, 1), "repo", "f"), 100, 0)
	mk(t, filepath.Join(p.StepDir(8, 1), "repo", "f"), 100, 0) // runs
	mk(t, p.StepLog(7, 1), 100, 0)
	mk(t, p.StepLog(8, 1), 100, 0) // runs
	mk(t, filepath.Join(p.StepLogsDir(), "keep.txt"), 100, 0)
	d.State.PutStep(state.Step{StepID: 8, Attempt: 1, Status: state.StatusRunning})
	ctx := context.Background()

	release := git.Hold(p.CacheGitDir(), busyURL)
	if done, _ := ClearKind(ctx, d, git, protocol.StorageMirrors); done {
		t.Fatal("a busy mirror keeps the clear open")
	}
	if exists(a) || !exists(b) {
		t.Fatalf("the free mirror goes, the busy one stays: %v %v", exists(a), exists(b))
	}
	release()
	if done, _ := ClearKind(ctx, d, git, protocol.StorageMirrors); !done || exists(b) {
		t.Fatalf("after the step let go: %v", exists(b))
	}
	if done, freed := ClearKind(ctx, d, git, protocol.StorageSteps); !done || freed < 100 || exists(p.StepDir(7, 1)) || !exists(p.StepDir(8, 1)) {
		t.Fatalf("steps: done=%v freed=%d", done, freed)
	}
	if done, _ := ClearKind(ctx, d, git, protocol.StorageLogs); !done || exists(p.StepLog(7, 1)) || !exists(p.StepLog(8, 1)) || !exists(filepath.Join(p.StepLogsDir(), "keep.txt")) {
		t.Fatal("logs: only the log of a step that does not run goes")
	}
	if done, _ := ClearKind(ctx, d, git, "bogus"); !done {
		t.Error("an unknown kind has nothing to retry")
	}
}

func TestClearKindLinksAreNeverFollowed(t *testing.T) {
	d, p := setup(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	os.WriteFile(secret, []byte("x"), 0o600)
	if err := os.Symlink(outside, p.StepDir(5, 1)); err != nil {
		t.Skip("no symlinks")
	}
	os.Symlink(secret, p.StepLog(5, 1))
	ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageSteps)
	ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageLogs)
	if !exists(secret) || !exists(p.StepDir(5, 1)) || !exists(p.StepLog(5, 1)) {
		t.Fatal("a link is left alone")
	}
}

func TestClearKindNothingWhenActiveStepsAreUnknown(t *testing.T) {
	d, p := setup(t)
	mk(t, filepath.Join(p.StepDir(7, 1), "repo", "f"), 100, 0)
	mk(t, p.StepLog(7, 1), 100, 0)
	d.State.Close() // Active() now fails
	if done, _ := ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageSteps); done || !exists(p.StepDir(7, 1)) {
		t.Error("steps: unknown active steps remove nothing and retry")
	}
	if done, _ := ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageLogs); done || !exists(p.StepLog(7, 1)) {
		t.Error("logs: unknown active steps remove nothing and retry")
	}
}

const (
	psRule       = "ps -a --filter"
	inspectState = "inspect --format {{json .State}} "
)

func TestScanDockerContainersAndNetworks(t *testing.T) {
	d, _ := setup(t)
	d.State.PutStep(state.Step{StepID: 1, Attempt: 1, Status: state.StatusRunning, Network: "farm-1-1"})
	dk, _ := fakeDocker(t,
		rule{prefix: "ps -a --size", out: "c-old|12.3kB (virtual 72MB)\nc-svc|2MB (virtual 5MB)\nc-live|1GB (virtual 2GB)\nc-lost|4MB (virtual 5MB)"},
		rule{prefix: psRule, out: "c-live|step-1|1|1|\nc-old|step-2|2|1|\nc-svc|svc-3|3|1|db\nc-lost|step-4|4|1|"},
		rule{prefix: inspectState + "c-lost", out: `{"Running":true}`},
		rule{prefix: inspectState, out: `{"Running":false}`},
		rule{prefix: "network ls", out: "n1|farm-1-1\nn2|farm-9-1"},
	)
	d.Docker = dk
	out := ScanDocker(context.Background(), d, nil)
	c, ok := storageOf(out, protocol.StorageContainers)
	// c-old and c-svc (a service of a step that is not active) are leftovers; c-live is active;
	// c-lost is running and belongs to no active step: left alone. One network is free.
	if !ok || c.Count != 3 || c.Bytes != 12300+2000000 {
		t.Fatalf("containers: %+v ok=%v", c, ok)
	}
}

func TestScanDockerDownLeavesKindsOut(t *testing.T) {
	d, _ := setup(t)
	dk, _ := fakeDocker(t, rule{prefix: "", fail: "Cannot connect to the Docker daemon"})
	d.Docker, d.Image = dk, "agent-farm-runner:aaa"
	out := ScanDocker(context.Background(), d, func(context.Context) (int64, int64, bool) { return 0, 0, false })
	if len(out) != 0 {
		t.Fatalf("nothing is measured when Docker is down: %+v", out)
	}
}

func imageRules() []rule {
	return []rule{
		{prefix: "ps -a --no-trunc", out: "agent-farm-runner:used\npostgres:16"},
		{prefix: "images --filter dangling=true", out: "sha256:dang1"},
		{prefix: "images --format", out: "agent-farm-runner:cur\nagent-farm-runner:old\nagent-farm-runner:used\nagent-farm-runner:held\nagent-farm-runner:cur-browser\nagent-farm-runner:<none>"},
		{prefix: "image inspect --format {{.Size}}", out: "1000"},
		{prefix: "image inspect --format {{.Id}} gone:1", fail: "Error: No such image: gone:1"},
		{prefix: "image inspect --format {{.Id}}", out: "sha256:x"},
	}
}

func TestScanDockerImages(t *testing.T) {
	d, _ := setup(t)
	dk, _ := fakeDocker(t, imageRules()...)
	d.Docker, d.Image, d.BrowserImage = dk, "agent-farm-runner:cur", "agent-farm-runner:cur-browser"
	d.State.AddPulledImage("redis:7")     // pulled by this worker: listed
	d.State.AddPulledImage("postgres:16") // a container uses it: not clearable
	d.State.AddPulledImage("gone:1")      // Docker says no such image: dropped
	container.HoldImage("agent-farm-runner:held")
	container.HoldImage("redis:held-not-pulled")

	out := ScanDocker(context.Background(), d, func(context.Context) (int64, int64, bool) { return 20880000000, 7, true })
	im, ok := storageOf(out, protocol.StorageImages)
	// old, dangling and redis: the current and browser images, the used one and the held one stay
	if !ok || im.Count != 3 || im.Bytes != 3000 {
		t.Fatalf("images: %+v", im)
	}
	if bc, ok := storageOf(out, protocol.StorageBuildCache); !ok || bc.Bytes != 20880000000 || bc.Count != 7 {
		t.Fatalf("build cache: %+v", bc)
	}
	if got, _ := d.State.PulledImages(); strings.Join(got, ",") != "postgres:16,redis:7" {
		t.Errorf("a ref Docker says is gone is dropped, the others stay: %v", got)
	}
}

func TestOnlyImagesThisWorkerPulledAreListed(t *testing.T) {
	d, _ := setup(t)
	dk, _ := fakeDocker(t, rule{prefix: "image inspect --format {{.Size}}", out: "5"}, rule{prefix: "image inspect", out: "sha256:x"})
	d.Docker = dk // no runner image set: only service images are looked at
	items, err := imageItems(context.Background(), d)
	if err != nil || len(items) != 0 {
		t.Fatalf("nothing was pulled by the worker, so nothing is listed: %+v %v", items, err)
	}
	d.State.AddPulledImage("mysql:8")
	if items, _ = imageItems(context.Background(), d); len(items) != 1 || items[0].ID != "mysql:8" || items[0].Kind != KindServiceImage {
		t.Fatalf("the image the worker pulled: %+v", items)
	}
}

func TestClearKindImagesRemovesWithoutForceAndKeepsWhatDockerRefuses(t *testing.T) {
	d, _ := setup(t)
	rs := append([]rule{
		{prefix: "image rm agent-farm-runner:old", fail: "Error response from daemon: conflict: unable to delete (must be forced) - image is being used by stopped container"},
		{prefix: "image rm sha256:dang1", out: "Deleted: sha256:dang1"},
		{prefix: "image rm redis:7", out: "Untagged: redis:7"},
	}, imageRules()...)
	dk, calls := fakeDocker(t, rs...)
	d.Docker, d.Image, d.BrowserImage = dk, "agent-farm-runner:cur", "agent-farm-runner:cur-browser"
	d.State.AddPulledImage("redis:7")
	container.HoldImage("agent-farm-runner:held")

	done, freed := ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageImages)
	if !done || freed != 2000 {
		t.Fatalf("a refusal finishes the clear: done=%v freed=%d", done, freed)
	}
	c := calls()
	for _, want := range []string{"image rm agent-farm-runner:old", "image rm sha256:dang1", "image rm redis:7"} {
		if !strings.Contains(c, want+"\n") {
			t.Errorf("missing %q in:\n%s", want, c)
		}
	}
	for _, bad := range []string{"rm -f", "-f ", "agent-farm-runner:cur\n", "agent-farm-runner:held\n", "agent-farm-runner:used\n", "postgres:16\n", "prune"} {
		if strings.Contains(strings.ReplaceAll(c, "image rm agent-farm-runner:old\n", ""), "image rm "+strings.TrimSpace(bad)) || (bad == "prune" && strings.Contains(c, "prune")) {
			t.Errorf("forbidden %q in:\n%s", bad, c)
		}
	}
	if got, _ := d.State.PulledImages(); len(got) != 0 {
		t.Errorf("a removed service image is forgotten: %v", got)
	}
}

func TestClearKindDockerDownStaysOpen(t *testing.T) {
	d, p := setup(t)
	dk, calls := fakeDocker(t, rule{prefix: "", fail: "Cannot connect to the Docker daemon. Is the docker daemon running on this host?"})
	d.Docker, d.Image = dk, "agent-farm-runner:cur"
	_ = p
	for _, k := range []string{protocol.StorageContainers, protocol.StorageImages, protocol.StorageBuildCache} {
		if done, _ := ClearKind(context.Background(), d, &gitx.Git{}, k); done {
			t.Errorf("%s: Docker down keeps the clear open", k)
		}
	}
	if strings.Contains(calls(), "rm ") {
		t.Errorf("nothing is removed: %s", calls())
	}
	d.Docker = nil
	if done, _ := ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageImages); done {
		t.Error("no docker at all also stays open")
	}
}

func TestClearKindContainersLeavesActiveAndLostRunningAlone(t *testing.T) {
	d, _ := setup(t)
	d.State.PutStep(state.Step{StepID: 1, Attempt: 1, Status: state.StatusRunning, Network: "farm-1-1"})
	dk, calls := fakeDocker(t,
		rule{prefix: psRule, out: "c-live|step-1|1|1|\nc-old|step-2|2|1|\nc-svc|svc-3|3|1|db\nc-lost|step-4|4|1|"},
		rule{prefix: inspectState + "c-lost", out: `{"Running":true}`},
		rule{prefix: inspectState + "c-svc", out: `{"Running":true}`},
		rule{prefix: inspectState, out: `{"Running":false}`},
		rule{prefix: "network ls", out: "n1|farm-1-1\nn2|farm-9-1"},
	)
	d.Docker = dk
	if done, _ := ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageContainers); !done {
		t.Fatal("finished")
	}
	c := calls()
	for _, want := range []string{"rm -f -v c-old", "rm -f -v c-svc", "network rm farm-9-1"} {
		if !strings.Contains(c, want) {
			t.Errorf("missing %q in:\n%s", want, c)
		}
	}
	for _, bad := range []string{"c-live", "c-lost", "network rm farm-1-1"} {
		if strings.Contains(strings.ReplaceAll(c, "inspect --format {{json .State}} c-lost", ""), "rm "+bad) || strings.Contains(c, "-v "+bad) {
			t.Errorf("must not touch %q:\n%s", bad, c)
		}
	}
}

func TestClearKindBuildCachePrunesOnce(t *testing.T) {
	d, _ := setup(t)
	dk, calls := fakeDocker(t, rule{prefix: "system df", out: `{"Type":"Images","Reclaimable":"1GB (10%)","TotalCount":"3"}` + "\n" + `{"Type":"Build Cache","Reclaimable":"1.788GB (100%)","TotalCount":"9"}`})
	d.Docker = dk
	done, freed := ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageBuildCache)
	if !done || freed != 1788000000 || strings.Count(calls(), "builder prune -a -f\n") != 1 {
		t.Fatalf("done=%v freed=%d calls:\n%s", done, freed, calls())
	}
	if strings.Contains(calls(), "system prune") || strings.Contains(calls(), "image prune") {
		t.Errorf("only the builder is pruned:\n%s", calls())
	}
}

// A prune that runs out of time is not started again at every heartbeat.
func TestClearKindBuildCacheTimeoutFinishes(t *testing.T) {
	d, _ := setup(t)
	bin := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncase \"$1\" in builder) exec sleep 5;; esac\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.Docker = &container.Docker{Bin: bin}
	old := builderPruneTime
	builderPruneTime = 50 * time.Millisecond
	defer func() { builderPruneTime = old }()
	if done, freed := ClearKind(context.Background(), d, &gitx.Git{}, protocol.StorageBuildCache); !done || freed != 0 {
		t.Fatalf("done=%v freed=%d", done, freed)
	}
}

func TestPlanManualListsServiceAndDanglingImages(t *testing.T) {
	d, _ := setup(t)
	dk, _ := fakeDocker(t, imageRules()...)
	d.Docker, d.Image, d.BrowserImage = dk, "agent-farm-runner:cur", "agent-farm-runner:cur-browser"
	d.State.AddPulledImage("redis:7")
	items, err := Plan(context.Background(), d, Options{Manual: true})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, it := range items {
		kinds[it.Kind]++
	}
	if kinds[KindImage] != 1 || kinds[KindDangling] != 1 || kinds[KindServiceImage] != 1 {
		t.Fatalf("kinds: %v", kinds)
	}
	items, _ = Plan(context.Background(), d, Options{})
	for _, it := range items {
		if it.Kind == KindImage || it.Kind == KindDangling || it.Kind == KindServiceImage {
			t.Error("the daily clean never removes images")
		}
	}
}
