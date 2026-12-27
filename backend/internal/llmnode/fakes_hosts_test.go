package llmnode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

// fakeOllama is Ollama from its documented shapes: GET /api/tags, GET /api/ps and
// POST /api/generate with keep_alive. A preload (keep_alive -1) answers only when
// released; an unload (keep_alive 0) takes the model out of /api/ps at once.
type fakeOllama struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	tags       string // "" builds it from installed
	installed  []string
	loaded     []string
	status     int // forced status of every call (0: normal)
	genStatus  int
	genBody    string
	release    chan struct{} // a preload waits for this to be closed (nil: answers at once)
	gens       []string      // bodies of POST /api/generate
	creates    []string      // bodies of POST /api/create
	createCode int           // forced status of a create (0: 200)
	createBody string
	paths      []string // method and path of every call
	violations []string
	shows      map[string]string // POST /api/show: the answer for a model (a model not here: 404)
	showCalls  []string          // the models asked about
}

func newFakeOllama(t *testing.T) *fakeOllama {
	f := &fakeOllama{t: t, installed: []string{"llama3.1:8b", "hf.co/org/m:Q4", "qwen3:30b"}, loaded: []string{"qwen3:30b"}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOllama) port() int     { return f.srv.Listener.Addr().(*net.TCPAddr).Port }
func (f *fakeOllama) set(fn func()) { f.mu.Lock(); defer f.mu.Unlock(); fn() }
func (f *fakeOllama) gensCopy() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.gens...)
}

func (f *fakeOllama) shown() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.showCalls...)
}

func (f *fakeOllama) tagsDoc() string {
	if f.tags != "" {
		return f.tags
	}
	var es []string
	for _, n := range f.installed {
		es = append(es, fmt.Sprintf(`{"name":%q,"model":%q,"modified_at":"2025-01-01T00:00:00Z","size":4920000000,"digest":"abc","details":{"family":"llama"}}`, n, n))
	}
	return `{"models":[` + strings.Join(es, ",") + `]}`
}

func (f *fakeOllama) psDoc() string {
	var es []string
	for _, n := range f.loaded {
		es = append(es, fmt.Sprintf(`{"name":%q,"model":%q,"size":6000000000,"size_vram":5000000000,"context_length":8192,"expires_at":"2318-01-01T00:00:00Z"}`, n, n))
	}
	return `{"models":[` + strings.Join(es, ",") + `]}`
}

func (f *fakeOllama) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	if _, ok := r.Header["Origin"]; ok {
		f.violations = append(f.violations, "origin")
	}
	if r.Header.Get("Authorization") != "" {
		f.violations = append(f.violations, "authorization sent")
	}
	if f.status != 0 {
		st := f.status
		f.mu.Unlock()
		w.WriteHeader(st)
		return
	}
	switch {
	case r.URL.Path == "/api/tags" && r.Method == "GET":
		doc := f.tagsDoc()
		f.mu.Unlock()
		io.WriteString(w, doc)
	case r.URL.Path == "/api/ps" && r.Method == "GET":
		doc := f.psDoc()
		f.mu.Unlock()
		io.WriteString(w, doc)
	case r.URL.Path == "/api/generate" && r.Method == "POST":
		b, _ := io.ReadAll(r.Body)
		f.gens = append(f.gens, string(b))
		var body struct {
			Model     string `json:"model"`
			KeepAlive int    `json:"keep_alive"`
			Prompt    string `json:"prompt"`
		}
		_ = json.Unmarshal(b, &body)
		if body.Prompt != "" {
			f.violations = append(f.violations, "prompt sent")
		}
		st, out, rel := f.genStatus, f.genBody, f.release
		f.mu.Unlock()
		if body.KeepAlive == 0 {
			f.mu.Lock()
			var keep []string
			for _, n := range f.loaded {
				if n != body.Model {
					keep = append(keep, n)
				}
			}
			f.loaded = keep
			f.mu.Unlock()
		} else if rel != nil {
			select {
			case <-rel:
			case <-r.Context().Done():
				return
			}
		}
		if st != 0 {
			w.WriteHeader(st)
			io.WriteString(w, out)
			return
		}
		if body.KeepAlive != 0 {
			f.mu.Lock()
			f.loaded = append(f.loaded, body.Model)
			f.mu.Unlock()
		}
		io.WriteString(w, `{"model":"`+body.Model+`","done":true,"done_reason":"load"}`)
	case r.URL.Path == "/api/show" && r.Method == "POST":
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(b, &body)
		f.showCalls = append(f.showCalls, body.Model)
		doc, ok := f.shows[body.Model]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, doc)
	case r.URL.Path == "/api/create" && r.Method == "POST":
		b, _ := io.ReadAll(r.Body)
		f.creates = append(f.creates, string(b))
		var body struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(b, &body)
		code, out := f.createCode, f.createBody
		if code == 0 {
			f.installed = append(f.installed, body.Model) // the copy is a model of Ollama now
		}
		f.mu.Unlock()
		if code != 0 {
			w.WriteHeader(code)
			io.WriteString(w, out)
			return
		}
		io.WriteString(w, `{"status":"success"}`)
	default:
		f.mu.Unlock()
		http.NotFound(w, r)
	}
}

// fakeOpenAI is a plain OpenAI-compatible server: GET /v1/models only.
type fakeOpenAI struct {
	t   *testing.T
	srv *httptest.Server

	mu     sync.Mutex
	models string
	status int
	calls  []string // method and path of every call
}

func newFakeOpenAI(t *testing.T, ids ...string) *fakeOpenAI {
	f := &fakeOpenAI{t: t}
	var es []string
	for _, id := range ids {
		es = append(es, fmt.Sprintf(`{"id":%q,"object":"model","owned_by":"x"}`, id))
	}
	f.models = `{"object":"list","data":[` + strings.Join(es, ",") + `]}`
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		if r.URL.Path != "/v1/models" || r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		io.WriteString(w, f.models)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOpenAI) port() int     { return f.srv.Listener.Addr().(*net.TCPAddr).Port }
func (f *fakeOpenAI) set(fn func()) { f.mu.Lock(); defer f.mu.Unlock(); fn() }

// hostRig is a node on any host, with a fake farm.
type hostRig struct {
	t    *testing.T
	farm *fakeFarm
	node *Node
	now  time.Time
}

func newHostRig(t *testing.T, h Host, shareURL string) *hostRig {
	r := &hostRig{t: t, farm: newFakeFarm(t), now: time.Unix(1_800_000_000, 0)}
	r.node = NewNode(Paths{Home: t.TempDir()}, h, NewFarm(r.farm.srv.URL, r.farm.key, "test"), NewSharer(r.farm.srv.URL, 1, shareURL))
	r.node.Now = func() time.Time { return r.now }
	return r
}

func (r *hostRig) tick() {
	r.t.Helper()
	if err := r.node.Tick(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

// until ticks until the command of the last report is in the state, or fails the test.
func (r *hostRig) until(state string) protocol.LLMReportRequest {
	r.t.Helper()
	for i := 0; i < 200; i++ {
		r.tick()
		if rep := r.farm.last(); rep.Command != nil && rep.Command.State == state {
			return rep
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.t.Fatalf("the command never got to %s: %+v", state, r.farm.last().Command)
	return protocol.LLMReportRequest{}
}
