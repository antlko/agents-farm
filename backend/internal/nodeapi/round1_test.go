package nodeapi_test

import (
	"encoding/json"
	"testing"
	"time"

	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func newToken(e *env) string {
	tok := crypt.Token("reg_")
	_, err := e.k.St.Q().CreateWorkerToken(e.k.Ctx, crypt.Hash(tok), e.k.Clock.Now(), e.k.Clock.Now().Add(time.Hour))
	e.k.Must(err)
	return tok
}

// register creates a worker through the real registration call and returns a
// request helper that signs with its new key.
func register(t *testing.T, e *env, name string) (store.Worker, func(path string, v any) (int, []byte)) {
	t.Helper()
	resp, body := e.do("POST", protocol.PathRegister, mustJSON(protocol.RegisterRequest{Token: newToken(e), Name: name, OS: "linux", Arch: "arm64", NodeVersion: "0.1.0"}),
		map[string]string{"Authorization": "", "Content-Type": "application/json"})
	if resp.StatusCode != 201 {
		t.Fatalf("register: %d %s", resp.StatusCode, body)
	}
	var rr protocol.RegisterResponse
	_ = json.Unmarshal(body, &rr)
	w, err := e.k.St.Q().WorkerByID(e.k.Ctx, rr.WorkerID)
	e.k.Must(err)
	return w, func(path string, v any) (int, []byte) {
		resp, b := e.do("POST", path, mustJSON(v), map[string]string{"Authorization": "Bearer " + rr.NodeKey, "Content-Type": "application/json"})
		return resp.StatusCode, b
	}
}

func view(t *testing.T, e *env, id int64) dispatch.WorkerView {
	t.Helper()
	views, err := dispatch.Views(e.k.Ctx, e.k.St.Q(), e.k.Clock.Now(), e.k.Set.Lease)
	e.k.Must(err)
	for _, v := range views {
		if v.W.ID == id {
			return v
		}
	}
	t.Fatalf("no view for worker %d", id)
	return dispatch.WorkerView{}
}

// Amendment 11: registering must not set HelloAt, or a worker that has not
// said hello yet would show "Update this worker".
func TestRegisterDoesNotFlagUpdateRequired(t *testing.T) {
	e := setup(t)
	w, _ := register(t, e, "fresh")
	if v := view(t, e, w.ID); v.UpdateRequired() || !v.Info.HelloAt.IsZero() {
		t.Fatalf("a registered worker that has not said hello: update_required=%v hello_at=%v", v.UpdateRequired(), v.Info.HelloAt)
	}
}

// Spec 3: a worker without revision gets no new steps but is still served.
func TestOldWorkerGetsNoStepsButHeartbeatsWork(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", nil)
	e.k.Task(p, r, e.k.DefaultSpec(), nil)
	w, call := register(t, e, "old")
	status, body := call(protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 4, RAMTotalMB: 8000, Slots: 2,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 2}}})
	var h protocol.HelloResponse
	_ = json.Unmarshal(body, &h)
	if status != 200 || h.Slots != 1 {
		t.Fatalf("old hello: %d %s", status, body)
	}
	if w, _ := e.k.St.Q().WorkerByID(e.k.Ctx, w.ID); w.Slots != nil {
		t.Fatalf("an old worker's slots must not be stored: %v", *w.Slots)
	}
	v := view(t, e, w.ID)
	if !v.UpdateRequired() {
		t.Fatal("a worker that said hello without a revision needs an update")
	}
	if code := dispatch.Eligibility(v, dispatch.Candidate{}, false, e.k.Clock.Now()); code != "update_required" {
		t.Fatalf("eligibility %q", code)
	}
	if status, body := call(protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready"}); status != 200 {
		t.Fatalf("heartbeat must still be accepted: %d %s", status, body)
	}
	status, body = call(protocol.PathClaim, map[string]any{})
	var c protocol.ClaimResponse
	_ = json.Unmarshal(body, &c)
	if status != 200 || c.Assignment != nil || c.IdleReason == nil || *c.IdleReason != protocol.IdleNeedsAttention {
		t.Fatalf("claim: %d %s", status, body)
	}
}

// Spec 5.9: the revision 2 hello stores the worker's number once; after that
// only the dashboard changes it, and the heartbeat carries it back.
func TestSlotsFromHelloAreStoredOnce(t *testing.T) {
	e := setup(t)
	w, call := register(t, e, "new")
	hello := func(slots int) protocol.HelloResponse {
		t.Helper()
		status, body := call(protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.2.0", Cores: 4, RAMTotalMB: 8000,
			Slots: slots, Revision: protocol.Revision, DockerCPUs: 4, DockerMemoryMB: 8192, Capabilities: []string{"docker"}})
		var h protocol.HelloResponse
		_ = json.Unmarshal(body, &h)
		if status != 200 {
			t.Fatalf("hello: %d %s", status, body)
		}
		return h
	}
	if h := hello(0); h.Slots != 1 { // "auto": the farm starts with 1
		t.Fatalf("slots 0 -> %d, want 1", h.Slots)
	}
	if cur, _ := e.k.St.Q().WorkerByID(e.k.Ctx, w.ID); cur.Slots == nil || *cur.Slots != 1 {
		t.Fatalf("stored %v", cur.Slots)
	}
	if h := hello(5); h.Slots != 1 {
		t.Fatalf("a later hello must not change the stored number: %d", h.Slots)
	}
	e.k.Must(e.k.St.Q().SetWorkerSlots(e.k.Ctx, w.ID, 3)) // the dashboard
	_, body := call(protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready"})
	var hb protocol.HeartbeatResponse
	_ = json.Unmarshal(body, &hb)
	if hb.Slots != 3 || hello(1).Slots != 3 {
		t.Fatalf("heartbeat slots %d: %s", hb.Slots, body)
	}
	if v := view(t, e, w.ID); v.Total() != 3 || v.UpdateRequired() || v.Info.DockerCPUs != 4 || v.Info.DockerMemoryMB != 8192 {
		t.Fatalf("view: total %d update %v info %+v", v.Total(), v.UpdateRequired(), v.Info.HelloRequest)
	}
	// a fresh worker with a number in its config starts there
	_, call2 := register(t, e, "configured")
	status, body := call2(protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.2.0", Slots: 4, Revision: protocol.Revision})
	var h protocol.HelloResponse
	_ = json.Unmarshal(body, &h)
	if status != 200 || h.Slots != 4 {
		t.Fatalf("configured hello: %d %s", status, body)
	}
}

func unmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
