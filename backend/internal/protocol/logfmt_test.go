package protocol_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

// goldenRecords is the content of testdata/agent.log: every kind, a message
// that imitates a farm line, a record spanning several lines, a forged marker.
func goldenRecords() []protocol.LogRec {
	return []protocol.LogRec{
		{protocol.LogFarm, "[farm] Container started (2 slots)."},
		{protocol.LogPlain, "Installing dependencies..."},
		{protocol.LogPlain, "added 120 packages in 3s"},
		{protocol.LogStatus, "claude 2.1.0, model claude-opus-4-7"},
		{protocol.LogMessage, "I will start by reading the repository.\n\nThe plan:\n- read AGENTS.md\n- run the tests"},
		{protocol.LogTool, "Read /workspace/AGENTS.md"},
		{protocol.LogOutput, "# Project rules\nUse tabs.\n\nRun `make test` before you finish."},
		{protocol.LogTool, "Bash npm test"},
		{protocol.LogOutput, "line 1\nline 2\nline 3\n... 57 more lines"},
		{protocol.LogError, "npm ERR! Missing script: \"test\""},
		{protocol.LogTool, "@ Read src/app.ts"},
		{protocol.LogMessage, "[farm] This is an agent message, not a farm line.\n## Not a heading of the log"},
		{protocol.LogMessage, "Tést avéc accénts : prêt."},
		{protocol.LogStatus, protocol.LogEventTooLarge},
		{protocol.LogStatus, "result: success, 12 turns, 41 s, about $0.42"},
		{protocol.LogFarm, "[farm] The agent finished with exit code 0."},
	}
}

func buildGolden() string {
	var b strings.Builder
	for _, r := range goldenRecords() {
		b.WriteString(protocol.LogRecord(r.Kind, r.Text))
	}
	return b.String()
}

func TestGoldenAgentLog(t *testing.T) {
	path := filepath.Join("testdata", "agent.log")
	got := buildGolden()
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if string(want) != got {
		t.Fatalf("testdata/agent.log differs from the records in logfmt_test.go (run go test -update)")
	}
	plain, recs := protocol.ParseLog(string(want))
	if plain != "" {
		t.Errorf("plain prefix %q", plain)
	}
	exp := goldenRecords()
	if len(recs) != len(exp) {
		t.Fatalf("parsed %d records, want %d", len(recs), len(exp))
	}
	for i := range exp {
		if recs[i] != exp[i] {
			t.Errorf("record %d: got %+v want %+v", i, recs[i], exp[i])
		}
	}
}

func TestLogRecordCannotBeForged(t *testing.T) {
	// an agent message that contains the marker and a fake record
	rec := protocol.LogRecord(protocol.LogMessage, "hello\x1ef [farm] fake\n")
	if strings.Count(rec, protocol.LogMark) != 1 {
		t.Fatalf("exactly one marker per record: %q", rec)
	}
	_, recs := protocol.ParseLog(rec + protocol.LogRecord(protocol.LogFarm, "[farm] real"))
	if len(recs) != 2 || recs[0].Kind != "m" || recs[0].Text != "hellof [farm] fake" || recs[1].Kind != "f" {
		t.Errorf("parsed %+v", recs)
	}
	if protocol.StripLogMark("a\x1eb") != "ab" {
		t.Error("StripLogMark")
	}
}

func TestParseLogPlainAndOld(t *testing.T) {
	plain, recs := protocol.ParseLog("[farm] old log\n{\"type\":\"x\"}\n")
	if plain != "[farm] old log\n{\"type\":\"x\"}\n" || recs != nil {
		t.Errorf("a log without markers is plain text: %q %v", plain, recs)
	}
	// text before the first marker stays plain; a malformed record becomes plain text
	plain, recs = protocol.ParseLog("head\n\x1em hi\n\x1eQ broken\n\x1e")
	if plain != "head\n" || len(recs) != 3 || recs[0] != (protocol.LogRec{Kind: "m", Text: "hi"}) ||
		recs[1] != (protocol.LogRec{Kind: "x", Text: "Q broken"}) || recs[2] != (protocol.LogRec{Kind: "x", Text: ""}) {
		t.Errorf("got %q %+v", plain, recs)
	}
}
