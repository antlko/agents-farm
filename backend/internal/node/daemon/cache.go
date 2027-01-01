package daemon

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/janitor"
	"agent-farm/internal/protocol"
)

// The worker's cache for the farm (protocol revision 8): a report of what is kept on
// disk, sent in a heartbeat only now and then, and the clears the farm asks for.
//
// The disk is measured in a goroutine, never in the heartbeat. A report is made after
// the start, after a step ended, after a clear or a clean, and at the latest every
// protocol.CacheReportEveryS seconds. A clear is remembered by its id until the farm
// stops sending it: while it waits for a mirror that a step holds it stays in todo,
// when finished it is in done, and every report names the ids in done. The ids in done
// are kept in state.db so a restart does not apply a clear a second time.

const (
	cacheMinGap     = 30 * time.Second // a step end does not start a scan sooner than this after the last
	buildCacheTTL   = time.Hour        // docker system df can be slow: read it at most this often (after a clear: at once)
	buildCacheRetry = 5 * time.Minute  // after a failed read
	keyCacheDone    = "cache_cleared"  // state.db: JSON list of finished clear ids
	maxCacheDone    = 200
)

type cacheState struct {
	mu       sync.Mutex
	loaded   bool
	scanning bool
	again    bool
	want     bool // a step ended since the last scan
	ready    *protocol.CacheReport
	last     time.Time // when the last scan ended (zero: none yet)
	todo     map[int64]protocol.CacheClear
	done     map[int64]bool
	clearing bool
	// the build cache, read with docker system df (slow): see buildCache
	bcAt    time.Time
	bcBytes int64
	bcCount int64
	bcOK    bool
	bcStale bool // a clear ran since: read it again
}

// cacheLoad reads the ids of finished clears from state.db, once.
func (d *Daemon) cacheLoad() {
	c := &d.cache
	if c.loaded {
		return
	}
	c.loaded = true
	c.todo, c.done = map[int64]protocol.CacheClear{}, map[int64]bool{}
	if v, ok, _ := d.State.Get(keyCacheDone); ok {
		var ids []int64
		if json.Unmarshal([]byte(v), &ids) == nil {
			for _, id := range ids {
				c.done[id] = true
			}
		}
	}
}

// cacheSaveLocked writes the finished ids (at most maxCacheDone, the newest).
func (d *Daemon) cacheSaveLocked() {
	ids := d.cacheDoneLocked()
	if len(ids) > maxCacheDone {
		ids = ids[len(ids)-maxCacheDone:]
	}
	b, _ := json.Marshal(ids)
	_ = d.State.Set(keyCacheDone, string(b))
}

func (d *Daemon) cacheDoneLocked() []int64 {
	ids := make([]int64, 0, len(d.cache.done))
	for id := range d.cache.done {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// cacheScan starts a scan in the background (one at a time; one asked for while
// another runs follows it).
func (d *Daemon) cacheScan(ctx context.Context) {
	c := &d.cache
	c.mu.Lock()
	d.cacheLoad()
	if c.scanning {
		c.again = true
		c.mu.Unlock()
		return
	}
	c.scanning, c.want = true, false
	c.mu.Unlock()
	go func() {
		for ctx.Err() == nil {
			c.mu.Lock()
			ids := d.cacheDoneLocked()
			c.mu.Unlock()
			rep := janitor.ScanCache(d.janitorDeps())
			if d.Docker != nil {
				rep.Storage = append(rep.Storage, janitor.ScanDocker(ctx, d.janitorDockerDeps(), d.buildCache)...)
			}
			rep.Cleared = ids
			c.mu.Lock()
			c.ready, c.last = &rep, d.Now()
			if !c.again {
				c.scanning = false
				c.mu.Unlock()
				return
			}
			c.again = false
			c.mu.Unlock()
		}
		c.mu.Lock()
		c.scanning = false
		c.mu.Unlock()
	}()
}

func (d *Daemon) janitorDeps() janitor.Deps {
	return janitor.Deps{Paths: d.Paths, Cfg: d.config(), State: d.State, Now: d.Now()}
}

// janitorDockerDeps are the deps of the Docker kinds: the images that stay (the current
// runner, the browser and the OpenCode image) are those `clean` keeps.
func (d *Daemon) janitorDockerDeps() janitor.Deps {
	jd := d.janitorDeps()
	jd.Docker, jd.Image = d.Docker, d.image()
	if d.config().Runner.Browser {
		jd.BrowserImage = d.browserImage()
	}
	if doctor.UsesOpenCode(d.config()) {
		jd.OpenCodeImage = doctor.OpenCodeImage(d.config())
	}
	return jd
}

// buildCache gives the size of Docker's build cache. docker system df is slow, so the
// last answer is reused for an hour (five minutes after a failure) unless a clear ran.
func (d *Daemon) buildCache(ctx context.Context) (bytes, count int64, ok bool) {
	c := &d.cache
	c.mu.Lock()
	ttl := buildCacheTTL
	if !c.bcOK {
		ttl = buildCacheRetry
	}
	if !c.bcAt.IsZero() && !c.bcStale && d.Now().Sub(c.bcAt) < ttl {
		b, n, ok := c.bcBytes, c.bcCount, c.bcOK
		c.mu.Unlock()
		return b, n, ok
	}
	c.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	b, n, err := d.Docker.BuildCache(cctx)
	c.mu.Lock()
	c.bcAt, c.bcBytes, c.bcCount, c.bcOK, c.bcStale = d.Now(), b, n, err == nil, false
	c.mu.Unlock()
	return b, n, err == nil
}

// cacheStepEnded notes that a step ended: the next heartbeat after the gap starts a scan.
func (d *Daemon) cacheStepEnded() {
	d.cache.mu.Lock()
	d.cache.want = true
	d.cache.mu.Unlock()
}

// cacheForHeartbeat returns the report to send now, or nil. It starts a scan when one is
// due; the result goes in a later heartbeat.
func (d *Daemon) cacheForHeartbeat(ctx context.Context) *protocol.CacheReport {
	c := &d.cache
	c.mu.Lock()
	d.cacheLoad()
	rep := c.ready
	c.ready = nil
	since := d.Now().Sub(c.last)
	due := c.last.IsZero() || since >= protocol.CacheReportEveryS*time.Second || (c.want && since >= cacheMinGap)
	scanning := c.scanning
	c.mu.Unlock()
	if due && !scanning {
		d.cacheScan(ctx)
	}
	return rep
}

// cacheUnsent puts back a report that no heartbeat carried (unless a newer one is ready).
func (d *Daemon) cacheUnsent(rep *protocol.CacheReport) {
	if rep == nil {
		return
	}
	d.cache.mu.Lock()
	if d.cache.ready == nil {
		d.cache.ready = rep
	}
	d.cache.mu.Unlock()
}

// cacheTake handles the clears of a heartbeat answer: the ones that are new are queued
// and worked off in the background; one the worker already finished is reported again
// (its acknowledgement was lost); a finished one the farm no longer sends has been acknowledged.
func (d *Daemon) cacheTake(ctx context.Context, list []protocol.CacheClear) {
	c := &d.cache
	c.mu.Lock()
	d.cacheLoad()
	if len(list) > protocol.MaxCacheClears {
		list = list[:protocol.MaxCacheClears]
	}
	sent := map[int64]bool{}
	resend, changed := false, false
	for _, cl := range list {
		if cl.ID < 1 {
			continue
		}
		sent[cl.ID] = true
		if c.done[cl.ID] {
			resend = true
			continue
		}
		c.todo[cl.ID] = cl
	}
	for id := range c.done {
		if !sent[id] {
			delete(c.done, id)
			changed = true
		}
	}
	for id := range c.todo { // the farm gave it up (an old one, a canceled one)
		if !sent[id] {
			delete(c.todo, id)
		}
	}
	if changed {
		d.cacheSaveLocked()
	}
	start := len(c.todo) > 0 && !c.clearing
	if start {
		c.clearing = true
	}
	c.mu.Unlock()
	if resend {
		d.cacheScan(ctx)
	}
	if start {
		go d.cacheClearPass(ctx)
	}
}

// cacheClearPass tries every open clear once. What a step holds stays for the next pass
// (the next heartbeat).
func (d *Daemon) cacheClearPass(ctx context.Context) {
	c := &d.cache
	c.mu.Lock()
	todo := make([]protocol.CacheClear, 0, len(c.todo))
	for _, cl := range c.todo {
		todo = append(todo, cl)
	}
	c.mu.Unlock()
	sort.Slice(todo, func(i, j int) bool { return todo[i].ID < todo[j].ID })
	finished := false
	for _, cl := range todo {
		if ctx.Err() != nil {
			break
		}
		var done bool
		var freed int64
		if cl.Kind != "" {
			done, freed = janitor.ClearKind(ctx, d.janitorDockerDeps(), d.Git, cl.Kind)
			c.mu.Lock()
			c.bcStale = true
			c.mu.Unlock()
		} else {
			done, freed = janitor.ClearCache(d.janitorDeps(), d.Git, cl)
		}
		if freed > 0 {
			d.Log.Info("cache cleared on the farm's request", "id", cl.ID, "freed_mb", freed>>20)
		}
		if !done {
			continue
		}
		c.mu.Lock()
		if _, open := c.todo[cl.ID]; open {
			delete(c.todo, cl.ID)
			c.done[cl.ID] = true
			d.cacheSaveLocked()
			finished = true
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	c.clearing = false
	c.mu.Unlock()
	if finished {
		d.cacheScan(ctx) // the report that follows carries the ids and the new sizes
	}
}
