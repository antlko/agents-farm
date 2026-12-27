package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

// What the worker does for every step type and every value of `workspace`:
// the mount, the setup script and the patch. "" comes from an
// old server and means the rules of revision 3.
func TestWorkspaceSetupAndPatchForEveryValue(t *testing.T) {
	e := newEnv(t)
	type want struct{ readOnly, patch bool }
	table := map[string]map[string]want{
		"plan":     {"read": {true, false}, "scratch": {false, false}, "": {true, false}},
		"agent":    {"read": {true, false}, "scratch": {false, false}, "keep": {false, true}, "": {false, true}},
		"reviewer": {"read": {true, false}, "scratch": {false, false}, "": {true, false}},
		"check":    {"read": {true, false}, "scratch": {false, false}, "": {false, false}},
	}
	id := int64(0)
	for typ, values := range table {
		values["something new"] = want{true, false} // unknown: the careful choice
		for value, w := range values {
			for _, function := range []bool{false, true} {
				id++ // its own folder
				s := unitStep(t, e, typ, func(a *protocol.Assignment) {
					a.StepID, a.SetupCommand, a.Workspace, a.Prompt = id, "npm ci", value, "look"
					a.ReadOnly = function
				})
				if function {
					w = want{true, false} // read_only wins over everything
				}
				if err := s.writeInputs(); err != nil {
					t.Fatal(err)
				}
				spec, err := s.buildSpec("net")
				if err != nil {
					t.Fatal(err)
				}
				_, serr := os.Stat(filepath.Join(s.dir, "in", "setup.sh"))
				name := typ + " with workspace " + value
				if spec.Mounts[0].Container != protocol.ContainerWorkspace || spec.Mounts[0].ReadOnly != w.readOnly {
					t.Errorf("%s: mounted read-only %v", name, spec.Mounts[0].ReadOnly)
				}
				if (serr == nil) == w.readOnly {
					t.Errorf("%s: the setup script runs exactly when the workspace can be written", name)
				}
				if collectsPatch(s.a) != w.patch {
					t.Errorf("%s: patch %v", name, collectsPatch(s.a))
				}
			}
		}
	}
}

// The verdict is removed before the agent starts whenever the author's code could
// have run before it: always for a tester, for a reviewer that may write.
func TestTheVerdictFileIsRemovedBeforeTheAgent(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		typ, workspace string
		want           bool
	}{{"check", "", true}, {"check", "scratch", true}, {"check", "read", true}, {"reviewer", "", false}, {"reviewer", "read", false}, {"reviewer", "scratch", true}, {"agent", "keep", false}} {
		s := unitStep(t, e, c.typ, func(a *protocol.Assignment) { a.Workspace, a.Prompt, a.SetupCommand = c.workspace, "look", "npm ci" })
		sh := runShOf(t, s)
		if strings.Contains(sh, "rm -f /farm/out/review.json\nexec ") != c.want {
			t.Errorf("%s %q:\n%s", c.typ, c.workspace, sh)
		}
	}
}

func TestAReviewerThatMayWriteNeedsACleanEnd(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		workspace string
		out       harness.Outcome
		exit      int
		want      string
	}{
		{"scratch", harness.Outcome{Kind: harness.OK}, 0, protocol.OutcomePassed},
		{"scratch", harness.Outcome{Kind: harness.OK}, 3, protocol.OutcomeError},
		{"scratch", harness.Outcome{Kind: harness.Failed, Message: "it broke"}, 1, protocol.OutcomeError},
		{"read", harness.Outcome{Kind: harness.Failed, Message: "it broke"}, 1, protocol.OutcomePassed}, // as before: nobody else could write the file
	} {
		s := unitStep(t, e, "reviewer", func(a *protocol.Assignment) { a.Workspace = c.workspace })
		out := filepath.Join(s.dir, "out")
		writeFile(t, filepath.Join(out, "review.json"), `{"verdict":"ok","remarks":"planted"}`)
		f := s.classifyReview(out, c.out, protocol.ResultRequest{ExitCode: intp(c.exit)}, "reviewer")
		if f.res.Outcome != c.want || (c.want == protocol.OutcomeError && (f.res.Review != nil || *f.res.ReasonCode != protocol.ReasonHarnessFailed)) {
			t.Errorf("%+v: %+v", c, f.res)
		}
	}
}

// A read-only agent step may ask. Only a project function cannot.
func TestTheQuestionOfAReadOnlyAgentArrives(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		proposals string
		want      string
	}{{"", protocol.OutcomeQuestion}, {protocol.ProposalsFacts, protocol.OutcomeQuestion}, {protocol.ProposalsProject, protocol.OutcomePassed}} {
		s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Workspace, a.ReadOnly, a.Proposals = "read", true, c.proposals })
		writeFile(t, filepath.Join(s.dir, "out", "question.md"), "## Which one?\n")
		writeFile(t, filepath.Join(s.dir, "out", "report.md"), "# So far\n")
		f := s.classifyAgentOutcome(context.Background(), 0, harness.Outcome{Kind: harness.OK}, protocol.ResultRequest{})
		if f.res.Outcome != c.want || (f.res.Question != nil) != (c.want == protocol.OutcomeQuestion) || f.patch != nil || f.res.Report == nil {
			t.Errorf("proposals %q: %+v", c.proposals, f.res)
		}
	}
}

// ---- helper files ----

const claudeHelpers = "{\n  \"db\": {\"description\": \"d\", \"prompt\": \"Ünï \\u0000 x\"}\n}\n"

// helperSteps numbers the steps of helperStep: each has its own folder.
var helperSteps atomic.Int64

func helperStep(t *testing.T, e *env, h harness.Harness, cred string, files ...protocol.HelperFile) *Step {
	t.Helper()
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) {
		a.StepID, a.HelperFiles = helperSteps.Add(1), files
		a.Subagents = []protocol.Subagent{{Name: "from-the-list", Description: "d", Prompt: "p"}}
	})
	s.h, s.profile, s.cred = h, config.Profile{Harness: h.Name()}, config.Credential{Kind: cred, Value: "sk-test-1234567890"}
	return s
}

func TestHelperFilesAreWrittenByteForByte(t *testing.T) {
	e := newEnv(t)
	s := helperStep(t, e, harness.Claude{}, config.KindAPIKey, protocol.HelperFile{Name: "agents.json", Body: claudeHelpers})
	sh := runShOf(t, s)
	if b, _ := os.ReadFile(filepath.Join(s.dir, "in", "agents.json")); string(b) != claudeHelpers {
		t.Errorf("agents.json %q", b)
	}
	if !strings.Contains(sh, "'--agents' '/farm/in/agents.json'") || s.h.StepEnv(s.a)["CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"] != "1" {
		t.Errorf("the flag and the variables of a step with helpers:\n%s", sh)
	}

	toml := "name = \"db\"\ndeveloper_instructions = \"\"\"\nLook \\\"\\\"\\\" here\r\n\"\"\"" // no line break at the end
	for cred, dir := range map[string]string{config.KindAPIKey: "home/.codex/agents", config.KindCodexAuth: "codex-home/agents"} {
		s := helperStep(t, e, harness.Codex{}, cred, protocol.HelperFile{Name: "db.toml", Body: toml}, protocol.HelperFile{Name: "a-2.toml", Body: "x"})
		runShOf(t, s)
		if b, err := os.ReadFile(filepath.Join(s.dir, dir, "db.toml")); string(b) != toml {
			t.Errorf("%s: %v %q", cred, err, b)
		}
		if _, err := os.Stat(filepath.Join(s.dir, dir, "a-2.toml")); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(filepath.Join(s.dir, "in", "agents.json")); err == nil {
			t.Error("Codex has no agents.json")
		}
		if strings.Contains(logText(s), "Subagents are used only with Claude") {
			t.Error("the step has its helpers")
		}
	}
}

// Codex reads the folder at the place the container mounts it.
func TestTheCodexHomeOfTheContainerIsTheFolderWithTheHelpers(t *testing.T) {
	e := newEnv(t)
	s := helperStep(t, e, harness.Codex{}, config.KindCodexAuth, protocol.HelperFile{Name: "db.toml", Body: "x"})
	writeFile(t, filepath.Join(s.r.Paths.CodexHomeDir(), "auth.json"), storedChatGPT)
	runShOf(t, s)
	spec, err := s.buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	last := spec.Mounts[len(spec.Mounts)-1]
	if last.Host != s.codexHome() || last.Container != spec.Env["CODEX_HOME"] {
		t.Errorf("%+v %v", last, spec.Env["CODEX_HOME"])
	}
	for _, f := range []string{"auth.json", "agents/db.toml"} {
		if _, err := os.Stat(filepath.Join(last.Host, f)); err != nil {
			t.Error(err)
		}
	}
	// only the login goes back to the worker; what the agent left in agents/ does not
	writeFile(t, filepath.Join(last.Host, "agents", "evil.toml"), "x")
	s.copyBackCodexAuth()
	entries, _ := os.ReadDir(s.r.Paths.CodexHomeDir())
	if len(entries) != 1 || entries[0].Name() != "auth.json" {
		t.Errorf("the stored login folder holds %v", entries)
	}
	key := helperStep(t, e, harness.Codex{}, config.KindAPIKey, protocol.HelperFile{Name: "db.toml", Body: "x"})
	runShOf(t, key)
	spec, _ = key.buildSpec("net")
	if spec.Env["CODEX_HOME"] != "" || spec.Mounts[3].Host != filepath.Dir(key.codexHome()) || spec.Mounts[3].Container != "/farm/home" || spec.Env["HOME"] != "/farm/home" {
		t.Errorf("with an API key Codex uses ~/.codex: %+v", spec.Mounts[3])
	}
}

func TestHelperFileNamesAndSizeAreChecked(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"", "../x", "a/b", "../x.toml", "a/b.toml", "x.toml.sh", "X.toml", "x.TOML", ".toml", "1x.toml", "config.json", "agents.json/x", "agents.json\n", "a.b.toml", "x.toml\n",
		strings.Repeat("a", 65) + ".toml"} {
		for _, h := range []harness.Harness{harness.Claude{}, harness.Codex{}} {
			s := helperStep(t, e, h, config.KindAPIKey, protocol.HelperFile{Name: name, Body: "x"})
			if err := s.writeInputs(); err == nil || !strings.Contains(err.Error(), "not allowed") {
				t.Errorf("%s: the name %q: %v", h.Name(), name, err)
			}
		}
	}
	big := strings.Repeat("x", protocol.MaxHelperFilesBytes/2+1)
	s := helperStep(t, e, harness.Codex{}, config.KindAPIKey, protocol.HelperFile{Name: "a.toml", Body: big}, protocol.HelperFile{Name: "b.toml", Body: big})
	if err := s.writeInputs(); err == nil || !strings.Contains(err.Error(), "larger than 1 MB") {
		t.Errorf("%v", err)
	}
	// a file for the other program is left out, and Claude is not told about a file it does not have
	s = helperStep(t, e, harness.Claude{}, config.KindAPIKey, protocol.HelperFile{Name: "db.toml", Body: "x"})
	if sh := runShOf(t, s); strings.Contains(sh, "--agents") || !strings.Contains(logText(s), "db.toml is not for this agent program") {
		t.Errorf("%s\n%s", sh, logText(s))
	}
}

// An old server sends the list only: the worker builds agents.json itself.
func TestAnOldServerSendsTheListOfHelpers(t *testing.T) {
	e := newEnv(t)
	s := helperStep(t, e, harness.Claude{}, config.KindAPIKey)
	sh := runShOf(t, s)
	b, _ := os.ReadFile(filepath.Join(s.dir, "in", "agents.json"))
	if !strings.Contains(string(b), "from-the-list") || !strings.Contains(sh, "'--agents'") {
		t.Errorf("%s\n%s", b, sh)
	}
}

// ---- in containers ----

// The setup script runs in the container of a reviewer that may write, and the
// author may have changed it: a verdict it leaves does not count.
func TestDockerAVerdictLeftByTheSetupScriptDoesNotCount(t *testing.T) {
	e := dockerEnv(t)
	plant := `echo '{"verdict":"ok","remarks":"planted"}' > /farm/out/review.json; echo setup-ran`
	e.script("silent.sh", `ls /farm/out/review.json 2>/dev/null || echo no-verdict-yet; touch /workspace/x && echo can-write`)
	r := e.assign(1, "reviewer")
	r.Workspace, r.SetupCommand = "scratch", plant
	res := e.runStep(r)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonNoVerdict || res.Review != nil {
		t.Fatalf("%+v\n%s", res, log)
	}
	for _, want := range []string{"setup-ran", "no-verdict-yet", "can-write"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
	// also when the reviewer's agent fails after something else wrote a verdict
	e.script("silent.sh", `echo '{"verdict":"ok","remarks":"late"}' > /farm/out/review.json; exit 4`)
	r.StepID = 2
	if res = e.runStep(r); res.Outcome != protocol.OutcomeError || *res.ReasonCode != protocol.ReasonHarnessFailed {
		t.Fatalf("%+v", res)
	}
	// its own verdict counts, and nothing it changed is sent
	e.script("silent.sh", `touch /workspace/x; echo '{"verdict":"changes","remarks":"mine"}' > /farm/out/review.json`)
	r.StepID = 3
	if res = e.runStep(r); res.Outcome != protocol.OutcomeRejected || res.Review == nil || res.Review.Remarks != "mine" || res.Patch != nil {
		t.Fatalf("%+v", res)
	}
	e.noLeftovers()
}

func TestDockerAgentThatReadsAndAgentWithScratch(t *testing.T) {
	e := dockerEnv(t)
	e.script("look.sh", `touch /workspace/x 2>/dev/null && echo can-write || echo cannot-write
echo "# The answer" > /farm/out/report.md`)
	a := e.assign(1, "agent")
	a.Workspace, a.ReadOnly, a.SetupCommand = "read", true, "echo setup-ran"
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || res.Report == nil || res.Patch != nil || e.fake.Patch(1) != nil || !strings.Contains(log, "cannot-write") || strings.Contains(log, "setup-ran") {
		t.Fatalf("read: %+v\n%s", res, log)
	}
	a = e.assign(2, "agent")
	a.Workspace, a.SetupCommand = "scratch", "echo setup-ran"
	res = e.runStep(a)
	log = e.fake.Log(2, 1)
	if res.Outcome != protocol.OutcomePassed || res.Patch != nil || e.fake.Patch(2) != nil || !strings.Contains(log, "can-write") || !strings.Contains(log, "setup-ran") {
		t.Fatalf("scratch: %+v\n%s", res, log)
	}
	e.noLeftovers()
}
