package auth

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPasswordHash(t *testing.T) {
	h := HashPassword("correct horse battery")
	if !strings.HasPrefix(h, "$argon2id$v=19$") || strings.Contains(h, "correct") {
		t.Fatalf("hash %q", h)
	}
	if !VerifyPassword("correct horse battery", h) || VerifyPassword("wrong", h) || VerifyPassword("x", "garbage") || VerifyPassword("x", "") {
		t.Fatal("verify")
	}
	if HashPassword("a") == HashPassword("a") {
		t.Fatal("salt must differ")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3)
	now := time.Now()
	for i := 0; i < 3; i++ {
		if !l.Allow("a@x", now) {
			t.Fatal("within limit")
		}
	}
	if l.Allow("a@x", now) {
		t.Fatal("fourth attempt allowed")
	}
	if !l.Allow("b@x", now) {
		t.Fatal("limit is per key")
	}
	if !l.Allow("a@x", now.Add(61*time.Second)) {
		t.Fatal("window must slide")
	}
}

func TestGateBoundsConcurrentHashes(t *testing.T) {
	g := NewGate(2)
	r1, ok1 := g.Acquire(context.Background(), time.Millisecond)
	r2, ok2 := g.Acquire(context.Background(), time.Millisecond)
	if !ok1 || !ok2 {
		t.Fatal("two slots must be free")
	}
	if _, ok := g.Acquire(context.Background(), 10*time.Millisecond); ok {
		t.Fatal("a third hash must wait and give up")
	}
	r1()
	r3, ok := g.Acquire(context.Background(), time.Second)
	if !ok {
		t.Fatal("a released slot must be reusable")
	}
	r2()
	r3()
}
