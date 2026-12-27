package cli

import "io"

// safeWriter drops terminal escape sequences and control characters from
// untrusted text (step logs are written by agents) so that printing a log
// cannot move the cursor, rewrite the screen or set the title. Newline and
// tab are kept. State is kept across Write calls.
type safeWriter struct {
	w     io.Writer
	state int // 0 text, 1 after ESC, 2 in CSI, 3 in OSC/DCS/string, 4 string saw ESC, 5 after C2
}

func newSafeWriter(w io.Writer) *safeWriter { return &safeWriter{w: w} }

func (s *safeWriter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p))
	for _, b := range p {
		if b == '\n' && s.state >= 1 && s.state <= 4 {
			// a terminal never carries a newline inside a sequence: an unterminated
			// one must not swallow the rest of the log
			s.state = 0
			out = append(out, b)
			continue
		}
		switch s.state {
		case 1:
			switch b {
			case '[':
				s.state = 2
			case ']', 'P', 'X', '^', '_':
				s.state = 3
			default:
				s.state = 0 // two-byte sequence
			}
		case 2:
			if b >= 0x40 && b <= 0x7e {
				s.state = 0
			}
		case 3:
			switch b {
			case 0x07:
				s.state = 0
			case 0x1b:
				s.state = 4
			}
		case 4:
			if b == '\\' {
				s.state = 0
			} else if b == 0x1b {
				s.state = 4
			} else {
				s.state = 3
			}
		case 5:
			s.state = 0
			if b < 0x80 || b > 0x9f { // not a C1 control: keep the pair
				out = append(out, 0xc2, b)
			}
		default:
			switch {
			case b == 0x1b:
				s.state = 1
			case b == 0xc2:
				s.state = 5
			case b == '\n' || b == '\t':
				out = append(out, b)
			case b < 0x20 || b == 0x7f:
			default:
				out = append(out, b)
			}
		}
	}
	if len(out) > 0 {
		if _, err := s.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}
