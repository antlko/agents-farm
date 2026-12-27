package api_test

import (
	"agent-farm/internal/config"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
)

func TestSetupLoginFlow(t *testing.T) {
	e := newEnv(t)
	var s dto.SessionResponse
	e.mustStatus(e.browser("GET", "/api/session", nil), 200).JSON(&s)
	if s.State != "setup" || s.User != nil || s.PublicURL != e.srv.URL || s.Version != "test" {
		t.Fatalf("fresh: %+v", s)
	}
	setup := func(code, email, pw string) resp {
		return e.browser("POST", "/api/setup", dto.SetupRequest{SetupCode: code, Email: email, Name: "Ada", Password: pw})
	}
	if r := setup("wrong", "a@b.co", e.pass); r.StatusCode != 400 || !strings.Contains(string(r.Body), "bad_setup_code") || !strings.Contains(string(r.Body), "docker compose logs server") {
		t.Fatalf("bad code: %d %s", r.StatusCode, r.Body)
	}
	if r := setup(setupCode, "a@b.co", "short"); r.StatusCode != 400 || !strings.Contains(string(r.Body), `"password"`) {
		t.Fatalf("short password: %d %s", r.StatusCode, r.Body)
	}
	if r := setup(setupCode, "not-an-email", e.pass); r.StatusCode != 400 || !strings.Contains(string(r.Body), `"email"`) {
		t.Fatalf("bad email: %d %s", r.StatusCode, r.Body)
	}
	if r := e.req(e.web, "POST", "/api/setup", dto.SetupRequest{}, map[string]string{"Origin": "http://evil.test"}); r.StatusCode != 403 || !strings.Contains(string(r.Body), "bad_origin") {
		t.Fatalf("origin: %d %s", r.StatusCode, r.Body)
	}
	r := setup(setupCode, "Ada@Example.com", e.pass)
	e.mustStatus(r, 201).JSON(&s)
	if s.State != "signed_in" || s.User == nil || s.User.Email != "ada@example.com" || s.User.Name != "Ada" {
		t.Fatalf("created: %+v", s)
	}
	var cookie *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == dto.SessionCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge < 29*24*3600 || cookie.Path != "/" {
		t.Fatalf("cookie %+v", cookie)
	}
	if cookie.Secure {
		t.Fatal("http PUBLIC_URL must not set Secure")
	}
	// only the hash is stored
	var n int
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT count(*) FROM sessions WHERE token_hash = sha256($1::bytea)`, []byte(cookie.Value)).Scan(&n))
	if n != 1 {
		t.Fatal("session hash not found")
	}
	if r := setup(setupCode, "x@y.co", e.pass); r.StatusCode != 409 || !strings.Contains(string(r.Body), "setup_done") {
		t.Fatalf("second setup: %d %s", r.StatusCode, r.Body)
	}
	e.mustStatus(e.browser("GET", "/api/session", nil), 200).JSON(&s)
	if s.State != "signed_in" {
		t.Fatalf("state %+v", s)
	}
	// logout, then signed_out and a 401 on a protected call
	e.mustStatus(e.browser("POST", "/api/logout", nil), 204)
	e.mustStatus(e.browser("GET", "/api/session", nil), 200).JSON(&s)
	if s.State != "signed_out" {
		t.Fatalf("after logout %+v", s)
	}
	e.mustStatus(e.browser("GET", "/api/projects", nil), 401)
	// login: same error for unknown account and wrong password
	bad1 := e.browser("POST", "/api/login", dto.LoginRequest{Email: "ada@example.com", Password: "wrong-password!"})
	bad2 := e.browser("POST", "/api/login", dto.LoginRequest{Email: "nobody@example.com", Password: "wrong-password!"})
	if bad1.StatusCode != 401 || string(bad1.Body) != string(bad2.Body) || !strings.Contains(string(bad1.Body), "invalid_credentials") {
		t.Fatalf("login errors differ: %s vs %s", bad1.Body, bad2.Body)
	}
	e.mustStatus(e.browser("POST", "/api/login", dto.LoginRequest{Email: " ADA@example.com ", Password: e.pass}), 200).JSON(&s)
	if s.State != "signed_in" || s.User.Email != "ada@example.com" {
		t.Fatalf("login %+v", s)
	}
	e.mustStatus(e.browser("GET", "/api/projects", nil), 200)
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	e.mustStatus(e.browser("POST", "/api/logout", nil), 204)
	for i := 0; i < 10; i++ {
		if r := e.browser("POST", "/api/login", dto.LoginRequest{Email: "ada@example.com", Password: "wrong-password!"}); r.StatusCode != 401 {
			t.Fatalf("attempt %d: %d", i, r.StatusCode)
		}
	}
	if r := e.browser("POST", "/api/login", dto.LoginRequest{Email: "ada@example.com", Password: e.pass}); r.StatusCode != 429 || !strings.Contains(string(r.Body), "rate_limited") {
		t.Fatalf("11th attempt: %d %s", r.StatusCode, r.Body)
	}
	// a different email is not affected
	if r := e.browser("POST", "/api/login", dto.LoginRequest{Email: "other@example.com", Password: "x"}); r.StatusCode != 401 {
		t.Fatalf("other email: %d", r.StatusCode)
	}
}

func TestLoginRateLimitIsPerAddress(t *testing.T) {
	login := func(e *env, ip, email string) int {
		h := map[string]string{}
		if ip != "" {
			h["X-Forwarded-For"] = ip
		}
		return e.req(e.web, "POST", "/api/login", dto.LoginRequest{Email: email, Password: "wrong-password!"}, h).StatusCode
	}
	// Default: X-Forwarded-For is ignored, so it cannot be used to dodge the limit.
	e := newEnv(t)
	e.signUp()
	for i := 0; i < 10; i++ {
		login(e, "1.1.1.1", "admin@example.com")
	}
	if c := login(e, "2.2.2.2", "admin@example.com"); c != 429 {
		t.Fatalf("header must be ignored without TRUST_FORWARDED_FOR: %d", c)
	}
	// Trusted proxy: an attacker's address cannot lock the admin out from another one.
	e = newEnvWith(t, func(c *config.Config) { c.TrustForwardedFor = true })
	e.signUp()
	for i := 0; i < 10; i++ {
		login(e, "9.9.9.9", "admin@example.com")
	}
	if c := login(e, "9.9.9.9", "admin@example.com"); c != 429 {
		t.Fatalf("attacker address should be limited: %d", c)
	}
	if r := e.req(e.web, "POST", "/api/login", dto.LoginRequest{Email: "admin@example.com", Password: e.pass}, map[string]string{"X-Forwarded-For": "8.8.8.8, 3.3.3.3"}); r.StatusCode != 200 {
		t.Fatalf("admin from another address: %d %s", r.StatusCode, r.Body)
	}
	// Many different emails from one address hit the per-address cap.
	for i := 0; i < 30; i++ {
		login(e, "7.7.7.7", fmt.Sprintf("u%d@example.com", i))
	}
	if c := login(e, "7.7.7.7", "fresh@example.com"); c != 429 {
		t.Fatalf("per-address cap: %d", c)
	}
}

func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	other := &http.Client{Jar: e.web.Jar}
	_ = other
	// a second browser
	second := newBrowser()
	e.mustStatus(e.req(second, "POST", "/api/login", dto.LoginRequest{Email: "admin@example.com", Password: e.pass}, nil), 200)
	e.mustStatus(e.req(second, "GET", "/api/projects", nil, nil), 200)

	if r := e.browser("POST", "/api/account/password", dto.PasswordRequest{Current: "nope-nope-nope", New: "another-long-password"}); r.StatusCode != 400 || !strings.Contains(string(r.Body), `"current"`) {
		t.Fatalf("wrong current: %d %s", r.StatusCode, r.Body)
	}
	if r := e.browser("POST", "/api/account/password", dto.PasswordRequest{Current: e.pass, New: "short"}); r.StatusCode != 400 {
		t.Fatalf("short new: %d", r.StatusCode)
	}
	e.mustStatus(e.browser("POST", "/api/account/password", dto.PasswordRequest{Current: e.pass, New: "another-long-password"}), 204)
	e.mustStatus(e.browser("GET", "/api/projects", nil), 200)          // this session stays
	e.mustStatus(e.req(second, "GET", "/api/projects", nil, nil), 401) // the other one ended
	e.mustStatus(e.req(newBrowser(), "POST", "/api/login", dto.LoginRequest{Email: "admin@example.com", Password: e.pass}, nil), 401)
	e.mustStatus(e.req(newBrowser(), "POST", "/api/login", dto.LoginRequest{Email: "admin@example.com", Password: "another-long-password"}, nil), 200)
}
