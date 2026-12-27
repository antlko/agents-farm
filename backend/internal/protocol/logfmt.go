package protocol

import "strings"

// Agent-step log format (round 1, spec 7 "Log format" and amendment 3).
//
// In the log of a plan, agent or reviewer step every record is written as
//
//	LogMark + kind + " " + text + "\n"
//
// where text may span several lines and never contains LogMark (the writer
// removes every U+001E from all content, so an agent cannot forge a record).
// A record ends at the next LogMark or at the end of the log. The reader
// removes exactly one trailing "\n" from the text.
//
// Logs of check and pull_request steps have no markers: they are plain text
// with U+001E removed. Logs written before round 1 have no markers either.
// Text before the first LogMark in a log that has markers is plain text.
//
// The shared golden file is testdata/agent.log; both the worker's renderer and
// the dashboard's parser (web-ui/src/lib/log.ts) are tested against it.

// LogMark starts every record of an agent-step log.
const LogMark = "\x1e"

// Log record kinds.
const (
	LogMessage = "m" // agent message (markdown)
	LogTool    = "t" // tool call: "Bash npm test", "Read path"; "@ Read path" when a subagent made it
	LogOutput  = "o" // tool output, at most LogOutputLines lines or LogOutputBytes bytes, then "... N more lines"
	LogError   = "e" // tool error output
	LogStatus  = "s" // status line from the harness (model, end result, usage), also "event too large"
	LogFarm    = "f" // a line written by the worker itself, for example "[farm] The container exited..."
	LogPlain   = "x" // text that is not an event: setup script output, a harness line that is not JSON
)

// LogKinds lists every kind.
var LogKinds = []string{LogMessage, LogTool, LogOutput, LogError, LogStatus, LogFarm, LogPlain}

// Limits of one tool output record.
const (
	LogOutputLines = 40
	LogOutputBytes = 4 << 10
)

// LogEventTooLarge is the text of the status record that replaces a line
// starting with "{" that did not parse as JSON (the reader cuts lines at 1 MB,
// so a huge event arrives as broken JSON). Raw JSON is never printed.
const LogEventTooLarge = "An event was too large to show and was skipped."

// LogRecord formats one record. U+001E is removed from text; a trailing
// newline in text is dropped so the record always ends with exactly one.
func LogRecord(kind, text string) string {
	text = strings.ReplaceAll(text, LogMark, "")
	text = strings.TrimSuffix(text, "\n")
	return LogMark + kind + " " + text + "\n"
}

// StripLogMark removes U+001E from text that is written as plain log text.
func StripLogMark(s string) string { return strings.ReplaceAll(s, LogMark, "") }

// LogRec is one parsed record.
type LogRec struct {
	Kind string
	Text string
}

// ParseLog splits a log into records. plain is the text before the first
// LogMark (the whole log when it has no markers). A malformed record (no kind
// letter, or no space after it) becomes kind LogPlain with its raw text.
func ParseLog(s string) (plain string, recs []LogRec) {
	i := strings.Index(s, LogMark)
	if i < 0 {
		return s, nil
	}
	plain = s[:i]
	for _, chunk := range strings.Split(s[i+len(LogMark):], LogMark) {
		kind, text := LogPlain, chunk
		if len(chunk) >= 2 && chunk[1] == ' ' && strings.Contains(strings.Join(LogKinds, ""), chunk[:1]) {
			kind, text = chunk[:1], chunk[2:]
		}
		recs = append(recs, LogRec{Kind: kind, Text: strings.TrimSuffix(text, "\n")})
	}
	return plain, recs
}
