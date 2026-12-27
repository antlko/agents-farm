package runner

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"unicode/utf8"
)

// homeID is a short stable id of the worker home, used in container and
// network names so several workers on one machine do not collide.
func homeID(home string) string {
	sum := sha256.Sum256([]byte(home))
	return hex.EncodeToString(sum[:4])
}

// ErrUnsafeFile is returned for anything but a small regular file.
var ErrUnsafeFile = errors.New("not a regular file or too large")

// ReadOutFile reads a file the agent wrote into /farm/out. Files taken from
// there are untrusted (spec 7.5 rule 6): regular files only (a symlink is
// refused, also at open time) and size-capped. A missing file returns
// (nil, nil).
func ReadOutFile(dir, name string, max int64) ([]byte, error) {
	p := dir + string(os.PathSeparator) + name
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file: %w", name, ErrUnsafeFile)
	}
	if fi.Size() > max {
		return nil, fmt.Errorf("%s is larger than %d KB: %w", name, max>>10, ErrUnsafeFile)
	}
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be opened safely: %w", name, ErrUnsafeFile)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is larger than %d KB: %w", name, max>>10, ErrUnsafeFile)
	}
	return b, nil
}

// copyLines copies br to w until it ends, in pieces of at most the buffer size
// of br, so a line of any length needs little memory. Carriage returns at the
// end of a line are dropped and a last line without a newline gets one. onRead
// is called for every piece.
func copyLines(w io.Writer, br *bufio.Reader, onRead func()) {
	var cr []byte // carriage returns that ended the last piece: dropped if the line ends here
	open := false // the current line has no newline yet
	for {
		piece, err := br.ReadSlice('\n')
		if len(piece) > 0 {
			onRead()
			text, ended := bytes.CutSuffix(piece, []byte("\n"))
			body := bytes.TrimRight(text, "\r")
			if len(cr) > 0 && (len(body) > 0 || !ended) {
				_, _ = w.Write(cr)
			}
			cr = append(cr[:0], text[len(body):]...)
			_, _ = w.Write(body)
			if open = !ended; ended {
				cr = cr[:0]
				_, _ = w.Write([]byte("\n"))
			}
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			if open {
				_, _ = w.Write([]byte("\n"))
			}
			return
		}
	}
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// cutUTF8 cuts s to at most max bytes without splitting a character.
func cutUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
