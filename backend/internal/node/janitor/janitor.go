// Package janitor cleans the worker's temporary things (spec 7.1 retention,
// 7.6 `clean`): finished step folders, old step logs, the git cache, and
// leftover containers and networks. The same plan feeds `farm-node clean`
// (which shows it first) and the daemon's automatic run.
package janitor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/state"
	"agent-farm/internal/node/sysinfo"
)

// Kinds of item.
const (
	KindWork      = "step folder"
	KindLog       = "step log"
	KindCache     = "git cache"
	KindContainer = "container"
	KindNetwork   = "network"
	KindImage     = "old runner image"
	// KindDangling is an untagged image the farm built (label farm.image=runner).
	KindDangling = "untagged image"
	// KindServiceImage is an image of a service that this worker pulled.
	KindServiceImage = "service image"
)

// Item is one thing that can be removed.
type Item struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	ID     string `json:"id,omitempty"` // docker id or image reference
	Bytes  int64  `json:"bytes"`
	Reason string `json:"reason"`
}

// Options select what Plan includes.
type Options struct {
	// Manual is `farm-node clean`: every folder that is not running goes
	// regardless of age, and the git cache goes. Otherwise retention rules apply.
	Manual bool
}

// Deps are the inputs of Plan and Apply.
type Deps struct {
	Paths  config.Paths
	Cfg    config.Config
	State  *state.DB
	Docker *container.Docker // nil: skip Docker items
	Now    time.Time
	Image  string // the current runner image tag
	// BrowserImage is the current browser image tag when the worker is set up
	// for the browser (empty: the browser is off, so a manual clean removes it).
	BrowserImage string
	// OpenCodeImage is the current OpenCode image tag when a profile uses it.
	OpenCodeImage string
}

// Plan lists what would be removed.
func Plan(ctx context.Context, d Deps, o Options) ([]Item, error) {
	running, err := d.State.Active() // includes steps still being cleaned up
	if err != nil {
		return nil, err
	}
	runningDir := map[string]bool{}
	runningStep := map[string]bool{}
	for _, r := range running {
		runningDir[filepath.Base(d.Paths.StepDir(r.StepID, r.Attempt))] = true
		runningStep[fmt.Sprintf("%d-%d", r.StepID, r.Attempt)] = true
	}
	finished, _ := d.State.Finished()
	failed := map[string]state.Step{}
	for _, r := range finished {
		failed[filepath.Base(d.Paths.StepDir(r.StepID, r.Attempt))] = r
	}
	var items []Item

	// step folders
	entries, _ := os.ReadDir(d.Paths.WorkDir())
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "step-") || runningDir[e.Name()] {
			continue
		}
		p := filepath.Join(d.Paths.WorkDir(), e.Name())
		reason := "finished step"
		if !o.Manual {
			keep := time.Duration(d.Cfg.Retention.FailedStepHours) * time.Hour
			ref := mtime(p)
			if r, ok := failed[e.Name()]; ok && r.FinishedUnix > 0 {
				ref = time.Unix(r.FinishedUnix, 0)
			}
			if d.Now.Sub(ref) < keep {
				continue
			}
			reason = fmt.Sprintf("older than %d h", d.Cfg.Retention.FailedStepHours)
		}
		items = append(items, Item{Kind: KindWork, Name: e.Name(), Path: p, Bytes: sysinfo.DirBytes(p), Reason: reason})
	}

	// step logs
	logs, _ := os.ReadDir(d.Paths.StepLogsDir())
	for _, e := range logs {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") || runningStep[strings.TrimSuffix(e.Name(), ".log")] {
			continue
		}
		p := filepath.Join(d.Paths.StepLogsDir(), e.Name())
		if d.Now.Sub(mtime(p)) < time.Duration(d.Cfg.Retention.StepLogDays)*24*time.Hour {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, Item{Kind: KindLog, Name: e.Name(), Path: p, Bytes: fi.Size(), Reason: fmt.Sprintf("older than %d days", d.Cfg.Retention.StepLogDays)})
	}

	// git cache
	if caches, _ := os.ReadDir(d.Paths.CacheGitDir()); len(caches) > 0 {
		over := sysinfo.DiskUsedPercent(d.Paths.Home) > d.Cfg.Retention.CacheMaxDiskPercent
		if o.Manual || over {
			reason := "refetched on demand"
			if over {
				reason = fmt.Sprintf("disk is over %d%% full", d.Cfg.Retention.CacheMaxDiskPercent)
			}
			items = append(items, Item{Kind: KindCache, Name: "cache/git", Path: d.Paths.CacheGitDir(), Bytes: sysinfo.DirBytes(d.Paths.CacheGitDir()), Reason: reason})
		}
	}

	// docker leftovers
	if d.Docker != nil {
		cs, ns, _, _ := dockerLeftovers(ctx, d, o.Manual)
		items = append(items, cs...)
		items = append(items, ns...)
		if o.Manual {
			if imgs, err := imageItems(ctx, d); err == nil {
				items = append(items, imgs...)
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Bytes > items[j].Bytes })
	return items, nil
}

// dockerLeftovers lists the containers and the networks of this worker (by its home label)
// that no active step uses. A running step container is left alone unless manual (its step
// may be one this worker lost track of and the daemon finds again); a running service
// container of a step that is not active is listed: nothing would ever stop it. The active
// steps are read again after the listing, because a step is recorded before its
// containers are made. A failed listing gives nil and false for that part.
func dockerLeftovers(ctx context.Context, d Deps, manual bool) (cs, ns []Item, cOK, nOK bool) {
	running, err := d.State.Active()
	if err != nil {
		return nil, nil, false, false
	}
	runningStep := map[string]bool{}
	for _, r := range running {
		runningStep[fmt.Sprintf("%d-%d", r.StepID, r.Attempt)] = true
	}
	if list, err := d.Docker.ListContainers(ctx, d.Paths.Home); err == nil {
		cOK = true
		if now, err := d.State.Active(); err == nil {
			for _, r := range now {
				runningStep[fmt.Sprintf("%d-%d", r.StepID, r.Attempt)] = true
			}
		} else {
			cOK = false
		}
		for _, c := range list {
			if !cOK || runningStep[fmt.Sprintf("%d-%d", c.Step, c.Attempt)] {
				continue
			}
			if st, err := d.Docker.Inspect(ctx, c.ID); err == nil && st.Running && !manual && c.Service == "" {
				continue
			}
			cs = append(cs, Item{Kind: KindContainer, Name: c.Name, ID: c.ID, Reason: "no running step uses it"})
		}
	}
	if list, err := d.Docker.ListNetworks(ctx, d.Paths.Home); err == nil {
		nOK = true
		now, err := d.State.Active()
		if err != nil {
			nOK = false
			now = running
		}
		for _, n := range list {
			if nOK && !networkInUse(n.Name, now, d.Paths.Home) {
				ns = append(ns, Item{Kind: KindNetwork, Name: n.Name, ID: n.Name, Reason: "no running step uses it"})
			}
		}
	}
	return cs, ns, cOK, nOK
}

func networkInUse(name string, running []state.Step, home string) bool {
	for _, r := range running {
		if r.Network == name {
			return true
		}
	}
	return false
}

func mtime(p string) time.Time {
	fi, err := os.Stat(p)
	if err != nil {
		return time.Now()
	}
	return fi.ModTime()
}

// Total sums the bytes of items.
func Total(items []Item) int64 {
	var n int64
	for _, i := range items {
		n += i.Bytes
	}
	return n
}

// Apply removes the items and returns the bytes freed and the first error.
func Apply(ctx context.Context, d Deps, items []Item) (int64, error) {
	var freed int64
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	for _, it := range items {
		switch it.Kind {
		case KindWork:
			if err := forceRemove(it.Path); err != nil {
				note(err)
				continue
			}
		case KindLog, KindCache:
			if err := os.RemoveAll(it.Path); err != nil {
				note(err)
				continue
			}
			if it.Kind == KindCache {
				_ = os.MkdirAll(it.Path, 0o700)
			}
		case KindContainer:
			if d.Docker == nil {
				continue
			}
			if err := d.Docker.Remove(ctx, it.ID); err != nil {
				note(err)
				continue
			}
		case KindNetwork:
			if d.Docker == nil {
				continue
			}
			if err := d.Docker.NetworkRemove(ctx, it.ID); err != nil {
				note(err)
				continue
			}
		case KindDangling, KindServiceImage:
			if d.Docker == nil {
				continue
			}
			// without -f: Docker refuses an image that a container uses
			if err := d.Docker.RemoveImageSafe(ctx, it.ID); err != nil && !container.IsNoSuchObject(err) {
				note(err)
				continue
			}
			if it.Kind == KindServiceImage {
				_ = d.State.DropPulledImage(it.ID)
			}
		case KindImage:
			if d.Docker == nil {
				continue
			}
			if err := d.Docker.RemoveImage(ctx, it.ID); err != nil {
				note(err)
				continue
			}
		}
		freed += it.Bytes
	}
	pruneRows(d)
	return freed, first
}

// pruneRows drops state.db rows of steps whose log and folder are gone.
func pruneRows(d Deps) {
	rows, _ := d.State.Finished()
	for _, r := range rows {
		if _, err := os.Stat(r.LogPath); err != nil {
			if _, err := os.Stat(r.Dir); err != nil {
				_ = d.State.Forget(r.StepID, r.Attempt)
			}
		}
	}
}

func forceRemove(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
