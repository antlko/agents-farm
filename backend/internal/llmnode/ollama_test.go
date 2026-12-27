package llmnode

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

func TestOllamaSnapshotMapsTypedFields(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() {
		f.tags = `{"models":[
			{"name":"llama3.1:8b","model":"llama3.1:8b","size":4920000000,"details":{"family":"llama"}},
			{"name":"hf.co/org/m:Q4","model":"hf.co/org/m:Q4","size":0},
			{"name":"gpt-oss:cloud","model":"gpt-oss:cloud","remote_model":"gpt-oss:120b","remote_host":"https://ollama.com:443","size":384},
			{"model":"only-model-key:1b","size":1000000000}
		]}`
		f.loaded = []string{"llama3.1:8b"}
	})
	s := NewOllama(f.port()).Snapshot(context.Background())
	if s.State != protocol.HostOK {
		t.Fatalf("state %q", s.State)
	}
	if len(s.Installed) != 3 {
		t.Fatalf("a cloud model is not installed here: %+v", s.Installed)
	}
	if m := s.Installed[0]; m.Model != "llama3.1:8b" || m.Name != "llama3.1:8b" || !m.Ready || m.DiskGB == nil || *m.DiskGB != 4.92 {
		t.Errorf("installed[0] %+v", m)
	}
	if m := s.Installed[1]; m.Model != "hf.co/org/m:Q4" || m.DiskGB != nil {
		t.Errorf("an unknown size is null, never 0: %+v", m)
	}
	if s.Installed[2].Model != "only-model-key:1b" {
		t.Errorf("installed[2] %+v", s.Installed[2])
	}
	if len(s.Loaded) != 1 {
		t.Fatalf("loaded %+v", s.Loaded)
	}
	if l := s.Loaded[0]; l.Model != "llama3.1:8b" || l.APIModelID != "llama3.1:8b" || l.Status != "ready" || l.Context == nil || *l.Context != 8192 {
		t.Errorf("loaded %+v", l)
	}
	if s.VRAMUsedGB != nil || s.VRAMTotalGB != nil || s.RAMUsedGB != nil || s.RAMTotalGB != nil {
		t.Error("Ollama reports no memory: all four stay null")
	}
	if !s.HasLoaded("llama3.1:8b") || s.HasLoaded("hf.co/org/m:Q4") {
		t.Error("HasLoaded")
	}
	for _, v := range f.violations {
		t.Errorf("guard: %s", v)
	}
}

func TestOllamaContextIsNullWhenMissing(t *testing.T) {
	s, ok := parseOllamaPS([]byte(`{"models":[{"name":"a:1b"},{"name":"b:1b","context_length":0},{"name":"c:1b","context_length":-3}]}`))
	if !ok || len(s.Loaded) != 3 {
		t.Fatalf("%v %+v", ok, s.Loaded)
	}
	for _, l := range s.Loaded {
		if l.Context != nil {
			t.Errorf("%s: context %d must be null", l.Model, *l.Context)
		}
	}
}

func TestOllamaStates(t *testing.T) {
	f := newFakeOllama(t)
	port := f.port()
	cases := map[string]struct {
		tags, status string
		code         int
		want         string
	}{
		"key wanted":        {code: 401, want: protocol.HostNeedsKey},
		"forbidden":         {code: 403, want: protocol.HostNeedsKey},
		"server error":      {code: 500, want: protocol.HostUnexpected},
		"html":              {tags: `<html>`, want: protocol.HostUnexpected},
		"models missing":    {tags: `{}`, want: protocol.HostUnexpected},
		"models null":       {tags: `{"models":null}`, want: protocol.HostUnexpected},
		"models not a list": {tags: `{"models":3}`, want: protocol.HostUnexpected},
		"entries no name":   {tags: `{"models":[{"size":1}]}`, want: protocol.HostUnexpected},
		"empty is fine":     {tags: `{"models":[]}`, want: protocol.HostOK},
	}
	for name, c := range cases {
		f.set(func() { f.tags, f.status = c.tags, c.code })
		s := NewOllama(port).Snapshot(context.Background())
		if s.State != c.want || (s.State != protocol.HostOK && (len(s.Loaded) != 0 || len(s.Installed) != 0 || s.VRAMTotalGB != nil)) {
			t.Errorf("%s: %+v", name, s)
		}
	}
	f.srv.Close()
	if s := NewOllama(port).Snapshot(context.Background()); s.State != protocol.HostNotRunning {
		t.Errorf("nothing answers: %q", s.State)
	}
}

func TestOllamaOnlyLoopbackNoProxyNoRedirect(t *testing.T) {
	o := NewOllama(11434)
	if o.hc.Transport.(*http.Transport).Proxy != nil || o.slow.hc.Transport.(*http.Transport).Proxy != nil {
		t.Error("a proxy")
	}
	if o.base != "http://127.0.0.1:11434" {
		t.Errorf("base %s", o.base)
	}
	if o.hc.Timeout != hostTimeout || o.slow.hc.Timeout <= hostTimeout {
		t.Errorf("only the preload gets the long time: %v %v", o.hc.Timeout, o.slow.hc.Timeout)
	}
}

func TestOllamaLoadWithASlowPreloadKeepsReporting(t *testing.T) {
	f := newFakeOllama(t)
	release := make(chan struct{})
	f.set(func() { f.release = release })
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 3, Kind: protocol.LLMCommandLoad, Model: "hf.co/org/m:Q4", Keep: true})
	r.tick() // the answer carries the command; the preload starts and blocks
	deadline := time.Now().Add(2 * time.Second)
	for len(f.gensCopy()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := f.gensCopy(); len(got) != 1 || got[0] != `{"model":"hf.co/org/m:Q4","keep_alive":-1}` {
		t.Fatalf("preload %q", got)
	}
	// while the preload blocks, ticks return and the farm hears "running"
	before := len(r.farm.reports)
	for i := 0; i < 3; i++ {
		start := time.Now()
		r.tick()
		if time.Since(start) > time.Second {
			t.Fatal("a tick waited for the preload")
		}
	}
	if rep := r.farm.last(); len(r.farm.reports) != before+3 || rep.Command == nil || rep.Command.State != protocol.LLMCmdRunning || rep.HostKind != protocol.HostOllama || rep.Host != protocol.HostOK {
		t.Fatalf("%+v", rep)
	}
	close(release)
	rep := r.until(protocol.LLMCmdDone)
	if len(rep.Loaded) != 2 || rep.VRAMTotalGB != nil || len(rep.Installed) != 3 {
		t.Errorf("%+v", rep)
	}
	for _, p := range f.paths {
		if p != "GET /api/tags" && p != "GET /api/ps" && p != "POST /api/generate" && p != "POST /api/show" && p != "GET /v1/models" { // the last one is the share check
			t.Errorf("unexpected call %s: a model name is never put in a path", p)
		}
	}
	for _, v := range f.violations {
		t.Errorf("guard: %s", v)
	}
}

func TestOllamaLoadReplacingUnloadsTheOthersFirst(t *testing.T) {
	f := newFakeOllama(t) // qwen3:30b is loaded
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b"})
	r.tick()
	r.until(protocol.LLMCmdDone)
	got := f.gensCopy()
	want := []string{`{"model":"qwen3:30b","keep_alive":0}`, `{"model":"llama3.1:8b","keep_alive":-1}`}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("replace: %q", got)
	}
	f.set(func() { f.gens = nil })
	r.farm.give(protocol.LLMCommand{ID: 2, Kind: protocol.LLMCommandLoad, Model: "qwen3:30b", Keep: true})
	r.tick()
	r.until(protocol.LLMCmdDone)
	if got := f.gensCopy(); len(got) != 1 || got[0] != `{"model":"qwen3:30b","keep_alive":-1}` {
		t.Errorf("alongside: %q", got)
	}
}

func TestOllamaLoadFailureCarriesItsWords(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() { f.genStatus, f.genBody = 404, `{"error":"model 'llama3.1:8b' not found"}` })
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b", Keep: true})
	r.tick()
	rep := r.until(protocol.LLMCmdFailed)
	if rep.Command.Message != "model 'llama3.1:8b' not found" {
		t.Errorf("message %q", rep.Command.Message)
	}
	// out of memory is a 500: its words are shown too
	f.set(func() { f.genStatus, f.genBody = 500, `{"error":"model requires more system memory"}` })
	r.farm.give(protocol.LLMCommand{ID: 2, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b", Keep: true})
	r.tick()
	if rep = r.until(protocol.LLMCmdFailed); rep.Command.ID != 2 || rep.Command.Message != "model requires more system memory" {
		t.Errorf("%+v", rep.Command)
	}
	// a 500 with nothing readable in it keeps the plain sentence
	f.set(func() { f.genStatus, f.genBody = 500, `boom` })
	r.farm.give(protocol.LLMCommand{ID: 3, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b", Keep: true})
	r.tick()
	if rep = r.until(protocol.LLMCmdFailed); rep.Command.ID != 3 || !strings.Contains(rep.Command.Message, "HTTP 500") {
		t.Errorf("%+v", rep.Command)
	}
}

func TestOllamaPreloadIsBounded(t *testing.T) {
	old := preloadTimeout
	preloadTimeout = 150 * time.Millisecond
	t.Cleanup(func() { preloadTimeout = old })
	f := newFakeOllama(t)
	f.set(func() { f.release = make(chan struct{}) }) // never released
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b", Keep: true})
	r.tick()
	rep := r.until(protocol.LLMCmdFailed)
	if !strings.Contains(rep.Command.Message, "Ollama did not finish loading the model in time") {
		t.Errorf("%q", rep.Command.Message)
	}
}

func TestOllamaUnloadIsDoneWhenTheModelIsGone(t *testing.T) {
	f := newFakeOllama(t)
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 4, Kind: protocol.LLMCommandUnload, Model: "qwen3:30b"})
	r.tick()
	if got := f.gensCopy(); len(got) != 1 || got[0] != `{"model":"qwen3:30b","keep_alive":0}` {
		t.Fatalf("unload %q", got)
	}
	r.tick()
	rep := r.farm.last()
	if rep.Command == nil || rep.Command.State != protocol.LLMCmdDone || len(rep.Loaded) != 0 {
		t.Errorf("%+v", rep)
	}
	// a model that is not loaded: already true, nothing is sent
	f.set(func() { f.gens = nil })
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandUnload, Model: "llama3.1:8b"})
	r.tick()
	if rep = r.farm.last(); len(f.gensCopy()) != 0 || rep.Command.State != protocol.LLMCmdDone {
		t.Errorf("%+v %q", rep.Command, f.gensCopy())
	}
}

func TestOllamaNeedsKeyIsReportedAndCommandsFail(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() { f.status = 401 })
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.tick()
	rep := r.farm.last()
	if rep.Host != protocol.HostNeedsKey || rep.HostKind != protocol.HostOllama || rep.VRAMTotalGB != nil || len(rep.Loaded) != 0 {
		t.Errorf("%+v", rep)
	}
	raw := r.farm.rawBody[len(r.farm.rawBody)-1]
	if !strings.Contains(raw, `"host":"needs_key"`) || !strings.Contains(raw, `"host_kind":"ollama"`) || !strings.Contains(raw, `"vram_used_gb":null`) {
		t.Errorf("%s", raw)
	}
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b"})
	r.tick()
	if c := r.until(protocol.LLMCmdFailed).Command; !strings.Contains(c.Message, "API key") {
		t.Errorf("%+v", c)
	}
	if len(f.gensCopy()) != 0 {
		t.Error("nothing is sent to a server that wants a key")
	}
}

func TestOllamaModelNamesAreOnlyEverJSON(t *testing.T) {
	f := newFakeOllama(t)
	o := NewOllama(f.port())
	name := `evil/../../x"; "keep_alive":99, "y":"`
	if _, err := o.Unload(context.Background(), name); err != nil {
		t.Fatal(err)
	}
	got := f.gensCopy()
	if len(got) != 1 {
		t.Fatal(got)
	}
	var back struct {
		Model     string `json:"model"`
		KeepAlive int    `json:"keep_alive"`
	}
	if json.Unmarshal([]byte(got[0]), &back) != nil || back.Model != name || back.KeepAlive != 0 {
		t.Errorf("the name must stay one JSON string: %s", got[0])
	}
}

func TestParseOllamaThinking(t *testing.T) {
	for _, c := range []struct {
		name, doc string
		want      []string // nil = not known
	}{
		{"levels", `{"thinking":{"values":["low","medium","high"],"default":"medium"}}`, []string{"low", "medium", "high"}},
		{"in our order, only the ones we know", `{"thinking":{"values":["high","bogus","low",true],"default":"low"}}`, []string{"low", "high"}},
		{"xhigh and max", `{"thinking":{"values":["max","xhigh"],"default":"max"}}`, []string{"xhigh", "max"}},
		{"on or off only", `{"thinking":{"values":[false,true],"default":true}}`, []string{}},
		{"no thinking", `{"thinking":{"values":[false],"default":false}}`, []string{}},
		{"the key is missing", `{"capabilities":["completion"]}`, nil},
		{"not an object", `{"thinking":true}`, nil},
		{"no values", `{"thinking":{"default":true}}`, nil},
		{"not json", `nope`, nil},
	} {
		got := parseOllamaThinking([]byte(c.doc))
		if (got == nil) != (c.want == nil) || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %#v, want %#v", c.name, got, c.want)
		}
	}
}

func effortsOf(rep protocol.LLMReportRequest, model string) []string {
	for _, m := range rep.Installed {
		if m.Model == model {
			return m.Efforts
		}
	}
	return []string{"<missing>"}
}

func TestOllamaReportsTheLevelsEachModelListsAndAsksOnce(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() {
		f.shows = map[string]string{
			"llama3.1:8b":    `{"capabilities":["completion"]}`,
			"hf.co/org/m:Q4": `{"thinking":{"values":[false,true],"default":true}}`,
			"qwen3:30b":      `{"thinking":{"values":["low","medium","high"],"default":"medium"}}`,
		}
	})
	o := NewOllama(f.port())
	s := o.Snapshot(context.Background())
	if s.State != protocol.HostOK {
		t.Fatalf("%+v", s)
	}
	rep := protocol.LLMReportRequest{Loaded: s.Loaded, Installed: s.Installed}
	if got := effortsOf(rep, "qwen3:30b"); !reflect.DeepEqual(got, []string{"low", "medium", "high"}) {
		t.Errorf("qwen3: %#v", got)
	}
	if got := effortsOf(rep, "hf.co/org/m:Q4"); got == nil || len(got) != 0 {
		t.Errorf("on/off only is known and empty: %#v", got)
	}
	if got := effortsOf(rep, "llama3.1:8b"); got != nil {
		t.Errorf("the key is missing: not known, %#v", got)
	}
	if len(s.Loaded) != 1 || !reflect.DeepEqual(s.Loaded[0].Efforts, []string{"low", "medium", "high"}) {
		t.Errorf("the loaded model takes the levels of its installed one: %+v", s.Loaded)
	}
	// the next read asks nothing: the digests did not change
	if n := len(f.shown()); n != 3 {
		t.Fatalf("first read asked %d times", n)
	}
	o.Snapshot(context.Background())
	if got := f.shown(); len(got) != 3 {
		t.Errorf("asked again: %v", got)
	}
}

func TestOllamaAsksAtMostThreeModelsPerReadAndRetriesAFailureLater(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() {
		f.installed = []string{"a", "b", "c", "d", "e"}
		f.loaded = nil
		f.shows = map[string]string{"a": `{"thinking":{"values":["low"]}}`, "b": `{"thinking":{"values":["low"]}}`, "d": `{"thinking":{"values":["high"]}}`, "e": `{"thinking":{"values":["high"]}}`}
		// c is missing from shows: a 404, a failed call
	})
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	o := NewOllama(f.port())
	o.cache.now = func() time.Time { return clock }
	s := o.Snapshot(context.Background())
	if len(f.shown()) != ollamaShowPerRead {
		t.Fatalf("calls %v", f.shown())
	}
	if got := effortsOf(protocol.LLMReportRequest{Installed: s.Installed}, "e"); got != nil {
		t.Errorf("not asked yet: not known, %#v", got)
	}
	o.Snapshot(context.Background()) // asks d and e; c failed a moment ago and waits
	if want := []string{"a", "b", "c", "d", "e"}; !reflect.DeepEqual(f.shown(), want) {
		t.Fatalf("calls %v, want %v", f.shown(), want)
	}
	s = o.Snapshot(context.Background())
	if len(f.shown()) != 5 {
		t.Fatalf("a failure is not asked again at once: %v", f.shown())
	}
	if got := effortsOf(protocol.LLMReportRequest{Installed: s.Installed}, "e"); !reflect.DeepEqual(got, []string{"high"}) {
		t.Errorf("e: %#v", got)
	}
	clock = clock.Add(ollamaShowRetry + time.Second)
	f.set(func() { f.shows["c"] = `{"thinking":{"values":["medium"]}}` })
	s = o.Snapshot(context.Background())
	if len(f.shown()) != 6 || !reflect.DeepEqual(effortsOf(protocol.LLMReportRequest{Installed: s.Installed}, "c"), []string{"medium"}) {
		t.Errorf("c after the wait: %v", f.shown())
	}
}
