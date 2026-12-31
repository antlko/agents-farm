package files

import (
	"fmt"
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

func TestLogTimesAreOneEntryPerSecondAndPageByOffset(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rel := LogTimesPath(1, 2, 1)
	if got, err := s.ReadLogTimes(rel, 0); err != nil || len(got) != 0 {
		t.Fatalf("no file: %v %v", got, err)
	}
	for _, e := range [][2]int64{{0, 100}, {10, 100}, {20, 101}, {30, 101}, {40, 105}} {
		if err := s.AppendLogTime(rel, e[0], e[1]); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.ReadLogTimes(rel, 0)
	if fmt.Sprint(all) != "[[0 100] [20 101] [40 105]]" {
		t.Fatalf("the same second is written once: %v", all)
	}
	for off, want := range map[int64]string{
		0:   "[[0 100] [20 101] [40 105]]",
		19:  "[[0 100] [20 101] [40 105]]",
		20:  "[[20 101] [40 105]]",
		39:  "[[20 101] [40 105]]",
		40:  "[[40 105]]",
		999: "[[40 105]]",
	} {
		if got, _ := s.ReadLogTimes(rel, off); fmt.Sprint(got) != want {
			t.Errorf("offset %d: %v, want %s", off, got, want)
		}
	}
	// a damaged line is skipped
	if err := s.Append(rel, []byte("junk\n-5 3\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ReadLogTimes(rel, 0); fmt.Sprint(got) != "[[0 100] [20 101] [40 105]]" {
		t.Errorf("%v", got)
	}
}
