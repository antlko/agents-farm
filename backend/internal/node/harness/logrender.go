package harness

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

// rec formats one log record (protocol/logfmt.go). U+001E is removed from the text.
func rec(kind, text string) string { return protocol.LogRecord(kind, text) }

// plainRecord renders a line of the process that is not an event: worker lines
// written by the container script ("[farm] ...") keep kind f, everything else
// is kind x. An empty line is dropped.
func plainRecord(line []byte, mk func(string) string) string {
	s := mk(strings.TrimRight(string(line), "\r\n"))
	if strings.TrimSpace(s) == "" {
		return ""
	}
	if strings.HasPrefix(s, "[farm] ") {
		return rec(protocol.LogFarm, s)
	}
	return rec(protocol.LogPlain, s)
}

// tooLarge is the record for a line that starts with "{" but is not valid JSON
// (the reader cuts lines at 1 MB, so a huge event arrives broken). Raw JSON is
// never printed.
func tooLarge() string { return rec(protocol.LogStatus, protocol.LogEventTooLarge) }

// clipOutput cuts a tool output to protocol.LogOutputLines lines and
// protocol.LogOutputBytes bytes (on a UTF-8 boundary), then adds "... N more lines".
func clipOutput(text string) string {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), " \n")
	lines := strings.Split(text, "\n")
	var out []string
	used, partial, i := 0, false, 0
	for ; i < len(lines) && len(out) < protocol.LogOutputLines; i++ {
		room := protocol.LogOutputBytes - used
		if room <= 0 {
			break
		}
		ln := lines[i]
		if len(ln)+1 > room {
			out = append(out, cutUTF8(ln, room-1))
			partial = true
			i++
			break
		}
		out = append(out, ln)
		used += len(ln) + 1
	}
	if rest := len(lines) - i; rest > 0 {
		out = append(out, "... "+strconv.Itoa(rest)+" more lines")
	} else if partial {
		out = append(out, "... the rest of the line was cut")
	}
	return strings.Join(out, "\n")
}

// cutUTF8 cuts s to at most max bytes without splitting a character.
func cutUTF8(s string, max int) string {
	if max < 0 {
		max = 0
	}
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

var safeValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,99}$`)

// SafeValue reports whether a model or effort value may be passed to an agent
// CLI. The server validates them too; the worker never trusts the text.
func SafeValue(s string) bool { return safeValue.MatchString(s) }

// validEffort reports whether e is a level the farm knows (an empty or unknown
// value is not written into agents.json).
func validEffort(e string) bool {
	for _, v := range pipeline.Efforts {
		if v == e {
			return true
		}
	}
	return false
}

// pick returns the step's value, otherwise the profile's, and "" when unsafe.
func pick(step, profile string) string {
	for _, v := range []string{step, profile} {
		if v != "" {
			if SafeValue(v) {
				return v
			}
			return ""
		}
	}
	return ""
}

func identity(s string) string { return s }

func maskFn(mask func(string) string) func(string) string {
	if mask == nil {
		return identity
	}
	return mask
}

// MaskRenderer is a harness that can mask the text of an event before it is
// rendered and cut.
type MaskRenderer interface {
	RenderMasked(line []byte, mask func(string) string) string
}

// RenderMasked renders one output line of h with mask applied to the decoded
// event text before any cut. A harness without the method renders unmasked
// (the stream masker still applies after it).
func RenderMasked(h Harness, line []byte, mask func(string) string) string {
	if m, ok := h.(MaskRenderer); ok {
		return m.RenderMasked(line, mask)
	}
	return h.Render(line)
}
