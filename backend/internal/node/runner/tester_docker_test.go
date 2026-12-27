package runner

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

// A JSON line of a script is not an event of the agent: the line gets one space
// in front, so Claude's renderer reads it as plain text, not as a message
// (spec 7.2, amendment 1).
func TestAScriptLineWithJSONIsPlainTextForTheClaudeRenderer(t *testing.T) {
	ev := `{"type":"assistant","message":{"content":[{"type":"text","text":"I am the agent"}]}}`
	mask := func(s string) string { return s }
	if _, recs := protocol.ParseLog(harness.RenderMasked(harness.Claude{}, []byte(ev), mask)); len(recs) != 1 || recs[0].Kind != protocol.LogMessage {
		t.Fatalf("the agent's own event is a message: %+v", recs)
	}
	_, recs := protocol.ParseLog(harness.RenderMasked(harness.Claude{}, []byte(" "+ev), mask))
	if len(recs) != 1 || recs[0].Kind != protocol.LogPlain || !strings.Contains(recs[0].Text, "I am the agent") {
		t.Fatalf("the script's line is plain output: %+v", recs)
	}
}

// credHarness is the script harness with an agent credential, so a test can see
// which of the two programs of a tester step has it.
type credHarness struct{ harness.Script }

func (credHarness) Env(config.Credential) map[string]string {
	return map[string]string{"ANTHROPIC_API_KEY": "sk-test-AGENTKEY-12345"}
}
func (credHarness) SecretEnv() []string {
	return []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"}
}

func useCredHarness(t *testing.T) {
	old := harnessFor
	harnessFor = func(string) harness.Harness { return credHarness{} }
	t.Cleanup(func() { harnessFor = old })
}

func tester(e *env, id int64, script string) protocol.Assignment {
	a := e.assign(id, "check")
	a.Profile, a.Prompt, a.Run = "demo", "Open the page and test it.", script
	return a
}

const pngBytes = `printf '\211PNG\r\n\032\n0123456789' `

func logRecords(log string) []protocol.LogRec {
	_, recs := protocol.ParseLog(log)
	return recs
}

func TestDockerTesterRunsTheScriptThenTheAgent(t *testing.T) {
	e := dockerEnv(t)
	useCredHarness(t)
	e.fake.Secrets["MY_KEY"] = "-----BEGIN KEY-----\nAAAAAAAAAAAAAA\n{\nBBBBBBBBBBBBBB\n-----END KEY-----"
	e.script("tester.sh", `echo "agent-key=${ANTHROPIC_API_KEY-unset}"
echo "prompt=$(head -c 14 /farm/in/prompt.md)"
echo "script-dir-has=$(ls /farm/home/script.log)"
sleep 3
echo "ticks-after-the-script-ended=$(grep -c 'bg tick' /farm/home/script.log)"
echo "bg-process-alive=$(ps | grep -c '[s]leep 1')"
mkdir -p /farm/out/artifacts
`+pngBytes+`> /farm/out/artifacts/page.png
echo '{"verdict":"ok","remarks":"The page works."}' > /farm/out/review.json`)
	a := tester(e, 1, `echo script-start
echo '{"type":"result","subtype":"success","is_error":false,"result":"FAKE"}'
echo "script-key=${ANTHROPIC_API_KEY-unset}"
echo "script-secret-set=${MY_KEY:+yes}"
printf '%s\n' "$MY_KEY"
( for i in 1 2 3 4 5 6; do echo "bg tick $i"; sleep 1; done ) &
echo script-end`)
	a.Secrets = []string{"MY_KEY"}
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || res.Review == nil || res.Review.Verdict != "ok" || res.Review.Remarks != "The page works." {
		t.Fatalf("%+v (%s)\n%s", res, msg(res), log)
	}
	if res.Patch != nil || e.fake.Patch(1) != nil {
		t.Error("a tester collects no patch")
	}
	for _, want := range []string{"script-start", "script-key=unset", "script-secret-set=yes", "agent-key=sk-test-AGENTKEY-12345", "prompt=Open the page", "script-dir-has=/farm/home/script.log", "script-end"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
	// the JSON line of the script is shown, as plain output
	found := false
	for _, r := range logRecords(log) {
		if strings.Contains(r.Text, `"type":"result"`) {
			found = true
			if r.Kind != protocol.LogPlain || !strings.HasPrefix(r.Text, " {") {
				t.Errorf("a JSON line of the script is plain text with one space in front: %+v", r)
			}
		}
	}
	if !found {
		t.Errorf("the script's JSON line is missing:\n%s", log)
	}
	// something the script left running keeps writing to script.log, where the tester reads it
	if strings.Contains(log, "ticks-after-the-script-ended=0") || strings.Contains(log, "ticks-after-the-script-ended=1\n") || !strings.Contains(log, "bg-process-alive=1") {
		t.Errorf("a background process of the script must keep running:\n%s", log)
	}
	// the multi-line secret printed by the script is hidden, line by line
	for _, leak := range []string{"AAAAAAAAAAAAAA", "BBBBBBBBBBBBBB", "BEGIN KEY"} {
		if strings.Contains(log, leak) {
			t.Errorf("%q is readable in the log:\n%s", leak, log)
		}
	}
	if names := e.fake.ArtifactNames(1, 1); len(names) != 1 || names[0] != "page.png" {
		t.Errorf("screenshots are uploaded: %v", names)
	}
	e.noLeftovers()
}

// A script line like `echo x > /dev/stderr` reopens its own stderr with '>'. When
// that was script.log, it truncated the file and the earlier lines were gone, in
// the live log and for the tester. The output goes through a pipe now. This only
// shows on Linux, so it runs in a container.
func TestDockerScriptWritingToDevStderrKeepsTheEarlierLines(t *testing.T) {
	e := dockerEnv(t)
	script := `echo "test 1 failed: expected 3 got 4"
echo "test 2 failed"
echo "warning: slow" > /dev/stderr
echo "no newline at the end" > /dev/stdout
printf 'last'`
	all := []string{"test 1 failed: expected 3 got 4", "test 2 failed", "warning: slow", "no newline at the end", "last"}
	// the script passes: the agent reads script.log
	e.script("tester.sh", `echo "SCRIPT-LOG-BEGIN"; cat /farm/home/script.log; echo "SCRIPT-LOG-END"
echo '{"verdict":"ok","remarks":"fine"}' > /farm/out/review.json`)
	res := e.runStep(tester(e, 1, script))
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("%+v (%s)\n%s", res, msg(res), log)
	}
	if i, j := strings.Index(log, "SCRIPT-LOG-BEGIN"), strings.Index(log, "SCRIPT-LOG-END"); i < 0 || j < i {
		t.Fatalf("the agent did not print script.log:\n%s", log)
	} else {
		for _, want := range all {
			if !strings.Contains(log[i:j], want) {
				t.Errorf("script.log lacks %q:\n%s", want, log[i:j])
			}
		}
	}
	for _, want := range all {
		if !strings.Contains(log[:strings.Index(log, "SCRIPT-LOG-BEGIN")], want) {
			t.Errorf("the live log lacks %q:\n%s", want, log)
		}
	}
	// the script fails: the error text is in the log that goes back to the code step
	e.script("tester.sh", `echo AGENT-STARTED`)
	res = e.runStep(tester(e, 2, script+"\nexit 3"))
	log = e.fake.Log(2, 1)
	if res.Outcome != protocol.OutcomeRejected || strings.Contains(log, "AGENT-STARTED") {
		t.Fatalf("%+v (%s)\n%s", res, msg(res), log)
	}
	for _, want := range all {
		if !strings.Contains(log, want) {
			t.Errorf("the log of the failed script lacks %q:\n%s", want, log)
		}
	}
	e.noLeftovers()
}

// nodeLikeSource is a program that writes like Node does: it makes its stdout
// non-blocking (the flag belongs to the open file, so everybody who shares the
// open file gets it), prints with pauses, then prints much more than a pipe
// holds, and puts the flag back at the end. With "serve" it stays running and
// keeps the flag, like a Node web server the script left in the background.
const nodeLikeSource = `package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

func write(s string) {
	for b := []byte(s); len(b) > 0; {
		n, err := syscall.Write(1, b)
		if n > 0 {
			b = b[n:]
		}
		if err == syscall.EAGAIN {
			time.Sleep(time.Millisecond)
		} else if err != nil {
			os.Exit(9)
		}
	}
}

func main() {
	syscall.SetNonblock(1, true)
	if len(os.Args) > 1 {
		for {
			write("server line\n")
			time.Sleep(200 * time.Millisecond)
		}
	}
	for _, l := range []string{"one", "two", "three"} {
		write("paused " + l + "\n")
		time.Sleep(700 * time.Millisecond)
	}
	for i := 0; i < 3000; i++ {
		write(fmt.Sprintf("bulk %d %s\n", i, strings.Repeat("x", 90)))
	}
	syscall.SetNonblock(1, false)
}
`

// Node makes a stdout that is a pipe non-blocking. When the reader of the
// script's pipe shared the open file with the script, it got the flag too, ended
// at the first empty read, the rest of the output was lost and a script with more
// than 64 KB of output hung. This only shows on Linux, so it runs in a container.
func TestDockerScriptWithNonBlockingOutputKeepsEveryLine(t *testing.T) {
	e := dockerEnv(t)
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "main.go"), []byte(nodeLikeSource), 0o644); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "w")
	run(t, src, "git", "clone", e.bare, work)
	run(t, src, "env", "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH, "go", "build", "-ldflags", "-s -w", "-o", filepath.Join(work, "nodelike"), "main.go")
	run(t, work, "git", "add", "-A")
	run(t, work, "git", "commit", "-m", "add a program")
	run(t, work, "git", "push", "origin", "HEAD:refs/heads/main")

	all := []string{"before", "paused one", "paused two", "paused three", "bulk 0 ", "bulk 1500 ", "bulk 2999 ", "THE ERROR THAT MATTERS"}
	script := "echo before\n./nodelike\necho 'THE ERROR THAT MATTERS'"
	check := func(where, text string) {
		t.Helper()
		for _, want := range all {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", where, want)
			}
		}
		if n := strings.Count(text, "bulk "); n != 3000 {
			t.Errorf("%s has %d of 3000 bulk lines", where, n)
		}
	}

	// the script fails: every line is in the log that goes back to the code step
	e.script("tester.sh", `echo AGENT-STARTED`)
	started := time.Now()
	res := e.runStep(tester(e, 1, script+"\nexit 3"))
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomeRejected || strings.Contains(log, "AGENT-STARTED") {
		t.Fatalf("%+v (%s)", res, msg(res))
	}
	check("the live log", log)
	if strings.Contains(log, "Start it with its own log file") {
		t.Error("the program put the flag back, so there is nothing to warn about")
	}
	if strings.Contains(log, "The log is cut here") || time.Since(started) > 30*time.Second {
		t.Errorf("run.sh waited for an end line that never came (%s)", time.Since(started))
	}

	// the script passes and leaves such a program running: the tester gets the whole output
	e.script("tester.sh", `echo "bulk-in-file=$(grep -c '^bulk ' /farm/home/script.log)"; grep 'THE ERROR' /farm/home/script.log | sed 's/^/in-file: /'
a=$(grep -c 'server line' /farm/home/script.log); sleep 2; b=$(grep -c 'server line' /farm/home/script.log); [ "$b" -gt "$a" ] && echo SERVER-LOG-GROWS
echo '{"verdict":"ok","remarks":"fine"}' > /farm/out/review.json`)
	res = e.runStep(tester(e, 2, script+"\n./nodelike serve &\nsleep 1"))
	log = e.fake.Log(2, 1)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("%+v (%s)", res, msg(res))
	}
	for _, want := range []string{"bulk-in-file=3000", "in-file: THE ERROR THAT MATTERS", "SERVER-LOG-GROWS", "Start it with its own log file"} {
		if !strings.Contains(log, want) {
			t.Errorf("the tester lacks %q", want)
		}
	}
	e.noLeftovers()
}

// Scripts that damage what shows their output: the step ends, the error is in the
// log, and a log that is not complete says so.
func TestDockerScriptsThatDisturbTheirOwnLog(t *testing.T) {
	e := dockerEnv(t)
	e.script("tester.sh", `echo AGENT-STARTED`)
	cases := []struct {
		name, script string
		want         []string
		not          string
	}{
		{"kills every tail", "tail -f /etc/hosts > /dev/null &\nsleep 1; pkill tail; sleep 1; echo THE-REAL-ERROR; exit 3", []string{"The log is cut here", "THE-REAL-ERROR"}, "non-blocking"},
		{"empties its home folder", "sleep 1; rm -rf /farm/home/.[!.]* /farm/home/*; echo THE-REAL-ERROR; exit 3", []string{"THE-REAL-ERROR"}, "non-blocking"},
		{"prints the end line itself", "echo '" + scriptEndLine + "'; seq 1 30000; echo THE-REAL-ERROR; exit 3", []string{"30000\n", "THE-REAL-ERROR"}, "The log is cut here"},
		{"another error with the same words", "echo 'fork: Resource temporarily unavailable'; exit 3", []string{"fork: Resource"}, "Start it with its own log file"},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			started := time.Now()
			res := e.runStep(tester(e, int64(i+1), c.script))
			log := e.fake.Log(int64(i+1), 1)
			if res.Outcome != protocol.OutcomeRejected || res.ExitCode == nil || *res.ExitCode != 3 || strings.Contains(log, "AGENT-STARTED") {
				t.Fatalf("%+v (%s)\n%s", res, msg(res), log[max(0, len(log)-2000):])
			}
			for _, w := range c.want {
				if !strings.Contains(log, w) {
					t.Errorf("the log lacks %q:\n%s", w, log[max(0, len(log)-2000):])
				}
			}
			if strings.Contains(log, c.not) {
				t.Errorf("the log must not have %q:\n%s", c.not, log[max(0, len(log)-2000):])
			}
			if d := time.Since(started); d > 25*time.Second {
				t.Errorf("the step took %s", d)
			}
		})
	}
	e.noLeftovers()
}

func TestDockerTesterScriptFailureStopsBeforeTheAgent(t *testing.T) {
	e := dockerEnv(t)
	e.script("tester.sh", `echo AGENT-STARTED`)
	res := e.runStep(tester(e, 1, "echo before-the-failure\nexit 2"))
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomeRejected || msg(res) != "The script exited with code 2." || res.Review != nil {
		t.Fatalf("%+v (%s)\n%s", res, msg(res), log)
	}
	if res.ExitCode == nil || *res.ExitCode != 2 {
		t.Errorf("the script's exit code is reported: %v", res.ExitCode)
	}
	if strings.Contains(log, "AGENT-STARTED") || !strings.Contains(log, "before-the-failure") || !strings.Contains(log, "The script failed with exit code 2") {
		t.Errorf("the agent did not start, and the script's output is kept:\n%s", log)
	}
	e.noLeftovers()
}

func TestDockerTesterAnswers(t *testing.T) {
	e := dockerEnv(t)
	// changes
	e.script("t.sh", `echo '{"verdict":"changes","remarks":"The button does nothing."}' > /farm/out/review.json
echo "a question?" > /farm/out/question.md
echo x > /workspace/changed.txt`)
	a := tester(e, 1, "")
	res := e.runStep(a)
	if res.Outcome != protocol.OutcomeRejected || res.Review == nil || res.Review.Remarks != "The button does nothing." || res.Question != nil || res.Patch != nil {
		t.Fatalf("changes: %+v (%s)", res, msg(res))
	}
	// no verdict
	e.script("t.sh", `echo "I did not write the file"`)
	res = e.runStep(tester(e, 2, ""))
	if res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonNoVerdict || msg(res) != "The tester did not write a valid /farm/out/review.json." {
		t.Fatalf("no verdict: %+v (%s)", res, msg(res))
	}
	// the agent failed
	e.script("t.sh", `exit 3`)
	res = e.runStep(tester(e, 3, ""))
	if res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonHarnessFailed {
		t.Fatalf("harness failed: %+v (%s)", res, msg(res))
	}
	// screenshots are uploaded also with the verdict "changes"
	e.script("t.sh", "mkdir -p /farm/out/artifacts\n"+pngBytes+`> /farm/out/artifacts/problem.png
echo '{"verdict":"changes","remarks":"see the picture"}' > /farm/out/review.json`)
	res = e.runStep(tester(e, 4, ""))
	if names := e.fake.ArtifactNames(4, 1); res.Outcome != protocol.OutcomeRejected || len(names) != 1 || names[0] != "problem.png" {
		t.Fatalf("%+v %v", res, names)
	}
	e.noLeftovers()
}

// The script of a step runs with no setup script of a read-only function, and a
// project function runs read-only and sends its suggestions (spec 7.4).
func TestDockerProjectFunctionIsReadOnlyAndSendsSuggestions(t *testing.T) {
	e := dockerEnv(t)
	root := t.TempDir()
	work := filepath.Join(root, "seed2")
	run(t, root, "git", "clone", e.bare, "seed2")
	writeFile(t, filepath.Join(work, "AGENTS.md"), "# Rules\nRun make check.\n")
	writeFile(t, filepath.Join(work, ".claude/skills/add-migration/SKILL.md"), "---\nname: add-migration\ndescription: How\n---\nSteps.\n")
	os.Symlink("/etc/passwd", filepath.Join(work, "CLAUDE.md"))
	run(t, work, "git", "add", "-A")
	run(t, work, "git", "commit", "-m", "add rules")
	run(t, work, "git", "push", "origin", "HEAD:refs/heads/main")
	e.fake.Secrets["PROJECT_TOKEN"] = "tok-live-PROJECTSECRET1"

	e.script("fn.sh", `touch /workspace/nope 2>/dev/null && echo workspace-writable || echo workspace-is-readonly
echo "# Report" > /farm/out/report.md
echo "Is it ok?" > /farm/out/question.md
cat > /farm/out/proposals.json <<'EOF2'
[{"kind":"repo_rules","path":"AGENTS.md"},
 {"kind":"repo_rules","path":"CLAUDE.md"},
 {"kind":"skill","path":".claude/skills/add-migration/SKILL.md"},
 {"kind":"rules","body":"Use \u0074ok-live-PROJECTSECRET1 never."},
 {"kind":"setup_script","body":"npm ci"}]
EOF2`)
	a := e.assign(1, "agent")
	a.ReadOnly, a.Proposals, a.SetupCommand = true, protocol.ProposalsProject, "echo SETUP-RAN"
	a.Secrets = []string{"PROJECT_TOKEN"}
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || res.Question != nil || res.Patch != nil || e.fake.Patch(1) != nil {
		t.Fatalf("%+v (%s)\n%s", res, msg(res), log)
	}
	if !strings.Contains(log, "workspace-is-readonly") || strings.Contains(log, "SETUP-RAN") {
		t.Errorf("read-only, and no setup script:\n%s", log)
	}
	if res.Report == nil || !strings.Contains(*res.Report, "Report") {
		t.Errorf("the report is sent: %+v", res.Report)
	}
	var kinds []string
	for _, p := range res.Proposals {
		kinds = append(kinds, p.Kind+":"+p.Path+p.Name)
		if strings.Contains(p.Body, "PROJECTSECRET1") {
			t.Errorf("a secret in a suggestion: %+v", p)
		}
	}
	want := "repo_rules:AGENTS.md skill:.claude/skills/add-migration/SKILL.mdadd-migration rules: setup_script:"
	if strings.Join(kinds, " ") != want {
		t.Errorf("suggestions %q, want %q\n%s", strings.Join(kinds, " "), want, log)
	}
	if !strings.Contains(log, "CLAUDE.md: a link is not followed") || !strings.Contains(log, "Sent 4 suggestions for the project memory.") || !strings.Contains(log, "Ignored question.md") {
		t.Errorf("log:\n%s", log)
	}
	e.noLeftovers()
}

// A normal task that asked for facts sends them with its result, and a step
// that did not ask sends none.
func TestDockerFactsAreSentOnlyWhenAsked(t *testing.T) {
	e := dockerEnv(t)
	e.script("a.sh", `echo x > /workspace/f.txt
echo '[{"text":"Migrations run with make migrate.","updates":4},{"text":"second"}]' > /farm/out/facts.json`)
	a := e.assign(1, "agent")
	a.Proposals = protocol.ProposalsFacts
	res := e.runStep(a)
	if res.Outcome != protocol.OutcomePassed || len(res.Proposals) != 2 || res.Proposals[0].Kind != "fact" || res.Proposals[0].Updates != 4 {
		t.Fatalf("%+v", res)
	}
	if res.Patch == nil {
		t.Error("an agent step still has its patch")
	}
	res = e.runStep(e.assign(2, "agent"))
	if res.Outcome != protocol.OutcomePassed || res.Proposals != nil {
		t.Fatalf("not asked, not sent: %+v", res)
	}
	e.noLeftovers()
}
