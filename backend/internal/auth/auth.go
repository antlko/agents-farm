// Package auth handles the one admin account: argon2id passwords, session
// cookies (only the token hash is stored) and the login rate limit (spec 6.1).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/store"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters (OWASP minimum for argon2id: 19 MiB, t=2, p=1).
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
)

// SessionLife is the sliding session lifetime.
const SessionLife = 30 * 24 * time.Hour

// ErrInvalidPassword is returned for a wrong password or unknown account.
var ErrInvalidPassword = errors.New("wrong email or password")

// HashPassword returns an encoded argon2id hash.
func HashPassword(pw string) string {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// VerifyPassword checks pw against an encoded hash in constant time.
func VerifyPassword(pw, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var v int
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 || m > 1<<20 || t > 16 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash makes unknown-account logins cost the same as wrong passwords.
var dummyHash = HashPassword("not-a-real-password")

// Limiter allows n events per minute per key.
type Limiter struct {
	mu   sync.Mutex
	n    int
	hits map[string][]time.Time
}

// NewLimiter returns a limiter for n events per minute.
func NewLimiter(n int) *Limiter { return &Limiter{n: n, hits: map[string][]time.Time{}} }

// Allow records an attempt and reports whether it is within the limit.
func (l *Limiter) Allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := now.Add(-time.Minute)
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.n {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	if len(l.hits) > 10000 { // keep the map small under a flood of keys
		for k, v := range l.hits {
			if len(v) == 0 || !v[len(v)-1].After(cut) {
				delete(l.hits, k)
			}
		}
	}
	return true
}

// Auth is the session service.
type Auth struct {
	St     *store.Store
	Now    func() time.Time
	Secure bool
}

// Login checks credentials and starts a session; it returns the user and the
// raw cookie token.
func (a *Auth) Login(ctx context.Context, email, password string) (store.User, string, error) {
	u, err := a.St.Q().UserByEmail(ctx, strings.TrimSpace(email))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			VerifyPassword(password, dummyHash)
			return store.User{}, "", ErrInvalidPassword
		}
		return store.User{}, "", err
	}
	if !VerifyPassword(password, u.PasswordHash) {
		return store.User{}, "", ErrInvalidPassword
	}
	tok, err := a.Start(ctx, u.ID)
	return u, tok, err
}

// Start creates a session and returns its token.
func (a *Auth) Start(ctx context.Context, userID int64) (string, error) {
	tok := crypt.Token("")
	now := a.Now()
	return tok, a.St.Q().CreateSession(ctx, crypt.Hash(tok), userID, now, now.Add(SessionLife))
}

// Lookup finds the user of a session token and slides its expiry.
func (a *Auth) Lookup(ctx context.Context, token string) (store.User, error) {
	if token == "" {
		return store.User{}, store.ErrNotFound
	}
	h := crypt.Hash(token)
	s, err := a.St.Q().SessionByHash(ctx, h)
	if err != nil {
		return store.User{}, err
	}
	now := a.Now()
	if !now.Before(s.ExpiresAt) {
		_ = a.St.Q().DeleteSession(ctx, h)
		return store.User{}, store.ErrNotFound
	}
	if now.Sub(s.LastSeenAt) > time.Minute {
		_ = a.St.Q().TouchSession(ctx, h, now, now.Add(SessionLife))
	}
	return a.St.Q().UserByID(ctx, s.UserID)
}

// FromRequest returns the signed-in user of a request, if any.
func (a *Auth) FromRequest(r *http.Request) (store.User, string, bool) {
	c, err := r.Cookie(dto.SessionCookie)
	if err != nil || c.Value == "" {
		return store.User{}, "", false
	}
	u, err := a.Lookup(r.Context(), c.Value)
	return u, c.Value, err == nil
}

// SetCookie writes the session cookie.
func (a *Auth) SetCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{Name: dto.SessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: a.Secure,
		SameSite: http.SameSiteStrictMode, Expires: a.Now().Add(SessionLife), MaxAge: int(SessionLife.Seconds())})
}

// ClearCookie removes the session cookie.
func (a *Auth) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: dto.SessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: a.Secure,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

// Logout ends the session of the token.
func (a *Auth) Logout(ctx context.Context, token string) error {
	return a.St.Q().DeleteSession(ctx, crypt.Hash(token))
}

// ChangePassword verifies the current password and sets a new one, ending the
// user's other sessions.
func (a *Auth) ChangePassword(ctx context.Context, u store.User, keepToken, current, next string) error {
	if !VerifyPassword(current, u.PasswordHash) {
		return ErrInvalidPassword
	}
	return a.St.Tx(ctx, func(q store.Q) error {
		if err := q.SetPassword(ctx, u.ID, HashPassword(next)); err != nil {
			return err
		}
		return q.DeleteOtherSessions(ctx, u.ID, crypt.Hash(keepToken))
	})
}

// Gate bounds how many password hashes run at once, so a flood of sign-in
// attempts cannot exhaust memory (each argon2id hash uses about 19 MiB).
type Gate struct{ slots chan struct{} }

// NewGate allows n concurrent hashes.
func NewGate(n int) *Gate { return &Gate{slots: make(chan struct{}, n)} }

// Acquire waits up to wait for a free slot. The returned function releases it.
func (g *Gate) Acquire(ctx context.Context, wait time.Duration) (release func(), ok bool) {
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case g.slots <- struct{}{}:
		return func() { <-g.slots }, true
	case <-t.C:
	case <-ctx.Done():
	}
	return nil, false
}
