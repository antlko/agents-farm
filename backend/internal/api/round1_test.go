package api_test

import (
	"encoding/json"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

func TestPatchWorkerSlots(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	url := "/api/workers/" + itoa(n.id)
	var wk dto.Worker
	for _, c := range []struct {
		body string
		code int
	}{
		{`{}`, 400}, {`{"slots":0}`, 400}, {`{"slots":65}`, 400}, {`{"name":""}`, 400},
	} {
		if r := e.browser("PATCH", url, c.body); r.StatusCode != c.code {
			t.Errorf("%s: %d %s", c.body, r.StatusCode, r.Body)
		}
	}
	e.mustStatus(e.browser("PATCH", url, `{"slots":3}`), 200).JSON(&wk)
	if wk.SlotsTotal != 3 || wk.Name != "vm" {
		t.Fatalf("slots only: %+v", wk)
	}
	e.mustStatus(e.browser("PATCH", url, `{"name":"vm2","slots":2}`), 200).JSON(&wk)
	if wk.SlotsTotal != 2 || wk.Name != "vm2" {
		t.Fatalf("both: %+v", wk)
	}
	// the new number reaches the worker with its next heartbeat
	var hb protocol.HeartbeatResponse
	e.mustStatus(n.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready"}), 200).JSON(&hb)
	if hb.Slots != 2 {
		t.Fatalf("heartbeat slots %d", hb.Slots)
	}
	// a patch with an unknown field is not silently accepted as empty
	if r := e.browser("PATCH", url, `{"bogus":1}`); r.StatusCode != 400 {
		t.Errorf("unknown field: %d %s", r.StatusCode, r.Body)
	}
}

func TestAnswerBodyIsExactlyOneOfTextOrAnswers(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var proj dto.Project
	e.mustStatus(e.browser("POST", "/api/projects", dto.CreateProjectRequest{Name: "shop", AllWorkers: true,
		Repositories: []dto.RepositoryInput{{URL: "https://git.example.com/a/b"}}}), 201).JSON(&proj)
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID, Description: "d", PipelineName: "Default"}), 201).JSON(&task)
	url := "/api/tasks/" + itoa(task.ID) + "/answer"
	for _, body := range []string{`{}`, `{"text":"a","answers":["b"]}`, `{"answers":[]}`} {
		if r := e.browser("POST", url, body); r.StatusCode != 400 {
			t.Errorf("%s: %d %s", body, r.StatusCode, r.Body)
		}
	}
	// a valid body on a task with no open question is refused by state, not by shape
	for _, body := range []string{`{"text":"yes"}`, `{"answers":["yes"]}`} {
		r := e.browser("POST", url, body)
		var eb dto.ErrorBody
		_ = json.Unmarshal(r.Body, &eb)
		if r.StatusCode != 409 || eb.Error != dto.ErrWrongState {
			t.Errorf("%s: %d %s", body, r.StatusCode, r.Body)
		}
	}
}

// The three route groups of round 1 hang on Routes() from their own files.
func TestRoundOneRouteHooksDoNotBreakRoutes(t *testing.T) {
	e := newEnv(t)
	seen := map[string]bool{}
	for _, r := range e.app.Routes() {
		if seen[r.Pattern] {
			t.Errorf("route %s is registered twice", r.Pattern)
		}
		seen[r.Pattern] = true
	}
	if !seen["POST /api/tasks/{id}/answer"] {
		t.Error("the answer route is missing")
	}
}
