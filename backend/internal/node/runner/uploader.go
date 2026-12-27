package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"agent-farm/internal/node/client"
	"agent-farm/internal/protocol"
)

// uploader sends the log file to the server in chunks, resuming at the
// server's next_offset (spec 6.6, 7.2 step 3).
type uploader struct {
	c       *client.Client
	stepID  int64
	attempt int
	path    string

	flushMu  sync.Mutex // one flush at a time, so no chunk is posted twice
	mu       sync.Mutex
	uploaded int64
	stale    bool
	lastErr  error
}

func newUploader(c *client.Client, stepID int64, attempt int, path string) *uploader {
	return &uploader{c: c, stepID: stepID, attempt: attempt, path: path}
}

func (u *uploader) Offset() int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.uploaded
}

func (u *uploader) Stale() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.stale
}

// flush uploads what is available; it reports whether the file was fully sent.
func (u *uploader) flush(ctx context.Context) (bool, error) {
	u.flushMu.Lock()
	defer u.flushMu.Unlock()
	for {
		fi, err := os.Stat(u.path)
		if err != nil {
			return false, err
		}
		u.mu.Lock()
		off := u.uploaded
		u.mu.Unlock()
		if off >= fi.Size() {
			return true, nil
		}
		f, err := os.Open(u.path)
		if err != nil {
			return false, err
		}
		n := fi.Size() - off
		if n > protocol.MaxLogChunk {
			n = protocol.MaxLogChunk
		}
		buf := make([]byte, n)
		_, err = f.ReadAt(buf, off)
		f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		next, err := u.c.PostLogs(ctx, u.stepID, u.attempt, off, buf)
		if err != nil {
			var ae *client.APIError
			if errors.As(err, &ae) && ae.Code == protocol.ErrOffsetMismatch && ae.NextOffset != nil {
				u.mu.Lock()
				u.uploaded = *ae.NextOffset
				u.mu.Unlock()
				continue
			}
			if client.IsStale(err) {
				u.mu.Lock()
				u.stale = true
				u.mu.Unlock()
				return false, err
			}
			return false, err
		}
		u.mu.Lock()
		u.uploaded = next
		u.mu.Unlock()
	}
}

// Run flushes every second until ctx ends.
func (u *uploader) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := u.flush(ctx); err != nil {
				u.mu.Lock()
				u.lastErr = err
				u.mu.Unlock()
			}
		}
	}
}

// Drain blocks until the whole file is on the server, retrying with backoff.
// It returns early (nil) when the attempt turned stale.
func (u *uploader) Drain(ctx context.Context) error {
	for n := 0; ; n++ {
		done, _ := u.flush(ctx)
		if done {
			return nil
		}
		if u.Stale() {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if serr := u.c.Sleep(ctx, client.Backoff(n, u.c.Rand())); serr != nil {
			return serr
		}
	}
}
