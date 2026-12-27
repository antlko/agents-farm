package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

func fast(c *Client) *Client {
	c.Sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	c.Rand = func() float64 { return 0 }
	return c
}

func TestBackoffBounds(t *testing.T) {
	if d := Backoff(0, 1); d != 500*time.Millisecond {
		t.Fatalf("first delay %v", d)
	}
	if d := Backoff(0, 0); d != 375*time.Millisecond {
		t.Fatalf("jitter low %v", d)
	}
	for n := 0; n < 40; n++ {
		if d := Backoff(n, 0.999); d > 30*time.Second {
			t.Fatalf("n=%d delay %v above cap", n, d)
		}
	}
	if Backoff(20, 1) != 30*time.Second {
		t.Fatalf("cap not reached")
	}
}

func TestHeadersAndAuth(t *testing.T) {
	var gotAuth, gotProto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotProto = r.Header.Get("Authorization"), r.Header.Get(protocol.HeaderProtocol)
		w.Write([]byte(`{"worker_id":3,"name":"n","slot_cpus":2,"slot_memory_mb":4096,"heartbeat_s":10,"claim_interval_s":3,"lease_s":60}`))
	}))
	defer srv.Close()
	c := fast(New(srv.URL, "fnk_abc", "1"))
	h, err := c.Hello(context.Background(), protocol.HelloRequest{Capabilities: []string{}, Profiles: []protocol.Profile{}})
	if err != nil || h.WorkerID != 3 {
		t.Fatalf("hello: %v %+v", err, h)
	}
	if gotAuth != "Bearer fnk_abc" || gotProto != "1" {
		t.Fatalf("headers auth=%q proto=%q", gotAuth, gotProto)
	}
}

func TestRetriesNetworkAndServerErrorsOnly(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	c := fast(New(srv.URL, "k", "1"))
	if err := c.Started(context.Background(), 5, 1, "abc"); err != nil || n.Load() != 3 {
		t.Fatalf("err=%v calls=%d", err, n.Load())
	}
	// 4xx is final
	n.Store(0)
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(protocol.ErrorBody{Error: protocol.ErrStaleAttempt, Message: "old"})
	}))
	defer srv2.Close()
	c = fast(New(srv2.URL, "k", "1"))
	err := c.Started(context.Background(), 5, 1, "abc")
	if !IsStale(err) || n.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, n.Load())
	}
}

func TestLogsOffsetMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		off := int64(40)
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(protocol.ErrorBody{Error: protocol.ErrOffsetMismatch, NextOffset: &off})
	}))
	defer srv.Close()
	c := fast(New(srv.URL, "k", "1"))
	_, err := c.PostLogs(context.Background(), 1, 1, 0, []byte("x"))
	var ae *APIError
	if !IsCode(err, protocol.ErrOffsetMismatch) || !asAPI(err, &ae) || ae.NextOffset == nil || *ae.NextOffset != 40 {
		t.Fatalf("err=%v", err)
	}
}

func asAPI(err error, out **APIError) bool {
	ae, ok := err.(*APIError)
	*out = ae
	return ok
}

func TestUnauthorizedIsNotRetried(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(401)
		w.Write([]byte(`{"error":"unauthorized","message":"bad key"}`))
	}))
	defer srv.Close()
	c := fast(New(srv.URL, "k", "1"))
	_, err := c.Claim(context.Background())
	if !IsUnauthorized(err) || n.Load() != 1 {
		t.Fatalf("err=%v n=%d", err, n.Load())
	}
}

func TestPutArtifactSendsRawBodyToTheEscapedPath(t *testing.T) {
	var gotPath, gotQuery, gotType string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotType = r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer fnk_k" || r.Method != "PUT" {
			t.Errorf("auth/method: %s %s", r.Method, r.Header.Get("Authorization"))
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	c := New(srv.URL, "fnk_k", "t")
	if err := c.PutArtifact(context.Background(), 12, 3, "shot 1.png", []byte("PNGDATA")); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/steps/12/artifacts/shot%201.png" || gotQuery != "attempt=3" || string(gotBody) != "PNGDATA" || gotType != "application/octet-stream" {
		t.Fatalf("%s ? %s %q %s", gotPath, gotQuery, gotBody, gotType)
	}
	// an error is returned once, not retried forever
	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer fail.Close()
	if err := New(fail.URL, "k", "t").PutArtifact(context.Background(), 1, 1, "a.png", nil); err == nil {
		t.Fatal("a server error must be returned")
	}
}
