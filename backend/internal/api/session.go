package api

import (
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/auth"
	"agent-farm/internal/httpx"
	"agent-farm/internal/store"
)

func (a *App) sessionBody(state string, u *store.User) dto.SessionResponse {
	out := dto.SessionResponse{State: state, PublicURL: a.Cfg.PublicURL, Version: a.Version}
	if u != nil {
		out.User = &dto.User{ID: u.ID, Email: u.Email, Name: u.Name}
	}
	return out
}

func (a *App) getSession(w http.ResponseWriter, r *http.Request) {
	if u, _, ok := a.Auth.FromRequest(r); ok {
		httpx.JSON(w, http.StatusOK, a.sessionBody(dto.SessionSignedIn, &u))
		return
	}
	n, err := a.St.Q().CountUsers(r.Context())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if n == 0 {
		httpx.JSON(w, http.StatusOK, a.sessionBody(dto.SessionSetup, nil))
		return
	}
	httpx.JSON(w, http.StatusOK, a.sessionBody(dto.SessionSignedOut, nil))
}

func (a *App) setup(w http.ResponseWriter, r *http.Request) {
	var req dto.SetupRequest
	if !httpx.Read(w, r, &req, 16<<10) {
		return
	}
	ctx := r.Context()
	n, err := a.St.Q().CountUsers(ctx)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if n > 0 {
		httpx.Err(w, dto.ErrSetupDone, "The first account already exists. Sign in instead.", nil)
		return
	}
	if !a.allowAttempt(w, r, "setup", "") {
		return
	}
	want := a.Cfg.AdminSetupToken.Reveal()
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.SetupCode)), []byte(want)) != 1 {
		httpx.Err(w, dto.ErrBadSetupCode, "That setup code is not right. Look it up with: docker compose logs server", map[string]string{"setup_code": "That setup code is not right."})
		return
	}
	email, name := strings.ToLower(strings.TrimSpace(req.Email)), strings.TrimSpace(req.Name)
	fields := map[string]string{}
	if _, err := mail.ParseAddress(email); err != nil || !strings.Contains(email, "@") {
		fields["email"] = "Enter a valid email address."
	}
	if name == "" {
		fields["name"] = "Enter your name."
	}
	if len([]rune(req.Password)) < dto.MinPasswordLen {
		fields["password"] = "Use at least 10 characters."
	}
	if len(fields) > 0 {
		httpx.Err(w, dto.ErrInvalid, "Check the highlighted fields.", fields)
		return
	}
	release, ok := a.hashing.Acquire(ctx, hashWait)
	if !ok {
		busy(w)
		return
	}
	hash := auth.HashPassword(req.Password)
	release()
	u, err := a.St.CreateFirstUser(ctx, email, name, hash, a.F.Now())
	if errors.Is(err, store.ErrDuplicate) {
		httpx.Err(w, dto.ErrSetupDone, "The first account already exists. Sign in instead.", nil)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	tok, err := a.Auth.Start(ctx, u.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Auth.SetCookie(w, tok)
	httpx.JSON(w, http.StatusCreated, a.sessionBody(dto.SessionSignedIn, &u))
}

func (a *App) loginH(w http.ResponseWriter, r *http.Request) {
	var req dto.LoginRequest
	if !httpx.Read(w, r, &req, 8<<10) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !a.allowAttempt(w, r, "login", email) {
		return
	}
	release, ok := a.hashing.Acquire(r.Context(), hashWait)
	if !ok {
		busy(w)
		return
	}
	u, tok, err := a.Auth.Login(r.Context(), email, req.Password)
	release()
	if errors.Is(err, auth.ErrInvalidPassword) {
		httpx.Err(w, dto.ErrInvalidCredential, "Wrong email or password.", nil)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Auth.SetCookie(w, tok)
	httpx.JSON(w, http.StatusOK, a.sessionBody(dto.SessionSignedIn, &u))
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(dto.SessionCookie); err == nil {
		_ = a.Auth.Logout(r.Context(), c.Value)
	}
	a.Auth.ClearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) changePassword(w http.ResponseWriter, r *http.Request, u store.User, tok string) {
	var req dto.PasswordRequest
	if !httpx.Read(w, r, &req, 8<<10) {
		return
	}
	if len([]rune(req.New)) < dto.MinPasswordLen {
		httpx.Err(w, dto.ErrInvalid, "Use at least 10 characters.", map[string]string{"new": "Use at least 10 characters."})
		return
	}
	if !a.allowAttempt(w, r, "password", u.Email) {
		return
	}
	release, ok := a.hashing.Acquire(r.Context(), hashWait)
	if !ok {
		busy(w)
		return
	}
	err := a.Auth.ChangePassword(r.Context(), u, tok, req.Current, req.New)
	release()
	if err != nil {
		if errors.Is(err, auth.ErrInvalidPassword) {
			httpx.Err(w, dto.ErrInvalid, "The current password is not right.", map[string]string{"current": "The current password is not right."})
			return
		}
		httpx.FromError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// hashWait is how long a request waits for a free hashing slot.
const hashWait = 3 * time.Second

func busy(w http.ResponseWriter) {
	httpx.Err(w, dto.ErrRateLimited, "The server is busy checking passwords. Try again in a few seconds.", nil)
}

// clientIP is the connection address. Only with TRUST_FORWARDED_FOR=true is
// the last X-Forwarded-For entry (added by your own reverse proxy) used.
func (a *App) clientIP(r *http.Request) string {
	if a.Cfg.TrustForwardedFor {
		parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// allowAttempt applies the per address+email limit and the per address limit.
// Keys include the address, so one address cannot use up the budget another
// address (for example the admin) needs.
func (a *App) allowAttempt(w http.ResponseWriter, r *http.Request, what, email string) bool {
	ip, now := a.clientIP(r), a.F.Now()
	if a.loginIP.Allow(what+"-ip:"+ip, now) && a.login.Allow(what+":"+ip+"|"+email, now) {
		return true
	}
	httpx.Err(w, dto.ErrRateLimited, "Too many attempts from this address. Wait a minute and try again.", nil)
	return false
}
