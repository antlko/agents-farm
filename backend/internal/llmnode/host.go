package llmnode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"agent-farm/internal/protocol"
)

// Host is one kind of local model server farm-llm can talk to: Strata, Ollama or
// any OpenAI-compatible server. Every host is read at 127.0.0.1:port only.
// Which of Load and Unload are ever called follows protocol.LLMCaps(Kind()); a
// kind that cannot returns an error from them.
type Host interface {
	Kind() string
	// Snapshot reads the server.
	Snapshot(ctx context.Context) Snapshot
	// Load asks for a model to be loaded; s is the snapshot taken just before.
	// contextLen is the context length in tokens to load it with (0: the server's own
	// choice). refusal is the server's own words when it says no; err is set when
	// nothing answered or the answer is not understood.
	Load(ctx context.Context, model string, keep bool, contextLen int, s Snapshot) (refusal string, err error)
	// Unload unloads one instance of a model (the id InstanceIDs gave).
	Unload(ctx context.Context, instanceID string) (refusal string, err error)
	// UsableInstance reports whether an instance id may be handed to Unload.
	UsableInstance(id string) bool
}

// JobReporter is a Host whose load runs as a job on the server (Strata): it names
// the job its last accepted Load started ("" when the answer had no usable id).
type JobReporter interface{ LastJobID() string }

// NewHost returns the host of a kind at a loopback port (nil for an unknown kind).
func NewHost(kind string, port int) Host {
	switch kind {
	case protocol.HostStrata:
		return NewStrata(port)
	case protocol.HostOllama:
		return NewOllama(port)
	case protocol.HostOpenAI:
		return NewOpenAI(port)
	}
	return nil
}

// HostName is how messages name the server of a kind.
func HostName(kind string) string {
	switch kind {
	case protocol.HostStrata:
		return "Strata"
	case protocol.HostOllama:
		return "Ollama"
	}
	return "The model server"
}

// DefaultPort is the usual port of a kind (0: there is none).
func DefaultPort(kind string) int {
	switch kind {
	case protocol.HostStrata:
		return DefaultStrataPort
	case protocol.HostOllama:
		return DefaultOllamaPort
	}
	return 0
}

const hostTimeout = 5 * time.Second

// client talks to one loopback port: no proxy, no redirects, small answers, a
// timeout. It sends no Origin, no Sec-Fetch-Site and no key.
type client struct {
	name string // how errors name the server
	// noKey: a 401 or 403 is "unexpected", not "needs a key" (Strata has no keys:
	// its 403 is its request guard)
	noKey bool
	// words5xx: a 5xx answer carries the server's own explanation
	words5xx bool
	base     string
	hc       *http.Client
}

func newClient(name string, port int, timeout time.Duration) *client {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	return &client{
		name: name,
		base: "http://" + addr,
		hc: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				Proxy:             nil, // never through a proxy
				DisableKeepAlives: true,
				DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{Timeout: hostTimeout}).DialContext(ctx, "tcp4", addr)
				},
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

var errTooBig = errors.New("the answer is too large")

// get returns the status and the body (at most max bytes). A transport error
// means nothing answered.
func (c *client) get(ctx context.Context, path string, max int64) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return 0, nil, err
	}
	return c.do(req, max)
}

func (c *client) do(req *http.Request, max int64) (int, []byte, error) {
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if int64(len(b)) > max {
		return resp.StatusCode, nil, errTooBig
	}
	return resp.StatusCode, b, nil
}

// fetch is a GET that is understood as far as the state of the server: the body
// of a 200, or the state to report instead (not running, needs a key, or not
// what was expected).
func (c *client) fetch(ctx context.Context, path string, max int64) ([]byte, string) {
	status, body, err := c.get(ctx, path, max)
	switch {
	case err != nil && (errors.Is(err, errTooBig) || status != 0):
		return nil, protocol.HostUnexpected
	case err != nil:
		return nil, protocol.HostNotRunning
	case !c.noKey && (status == http.StatusUnauthorized || status == http.StatusForbidden):
		return nil, protocol.HostNeedsKey
	case status != http.StatusOK:
		return nil, protocol.HostUnexpected
	}
	return body, ""
}

func (c *client) post(ctx context.Context, path string, body []byte) (refusal string, err error) {
	_, refusal, err = c.postBody(ctx, path, body)
	return refusal, err
}

// postBody is post that also returns the body of a 2xx answer (cut to maxOpAnswerBytes).
func (c *client) postBody(ctx context.Context, path string, body []byte) (answer []byte, refusal string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	status, b, err := c.do(req, maxOpAnswerBytes)
	if err != nil && status == 0 {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", errors.New(c.name + " did not answer")
	}
	switch {
	case status >= 200 && status < 300:
		return b, "", nil
	case status >= 400 && status < 500:
		if m := hostMessage(b); m != "" {
			return nil, m, nil
		}
		return nil, c.name + " refused the request (HTTP " + strconv.Itoa(status) + ").", nil
	case status >= 500 && c.words5xx:
		// Ollama says why a model did not load (out of memory) with a 500
		if m := hostMessage(b); m != "" {
			return nil, m, nil
		}
	}
	return nil, "", fmt.Errorf("%s answered HTTP %d", c.name, status)
}

// describeHost says in a line what a snapshot found.
func describeHost(kind string, s Snapshot, port int) string {
	switch s.State {
	case protocol.HostOK:
		return fmt.Sprintf("running at 127.0.0.1:%d", port)
	case protocol.HostNotRunning:
		return fmt.Sprintf("not running (nothing answers at 127.0.0.1:%d)", port)
	case protocol.HostNeedsKey:
		return fmt.Sprintf("answers at 127.0.0.1:%d, but wants an API key, and farm-llm sends none", port)
	}
	return fmt.Sprintf("answers at 127.0.0.1:%d, but not in a form this version of farm-llm understands", port)
}
