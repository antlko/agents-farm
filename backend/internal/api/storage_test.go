package api_test

import (
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

// The disk of a whole worker (protocol revision 13): the report of what each kind takes
// and the request to clear a kind.

func (e *env) storage(id int64) dto.WorkerStorage {
	var out dto.WorkerStorage
	e.call("GET", "/api/workers/"+itoa(id)+"/storage", nil, 200, &out)
	return out
}

func storageReport(cleared []int64, items ...protocol.StorageItem) *protocol.CacheReport {
	return &protocol.CacheReport{Mirrors: []protocol.CacheMirror{}, Steps: []protocol.CacheStep{}, Cleared: cleared, Storage: items}
}

func item(kind string, bytes, count int64) protocol.StorageItem {
	return protocol.StorageItem{Kind: kind, Bytes: bytes, Count: count}
}

func clearKinds(e *env, id int64, kinds ...string) dto.WorkerStorage {
	var out dto.WorkerStorage
	e.call("POST", "/api/workers/"+itoa(id)+"/storage/clear", dto.StorageClear{Kinds: kinds}, 200, &out)
	return out
}

func TestStorageShowsTheReportInTheOrderOfTheKinds(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("vm")
	if s := e.storage(w.id); len(s.Items) != 0 || s.ReportedAt != nil || s.UpdateRequired || s.Items == nil {
		t.Fatalf("before a report: %+v", s)
	}
	w.beatCache(storageReport(nil, item(protocol.StorageBuildCache, 900, 5), item(protocol.StorageMirrors, 100, 2), item(protocol.StorageImages, 0, 0)))
	s := e.storage(w.id)
	if len(s.Items) != 3 || s.Items[0].Kind != "mirrors" || s.Items[1].Kind != "images" || s.Items[2].Kind != "build_cache" || s.Bytes != 1000 || !s.DockerMeasured || !s.Online || s.ReportedAt == nil {
		t.Fatalf("%+v", s)
	}
	// Docker down: its kinds are absent, not zero
	w.beatCache(storageReport(nil, item(protocol.StorageMirrors, 100, 2)))
	if s := e.storage(w.id); s.DockerMeasured || len(s.Items) != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestStorageReportIsNotTrusted(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("vm")
	w.beatCache(storageReport(nil,
		item("bogus", 5, 5), item(protocol.StorageLogs, -7, -1), item(protocol.StorageLogs, 3, 3),
		item(protocol.StorageSteps, 1<<62, 1<<62)))
	s := e.storage(w.id)
	if len(s.Items) != 2 || s.Items[0].Kind != "steps" || s.Items[0].Bytes != 1<<50 || s.Items[0].Count != 1<<50 || s.Items[1].Kind != "logs" || s.Items[1].Bytes != 0 || s.Items[1].Count != 0 {
		t.Fatalf("unknown kinds and repeats are dropped, sizes clamped: %+v", s.Items)
	}
}

func TestClearStorageIsStoredOncePerKindAndSentUntilAcknowledged(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("vm")
	w.beatCache(storageReport(nil, item(protocol.StorageMirrors, 100, 2), item(protocol.StorageImages, 50, 1)))
	s := clearKinds(e, w.id, "images", "images", "mirrors")
	if !s.Items[0].Pending || !s.Items[1].Pending {
		t.Fatalf("%+v", s)
	}
	clearKinds(e, w.id, "images") // a second click changes nothing
	hb := w.beatCache(nil)
	if len(hb.CacheClears) != 2 {
		t.Fatalf("one clear per kind: %+v", hb.CacheClears)
	}
	kinds := map[string]int64{}
	for _, c := range hb.CacheClears {
		if len(c.Mirrors) != 0 || len(c.Steps) != 0 || c.Mirrors == nil {
			t.Errorf("a kind clear carries no names: %+v", c)
		}
		kinds[c.Kind] = c.ID
	}
	if kinds["images"] == 0 || kinds["mirrors"] == 0 {
		t.Fatalf("%v", kinds)
	}
	// one is done: only it is acknowledged
	w.beatCache(storageReport([]int64{kinds["images"]}, item(protocol.StorageMirrors, 100, 2), item(protocol.StorageImages, 0, 0)))
	hb = w.beatCache(nil)
	if len(hb.CacheClears) != 1 || hb.CacheClears[0].Kind != "mirrors" {
		t.Fatalf("%+v", hb.CacheClears)
	}
	if s := e.storage(w.id); s.Items[0].Pending != true || s.Items[1].Pending {
		t.Fatalf("%+v", s.Items)
	}
	// and it can be asked for again
	if s := clearKinds(e, w.id, "images"); !s.Items[1].Pending {
		t.Fatalf("%+v", s.Items)
	}
}

func TestClearStorageWaitsForAnOfflineWorker(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("vm")
	w.beatCache(storageReport(nil, item(protocol.StorageBuildCache, 100, 2)))
	e.k.Clock.Advance(time.Hour)
	if s := clearKinds(e, w.id, "build_cache"); s.Online || !s.Items[0].Pending {
		t.Fatalf("%+v", s)
	}
	if hb := w.beatCache(nil); len(hb.CacheClears) != 1 || hb.CacheClears[0].Kind != "build_cache" {
		t.Fatalf("it is still there when the worker is back: %+v", hb.CacheClears)
	}
}

func TestClearStorageRefusesWhatItShould(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("vm")
	path := "/api/workers/" + itoa(w.id) + "/storage/clear"
	for _, kinds := range [][]string{nil, {}, {"bogus"}, {"images", "bogus"}} {
		var eb dto.ErrorBody
		e.call("POST", path, dto.StorageClear{Kinds: kinds}, 400, &eb)
		if eb.Error != dto.ErrInvalid || eb.Fields["kinds"] == "" {
			t.Errorf("%v: %+v", kinds, eb)
		}
	}
	if hb := w.beatCache(nil); len(hb.CacheClears) != 0 {
		t.Fatalf("a refused request stored a clear: %+v", hb.CacheClears)
	}
	e.mustStatus(e.browser("GET", "/api/workers/99999/storage", nil), 404)
	e.mustStatus(e.browser("POST", "/api/workers/99999/storage/clear", dto.StorageClear{Kinds: []string{"images"}}), 404)
	// session and origin rules of the other worker routes
	e.mustStatus(e.req(w.http, "GET", "/api/workers/"+itoa(w.id)+"/storage", nil, map[string]string{"Authorization": ""}), 401)
	e.mustStatus(e.req(e.web, "POST", path, dto.StorageClear{Kinds: []string{"images"}}, map[string]string{"Origin": "https://evil.example"}), 403)
	e.mustStatus(w.call("POST", path, dto.StorageClear{Kinds: []string{"images"}}), 403)
}

func TestAKindClearIsNeverSentToAnOlderWorker(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	old := e.newWorker("old")
	e.mustStatus(old.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 4, RAMTotalMB: 8000, Slots: 1, Revision: 12,
		Capabilities: []string{"docker"}}), 200)
	if s := e.storage(old.id); !s.UpdateRequired || len(s.Items) != 0 {
		t.Fatalf("%+v", s)
	}
	var eb dto.ErrorBody
	e.call("POST", "/api/workers/"+itoa(old.id)+"/storage/clear", dto.StorageClear{Kinds: []string{"images"}}, 409, &eb)
	if eb.Error != dto.ErrWorkerUpdateRequired {
		t.Fatalf("%+v", eb)
	}
	// even a kind clear stored before the worker was downgraded is held back
	e.k.St.Q().AddKindClear(e.k.Ctx, old.id, "images", time.Now())
	if hb := old.beatCache(nil); len(hb.CacheClears) != 0 || hb.CacheClears == nil {
		t.Fatalf("%+v", hb.CacheClears)
	}
}

// The file cache inside the free memory (revision 13): absent stays absent, 0 stays 0,
// a value is kept and a wrong one is cut to the free memory.
func TestWorkerMemoryCacheIsAbsentZeroOrAValue(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	w := e.newWorker("vm")
	beat := func(cache *int) dto.Worker {
		e.mustStatus(w.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready", RAMFreeMB: 9000, RAMCacheMB: cache, DiskFreeMB: 50000, Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{}}), 200)
		var wk dto.Worker
		e.mustStatus(e.browser("GET", "/api/workers/"+itoa(w.id), nil), 200).JSON(&wk)
		return wk
	}
	num := func(n int) *int { return &n }
	if wk := beat(nil); wk.RAMCacheMB != nil || *wk.RAMFreeMB != 9000 {
		t.Fatalf("an older worker or macOS: %+v", wk)
	}
	if wk := beat(num(0)); wk.RAMCacheMB == nil || *wk.RAMCacheMB != 0 {
		t.Fatalf("0 is not the same as absent: %v", wk.RAMCacheMB)
	}
	if wk := beat(num(5200)); wk.RAMCacheMB == nil || *wk.RAMCacheMB != 5200 {
		t.Fatalf("%v", wk.RAMCacheMB)
	}
	if wk := beat(num(-4)); *wk.RAMCacheMB != 0 {
		t.Fatalf("negative: %v", *wk.RAMCacheMB)
	}
	if wk := beat(num(90000)); *wk.RAMCacheMB != 9000 {
		t.Fatalf("more than the free memory: %v", *wk.RAMCacheMB)
	}
}
