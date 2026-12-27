package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
)

func concrete(pattern string) (method, path string) {
	method, path, _ = strings.Cut(pattern, " ")
	r := strings.NewReplacer("{id}", "999999", "{rid}", "999999", "{step_id}", "999999", "{name}", "NAME", "{file}", "SHA256SUMS")
	return method, r.Replace(path)
}

// TestAuthSplitOnEveryRoute: node routes accept only a node key, dashboard
// routes accept only a session, public routes need neither.
func TestAuthSplitOnEveryRoute(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	node := e.newWorker("office")
	plain := &http.Client{}

	newCookie := func() string {
		u, err := e.k.St.Q().UserByEmail(e.k.Ctx, "admin@example.com")
		e.k.Must(err)
		tok, err := e.app.Auth.Start(e.k.Ctx, u.ID)
		e.k.Must(err)
		return dto.SessionCookie + "=" + tok
	}
	do := func(method, path string, hdr map[string]string, timeout bool) int {
		t.Helper()
		ctx := context.Background()
		if timeout {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
		}
		rq, _ := http.NewRequestWithContext(ctx, method, e.srv.URL+path, strings.NewReader("{}"))
		for k, v := range hdr {
			rq.Header.Set(k, v)
		}
		res, err := plain.Do(rq)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	origin := map[string]string{"Origin": e.srv.URL}
	nodeHdr := func(extra map[string]string) map[string]string {
		h := map[string]string{"Authorization": "Bearer " + node.key, protocol.HeaderProtocol: "1"}
		for k, v := range extra {
			h[k] = v
		}
		return h
	}

	sessionRoutes, publicRoutes := 0, 0
	for _, r := range e.app.Routes() {
		method, path := concrete(r.Pattern)
		label := r.Pattern
		switch r.Kind {
		case "session":
			sessionRoutes++
			if c := do(method, path, origin, false); c != 401 {
				t.Errorf("%s without credentials: %d, want 401", label, c)
			}
			if c := do(method, path, nodeHdr(origin), false); c != 401 {
				t.Errorf("%s with a node key: %d, want 401", label, c)
			}
			if c := do(method, path, map[string]string{"Cookie": dto.SessionCookie + "=forged-token", "Origin": e.srv.URL}, false); c != 401 {
				t.Errorf("%s with a forged cookie: %d, want 401", label, c)
			}
			c := do(method, path, map[string]string{"Cookie": newCookie(), "Origin": e.srv.URL}, path == "/api/events")
			if c == 401 || c == 403 {
				t.Errorf("%s with a session: %d, want it accepted", label, c)
			}
			if method != "GET" {
				if c := do(method, path, map[string]string{"Cookie": newCookie(), "Origin": "https://evil.example"}, false); c != 403 {
					t.Errorf("%s with a foreign Origin: %d, want 403", label, c)
				}
				if c := do(method, path, map[string]string{"Cookie": newCookie()}, false); c != 403 {
					t.Errorf("%s without Origin: %d, want 403", label, c)
				}
			}
		case "public":
			publicRoutes++
			// a wrong login is a 401 with its own code, not "unauthorized"
			if c := do(method, path, origin, false); (c == 401 && path != "/api/login") || c == 403 {
				t.Errorf("%s is public but answered %d", label, c)
			}
		default:
			t.Errorf("%s has unknown kind %q", label, r.Kind)
		}
	}
	nodeRoutes := 0
	for _, pat := range e.app.NodePatterns() {
		nodeRoutes++
		method, path := concrete(pat)
		if strings.HasSuffix(path, "/started") || strings.Contains(path, "/steps/") || strings.Contains(path, "/node/") {
			path += "?attempt=1&offset=0"
		}
		isRegister := strings.Contains(pat, protocol.PathRegister)
		if isRegister { // takes a one-time token instead of a key; a session must not help
			if c := do(method, path, map[string]string{"Cookie": newCookie(), protocol.HeaderProtocol: "1"}, false); c != 400 && c != 401 {
				t.Errorf("%s with only a session: %d", pat, c)
			}
			continue
		}
		if c := do(method, path, map[string]string{"Cookie": newCookie(), "Origin": e.srv.URL, protocol.HeaderProtocol: "1"}, false); c != 401 {
			t.Errorf("%s with a session: %d, want 401", pat, c)
		}
		if c := do(method, path, map[string]string{protocol.HeaderProtocol: "1"}, false); c != 401 {
			t.Errorf("%s without credentials: %d, want 401", pat, c)
		}
		if c := do(method, path, nodeHdr(nil), false); c == 401 {
			t.Errorf("%s with a valid node key: 401", pat)
		}
	}
	if sessionRoutes < 35 || publicRoutes < 7 || nodeRoutes != 11 {
		t.Fatalf("route tables look wrong: session=%d public=%d node=%d", sessionRoutes, publicRoutes, nodeRoutes)
	}
	// unknown API paths: JSON 404, never the app
	r := e.req(plain, "GET", "/api/does-not-exist", nil, nil)
	if r.StatusCode != 404 || !strings.Contains(string(r.Body), `"not_found"`) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("unknown api path: %d %s", r.StatusCode, r.Body)
	}
}
