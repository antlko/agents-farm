package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/auth"
	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/store"
)

func TestHealthcheck(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte("ok\n"))
	}))
	defer ok.Close()
	t.Setenv("LISTEN_ADDR", strings.TrimPrefix(ok.URL, "http://"))
	if err := healthcheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer bad.Close()
	t.Setenv("LISTEN_ADDR", strings.TrimPrefix(bad.URL, "http://"))
	if err := healthcheck(context.Background()); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("503: %v", err)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	t.Setenv("LISTEN_ADDR", addr)
	if err := healthcheck(context.Background()); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("closed port: %v", err)
	}
	t.Setenv("LISTEN_ADDR", ":notaport")
	if err := healthcheck(context.Background()); err == nil {
		t.Fatal("bad address accepted")
	}
}

func TestResetPassword(t *testing.T) {
	pool, dsn := dbtest.New(t)
	st := store.New(pool)
	ctx := context.Background()
	u, err := st.CreateFirstUser(ctx, "ada@example.com", "Ada", auth.HashPassword("old-password-1"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Q().CreateSession(ctx, []byte("hash"), u.ID, time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", dsn)
	feed := func(text string) {
		r, w, _ := os.Pipe()
		w.WriteString(text)
		w.Close()
		old := os.Stdin
		os.Stdin = r
		t.Cleanup(func() { os.Stdin = old })
	}
	if err := resetPassword(ctx, nil); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("usage: %v", err)
	}
	feed("x\n")
	if err := resetPassword(ctx, []string{"nobody@example.com"}); err == nil || !strings.Contains(err.Error(), "no account") {
		t.Fatalf("unknown: %v", err)
	}
	feed("short\n")
	if err := resetPassword(ctx, []string{"ada@example.com"}); err == nil || !strings.Contains(err.Error(), "at least 10") {
		t.Fatalf("short: %v", err)
	}
	feed("a-brand-new-password\n")
	if err := resetPassword(ctx, []string{"ADA@example.com"}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Q().UserByEmail(ctx, "ada@example.com")
	if !auth.VerifyPassword("a-brand-new-password", got.PasswordHash) || auth.VerifyPassword("old-password-1", got.PasswordHash) {
		t.Fatal("password not changed")
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sessions left: %d %v", n, err)
	}
	t.Setenv("DATABASE_URL", "")
	if err := resetPassword(ctx, []string{"ada@example.com"}); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("no dsn: %v", err)
	}
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	if err := run([]string{"frobnicate"}); err == nil || !strings.Contains(err.Error(), "server healthcheck") {
		t.Fatalf("%v", err)
	}
}

func TestHelpPrintsUsage(t *testing.T) {
	var b strings.Builder
	usage(&b)
	for _, want := range []string{"Usage:", "server healthcheck", "server reset-password EMAIL", "TRUST_FORWARDED_FOR"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("usage lacks %q:\n%s", want, b.String())
		}
	}
	if err := run([]string{"--help"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"bogus"}); err == nil || !strings.Contains(err.Error(), "--help") {
		t.Fatalf("unknown: %v", err)
	}
}
