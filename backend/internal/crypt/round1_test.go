package crypt

import (
	"bytes"
	"testing"
)

func TestGitAccountAAD(t *testing.T) {
	b, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed := b.Seal("glpat-x", GitAccountAAD(5))
	if got, err := b.Open(sealed, GitAccountAAD(5)); err != nil || got != "glpat-x" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := b.Open(sealed, GitAccountAAD(6)); err == nil {
		t.Error("a token sealed for one account must not open for another")
	}
	if _, err := b.Open(sealed, RepoAAD(5, "x")); err == nil {
		t.Error("a git account token must not open as a repository token")
	}
}

func TestServiceAAD(t *testing.T) {
	b, _ := New(make([]byte, 32))
	sealed := b.Seal("pw", ServiceAAD(3, "Password"))
	if got, err := b.Open(sealed, ServiceAAD(3, "Password")); err != nil || got != "pw" {
		t.Fatalf("open: %q %v", got, err)
	}
	for _, aad := range [][]byte{ServiceAAD(4, "Password"), ServiceAAD(3, "Token"), SecretAAD(3, "Password"), GitAccountAAD(3)} {
		if _, err := b.Open(sealed, aad); err == nil {
			t.Errorf("opened with %q", aad)
		}
	}
	if string(ServiceAAD(3, "Password")) != "service:3:Password" {
		t.Error("the AAD form changed")
	}
}
