package runner

import (
	"bytes"
	"io"
	"os"
	"sync"

	"agent-farm/internal/node/masker"
	"agent-farm/internal/protocol"
)

// sink is the step log: rendered lines, masked, written to one file that the
// uploader tails. Its content must be a pure function of the container's
// output, so replaying `docker logs` rebuilds the same bytes.
//
// In the log of a plan, agent or reviewer step (marked) every record starts
// with U+001E and a kind letter (protocol/logfmt.go); the worker's own lines
// are kind f. Other logs are plain text. U+001E is removed from all content,
// so an agent cannot forge a record.
type sink struct {
	mu      sync.Mutex
	f       *os.File
	cw      *capWriter
	m       *masker.Masker
	secrets []string
	marked  bool
}

// capWriter stops writing at the server's total log limit and adds one
// deterministic notice.
type capWriter struct {
	w      io.Writer
	size   int64
	limit  int64
	full   bool
	notice string
}

const truncText = "[farm] The log is over 50 MB. The rest is not kept."

func (c *capWriter) Write(p []byte) (int, error) {
	if c.full {
		return len(p), nil
	}
	if c.size+int64(len(p)) > c.limit {
		keep := c.limit - c.size
		if keep > 0 {
			if _, err := c.w.Write(p[:keep]); err != nil {
				return 0, err
			}
			c.size += keep
		}
		c.full = true
		n, err := c.w.Write([]byte(c.notice))
		c.size += int64(n)
		return len(p), err
	}
	n, err := c.w.Write(p)
	c.size += int64(n)
	return len(p), err
}

// newSink opens the step log. marked selects the record format of agent steps.
func newSink(path string, marked bool) (*sink, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	s := &sink{f: f, marked: marked}
	s.reset(nil)
	return s, nil
}

func (s *sink) reset(prelude []byte) {
	notice := "\n" + truncText + "\n"
	if s.marked {
		notice = "\n" + protocol.LogRecord(protocol.LogFarm, truncText)
	}
	s.cw = &capWriter{w: s.f, limit: protocol.MaxLogTotal, notice: notice}
	s.m = masker.New(s.cw, s.secrets)
	if prelude != nil {
		_, _ = s.cw.Write(prelude) // already masked when first written
	}
}

// Reset truncates the log and starts over from the saved prelude.
func (s *sink) Reset(prelude []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.f.Truncate(0); err != nil {
		return err
	}
	if _, err := s.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	s.reset(prelude)
	return nil
}

// SetSecrets updates the values to hide.
func (s *sink) SetSecrets(v []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secrets = append([]string(nil), v...)
	s.m.SetSecrets(s.secrets)
}

// Line writes one line of the worker's own text or of plain output (a trailing
// newline is added). In a marked log it is a kind f record.
func (s *sink) Line(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.marked {
		_, _ = s.m.Write([]byte(protocol.LogRecord(protocol.LogFarm, text)))
		return
	}
	_, _ = s.m.Write([]byte(protocol.StripLogMark(text) + "\n"))
}

// Raw writes records already formatted by a harness (they end with a newline).
func (s *sink) Raw(records string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.m.Write([]byte(records))
}

// Output writes one line of output of the step's process: plain output of a
// check, or a marked kind x record in an agent log.
func (s *sink) Output(text string) {
	if s.marked {
		s.Raw(protocol.LogRecord(protocol.LogPlain, text))
		return
	}
	s.Line(text)
}

// Flush releases bytes held back by the masker.
func (s *sink) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.m.Flush()
}

// Size is the number of bytes in the log file.
func (s *sink) Size() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cw.size
}

// Snapshot returns the bytes written so far (used to save the prelude).
func (s *sink) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.m.Flush()
	b := make([]byte, s.cw.size)
	_, err := s.f.ReadAt(b, 0)
	if err == io.EOF {
		err = nil
	}
	return b, err
}

// Secrets returns the values being hidden.
func (s *sink) Secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.secrets...)
}

// lineWriter splits a byte stream into lines (without the newline). At most max
// bytes of a line are kept and the rest is dropped (deterministic, so replays
// stay identical); cut tells fn that this happened.
type lineWriter struct {
	max int
	fn  func(line []byte, cut bool)
	buf []byte
	cut bool
}

func (l *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			l.add(p)
			return n, nil
		}
		l.add(p[:i])
		l.end()
		p = p[i+1:]
	}
}

func (l *lineWriter) add(p []byte) {
	if room := l.max - len(l.buf); len(p) > room {
		p, l.cut = p[:room], true
	}
	l.buf = append(l.buf, p...)
}

func (l *lineWriter) end() {
	l.fn(l.buf, l.cut)
	l.buf, l.cut = l.buf[:0], false
}

// flush hands over a last line that has no newline.
func (l *lineWriter) flush() {
	if len(l.buf) > 0 {
		l.end()
	}
}

// Mask hides secrets in a message that goes to the server.
func (s *sink) Mask(text string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Text(text)
}

func (s *sink) Close() {
	s.Flush()
	s.f.Close()
}
