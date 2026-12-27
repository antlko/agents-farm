package api_test

import (
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// The worker cache: what a project takes on each worker (protocol revision 8) and the
// request to clear it.

func (n *nodeClient) beatCache(rep *protocol.CacheReport) protocol.HeartbeatResponse {
	var hb protocol.HeartbeatResponse
	n.e.mustStatus(n.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready", Steps: []protocol.RunningStep{}, Problems: []protocol.Problem{}, Cache: rep}), 200).JSON(&hb)
	return hb
}

func (e *env) cache(p store.Project) dto.ProjectCache {
	var out dto.ProjectCache
	e.call("GET", "/api/projects/"+itoa(p.ID)+"/cache", nil, 200, &out)
	return out
}

type cacheFixture struct {
	e        *env
	a, b     store.Project
	w        *nodeClient
	stepA    int64
	stepB    int64
	mirrorA  string
	mirrorB  string
	reported protocol.CacheReport
}

// a worker that keeps a mirror and a step folder of two projects
func newCacheFixture(t *testing.T) *cacheFixture {
	e := newEnv(t)
	e.signUp()
	f := &cacheFixture{e: e}
	var ra, rb store.Repository
	f.a, ra = e.k.Project("alpha", nil)
	f.b, rb = e.k.Project("beta", nil)
	ta := e.k.Task(f.a, ra, e.k.DefaultSpec(), nil)
	tb := e.k.Task(f.b, rb, e.k.DefaultSpec(), nil)
	f.stepA, f.stepB = e.k.Steps(ta.ID)[0].ID, e.k.Steps(tb.ID)[0].ID
	f.mirrorA, f.mirrorB = protocol.MirrorName(ra.URL), protocol.MirrorName(rb.URL)
	f.w = e.newWorker("mac")
	f.reported = protocol.CacheReport{
		Mirrors: []protocol.CacheMirror{{Name: f.mirrorA, Bytes: 400}, {Name: f.mirrorB, Bytes: 700}, {Name: protocol.MirrorName("https://other/x.git"), Bytes: 9}},
		Steps:   []protocol.CacheStep{{StepID: f.stepA, Bytes: 50}, {StepID: f.stepB, Bytes: 60}, {StepID: 987654, Bytes: 5}},
		Cleared: []int64{}}
	f.w.beatCache(&f.reported)
	return f
}

func TestCacheShowsOnlyWhatTheProjectTakes(t *testing.T) {
	f := newCacheFixture(t)
	got := f.e.cache(f.a)
	if len(got.Workers) != 1 {
		t.Fatalf("%+v", got)
	}
	w := got.Workers[0]
	if w.Name != "mac" || w.MirrorBytes != 400 || w.StepBytes != 50 || w.Bytes != 450 || !w.Online || w.Pending || w.UpdateRequired || w.ReportedAt == nil {
		t.Fatalf("%+v", w)
	}
	if b := f.e.cache(f.b).Workers[0]; b.Bytes != 760 {
		t.Fatalf("beta: %+v", b)
	}
}

func TestCacheRoutesNeedASessionAndAnOrigin(t *testing.T) {
	f := newCacheFixture(t)
	path := "/api/projects/" + itoa(f.a.ID) + "/cache"
	anon := f.e.req(f.w.http, "GET", path, nil, map[string]string{"Authorization": ""})
	if anon.StatusCode != 401 {
		t.Errorf("GET without a session: %d", anon.StatusCode)
	}
	f.e.mustStatus(f.e.req(f.w.http, "POST", path+"/clear", dto.CacheClear{}, map[string]string{"Authorization": ""}), 401)
	f.e.mustStatus(f.e.req(f.e.web, "POST", path+"/clear", dto.CacheClear{}, map[string]string{"Origin": "https://evil.example"}), 403)
	f.e.mustStatus(f.e.req(f.e.web, "POST", path+"/clear", dto.CacheClear{}, map[string]string{"Origin": ""}), 403)
	// a worker key is not a dashboard session
	f.e.mustStatus(f.w.call("POST", path+"/clear", dto.CacheClear{}), 403) // no dashboard origin, no session
	if r := f.w.beatCache(nil); len(r.CacheClears) != 0 {
		t.Fatalf("a refused request stored a clear: %+v", r.CacheClears)
	}
	f.e.mustStatus(f.e.browser("GET", "/api/projects/99999/cache", nil), 404)
	f.e.mustStatus(f.e.browser("POST", "/api/projects/99999/cache/clear", dto.CacheClear{}), 404)
}

func TestClearCacheIsStoredSentUntilAcknowledgedAndOnlyForThisProject(t *testing.T) {
	f := newCacheFixture(t)
	var after dto.ProjectCache
	f.e.call("POST", "/api/projects/"+itoa(f.a.ID)+"/cache/clear", dto.CacheClear{}, 200, &after)
	if len(after.Workers) != 1 || !after.Workers[0].Pending {
		t.Fatalf("%+v", after)
	}
	hb := f.w.beatCache(nil)
	if len(hb.CacheClears) != 1 {
		t.Fatalf("%+v", hb.CacheClears)
	}
	c := hb.CacheClears[0]
	if len(c.Mirrors) != 1 || c.Mirrors[0] != f.mirrorA || len(c.Steps) != 1 || c.Steps[0] != f.stepA {
		t.Fatalf("it must name only this project's copy and steps, not another's: %+v", c)
	}
	// clicking again changes nothing
	f.e.call("POST", "/api/projects/"+itoa(f.a.ID)+"/cache/clear", dto.CacheClear{}, 200, nil)
	// the answer got lost: it comes again, with the same id
	if again := f.w.beatCache(nil); len(again.CacheClears) != 1 || again.CacheClears[0].ID != c.ID {
		t.Fatalf("%+v", again.CacheClears)
	}
	// a report that does not name the id (a report between) does not drop it
	f.w.beatCache(&protocol.CacheReport{Mirrors: []protocol.CacheMirror{}, Steps: []protocol.CacheStep{}, Cleared: []int64{}})
	if again := f.w.beatCache(nil); len(again.CacheClears) != 1 {
		t.Fatalf("dropped without an acknowledgement: %+v", again.CacheClears)
	}
	// another worker cannot acknowledge it
	other := f.e.newWorker("other")
	other.beatCache(&protocol.CacheReport{Mirrors: []protocol.CacheMirror{}, Steps: []protocol.CacheStep{}, Cleared: []int64{c.ID}})
	if again := f.w.beatCache(nil); len(again.CacheClears) != 1 {
		t.Fatal("another worker's report acknowledged it")
	}
	// the worker did it and says so, with what is left
	left := protocol.CacheReport{Mirrors: []protocol.CacheMirror{{Name: f.mirrorB, Bytes: 700}}, Steps: []protocol.CacheStep{{StepID: f.stepB, Bytes: 60}}, Cleared: []int64{c.ID}}
	if done := f.w.beatCache(&left); len(done.CacheClears) != 0 || done.CacheClears == nil {
		t.Fatalf("%+v", done.CacheClears)
	}
	if got := f.e.cache(f.a); len(got.Workers) != 0 {
		t.Fatalf("nothing left for alpha: %+v", got)
	}
	if got := f.e.cache(f.b); len(got.Workers) != 1 || got.Workers[0].Bytes != 760 || got.Workers[0].Pending {
		t.Fatalf("beta is untouched: %+v", got)
	}
}

func TestClearCacheWaitsForAWorkerThatIsOffline(t *testing.T) {
	f := newCacheFixture(t)
	f.e.k.Clock.Advance(time.Hour) // the worker has not been seen for longer than the lease
	if w := f.e.cache(f.a).Workers[0]; w.Online {
		t.Fatal("offline")
	}
	f.e.call("POST", "/api/projects/"+itoa(f.a.ID)+"/cache/clear", dto.CacheClear{}, 200, nil)
	if w := f.e.cache(f.a).Workers[0]; w.Online || !w.Pending {
		t.Fatalf("%+v", w)
	}
	// it is stored in the database: a new farm process (here: the next heartbeat) finds it
	if hb := f.w.beatCache(nil); len(hb.CacheClears) != 1 {
		t.Fatalf("%+v", hb.CacheClears)
	}
}

func TestClearCacheOfOneWorkerAndOfAWorkerThatIsNotTheProjects(t *testing.T) {
	f := newCacheFixture(t)
	second := f.e.newWorker("second")
	second.beatCache(&protocol.CacheReport{Mirrors: []protocol.CacheMirror{{Name: f.mirrorA, Bytes: 30}}, Steps: []protocol.CacheStep{}, Cleared: []int64{}})
	if len(f.e.cache(f.a).Workers) != 2 {
		t.Fatal("two workers hold it")
	}
	f.e.call("POST", "/api/projects/"+itoa(f.a.ID)+"/cache/clear", dto.CacheClear{WorkerID: &second.id}, 200, nil)
	if len(second.beatCache(nil).CacheClears) != 1 || len(f.w.beatCache(nil).CacheClears) != 0 {
		t.Fatal("only the named worker is asked")
	}
	// a project that does not use this worker
	solo, _ := f.e.k.Project("solo", func(p *store.Project) { p.AllWorkers = false })
	f.e.mustStatus(f.e.browser("POST", "/api/projects/"+itoa(solo.ID)+"/cache/clear", dto.CacheClear{WorkerID: &f.w.id}), 404)
	if len(f.e.cache(solo).Workers) != 0 {
		t.Fatal("a worker that does not serve the project is not listed")
	}
}

func TestAWorkerThatCannotReportIsToldToUpdate(t *testing.T) {
	f := newCacheFixture(t)
	old := f.e.newWorker("old")
	f.e.mustStatus(old.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 4, RAMTotalMB: 8000, Slots: 1, Revision: 7,
		Capabilities: []string{"docker"}}), 200)
	// even a report it should not send is not stored for it
	old.beatCache(&protocol.CacheReport{Mirrors: []protocol.CacheMirror{{Name: f.mirrorA, Bytes: 5}}, Steps: []protocol.CacheStep{}, Cleared: []int64{}})
	var row *dto.CacheWorker
	for _, w := range f.e.cache(f.a).Workers {
		if w.Name == "old" {
			row = &w
		}
	}
	if row == nil || !row.UpdateRequired || row.Bytes != 0 || row.ReportedAt != nil {
		t.Fatalf("%+v", row)
	}
	f.e.call("POST", "/api/projects/"+itoa(f.a.ID)+"/cache/clear", dto.CacheClear{WorkerID: &old.id}, 200, nil)
	if hb := old.beatCache(nil); len(hb.CacheClears) != 0 || hb.CacheClears == nil {
		t.Fatalf("an old worker is given nothing: %+v", hb.CacheClears)
	}
}

func TestACacheReportIsNotTrusted(t *testing.T) {
	in := protocol.CacheReport{Cleared: []int64{1}}
	for i := 0; i < protocol.MaxCacheMirrors+50; i++ {
		in.Mirrors = append(in.Mirrors, protocol.CacheMirror{Name: protocol.MirrorName(itoa(int64(i))), Bytes: -5})
	}
	in.Mirrors = append(in.Mirrors, protocol.CacheMirror{Name: "../../etc.git", Bytes: 1}, protocol.CacheMirror{Name: protocol.MirrorName("0"), Bytes: 2})
	for i := 0; i < protocol.MaxCacheSteps+50; i++ {
		in.Steps = append(in.Steps, protocol.CacheStep{StepID: int64(i), Bytes: 1})
	}
	got := flow.CleanCacheReport(in)
	if len(got.Mirrors) != protocol.MaxCacheMirrors || len(got.Steps) > protocol.MaxCacheSteps || got.Mirrors[0].Bytes != 0 {
		t.Fatalf("%d mirrors, %d steps, first %+v", len(got.Mirrors), len(got.Steps), got.Mirrors[0])
	}
	for _, m := range got.Mirrors {
		if !protocol.ValidMirrorName(m.Name) {
			t.Fatalf("%q", m.Name)
		}
	}
	for _, s := range got.Steps {
		if s.StepID < 1 {
			t.Fatalf("%+v", s)
		}
	}
}
