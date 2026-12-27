package cli

import (
	"io"

	"agent-farm/internal/protocol"
)

// logTranslator turns the record markers of an agent-step log (protocol.LogMark,
// a kind letter and a space) into readable prefixes, so no control byte reaches
// the terminal. Text before the first marker (check logs, old logs) passes
// through. State is kept across Write calls.
//
//	m  agent message      no prefix
//	t  tool call          "> "
//	o  tool output        "  " (every line)
//	e  tool error         "  error: " (first line), "  " after
//	s  status             "[agent] "
//	f  worker line        no prefix ([farm] ...)
//	x  other text         no prefix
type logTranslator struct {
	w     io.Writer
	state int // 0 text, 1 after the marker (kind next), 2 after the kind (space next)
	kind  byte
	// first is true until the first line of the current record is started.
	lineStart bool
	cont      bool // the current record already printed its first line
}

func newLogTranslator(w io.Writer) *logTranslator { return &logTranslator{w: w, lineStart: true} }

func (t *logTranslator) prefix() string {
	if t.cont {
		switch t.kind {
		case protocol.LogOutput[0], protocol.LogError[0]:
			return "  "
		}
		return ""
	}
	switch t.kind {
	case protocol.LogTool[0]:
		return "> "
	case protocol.LogOutput[0]:
		return "  "
	case protocol.LogError[0]:
		return "  error: "
	case protocol.LogStatus[0]:
		return "[agent] "
	}
	return ""
}

func (t *logTranslator) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+16)
	for _, b := range p {
		switch t.state {
		case 1:
			t.kind, t.state = b, 2
			continue
		case 2:
			t.state = 0
			t.cont = false
			out = append(out, t.prefix()...)
			t.lineStart = false
			t.cont = true
			if b == ' ' {
				continue
			}
		}
		if b == protocol.LogMark[0] {
			if !t.lineStart {
				out = append(out, '\n') // a record that did not end with a newline
			}
			t.state = 1
			t.lineStart = true
			continue
		}
		if t.cont && t.lineStart && b != '\n' {
			out = append(out, t.prefix()...)
		}
		out = append(out, b)
		t.lineStart = b == '\n'
	}
	if len(out) > 0 {
		if _, err := t.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}
