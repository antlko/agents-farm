package llmnode

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

type panicHost struct{ Host }

func (panicHost) Snapshot(context.Context) Snapshot { panic("boom") }

// A bug in one cycle must not end the program: the next cycle runs.
func TestAPanicInOneCycleIsLoggedAndSurvived(t *testing.T) {
	r := newRig(t)
	good := r.node.Host
	r.node.Host = panicHost{good}
	err := r.node.safeTick(context.Background())
	if err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Fatalf("%v", err)
	}
	r.logMu.Lock()
	logged := strings.Join(r.logs, "\n")
	r.logMu.Unlock()
	if !strings.Contains(logged, "internal error in one cycle") {
		t.Errorf("not logged: %q", logged)
	}
	r.node.Host = good
	if err := r.node.safeTick(context.Background()); err != nil {
		t.Fatalf("the next cycle: %v", err)
	}
	if r.farm.last().Host == "" {
		t.Error("the next cycle did not report")
	}
}

// A load that panics ends the command as failed instead of killing the program.
func TestAPanicInALoadFailsTheCommand(t *testing.T) {
	r := newRig(t)
	r.node.setCmd(CmdState{ID: 1, Kind: "load", Model: "x", State: "running", StartedAt: r.now.Unix()})
	r.node.run(context.Background(), func(context.Context) (string, error) { panic("boom") })
	if c := r.node.Command(); c.State != "failed" || !strings.Contains(c.Message, "internal error") {
		t.Errorf("%+v", c)
	}
}

type stuckWriter struct{ block chan struct{} }

func (w stuckWriter) Write(b []byte) (int, error) { <-w.block; return len(b), nil }

// A console that holds its writes (QuickEdit selection) never blocks a log line.
func TestAFrozenConsoleDoesNotBlockLogging(t *testing.T) {
	w := stuckWriter{block: make(chan struct{})}
	defer close(w.block)
	sw := newSoftWriter(w)
	finished := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			sw.Write([]byte("line\n"))
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("writing blocked")
	}
}

// Strata answers a load with 202 and runs it as a job; a failure is only in jobs[].
func (r *rig) setJobs(jobs string) {
	r.strata.set(func() {
		r.strata.native = strings.Replace(r.strata.native, `"jobs":[]`, `"jobs":`+jobs, 1)
		if !strings.Contains(r.strata.native, `"jobs":`+jobs) { // replaced before: swap the whole list
			i := strings.Index(r.strata.native, `"jobs":[`)
			j := strings.Index(r.strata.native[i:], `],"configPath"`)
			r.strata.native = r.strata.native[:i] + `"jobs":` + jobs + r.strata.native[i+j+1:]
		}
	})
}

func TestAJobThatEndsInErrorFailsTheLoadWithItsWords(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() { r.strata.opBody = `{"id":"job-9","kind":"load","state":"running","model":"llama3"}` })
	r.setJobs(`[{"id":"old","kind":"load","state":"error","model":"llama3","error":"old failure"}]`)
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("an old job of the same model is not ours: %+v", c)
	}
	if st := (Paths{Home: r.home}).LoadState(); st.JobID != "job-9" {
		t.Fatalf("the job id is kept for a restart: %+v", st)
	}
	r.setJobs(`[{"id":"old","kind":"load","state":"error","model":"llama3","error":"old failure"},{"id":"job-9","kind":"load","state":"error","model":"llama3","error":"Out of memory"}]`)
	r.node = r.newNode() // a restart still follows it
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdFailed || c.Message != "Out of memory" {
		t.Fatalf("%+v", c)
	}
}

func TestWithoutAJobIdTheNewestNewJobOfTheModelIsOurs(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() { r.strata.opBody = `{}` })
	r.setJobs(`[{"id":"old","kind":"load","state":"error","model":"llama3","error":"old failure"}]`)
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("%+v", c)
	}
	r.setJobs(`[{"id":"old","kind":"load","state":"error","model":"llama3","error":"old failure"},{"id":"new","kind":"load","state":"cancelled","model":"llama3","summary":"Cancelled by the user"}]`)
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdFailed || c.Message != "Cancelled by the user" {
		t.Fatalf("%+v", c)
	}
}

func TestAFinishOrCancelRefusalIsAskedAgainForAWhile(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() { r.strata.opBody = `{"id":"job-1","state":"running"}` })
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	const refuse = "Finish or cancel native requests before switching models."
	r.setJobs(`[{"id":"job-1","kind":"load","state":"error","model":"llama3","error":"` + refuse + `"}]`)
	r.tick()
	if r.strata.opCount() != 2 {
		t.Fatalf("asked again, ops %d", r.strata.opCount())
	}
	if c := r.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("still running: %+v", c)
	}
	r.strata.set(func() { r.strata.opBody = `{"id":"job-2","state":"running"}` })
	r.tick()
	r.setJobs(`[{"id":"job-1","kind":"load","state":"error","model":"llama3","error":"` + refuse + `"},{"id":"job-2","kind":"load","state":"error","model":"llama3","error":"` + refuse + `"}]`)
	r.now = r.now.Add(retryWindow + time.Second)
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdFailed || c.Message != refuse {
		t.Fatalf("after the window the host's words are the answer: %+v", c)
	}
}

func TestAnImmediateBusyRefusalIsAskedAgain(t *testing.T) {
	r := newRig(t)
	const busy = "Finish or cancel the current engine operation first."
	r.strata.set(func() { r.strata.opStatus, r.strata.opBody = 409, `{"error":"`+busy+`"}` })
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.tick()
	r.tick()
	if r.strata.opCount() < 2 {
		t.Fatalf("asked once only, ops %d", r.strata.opCount())
	}
	if c := r.farm.last().Command; c.State != protocol.LLMCmdRunning {
		t.Fatalf("still running: %+v", c)
	}
	r.now = r.now.Add(retryWindow + time.Second)
	r.tick()
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdFailed || c.Message != busy {
		t.Fatalf("after the window the host's words are the answer: %+v", c)
	}
}

func TestALoadAlreadyRunningOnTheHostIsFollowedByItsJob(t *testing.T) {
	r := newRig(t)
	r.loadedStatus("llama3", "loading", "")
	r.setJobs(`[{"id":"theirs","kind":"load","state":"running","model":"llama3"}]`)
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	if st := (Paths{Home: r.home}).LoadState(); st.JobID != "theirs" {
		t.Fatalf("the running job is remembered: %+v", st)
	}
	r.strata.set(func() { r.strata.native = nativeDoc(nil, []string{`{"model":"llama3","ready":true}`}) }) // the failed load removed its instance
	r.setJobs(`[{"id":"theirs","kind":"load","state":"error","model":"llama3","error":"Out of memory"}]`)
	r.tick()
	if c := r.farm.last().Command; c.State != protocol.LLMCmdFailed || c.Message != "Out of memory" {
		t.Fatalf("%+v", c)
	}
}

// A retry waiting for the next cycle is dropped when that cycle finds the model ready.
func TestNoSecondLoadAfterTheCommandIsDone(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() {
		r.strata.opStatus, r.strata.opBody = 409, `{"error":"Finish or cancel the current engine operation first."}`
	})
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	r.loadedStatus("llama3", "ready", "")
	r.tick()
	r.tick()
	if n := r.strata.opCount(); n != 1 {
		t.Fatalf("loads asked: %d", n)
	}
	if c := r.farm.last().Command; c.State != protocol.LLMCmdDone {
		t.Fatalf("%+v", c)
	}
}

// A load job already running for the model is followed, even before its instance is listed.
func TestARunningLoadJobWithoutAnInstanceIsFollowed(t *testing.T) {
	r := newRig(t)
	r.strata.set(func() { r.strata.native = nativeDoc(nil, []string{`{"model":"llama3","ready":true}`}) })
	r.setJobs(`[{"id":"theirs","kind":"load","state":"running","model":"llama3"}]`)
	r.farm.give(protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "llama3"})
	r.tick()
	if st := (Paths{Home: r.home}).LoadState(); st.JobID != "theirs" || r.strata.opCount() != 0 {
		t.Fatalf("followed, not asked: %+v, ops %d", st, r.strata.opCount())
	}
}
