package runner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"time"

	"agent-farm/internal/node/config"
)

// A Codex subscription login has no single key value: LoadCredential returns an
// empty Value for it, so nothing of auth.json would be masked. Every string of
// minTokenLen characters or more in the step's auth.json is hidden instead
// (spec 7.5 rule 2).
const (
	minTokenLen   = 20
	maxTokenLen   = 16 << 10
	maxTokenCount = 64
	maxAuthBytes  = 1 << 20
)

// codexAuthStrings returns the long strings of an auth.json, sorted, no repeats.
// Keys are not secret; only values are taken.
func codexAuthStrings(b []byte) []string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	set := map[string]bool{}
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			if len(t) >= minTokenLen && len(t) <= maxTokenLen && len(set) < maxTokenCount {
				set[t] = true
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		case map[string]any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	return sortedSet(set)
}

// refreshCodexTokens reads the step's own codex-home/auth.json (Codex may have
// refreshed the tokens in it) and the worker's stored login, and remembers their
// long strings for the masker. The stored login is read too because after a
// worker restart it still holds the tokens the step started with, while the
// step's copy holds only the refreshed ones. It reports whether the set
// changed. A step that does not use a Codex login does nothing.
func (s *Step) refreshCodexTokens() bool {
	if s.cred.Kind != config.KindCodexAuth {
		return false
	}
	var files [][]byte
	for _, dir := range []string{filepath.Join(s.dir, "codex-home"), s.r.Paths.CodexHomeDir()} {
		if b, err := ReadOutFile(dir, "auth.json", maxAuthBytes); err == nil && b != nil {
			files = append(files, b)
		}
	}
	if len(files) == 0 {
		return false
	}
	// A refreshed login adds strings; the old ones stay hidden, because the
	// agent may have printed them earlier.
	s.tokMu.Lock()
	defer s.tokMu.Unlock()
	set := map[string]bool{}
	for _, t := range s.codexTokens {
		set[t] = true
	}
	n := len(set)
	for _, b := range files {
		for _, t := range codexAuthStrings(b) {
			if len(set) < 4*maxTokenCount {
				set[t] = true
			}
		}
	}
	if len(set) == n {
		return false
	}
	s.codexTokens = sortedSet(set)
	return true
}

// watchCodexTokens re-reads the login while the container runs, so a token that
// Codex refreshes is hidden in the log lines that follow.
func (s *Step) watchCodexTokens(ctx context.Context) {
	if s.cred.Kind != config.KindCodexAuth {
		return
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s.refreshCodexTokens() {
				s.updateMasker()
			}
		}
	}
}
