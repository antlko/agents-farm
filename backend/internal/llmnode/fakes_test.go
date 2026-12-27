package llmnode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"agent-farm/internal/protocol"
)

// fakeStrata is a Strata desktop host built from the source shapes: GET
// /api/native, GET /api/monitor, POST /api/native/operations, and its request
// guard (loopback Host; no Origin or Sec-Fetch-Site from a plain client).
type fakeStrata struct {
	t   *testing.T
	srv *httptest.Server

	mu            sync.Mutex
	native        string
	nativeStatus  int
	monitor       string
	monitorStatus int
	opStatus      int
	opBody        string
	ops           []string // bodies of POST /api/native/operations
	unloads       []string // paths of POST /api/native/instances/:id/unload
	unloadStatus  int      // 0: 202
	unloadBody    string
	queries       []string // raw queries of GET /api/native
	violations    []string
	extra         func(w http.ResponseWriter, r *http.Request) bool
}

func newFakeStrata(t *testing.T) *fakeStrata {
	f := &fakeStrata{t: t, nativeStatus: 200, monitorStatus: 200, opStatus: 202, opBody: `{"id":"job-1","state":"running"}`}
	f.native = nativeDoc([]string{`{"id":"i1","apiModelId":"qwen-api","model":"qwen3-coder","label":"Qwen3 Coder","status":"ready","context":65536}`},
		[]string{
			`{"model":"qwen3-coder","model_name":"Qwen3 Coder 30B","ready":true,"diskGb":17.5}`,
			`{"model":"llama3","model_name":"Llama 3 8B","ready":true,"diskGb":4.7}`,
			`{"model":"half","model_name":"Half downloaded","ready":false}`,
		})
	f.monitor = `{"hardware":{"vramUsedGb":9.5,"vramTotalGb":12,"ramUsedGb":20.25,"ramTotalGb":32,"gpuTempC":61}}`
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeStrata) port() int { return f.srv.Listener.Addr().(*net.TCPAddr).Port }

// nativeDoc builds a /api/native answer, with the internal keys the real host strips
// (they must never reach the farm even if a host leaks them).
func nativeDoc(instances, models []string) string {
	return fmt.Sprintf(`{"available":true,"checking":false,"downloadDirectory":"C:\\Users\\secretuser\\models","instances":[%s],"installed":{"models":[%s]},"jobs":[],"configPath":"C:\\secret\\cfg.json","key":"sk-leaked-1234"}`,
		strings.Join(instances, ","), strings.Join(models, ","))
}

func (f *fakeStrata) set(fn func()) { f.mu.Lock(); defer f.mu.Unlock(); fn() }

func (f *fakeStrata) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	host, _, _ := net.SplitHostPort(r.Host)
	if host != "127.0.0.1" && host != "localhost" {
		f.violations = append(f.violations, "host "+r.Host)
		http.Error(w, `{"error":"bad-host"}`, 403)
		return
	}
	if _, ok := r.Header["Origin"]; ok {
		f.violations = append(f.violations, "origin")
		http.Error(w, `{"error":"bad-origin"}`, 403)
		return
	}
	if r.Header.Get("Sec-Fetch-Site") != "" {
		f.violations = append(f.violations, "sec-fetch-site")
		http.Error(w, `{"error":"bad-site"}`, 403)
		return
	}
	if r.Header.Get("X-Strata-Token") != "" {
		f.violations = append(f.violations, "token header sent")
	}
	if f.extra != nil && f.extra(w, r) {
		return
	}
	switch {
	case r.URL.Path == "/api/native" && r.Method == "GET":
		f.queries = append(f.queries, r.URL.RawQuery)
		w.WriteHeader(f.nativeStatus)
		io.WriteString(w, f.native)
	case r.URL.Path == "/api/monitor" && r.Method == "GET":
		w.WriteHeader(f.monitorStatus)
		io.WriteString(w, f.monitor)
	case r.URL.Path == "/api/native/operations" && r.Method == "POST":
		b, _ := io.ReadAll(r.Body)
		f.ops = append(f.ops, string(b))
		w.WriteHeader(f.opStatus)
		io.WriteString(w, f.opBody)
	case strings.HasPrefix(r.URL.Path, "/api/native/instances/") && strings.HasSuffix(r.URL.Path, "/unload") && r.Method == "POST":
		f.unloads = append(f.unloads, r.URL.Path)
		if f.unloadStatus != 0 {
			w.WriteHeader(f.unloadStatus)
		} else {
			w.WriteHeader(202)
		}
		io.WriteString(w, f.unloadBody)
	case r.URL.Path == "/v1/models":
		w.WriteHeader(401) // a sharing listener that wants a key
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeStrata) opCount() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.ops) }

// fakeFarm is the LLM node API of the farm.
type fakeFarm struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	key      string
	reports  []protocol.LLMReportRequest
	rawBody  []string
	next     *protocol.LLMCommand // handed over once
	regErr   string               // error code to answer register with
	regCalls int
	status   int // forced status for report (0: normal)
}

func newFakeFarm(t *testing.T) *fakeFarm {
	f := &fakeFarm{t: t, key: protocol.LLMKeyPrefix + "secretkey000"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeFarm) errorJSON(w http.ResponseWriter, status int, code, msg string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(protocol.ErrorBody{Error: code, Message: msg})
}

func (f *fakeFarm) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	switch r.URL.Path {
	case protocol.PathLLMRegister:
		f.regCalls++
		var rq protocol.LLMRegisterRequest
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rq); err != nil || rq.Name == "" || rq.OS == "" {
			f.errorJSON(w, 400, protocol.ErrInvalid, "bad body")
			return
		}
		switch {
		case f.regErr == "token_used":
			f.errorJSON(w, 401, protocol.ErrTokenUsed, "used")
		case f.regErr == "token_expired":
			f.errorJSON(w, 401, protocol.ErrTokenExpired, "expired")
		case !strings.HasPrefix(rq.Token, protocol.LLMTokenPrefix):
			f.errorJSON(w, 401, protocol.ErrUnauthorized, "unknown")
		default:
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(protocol.LLMRegisterResponse{ID: 7, Name: rq.Name, NodeKey: f.key})
		}
	case protocol.PathLLMReport:
		if f.status != 0 {
			f.errorJSON(w, f.status, protocol.ErrUnauthorized, "no")
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+f.key {
			f.errorJSON(w, 401, protocol.ErrUnauthorized, "bad key")
			return
		}
		var rq protocol.LLMReportRequest
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rq); err != nil {
			f.errorJSON(w, 400, protocol.ErrInvalid, err.Error())
			return
		}
		f.reports = append(f.reports, rq)
		f.rawBody = append(f.rawBody, string(body))
		out := protocol.LLMReportResponse{Command: f.next}
		f.next = nil
		json.NewEncoder(w).Encode(out)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeFarm) give(c protocol.LLMCommand) { f.mu.Lock(); f.next = &c; f.mu.Unlock() }

func (f *fakeFarm) last() protocol.LLMReportRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reports) == 0 {
		f.t.Fatal("no report yet")
	}
	return f.reports[len(f.reports)-1]
}
