package llmnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/protocol"
)

// DefaultOllamaPort is where Ollama listens unless OLLAMA_HOST says otherwise.
const DefaultOllamaPort = 11434

// preloadTimeout bounds the one call that may take long: Ollama answers a
// preload (a generate request with no prompt) only when the model is loaded. It
// is a variable for tests.
var preloadTimeout = 10 * time.Minute

// OllamaHost reads and commands Ollama at 127.0.0.1:port: GET /api/tags (installed),
// GET /api/ps (loaded), POST /api/generate with keep_alive (load, unload). Ollama
// reports no memory, so the four numbers stay null. A model name travels only in
// a JSON body, never in a path.
type OllamaHost struct {
	*client
	slow *client // the preload only: the same rules, a longer time
	// cache keeps what /api/show said about each model's reasoning levels (efforts.go)
	cache ollamaEfforts
}

// NewOllama returns a host reader for Ollama on this machine's loopback port.
func NewOllama(port int) *OllamaHost {
	o := &OllamaHost{client: newClient("Ollama", port, hostTimeout), slow: newClient("Ollama", port, preloadTimeout+5*time.Second)}
	o.client.words5xx, o.slow.words5xx = true, true
	return o
}

func (o *OllamaHost) Kind() string { return protocol.HostOllama }

func (o *OllamaHost) Snapshot(ctx context.Context) Snapshot {
	body, state := o.fetch(ctx, "/api/tags", maxNativeBytes)
	if state != "" {
		return Snapshot{State: state}
	}
	tags := body
	installed, ok := parseOllamaTags(body)
	if !ok {
		return Snapshot{State: protocol.HostUnexpected}
	}
	body, state = o.fetch(ctx, "/api/ps", maxNativeBytes)
	if state != "" {
		return Snapshot{State: state}
	}
	s, ok := parseOllamaPS(body)
	if !ok {
		return Snapshot{State: protocol.HostUnexpected}
	}
	s.Installed = installed
	s.derived = map[string]bool{}
	digests := map[string]string{}
	entries, _ := ollamaList(tags)
	for _, e := range entries {
		if name := ollamaName(e); name != "" {
			if _, _, ok := ollamaDerived(name); ok {
				s.derived[name] = true
			}
			digests[name] = strField(e, "digest")
		}
	}
	levels := o.efforts(ctx, s.Installed, digests)
	setEfforts(&s, func(model string) []string { return levels[model] })
	s.State = protocol.HostOK
	return s
}

// The agents call Ollama on /v1, which cannot carry num_ctx, and Ollama then loads
// the model again with its own default. So a context chosen at the farm is made a
// property of a model entry: a copy "<model>-farmctx<N>" of the model (the weights are
// shared, so it costs no disk) with the parameter num_ctx N, created through
// /api/create and then preloaded by that name. The farm never deletes anything from
// Ollama, and shows these copies as the model they are of, never as models of their own.
const ollamaCtxSuffix = "-farmctx"

// A model named without a tag gets a copy that Ollama lists with ":latest" after it.
var ollamaDerivedRe = regexp.MustCompile(`^(.+)` + ollamaCtxSuffix + `([0-9]{1,9})(:latest)?$`)

// ollamaDerived splits the name of one of the farm's copies into the model it is of and
// its context; ok is false for any other name (and for a number out of range).
func ollamaDerived(name string) (base string, ctxLen int, ok bool) {
	m := ollamaDerivedRe.FindStringSubmatch(name)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n < protocol.MinLLMContext || n > protocol.MaxLLMContext {
		return "", 0, false
	}
	return m[1], n, true
}

// ollamaModel is the one thing that carries a model name in a body.
type ollamaModel struct {
	Model     string `json:"model"`
	KeepAlive int    `json:"keep_alive"`
}

func keepAliveBody(model string, keepAlive int) []byte {
	b, _ := json.Marshal(ollamaModel{model, keepAlive})
	return b
}

// Load preloads the model and keeps it (keep_alive -1: until it is unloaded). It
// blocks until Ollama has loaded the model, so the caller runs it in the
// background. keep false first unloads the other loaded models (every entry but the
// one that is preloaded, so an older copy of this model with another context goes too).
// contextLen > 0 loads the model's copy with that context (created first when it
// does not exist yet, see ollamaCtxSuffix).
func (o *OllamaHost) Load(ctx context.Context, model string, keep bool, contextLen int, s Snapshot) (refusal string, err error) {
	target := model
	if contextLen > 0 {
		target = model + ollamaCtxSuffix + strconv.Itoa(contextLen)
		// Ollama adds the tag itself: ask for the name it will list
		if !strings.Contains(model[strings.LastIndex(model, "/")+1:], ":") {
			target += ":latest"
		}
		if len(target) > protocol.MaxLLMString {
			return "", errors.New("the model name is too long to make a copy with a context")
		}
	}
	// the copy first: when Ollama cannot make it, what is loaded stays loaded
	if contextLen > 0 && !s.derived[target] {
		body, _ := json.Marshal(struct {
			Model      string         `json:"model"`
			From       string         `json:"from"`
			Parameters map[string]int `json:"parameters"`
			Stream     bool           `json:"stream"`
		}{target, model, map[string]int{"num_ctx": contextLen}, false})
		if refusal, err = o.slow.post(ctx, "/api/create", body); refusal != "" || err != nil {
			if refusal != "" {
				refusal = fmt.Sprintf("Ollama could not make a copy of %s with a context of %d: %s", model, contextLen, refusal)
			}
			return refusal, err
		}
	}
	if !keep {
		for _, l := range s.Loaded {
			name := l.APIModelID
			if name == "" {
				name = l.Model
			}
			if name == target {
				continue
			}
			if refusal, err = o.post(ctx, "/api/generate", keepAliveBody(name, 0)); refusal != "" || err != nil {
				return refusal, err
			}
		}
	}
	return o.slow.post(ctx, "/api/generate", keepAliveBody(target, -1))
}

// Unload unloads a model (its id here is its name). Ollama does not refuse it
// because the model is busy.
func (o *OllamaHost) Unload(ctx context.Context, id string) (refusal string, err error) {
	if !o.UsableInstance(id) {
		return "", errors.New("the model name is not usable")
	}
	return o.post(ctx, "/api/generate", keepAliveBody(id, 0))
}

func (o *OllamaHost) UsableInstance(id string) bool {
	return id != "" && len(id) <= protocol.MaxLLMString
}

// ollamaList reads {"models":[...]}; ok is false when it is not that shape or
// when entries came but none had a name.
func ollamaList(b []byte) (entries []map[string]json.RawMessage, ok bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil {
		return nil, false
	}
	raw, has := top["models"]
	if !has {
		return nil, false
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil || list == nil {
		return nil, false
	}
	for _, r := range list {
		var o map[string]json.RawMessage
		if json.Unmarshal(r, &o) != nil || o == nil {
			return nil, false
		}
		entries = append(entries, o)
	}
	return entries, true
}

func ollamaName(o map[string]json.RawMessage) string {
	if n := strField(o, "name"); n != "" {
		return n
	}
	return strField(o, "model")
}

func parseOllamaTags(b []byte) ([]protocol.LLMInstalled, bool) {
	entries, ok := ollamaList(b)
	if !ok {
		return nil, false
	}
	out := []protocol.LLMInstalled{}
	seen := 0
	for _, o := range entries {
		name := ollamaName(o)
		if name == "" {
			continue
		}
		seen++
		// a cloud model is listed but runs elsewhere: it is not loaded from here
		if strField(o, "remote_host") != "" || strField(o, "remote_model") != "" {
			continue
		}
		// the farm's own copies of a model (a context) are the model, not a model of their own
		if _, _, ok := ollamaDerived(name); ok {
			continue
		}
		var disk *float64
		if sz := numField(o, "size"); sz != nil && *sz > 0 {
			gb := *sz / 1e9
			disk = &gb
		}
		if len(out) < protocol.MaxLLMModels {
			out = append(out, protocol.LLMInstalled{Model: name, Name: name, Ready: true, DiskGB: disk})
		}
	}
	if len(entries) > 0 && seen == 0 {
		return nil, false
	}
	return out, true
}

func parseOllamaPS(b []byte) (Snapshot, bool) {
	entries, ok := ollamaList(b)
	if !ok {
		return Snapshot{}, false
	}
	s := Snapshot{Loaded: []protocol.LLMLoaded{}, Installed: []protocol.LLMInstalled{}, readyIDs: map[string]bool{}}
	for _, o := range entries {
		name := ollamaName(o)
		if name == "" {
			continue
		}
		base, asked := name, 0
		if b, n, ok := ollamaDerived(name); ok {
			base, asked = b, n
		}
		s.readyIDs[name], s.readyIDs[base] = true, true
		l := protocol.LLMLoaded{Model: base, APIModelID: name, Status: StatusReady}
		if asked > 0 {
			// a copy made for a context: that context is what was asked, and what it is
			l.Context, l.AskedContext = &asked, &asked
		} else if c := numField(o, "context_length"); c != nil && *c > 0 && *c == float64(int64(*c)) && *c < 1<<31 {
			n := int(*c)
			l.Context = &n
		}
		s.instances = append(s.instances, instanceRef{model: base, id: name, api: name, status: StatusReady, loaded: l.Context, asked: l.AskedContext})
		if len(s.Loaded) < protocol.MaxLLMModels {
			s.Loaded = append(s.Loaded, l)
		}
	}
	if len(entries) > 0 && len(s.instances) == 0 {
		return Snapshot{}, false
	}
	return s, true
}
