package api_test

import (
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func (n *nodeClient) beatProblems(ps ...protocol.Problem) {
	n.e.mustStatus(n.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready", RAMFreeMB: 9000, DiskFreeMB: 50000,
		Steps: []protocol.RunningStep{}, Problems: ps}), 200)
}

func (e *env) alerts() []dto.Alert {
	var ov dto.Overview
	e.mustStatus(e.browser("GET", "/api/overview", nil), 200).JSON(&ov)
	return ov.Alerts
}

func TestAlertsMarkAsRead(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("office")
	claude := protocol.Problem{Code: "sign_in_required", Message: "claude is not signed in"}
	codex := protocol.Problem{Code: "sign_in_required", Message: "codex is not signed in"}
	disk := func(gb string) protocol.Problem {
		return protocol.Problem{Code: "low_disk", Message: "Low disk space: " + gb + " GB free", Blocking: true}
	}
	n.beatProblems(claude, codex, disk("3.2"))
	al := e.alerts()
	if len(al) != 3 {
		t.Fatalf("alerts %+v", al)
	}
	ids := map[string]bool{}
	byDetail := map[string]dto.Alert{}
	for _, a := range al {
		if a.ID == "" || a.Read || ids[a.ID] {
			t.Fatalf("every alert has its own id and starts unread: %+v", al)
		}
		ids[a.ID] = true
		byDetail[a.Detail] = a
	}
	first := byDetail["office, claude is not signed in"]
	second := byDetail["office, codex is not signed in"]
	if first.ID == "" || second.ID == "" {
		t.Fatalf("details %+v", byDetail)
	}

	// marking one does not mark the other
	e.mustStatus(e.browser("POST", "/api/alerts/read", dto.AlertsRead{IDs: []string{first.ID}}), 204)
	for _, a := range e.alerts() {
		if a.Read != (a.ID == first.ID) {
			t.Fatalf("only the first is read: %+v", e.alerts())
		}
	}

	// the same problem with other numbers is still the same alert, and stays read
	var diskID string
	for _, a := range al {
		if a.Code == "low_disk" {
			diskID = a.ID
		}
	}
	e.mustStatus(e.browser("POST", "/api/alerts/read", dto.AlertsRead{IDs: []string{diskID}}), 204)
	e.k.Clock.Advance(time.Minute)
	n.beatProblems(claude, codex, disk("2.9"))
	for _, a := range e.alerts() {
		if want := a.Code == "low_disk" || a.ID == first.ID; a.Read != want {
			t.Fatalf("read state after the numbers changed: %+v", e.alerts())
		}
	}

	// it goes away and comes back: unread again
	n.beatProblems(codex)
	e.k.Clock.Advance(time.Minute)
	n.beatProblems(claude, codex)
	for _, a := range e.alerts() {
		if a.ID == first.ID {
			t.Fatalf("a problem that came back is a new alert: %+v", a)
		}
		if strings.Contains(a.Detail, "claude") && a.Read {
			t.Fatalf("came back, unread: %+v", a)
		}
	}

	// bounds and CSRF/session
	e.mustStatus(e.browser("POST", "/api/alerts/read", dto.AlertsRead{IDs: []string{}}), 400)
	e.mustStatus(e.browser("POST", "/api/alerts/read", dto.AlertsRead{IDs: []string{strings.Repeat("a", 65)}}), 400)
}

func TestLocalModelProblemsAreNoAlerts(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("office")
	n.beatProblems(
		protocol.Problem{Code: "local_model_unreachable", Message: "qwen: the local model did not answer"},
		protocol.Problem{Code: "local_model_not_loaded", Message: "gemma: not loaded"},
		protocol.Problem{Code: "local_model_missing", Message: "llama: missing"})
	al := e.alerts()
	if len(al) != 1 || al[0].Code != "local_model_missing" {
		t.Fatalf("only the missing model is an alert: %+v", al)
	}
	var wk dto.Worker
	e.mustStatus(e.browser("GET", "/api/workers/"+itoa(n.id), nil), 200).JSON(&wk)
	if len(wk.Problems) != 1 || wk.Problems[0].Code != "local_model_missing" {
		t.Fatalf("worker problems %+v", wk.Problems)
	}
}

func TestProblemIdentity(t *testing.T) {
	same := [][2]string{
		{"Low disk space: 3.2 GB free of 100 GB", "Low disk space: 2.9 GB free of 100 GB"},
		{"claude hit its usage limit and resets in 2h 5m", "claude hit its usage limit and resets in 1h 59m"},
	}
	for _, p := range same {
		if store.ProblemIdentity("c", p[0]) != store.ProblemIdentity("c", p[1]) {
			t.Fatalf("%q and %q are one problem", p[0], p[1])
		}
	}
	if store.ProblemIdentity("c", "claude is not signed in") == store.ProblemIdentity("c", "codex is not signed in") ||
		store.ProblemIdentity("a", "m") == store.ProblemIdentity("b", "m") ||
		store.ProblemIdentity("c", "local-2 is not signed in") == store.ProblemIdentity("c", "local-3 is not signed in") {
		t.Fatal("different problems")
	}
}
