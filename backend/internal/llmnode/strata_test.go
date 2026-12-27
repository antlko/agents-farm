package llmnode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

func TestSnapshotMapsTypedFields(t *testing.T) {
	f := newFakeStrata(t)
	s := NewStrata(f.port()).Snapshot(context.Background())
	if s.State != protocol.HostOK {
		t.Fatalf("state %q", s.State)
	}
	if len(f.violations) != 0 {
		t.Fatalf("a plain client must pass the host's guard untouched: %v", f.violations)
	}
	if s.VRAMUsedGB == nil || *s.VRAMUsedGB != 9.5 || *s.VRAMTotalGB != 12 || *s.RAMUsedGB != 20.25 || *s.RAMTotalGB != 32 {
		t.Errorf("memory %v %v %v %v", s.VRAMUsedGB, s.VRAMTotalGB, s.RAMUsedGB, s.RAMTotalGB)
	}
	if len(s.Loaded) != 1 {
		t.Fatalf("loaded %+v", s.Loaded)
	}
	l := s.Loaded[0]
	if l.Model != "qwen3-coder" || l.APIModelID != "qwen-api" || l.Label != "Qwen3 Coder" || l.Status != "ready" || l.Context == nil || *l.Context != 65536 {
		t.Errorf("loaded %+v", l)
	}
	if len(s.Installed) != 3 || s.Installed[0].Name != "Qwen3 Coder 30B" || !s.Installed[0].Ready || *s.Installed[0].DiskGB != 17.5 || s.Installed[2].Ready || s.Installed[2].DiskGB != nil {
		t.Errorf("installed %+v", s.Installed)
	}
	if !s.HasLoaded("qwen3-coder") || !s.HasLoaded("qwen-api") || s.HasLoaded("llama3") {
		t.Error("HasLoaded")
	}
	// nothing but typed fields leaves the program: no path, no key, no raw JSON
	b, _ := json.Marshal(protocol.LLMReportRequest{Host: s.State, Loaded: s.Loaded, Installed: s.Installed})
	for _, bad := range []string{"secretuser", "secret", "sk-leaked", "configPath", "downloadDirectory"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("%q leaked into %s", bad, b)
		}
	}
}

// ?refresh=1 makes a real Strata probe its engine and hardware before it answers,
// longer than the read timeout, and the node then called it not running.
func TestSnapshotNeverForcesRefresh(t *testing.T) {
	f := newFakeStrata(t)
	r := NewStrata(f.port())
	r.Snapshot(context.Background())
	if len(f.queries) != 1 || f.queries[0] != "" {
		t.Errorf("queries %q", f.queries)
	}
	if r.slow.hc.Timeout < time.Minute {
		t.Errorf("load and unload wait only %v", r.slow.hc.Timeout)
	}
}

func TestSnapshotNotRunning(t *testing.T) {
	f := newFakeStrata(t)
	port := f.port()
	f.srv.Close()
	s := NewStrata(port).Snapshot(context.Background())
	if s.State != protocol.HostNotRunning || s.VRAMUsedGB != nil || len(s.Loaded) != 0 {
		t.Errorf("%+v", s)
	}
}

func TestSnapshotUnexpectedShapes(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"html":                   {200, `<html>hello</html>`},
		"empty object":           {200, `{}`},
		"instances null":         {200, `{"instances":null,"installed":{"models":[]}}`},
		"instances missing":      {200, `{"installed":{"models":[]}}`},
		"instances object":       {200, `{"instances":{},"installed":{"models":[]}}`},
		"installed missing":      {200, `{"instances":[]}`},
		"models missing":         {200, `{"instances":[],"installed":{}}`},
		"models not a list":      {200, `{"instances":[],"installed":{"models":5}}`},
		"element not an object":  {200, `{"instances":["x"],"installed":{"models":[]}}`},
		"model element a number": {200, `{"instances":[],"installed":{"models":[3]}}`},
		"instances no id":        {200, `{"instances":[{"label":"x"}],"installed":{"models":[]}}`},
		"models no id":           {200, `{"instances":[],"installed":{"models":[{"ready":true}]}}`},
		"forbidden":              {403, `{"error":"bad-host"}`},
		"server error":           {500, `{"instances":[],"installed":{"models":[]}}`},
		"not found":              {404, `nope`},
		"too large":              {200, `{"instances":[],"installed":{"models":[]},"pad":"` + strings.Repeat("a", maxNativeBytes) + `"}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeStrata(t)
			f.set(func() { f.native, f.nativeStatus = c.body, c.status })
			s := NewStrata(f.port()).Snapshot(context.Background())
			if s.State != protocol.HostUnexpected || s.VRAMUsedGB != nil || len(s.Loaded) != 0 || len(s.Installed) != 0 {
				t.Errorf("%+v", s)
			}
		})
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer other.Close()
	f := newFakeStrata(t)
	f.set(func() {
		f.extra = func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, other.URL+"/api/native", http.StatusFound)
			return true
		}
	})
	s := NewStrata(f.port()).Snapshot(context.Background())
	if s.State != protocol.HostUnexpected || hits != 0 {
		t.Errorf("state %q, redirect target hit %d times", s.State, hits)
	}
}

func TestNoProxy(t *testing.T) {
	if NewStrata(8791).hc.Transport.(*http.Transport).Proxy != nil {
		t.Error("the Strata client must never use a proxy")
	}
	if got := NewStrata(8791).base; got != "http://127.0.0.1:8791" {
		t.Errorf("base %q", got)
	}
}

func TestMemoryNeverBecomesZero(t *testing.T) {
	cases := map[string]string{
		"null":      `{"hardware":{"vramUsedGb":null,"vramTotalGb":null,"ramUsedGb":null,"ramTotalGb":null}}`,
		"strings":   `{"hardware":{"vramUsedGb":"9","vramTotalGb":"12","ramUsedGb":"x","ramTotalGb":true}}`,
		"negative":  `{"hardware":{"vramUsedGb":-1,"vramTotalGb":-2,"ramUsedGb":-3,"ramTotalGb":-4}}`,
		"empty":     `{"hardware":{}}`,
		"hardware?": `{"hardware":5}`,
		"html":      `<html>`,
		"missing":   `{"other":1}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeStrata(t)
			f.set(func() { f.monitor = body })
			s := NewStrata(f.port()).Snapshot(context.Background())
			if s.State != protocol.HostOK {
				t.Fatalf("a memory problem does not make Strata unexpected: %q", s.State)
			}
			if s.VRAMUsedGB != nil || s.VRAMTotalGB != nil || s.RAMUsedGB != nil || s.RAMTotalGB != nil {
				t.Errorf("must be null: %v %v %v %v", s.VRAMUsedGB, s.VRAMTotalGB, s.RAMUsedGB, s.RAMTotalGB)
			}
		})
	}
	t.Run("monitor route missing", func(t *testing.T) {
		f := newFakeStrata(t)
		f.set(func() { f.monitorStatus, f.monitor = 404, "no" })
		if s := NewStrata(f.port()).Snapshot(context.Background()); s.State != protocol.HostOK || s.RAMTotalGB != nil {
			t.Errorf("%+v", s)
		}
	})
	t.Run("one value only and top level", func(t *testing.T) {
		f := newFakeStrata(t)
		f.set(func() { f.monitor = `{"vramTotalGb":12,"vramUsedGb":0}` })
		s := NewStrata(f.port()).Snapshot(context.Background())
		if s.VRAMTotalGB == nil || *s.VRAMTotalGB != 12 || s.VRAMUsedGB == nil || *s.VRAMUsedGB != 0 || s.RAMUsedGB != nil {
			t.Errorf("a real zero stays a zero, a missing value stays null: %v %v %v", s.VRAMUsedGB, s.VRAMTotalGB, s.RAMUsedGB)
		}
	})
}

func TestTextFromTheHostIsCleanedAndCut(t *testing.T) {
	long := strings.Repeat("é", 300)
	f := newFakeStrata(t)
	f.set(func() {
		f.native = nativeDoc([]string{`{"model":"m\u202e1","label":"` + long + `","status":"rea\u0000dy\n"}`}, []string{`{"model":"` + long + `","model_name":"n\u0007ame","ready":true,"diskGb":-5}`})
	})
	s := NewStrata(f.port()).Snapshot(context.Background())
	if s.State != protocol.HostOK {
		t.Fatal(s.State)
	}
	l := s.Loaded[0]
	if l.Model != "m1" || l.Status != "ready" || len(l.Label) > protocol.MaxLLMString || !strings.HasPrefix(long, l.Label) {
		t.Errorf("%+v", l)
	}
	m := s.Installed[0]
	if len(m.Model) > protocol.MaxLLMString || m.Name != "name" || m.DiskGB != nil {
		t.Errorf("%+v", m)
	}
}

func TestListsAreCutToTheLimit(t *testing.T) {
	var ins, mods []string
	for i := 0; i < 150; i++ {
		ins = append(ins, `{"model":"i`+itoa(i)+`"}`)
		mods = append(mods, `{"model":"m`+itoa(i)+`","ready":true}`)
	}
	f := newFakeStrata(t)
	f.set(func() { f.native = nativeDoc(ins, mods) })
	s := NewStrata(f.port()).Snapshot(context.Background())
	if len(s.Loaded) != protocol.MaxLLMModels || len(s.Installed) != protocol.MaxLLMModels {
		t.Errorf("%d %d", len(s.Loaded), len(s.Installed))
	}
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestLoadSendsTheOperationAndReadsTheRefusal(t *testing.T) {
	f := newFakeStrata(t)
	r := NewStrata(f.port())
	if refusal, err := r.Load(context.Background(), "llama3", false, 0, Snapshot{}); refusal != "" || err != nil {
		t.Fatalf("accepted: %q %v", refusal, err)
	}
	if got := f.ops[0]; got != `{"kind":"load","args":{"model":"llama3"}}` {
		t.Errorf("body %s", got)
	}
	if len(f.violations) != 0 {
		t.Errorf("guard: %v", f.violations)
	}
	for name, c := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"busy string":    {409, `{"error":"Finish or cancel native requests before switching models."}`, "Finish or cancel native requests before switching models."},
		"message":        {400, `{"message":"This model is not installed. Download and prepare it first."}`, "This model is not installed. Download and prepare it first."},
		"error object":   {400, `{"error":{"message":"nope","code":"x"}}`, "nope"},
		"no text":        {409, `<html>`, "Strata refused the request (HTTP 409)."},
		"control chars":  {400, "{\"error\":\"bad\\u0000 \\u202etext\"}", "bad text"},
		"empty error":    {400, `{"error":""}`, "Strata refused the request (HTTP 400)."},
		"other 4xx":      {403, `{"error":"Open the local Strata app to use host controls."}`, "Open the local Strata app to use host controls."},
		"error is array": {400, `{"error":[1]}`, "Strata refused the request (HTTP 400)."},
	} {
		f.set(func() { f.opStatus, f.opBody = c.status, c.body })
		refusal, err := r.Load(context.Background(), "llama3", false, 0, Snapshot{})
		if err != nil || refusal != c.want {
			t.Errorf("%s: %q %v, want %q", name, refusal, err, c.want)
		}
	}
	f.set(func() { f.opStatus, f.opBody = 500, "boom" })
	if refusal, err := r.Load(context.Background(), "llama3", false, 0, Snapshot{}); err == nil || refusal != "" {
		t.Errorf("a 500 is an error, not a refusal: %q %v", refusal, err)
	}
	port := f.port()
	f.srv.Close()
	if _, err := NewStrata(port).Load(context.Background(), "x", false, 0, Snapshot{}); err == nil {
		t.Error("nothing answers: an error")
	}
}

func TestOnlyLoopbackEverGuardOfTheFake(t *testing.T) {
	// the fake itself must refuse what the real guard refuses, so the tests above mean something
	f := newFakeStrata(t)
	for name, h := range map[string]map[string]string{"origin": {"Origin": "http://evil.example"}, "site": {"Sec-Fetch-Site": "cross-site"}} {
		req, _ := http.NewRequest("GET", f.srv.URL+"/api/native", nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 403 {
			t.Errorf("%s: %v %v", name, resp, err)
		}
	}
}
