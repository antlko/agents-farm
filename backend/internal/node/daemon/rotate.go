package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// RotatingFile is the node log: 5 files of 20 MB.
type RotatingFile struct {
	Path  string
	Max   int64
	Files int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// NewRotatingFile opens (appending) the node log.
func NewRotatingFile(path string) (*RotatingFile, error) {
	r := &RotatingFile{Path: path, Max: 20 << 20, Files: 5}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return r, r.open()
}

func (r *RotatingFile) open() error {
	f, err := os.OpenFile(r.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	fi, _ := f.Stat()
	r.f, r.size = f, fi.Size()
	return nil
}

// Write appends p, rotating first when the file would exceed Max.
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size+int64(len(p)) > r.Max {
		r.f.Close()
		for i := r.Files - 1; i >= 1; i-- {
			from := r.Path
			if i > 1 {
				from = fmt.Sprintf("%s.%d", r.Path, i-1)
			}
			_ = os.Rename(from, fmt.Sprintf("%s.%d", r.Path, i))
		}
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// Close closes the file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.f.Close()
}
