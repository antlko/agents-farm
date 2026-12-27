package cli

import (
	"bytes"
	"log/slog"
	"testing"
)

func TestSafeWriterStripsEscapesAcrossWrites(t *testing.T) {
	var b bytes.Buffer
	w := newSafeWriter(&b)
	for _, chunk := range []string{"ok \x1b[31mred\x1b[0m\n", "\x1b]0;evil title\x07", "x\x1b", "[2Jy\r\x08z\tq\n", "\x1b]52;c;AAAA\x1b\\", "caf\u00e9 \u009b31m\n"} {
		w.Write([]byte(chunk))
	}
	if got, want := b.String(), "ok red\nxyz\tq\ncaf\u00e9 31m\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestAnnounceHandlerPrintsOneLinePerTaskAndNoSecrets(t *testing.T) {
	var out, logb bytes.Buffer
	l := slog.New(&announceHandler{Handler: slog.NewTextHandler(&logb, nil), out: &out})
	l.Info("claimed a step", "step", 5, "attempt", 1, "task", 127, "type", "agent")
	l.Info("step finished", "step", 5, "attempt", 1, "task", 127, "outcome", "passed")
	l.Info("something else")
	want := "Took task 127: agent step (attempt 1).\nFinished step 5 of task 127 (attempt 1): passed.\n"
	if out.String() != want {
		t.Fatalf("%q", out.String())
	}
}

func TestSafeWriterUnterminatedSequenceEndsAtNewline(t *testing.T) {
	var b bytes.Buffer
	w := newSafeWriter(&b)
	w.Write([]byte("start\n\x1b]0;never closed\nline 2\n\x1b[31\nline 3\n"))
	if got, want := b.String(), "start\n\nline 2\n\nline 3\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
