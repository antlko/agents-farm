// Package files stores logs and patches under DATA_DIR/tasks/<task>/ (spec
// section 3). Paths kept in the database are relative to DATA_DIR.
package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Store is a directory of task files.
type Store struct{ root string }

// New creates the root directory if needed.
func New(root string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(root, "tasks"), 0o750); err != nil {
		return nil, fmt.Errorf("cannot use DATA_DIR %s: %w", root, err)
	}
	return &Store{root: root}, nil
}

// LogPath is the relative path of a step attempt's log.
func LogPath(taskID, stepID int64, attempt int) string {
	return fmt.Sprintf("tasks/%d/%d-%d.log", taskID, stepID, attempt)
}

// LogTimesPath is the relative path of the small file next to a log that says when its
// bytes were written: one line "<byte offset> <unix seconds>" per second at most.
func LogTimesPath(taskID, stepID int64, attempt int) string {
	return fmt.Sprintf("tasks/%d/%d-%d.times", taskID, stepID, attempt)
}

// DiffPath is the relative path of a step attempt's patch.
func DiffPath(taskID, stepID int64, attempt int) string {
	return fmt.Sprintf("tasks/%d/%d-%d.diff", taskID, stepID, attempt)
}

// DiffPathSHA is the relative path of a patch named by its content: a file with
// this name never changes, so the checksum the user approved stays the content
// that is read later. Patches stored before this name existed keep their
// attempt-based name (DiffPath); the database holds whichever was written.
func DiffPathSHA(taskID, stepID int64, attempt int, sha256hex string) string {
	return fmt.Sprintf("tasks/%d/%d-%d-%s.diff", taskID, stepID, attempt, sha256hex)
}

// ArtifactPath is the relative path of a screenshot. It is built from ids and
// the content hash only; the agent's file name never reaches the disk path.
// ext is "png" or "jpg".
func ArtifactPath(taskID, stepID int64, attempt int, sha256hex, ext string) string {
	return fmt.Sprintf("tasks/%d/artifacts/%d-%d-%s.%s", taskID, stepID, attempt, sha256hex, ext)
}

func (s *Store) abs(rel string) (string, error) {
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", errors.New("path escapes the data directory")
	}
	return filepath.Join(s.root, clean), nil
}

// Append adds data to the end of the file, creating it (and its directory).
func (s *Store) Append(rel string, data []byte) error {
	p, err := s.abs(rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Write stores r atomically (temp file, rename) and returns sha256 and size.
// It fails with ErrTooLarge if r holds more than max bytes.
func (s *Store) Write(rel string, r io.Reader, max int64) (sum string, n int64, err error) {
	p, err := s.abs(rel)
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, max+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	if n > max {
		return "", 0, ErrTooLarge
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// WriteAddressed stores r like Write, but the name is made from the content:
// name receives the checksum and returns the path relative to DATA_DIR, which
// must lie in dir. The file is renamed into place only after the whole body
// was read, so a slow or broken upload leaves nothing under the final name.
func (s *Store) WriteAddressed(dir string, name func(sum string) string, r io.Reader, max int64) (rel, sum string, n int64, err error) {
	d, err := s.abs(dir)
	if err != nil {
		return "", "", 0, err
	}
	if err := os.MkdirAll(d, 0o750); err != nil {
		return "", "", 0, err
	}
	tmp, err := os.CreateTemp(d, ".tmp-*")
	if err != nil {
		return "", "", 0, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, max+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", "", 0, err
	}
	if n > max {
		return "", "", 0, ErrTooLarge
	}
	sum = hex.EncodeToString(h.Sum(nil))
	rel = name(sum)
	p, err := s.abs(rel)
	if err != nil {
		return "", "", 0, err
	}
	if filepath.Dir(p) != d {
		return "", "", 0, errors.New("path outside the directory")
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return "", "", 0, err
	}
	return rel, sum, n, nil
}

// ErrMissing says a stored file is not there; ErrChanged says its bytes do not
// match the checksum kept in the database.
var (
	ErrMissing = errors.New("the stored file is missing")
	ErrChanged = errors.New("the stored file does not match its checksum")
)

// ReadVerified returns the whole file after checking it against sha (a
// checksum in hex; "" skips the check). Unlike Read, a missing file is an
// error (ErrMissing).
func (s *Store) ReadVerified(rel, sha string) ([]byte, error) {
	p, err := s.abs(rel)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, err
	}
	if sha != "" {
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != sha {
			return nil, ErrChanged
		}
	}
	return b, nil
}

// Verify is ReadVerified without keeping the bytes.
func (s *Store) Verify(rel, sha string) error {
	p, err := s.abs(rel)
	if err != nil {
		return err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return ErrMissing
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if sha == "" {
		return nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		return ErrChanged
	}
	return nil
}

// ErrTooLarge is returned by Write when the data exceeds the limit.
var ErrTooLarge = errors.New("too large")

// Read returns the whole file; a missing file reads as empty.
func (s *Store) Read(rel string) ([]byte, error) {
	p, err := s.abs(rel)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// ReadFrom returns up to limit bytes starting at offset, plus the file size.
func (s *Store) ReadFrom(rel string, offset, limit int64) ([]byte, int64, error) {
	p, err := s.abs(rel)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if offset >= st.Size() {
		return nil, st.Size(), nil
	}
	if offset < 0 {
		offset = 0
	}
	buf := make([]byte, min(limit, st.Size()-offset))
	n, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	return buf[:n], st.Size(), nil
}

// Size returns the file size, 0 if missing.
func (s *Store) Size(rel string) int64 {
	p, err := s.abs(rel)
	if err != nil {
		return 0
	}
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// Tail returns the last n lines of a file (reading at most 256 KB from the end).
func (s *Store) Tail(rel string, n int) string {
	size := s.Size(rel)
	const window = 256 << 10
	off := max(int64(0), size-window)
	b, _, err := s.ReadFrom(rel, off, window)
	if err != nil || len(b) == 0 {
		return ""
	}
	b = bytes.TrimRight(b, "\n")
	lines := bytes.Split(b, []byte("\n"))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return string(bytes.Join(lines, []byte("\n")))
}

// AppendLogTime records that the log bytes from offset on were written at the given
// second. Nothing is written when the last entry has the same second.
func (s *Store) AppendLogTime(rel string, offset, unix int64) error {
	// only the end of the file is needed: the last line
	tail, _, _ := s.ReadFrom(rel, max(s.Size(rel)-64, 0), 64)
	if last := strings.TrimRight(string(tail), "\n"); last != "" {
		if i := strings.LastIndexByte(last, '\n'); i >= 0 {
			last = last[i+1:]
		}
		if _, at, ok := parseLogTime(last); ok && at == unix {
			return nil
		}
	}
	return s.Append(rel, []byte(fmt.Sprintf("%d %d\n", offset, unix)))
}

func parseLogTime(line string) (offset, unix int64, ok bool) {
	a, b, found := strings.Cut(strings.TrimSpace(line), " ")
	if !found {
		return 0, 0, false
	}
	var err1, err2 error
	offset, err1 = strconv.ParseInt(a, 10, 64)
	unix, err2 = strconv.ParseInt(b, 10, 64)
	return offset, unix, err1 == nil && err2 == nil && offset >= 0
}

// ReadLogTimes returns the entries of a times file that tell about the log from byte
// offset on: the last one at or before offset, then every later one. A missing file, or
// a line that cannot be read, gives no entry.
func (s *Store) ReadLogTimes(rel string, offset int64) ([][2]int64, error) {
	b, err := s.Read(rel)
	if err != nil {
		return nil, err
	}
	out := [][2]int64{}
	var before *[2]int64
	for _, line := range strings.Split(string(b), "\n") {
		off, at, ok := parseLogTime(line)
		if !ok {
			continue
		}
		if off <= offset {
			before = &[2]int64{off, at}
			continue
		}
		if before != nil {
			out = append(out, *before)
			before = nil
		}
		out = append(out, [2]int64{off, at})
	}
	if before != nil {
		out = append(out, *before)
	}
	return out, nil
}

// Remove deletes a file; a missing file is not an error.
func (s *Store) Remove(rel string) error {
	p, err := s.abs(rel)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
