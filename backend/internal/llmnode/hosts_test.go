package llmnode

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// ---- a plain OpenAI-compatible server ----

func TestOpenAISnapshot(t *testing.T) {
	f := newFakeOpenAI(t, "llama3.1:8b", "hf.co/org/m:Q4", "llama3.1:8b", "")
	s := NewOpenAI(f.port()).Snapshot(context.Background())
	if s.State != protocol.HostOK || len(s.Loaded) != 2 || len(s.Installed) != 0 {
		t.Fatalf("%+v", s)
	}
	for i, id := range []string{"llama3.1:8b", "hf.co/org/m:Q4"} {
		l := s.Loaded[i]
		if l.Model != id || l.APIModelID != id || l.Status != "ready" || l.Context != nil {
			t.Errorf("%+v", l)
		}
		if !s.HasLoaded(id) {
			t.Errorf("%s not loaded", id)
		}
	}
	if s.VRAMUsedGB != nil || s.VRAMTotalGB != nil || s.RAMUsedGB != nil || s.RAMTotalGB != nil {
		t.Error("memory stays null")
	}
	if len(f.calls) != 1 || f.calls[0] != "GET /v1/models" {
		t.Errorf("calls %v", f.calls)
	}
}

func TestOpenAIStates(t *testing.T) {
	f := newFakeOpenAI(t)
	port := f.port()
	for name, c := range map[string]struct {
		body   string
		status int
		want   string
	}{
		"empty list":     {`{"object":"list","data":[]}`, 0, protocol.HostOK},
		"key":            {``, 401, protocol.HostNeedsKey},
		"forbidden":      {``, 403, protocol.HostNeedsKey},
		"html":           {`<html>`, 0, protocol.HostUnexpected},
		"no data":        {`{"object":"list"}`, 0, protocol.HostUnexpected},
		"data null":      {`{"data":null}`, 0, protocol.HostUnexpected},
		"data object":    {`{"data":{}}`, 0, protocol.HostUnexpected},
		"entry a number": {`{"data":[3]}`, 0, protocol.HostUnexpected},
		"no ids":         {`{"data":[{"object":"model"}]}`, 0, protocol.HostUnexpected},
		"not found":      {``, 404, protocol.HostUnexpected},
	} {
		f.set(func() {
			if c.body != "" {
				f.models = c.body
			}
			f.status = c.status
		})
		if s := NewOpenAI(port).Snapshot(context.Background()); s.State != c.want || (c.want != protocol.HostOK && len(s.Loaded) != 0) {
			t.Errorf("%s: %+v", name, s)
		}
	}
	f.srv.Close()
	if s := NewOpenAI(port).Snapshot(context.Background()); s.State != protocol.HostNotRunning {
		t.Errorf("%q", s.State)
	}
}

func TestOpenAIHasNoLoadOrUnloadAndTheNodeSendsNothing(t *testing.T) {
	f := newFakeOpenAI(t, "llama3.1:8b")
	r := newHostRig(t, NewOpenAI(f.port()), f.srv.URL)
	r.tick()
	rep := r.farm.last()
	if rep.Host != protocol.HostOK || rep.HostKind != protocol.HostOpenAI || len(rep.Loaded) != 1 || len(rep.Installed) != 0 {
		t.Fatalf("%+v", rep)
	}
	for _, kind := range []string{protocol.LLMCommandLoad, protocol.LLMCommandUnload} {
		r.farm.give(protocol.LLMCommand{ID: map[string]int64{"load": 1, "unload": 2}[kind], Kind: kind, Model: "llama3.1:8b"})
		r.tick()
		if c := r.until(protocol.LLMCmdFailed).Command; !strings.Contains(c.Message, "cannot load or unload") {
			t.Errorf("%s: %+v", kind, c)
		}
	}
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "GET ") {
			t.Errorf("a non-GET call: %s", c)
		}
	}
}

// ---- which kind it is ----

func scanOnly(t *testing.T, plan ...probe) {
	t.Helper()
	old := scanPlan
	scanPlan = plan
	t.Cleanup(func() { scanPlan = old })
}

func TestScanOrderStrataThenOllamaThenOpenAI(t *testing.T) {
	st, ol, oa := newFakeStrata(t), newFakeOllama(t), newFakeOpenAI(t, "m")
	gone := freePort(t)
	plan := []probe{{protocol.HostStrata, st.port()}, {protocol.HostOllama, ol.port()}, {protocol.HostOpenAI, oa.port()}}
	scanOnly(t, plan...)
	ctx := context.Background()
	if kind, port, err := resolveHost(ctx, "", 0); err != nil || kind != protocol.HostStrata || port != st.port() {
		t.Errorf("all three answer: %s %d %v", kind, port, err)
	}
	scanOnly(t, probe{protocol.HostStrata, gone}, plan[1], plan[2])
	if kind, port, err := resolveHost(ctx, "", 0); err != nil || kind != protocol.HostOllama || port != ol.port() {
		t.Errorf("no Strata: %s %d %v", kind, port, err)
	}
	scanOnly(t, probe{protocol.HostStrata, gone}, probe{protocol.HostOllama, gone}, probe{protocol.HostOpenAI, gone}, plan[2])
	if kind, port, err := resolveHost(ctx, "", 0); err != nil || kind != protocol.HostOpenAI || port != oa.port() {
		t.Errorf("only an OpenAI-compatible one: %s %d %v", kind, port, err)
	}
}

func TestDetectOnAPort(t *testing.T) {
	st, ol, oa := newFakeStrata(t), newFakeOllama(t), newFakeOpenAI(t, "m")
	ctx := context.Background()
	for want, port := range map[string]int{protocol.HostStrata: st.port(), protocol.HostOllama: ol.port(), protocol.HostOpenAI: oa.port()} {
		if kind, got, err := resolveHost(ctx, "", port); err != nil || kind != want || got != port {
			t.Errorf("%s: %s %d %v", want, kind, got, err)
		}
	}
	// a server that wants a key is the user's own choice on a port they named
	oa.set(func() { oa.status = 401 })
	if kind, _, err := resolveHost(ctx, "", oa.port()); err != nil || kind != protocol.HostOpenAI {
		t.Errorf("key: %s %v", kind, err)
	}
	// but a scan does not take a stranger on a common port that wants a key
	scanOnly(t, probe{protocol.HostOpenAI, oa.port()})
	if _, _, err := resolveHost(ctx, "", 0); err == nil {
		t.Error("the scan took a server that wants a key")
	}
	_, _, err := resolveHost(ctx, "", freePort(t))
	if err == nil || !strings.Contains(err.Error(), "--model-app") || !strings.Contains(err.Error(), "--model-port") {
		t.Errorf("nothing there: %v", err)
	}
}

func TestResolveWithAKindOnly(t *testing.T) {
	oa := newFakeOpenAI(t, "m")
	scanOnly(t, probe{protocol.HostOpenAI, freePort(t)}, probe{protocol.HostOpenAI, oa.port()})
	ctx := context.Background()
	if kind, port, err := resolveHost(ctx, protocol.HostOllama, 0); err != nil || kind != protocol.HostOllama || port != 11434 {
		t.Errorf("ollama takes its usual port without looking: %s %d %v", kind, port, err)
	}
	if kind, port, err := resolveHost(ctx, protocol.HostStrata, 0); err != nil || kind != protocol.HostStrata || port != DefaultStrataPort {
		t.Errorf("strata: %s %d %v", kind, port, err)
	}
	if _, port, err := resolveHost(ctx, protocol.HostOpenAI, 0); err != nil || port != oa.port() {
		t.Errorf("openai looks on its usual ports: %d %v", port, err)
	}
	scanOnly(t, probe{protocol.HostOpenAI, freePort(t)})
	if _, _, err := resolveHost(ctx, protocol.HostOpenAI, 0); err == nil || !strings.Contains(err.Error(), "--model-port") {
		t.Errorf("%v", err)
	}
	if kind, port, err := resolveHost(ctx, protocol.HostOpenAI, 4321); err != nil || kind != protocol.HostOpenAI || port != 4321 {
		t.Errorf("both given: nothing is probed: %s %d %v", kind, port, err)
	}
}

// ---- setup, check, config ----

func (c *cliRig) setupKind(extra ...string) int {
	args := []string{"setup", "--home", c.home, "--server", c.farm.srv.URL, "--token", "lreg_abc"}
	return c.exec(append(args, extra...)...)
}

func TestNothingFoundDoesNotUseUpTheToken(t *testing.T) {
	c := newCLI(t)
	scanOnly(t, probe{protocol.HostStrata, freePort(t)}, probe{protocol.HostOllama, freePort(t)}, probe{protocol.HostOpenAI, freePort(t)})
	if code := c.setupKind(); code != ExitError {
		t.Fatalf("exit %d", code)
	}
	if c.farm.regCalls != 0 {
		t.Errorf("the farm was asked %d times: the token is burned", c.farm.regCalls)
	}
	for _, want := range []string{"--model-app", "--model-port", "token is still good"} {
		if !strings.Contains(c.errb.String(), want) {
			t.Errorf("the error lacks %q: %s", want, c.errb.String())
		}
	}
	if _, _, err := (Paths{Home: c.home}).Load(); err == nil {
		t.Error("nothing is saved")
	}
	// a port that holds nothing known
	if code := c.setupKind("--model-port", strconv.Itoa(freePort(t))); code != ExitError || c.farm.regCalls != 0 {
		t.Errorf("exit %d, %d registrations", code, c.farm.regCalls)
	}
	// an OpenAI-compatible server cannot be told from a port alone
	if code := c.setupKind("--model-app", "openai"); code != ExitError || c.farm.regCalls != 0 {
		t.Errorf("exit %d, %d registrations", code, c.farm.regCalls)
	}
	if code := c.setupKind("--model-app", "basalt"); code != ExitUsage || c.farm.regCalls != 0 {
		t.Errorf("an unknown kind: %d", code)
	}
}

func TestSetupSavesTheKindAndTheSharePort(t *testing.T) {
	ol, oa := newFakeOllama(t), newFakeOpenAI(t, "m")
	for name, tc := range map[string]struct {
		args  []string
		app   string
		port  int
		share int
	}{
		"ollama found by its port": {[]string{"--model-port", strconv.Itoa(ol.port())}, protocol.HostOllama, ol.port(), ol.port()},
		"openai by flags":          {[]string{"--model-app", "openai", "--model-port", strconv.Itoa(oa.port())}, protocol.HostOpenAI, oa.port(), oa.port()},
		"strata, not running":      {[]string{"--model-app", "strata", "--model-port", "9"}, protocol.HostStrata, 9, 10}, // Strata shares on the next port
		"explicit share port":      {[]string{"--model-app", "ollama", "--model-port", "9", "--share-port", "9999"}, protocol.HostOllama, 9, 9999},
	} {
		c := newCLI(t)
		if code := c.setupKind(tc.args...); code != 0 {
			t.Fatalf("%s: exit %d: %s%s", name, code, c.out.String(), c.errb.String())
		}
		cfg, _, err := (Paths{Home: c.home}).Load()
		if err != nil || cfg.ModelApp != tc.app || cfg.ModelPort != tc.port || cfg.SharePort != tc.share {
			t.Errorf("%s: %+v %v", name, cfg, err)
		}
		b, _ := os.ReadFile((Paths{Home: c.home}).Config())
		if strings.Contains(string(b), "strata_port") || !strings.Contains(string(b), `"model_app": "`+tc.app+`"`) {
			t.Errorf("%s: %s", name, b)
		}
	}
}

func TestAnOldConfigWithOnlyAStrataPortReadsAsStrata(t *testing.T) {
	c := newCLI(t)
	p := Paths{Home: c.home}
	if err := os.MkdirAll(c.home, 0o700); err != nil {
		t.Fatal(err)
	}
	old, _ := json.Marshal(map[string]any{"server": c.farm.srv.URL, "id": 7, "name": "pc", "strata_port": 8123, "share_port": 8792})
	os.WriteFile(p.Config(), old, 0o600)
	os.WriteFile(p.Key(), []byte(c.farm.key+"\n"), 0o600)
	cfg, _, err := p.Load()
	if err != nil || cfg.ModelApp != protocol.HostStrata || cfg.ModelPort != 8123 || cfg.SharePort != 8792 {
		t.Fatalf("%+v %v", cfg, err)
	}
	// a config of this version with a kind nobody knows is refused
	bad, _ := json.Marshal(map[string]any{"server": c.farm.srv.URL, "id": 7, "name": "pc", "model_app": "basalt", "model_port": 1})
	os.WriteFile(p.Config(), bad, 0o600)
	if _, _, err := p.Load(); err == nil {
		t.Error("an unknown model_app")
	}
}

func TestCheckAndRunOnOllamaAndOpenAI(t *testing.T) {
	ol, oa := newFakeOllama(t), newFakeOpenAI(t, "llama3.1:8b", "other")
	c := newCLI(t)
	if code := c.exec("check", "--home", c.home, "--model-port", strconv.Itoa(ol.port())); code != 0 {
		t.Fatalf("%d %s%s", code, c.out.String(), c.errb.String())
	}
	out := c.out.String()
	for _, want := range []string{"Ollama:   running", "Loaded:   qwen3:30b (ready)", "Models:   3 installed, 3 ready"} {
		if !strings.Contains(out, want) {
			t.Errorf("misses %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Memory:") || strings.Contains(out, "Strata") {
		t.Errorf("no memory line for a server without memory, and no Strata:\n%s", out)
	}
	if code := c.exec("check", "--home", c.home, "--model-app", "openai", "--model-port", strconv.Itoa(oa.port())); code != 0 {
		t.Fatalf("%d %s%s", code, c.out.String(), c.errb.String())
	}
	out = c.out.String()
	if !strings.Contains(out, "The model server: running") || strings.Contains(out, "Models:") || strings.Contains(out, "Memory:") || strings.Count(out, "Loaded:") != 2 {
		t.Errorf("%s", out)
	}
	// sharing hints follow the kind
	if c.setupKind("--model-port", strconv.Itoa(ol.port()), "--share-url", "http://127.0.0.1:1") != 0 {
		t.Fatal(c.errb.String())
	}
	c.exec("check", "--home", c.home)
	if !strings.Contains(c.out.String(), "OLLAMA_HOST=0.0.0.0") {
		t.Errorf("%s", c.out.String())
	}
	c.exec("status", "--home", c.home)
	if !strings.Contains(c.out.String(), "Ollama:   running at 127.0.0.1:"+strconv.Itoa(ol.port())) {
		t.Errorf("%s", c.out.String())
	}
}

// ---- reasoning levels ----

func TestStrataReportsItsThreeLevelsAndOpenAIReportsNone(t *testing.T) {
	s := NewStrata(newFakeStrata(t).port()).Snapshot(context.Background())
	if s.State != protocol.HostOK || len(s.Loaded) == 0 || len(s.Installed) == 0 {
		t.Fatalf("%+v", s)
	}
	want := []string{"low", "medium", "high"}
	for _, l := range s.Loaded {
		if !reflect.DeepEqual(l.Efforts, want) {
			t.Errorf("loaded %s: %#v", l.Model, l.Efforts)
		}
	}
	for _, m := range s.Installed {
		if !reflect.DeepEqual(m.Efforts, want) {
			t.Errorf("installed %s: %#v", m.Model, m.Efforts)
		}
	}
	// a change made to one entry does not reach the others
	s.Loaded[0].Efforts[0] = "x"
	if s.Installed[0].Efforts[0] != "low" {
		t.Error("the entries share one list")
	}
	o := NewOpenAI(newFakeOpenAI(t, "m1").port()).Snapshot(context.Background())
	if len(o.Loaded) != 1 || o.Loaded[0].Efforts == nil || len(o.Loaded[0].Efforts) != 0 {
		t.Errorf("a plain server: known, none: %#v", o.Loaded)
	}
}
