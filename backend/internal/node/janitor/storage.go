package janitor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/sysinfo"
	"agent-farm/internal/protocol"
)

// The disk of the whole worker (protocol revision 13): what each protocol.StorageKinds
// kind takes, and the clear of a kind. The file kinds are measured by ScanCache (the same
// walk as the project cache); ScanDocker measures the Docker kinds. Every Docker call has
// a timeout, and the scan never runs in a heartbeat.

const (
	dockerCallTimeout = 30 * time.Second
	buildCacheTimeout = 2 * time.Minute // docker system df is slow on a full machine
)

// builderPruneTime is how long a prune of the build cache may take (a test shortens it).
var builderPruneTime = 10 * time.Minute

var stepLogRe = regexp.MustCompile(`^([0-9]{1,18})-([0-9]{1,9})\.log$`)

// BuildCacheFunc gives the size and the record count of Docker's build cache, and false
// when it could not be read. The daemon caches the answer: docker system df is slow.
type BuildCacheFunc func(ctx context.Context) (bytes, count int64, ok bool)

func callCtx(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, d)
}

// imageItems lists the images a clear of the kind "images" (and `farm-node clean`) may
// remove, with their sizes: the old runner images (not the current runner, browser or
// OpenCode image), the untagged images the farm built, and the service images this worker
// pulled. An image that a step holds or a container uses is not listed. A ref of a
// service image that Docker says is gone is dropped from state.db. An error means Docker
// did not answer, so the list is not known.
func imageItems(ctx context.Context, d Deps) ([]Item, error) {
	inUse, err := d.Docker.ImagesInUse(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, u := range inUse {
		used[strings.TrimSpace(u)] = true
	}
	var items []Item
	add := func(kind, ref, reason string) {
		if used[ref] || container.ImageHeld(ref) {
			return
		}
		n, _ := d.Docker.ImageBytes(ctx, ref)
		items = append(items, Item{Kind: kind, Name: ref, ID: ref, Bytes: n, Reason: reason})
	}
	if d.Image != "" {
		imgs, err := d.Docker.Images(ctx, container.RunnerRepo)
		if err != nil {
			return nil, err
		}
		for _, im := range imgs {
			if im == d.Image || im == d.BrowserImage || im == d.OpenCodeImage || im == "" || strings.HasSuffix(im, ":<none>") {
				continue
			}
			reason := "an older runner image"
			if strings.HasSuffix(im, "-browser") {
				reason = "a browser image that is not in use"
			}
			if strings.HasSuffix(im, "-opencode") {
				reason = "an OpenCode image that is not in use"
			}
			add(KindImage, im, reason)
		}
		dang, err := d.Docker.DanglingRunnerImages(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range dang {
			add(KindDangling, strings.TrimSpace(id), "an untagged runner image")
		}
	}
	pulled, _ := d.State.PulledImages()
	for _, ref := range pulled {
		ok, err := d.Docker.ImageExists(ctx, ref)
		if err != nil {
			return nil, err
		}
		if !ok {
			_ = d.State.DropPulledImage(ref) // Docker says it is gone
			continue
		}
		add(KindServiceImage, ref, "a service image this worker pulled")
	}
	return items, nil
}

// ScanDocker measures the Docker kinds. A kind Docker could not answer for is left out
// (the farm shows it as not measured); a kind with nothing is there with count 0.
func ScanDocker(ctx context.Context, d Deps, buildCache BuildCacheFunc) []protocol.StorageItem {
	if d.Docker == nil {
		return nil
	}
	var out []protocol.StorageItem
	cctx, cancel := callCtx(ctx, dockerCallTimeout)
	cs, ns, cOK, nOK := dockerLeftovers(cctx, d, false)
	if cOK && nOK {
		var bytes int64
		if sizes, err := d.Docker.ContainerBytes(cctx, d.Paths.Home); err == nil {
			for _, c := range cs {
				bytes += sizes[c.ID]
			}
		}
		out = append(out, protocol.StorageItem{Kind: protocol.StorageContainers, Bytes: bytes, Count: int64(len(cs) + len(ns))})
	}
	cancel()
	ictx, cancel := callCtx(ctx, 2*dockerCallTimeout)
	if imgs, err := imageItems(ictx, d); err == nil {
		out = append(out, protocol.StorageItem{Kind: protocol.StorageImages, Bytes: Total(imgs), Count: int64(len(imgs))})
	}
	cancel()
	if buildCache != nil {
		if b, n, ok := buildCache(ctx); ok {
			out = append(out, protocol.StorageItem{Kind: protocol.StorageBuildCache, Bytes: b, Count: n})
		}
	}
	return out
}

// activeSteps names the steps that run or are being cleaned up, as "<id>-<attempt>"; nil
// when state.db does not say.
func activeSteps(d Deps) map[string]bool {
	running, err := d.State.Active()
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for _, r := range running {
		out[stepKey(r.StepID, r.Attempt)] = true
	}
	return out
}

func stepKey(id int64, attempt int) string { return fmt.Sprintf("%d-%d", id, attempt) }

// stepLogs lists the step logs (regular files with a valid name) of steps that do not run.
func stepLogs(d Deps) (names []string, sizes []int64) {
	active := activeSteps(d)
	entries, _ := os.ReadDir(d.Paths.StepLogsDir())
	for _, e := range entries {
		m := stepLogRe.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() || active[m[1]+"-"+m[2]] {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		names = append(names, e.Name())
		sizes = append(sizes, fi.Size())
	}
	return names, sizes
}

// ClearKind does a clear of one kind on the whole worker. The list is made now, not when
// the report was. It keeps the guards of ClearCache: a mirror a step holds stays (done is
// false: tried again), nothing is removed when the active steps are not known, a link is
// never followed, only valid names are touched. For the Docker kinds, done is false when
// Docker does not answer; an image Docker refuses to remove is left (no retry).
func ClearKind(ctx context.Context, d Deps, git *gitx.Git, kind string) (done bool, freed int64) {
	switch kind {
	case protocol.StorageMirrors:
		done = true
		entries, _ := os.ReadDir(d.Paths.CacheGitDir())
		for _, e := range entries {
			if !e.Type().IsDir() || !protocol.ValidMirrorName(e.Name()) {
				continue
			}
			f, busy := removeMirror(d, git, e.Name())
			freed += f
			if busy {
				done = false
			}
		}
		return done, freed
	case protocol.StorageSteps:
		return clearStepFolders(d, func(int64) bool { return true })
	case protocol.StorageLogs:
		active := activeSteps(d)
		if active == nil {
			return false, 0 // what runs is not known: try again
		}
		names, sizes := stepLogs(d)
		for i, n := range names {
			// read again: a step is recorded before its log is made
			if fresh := activeSteps(d); fresh == nil || fresh[strings.TrimSuffix(n, ".log")] {
				continue
			}
			if os.Remove(filepath.Join(d.Paths.StepLogsDir(), n)) == nil {
				freed += sizes[i]
			}
		}
		pruneRows(d)
		return true, freed
	case protocol.StorageContainers:
		return clearContainers(ctx, d)
	case protocol.StorageImages:
		return clearImages(ctx, d)
	case protocol.StorageBuildCache:
		if d.Docker == nil {
			return false, 0
		}
		bctx, cancelSize := callCtx(ctx, buildCacheTimeout)
		before, _, _ := d.Docker.BuildCache(bctx)
		cancelSize()
		pctx, cancel := callCtx(ctx, builderPruneTime)
		defer cancel()
		if err := d.Docker.BuilderPrune(pctx); err != nil {
			if pctx.Err() != nil && ctx.Err() == nil {
				// it ran out of time: not started again by itself, the row shows what is left
				return true, 0
			}
			if container.IsDaemonDown(err) {
				return false, 0
			}
			return true, 0 // Docker refused: the row stays
		}
		return true, before
	}
	return true, 0
}

// removeMirror removes one mirror (by a valid name) unless a step holds it.
func removeMirror(d Deps, git *gitx.Git, name string) (freed int64, busy bool) {
	before := sysinfo.DirBytes(filepath.Join(d.Paths.CacheGitDir(), name))
	removed, busy, _ := git.RemoveMirror(d.Paths.CacheGitDir(), name)
	if removed {
		freed = before
	}
	return freed, busy
}

// clearStepFolders removes the kept folders of the steps that want accepts and that do
// not run. done is false when the active steps are not known.
func clearStepFolders(d Deps, want func(id int64) bool) (done bool, freed int64) {
	// the folders first, then the running steps: a step is recorded before its folder
	// is made, so a folder in this list that runs is in the list read after it
	works, _ := os.ReadDir(d.Paths.WorkDir())
	active := activeDirs(d)
	if active == nil {
		return false, 0
	}
	for _, e := range works {
		id, ok := stepDirID(e.Name())
		if !ok || !want(id) || !e.Type().IsDir() || active[e.Name()] { // a link has no IsDir
			continue
		}
		p := filepath.Join(d.Paths.WorkDir(), e.Name())
		n := sysinfo.DirBytes(p)
		if forceRemove(p) == nil {
			freed += n
		}
	}
	pruneRows(d)
	return true, freed
}

func clearContainers(ctx context.Context, d Deps) (done bool, freed int64) {
	if d.Docker == nil {
		return false, 0
	}
	lctx, cancel := callCtx(ctx, dockerCallTimeout)
	cs, ns, cOK, nOK := dockerLeftovers(lctx, d, false)
	cancel()
	if !cOK || !nOK {
		return false, 0
	}
	for _, c := range cs {
		rctx, cancel := callCtx(ctx, dockerCallTimeout)
		err := d.Docker.Remove(rctx, c.ID)
		cancel()
		if container.IsDaemonDown(err) {
			return false, freed
		}
	}
	for _, n := range ns {
		rctx, cancel := callCtx(ctx, dockerCallTimeout)
		err := d.Docker.NetworkRemove(rctx, n.ID)
		cancel()
		if container.IsDaemonDown(err) {
			return false, freed
		}
	}
	return true, freed
}

func clearImages(ctx context.Context, d Deps) (done bool, freed int64) {
	if d.Docker == nil {
		return false, 0
	}
	lctx, cancel := callCtx(ctx, 2*dockerCallTimeout)
	items, err := imageItems(lctx, d)
	cancel()
	if err != nil {
		return false, 0
	}
	for _, it := range items {
		if container.ImageHeld(it.ID) { // a step took it since the list was made
			continue
		}
		rctx, cancel := callCtx(ctx, dockerCallTimeout)
		err := d.Docker.RemoveImageSafe(rctx, it.ID)
		cancel()
		switch {
		case err == nil:
			freed += it.Bytes
		case container.IsDaemonDown(err):
			return false, freed
		}
		// a refusal (a container uses it) is not retried: the item stays listed
		if it.Kind == KindServiceImage && (err == nil || container.IsNoSuchObject(err)) {
			_ = d.State.DropPulledImage(it.ID)
		}
	}
	return true, freed
}
