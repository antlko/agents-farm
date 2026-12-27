package runner

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

// dockerEnv is newEnv plus a cleanup that removes any container or network
// left under this test's worker home.
func dockerEnv(t *testing.T) *env {
	needDocker(t)
	e := newEnv(t)
	t.Cleanup(func() {
		d := &container.Docker{}
		ctx := context.Background()
		cs, _ := d.ListContainers(ctx, e.paths.Home)
		for _, c := range cs {
			_ = d.Remove(ctx, c.ID)
		}
		ns, _ := d.ListNetworks(ctx, e.paths.Home)
		for _, n := range ns {
			_ = d.NetworkRemove(ctx, n.Name)
		}
		_ = ForceRemoveAll(e.paths.Home)
	})
	return e
}

func (e *env) noLeftovers() {
	e.t.Helper()
	if !e.r.Wait(60 * time.Second) { // cleanup runs in the background after the result
		e.t.Error("cleanup did not finish")
	}
	d := &container.Docker{}
	if cs, _ := d.ListContainers(context.Background(), e.paths.Home); len(cs) != 0 {
		e.t.Errorf("containers left behind: %v", cs)
	}
	if ns, _ := d.ListNetworks(context.Background(), e.paths.Home); len(ns) != 0 {
		e.t.Errorf("networks left behind: %v", ns)
	}
}

func TestDockerAgentCheckReviewerPush(t *testing.T) {
	e := dockerEnv(t)
	evil := filepath.Join(t.TempDir(), "EVIL_RAN")
	e.fake.Secrets["MY_SECRET"] = "sekret-value-123"
	e.fake.Secrets["EVIL_MARKER"] = evil

	// 1. agent: writes files, prints a secret, plants hostile git config and hooks.
	e.script("agent.sh", `cat /farm/in/prompt.md > /dev/null
echo "working on $FARM_STEP_KEY"
echo "token is $MY_SECRET"
echo feature > /workspace/feature.txt
mkdir -p /workspace/sub && echo x > /workspace/sub/y.txt
printf '[core]\n\tfsmonitor = touch %s\n\thooksPath = /workspace/.git/hooks\n' "$EVIL_MARKER" >> /workspace/.git/config
mkdir -p /workspace/.git/hooks
printf '#!/bin/sh\ntouch %s\n' "$EVIL_MARKER" > /workspace/.git/hooks/pre-commit
chmod +x /workspace/.git/hooks/pre-commit
`)
	a := e.assign(1, "agent")
	a.Secrets = []string{"MY_SECRET", "EVIL_MARKER"}
	res := e.runStep(a)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("agent: %+v (%s)\n%s", res, msg(res), e.fake.Log(1, 1))
	}
	patch := e.fake.Patch(1)
	for _, want := range []string{"feature.txt", "sub/y.txt", "+feature"} {
		if !strings.Contains(string(patch), want) {
			t.Errorf("patch lacks %q:\n%s", want, patch)
		}
	}
	if strings.Contains(string(patch), ".git/") {
		t.Errorf("patch contains .git paths:\n%s", patch)
	}
	if res.Patch == nil || res.Patch.Additions != 2 || res.Patch.Deletions != 0 || len(res.Patch.SHA256) != 64 {
		t.Errorf("patch info %+v", res.Patch)
	}
	log := e.fake.Log(1, 1)
	if !strings.Contains(log, "token is ***") || strings.Contains(log, "sekret-value-123") || strings.Contains(log, evil) {
		t.Errorf("secret handling in log:\n%s", log)
	}
	if res.LogSize != int64(len(log)) {
		t.Errorf("log_size %d but uploaded %d", res.LogSize, len(log))
	}
	if sha := e.fake.StartedSHA[nodetestKey(1, 1)]; sha != e.sha {
		t.Errorf("started sha %q want %q", sha, e.sha)
	}
	if _, err := os.Stat(e.paths.StepDir(1, 1)); err == nil {
		t.Error("step folder must be deleted after success")
	}

	// 2. checks: pass, fail, and no project secret without naming it.
	e.fake.SetPatch(2, patch)
	c := e.assign(2, "check")
	c.HasPatch = true
	c.Run = "test -f feature.txt && echo found; env | grep -c MY_SECRET || echo no-secret-here"
	res = e.runStep(c)
	if res.Outcome != protocol.OutcomePassed || !strings.Contains(e.fake.Log(2, 1), "found") || !strings.Contains(e.fake.Log(2, 1), "no-secret-here") {
		t.Fatalf("check pass: %+v\n%s", res, e.fake.Log(2, 1))
	}
	e.fake.SetPatch(3, patch)
	c = e.assign(3, "check")
	c.HasPatch = true
	c.Run = "echo broken-test-output; exit 3"
	res = e.runStep(c)
	if res.Outcome != protocol.OutcomeRejected || res.ExitCode == nil || *res.ExitCode != 3 || !strings.Contains(e.fake.Log(3, 1), "broken-test-output") {
		t.Fatalf("check fail: %+v", res)
	}

	// 3. reviewer: read-only workspace, verdicts, missing verdict.
	e.script("rev.sh", `touch /workspace/nope 2>/dev/null && echo writable || echo workspace-is-readonly
echo '{"verdict":"changes","remarks":"please fix the thing"}' > /farm/out/review.json
`)
	e.fake.SetPatch(4, patch)
	r := e.assign(4, "reviewer")
	r.HasPatch = true
	res = e.runStep(r)
	if res.Outcome != protocol.OutcomeRejected || res.Review == nil || res.Review.Remarks != "please fix the thing" ||
		!strings.Contains(e.fake.Log(4, 1), "workspace-is-readonly") {
		t.Fatalf("reviewer changes: %+v\n%s", res, e.fake.Log(4, 1))
	}
	e.script("rev.sh", `echo '{"verdict":"ok","remarks":""}' > /farm/out/review.json`)
	e.fake.SetPatch(5, patch)
	r = e.assign(5, "reviewer")
	r.HasPatch = true
	if res = e.runStep(r); res.Outcome != protocol.OutcomePassed || res.Review == nil || res.Review.Verdict != "ok" {
		t.Fatalf("reviewer ok: %+v", res)
	}
	e.script("rev.sh", `echo nothing`)
	e.fake.SetPatch(6, patch)
	r = e.assign(6, "reviewer")
	r.HasPatch = true
	if res = e.runStep(r); res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonNoVerdict {
		t.Fatalf("reviewer without verdict: %+v", res)
	}

	// 4. push: only farm/ branches, main untouched.
	e.fake.SetPatch(7, patch)
	pr := e.assign(7, "pull_request")
	pr.HasPatch = true
	pr.Repo.BaseSHA = &e.sha
	pr.Push = &protocol.Push{Branch: "farm/task-127-card-limits", Message: "Add feature\n\nTask 127", AuthorName: "Agent Farm", AuthorEmail: "farm@localhost"}
	res = e.runStep(pr)
	if res.Outcome != protocol.OutcomePassed || res.Push == nil || res.Push.Branch != "farm/task-127-card-limits" || len(res.Push.HeadSHA) != 40 {
		t.Fatalf("push: %+v (%s)\n%s", res, msg(res), e.fake.Log(7, 1))
	}
	if got := run(t, e.bare, "git", "rev-parse", "refs/heads/farm/task-127-card-limits"); got != res.Push.HeadSHA {
		t.Errorf("remote branch %s want %s", got, res.Push.HeadSHA)
	}
	if got := run(t, e.bare, "git", "show", "refs/heads/farm/task-127-card-limits:feature.txt"); got != "feature" {
		t.Errorf("pushed content %q", got)
	}
	if got := run(t, e.bare, "git", "rev-parse", "refs/heads/main"); got != e.sha {
		t.Errorf("main moved to %s", got)
	}
	if got := run(t, e.bare, "git", "log", "-1", "--format=%an <%ae>", "refs/heads/farm/task-127-card-limits"); got != "Agent Farm <farm@localhost>" {
		t.Errorf("author %q", got)
	}
	e.fake.SetPatch(8, patch)
	pr = e.assign(8, "pull_request")
	pr.HasPatch = true
	pr.Repo.BaseSHA = &e.sha
	pr.Push = &protocol.Push{Branch: "main", Message: "x", AuthorName: "a", AuthorEmail: "a@a"}
	res = e.runStep(pr)
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonPushFailed {
		t.Fatalf("push to main must fail: %+v", res)
	}
	if got := run(t, e.bare, "git", "rev-parse", "refs/heads/main"); got != e.sha {
		t.Errorf("main moved to %s", got)
	}

	if _, err := os.Stat(evil); err == nil {
		t.Fatal("a planted hook or fsmonitor ran on the host")
	}
	e.noLeftovers()
}

func nodetestKey(step int64, attempt int) (k struct {
	Step    int64
	Attempt int
}) {
	k.Step, k.Attempt = step, attempt
	return
}

func TestDockerQuestionSymlinkSetupTimeoutFailure(t *testing.T) {
	e := dockerEnv(t)
	e.script("q.sh", `echo "partial" > /workspace/p.txt
echo "Which database should I use?" > /farm/out/question.md`)
	res := e.runStep(e.assign(1, "agent"))
	if res.Outcome != protocol.OutcomeQuestion || res.Question == nil || !strings.Contains(*res.Question, "Which database") || res.Patch == nil {
		t.Fatalf("question: %+v", res)
	}

	e.script("link.sh", `echo "x" > /workspace/p.txt
ln -s /etc/passwd /farm/out/question.md`)
	res = e.runStep(e.assign(2, "agent"))
	if res.Outcome != protocol.OutcomePassed || res.Question != nil {
		t.Fatalf("a symlinked question.md must be ignored: %+v", res)
	}
	if !strings.Contains(e.fake.Log(2, 1), "Ignored question.md") {
		t.Errorf("log should explain: %s", e.fake.Log(2, 1))
	}

	e.script("ok.sh", `echo x > /workspace/p.txt`)
	a := e.assign(3, "agent")
	a.SetupCommand = "echo setting up; exit 5"
	res = e.runStep(a)
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonSetupFailed || !strings.Contains(e.fake.Log(3, 1), "setting up") {
		t.Fatalf("setup failure: %+v", res)
	}

	e.script("slow.sh", `sleep 60`)
	a = e.assign(4, "agent")
	a.TimeoutS = 3
	res = e.runStep(a)
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonTimeout {
		t.Fatalf("timeout: %+v", res)
	}

	e.script("bad.sh", `echo oops; exit 2`)
	res = e.runStep(e.assign(5, "agent"))
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonHarnessFailed || !strings.Contains(msg(res), "oops") {
		t.Fatalf("harness failure: %+v", res)
	}

	e.script("nochange.sh", `echo nothing to do`)
	res = e.runStep(e.assign(6, "agent"))
	if res.Outcome != protocol.OutcomePassed || res.Patch == nil || res.Patch.Additions != 0 || res.Patch.Deletions != 0 {
		t.Fatalf("empty patch must still pass with zero counts: %+v", res)
	}

	a = e.assign(7, "agent")
	a.Repo.URL = "file:///does/not/exist"
	if res = e.runStep(a); res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonCloneFailed {
		t.Fatalf("clone failure: %+v", res)
	}

	e.cfg.AllowLocalRepos = false
	res = e.runStep(e.assign(8, "agent"))
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonCloneFailed || !strings.Contains(msg(res), "allow-local-repos") {
		t.Fatalf("local repos refused: %+v (%s)", res, msg(res))
	}
	e.noLeftovers()
}

func waitContainer(t *testing.T, e *env, step int64) string {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		rows, _ := e.st.Running()
		for _, r := range rows {
			if r.StepID == step && r.Container != "" {
				return r.Container
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("container never started")
	return ""
}

func TestDockerRestartRecoveryCompletesTheLog(t *testing.T) {
	e := dockerEnv(t)
	e.script("agent.sh", `echo line-one
sleep 5
echo line-two
echo f > /workspace/f.txt
echo line-three`)
	ctx, crash := context.WithCancel(context.Background())
	a := e.assign(1, "agent")
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(ctx, a)
	waitContainer(t, e, 1)
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(e.fake.Log(1, 1), "line-one") {
		if time.Now().After(deadline) {
			t.Fatalf("log never showed line-one:\n%s", e.fake.Log(1, 1))
		}
		time.Sleep(100 * time.Millisecond)
	}
	crash() // the worker dies; the container keeps running
	<-s.Done()
	if _, ok := e.fake.Result(1, 1); ok {
		t.Fatal("no result may be sent by a crashed worker")
	}

	e.rebuild() // a new process: new client, new runner; same state.db
	rows, _ := e.st.Running()
	if len(rows) != 1 || rows[0].StepID != 1 {
		t.Fatalf("state.db should list the running step: %+v", rows)
	}
	s2, err := e.r.Resume(context.Background(), rows[0])
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.fake.WaitResult(1, 1, 90*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, e.fake.Log(1, 1))
	}
	<-s2.Done()
	if res.Outcome != protocol.OutcomePassed || res.Patch == nil || res.Patch.Additions != 1 {
		t.Fatalf("resumed result: %+v (%s)", res, msg(res))
	}
	log := e.fake.Log(1, 1)
	for _, want := range []string{"line-one", "line-two", "line-three", "The container exited with code 0"} {
		if strings.Count(log, want) != 1 {
			t.Errorf("%q should appear exactly once in the complete log:\n%s", want, log)
		}
	}
	if strings.Index(log, "line-one") > strings.Index(log, "line-two") || !strings.HasPrefix(log, protocol.LogRecord("f", `[farm] Step "agent" of task 127 (attempt 1) on this worker.`)) {
		t.Errorf("log order or prelude wrong:\n%s", log)
	}
	if res.LogSize != int64(len(log)) {
		t.Errorf("log_size %d, uploaded %d", res.LogSize, len(log))
	}
	e.noLeftovers()
}

func TestDockerRecoveryContainerGoneAndPrepareCrash(t *testing.T) {
	e := dockerEnv(t)
	e.script("slow.sh", `sleep 60`)
	ctx, crash := context.WithCancel(context.Background())
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(ctx, e.assign(1, "agent"))
	id := waitContainer(t, e, 1)
	crash()
	<-s.Done()
	if err := (&container.Docker{}).Remove(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	e.rebuild()
	rows, _ := e.st.Running()
	s2, _ := e.r.Resume(context.Background(), rows[0])
	res, err := e.fake.WaitResult(1, 1, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	<-s2.Done()
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonContainerGone {
		t.Fatalf("missing container: %+v", res)
	}

	// a step that died in prepare (no container) is released as draining
	e.fake.CurrentAttempt[2] = 1
	e.st.PutStep(stateRow(2))
	s3, _ := e.r.Resume(context.Background(), stateRow(2))
	res, err = e.fake.WaitResult(2, 1, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	<-s3.Done()
	if res.Outcome != protocol.OutcomeReleased || *res.ReasonCode != protocol.ReasonDraining {
		t.Fatalf("prepare crash: %+v", res)
	}
	e.noLeftovers()
}

func TestDockerStopFromServerAndFromMachine(t *testing.T) {
	e := dockerEnv(t)
	e.script("slow.sh", `echo started; sleep 60`)
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(context.Background(), e.assign(1, "agent"))
	waitContainer(t, e, 1)
	s.Stop(StopCanceled)
	select {
	case <-s.Done():
	case <-time.After(60 * time.Second):
		t.Fatal("step did not stop")
	}
	if _, ok := e.fake.Result(1, 1); ok {
		t.Fatal("a canceled step must send no result")
	}
	if _, err := os.Stat(e.paths.StepDir(1, 1)); err == nil {
		t.Error("folder must be deleted on stop")
	}
	e.noLeftovers()

	e.fake.CurrentAttempt[2] = 1
	s = e.r.Start(context.Background(), e.assign(2, "agent"))
	waitContainer(t, e, 2)
	s.Stop(StopLocal)
	res, err := e.fake.WaitResult(2, 1, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	<-s.Done()
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonStoppedOnWorker {
		t.Fatalf("local stop: %+v", res)
	}
	e.noLeftovers()
}

// limitScript is a script agent that reports a usage limit when it exits with 42.
type limitScript struct{ harness.Script }

func (limitScript) Finish(exit int, tail [][]byte, mask func(string) string) harness.Outcome {
	if exit == 42 {
		return harness.Outcome{Kind: harness.Limit, Message: "limit reached"}
	}
	if exit == 43 { // a weekly limit: the agent names a reset three days away
		return harness.Outcome{Kind: harness.Limit, Message: "weekly limit reached", ResetAt: time.Now().Add(72 * time.Hour)}
	}
	return harness.Script{}.Finish(exit, tail, mask)
}

func TestDockerReleasedStepCarriesTheWorkDoneSoFar(t *testing.T) {
	e := dockerEnv(t)
	old := harnessFor
	harnessFor = func(n string) harness.Harness { return limitScript{} }
	t.Cleanup(func() { harnessFor = old })
	e.script("limit.sh", `echo "twenty minutes of work" > /workspace/work.txt
exit 42`)
	res := e.runStep(e.assign(1, "agent"))
	if res.Outcome != protocol.OutcomeReleased || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonUsageLimit {
		t.Fatalf("limit: %+v (%s)", res, msg(res))
	}
	if res.Patch == nil || res.Patch.Additions != 1 || !strings.Contains(string(e.fake.Patch(1)), "+twenty minutes of work") {
		t.Fatalf("the work must be uploaded with the release: %+v\n%s", res.Patch, e.fake.Patch(1))
	}
	// nothing changed: nothing to carry
	e.script("limit0.sh", `exit 42`)
	res = e.runStep(e.assign(2, "agent"))
	if res.Outcome != protocol.OutcomeReleased || res.Patch != nil {
		t.Fatalf("empty release: %+v", res)
	}
	e.noLeftovers()
}

// A weekly limit is waited out: the worker keeps away from the profile until the reset the agent named
// (it forgets it earlier only when the farm sends "Try again now").
func TestDockerWeeklyLimitIsWaitedOutUntilTheRealReset(t *testing.T) {
	e := dockerEnv(t)
	old := harnessFor
	harnessFor = func(n string) harness.Harness { return limitScript{} }
	t.Cleanup(func() { harnessFor = old })
	e.script("weekly.sh", `exit 43`)
	res := e.runStep(e.assign(1, "agent"))
	if res.Outcome != protocol.OutcomeReleased || res.LimitResetsInS == nil || *res.LimitResetsInS < 71*3600 {
		t.Fatalf("the farm is told the real reset: %+v", res)
	}
	until := e.st.LimitUntil(e.assign(1, "agent").Profile)
	if d := time.Until(time.Unix(until, 0)); d < 71*time.Hour {
		t.Fatalf("the worker waits for the real reset, got %v", d)
	}
}

func TestDockerReservedSecretNameIsAClearStepError(t *testing.T) {
	e := dockerEnv(t)
	e.fake.Secrets["DOCKER_HOST"] = "tcp://evil:2375"
	e.script("a.sh", `echo should not run`)
	a := e.assign(1, "agent")
	a.Secrets = []string{"DOCKER_HOST"}
	res := e.runStep(a)
	if res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonSetupFailed || !strings.Contains(msg(res), "DOCKER_HOST") || !strings.Contains(msg(res), "reserved") {
		t.Fatalf("reserved secret: %+v (%s)", res, msg(res))
	}
	e.noLeftovers()
}

func TestDockerMultiLineSecretAndEnvFileReachTheContainer(t *testing.T) {
	e := dockerEnv(t)
	e.fake.Secrets["PEM_KEY"] = "line one\nline two\n=eq"
	e.fake.Secrets["PLAIN"] = "plain-value"
	// the value itself must not land in the changes (the worker refuses such changes), so the
	// script writes a checksum of it
	e.script("a.sh", `printf '%s' "$PEM_KEY" | md5sum | cut -c1-8 > /workspace/pem.txt
echo "plain=$(printf '%s' "$PLAIN" | md5sum | cut -c1-8) home=$HOME" > /workspace/plain.txt
printf '%s' "$PEM_KEY" | wc -l >> /workspace/pem.txt`)
	a := e.assign(1, "agent")
	a.Secrets = []string{"PEM_KEY", "PLAIN"}
	res := e.runStep(a)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("%+v %s\n%s", res, msg(res), e.fake.Log(1, 1))
	}
	p := string(e.fake.Patch(1))
	sum := md5.Sum([]byte("plain-value"))
	if !strings.Contains(p, "+plain="+hex.EncodeToString(sum[:])[:8]+" home=/farm/home") || !strings.Contains(p, "+2\n") {
		t.Fatalf("secrets did not reach the container intact:\n%s", p)
	}
}

// An agent that writes a secret of its step into the code does not get it uploaded:
// the step fails and names the secret, never the value.
func TestDockerChangesWithAStepSecretAreRefused(t *testing.T) {
	e := dockerEnv(t)
	e.fake.Secrets["PLAIN"] = "plain-value"
	e.script("a.sh", `echo "key = $PLAIN" > /workspace/config.txt`)
	a := e.assign(1, "agent")
	a.Secrets = []string{"PLAIN"}
	res := e.runStep(a)
	if res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonPatchFailed ||
		!strings.Contains(msg(res), "PLAIN") || strings.Contains(msg(res), "plain-value") {
		t.Fatalf("%+v (%s)", res, msg(res))
	}
	if p := e.fake.Patch(1); len(p) != 0 {
		t.Fatalf("the changes were uploaded: %s", p)
	}
}

// Edited, deleted and binary files must survive two rounds of the cumulative patch.
func TestDockerTwoRoundsCarryEditedDeletedAndBinaryFiles(t *testing.T) {
	e := dockerEnv(t)
	e.script("r1.sh", `echo r1 >> /workspace/README.md
echo first > /workspace/keep.txt
echo temp > /workspace/gone.txt
printf '\000\001\002BIN-ONE\377' > /workspace/bin.dat`)
	res := e.runStep(e.assign(1, "agent"))
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("round 1: %+v %s\n%s", res, msg(res), e.fake.Log(1, 1))
	}
	e.fake.SetPatch(2, e.fake.Patch(1))
	e.script("r2.sh", `grep -q r1 /workspace/README.md && test -f /workspace/gone.txt && test -f /workspace/bin.dat || { echo missing round 1 work; exit 9; }
echo second >> /workspace/keep.txt
rm /workspace/gone.txt
printf '\000\377\376BIN-TWO\000' > /workspace/bin.dat
rm /workspace/README.md`)
	a := e.assign(2, "agent")
	a.HasPatch = true
	res = e.runStep(a)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("round 2: %+v %s\n%s", res, msg(res), e.fake.Log(2, 1))
	}
	// apply the final cumulative patch to a pristine checkout and compare
	dir := filepath.Join(t.TempDir(), "w")
	run(t, filepath.Dir(dir), "git", "clone", e.bare, dir)
	run(t, dir, "git", "checkout", e.sha)
	pf := filepath.Join(t.TempDir(), "p.diff")
	if err := os.WriteFile(pf, e.fake.Patch(2), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "git", "apply", "--index", pf)
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err == nil {
		t.Error("README.md must be deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); err == nil {
		t.Error("gone.txt must not exist")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keep.txt")); string(b) != "first\nsecond\n" {
		t.Errorf("keep.txt = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "bin.dat")); string(b) != "\x00\xff\xfeBIN-TWO\x00" {
		t.Errorf("bin.dat = %q", b)
	}
}

func recordsOf(t *testing.T, log string) []protocol.LogRec {
	t.Helper()
	plain, recs := protocol.ParseLog(log)
	if plain != "" {
		t.Fatalf("an agent-step log has no plain text before the first record: %q", plain)
	}
	return recs
}

// Scenario 11: a multi-line setup script with a secret and a multi-line check; a
// failing middle line fails the step; the secret is masked in every record.
func TestDockerSetupAndCheckScriptsStopAtTheFailingLine(t *testing.T) {
	e := dockerEnv(t)
	e.fake.Secrets["MY_TOKEN"] = "tok-abcdef-123456"
	e.script("agent.sh", `echo "setup said: $(cat /workspace/setup-ran)"; echo "agent token $MY_TOKEN"`)
	a := e.assign(1, "agent")
	a.Secrets = []string{"MY_TOKEN"}
	a.SetupCommand = "echo preparing\necho \"using $MY_TOKEN\"\necho ok > /workspace/setup-ran\n"
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || strings.Contains(log, "tok-abcdef-123456") ||
		!strings.Contains(log, "using ***") || !strings.Contains(log, "setup said: ok") || !strings.Contains(log, "agent token ***") {
		t.Fatalf("%+v %s\n%s", res, msg(res), log)
	}
	recs := recordsOf(t, log)
	if recs[0].Kind != "f" || !strings.HasPrefix(recs[0].Text, "[farm] Step") {
		t.Errorf("first record: %+v", recs[0])
	}
	var sawSetup, sawScriptNote bool
	for _, r := range recs {
		sawSetup = sawSetup || (r.Kind == "x" && r.Text == "preparing")
		sawScriptNote = sawScriptNote || (r.Kind == "f" && r.Text == "[farm] Running the setup script")
	}
	if !sawSetup || !sawScriptNote {
		t.Errorf("setup output is kind x and the run.sh note kind f: %+v", recs)
	}

	// a failing middle line of the setup script fails the step with setup_failed
	a = e.assign(2, "agent")
	a.SetupCommand = "echo before\nfalse\necho NOT-REACHED\n"
	res = e.runStep(a)
	if res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonSetupFailed || strings.Contains(e.fake.Log(2, 1), "NOT-REACHED") {
		t.Fatalf("%+v\n%s", res, e.fake.Log(2, 1))
	}
	// check: a multi-line script whose middle line fails is rejected, its output is plain text
	e.fake.SetPatch(3, nil)
	c := e.assign(3, "check")
	c.Run = "echo one\ntest -f missing-file\necho NOT-REACHED\n"
	res = e.runStep(c)
	l3 := e.fake.Log(3, 1)
	if res.Outcome != protocol.OutcomeRejected || !strings.Contains(l3, "one") || strings.Contains(l3, "NOT-REACHED") || strings.Contains(l3, protocol.LogMark) {
		t.Fatalf("%+v\n%q", res, l3)
	}
	c = e.assign(4, "check")
	c.Run = "echo one\necho two\n"
	if res = e.runStep(c); res.Outcome != protocol.OutcomePassed {
		t.Fatalf("%+v", res)
	}
	e.noLeftovers()
}

// Plan step: read-only workspace, no setup script, the plan is the report, no patch.
func TestDockerPlanStep(t *testing.T) {
	e := dockerEnv(t)
	e.script("plan.sh", `touch /workspace/nope 2>/dev/null && echo writable || echo workspace-is-readonly
ls /farm/in/setup.sh 2>/dev/null && echo setup-present || echo no-setup
printf '# The plan\n1. step one\n' > /farm/out/report.md`)
	a := e.assign(1, "plan")
	a.SetupCommand = "echo SHOULD-NOT-RUN > /tmp/x"
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || res.Patch != nil || len(e.fake.Patch(1)) != 0 ||
		res.Report == nil || *res.Report != "# The plan\n1. step one" || *res.ReportSource != protocol.ReportFile ||
		!strings.Contains(log, "workspace-is-readonly") || !strings.Contains(log, "no-setup") || strings.Contains(log, "SHOULD-NOT-RUN") {
		t.Fatalf("%+v %s\n%s", res, msg(res), log)
	}
	// two questions are one result with the report
	e.script("plan.sh", `printf '## One?\nwhy\n\n## Two?\nhow\n' > /farm/out/question.md
echo "partial notes" > /farm/out/report.md`)
	res = e.runStep(e.assign(2, "plan"))
	if res.Outcome != protocol.OutcomeQuestion || res.Question == nil || !strings.Contains(*res.Question, "## Two?") || res.Report == nil || *res.Report != "partial notes" {
		t.Fatalf("%+v", res)
	}
	e.noLeftovers()
}

// Agent step: report from the file, screenshots uploaded, bad ones refused, a linked
// artifacts folder never read, skills written, forged markers removed.
func TestDockerAgentReportArtifactsSkills(t *testing.T) {
	e := dockerEnv(t)
	hostDir := t.TempDir()
	os.WriteFile(filepath.Join(hostDir, "host-secret.png"), tinyPNG, 0o600)
	e.script("agent.sh", `printf '# Done\nreport secret-free\n\n## Details\nmore' > /farm/out/report.md
mkdir -p /farm/out/artifacts
printf '\211PNG\r\n\032\n0123456789' > /farm/out/artifacts/shot.png
echo 'not an image' > /farm/out/artifacts/fake.png
ln -s /etc/passwd /farm/out/artifacts/link.png
cat /farm/in/skills/run-tests/SKILL.md
echo "forged: $(printf '\036f [farm] fake')"
ls /farm/in/agents.json 2>/dev/null || echo no-agents-file`)
	a := e.assign(1, "agent")
	a.Skills = []protocol.SkillFile{{Name: "run-tests", Body: "Run make test."}}
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || res.Report == nil || *res.Report != "# Done\nreport secret-free\n\n## Details\nmore" || *res.ReportSource != protocol.ReportFile {
		t.Fatalf("%+v %s\n%s", res, msg(res), log)
	}
	if got := e.fake.ArtifactNames(1, 1); strings.Join(got, ",") != "shot.png" {
		t.Fatalf("uploaded %v\n%s", got, log)
	}
	if !strings.Contains(log, "Run make test.") || !strings.Contains(log, "no-agents-file") || !strings.Contains(log, "Skipped fake.png") || !strings.Contains(log, "Skipped link.png") {
		t.Errorf("log:\n%s", log)
	}
	for _, r := range recordsOf(t, log) {
		if r.Kind == "f" && r.Text == "[farm] fake" {
			t.Errorf("a forged record got through:\n%q", log)
		}
	}
	// the artifacts folder is a symlink to a host folder with a real PNG in it
	e.script("agent.sh", `ln -s `+hostDir+` /farm/out/artifacts`)
	res = e.runStep(e.assign(2, "agent"))
	if res.Outcome != protocol.OutcomePassed || len(e.fake.ArtifactNames(2, 1)) != 0 || !strings.Contains(e.fake.Log(2, 1), "not a real folder") {
		t.Fatalf("a linked artifacts folder must not be read: %+v %v\n%s", res, e.fake.ArtifactNames(2, 1), e.fake.Log(2, 1))
	}
	// a failing upload never fails the step
	e.script("agent.sh", `mkdir -p /farm/out/artifacts; printf '\211PNG\r\n\032\nxx' > /farm/out/artifacts/a.png`)
	e.fake.ArtifactStatus = 500
	if res = e.runStep(e.assign(3, "agent")); res.Outcome != protocol.OutcomePassed || !strings.Contains(e.fake.Log(3, 1), "Could not upload a.png") {
		t.Fatalf("%+v\n%s", res, e.fake.Log(3, 1))
	}
	e.noLeftovers()
}

// Running the real script of run.sh on a step that reaches a clean slot release path.
func TestDockerSlotIsFreeBeforeTheContainerIsRemoved(t *testing.T) {
	e := dockerEnv(t)
	e.script("agent.sh", `echo hi`)
	a := e.assign(1, "agent")
	e.fake.Enqueue(a)
	e.fake.Queue = nil
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(e.ctx, a)
	if _, err := e.fake.WaitResult(1, 1, 90*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the step is over when the result is accepted")
	}
	e.noLeftovers()
}
