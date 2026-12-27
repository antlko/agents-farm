package crypt

import (
	"bytes"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	b, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	aad := SecretAAD(1, "TOKEN")
	s := b.Seal("hunter2-value", aad)
	if bytes.Contains(s, []byte("hunter2")) {
		t.Fatal("plaintext leaked into the ciphertext")
	}
	got, err := b.Open(s, aad)
	if err != nil || got != "hunter2-value" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := b.Open(s, SecretAAD(2, "TOKEN")); err == nil {
		t.Fatal("a different aad must fail")
	}
	s[len(s)-1] ^= 1
	if _, err := b.Open(s, aad); err == nil {
		t.Fatal("tampering must fail")
	}
	if bytes.Equal(b.Seal("x", aad), b.Seal("x", aad)) {
		t.Fatal("nonce must be random")
	}
	if _, err := New([]byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestToken(t *testing.T) {
	a, b := Token("reg_"), Token("reg_")
	if a == b || !strings.HasPrefix(a, "reg_") || len(a) < 40 {
		t.Fatalf("bad tokens %q %q", a, b)
	}
	if len(Hash(a)) != 32 {
		t.Fatal("hash size")
	}
}
