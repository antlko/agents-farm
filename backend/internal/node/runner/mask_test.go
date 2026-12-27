package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/container"
	"agent-farm/internal/protocol"
)

// logDocker is a docker stand-in: `inspect` says the container has exited with
// 0, `logs` prints the file out, everything else succeeds.
func logDocker(t *testing.T, out string) *container.Docker {
	t.Helper()
	lf := filepath.Join(t.TempDir(), "out.txt")
	if err := os.WriteFile(lf, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	body := "#!/bin/sh\ncase \"$1 $3\" in\n inspect*Config.Env*) echo '[]' ;;\n inspect*) echo '{\"Running\":false,\"ExitCode\":0}' ;;\n logs*) cat '" + lf + "' ;;\nesac\nexit 0\n"
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return &container.Docker{Bin: p}
}

// resumeWith sets up a step the worker "restarted" in the middle of.
func resumeWith(t *testing.T, e *env, a protocol.Assignment) *Step {
	t.Helper()
	dir := e.paths.StepDir(a.StepID, a.Attempt)
	if err := os.MkdirAll(filepath.Join(dir, "in"), 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(a)
	if err := os.WriteFile(filepath.Join(dir, "in", protocol.FileAssignment), b, 0o600); err != nil {
		t.Fatal(err)
	}
	row := stateRow(a.StepID)
	row.StepType, row.StepKey, row.Container, row.Dir = a.Step.Type, a.Step.Key, "cid", dir
	row.RunStartedUnix = time.Now().Unix()
	if err := e.st.PutStep(row); err != nil {
		t.Fatal(err)
	}
	e.fake.CurrentAttempt[a.StepID] = a.Attempt
	s, err := e.r.Resume(e.ctx, row)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const secretVal = "SUPERSECRETVALUE"

func lostStepAssignment(e *env) protocol.Assignment {
	a := e.assign(1, "check")
	a.Run = "true"
	a.Secrets = []string{"API_KEY"}
	return a
}

// A step that became `lost` while the worker was down: the server refuses its
// secrets until a heartbeat lists it. The container output must never be
// uploaded before the masking values are known.
func TestResumedLostStepIsRevivedBeforeItsLogIsReplayed(t *testing.T) {
	e := newEnv(t)
	e.r.Docker = logDocker(t, "using "+secretVal+"\n")
	e.r.ReviveDelay = 10 * time.Millisecond
	e.fake.Secrets["API_KEY"] = secretVal
	e.fake.SecretsLost, e.fake.ReviveOnHeartbeat = true, true
	e.r.HeartbeatNow = func(ctx context.Context) {
		_, _ = e.r.Client.Heartbeat(ctx, protocol.HeartbeatRequest{State: protocol.StateReady, Steps: []protocol.RunningStep{{StepID: 1, Attempt: 1}}})
	}
	s := resumeWith(t, e, lostStepAssignment(e))
	res, err := e.fake.WaitResult(1, 1, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	<-s.Done()
	log := e.fake.Log(1, 1)
	if strings.Contains(log, secretVal) || !strings.Contains(log, "using ***") {
		t.Fatalf("the log must show the masked value:\n%s", log)
	}
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("%+v %s", res, msg(res))
	}
}

func TestResumedLostStepThatStaysLostUploadsNoContainerOutput(t *testing.T) {
	e := newEnv(t)
	e.r.Docker = logDocker(t, "using "+secretVal+"\n")
	e.r.ReviveDelay = 10 * time.Millisecond
	e.fake.Secrets["API_KEY"] = secretVal
	e.fake.SecretsLost = true // never revived
	s := resumeWith(t, e, lostStepAssignment(e))
	select {
	case <-s.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("the step must end")
	}
	e.r.Wait(10 * time.Second)
	if log := e.fake.Log(1, 1); strings.Contains(log, "using") || strings.Contains(log, secretVal) {
		t.Fatalf("no container output may be uploaded:\n%s", log)
	}
	if res, ok := e.fake.Result(1, 1); ok && (strings.Contains(msg(res), secretVal) || res.Outcome == protocol.OutcomePassed) {
		t.Fatalf("%+v", res)
	}
}

func TestResumedStepMasksTheLocalCredentialEvenWithoutSecrets(t *testing.T) {
	e := newEnv(t)
	e.r.Docker = logDocker(t, "x\n")
	a := lostStepAssignment(e)
	a.Secrets = nil
	s := resumeWith(t, e, a)
	<-s.Done()
	s2 := unitStep(t, e, "plan", nil)
	s2.cred.Value = "sk-local-credential-123"
	s2.updateMasker()
	if got := s2.log.Mask("key sk-local-credential-123"); got != "key ***" {
		t.Fatal(got)
	}
}

// A multi-line secret printed by the setup script of an agent step is one
// value across several plain lines.
func TestMultiLineSecretIsMaskedAcrossPlainLinesOfAnAgentLog(t *testing.T) {
	e := newEnv(t)
	key := "-----BEGIN KEY-----\nAAAAAAAAAAAA\nBBBBBBBBBBBB\n-----END KEY-----"
	e.r.Docker = logDocker(t, "before\n"+key+"\nafter\n")
	e.r.ReviveDelay = 10 * time.Millisecond
	e.fake.Secrets["DEPLOY_KEY"] = key
	a := e.assign(1, "plan")
	a.Secrets = []string{"DEPLOY_KEY"}
	s := resumeWith(t, e, a)
	if _, err := e.fake.WaitResult(1, 1, 30*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, e.fake.Log(1, 1))
	}
	<-s.Done()
	log := e.fake.Log(1, 1)
	for _, part := range []string{"BEGIN KEY", "AAAAAAAAAAAA", "BBBBBBBBBBBB", "END KEY"} {
		if strings.Contains(log, part) {
			t.Fatalf("%q is readable in the log:\n%s", part, log)
		}
	}
	if !strings.Contains(log, "before") || !strings.Contains(log, "after") || !strings.Contains(log, "***") {
		t.Fatalf("log:\n%s", log)
	}
}

// A short secret that matches a JSON token ("user") must not damage the
// agent's events: they are masked after they are decoded.
func TestShortSecretDoesNotBreakAgentEvents(t *testing.T) {
	e := newEnv(t)
	out := `{"type":"system","subtype":"init","model":"m"}` + "\n" +
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"npm test ok for user bob"}]}}` + "\n" +
		`plain line with user inside` + "\n"
	e.r.Docker = logDocker(t, out)
	e.r.ReviveDelay = 10 * time.Millisecond
	e.fake.Secrets["DB_USER"] = "user"
	a := e.assign(1, "agent")
	a.Secrets = []string{"DB_USER"}
	s := resumeWith(t, e, a)
	if _, err := e.fake.WaitResult(1, 1, 30*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, e.fake.Log(1, 1))
	}
	<-s.Done()
	log := e.fake.Log(1, 1)
	if !strings.Contains(log, "npm test ok for ***") {
		t.Fatalf("the tool output is missing or the secret shows:\n%s", log)
	}
	if strings.Contains(log, "with user inside") || strings.Contains(log, "for user") {
		t.Fatalf("the secret shows:\n%s", log)
	}
}
