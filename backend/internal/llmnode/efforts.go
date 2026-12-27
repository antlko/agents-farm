package llmnode

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"agent-farm/internal/protocol"
)

// The reasoning levels a model takes are reported per model (LLMInstalled.Efforts):
// nil says "not known", a list (possibly empty) says what the host listed. Nothing is
// guessed: Strata takes three levels on its API but names no model that uses them,
// Ollama names the levels of each model, any other server is not asked.

// strataEfforts are the levels /v1/chat/completions of Strata accepts in reasoning_effort
// (it also accepts "none", which is not a level).
var strataEfforts = []string{"low", "medium", "high"}

// setEfforts puts the levels a function gives on every entry of a snapshot. The function
// gets the model id of the entry (the base model, for an Ollama copy with a context).
func setEfforts(s *Snapshot, of func(model string) []string) {
	for i := range s.Loaded {
		s.Loaded[i].Efforts = slices.Clone(of(s.Loaded[i].Model))
	}
	for i := range s.Installed {
		s.Installed[i].Efforts = slices.Clone(of(s.Installed[i].Model))
	}
}

// parseOllamaThinking reads "thinking" of an /api/show answer: {"values": [...], "default": ...}.
// Booleans are on/off, strings are named levels; [false] is a model without thinking. The
// answer is nil (not known) when the key is missing or not that shape, else the named levels
// we know, in the order of protocol.LLMEfforts (empty when the model has only on/off).
func parseOllamaThinking(b []byte) []string {
	var top struct {
		Thinking *struct {
			Values []json.RawMessage `json:"values"`
		} `json:"thinking"`
	}
	if json.Unmarshal(b, &top) != nil || top.Thinking == nil || top.Thinking.Values == nil {
		return nil
	}
	out := []string{}
	for _, l := range protocol.LLMEfforts {
		for _, raw := range top.Thinking.Values {
			var v string
			if json.Unmarshal(raw, &v) == nil && v == l {
				out = append(out, l)
				break
			}
		}
	}
	return out
}

// How often and how much Ollama is asked. A model's answer is kept while its digest is the
// same, so a model is asked once; an answer that failed is asked again after a while. At
// most ollamaShowPerRead calls are made in one read, so many models never make a read slow.
const (
	ollamaShowPerRead = 3
	ollamaShowTimeout = 2 * time.Second
	ollamaShowRetry   = time.Minute
	ollamaShowRefresh = 30 * time.Minute
	ollamaEffortCache = 200 // entries kept; the oldest are dropped
)

type effortEntry struct {
	levels []string // nil = not known
	at     time.Time
	ok     bool // the call answered; false = it failed and is tried again after ollamaShowRetry
}

// ollamaEfforts is the cache of /api/show answers, by model name and digest.
type ollamaEfforts struct {
	mu  sync.Mutex
	m   map[string]effortEntry
	now func() time.Time
}

func (c *ollamaEfforts) lookup(key string) (effortEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	return e, ok
}

func (c *ollamaEfforts) store(key string, e effortEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]effortEntry{}
	}
	if _, has := c.m[key]; !has && len(c.m) >= ollamaEffortCache {
		oldest, first := "", true
		var t time.Time
		for k, v := range c.m {
			if first || v.at.Before(t) {
				oldest, t, first = k, v.at, false
			}
		}
		delete(c.m, oldest)
	}
	c.m[key] = e
}

// fresh says whether an entry is still good at now.
func (e effortEntry) fresh(now time.Time) bool {
	if e.ok {
		return now.Sub(e.at) < ollamaShowRefresh
	}
	return now.Sub(e.at) < ollamaShowRetry
}

// efforts gives the levels of each installed model (nil = not known), asking Ollama for
// at most ollamaShowPerRead models that are not in the cache. digests maps a model to the
// digest /api/tags gave ("" when none; then the name alone is the key).
func (o *OllamaHost) efforts(ctx context.Context, installed []protocol.LLMInstalled, digests map[string]string) map[string][]string {
	now := time.Now()
	if o.cache.now != nil { // tests only
		now = o.cache.now()
	}
	out := map[string][]string{}
	asked := 0
	for _, m := range installed {
		key := m.Model + "\x00" + digests[m.Model]
		e, have := o.cache.lookup(key)
		if !have || !e.fresh(now) {
			if asked >= ollamaShowPerRead || ctx.Err() != nil {
				out[m.Model] = e.levels // stale or nothing: what is known
				continue
			}
			asked++
			cctx, cancel := context.WithTimeout(ctx, ollamaShowTimeout)
			body, refusal, err := o.postBody(cctx, "/api/show", showBody(m.Model))
			cancel()
			e = effortEntry{at: now, ok: err == nil && refusal == ""}
			if e.ok {
				e.levels = parseOllamaThinking(body)
			}
			o.cache.store(key, e)
		}
		out[m.Model] = e.levels
	}
	return out
}

func showBody(model string) []byte {
	b, _ := json.Marshal(struct {
		Model string `json:"model"`
	}{model})
	return b
}
