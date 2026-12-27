package files

import (
	"strings"
	"testing"
)

func TestAppendReadTail(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rel := LogPath(1, 2, 1)
	for _, c := range []string{"a\nb\n", "c\nd\n"} {
		if err := s.Append(rel, []byte(c)); err != nil {
			t.Fatal(err)
		}
	}
	b, size, _ := s.ReadFrom(rel, 2, 100)
	if string(b) != "b\nc\nd\n" || size != 8 {
		t.Fatalf("got %q %d", b, size)
	}
	if got := s.Tail(rel, 2); got != "c\nd" {
		t.Fatalf("tail %q", got)
	}
	if b, _, _ := s.ReadFrom("tasks/9/none.log", 0, 10); b != nil {
		t.Fatal("missing file must read empty")
	}
}

func TestWriteLimitAndEscape(t *testing.T) {
	s, _ := New(t.TempDir())
	sum, n, err := s.Write(DiffPath(1, 1, 1), strings.NewReader("hello"), 10)
	if err != nil || n != 5 || len(sum) != 64 {
		t.Fatalf("write: %v %d %s", err, n, sum)
	}
	if _, _, err := s.Write(DiffPath(1, 1, 2), strings.NewReader("hello world!"), 10); err != ErrTooLarge {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	if _, _, err := s.Write("../evil", strings.NewReader("x"), 10); err == nil {
		t.Fatal("path escape accepted")
	}
}

func TestArtifactPathIgnoresNames(t *testing.T) {
	p := ArtifactPath(3, 4, 2, "abc123", "png")
	if p != "tasks/3/artifacts/4-2-abc123.png" {
		t.Fatal(p)
	}
}

func TestRemove(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append("tasks/1/a.log", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("tasks/1/a.log"); err != nil || s.Size("tasks/1/a.log") != 0 {
		t.Fatal("not removed", err)
	}
	if err := s.Remove("tasks/1/a.log"); err != nil {
		t.Fatalf("a missing file is not an error: %v", err)
	}
	if err := s.Remove("../x"); err == nil {
		t.Fatal("an escaping path must fail")
	}
}
