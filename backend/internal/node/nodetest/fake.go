// Package nodetest is a fake worker-API server for tests (httptest). It
// implements the node protocol of spec 6.6 in memory and records what the
// worker sent. It is test support, not part of the farm-node binary.
package nodetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-farm/internal/protocol"
)

// Key is the node key the fake accepts.
const Key = "fnk_testkey"

// StepKey identifies a step attempt.
type StepKey struct {
	Step    int64
	Attempt int
}

// Fake is the in-memory server.
type Fake struct {
	*httptest.Server

	mu         sync.Mutex
	Queue      []protocol.Assignment
	Patches    map[int64][]byte
	Logs       map[StepKey][]byte
	Results    map[StepKey]protocol.ResultRequest
	StartedSHA map[StepKey]string
	Secrets    map[string]string
	GitCred    *protocol.GitCredential
	Stops      []protocol.Stop
	// Instructions are given in every heartbeat answer until the worker reports a
	// result for them (like the farm does); InstructionResults keeps what it said.
	Instructions       []protocol.Instruction
	InstructionResults map[int64]protocol.InstructionResult
	// CacheClears are given in every answer until a report names their id in Cleared;
	// CacheReports keeps the reports.
	CacheClears  []protocol.CacheClear
	CacheReports []protocol.CacheReport
	cacheAcked   map[int64]bool
	Paused       bool
	Hellos       []protocol.HelloRequest
	Heartbeats   []protocol.HeartbeatRequest
	Registered   []protocol.RegisterRequest
	SecretCalls  int
	// SecretsLost makes /secrets answer 409 stale_attempt, like a step the
	// server marked lost. With ReviveOnHeartbeat a heartbeat that lists a step
	// clears it.
	SecretsLost       bool
	ReviveOnHeartbeat bool
	// ChunkLimit, when > 0, makes /logs accept at most that many bytes per call
	// (the server still answers with the true next_offset).
	CurrentAttempt map[int64]int // when set, other attempts get 409 stale_attempt
	ResultCh       chan StepKey
	Claims         int
	// FarmSlots is the slot count answered in hello and heartbeat (default 1,
	// like a new farm). OldServer answers 0, like a farm older than round 1.
	FarmSlots int
	OldServer bool
	// Artifacts holds the uploaded screenshots. ArtifactStatus, when not 0, is
	// answered to every upload instead of 204.
	Artifacts      map[StepKey]map[string][]byte
	ArtifactStatus int
	// OnResult, when set, is called before a result is recorded and answered
	// (tests use it to look at the worker's state at that moment).
	OnResult func(StepKey, protocol.ResultRequest)
}

// New starts a fake server.
func New() *Fake {
	f := &Fake{
		Patches: map[int64][]byte{}, Logs: map[StepKey][]byte{}, Results: map[StepKey]protocol.ResultRequest{},
		StartedSHA: map[StepKey]string{}, Secrets: map[string]string{}, CurrentAttempt: map[int64]int{},
		ResultCh: make(chan StepKey, 64), FarmSlots: 1, Artifacts: map[StepKey]map[string][]byte{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("POST "+protocol.PathRegister, f.register)
	mux.HandleFunc("POST "+protocol.PathHello, f.auth(f.hello))
	mux.HandleFunc("POST "+protocol.PathHeartbeat, f.auth(f.heartbeat))
	mux.HandleFunc("POST "+protocol.PathClaim, f.auth(f.claim))
	mux.HandleFunc("POST "+protocol.PathStepPrefix+"{id}"+protocol.SuffixStarted, f.auth(f.step(f.started)))
	mux.HandleFunc("POST "+protocol.PathStepPrefix+"{id}"+protocol.SuffixSecrets, f.auth(f.step(f.secrets)))
	mux.HandleFunc("GET "+protocol.PathStepPrefix+"{id}"+protocol.SuffixPatch, f.auth(f.step(f.getPatch)))
	mux.HandleFunc("PUT "+protocol.PathStepPrefix+"{id}"+protocol.SuffixPatch, f.auth(f.step(f.putPatch)))
	mux.HandleFunc("POST "+protocol.PathStepPrefix+"{id}"+protocol.SuffixLogs, f.auth(f.step(f.logs)))
	mux.HandleFunc("POST "+protocol.PathStepPrefix+"{id}"+protocol.SuffixResult, f.auth(f.step(f.result)))
	mux.HandleFunc("PUT "+protocol.PathStepPrefix+"{id}"+protocol.SuffixArtifacts+"/{name}", f.auth(f.step(f.putArtifact)))
	f.Server = httptest.NewServer(mux)
	return f
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, protocol.ErrorBody{Error: code, Message: msg})
}

func (f *Fake) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+Key {
			apiErr(w, 401, protocol.ErrUnauthorized, "bad key")
			return
		}
		if r.Header.Get(protocol.HeaderProtocol) != "1" {
			apiErr(w, 426, protocol.ErrUpgradeRequired, "upgrade")
			return
		}
		h(w, r)
	}
}

func (f *Fake) register(w http.ResponseWriter, r *http.Request) {
	var rq protocol.RegisterRequest
	_ = json.NewDecoder(r.Body).Decode(&rq)
	f.mu.Lock()
	f.Registered = append(f.Registered, rq)
	f.mu.Unlock()
	if rq.Token != "reg_good" {
		apiErr(w, 401, protocol.ErrTokenExpired, "This token has expired. Create a new one in the dashboard.")
		return
	}
	name := rq.Name
	if name == "" {
		name = "worker"
	}
	writeJSON(w, 201, protocol.RegisterResponse{WorkerID: 7, Name: name, NodeKey: Key})
}

func (f *Fake) hello(w http.ResponseWriter, r *http.Request) {
	var rq protocol.HelloRequest
	_ = json.NewDecoder(r.Body).Decode(&rq)
	f.mu.Lock()
	f.Hellos = append(f.Hellos, rq)
	slots := f.slotsAnswerLocked()
	f.mu.Unlock()
	writeJSON(w, 200, protocol.HelloResponse{WorkerID: 7, Name: "fake", SlotCPUs: 2, SlotMemoryMB: 4096, HeartbeatS: 1, ClaimIntervalS: 1, LeaseS: 60, Slots: slots})
}

func (f *Fake) heartbeat(w http.ResponseWriter, r *http.Request) {
	var rq protocol.HeartbeatRequest
	_ = json.NewDecoder(r.Body).Decode(&rq)
	f.mu.Lock()
	f.Heartbeats = append(f.Heartbeats, rq)
	if f.ReviveOnHeartbeat && len(rq.Steps) > 0 {
		f.SecretsLost = false
	}
	for _, r := range rq.InstructionResults {
		if f.InstructionResults == nil {
			f.InstructionResults = map[int64]protocol.InstructionResult{}
		}
		f.InstructionResults[r.ID] = r
	}
	if rq.Cache != nil {
		f.CacheReports = append(f.CacheReports, *rq.Cache)
		if f.cacheAcked == nil {
			f.cacheAcked = map[int64]bool{}
		}
		for _, id := range rq.Cache.Cleared {
			f.cacheAcked[id] = true
		}
	}
	clears := []protocol.CacheClear{}
	for _, c := range f.CacheClears {
		if !f.cacheAcked[c.ID] {
			clears = append(clears, c)
		}
	}
	todo := []protocol.Instruction{}
	for _, in := range f.Instructions {
		if _, done := f.InstructionResults[in.ID]; !done {
			todo = append(todo, in)
		}
	}
	stops := append([]protocol.Stop{}, f.Stops...)
	paused := f.Paused
	slots := f.slotsAnswerLocked()
	f.mu.Unlock()
	writeJSON(w, 200, protocol.HeartbeatResponse{Paused: paused, Stop: stops, Slots: slots, Instructions: todo, CacheClears: clears})
}

func (f *Fake) slotsAnswerLocked() int {
	if f.OldServer {
		return 0
	}
	return f.FarmSlots
}

// SetFarmSlots sets the slot count answered from now on.
func (f *Fake) SetFarmSlots(n int) {
	f.mu.Lock()
	f.FarmSlots = n
	f.mu.Unlock()
}

func (f *Fake) putArtifact(w http.ResponseWriter, r *http.Request, id int64, attempt int) {
	b, _ := io.ReadAll(io.LimitReader(r.Body, protocol.MaxArtifactBytes+1))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ArtifactStatus != 0 {
		apiErr(w, f.ArtifactStatus, protocol.ErrInvalid, "refused")
		return
	}
	k := StepKey{id, attempt}
	if f.Artifacts[k] == nil {
		f.Artifacts[k] = map[string][]byte{}
	}
	f.Artifacts[k][r.PathValue("name")] = b
	w.WriteHeader(204)
}

// ArtifactNames returns the names of the screenshots uploaded for a step, sorted.
func (f *Fake) ArtifactNames(step int64, attempt int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for n := range f.Artifacts[StepKey{step, attempt}] {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// HelloCount returns how many hellos arrived.
func (f *Fake) HelloCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Hellos)
}

// HelloList returns a copy of all hellos received.
func (f *Fake) HelloList() []protocol.HelloRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.HelloRequest(nil), f.Hellos...)
}

// LastHello returns the latest hello.
func (f *Fake) LastHello() (protocol.HelloRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.Hellos) == 0 {
		return protocol.HelloRequest{}, false
	}
	return f.Hellos[len(f.Hellos)-1], true
}

func (f *Fake) claim(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Claims++
	if f.Paused {
		idle := protocol.IdlePaused
		writeJSON(w, 200, protocol.ClaimResponse{IdleReason: &idle})
		return
	}
	if len(f.Queue) == 0 {
		idle := protocol.IdleNoWork
		writeJSON(w, 200, protocol.ClaimResponse{IdleReason: &idle})
		return
	}
	a := f.Queue[0]
	f.Queue = f.Queue[1:]
	f.CurrentAttempt[a.StepID] = a.Attempt
	writeJSON(w, 200, protocol.ClaimResponse{Assignment: &a})
}

func (f *Fake) step(h func(w http.ResponseWriter, r *http.Request, id int64, attempt int)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		attempt, _ := strconv.Atoi(r.URL.Query().Get("attempt"))
		f.mu.Lock()
		cur, known := f.CurrentAttempt[id]
		f.mu.Unlock()
		if known && cur != attempt {
			apiErr(w, 409, protocol.ErrStaleAttempt, "stale")
			return
		}
		h(w, r, id, attempt)
	}
}

func (f *Fake) started(w http.ResponseWriter, r *http.Request, id int64, attempt int) {
	var rq protocol.StartedRequest
	_ = json.NewDecoder(r.Body).Decode(&rq)
	f.mu.Lock()
	f.StartedSHA[StepKey{id, attempt}] = rq.BaseSHA
	f.mu.Unlock()
	w.WriteHeader(204)
}

func (f *Fake) secrets(w http.ResponseWriter, r *http.Request, id int64, attempt int) {
	f.mu.Lock()
	f.SecretCalls++
	if f.SecretsLost {
		f.mu.Unlock()
		apiErr(w, 409, protocol.ErrStaleAttempt, "stale")
		return
	}
	resp := protocol.SecretsResponse{Secrets: map[string]string{}, Git: f.GitCred}
	for k, v := range f.Secrets {
		resp.Secrets[k] = v
	}
	f.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, resp)
}

func (f *Fake) getPatch(w http.ResponseWriter, r *http.Request, id int64, attempt int) {
	f.mu.Lock()
	p := f.Patches[id]
	f.mu.Unlock()
	w.Write(p)
}

func (f *Fake) putPatch(w http.ResponseWriter, r *http.Request, id int64, attempt int) {
	b, _ := io.ReadAll(io.LimitReader(r.Body, protocol.MaxPatchBytes+1))
	f.mu.Lock()
	f.Patches[id] = b
	f.mu.Unlock()
	sum := sha256.Sum256(b)
	writeJSON(w, 200, protocol.PatchResponse{SHA256: hex.EncodeToString(sum[:])})
}

func (f *Fake) logs(w http.ResponseWriter, r *http.Request, id int64, attempt int) {
	off, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	b, _ := io.ReadAll(io.LimitReader(r.Body, protocol.MaxLogChunk+1))
	f.mu.Lock()
	defer f.mu.Unlock()
	k := StepKey{id, attempt}
	cur := int64(len(f.Logs[k]))
	if off != cur {
		writeJSON(w, 409, protocol.ErrorBody{Error: protocol.ErrOffsetMismatch, Message: "offset", NextOffset: &cur})
		return
	}
	f.Logs[k] = append(f.Logs[k], b...)
	writeJSON(w, 200, protocol.LogsResponse{NextOffset: int64(len(f.Logs[k]))})
}

func (f *Fake) result(w http.ResponseWriter, r *http.Request, id int64, attempt int) {
	var rq protocol.ResultRequest
	_ = json.NewDecoder(r.Body).Decode(&rq)
	f.mu.Lock()
	k := StepKey{id, attempt}
	hook := f.OnResult
	f.mu.Unlock()
	if hook != nil {
		hook(k, rq)
	}
	f.mu.Lock()
	f.Results[k] = rq
	f.mu.Unlock()
	select {
	case f.ResultCh <- k:
	default:
	}
	writeJSON(w, 200, protocol.EmptyObject{})
}

// Enqueue adds an assignment for the next claim.
func (f *Fake) Enqueue(a protocol.Assignment) {
	f.mu.Lock()
	f.Queue = append(f.Queue, a)
	f.mu.Unlock()
}

// Result returns the recorded result of a step.
func (f *Fake) Result(step int64, attempt int) (protocol.ResultRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.Results[StepKey{step, attempt}]
	return r, ok
}

// Log returns the uploaded log.
func (f *Fake) Log(step int64, attempt int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.Logs[StepKey{step, attempt}])
}

// Patch returns the stored patch.
func (f *Fake) Patch(step int64) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.Patches[step]...)
}

// SetPatch stores a patch for a step (so has_patch can be true).
func (f *Fake) SetPatch(step int64, p []byte) {
	f.mu.Lock()
	f.Patches[step] = p
	f.mu.Unlock()
}

// WaitResult waits for the result of a step.
func (f *Fake) WaitResult(step int64, attempt int, d time.Duration) (protocol.ResultRequest, error) {
	deadline := time.After(d)
	for {
		if r, ok := f.Result(step, attempt); ok {
			return r, nil
		}
		select {
		case <-f.ResultCh:
		case <-time.After(200 * time.Millisecond):
		case <-deadline:
			return protocol.ResultRequest{}, fmt.Errorf("no result for step %d attempt %d within %v", step, attempt, d)
		}
	}
}

// SetStops sets the stop list returned by heartbeats.
func (f *Fake) SetStops(s []protocol.Stop) {
	f.mu.Lock()
	f.Stops = s
	f.mu.Unlock()
}

// SetPaused sets the dashboard pause flag.
func (f *Fake) SetPaused(p bool) {
	f.mu.Lock()
	f.Paused = p
	f.mu.Unlock()
}

// HeartbeatCount returns how many heartbeats arrived.
func (f *Fake) HeartbeatCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Heartbeats)
}

// LastHeartbeat returns the latest heartbeat.
func (f *Fake) LastHeartbeat() (protocol.HeartbeatRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.Heartbeats) == 0 {
		return protocol.HeartbeatRequest{}, false
	}
	return f.Heartbeats[len(f.Heartbeats)-1], true
}

// URLHost returns host:port of the server.
func (f *Fake) URLHost() string { return strings.TrimPrefix(f.URL, "http://") }

// SetInstructions sets the instructions given until a result arrives.
func (f *Fake) SetInstructions(in ...protocol.Instruction) {
	f.mu.Lock()
	f.Instructions = in
	f.mu.Unlock()
}

// SetCacheClears sets the clears given until a report names their id.
func (f *Fake) SetCacheClears(c ...protocol.CacheClear) {
	f.mu.Lock()
	f.CacheClears = c
	f.mu.Unlock()
}

// CacheReportsSent returns every cache report the worker sent, oldest first.
func (f *Fake) CacheReportsSent() []protocol.CacheReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.CacheReport(nil), f.CacheReports...)
}

// LastCacheReport returns the newest cache report the worker sent.
func (f *Fake) LastCacheReport() (protocol.CacheReport, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.CacheReports) == 0 {
		return protocol.CacheReport{}, false
	}
	return f.CacheReports[len(f.CacheReports)-1], true
}

// InstructionResult returns what the worker reported for an instruction.
func (f *Fake) InstructionResult(id int64) (protocol.InstructionResult, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.InstructionResults[id]
	return r, ok
}
