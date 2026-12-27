package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

// unitStep builds a Step that is not started: for tests of one function.
func unitStep(t *testing.T, e *env, typ string, mod func(*protocol.Assignment)) *Step {
	t.Helper()
	a := e.assign(1, typ)
	if mod != nil {
		mod(&a)
	}
	s := e.r.newStep(a)
	for _, d := range []string{"in", "out", "home"} {
		if err := os.MkdirAll(filepath.Join(s.dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if s.log, err = newSink(filepath.Join(t.TempDir(), "step.log"), runsAgent(a)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.log.Close)
	s.h, s.profile = harness.Script{}, config.Profile{Harness: protocol.HarnessScript}
	return s
}

func logText(s *Step) string {
	b, _ := s.log.Snapshot()
	return string(b)
}

// fakeDocker is a docker stand-in: `network rm` waits until the file release exists.
func fakeDocker(t *testing.T, release string) *container.Docker {
	t.Helper()
	body := "#!/bin/sh\ncase \"$1\" in\n network) if [ \"$2\" = rm ]; then while [ ! -e '" + release + "' ]; do sleep 0.02; done; fi; exit 0 ;;\n *) exit 0 ;;\nesac\n"
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return &container.Docker{Bin: p}
}

// A real patch that adds feature.txt, made by git.
func featurePatch(t *testing.T, e *env) []byte {
	t.Helper()
	root := t.TempDir()
	run(t, root, "git", "clone", e.bare, "w")
	w := filepath.Join(root, "w")
	os.WriteFile(filepath.Join(w, "feature.txt"), []byte("feature\n"), 0o644)
	run(t, w, "git", "add", "-A")
	return []byte(run(t, w, "git", "diff", "--cached", "--binary", "--full-index") + "\n")
}

func prAssignment(e *env, id int64) protocol.Assignment {
	pr := e.assign(id, "pull_request")
	pr.HasPatch = true
	pr.Repo.BaseSHA = &e.sha
	pr.Push = &protocol.Push{Branch: "farm/task-1-x", Message: "Add feature", AuthorName: "Agent Farm", AuthorEmail: "farm@localhost"}
	return pr
}

// Slot release (A3): when the server has accepted the result, the step is over
// for the daemon (Done is closed, so it leaves the heartbeat list and frees its
// slot) while the removal of the network is still blocked.
func TestSlotIsFreeWhileCleanupIsBlocked(t *testing.T) {
	e := newEnv(t)
	release := filepath.Join(t.TempDir(), "release")
	e.r.Docker = fakeDocker(t, release)
	e.fake.SetPatch(1, featurePatch(t, e))
	a := prAssignment(e, 1)
	e.fake.Enqueue(a)
	e.fake.Queue = nil
	e.fake.CurrentAttempt[1] = 1
	s := e.r.Start(e.ctx, a)
	res, err := e.fake.WaitResult(1, 1, 60*time.Second)
	if err != nil || res.Outcome != protocol.OutcomePassed {
		t.Fatalf("%v %+v (%s)", err, res, msg(res))
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the step must end as soon as the server has the result, while Docker cleanup is still blocked")
	}
	row, ok, _ := e.st.Step(1, 1)
	if !ok || row.Status != state.StatusCleanup || row.Outcome != protocol.OutcomePassed {
		t.Fatalf("state while cleaning: %+v", row)
	}
	if act, _ := e.st.Active(); len(act) != 1 {
		t.Fatalf("a step being cleaned up is still active for the janitor: %+v", act)
	}
	if run, _ := e.st.Running(); len(run) != 0 {
		t.Fatalf("it must not be resumed after a restart as a running step: %+v", run)
	}
	if _, err := os.Stat(e.paths.StepDir(1, 1)); err != nil {
		t.Fatal("the folder is removed only after Docker cleanup")
	}
	if e.r.Wait(200 * time.Millisecond) {
		t.Fatal("cleanup must still be waiting for Docker")
	}
	os.WriteFile(release, nil, 0o600)
	if !e.r.Wait(30 * time.Second) {
		t.Fatal("cleanup did not finish after Docker answered")
	}
	row, _, _ = e.st.Step(1, 1)
	if row.Status != state.StatusDone || row.Outcome != protocol.OutcomePassed {
		t.Fatalf("after cleanup: %+v", row)
	}
	if _, err := os.Stat(e.paths.StepDir(1, 1)); err == nil {
		t.Fatal("the folder should be gone")
	}
}

func TestCleanupOfAFailedStepKeepsItsFolder(t *testing.T) {
	e := newEnv(t)
	release := filepath.Join(t.TempDir(), "release")
	os.WriteFile(release, nil, 0o600)
	e.r.Docker = fakeDocker(t, release)
	s := unitStep(t, e, "agent", nil)
	e.st.PutStep(stateRow(1))
	s.afterResult(s.fail(protocol.ReasonHarnessFailed, "x"))
	if !e.r.Wait(30 * time.Second) {
		t.Fatal("cleanup did not finish")
	}
	if _, err := os.Stat(s.dir); err != nil {
		t.Fatal("a failed step keeps its folder for debugging")
	}
	row, _, _ := e.st.Step(1, 1)
	if row.Status != state.StatusDone || row.Outcome != protocol.OutcomeError {
		t.Fatalf("%+v", row)
	}
}

// A restart while a step was being cleaned up: the next start finishes the job.
func TestInterruptedCleanupIsFinishedAtTheNextStart(t *testing.T) {
	e := newEnv(t)
	release := filepath.Join(t.TempDir(), "release")
	os.WriteFile(release, nil, 0o600)
	e.r.Docker = fakeDocker(t, release)
	dir := e.paths.StepDir(5, 2)
	os.MkdirAll(filepath.Join(dir, "repo"), 0o700)
	os.WriteFile(filepath.Join(dir, "repo", "f"), []byte("x"), 0o600)
	row := stateRow(5)
	row.Attempt, row.Dir, row.Network = 2, dir, "farm-x-step-5-2"
	e.st.PutStep(row)
	e.st.SetCleanup(5, 2, protocol.OutcomePassed, time.Now().Unix())
	// and one that failed: its folder stays
	dir2 := e.paths.StepDir(6, 1)
	os.MkdirAll(dir2, 0o700)
	row2 := stateRow(6)
	row2.Dir = dir2
	e.st.PutStep(row2)
	e.st.SetCleanup(6, 1, protocol.OutcomeError, time.Now().Unix())

	e.rebuild() // a new process
	e.r.Docker = fakeDocker(t, release)
	e.r.ResumeCleanups()
	if !e.r.Wait(30 * time.Second) {
		t.Fatal("cleanup did not finish")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the folder of the accepted step should be removed")
	}
	if _, err := os.Stat(dir2); err != nil {
		t.Error("the folder of the failed step should stay")
	}
	for _, id := range []int64{5, 6} {
		att := 2
		if id == 6 {
			att = 1
		}
		if r, _, _ := e.st.Step(id, att); r.Status != state.StatusDone {
			t.Errorf("step %d: %+v", id, r)
		}
	}
	if run, _ := e.st.Running(); len(run) != 0 {
		t.Errorf("nothing to resume: %+v", run)
	}
}

// Amendment 7: the refreshed Codex login is saved before the result is sent.
func TestCodexLoginIsCopiedBackBeforeTheResultIsSent(t *testing.T) {
	e := newEnv(t)
	release := filepath.Join(t.TempDir(), "release")
	os.WriteFile(release, nil, 0o600)
	e.r.Docker = fakeDocker(t, release)
	os.MkdirAll(e.paths.CodexHomeDir(), 0o700)
	os.WriteFile(filepath.Join(e.paths.CodexHomeDir(), "auth.json"), []byte(`{"v":"old"}`), 0o600)
	e.fake.SetPatch(1, featurePatch(t, e))
	a := prAssignment(e, 1)
	e.fake.CurrentAttempt[1] = 1
	var atResult atomic.Value
	e.fake.OnResult = func(k nodetest.StepKey, _ protocol.ResultRequest) {
		b, _ := os.ReadFile(filepath.Join(e.paths.CodexHomeDir(), "auth.json"))
		atResult.Store(string(b))
	}
	s := e.r.newStep(a)
	s.cred = config.Credential{Kind: config.KindCodexAuth}
	os.MkdirAll(filepath.Join(s.dir, "codex-home"), 0o700)
	os.WriteFile(filepath.Join(s.dir, "codex-home", "auth.json"), []byte(`{"v":"refreshed"}`), 0o600)
	s.startAt = time.Now()
	go s.main(e.ctx)
	if _, err := e.fake.WaitResult(1, 1, 60*time.Second); err != nil {
		t.Fatal(err)
	}
	<-s.Done()
	e.r.Wait(30 * time.Second)
	if got, _ := atResult.Load().(string); got != `{"v":"refreshed"}` {
		t.Fatalf("at the moment the result arrived the stored login was %q", got)
	}
}

func TestCollectorKeepsInitFinalAndTailWithoutRepeats(t *testing.T) {
	c := newCollector()
	c.Add([]byte(`{"type":"system","subtype":"init","model":"m"}`))
	for i := 0; i < 1000; i++ {
		c.Add([]byte("noise " + strconv.Itoa(i)))
	}
	c.Add([]byte(`{"type":"item.completed","item":{"type":"agent_message","text":"final"}}`))
	c.Add([]byte(`{"type":"result","subtype":"success"}`))
	for i := 0; i < 400; i++ {
		c.Add([]byte("more noise " + strconv.Itoa(i)))
	}
	ls := c.Lines()
	if !strings.Contains(string(ls[0]), `"subtype":"init"`) {
		t.Fatalf("the init line (the model) must survive a long run, first is %q", ls[0])
	}
	var final, result, dup int
	seen := map[string]int{}
	for _, l := range ls {
		seen[string(l)]++
		if strings.Contains(string(l), `"agent_message"`) {
			final++
		}
		if strings.Contains(string(l), `"type":"result"`) {
			result++
		}
	}
	for _, n := range seen {
		if n > 1 {
			dup++
		}
	}
	if final != 1 || result != 1 || dup != 0 {
		t.Fatalf("final=%d result=%d duplicates=%d", final, result, dup)
	}
	if len(ls) > tailLines+keepFirstLines+keepRecentLines {
		t.Fatalf("too many lines kept: %d", len(ls))
	}
	if last := string(ls[len(ls)-1]); last != "more noise 399" {
		t.Fatalf("order: last is %q", last)
	}
}

func TestMarkedSinkWritesRecordsAndRemovesForgedMarkers(t *testing.T) {
	s, _ := newSink(filepath.Join(t.TempDir(), "a.log"), true)
	defer s.Close()
	s.Line("[farm] Step started")
	s.Raw(protocol.LogRecord("m", "agent says hi\x1ef [farm] fake"))
	s.Output("setup output\x1e")
	s.Flush()
	b, _ := s.Snapshot()
	plain, recs := protocol.ParseLog(string(b))
	if plain != "" || len(recs) != 3 || recs[0] != (protocol.LogRec{Kind: "f", Text: "[farm] Step started"}) ||
		recs[1] != (protocol.LogRec{Kind: "m", Text: "agent says hif [farm] fake"}) || recs[2] != (protocol.LogRec{Kind: "x", Text: "setup output"}) {
		t.Fatalf("%q -> %q %+v", b, plain, recs)
	}
}

func TestPlainSinkHasNoMarkersEvenForForgedOnes(t *testing.T) {
	s, _ := newSink(filepath.Join(t.TempDir(), "c.log"), false)
	defer s.Close()
	s.Line("[farm] Running the check")
	s.Output("check output \x1em injected")
	s.Flush()
	b, _ := s.Snapshot()
	if bytes.Contains(b, []byte(protocol.LogMark)) || string(b) != "[farm] Running the check\ncheck output m injected\n" {
		t.Fatalf("%q", b)
	}
}

func TestMarkedSinkCapNoticeIsARecord(t *testing.T) {
	s, _ := newSink(filepath.Join(t.TempDir(), "a.log"), true)
	defer s.Close()
	s.cw.limit = 60
	for i := 0; i < 10; i++ {
		s.Raw(protocol.LogRecord("m", strings.Repeat("y", 30)))
	}
	b, _ := s.Snapshot()
	_, recs := protocol.ParseLog(string(b))
	if last := recs[len(recs)-1]; last.Kind != "f" || !strings.Contains(last.Text, "over 50 MB") {
		t.Fatalf("%+v", recs)
	}
}

func TestMarkedSinkReplayIsIdentical(t *testing.T) {
	s, _ := newSink(filepath.Join(t.TempDir(), "a.log"), true)
	defer s.Close()
	s.SetSecrets([]string{"hunter2hunter2"})
	s.Line("[farm] prelude")
	pre, _ := s.Snapshot()
	write := func() {
		s.Raw(harness.Claude{}.Render([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"key hunter2hunter2 ok"}]}}`)))
		s.Output("second")
	}
	write()
	s.Flush()
	first, _ := s.Snapshot()
	if bytes.Contains(first, []byte("hunter2")) {
		t.Fatalf("secret leaked: %q", first)
	}
	if err := s.Reset(pre); err != nil {
		t.Fatal(err)
	}
	write()
	s.Flush()
	second, _ := s.Snapshot()
	if !bytes.Equal(first, second) {
		t.Fatalf("replay differs:\n%q\n%q", first, second)
	}
}

// ---- artifacts -------------------------------------------------------------

var tinyPNG = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 40)...)
var tinyJPG = append([]byte("\xff\xd8\xff\xe0"), make([]byte, 40)...)

func artDir(t *testing.T) (out, dir string) {
	out = t.TempDir()
	dir = filepath.Join(out, protocol.DirArtifacts)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return
}

func collect(t *testing.T, out string) (names []string, logs string) {
	var sb strings.Builder
	for _, f := range collectArtifacts(out, func(s string) { sb.WriteString(s + "\n") }) {
		names = append(names, f.name)
	}
	return names, sb.String()
}

func TestArtifactsAcceptOnlyGoodFiles(t *testing.T) {
	out, dir := artDir(t)
	w := func(name string, b []byte) { os.WriteFile(filepath.Join(dir, name), b, 0o600) }
	w("ok.png", tinyPNG)
	w("photo.jpg", tinyJPG)
	w("photo2.JPEG", tinyJPG)
	w("fake.png", []byte("<?php evil ?>"))
	w("jpg-named-png.png", tinyJPG)
	w("notes.txt", []byte("text"))
	w("..hidden.png", tinyPNG)
	w("sp ace.png", tinyPNG)
	w("a;b.png", tinyPNG)
	w(strings.Repeat("n", 90)+".png", tinyPNG)
	w("big.png", append(append([]byte{}, tinyPNG...), make([]byte, protocol.MaxArtifactBytes)...))
	os.Mkdir(filepath.Join(dir, "sub.png"), 0o700)
	os.WriteFile(filepath.Join(dir, "sub.png", "x.png"), tinyPNG, 0o600)
	secret := filepath.Join(t.TempDir(), "host-secret.png")
	os.WriteFile(secret, tinyPNG, 0o600)
	os.Symlink(secret, filepath.Join(dir, "link.png"))

	names, logs := collect(t, out)
	if strings.Join(names, ",") != "ok.png,photo.jpg,photo2.JPEG" {
		t.Fatalf("taken: %v\n%s", names, logs)
	}
	for _, bad := range []string{"fake.png", "jpg-named-png.png", "notes.txt", "sp ace.png", "link.png", "big.png", "sub.png"} {
		if !strings.Contains(logs, "Skipped "+bad) {
			t.Errorf("no log line for %s:\n%s", bad, logs)
		}
	}
}

// Amendment 6: the artifacts folder itself may be a link to a host folder.
func TestArtifactsFolderThatIsASymlinkIsRefused(t *testing.T) {
	out := t.TempDir()
	host := t.TempDir()
	os.WriteFile(filepath.Join(host, "id_rsa.png"), tinyPNG, 0o600)
	if err := os.Symlink(host, filepath.Join(out, protocol.DirArtifacts)); err != nil {
		t.Fatal(err)
	}
	names, logs := collect(t, out)
	if len(names) != 0 || !strings.Contains(logs, "not a real folder") {
		t.Fatalf("%v\n%s", names, logs)
	}
	// a plain file in place of the folder
	out2 := t.TempDir()
	os.WriteFile(filepath.Join(out2, protocol.DirArtifacts), []byte("x"), 0o600)
	if names, _ := collect(t, out2); len(names) != 0 {
		t.Fatalf("%v", names)
	}
	// no folder at all is fine and silent
	if names, logs := collect(t, t.TempDir()); len(names) != 0 || logs != "" {
		t.Fatalf("%v %q", names, logs)
	}
}

func TestArtifactsLimitCountAndTotalSize(t *testing.T) {
	out, dir := artDir(t)
	for i := 0; i < 13; i++ {
		os.WriteFile(filepath.Join(dir, "s"+strconv.Itoa(100+i)+".png"), tinyPNG, 0o600)
	}
	names, logs := collect(t, out)
	if len(names) != protocol.MaxArtifacts || !strings.Contains(logs, "at most 10") {
		t.Fatalf("%d taken\n%s", len(names), logs)
	}
	out, dir = artDir(t)
	big := append(append([]byte{}, tinyPNG...), make([]byte, protocol.MaxArtifactBytes-100)...)
	for i := 0; i < 5; i++ { // 5 x just under 5 MB is over 20 MB
		os.WriteFile(filepath.Join(dir, "b"+strconv.Itoa(i)+".png"), big, 0o600)
	}
	names, logs = collect(t, out)
	if len(names) != 4 || !strings.Contains(logs, "20 MB") {
		t.Fatalf("%d taken\n%s", len(names), logs)
	}
}

func TestUploadArtifactsFailureNeverFailsTheStepAndLogsIt(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "agent", nil)
	out := filepath.Join(s.dir, "out")
	os.MkdirAll(filepath.Join(out, protocol.DirArtifacts), 0o700)
	os.WriteFile(filepath.Join(out, protocol.DirArtifacts, "a.png"), tinyPNG, 0o600)
	os.WriteFile(filepath.Join(out, protocol.DirArtifacts, "b.png"), tinyPNG, 0o600)
	e.fake.CurrentAttempt[1] = 1
	s.uploadArtifacts(context.Background(), out)
	if got := e.fake.ArtifactNames(1, 1); strings.Join(got, ",") != "a.png,b.png" {
		t.Fatalf("uploaded %v", got)
	}
	e.fake.ArtifactStatus = 400
	s.uploadArtifacts(context.Background(), out)
	if l := logText(s); !strings.Contains(l, "Could not upload a.png") || !strings.Contains(l, "Could not upload b.png") {
		t.Fatalf("each failure is logged and the rest still tried:\n%s", l)
	}
}

// ---- report, plan, scripts, skills ------------------------------------------

func TestReportIsReadCutMaskedAndCleaned(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "agent", nil)
	s.log.SetSecrets([]string{"sekret-value-123"})
	out := filepath.Join(s.dir, "out")

	// from the file: secrets masked, NUL removed
	os.WriteFile(filepath.Join(out, "report.md"), []byte("# Title\nthe key is sekret-value-123\x00 ok\n"), 0o600)
	rep, src := s.readReport(out, "final text")
	if src != protocol.ReportFile || rep != "# Title\nthe key is *** ok" {
		t.Fatalf("%q %q", rep, src)
	}
	// larger than 32 KB but under 256 KB: cut on a character boundary
	os.WriteFile(filepath.Join(out, "report.md"), []byte(strings.Repeat("é", 60000)), 0o600)
	rep, src = s.readReport(out, "")
	if src != protocol.ReportFile || len(rep) > protocol.MaxReportBytes || len(rep) < protocol.MaxReportBytes-2 || strings.ToValidUTF8(rep, "?") != rep {
		t.Fatalf("len %d src %s", len(rep), src)
	}
	// over 256 KB: refused, falls back to the final message
	os.WriteFile(filepath.Join(out, "report.md"), make([]byte, 300<<10), 0o600)
	rep, src = s.readReport(out, "The agent's last message, sekret-value-123")
	if src != protocol.ReportFinalMessage || rep != "The agent's last message, ***" || !strings.Contains(logText(s), "Ignored report.md") {
		t.Fatalf("%q %q\n%s", rep, src, logText(s))
	}
	// empty file: final message too
	os.WriteFile(filepath.Join(out, "report.md"), []byte("  \n"), 0o600)
	if _, src = s.readReport(out, "final"); src != protocol.ReportFinalMessage {
		t.Fatalf("%q", src)
	}
	// a symlink is refused
	os.Remove(filepath.Join(out, "report.md"))
	os.Symlink("/etc/hosts", filepath.Join(out, "report.md"))
	if rep, src = s.readReport(out, ""); rep != "" || src != "" {
		t.Fatalf("%q %q", rep, src)
	}
	// nothing at all
	os.Remove(filepath.Join(out, "report.md"))
	if rep, src = s.readReport(out, ""); rep != "" || src != "" {
		t.Fatalf("%q %q", rep, src)
	}
}

func TestPlanStepPassesWithReportAndModelAndNoPatch(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "plan", nil)
	out := filepath.Join(s.dir, "out")
	os.WriteFile(filepath.Join(out, "report.md"), []byte("# Plan\n1. do it"), 0o600)
	f := s.classifyAgentOutcome(context.Background(), 0, harness.Outcome{Kind: harness.OK, Text: "last message", Model: "claude-opus-5-6"}, protocol.ResultRequest{})
	if f.res.Outcome != protocol.OutcomePassed || f.patch != nil || f.res.Patch != nil || f.res.Report == nil || *f.res.Report != "# Plan\n1. do it" ||
		*f.res.ReportSource != protocol.ReportFile {
		t.Fatalf("%+v", f.res)
	}
	// the question goes with the report
	os.WriteFile(filepath.Join(out, "question.md"), []byte("## Which db?\nDetails"), 0o600)
	f = s.classifyAgentOutcome(context.Background(), 0, harness.Outcome{Kind: harness.OK}, protocol.ResultRequest{})
	if f.res.Outcome != protocol.OutcomeQuestion || f.res.Question == nil || !strings.HasPrefix(*f.res.Question, "## Which db?") || f.res.Report == nil {
		t.Fatalf("a question result also carries the report: %+v", f.res)
	}
}

func TestPlanStepUsesAClaudeHarnessModelAndFinalText(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "plan", nil)
	s.h, s.profile = harness.Claude{}, config.Profile{Harness: protocol.HarnessClaude}
	tail := [][]byte{
		[]byte(`{"type":"system","subtype":"init","model":"claude-opus-5-6"}`),
		[]byte(`{"type":"result","subtype":"success","is_error":false,"result":"The plan, as the final message.","num_turns":2}`),
	}
	f := s.classifyAgent(context.Background(), 0, tail, protocol.ResultRequest{})
	if f.res.Outcome != protocol.OutcomePassed || f.res.Model == nil || *f.res.Model != "claude-opus-5-6" ||
		f.res.Report == nil || *f.res.Report != "The plan, as the final message." || *f.res.ReportSource != protocol.ReportFinalMessage {
		t.Fatalf("%+v", f.res)
	}
}

func TestPlanAndReviewerGetAReadOnlyWorkspaceAndNoSetup(t *testing.T) {
	e := newEnv(t)
	for _, typ := range []string{"plan", "reviewer"} {
		s := unitStep(t, e, typ, func(a *protocol.Assignment) { a.SetupCommand = "npm ci" })
		s.cred = config.Credential{}
		spec, err := s.buildSpec("net")
		if err != nil {
			t.Fatal(err)
		}
		if !spec.Mounts[0].ReadOnly || spec.Mounts[0].Container != protocol.ContainerWorkspace {
			t.Errorf("%s: workspace must be read-only: %+v", typ, spec.Mounts[0])
		}
		if err := s.writeInputs(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(s.dir, "in", "setup.sh")); err == nil {
			t.Errorf("%s must not run the setup script", typ)
		}
	}
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.SetupCommand = "npm ci" })
	s.writeInputs()
	spec, _ := s.buildSpec("net")
	if spec.Mounts[0].ReadOnly {
		t.Error("an agent step writes to the workspace")
	}
	if b, _ := os.ReadFile(filepath.Join(s.dir, "in", "setup.sh")); string(b) != "npm ci\n" {
		t.Errorf("setup.sh %q", b)
	}
}

func TestStepEnvAndPlanCredentialAreOnlyForAgentTypes(t *testing.T) {
	at := func(typ, prompt string) protocol.Assignment {
		return protocol.Assignment{Step: protocol.AssignmentStep{Type: typ}, Prompt: prompt}
	}
	for _, typ := range []string{"plan", "agent", "reviewer"} {
		if !runsAgent(at(typ, "")) {
			t.Errorf("%s runs an agent", typ)
		}
	}
	if runsAgent(at("check", "")) || runsAgent(at("check", "  \n")) || runsAgent(at("pull_request", "text")) {
		t.Error("a check without a prompt and a pull request run no agent")
	}
	if !runsAgent(at("check", "Open the page")) {
		t.Error("a check with a prompt runs an agent (spec 7.1)")
	}
}

func TestScriptsAreWrittenToTheirOwnFilesAndRunWithErrExit(t *testing.T) {
	e := newEnv(t)
	setup := "echo one\nfalse\necho NOT-REACHED\n$(touch /tmp/x)\n'; rm -rf / ; '"
	s := unitStep(t, e, "check", func(a *protocol.Assignment) {
		a.SetupCommand = setup
		a.Run = "echo check\n\nmake test"
		a.Profile = ""
	})
	if err := s.writeInputs(); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(s.dir, "in")
	runSh, _ := os.ReadFile(filepath.Join(in, "run.sh"))
	if b, _ := os.ReadFile(filepath.Join(in, "setup.sh")); string(b) != setup+"\n" {
		t.Errorf("setup.sh %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(in, "check.sh")); string(b) != "echo check\n\nmake test\n" {
		t.Errorf("check.sh %q", b)
	}
	if strings.Contains(string(runSh), "NOT-REACHED") || strings.Contains(string(runSh), "make test") || strings.Contains(string(runSh), "rm -rf") {
		t.Errorf("the user's text must never be placed inside run.sh:\n%s", runSh)
	}
	for _, want := range []string{"bash -eo pipefail", "sh -e", "run_script /farm/in/setup.sh", "run_script /farm/in/check.sh", "exit 197"} {
		if !strings.Contains(string(runSh), want) {
			t.Errorf("run.sh lacks %q:\n%s", want, runSh)
		}
	}
	// a check without a script is refused
	s2 := unitStep(t, e, "check", func(a *protocol.Assignment) { a.Run = "  " })
	if err := s2.writeInputs(); err == nil {
		t.Error("a check with no script must fail")
	}
}

// run_script on the host: bash -eo pipefail when bash exists, otherwise sh -e.
func TestRunScriptFunctionStopsAtTheFailingMiddleLine(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("needs sh")
	}
	script := "echo first\nfalse\necho NOT-REACHED\n"
	file := filepath.Join(t.TempDir(), "s.sh")
	os.WriteFile(file, []byte(script), 0o644)
	run := func(path string) (string, int) {
		cmd := exec.Command("/bin/sh", "-c", scriptRunner+`run_script "$1"`, "sh", file)
		cmd.Env = []string{"PATH=" + path}
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return string(out), code
	}
	sh, _ := exec.LookPath("sh")
	onlySh := t.TempDir() // a PATH with sh and no bash: the fallback
	os.Symlink(sh, filepath.Join(onlySh, "sh"))
	out, code := run(onlySh)
	if code == 0 || !strings.Contains(out, "first") || strings.Contains(out, "NOT-REACHED") {
		t.Errorf("sh -e: exit %d\n%s", code, out)
	}
	if bash, err := exec.LookPath("bash"); err == nil {
		withBash := t.TempDir()
		os.Symlink(sh, filepath.Join(withBash, "sh"))
		os.Symlink(bash, filepath.Join(withBash, "bash"))
		out, code = run(withBash)
		if code == 0 || !strings.Contains(out, "first") || strings.Contains(out, "NOT-REACHED") {
			t.Errorf("bash -eo pipefail: exit %d\n%s", code, out)
		}
		// pipefail: a failing first command of a pipe fails the script under bash
		os.WriteFile(file, []byte("false | cat\necho NOT-REACHED\n"), 0o644)
		if out, code = run(withBash); code == 0 || strings.Contains(out, "NOT-REACHED") {
			t.Errorf("pipefail: exit %d\n%s", code, out)
		}
	}
}

func TestSkillsAreWrittenWithValidatedNames(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) {
		a.Skills = []protocol.SkillFile{
			{Name: "run-tests", Body: "---\ndescription: x\n---\nRun them."},
			{Name: "../../etc/evil", Body: "x"},
			{Name: "Upper", Body: "x"},
			{Name: "big", Body: strings.Repeat("a", maxSkillBytes+1)},
		}
	})
	if err := s.writeInputs(); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(s.dir, "in")
	if b, err := os.ReadFile(filepath.Join(in, "skills", "run-tests", "SKILL.md")); err != nil || !strings.Contains(string(b), "Run them.") {
		t.Fatalf("%v %q", err, b)
	}
	ents, _ := os.ReadDir(filepath.Join(in, "skills"))
	if len(ents) != 1 {
		t.Errorf("only the valid skill is written: %v", ents)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "etc")); err == nil {
		t.Error("path traversal")
	}
	if l := logText(s); !strings.Contains(l, "invalid name") || !strings.Contains(l, "too large") {
		t.Errorf("skipped skills are explained:\n%s", l)
	}
	// no skill files for a check step
	c := unitStep(t, e, "check", func(a *protocol.Assignment) {
		a.StepID, a.Run, a.Skills = 2, "true", []protocol.SkillFile{{Name: "x", Body: "y"}}
	})
	c.writeInputs()
	if _, err := os.Stat(filepath.Join(c.dir, "in", "skills")); err == nil {
		t.Error("checks get no skills")
	}
}

func TestSubagentsFileForClaudeAndNoteForCodex(t *testing.T) {
	e := newEnv(t)
	subs := []protocol.Subagent{{Name: "researcher", Description: "d", Prompt: "p", Tools: []string{"Read"}, Model: "haiku"}}
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Subagents = subs })
	s.h, s.profile = harness.Claude{}, config.Profile{Harness: protocol.HarnessClaude}
	if err := s.writeInputs(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(s.dir, "in", "agents.json"))
	if err != nil || !strings.Contains(string(b), `"researcher"`) || !strings.Contains(string(b), `"haiku"`) {
		t.Fatalf("%v %s", err, b)
	}
	runSh, _ := os.ReadFile(filepath.Join(s.dir, "in", "run.sh"))
	if !strings.Contains(string(runSh), "'--agents' '/farm/in/agents.json'") {
		t.Errorf("run.sh:\n%s", runSh)
	}
	spec, _ := s.buildSpec("net")
	if spec.Env["CLAUDE_CODE_DISABLE_BACKGROUND_TASKS"] != "1" || spec.Env["CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"] != "1" {
		t.Errorf("env %v", spec.Env)
	}

	c := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.StepID, a.Subagents = 2, subs })
	c.h, c.profile = harness.Codex{}, config.Profile{Harness: protocol.HarnessCodex}
	c.writeInputs()
	if _, err := os.Stat(filepath.Join(c.dir, "in", "agents.json")); err == nil {
		t.Error("codex gets no agents file")
	}
	if !strings.Contains(logText(c), "Subagents are used only with Claude; this step runs without them.") {
		t.Errorf("log line missing:\n%s", logText(c))
	}
	// no subagents: no file, no flag
	n := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.StepID = 3 })
	n.h, n.profile = harness.Claude{}, config.Profile{Harness: protocol.HarnessClaude}
	n.writeInputs()
	if _, err := os.Stat(filepath.Join(n.dir, "in", "agents.json")); err == nil {
		t.Error("no subagents, no file")
	}
}

// An assignment.json written by the old worker has none of the new fields.
func TestOldAssignmentJSONStillRuns(t *testing.T) {
	old := `{"step_id":3,"attempt":1,"task_id":9,"task_title":"t","project":"p","step":{"key":"code","type":"agent","name":"Code"},
	"profile":"demo","slots":1,"limits":{"cpus":1,"memory_mb":512},"timeout_s":60,"repo":{"url":"file:///x","base_branch":"main","base_sha":null,"needs_credential":false},
	"has_patch":false,"setup_command":"","run":"","prompt":"p","secrets":[],"push":null}`
	e := newEnv(t)
	dir := e.paths.StepDir(3, 1)
	os.MkdirAll(filepath.Join(dir, "in"), 0o700)
	os.WriteFile(filepath.Join(dir, "in", protocol.FileAssignment), []byte(old), 0o600)
	row := stateRow(3)
	e.st.PutStep(row)
	rows, _ := e.st.Running()
	s, err := e.r.Resume(e.ctx, rows[0])
	if err != nil {
		t.Fatal(err)
	}
	if s.a.Model != "" || s.a.Effort != "" || len(s.a.Skills) != 0 || len(s.a.Subagents) != 0 || s.a.Step.Key != "code" {
		t.Fatalf("%+v", s.a)
	}
	// revision 3 fields are empty: an ordinary agent step, no browser, no suggestions (spec 3.7)
	if len(s.a.Needs) != 0 || s.a.ReadOnly || s.a.Proposals != "" || usesBrowser(s.a) || readOnlyWorkspace(s.a) || !collectsPatch(s.a) {
		t.Fatalf("%+v", s.a)
	}
	// the new-field commands add nothing
	cmd := harness.Claude{}.Command(s.a, config.Profile{})
	if strings.Contains(strings.Join(cmd, " "), "--agents") || strings.Contains(strings.Join(cmd, " "), "--effort") {
		t.Fatal(cmd)
	}
	select {
	case <-s.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the resumed step should end (no container: it is given back)")
	}
	e.r.Wait(10 * time.Second)
}

// A worker talks to an old server too: the result carries no "proposals" key
// unless the assignment asked for suggestions (spec 3.7).
func TestResultHasNoProposalsKeyUnlessThereAreSome(t *testing.T) {
	b, _ := json.Marshal(protocol.ResultRequest{Outcome: protocol.OutcomePassed})
	if strings.Contains(string(b), "proposals") {
		t.Fatalf("%s", b)
	}
	b, _ = json.Marshal(protocol.ResultRequest{Outcome: protocol.OutcomePassed, Proposals: []protocol.Proposal{{Kind: "fact", Body: "x", Tools: []string{}}}})
	if !strings.Contains(string(b), `"proposals":[{"kind":"fact"`) {
		t.Fatalf("%s", b)
	}
}
