package llmnode

import (
	"context"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

func TestOllamaDerivedNameParsing(t *testing.T) {
	for name, want := range map[string]struct {
		base string
		n    int
		ok   bool
	}{
		"qwen3:30b-farmctx32768":      {"qwen3:30b", 32768, true},
		"qwen3-farmctx8192:latest":    {"qwen3", 8192, true},
		"hf.co/org/m:Q4-farmctx8192":  {"hf.co/org/m:Q4", 8192, true},
		"qwen3:30b-farmctx":           {},
		"qwen3:30b-farmctx12ab":       {},
		"qwen3:30b-farmctx512":        {}, // below the range: not ours
		"-farmctx8192":                {},
		"qwen3:30b-farmctx32768:more": {},
		"qwen3:30b":                   {},
	} {
		base, n, ok := ollamaDerived(name)
		if base != want.base || n != want.n || ok != want.ok {
			t.Errorf("%s: %q %d %v", name, base, n, ok)
		}
	}
}

func TestOllamaHidesTheFarmsCopiesAndShowsThemAsTheirModel(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() {
		f.installed = []string{"qwen3:30b", "qwen3:30b-farmctx32768", "llama3.1:8b"}
		f.loaded = []string{"qwen3:30b-farmctx32768"}
	})
	s := NewOllama(f.port()).Snapshot(context.Background())
	if s.State != protocol.HostOK || len(s.Installed) != 2 {
		t.Fatalf("the copy is not a model of its own: %+v", s.Installed)
	}
	for _, m := range s.Installed {
		if strings.Contains(m.Model, "farmctx") {
			t.Errorf("listed: %+v", m)
		}
	}
	if len(s.Loaded) != 1 {
		t.Fatalf("%+v", s.Loaded)
	}
	l := s.Loaded[0]
	if l.Model != "qwen3:30b" || l.APIModelID != "qwen3:30b-farmctx32768" || l.Context == nil || *l.Context != 32768 || l.AskedContext == nil || *l.AskedContext != 32768 {
		t.Errorf("loaded %+v", l)
	}
	if !s.HasLoaded("qwen3:30b") || !s.HasLoadedWith("qwen3:30b", 32768) || s.HasLoadedWith("qwen3:30b", 8192) {
		t.Error("HasLoaded / HasLoadedWith")
	}
	if ids, present := s.InstanceIDs("qwen3:30b"); !present || len(ids) != 1 || ids[0] != "qwen3:30b-farmctx32768" {
		t.Errorf("the instance to unload is the copy: %v", ids)
	}
	if !s.derived["qwen3:30b-farmctx32768"] {
		t.Error("the copy that exists is known")
	}
}

func TestOllamaLoadWithContextMakesACopyAndPreloadsIt(t *testing.T) {
	f := newFakeOllama(t) // qwen3:30b is loaded, with its own context
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "qwen3:30b", Context: 32768})
	r.tick()
	rep := r.until(protocol.LLMCmdDone)
	if got := f.gensCopy(); len(got) != 2 || got[0] != `{"model":"qwen3:30b","keep_alive":0}` || got[1] != `{"model":"qwen3:30b-farmctx32768","keep_alive":-1}` {
		t.Errorf("unload the model, then preload the copy: %q", got)
	}
	if len(f.creates) != 1 || f.creates[0] != `{"model":"qwen3:30b-farmctx32768","from":"qwen3:30b","parameters":{"num_ctx":32768},"stream":false}` {
		t.Errorf("create %q", f.creates)
	}
	if !rep.CanContext {
		t.Error("an Ollama node says it can apply a context")
	}
	if len(rep.Loaded) != 1 || rep.Loaded[0].Model != "qwen3:30b" || rep.Loaded[0].APIModelID != "qwen3:30b-farmctx32768" ||
		rep.Loaded[0].Context == nil || *rep.Loaded[0].Context != 32768 {
		t.Errorf("loaded %+v", rep.Loaded)
	}
	for _, m := range rep.Installed {
		if strings.Contains(m.Model, "farmctx") {
			t.Errorf("the copy is listed as installed: %+v", m)
		}
	}
	// the same again: nothing to do, and nothing is created twice
	f.set(func() { f.gens, f.creates = nil, nil })
	r.farm.give(protocol.LLMCommand{ID: 2, Kind: protocol.LLMCommandLoad, Model: "qwen3:30b", Context: 32768})
	r.tick()
	if got := r.until(protocol.LLMCmdDone); got.Command.ID != 2 {
		t.Fatalf("%+v", got.Command)
	}
	if len(f.gensCopy()) != 0 || len(f.creates) != 0 {
		t.Errorf("already loaded with this context: %q %q", f.gens, f.creates)
	}
	// another context: the old copy goes, the new one is made; the first copy is never deleted
	r.farm.give(protocol.LLMCommand{ID: 3, Kind: protocol.LLMCommandLoad, Model: "qwen3:30b", Context: 16384})
	r.tick()
	r.until(protocol.LLMCmdDone)
	if got := f.gensCopy(); len(got) != 2 || got[0] != `{"model":"qwen3:30b-farmctx32768","keep_alive":0}` || got[1] != `{"model":"qwen3:30b-farmctx16384","keep_alive":-1}` {
		t.Errorf("%q", got)
	}
	for _, p := range f.paths {
		if strings.Contains(p, "DELETE") || strings.Contains(p, "/api/delete") {
			t.Errorf("the farm never deletes from Ollama: %s", p)
		}
	}
	// the copy of 32768 exists: loading it again makes no second one
	f.set(func() { f.gens, f.creates = nil, nil })
	r.farm.give(protocol.LLMCommand{ID: 4, Kind: protocol.LLMCommandLoad, Model: "qwen3:30b", Context: 32768})
	r.tick()
	r.until(protocol.LLMCmdDone)
	if len(f.creates) != 0 {
		t.Errorf("created again: %q", f.creates)
	}
	// unload by the model name unloads the copy
	f.set(func() { f.gens = nil })
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandUnload, Model: "qwen3:30b"})
	r.tick()
	r.until(protocol.LLMCmdDone)
	if got := f.gensCopy(); len(got) != 1 || got[0] != `{"model":"qwen3:30b-farmctx32768","keep_alive":0}` {
		t.Errorf("unload %q", got)
	}
	for _, v := range f.violations {
		t.Errorf("guard: %s", v)
	}
}

func TestOllamaServersChoiceUnloadsACopyAndLoadsTheModel(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() {
		f.installed = []string{"qwen3:30b", "qwen3:30b-farmctx32768"}
		f.loaded = []string{"qwen3:30b-farmctx32768"}
	})
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	// the farm's own choice (no context) is satisfied by whatever is loaded
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "qwen3:30b"})
	r.tick()
	r.until(protocol.LLMCmdDone)
	if len(f.gensCopy()) != 0 || len(f.creates) != 0 {
		t.Errorf("loaded already: %q %q", f.gens, f.creates)
	}
}

func TestOllamaCreateRefusalIsShown(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() { f.createCode, f.createBody = 400, `{"error":"unknown parameter 'num_ctx'"}` })
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b", Keep: true, Context: 16384})
	r.tick()
	rep := r.until(protocol.LLMCmdFailed)
	if !strings.Contains(rep.Command.Message, "unknown parameter 'num_ctx'") || !strings.Contains(rep.Command.Message, "16384") {
		t.Errorf("message %q", rep.Command.Message)
	}
	if g := f.gensCopy(); len(g) != 0 {
		t.Errorf("nothing is unloaded or preloaded when the copy cannot be made: %v", g)
	}
}

func TestACommandWithAnUnusableContextFails(t *testing.T) {
	f := newFakeOllama(t)
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "llama3.1:8b", Context: 12})
	r.tick()
	rep := r.until(protocol.LLMCmdFailed)
	if !strings.Contains(rep.Command.Message, "context") || len(f.gensCopy()) != 0 {
		t.Errorf("%+v %q", rep.Command, f.gens)
	}
}

func TestOpenAIHostsSayTheyCannotApplyAContext(t *testing.T) {
	f := newFakeOpenAI(t, "m1")
	r := newHostRig(t, NewOpenAI(f.port()), f.srv.URL)
	r.tick()
	if r.farm.last().CanContext {
		t.Error("an OpenAI-compatible server cannot load, so it cannot apply a context")
	}
}

func TestStrataParsesTheContextAskedAndKeepsItApart(t *testing.T) {
	f := newFakeStrata(t)
	f.set(func() {
		f.native = nativeDoc([]string{
			`{"id":"i1","model":"a","status":"ready","context":4096,"askedContext":8192}`,
			`{"id":"i2","model":"b","status":"ready","context":4096}`,
			`{"id":"i3","model":"c","status":"ready","context":4096,"askedContext":"x"}`,
		}, []string{`{"model":"a","ready":true}`})
	})
	s := NewStrata(f.port()).Snapshot(context.Background())
	if len(s.Loaded) != 3 {
		t.Fatalf("%+v", s.Loaded)
	}
	if l := s.Loaded[0]; l.Context == nil || *l.Context != 4096 || l.AskedContext == nil || *l.AskedContext != 8192 {
		t.Errorf("a: %+v", l)
	}
	if s.Loaded[1].AskedContext != nil || s.Loaded[2].AskedContext != nil {
		t.Errorf("not said or not a number is null: %+v", s.Loaded)
	}
	if !s.HasLoadedWith("a", 8192) || s.HasLoadedWith("a", 4096) {
		t.Error("the context that was asked wins over the one that was loaded")
	}
	if !s.HasLoadedWith("b", 4096) || !s.HasLoadedWith("b", 0) {
		t.Error("without askedContext the loaded one counts")
	}
}

func TestStrataLoadSendsTheContextAndUnloadsAnInstanceOfAnotherOne(t *testing.T) {
	f := newFakeStrata(t)
	f.set(func() {
		f.native = nativeDoc([]string{`{"id":"i1","model":"qwen3-coder","status":"ready","context":65536}`},
			[]string{`{"model":"qwen3-coder","ready":true}`})
	})
	h := NewStrata(f.port())
	s := h.Snapshot(context.Background())
	// the same context is loaded: no unload (the host says "already ready")
	if refusal, err := h.Load(context.Background(), "qwen3-coder", false, 65536, s); refusal != "" || err != nil {
		t.Fatal(refusal, err)
	}
	if len(f.unloads) != 0 || f.ops[0] != `{"kind":"load","args":{"model":"qwen3-coder","context":65536}}` {
		t.Errorf("%v %q", f.unloads, f.ops)
	}
	// another context: unload first, then load
	if refusal, err := h.Load(context.Background(), "qwen3-coder", false, 32768, s); refusal != "" || err != nil {
		t.Fatal(refusal, err)
	}
	if len(f.unloads) != 1 || f.unloads[0] != "/api/native/instances/i1/unload" || len(f.ops) != 2 || f.ops[1] != `{"kind":"load","args":{"model":"qwen3-coder","context":32768}}` {
		t.Errorf("%v %q", f.unloads, f.ops)
	}
	// the host's refusal to unload (a busy model) is the answer, and nothing is loaded
	f.set(func() {
		f.unloadStatus, f.unloadBody = 409, `{"error":"Finish or cancel native requests before switching models."}`
	})
	refusal, err := h.Load(context.Background(), "qwen3-coder", false, 16384, s)
	if err != nil || refusal != "Finish or cancel native requests before switching models." || len(f.ops) != 2 {
		t.Errorf("%q %v %q", refusal, err, f.ops)
	}
	// no context: the body is the one it always was
	if _, err := h.Load(context.Background(), "llama3", false, 0, s); err != nil || f.ops[2] != `{"kind":"load","args":{"model":"llama3"}}` {
		t.Errorf("%v %q", err, f.ops)
	}
}

// A host may load less than asked: the load that was accepted ends the command, the
// node does not wait for a context that will never be there.
func TestStrataLoadWithContextEndsWhenTheHostLoadedLess(t *testing.T) {
	r := newRig(t)
	r.loaded("qwen3-coder")
	r.strata.set(func() {
		r.strata.native = nativeDoc([]string{`{"id":"i1","model":"qwen3-coder","status":"ready","context":65536}`},
			[]string{`{"model":"qwen3-coder","ready":true}`, `{"model":"llama3","ready":true}`})
	})
	r.farm.give(protocol.LLMCommand{ID: 3, Kind: protocol.LLMCommandLoad, Model: "qwen3-coder", Context: 131072})
	r.tick()
	if len(r.strata.unloads) != 1 || len(r.strata.ops) != 1 || r.strata.ops[0] != `{"kind":"load","args":{"model":"qwen3-coder","context":131072}}` {
		t.Fatalf("%v %q", r.strata.unloads, r.strata.ops)
	}
	// the old instance is still listed (the fake does not unload): not done yet? The load
	// was accepted, so what is ready is the new one; the host loaded less (no askedContext).
	r.strata.set(func() {
		r.strata.native = nativeDoc([]string{`{"id":"i2","model":"qwen3-coder","status":"ready","context":40960}`},
			[]string{`{"model":"qwen3-coder","ready":true}`})
	})
	r.tick()
	r.tick()
	if rep := r.farm.last(); rep.Command == nil || rep.Command.State != protocol.LLMCmdDone {
		t.Fatalf("%+v", rep.Command)
	}
	if !r.farm.last().CanContext {
		t.Error("a Strata node says it can apply a context")
	}
}

func TestStrataLoadWithContextIsDoneAtOnceWhenItIsLoadedThatWay(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() {
		r.strata.native = nativeDoc([]string{`{"id":"i1","model":"qwen3-coder","status":"ready","context":8192,"askedContext":65536}`},
			[]string{`{"model":"qwen3-coder","ready":true}`})
	})
	r.farm.give(protocol.LLMCommand{ID: 4, Kind: protocol.LLMCommandLoad, Model: "qwen3-coder", Context: 65536})
	r.tick()
	if len(r.strata.ops) != 0 || len(r.strata.unloads) != 0 {
		t.Errorf("nothing to do: %q %v", r.strata.ops, r.strata.unloads)
	}
	r.tick()
	if rep := r.farm.last(); rep.Command == nil || rep.Command.State != protocol.LLMCmdDone {
		t.Errorf("%+v", rep.Command)
	}
}

// Ollama lists a model named without a tag with ":latest": the copy is asked for by that name.
func TestOllamaCopyOfAnUntaggedName(t *testing.T) {
	f := newFakeOllama(t)
	f.set(func() { f.installed, f.loaded = []string{"qwen3"}, nil })
	r := newHostRig(t, NewOllama(f.port()), f.srv.URL)
	r.farm.give(protocol.LLMCommand{ID: 1, Kind: protocol.LLMCommandLoad, Model: "qwen3", Keep: true, Context: 16384})
	r.tick()
	r.tick()
	r.tick()
	g := f.gensCopy()
	if len(g) == 0 || !strings.Contains(g[len(g)-1], `"qwen3-farmctx16384:latest"`) {
		t.Fatalf("preloaded by the listed name: %v", g)
	}
}
