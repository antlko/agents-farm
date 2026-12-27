package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

func translate(t *testing.T, chunks ...string) string {
	t.Helper()
	var out bytes.Buffer
	w := newLogTranslator(newSafeWriter(&out))
	for _, c := range chunks {
		if _, err := w.Write([]byte(c)); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

func TestLogTranslatorGoldenLog(t *testing.T) {
	b, err := os.ReadFile("../../protocol/testdata/agent.log")
	if err != nil {
		t.Fatal(err)
	}
	got := translate(t, string(b))
	if strings.ContainsAny(got, "\x1e") {
		t.Fatalf("a control byte reached the terminal: %q", got)
	}
	for _, want := range []string{
		"[farm] Container started (2 slots).\n",
		"Installing dependencies...\n",
		"[agent] claude 2.1.0, model claude-opus-4-7\n",
		"I will start by reading the repository.\n\nThe plan:\n- read AGENTS.md\n- run the tests\n",
		"> Read /workspace/AGENTS.md\n",
		"  # Project rules\n  Use tabs.\n\n  Run `make test` before you finish.\n",
		"> Bash npm test\n",
		"  line 3\n  ... 57 more lines\n",
		"  error: npm ERR! Missing script: \"test\"\n",
		"> @ Read src/app.ts\n",
		"[farm] This is an agent message, not a farm line.\n## Not a heading of the log\n",
		"Tést avéc accénts : prêt.\n",
		"[agent] An event was too large to show and was skipped.\n",
		"[agent] result: success, 12 turns, 41 s, about $0.42\n",
		"[farm] The agent finished with exit code 0.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// the same text, written in 1-byte pieces
	var pieces []string
	for i := 0; i < len(b); i++ {
		pieces = append(pieces, string(b[i:i+1]))
	}
	if got2 := translate(t, pieces...); got2 != got {
		t.Errorf("the result depends on how the stream is cut:\n%s\n---\n%s", got, got2)
	}
}

func TestLogTranslatorPlainAndOldLogsPassThrough(t *testing.T) {
	old := "[farm] Step started\nrunning checks\nok\n"
	if got := translate(t, old); got != old {
		t.Fatalf("%q", got)
	}
	// a record that is not closed with a newline does not run into the next one
	got := translate(t, "\x1em first", "\x1ef [farm] second\n")
	if got != "first\n[farm] second\n" {
		t.Fatalf("%q", got)
	}
	// escape sequences inside a record are still removed by the terminal filter
	got = translate(t, "\x1em hi \x1b[31mred\x1b[0m\n")
	if strings.Contains(got, "\x1b") || got != "hi red\n" {
		t.Fatalf("%q", got)
	}
}

func TestLogsCommandTranslatesMarkers(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	lp := filepath.Join(h.worker, "logs", "steps", "9-1.log")
	content := protocol.LogRecord("f", "[farm] hello") + protocol.LogRecord("t", "Bash ls") + protocol.LogRecord("o", "a\nb") + protocol.LogRecord("m", "evil \x1b]0;title\x07 text")
	os.WriteFile(lp, []byte(content), 0o600)
	st, _ := state.Open(filepath.Join(h.worker, "state.db"))
	st.PutStep(state.Step{StepID: 9, Attempt: 1, TaskID: 127, StepName: "Code", LogPath: lp, StartedUnix: 1, FinishedUnix: 2, Status: state.StatusDone})
	st.Close()
	if code := h.run("logs", "127"); code != 0 || h.out.String() != "[farm] hello\n> Bash ls\n  a\n  b\nevil  text\n" {
		t.Fatalf("logs: %d %q", code, h.out)
	}
}
