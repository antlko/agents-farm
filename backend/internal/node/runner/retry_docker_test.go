package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

// waitLog waits until the step's log has the text (the script got that far).
func waitLog(t *testing.T, e *env, step int64, text string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(e.fake.Log(step, 1), text) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the log never had %q:\n%s", text, e.fake.Log(step, 1))
}

// A step that ended in an error keeps the work done so far: the changes go to the farm with
// the error, and the next attempt starts from them. An empty change sends no patch.
func TestDockerAnErrorCarriesTheWorkDoneSoFar(t *testing.T) {
	e := dockerEnv(t)
	cases := []struct {
		name   string
		script string
		reason string
		tune   func(a *protocol.Assignment)
	}{
		{"timeout", "echo twenty minutes > /workspace/work.txt\nsleep 60\n", protocol.ReasonTimeout, func(a *protocol.Assignment) { a.TimeoutS = 3 }},
		{"harness failed", "echo twenty minutes > /workspace/work.txt\necho oops\nexit 2\n", protocol.ReasonHarnessFailed, nil},
		{"out of memory", "echo twenty minutes > /workspace/work.txt\nsh -c 'x=a; while :; do x=$x$x; done'\nexit 1\n", protocol.ReasonOutOfMemory,
			func(a *protocol.Assignment) { a.Limits.MemoryMB = 256 }},
	}
	for i, c := range cases {
		e.script("work.sh", c.script)
		a := e.assign(int64(i+1), "agent")
		if c.tune != nil {
			c.tune(&a)
		}
		res := e.runStep(a)
		if res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != c.reason {
			t.Fatalf("%s: %+v (%s)", c.name, res, msg(res))
		}
		if res.Patch == nil || res.Patch.Additions != 1 || len(res.Patch.SHA256) != 64 || !strings.Contains(string(e.fake.Patch(a.StepID)), "+twenty minutes") {
			t.Fatalf("%s: the work must be sent with the error: %+v\n%s", c.name, res.Patch, e.fake.Patch(a.StepID))
		}
	}
	// nothing changed: nothing is sent and the error stays as it is
	e.script("nothing.sh", "echo oops\nexit 2\n")
	res := e.runStep(e.assign(10, "agent"))
	if res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonHarnessFailed || res.Patch != nil {
		t.Fatalf("no changes: %+v", res)
	}
	// a setup script that failed ran no agent: no patch
	e.script("ok.sh", "echo x > /workspace/p.txt\n")
	a := e.assign(11, "agent")
	a.SetupCommand = "echo x > /workspace/early.txt; exit 5"
	res = e.runStep(a)
	if res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonSetupFailed || res.Patch != nil {
		t.Fatalf("setup_failed sends none: %+v", res)
	}
	// the secret check guards this upload as it guards the others: the error comes without the changes
	e.fake.Secrets["PLAIN"] = "plain-value"
	e.script("secret.sh", "echo \"key = $PLAIN\" > /workspace/config.txt\nexit 2\n")
	a = e.assign(12, "agent")
	a.Secrets = []string{"PLAIN"}
	res = e.runStep(a)
	if res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonHarnessFailed || res.Patch != nil || len(e.fake.Patch(12)) != 0 {
		t.Fatalf("a secret in the changes: %+v\n%s", res, e.fake.Patch(12))
	}
	if !strings.Contains(e.fake.Log(12, 1), "not kept") || strings.Contains(e.fake.Log(12, 1), "plain-value") {
		t.Errorf("log:\n%s", e.fake.Log(12, 1))
	}
	e.noLeftovers()
}

func TestDockerAStepStoppedOnTheWorkerKeepsItsWork(t *testing.T) {
	e := dockerEnv(t)
	e.script("slow.sh", "echo mine > /workspace/work.txt\necho ready\nsleep 60\n")
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(context.Background(), e.assign(1, "agent"))
	waitLog(t, e, 1, "ready")
	s.Stop(StopLocal)
	res, err := e.fake.WaitResult(1, 1, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	<-s.Done()
	if res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonStoppedOnWorker || res.Patch == nil || !strings.Contains(string(e.fake.Patch(1)), "+mine") {
		t.Fatalf("%+v", res)
	}
	e.noLeftovers()
}

// A step the server canceled sends no result, but its changes: after its container is dead the
// worker collects them, sends them, and ends silently. A stale step sends nothing.
func TestDockerACanceledStepSendsItsChangesAndNoResult(t *testing.T) {
	e := dockerEnv(t)
	e.script("slow.sh", "echo mine > /workspace/work.txt\necho ready\nsleep 60\n")
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(context.Background(), e.assign(1, "agent"))
	waitLog(t, e, 1, "ready")
	s.Stop(StopCanceled)
	select {
	case <-s.Done():
	case <-time.After(120 * time.Second):
		t.Fatal("step did not stop")
	}
	if _, ok := e.fake.Result(1, 1); ok {
		t.Fatal("a canceled step must send no result")
	}
	if p := string(e.fake.Patch(1)); !strings.Contains(p, "+mine") {
		t.Fatalf("the changes must be sent: %q", p)
	}
	e.noLeftovers()

	e.fake.CurrentAttempt[2] = 1
	s = e.r.Start(context.Background(), e.assign(2, "agent"))
	waitLog(t, e, 2, "ready")
	s.Stop(StopStale)
	<-s.Done()
	if _, ok := e.fake.Result(2, 1); ok || len(e.fake.Patch(2)) != 0 {
		t.Fatal("a stale step sends nothing")
	}
	e.noLeftovers()

	// a canceled step without changes, and one with a secret in them, send no patch
	e.script("none.sh", "echo ready\nsleep 60\n")
	e.fake.CurrentAttempt[3] = 1
	s = e.r.Start(context.Background(), e.assign(3, "agent"))
	waitLog(t, e, 3, "ready")
	s.Stop(StopCanceled)
	<-s.Done()
	if len(e.fake.Patch(3)) != 0 {
		t.Fatalf("an empty patch is not sent: %q", e.fake.Patch(3))
	}
	e.fake.Secrets["PLAIN"] = "plain-value"
	e.script("secret.sh", "echo \"key = $PLAIN\" > /workspace/config.txt\necho ready\nsleep 60\n")
	a := e.assign(4, "agent")
	a.Secrets = []string{"PLAIN"}
	e.fake.CurrentAttempt[4] = 1
	s = e.r.Start(context.Background(), a)
	waitLog(t, e, 4, "ready")
	s.Stop(StopCanceled)
	<-s.Done()
	if len(e.fake.Patch(4)) != 0 {
		t.Fatalf("a secret must not be sent: %q", e.fake.Patch(4))
	}
	e.noLeftovers()
}

// A step that keeps no changes (a reviewer) sends no patch when it is canceled.
func TestDockerACanceledReviewerSendsNoPatch(t *testing.T) {
	e := dockerEnv(t)
	e.script("slow.sh", "echo ready\nsleep 60\n")
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(context.Background(), e.assign(1, "reviewer"))
	waitLog(t, e, 1, "ready")
	s.Stop(StopCanceled)
	<-s.Done()
	if len(e.fake.Patch(1)) != 0 {
		t.Fatal("a reviewer has no changes")
	}
	e.noLeftovers()
}
