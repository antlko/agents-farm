// Package harness holds the agent adapters (spec 7.3). An adapter builds the
// command that runs inside the container, maps a stored credential to
// environment variables, renders raw output to readable log lines and
// classifies the end of a run. The adapters follow the documented output
// formats; real runs are not verified (spec 12).
package harness

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// CodexHomeMount is where a subscription CODEX_HOME is mounted.
const CodexHomeMount = "/farm/codex-home"

// Result kinds returned by Finish.
const (
	OK                = "ok"
	Failed            = "failed"
	Limit             = "limit"
	SignIn            = "sign_in"
	DefaultLimitReset = 60 * time.Minute
)

// Outcome is how a harness run ended.
type Outcome struct {
	Kind    string
	Message string
	// ResetAt is when a usage limit resets (zero when unknown).
	ResetAt time.Time
	Usage   *protocol.Usage
	// Text is the agent's final message (Claude: the result text; Codex: the
	// last agent message). Empty when the harness has none (script).
	Text string
	// Model is the model the agent says it used (Claude: the init event).
	Model string
}

// Harness is one agent adapter.
type Harness interface {
	// Name is the harness name (claude, codex, script).
	Name() string
	// Command is the argv run in the container; the prompt arrives on stdin.
	Command(a protocol.Assignment, p config.Profile) []string
	// VersionCommand is run in the image to read the agent version (nil: none).
	VersionCommand() []string
	// Env maps a credential to environment variables for the container.
	Env(c config.Credential) map[string]string
	// StepEnv is extra container environment for one assignment (nil: none).
	StepEnv(a protocol.Assignment) map[string]string
	// SecretEnv names every container variable in which this harness may have
	// been given a credential, now or earlier. After a worker restart the
	// container's values of these names are hidden in the log, even when the
	// credential on the worker has been replaced since (spec 7.5 rule 1).
	SecretEnv() []string
	// Render turns one raw output line (no newline) into log records
	// (protocol.LogRecord, each ending in a newline). An empty result drops the
	// line. It must be deterministic: no clocks, no state, because the log is
	// rebuilt by replaying `docker logs`.
	Render(line []byte) string
	// Finish classifies the end of the run from the exit code and the
	// interesting raw lines (last lines plus result/error events). mask (nil:
	// none) hides secrets in the texts that go into Message, before they are
	// collapsed to one line and cut. Text and Model are returned as the agent
	// wrote them; the caller masks them before it cuts them.
	Finish(exitCode int, tail [][]byte, mask func(string) string) Outcome
}

// For returns the adapter for a harness name, or nil.
func For(name string) Harness {
	switch name {
	case protocol.HarnessClaude:
		return Claude{}
	case protocol.HarnessCodex:
		return Codex{}
	case protocol.HarnessOpenCode:
		return OpenCode{}
	case protocol.HarnessScript:
		return Script{}
	}
	return nil
}

// Interesting reports whether a raw line must be kept for Finish even when
// it scrolls out of the tail window: the init event (model), the result and
// error events, and the agent's messages (the last one is Codex's final text).
func Interesting(line []byte) bool {
	s := string(line)
	return strings.Contains(s, `"subtype":"init"`) || strings.Contains(s, `"subtype": "init"`) ||
		strings.Contains(s, `"agent_message"`) || strings.Contains(s, `"assistant_message"`) ||
		strings.Contains(s, `"type":"text"`) || strings.Contains(s, `"type":"step_finish"`) ||
		strings.Contains(s, `"type":"result"`) || strings.Contains(s, `"type": "result"`) ||
		strings.Contains(s, "api_retry") || strings.Contains(s, "turn.completed") ||
		strings.Contains(s, "turn.failed") || strings.Contains(s, `"type":"error"`) ||
		strings.Contains(s, `"type": "error"`)
}

// oneLine masks s, collapses it to one line and cuts it to max characters. It
// is masked again before the cut: a secret that was wrapped at a space is only
// recognisable once the whitespace is collapsed.
func oneLine(mk func(string) string, s string, max int) string {
	s = mk(strings.Join(strings.Fields(mk(s)), " "))
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "..."
	}
	return s
}

// lastTailBytes bounds how much of the tail lastNonEmpty masks.
const lastTailBytes = 4 << 20

// lastNonEmpty is the last line with text, as one short line. The lines are
// masked together, so a line of a secret that spans lines is not returned.
// render (nil: none) turns an event, a line that starts with "{", into masked
// log records. Raw JSON is not quoted: a secret in it can be escaped more than
// once, where mk does not see it.
func lastNonEmpty(tail [][]byte, mk func(string) string, render func([]byte, func(string) string) string) string {
	from, size, text := len(tail), 0, false
	for from > 0 && (!text || size < lastTailBytes) {
		from--
		size += len(tail[from])
		text = text || len(bytes.TrimSpace(tail[from])) > 0
	}
	kept := append([][]byte(nil), tail[from:]...)
	for i, l := range kept {
		if render != nil && len(l) > 0 && l[0] == '{' {
			kept[i] = nil
			if json.Valid(l) {
				kept[i] = []byte(recordText(render(l, mk)))
			}
		}
	}
	lines := strings.Split(mk(string(bytes.Join(kept, []byte("\n")))), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return oneLine(mk, s, 300)
		}
	}
	return ""
}

// recordText is the text of log records on one line, without marks and kinds.
func recordText(records string) string {
	_, recs := protocol.ParseLog(records)
	var out []string
	for _, r := range recs {
		out = append(out, strings.Fields(r.Text)...)
	}
	return strings.Join(out, " ")
}
