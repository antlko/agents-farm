package api

import (
	"strings"
	"testing"
	"time"

	"agent-farm/internal/dispatch"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// An offline worker must not be blamed when another one needs attention.
func TestQueueTextPrefersAttentionOverOffline(t *testing.T) {
	now := time.Now()
	info := store.WorkerInfo{HelloRequest: protocol.HelloRequest{Revision: protocol.Revision}, HelloAt: now}
	one := 1
	mk := func(name string, id int64, live bool, problems []store.ProblemRec) dispatch.WorkerView {
		return dispatch.WorkerView{W: store.Worker{ID: id, Name: name, Slots: &one}, Info: info, Live: live, Problems: problems,
			ProfileUsed: map[string]int{}}
	}
	views := []dispatch.WorkerView{
		mk("gone", 1, false, nil),
		mk("sick", 2, true, []store.ProblemRec{{Problem: protocol.Problem{Code: "docker_down", Message: "Docker is not running.", Blocking: true}}}),
	}
	c := dispatch.Candidate{Step: store.Step{Key: "code", Slots: 1}, Spec: pipeline.Step{ID: "code", Name: "Code"}, Project: store.Project{AllWorkers: true}}
	if got := queueText(views, c, now); got != "Waiting: sick needs attention: Docker is not running." {
		t.Fatalf("got %q", got)
	}
}

// The text names every worker the step waits for, and only those.
func TestQueueTextNamesEveryWorkerItWaitsFor(t *testing.T) {
	now := time.Now()
	one := 1
	offline := func(id int64, name string, rev int) dispatch.WorkerView {
		return dispatch.WorkerView{W: store.Worker{ID: id, Name: name, Slots: &one}, ProfileUsed: map[string]int{},
			Info: store.WorkerInfo{HelloRequest: protocol.HelloRequest{Revision: rev}, HelloAt: now}}
	}
	busy := func(id int64, name string) dispatch.WorkerView {
		v := offline(id, name, protocol.Revision)
		v.Live, v.Used = true, 1
		return v
	}
	c := dispatch.Candidate{Step: store.Step{Key: "code", Slots: 1}, Spec: pipeline.Step{ID: "code", Type: "agent", Name: "Code"}, Project: store.Project{AllWorkers: true, MaxTasks: 1}}
	pve, office, mac := offline(1, "pve", 4), offline(2, "office", 4), offline(3, "mac", 4)
	two := int64(2)
	for _, x := range []struct {
		views  []dispatch.WorkerView
		mutate func(*dispatch.Candidate)
		want   string
	}{
		{[]dispatch.WorkerView{pve}, nil, "Starts when pve is online"},
		{[]dispatch.WorkerView{pve, office}, nil, "Starts when pve or office is online"},
		{[]dispatch.WorkerView{pve, office, mac}, nil, "Starts when pve, office or mac is online"},
		{[]dispatch.WorkerView{pve, office, mac, offline(4, "a", 4), offline(5, "b", 4)}, nil, "Starts when one of pve, office, mac and 2 more is online"},
		{[]dispatch.WorkerView{pve, busy(6, "x"), busy(7, "y")}, nil, "Starts when x or y is free"},
		{[]dispatch.WorkerView{pve, office, mac}, func(c *dispatch.Candidate) { c.Task.WorkerID = &two }, "Starts when office is online"},
		{[]dispatch.WorkerView{pve, office, mac}, func(c *dispatch.Candidate) { c.Project.AllWorkers, c.Allowed = false, []int64{1, 3} }, "Starts when pve or mac is online"},
		{[]dispatch.WorkerView{offline(1, "old", 3), office}, func(c *dispatch.Candidate) { c.Files = "read" }, "Starts when office is online"},
		{[]dispatch.WorkerView{offline(1, "old", 3)}, func(c *dispatch.Candidate) { c.Files = "read" }, "Waiting: old must be updated to run this step. The command is on the worker's page."},
		{[]dispatch.WorkerView{pve}, func(c *dispatch.Candidate) { c.Project.AllWorkers = false }, "Waiting: This project does not use pve"},
	} {
		cand := c
		if x.mutate != nil {
			x.mutate(&cand)
		}
		if got := queueText(x.views, cand, now); got != x.want {
			t.Errorf("got %q, want %q", got, x.want)
		}
	}
}

// A task for one worker waits for that worker: the others give no reason, whatever
// their state and their place in the list.
func TestQueueTextOfAChosenWorkerNamesItsOwnReason(t *testing.T) {
	now := time.Now()
	one, pve := 1, int64(2)
	mk := func(id int64, name string, live bool, profile string) dispatch.WorkerView {
		return dispatch.WorkerView{W: store.Worker{ID: id, Name: name, Slots: &one}, Live: live, ProfileUsed: map[string]int{},
			Info: store.WorkerInfo{HelloAt: now, HelloRequest: protocol.HelloRequest{Revision: protocol.Revision,
				Profiles: []protocol.Profile{{Name: profile, Harness: profile, Status: "ready"}}}}}
	}
	sick := mk(1, "office", true, "claude")
	sick.Problems = []store.ProblemRec{{Problem: protocol.Problem{Code: "docker_down", Message: "Docker is not running.", Blocking: true}}}
	paused := mk(1, "office", true, "claude")
	paused.W.Paused = true
	c := dispatch.Candidate{Step: store.Step{Key: "s", Slots: 1}, Spec: pipeline.Step{ID: "s", Type: "agent", Name: "Study", Profile: "codex"},
		Task: store.Task{WorkerID: &pve, Action: "analyse"}, Project: store.Project{AllWorkers: true, MaxTasks: 3}, Files: "read"}
	for name, other := range map[string]dispatch.WorkerView{"ready": mk(1, "office", true, "claude"), "able to run it": mk(1, "office", true, "codex"),
		"offline": mk(1, "office", false, "claude"), "needs attention": sick, "paused": paused} {
		for _, live := range []bool{true, false} {
			chosen := mk(2, "pve", live, "claude")
			for _, views := range [][]dispatch.WorkerView{{other, chosen}, {chosen, other}} {
				if got := queueText(views, c, now); got != "Waiting: pve has no agent for this step" {
					t.Errorf("the other one %s, pve online %v: %q", name, live, got)
				}
			}
		}
		if got := queueText([]dispatch.WorkerView{other, mk(2, "pve", false, "codex")}, c, now); got != "Starts when pve is online" {
			t.Errorf("the other one %s: %q", name, got)
		}
	}
}

// A step pinned to a worker that is gone, or that the project does not use, says so.
func TestQueueTextOfAStepPinnedToAWorkerThatCannotRunIt(t *testing.T) {
	now := time.Now()
	one := 1
	view := dispatch.WorkerView{W: store.Worker{ID: 1, Name: "mac", Slots: &one}, Live: true, ProfileUsed: map[string]int{}}
	c := dispatch.Candidate{Step: store.Step{Key: "code", Slots: 1}, Spec: pipeline.Step{ID: "code", Type: "agent", Name: "Code", Worker: "pc"}, Project: store.Project{AllWorkers: true}}
	if got := queueText([]dispatch.WorkerView{view}, c, now); !strings.Contains(got, "This step runs on pc, which no longer exists") {
		t.Errorf("gone: %q", got)
	}
	view.W.Name = "pc"
	c.Project.AllWorkers, c.Allowed = false, []int64{9}
	if got := queueText([]dispatch.WorkerView{view}, c, now); !strings.Contains(got, "This step runs on pc, but this project does not use it") {
		t.Errorf("not allowed: %q", got)
	}
	c.Allowed = []int64{1}
	if got := queueText([]dispatch.WorkerView{view}, c, now); strings.Contains(got, "no longer") || strings.Contains(got, "does not use") {
		t.Errorf("fine: %q", got)
	}
}
