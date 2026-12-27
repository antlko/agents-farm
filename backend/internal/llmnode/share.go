package llmnode

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// shareEvery is how long a share result is reused (the check opens a connection).
const shareEvery = 15 * time.Second

// Sharer finds out whether the model server's OpenAI-compatible listener (Strata's
// sharing, the port after the app's own; Ollama and the others serve it on their own port) answers on this machine's own network address, the one other
// machines would use. 200, 401 and 403 on /v1/models all mean it is on.
type Sharer struct {
	// FarmAddr is host:port of the farm; the local address on the route to it is
	// the one reported. Empty when Override is set.
	FarmAddr string
	Port     int
	Override string // base address from --share-url (without /v1), "" to find it
	hc       *http.Client

	mu   sync.Mutex
	at   time.Time
	last protocol.LLMShare
}

// NewSharer builds a sharer from the farm's address (a URL) and the settings.
func NewSharer(serverURL string, port int, override string) *Sharer {
	s := &Sharer{Port: port, Override: override, hc: &http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if u, err := url.Parse(serverURL); err == nil {
		p := u.Port()
		if p == "" {
			p = "443"
			if u.Scheme == "http" {
				p = "80"
			}
		}
		s.FarmAddr = net.JoinHostPort(u.Hostname(), p)
	}
	return s
}

// localIP is this machine's address on the route to the farm. A UDP "connection"
// sends nothing; it only makes the system pick the interface.
func localIP(farmAddr string) string {
	c, err := net.DialTimeout("udp", farmAddr, 2*time.Second)
	if err != nil {
		return ""
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP != nil && !a.IP.IsUnspecified() {
		return a.IP.String()
	}
	return ""
}

// Base is the address of the listener ("" when it cannot be known).
func (s *Sharer) Base() string {
	if s.Override != "" {
		return s.Override
	}
	ip := localIP(s.FarmAddr)
	if ip == "" {
		return ""
	}
	return "http://" + net.JoinHostPort(ip, strconv.Itoa(s.Port))
}

// Check returns the share state, reusing a result younger than shareEvery.
func (s *Sharer) Check(ctx context.Context, now time.Time) protocol.LLMShare {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.at.IsZero() && now.Sub(s.at) < shareEvery {
		return s.last
	}
	out := protocol.LLMShare{State: protocol.ShareOff}
	if base := s.Base(); base != "" {
		out.URL = cleanField(base)
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models", nil); err == nil {
			if resp, err := s.hc.Do(req); err == nil {
				resp.Body.Close()
				if c := resp.StatusCode; c == 200 || c == 401 || c == 403 {
					out.State = protocol.ShareOn
				}
			}
		}
	}
	if ctx.Err() == nil {
		s.at, s.last = now, out
	}
	return out
}

// ValidateShareURL checks a --share-url and returns it without /v1.
func ValidateShareURL(raw string) (string, error) {
	u, err := config.ValidateEndpoint(raw)
	if err != nil {
		return "", err
	}
	if pu, err := url.Parse(u); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
		return "", errBadShare
	}
	return u, nil
}

var errBadShare = &APIError{Code: "invalid", Message: "the share address must start with http:// or https://"}
