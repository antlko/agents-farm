package api

import (
	"net/http/httptest"
	"testing"

	"agent-farm/internal/config"
)

func TestClientIPUsesLastForwardedEntryAcrossHeaderLines(t *testing.T) {
	a := &App{Cfg: config.Config{TrustForwardedFor: true}}
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Add("X-Forwarded-For", "6.6.6.6")
	r.Header.Add("X-Forwarded-For", "9.9.9.9")
	if got := a.clientIP(r); got != "9.9.9.9" {
		t.Fatalf("got %s", got)
	}
}
