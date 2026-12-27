package events

import (
	"bufio"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPublishAndSSE(t *testing.T) {
	h := NewHub()
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	rd := bufio.NewReader(resp.Body)
	if l, _ := rd.ReadString('\n'); !strings.HasPrefix(l, ": connected") {
		t.Fatalf("first line %q", l)
	}
	rd.ReadString('\n')
	go func() {
		for i := 0; i < 50; i++ {
			h.Publish("task", map[string]int{"id": 7})
			time.Sleep(20 * time.Millisecond)
		}
	}()
	l1, _ := rd.ReadString('\n')
	l2, _ := rd.ReadString('\n')
	if l1 != "event: task\n" || l2 != "data: {\"id\":7}\n" {
		t.Fatalf("got %q %q", l1, l2)
	}
}
