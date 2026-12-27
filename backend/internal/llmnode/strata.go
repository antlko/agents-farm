package llmnode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"agent-farm/internal/protocol"
)

// DefaultStrataPort is where the Strata desktop app listens (seen on version
// 0.2.40). sourceStrataPort is what its public source says; setup tries both.
// The app shares the model to other machines on the next port.
const DefaultStrataPort = 47831

const sourceStrataPort = 8791

const (
	maxNativeBytes   = 2 << 20
	maxMonitorBytes  = 256 << 10
	maxOpAnswerBytes = 64 << 10
)

// Snapshot is what the program understood of the model server in one read. Only
// typed, cleaned values are in it; the raw answer is never kept or forwarded.
// When State is not protocol.HostOK every other field is empty or nil.
type Snapshot struct {
	State       string
	VRAMUsedGB  *float64
	VRAMTotalGB *float64
	RAMUsedGB   *float64
	RAMTotalGB  *float64
	Loaded      []protocol.LLMLoaded
	Installed   []protocol.LLMInstalled
	readyIDs    map[string]bool // every id a READY instance goes by (model, id, api id)
	instances   []instanceRef   // one per instance of any status, in the host's order
	derived     map[string]bool // Ollama: the farm's own copies of models (see ollamaDerived) that exist
	jobs        []jobRef        // the host's recent jobs, oldest first (Strata only)
}

// jobRef is one entry of the host's "jobs" list. Finished jobs stay in it for
// good, so an old error of the same model is there too: a job is matched by its
// id, never by the model alone.
type jobRef struct {
	id, kind, state, model string
	text                   string // the host's words (error, else summary), cleaned
}

// failed reports whether the job ended without loading anything.
func (j jobRef) failed() bool {
	switch strings.ToLower(j.state) {
	case "error", "failed", "cancelled", "canceled":
		return true
	}
	return false
}

// JobIDs lists the ids of the jobs the host showed.
func (s Snapshot) JobIDs() []string {
	ids := make([]string, 0, len(s.jobs))
	for _, j := range s.jobs {
		ids = append(ids, j.id)
	}
	return ids
}

// jobByID finds a job by its id.
func (s Snapshot) jobByID(id string) (jobRef, bool) {
	for _, j := range s.jobs {
		if id != "" && j.id == id {
			return j, true
		}
	}
	return jobRef{}, false
}

// runningLoadJob is the newest load job of the model that is still running.
func (s Snapshot) runningLoadJob(model string) (jobRef, bool) {
	for i := len(s.jobs) - 1; i >= 0; i-- {
		j := s.jobs[i]
		if j.id != "" && (j.kind == "" || strings.EqualFold(j.kind, "load")) && j.model == model && strings.EqualFold(j.state, "running") {
			return j, true
		}
	}
	return jobRef{}, false
}

// newestLoadJob is the newest load job of a model whose id is not in before.
func (s Snapshot) newestLoadJob(model string, before []string) (jobRef, bool) {
	for i := len(s.jobs) - 1; i >= 0; i-- {
		j := s.jobs[i]
		if j.id != "" && (j.kind == "" || strings.EqualFold(j.kind, "load")) && j.model == model && !slices.Contains(before, j.id) {
			return j, true
		}
	}
	return jobRef{}, false
}

// StatusReady is the host's word for an instance that can answer requests. Only
// such an instance counts as a loaded model; "loading", "unloading" and "error"
// do not.
const StatusReady = "ready"

// instanceRef ties a model to the host's instance id (the id its unload route
// takes; "" when the host did not give one), its status and, for an error, the
// host's own words.
type instanceRef struct {
	model, id, api string
	status         string // lower case
	detail         string
	// loaded is the context the host says the instance has; asked is the one that
	// was requested when it was loaded (the host may load less). nil: not said.
	loaded, asked *int
}

// matches reports whether the instance has this context: by the one asked at its
// load when the host says it, else by the loaded one. Not said at all: false.
func (in instanceRef) matches(ctxLen int) bool {
	switch {
	case in.asked != nil:
		return *in.asked == ctxLen
	case in.loaded != nil:
		return *in.loaded == ctxLen
	}
	return false
}

func (in instanceRef) names(name string) bool {
	return name != "" && (in.model == name || in.id == name || in.api == name)
}

// InstanceIDs returns the host ids of every instance of the model, whatever its
// status (an instance that is loading or unloading is still there to unload).
// present is false when no instance of the model exists; ids can then be empty
// strings when the host gave none.
func (s Snapshot) InstanceIDs(model string) (ids []string, present bool) {
	for _, in := range s.instances {
		if in.names(model) {
			present = true
			ids = append(ids, in.id)
		}
	}
	return ids, present
}

// ErrorOf returns the host's words for an instance of the model that is in the
// status "error" (a generic sentence when it gave none), its id, and whether
// there is one. A ready instance wins: then there is no error.
func (s Snapshot) ErrorOf(model string) (id, msg string, found bool) {
	if s.HasLoaded(model) {
		return "", "", false
	}
	for _, in := range s.instances {
		if in.names(model) && in.status == "error" {
			msg = in.detail
			if msg == "" {
				msg = "Strata could not load the model (its status is error)."
			}
			return in.id, msg, true
		}
	}
	return "", "", false
}

// IsLoading reports whether an instance of the model is in the status "loading".
func (s Snapshot) IsLoading(model string) bool {
	for _, in := range s.instances {
		if in.names(model) && in.status == "loading" {
			return true
		}
	}
	return false
}

// HasInstance reports whether an instance with this host id is still there.
func (s Snapshot) HasInstance(id string) bool {
	for _, in := range s.instances {
		if in.id == id {
			return true
		}
	}
	return false
}

// SafeInstanceID is what the host's instance ids look like ([a-z0-9-]+); anything
// else is never put into a request path.
func SafeInstanceID(id string) bool {
	if id == "" || len(id) > protocol.MaxLLMString {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// HasLoaded reports whether an instance of the model is loaded and ready now.
func (s Snapshot) HasLoaded(model string) bool { return s.readyIDs[model] }

// HasLoadedWith is HasLoaded for an instance that has this context length (0: any).
func (s Snapshot) HasLoadedWith(model string, ctxLen int) bool {
	if ctxLen == 0 {
		return s.HasLoaded(model)
	}
	for _, in := range s.instances {
		if in.names(model) && in.status == StatusReady && in.matches(ctxLen) {
			return true
		}
	}
	return false
}

// FindInstalled returns the installed entry of a model.
func (s Snapshot) FindInstalled(model string) (protocol.LLMInstalled, bool) {
	for _, m := range s.Installed {
		if m.Model == model {
			return m, true
		}
	}
	return protocol.LLMInstalled{}, false
}

// StrataHost reads and commands the Strata desktop host at http://127.0.0.1:port
// and nowhere else: no proxy, no redirects, small answers, a short timeout. It
// sends no Origin, no Sec-Fetch-Site and no token header (the host's request
// guard then asks for nothing more than a loopback Host).
type StrataHost struct {
	*client
	// slow carries load and unload: Strata answers an unload only when the model
	// has stopped, and a load after it has connected to its engine.
	slow *client

	mu      sync.Mutex
	lastJob string
}

// NewStrata returns a host reader for Strata on this machine's loopback port.
func NewStrata(port int) *StrataHost {
	c := newClient("Strata", port, hostTimeout)
	c.noKey = true
	slow := newClient("Strata", port, preloadTimeout+5*time.Second)
	slow.noKey = true
	return &StrataHost{client: c, slow: slow}
}

func (r *StrataHost) Kind() string { return protocol.HostStrata }

// Snapshot reads the host. It never asks for ?refresh=1: that makes Strata probe
// the engine and the hardware before it answers, far longer than hostTimeout.
// A plain read answers at once, and Strata refreshes itself behind it.
func (r *StrataHost) Snapshot(ctx context.Context) Snapshot {
	const path = "/api/native"
	body, state := r.fetch(ctx, path, maxNativeBytes)
	if state != "" {
		return Snapshot{State: state}
	}
	s, ok := parseNative(body)
	if !ok {
		return Snapshot{State: protocol.HostUnexpected}
	}
	if status, body, err := r.get(ctx, "/api/monitor", maxMonitorBytes); err == nil && status == http.StatusOK {
		s.VRAMUsedGB, s.VRAMTotalGB, s.RAMUsedGB, s.RAMTotalGB = parseMonitor(body)
	}
	setEfforts(&s, func(string) []string { return strataEfforts })
	s.State = protocol.HostOK
	return s
}

// Load asks the host to load an installed model. keep true loads it alongside
// the models that are loaded (the host's multiple:true); false lets the host
// replace them. refusal is the host's own words when it says no (400, 409 and
// other 4xx); err is set when nothing answered or the answer is not understood.
// Never forced: the host decides. contextLen > 0 is sent as args.context; the host
// answers "already ready" without loading again when the model is loaded as it is,
// and it is not known whether the context is part of that, so a ready instance of
// the model with another context (or one whose context is not said) is unloaded first,
// with the host's own refusals (busy requests) returned as they are.
func (r *StrataHost) Load(ctx context.Context, model string, keep bool, contextLen int, s Snapshot) (refusal string, err error) {
	type args struct {
		Model    string `json:"model"`
		Context  int    `json:"context,omitempty"`
		Multiple bool   `json:"multiple,omitempty"`
	}
	body, _ := json.Marshal(struct {
		Kind string `json:"kind"`
		Args args   `json:"args"`
	}{"load", args{model, contextLen, keep}})
	if contextLen > 0 {
		for _, in := range s.instances {
			if !in.names(model) || in.status != StatusReady || in.matches(contextLen) {
				continue
			}
			if refusal, err = r.Unload(ctx, in.id); refusal != "" || err != nil {
				return refusal, err
			}
		}
	}
	r.setJob("")
	answer, refusal, err := r.slow.postBody(ctx, "/api/native/operations", body)
	if err == nil && refusal == "" {
		r.setJob(jobIDOf(answer))
	}
	return refusal, err
}

func (r *StrataHost) setJob(id string) { r.mu.Lock(); r.lastJob = id; r.mu.Unlock() }

// LastJobID is the id of the job the last accepted Load started.
func (r *StrataHost) LastJobID() string { r.mu.Lock(); defer r.mu.Unlock(); return r.lastJob }

// jobIDOf reads the id of the job an operation answer carries (top level "id", or
// "job": {"id"}); "" when there is none or it is not a plain word.
func jobIDOf(b []byte) string {
	var o map[string]json.RawMessage
	if json.Unmarshal(b, &o) != nil {
		return ""
	}
	id := strField(o, "id")
	if id == "" {
		var j map[string]json.RawMessage
		if raw, ok := o["job"]; ok && json.Unmarshal(raw, &j) == nil {
			id = strField(j, "id")
		}
	}
	if len(id) > protocol.MaxLLMString {
		return ""
	}
	return id
}

// Unload asks the host to unload one instance (its host id, see SafeInstanceID).
// The host refuses while the model has requests; that text is returned as is.
func (r *StrataHost) Unload(ctx context.Context, instanceID string) (refusal string, err error) {
	if !SafeInstanceID(instanceID) {
		return "", errors.New("the instance id is not usable")
	}
	return r.slow.post(ctx, "/api/native/instances/"+instanceID+"/unload", nil)
}

func (r *StrataHost) UsableInstance(id string) bool { return SafeInstanceID(id) }
func (r *StrataHost) LoadBlocks() bool              { return false }

// hostMessage pulls the text out of an error answer of the host: "message" or
// "error" as a string, or "error": {"message": ...}. Only the text is kept.
func hostMessage(b []byte) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	for _, k := range []string{"message", "error"} {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if s = cleanField(s); s != "" {
				return s
			}
			continue
		}
		var o map[string]json.RawMessage
		if json.Unmarshal(raw, &o) == nil {
			if s := strField(o, "message"); s != "" {
				return s
			}
		}
	}
	return ""
}

// strField is a string value of an object, cleaned ("" when absent or not a string).
func strField(o map[string]json.RawMessage, key string) string {
	var s string
	if raw, ok := o[key]; ok && json.Unmarshal(raw, &s) == nil {
		return cleanField(s)
	}
	return ""
}

// numField is a finite number >= 0, or nil (absent, null, wrong type, negative).
func numField(o map[string]json.RawMessage, key string) *float64 {
	raw, ok := o[key]
	if !ok || string(bytes.TrimSpace(raw)) == "null" { // json.Unmarshal turns null into 0
		return nil
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return nil
	}
	return &f
}

// intField is a whole number >= 0 that fits an int32, or nil (see numField).
func intField(o map[string]json.RawMessage, key string) *int {
	c := numField(o, key)
	if c == nil || *c != math.Trunc(*c) || *c >= 1<<31 {
		return nil
	}
	n := int(*c)
	return &n
}

func boolField(o map[string]json.RawMessage, key string) bool {
	var v bool
	if raw, ok := o[key]; ok {
		_ = json.Unmarshal(raw, &v)
	}
	return v
}

// parseMonitor reads hardware memory from GET /api/monitor. The numbers sit in
// "hardware" (or at the top); a missing or odd value stays nil, never zero.
func parseMonitor(b []byte) (vramUsed, vramTotal, ramUsed, ramTotal *float64) {
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil {
		return
	}
	o := top
	if raw, ok := top["hardware"]; ok {
		var h map[string]json.RawMessage
		if json.Unmarshal(raw, &h) != nil {
			return
		}
		o = h
	}
	return numField(o, "vramUsedGb"), numField(o, "vramTotalGb"), numField(o, "ramUsedGb"), numField(o, "ramTotalGb")
}

// parseNative reads GET /api/native into a Snapshot (State is set by the caller).
// ok is false when the shape is not the one known: instances must be a list and
// installed.models a list, and a list with entries must yield at least one usable
// entry. Everything the farm shows is typed here; unknown fields are dropped.
func parseNative(b []byte) (Snapshot, bool) {
	var doc struct {
		Instances []json.RawMessage `json:"instances"`
		Installed *struct {
			Models []json.RawMessage `json:"models"`
		} `json:"installed"`
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(b, &probe) != nil {
		return Snapshot{}, false
	}
	if string(probe["instances"]) == "null" || probe["instances"] == nil || probe["installed"] == nil {
		return Snapshot{}, false
	}
	if json.Unmarshal(b, &doc) != nil || doc.Installed == nil || doc.Installed.Models == nil || doc.Instances == nil {
		return Snapshot{}, false
	}
	s := Snapshot{Loaded: []protocol.LLMLoaded{}, Installed: []protocol.LLMInstalled{}, readyIDs: map[string]bool{}}
	for _, raw := range doc.Instances {
		var o map[string]json.RawMessage
		if json.Unmarshal(raw, &o) != nil || o == nil {
			return Snapshot{}, false
		}
		model, id, api := strField(o, "model"), strField(o, "id"), strField(o, "apiModelId")
		if model == "" {
			model = id
		}
		if model == "" {
			continue
		}
		status := strField(o, "status")
		in := instanceRef{model: model, id: id, api: api, status: strings.ToLower(status)}
		if in.status == "error" {
			for _, k := range []string{"error", "message", "statusMessage", "detail"} {
				if in.detail = strField(o, k); in.detail != "" {
					break
				}
			}
		}
		if in.status == StatusReady {
			for _, v := range []string{model, id, api} {
				if v != "" {
					s.readyIDs[v] = true
				}
			}
		}
		l := protocol.LLMLoaded{Model: model, APIModelID: api, Label: strField(o, "label"), Status: status}
		if c := intField(o, "context"); c != nil {
			l.Context = c
		}
		if c := intField(o, "askedContext"); c != nil {
			l.AskedContext = c
		}
		in.loaded, in.asked = l.Context, l.AskedContext
		s.instances = append(s.instances, in)
		if len(s.Loaded) < protocol.MaxLLMModels {
			s.Loaded = append(s.Loaded, l)
		}
	}
	if len(doc.Instances) > 0 && len(s.instances) == 0 {
		return Snapshot{}, false
	}
	s.jobs = parseJobs(probe["jobs"])
	seen := 0
	for _, raw := range doc.Installed.Models {
		var o map[string]json.RawMessage
		if json.Unmarshal(raw, &o) != nil || o == nil {
			return Snapshot{}, false
		}
		model := strField(o, "model")
		if model == "" {
			continue
		}
		seen++
		name := strField(o, "model_name")
		if name == "" {
			name = strField(o, "name")
		}
		if name == "" {
			name = model
		}
		if len(s.Installed) < protocol.MaxLLMModels {
			s.Installed = append(s.Installed, protocol.LLMInstalled{Model: model, Name: name, Ready: boolField(o, "ready"), DiskGB: numField(o, "diskGb")})
		}
	}
	if len(doc.Installed.Models) > 0 && seen == 0 {
		return Snapshot{}, false
	}
	return s, true
}

// parseJobs reads the host's "jobs" list as far as it can: a missing or odd
// list, or an odd entry, is skipped (an older host has none).
func parseJobs(raw json.RawMessage) []jobRef {
	var list []json.RawMessage
	if raw == nil || json.Unmarshal(raw, &list) != nil {
		return nil
	}
	if len(list) > 50 {
		list = list[len(list)-50:]
	}
	var out []jobRef
	for _, r := range list {
		var o map[string]json.RawMessage
		if json.Unmarshal(r, &o) != nil || o == nil {
			continue
		}
		j := jobRef{id: strField(o, "id"), kind: strField(o, "kind"), state: strField(o, "state"), model: strField(o, "model")}
		j.text = strField(o, "error")
		if j.text == "" {
			var e map[string]json.RawMessage
			if json.Unmarshal(o["error"], &e) == nil {
				j.text = strField(e, "message")
			}
		}
		if j.text == "" {
			j.text = strField(o, "summary")
		}
		if j.id != "" {
			out = append(out, j)
		}
	}
	return out
}
