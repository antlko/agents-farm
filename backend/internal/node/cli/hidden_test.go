package cli

import (
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// feed returns a read function that delivers chunks, then reports quiet
// (timeout) for waits and blocks-forever-as-EOF for blocking reads.
func feed(chunks ...string) func([]byte, time.Duration) (int, error) {
	return func(p []byte, wait time.Duration) (int, error) {
		if len(chunks) == 0 {
			if wait >= 0 {
				return 0, nil
			}
			return 0, io.EOF
		}
		n := copy(p, chunks[0])
		chunks = chunks[1:]
		return n, nil
	}
}

func TestCollectSecretJoinsPastedLines(t *testing.T) {
	got, err := collectSecret(feed("sk-ant-first-part\rsecond-part\r\nthird\r"), time.Millisecond)
	if err != nil || got != "sk-ant-first-partsecond-partthird" {
		t.Fatalf("%q %v", got, err)
	}
	// lines arriving in separate reads after Enter, last without newline
	got, _ = collectSecret(feed("aaa\r", "bbb\r", "ccc"), time.Millisecond)
	if got != "aaabbbccc" {
		t.Fatalf("%q", got)
	}
}

func TestCollectSecretSingleLineAndEditing(t *testing.T) {
	got, err := collectSecret(feed("abc", "x\x7f", "d\r"), time.Millisecond)
	if err != nil || got != "abcd" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := collectSecret(feed("ab\x03"), time.Millisecond); err == nil {
		t.Fatal("Ctrl-C must fail")
	}
	if _, err := collectSecret(feed("\x04"), time.Millisecond); err != io.EOF {
		t.Fatalf("Ctrl-D: %v", err)
	}
}

func TestCleanSecretStripsWhitespaceAndPasteMarkers(t *testing.T) {
	if got := cleanSecret("\x1b[200~ab c\td\n\x1b[201~e\u00a0f"); got != "abcdef" {
		t.Fatalf("%q", got)
	}
}

// runPTY runs readHidden on a real pty slave, writes input to the master and
// returns the result and whether the terminal flags were restored.
func runPTY(t *testing.T, input string) (string, error, bool) {
	t.Helper()
	m, s, err := openPTY()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer m.Close()
	defer s.Close()
	before, err := unix.IoctlGetTermios(int(s.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatal(err)
	}
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		v, err := readHidden(s)
		ch <- res{v, err}
	}()
	time.Sleep(200 * time.Millisecond) // let raw mode engage
	if _, err := m.WriteString(input); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-ch:
		after, err := unix.IoctlGetTermios(int(s.Fd()), ioctlGetTermios)
		if err != nil {
			t.Fatal(err)
		}
		return r.s, r.err, after.Lflag == before.Lflag && after.Iflag == before.Iflag && after.Oflag == before.Oflag
	case <-time.After(10 * time.Second):
		t.Fatal("readHidden hung")
	}
	return "", nil, false
}

func TestReadHiddenPTY(t *testing.T) {
	got, err, ok := runPTY(t, "sk-ant-aaaa\rbbbb\r\ncccc\r")
	if err != nil || got != "sk-ant-aaaabbbbcccc" || !ok {
		t.Fatalf("wrapped paste: %q %v restored=%v", got, err, ok)
	}
	got, err, ok = runPTY(t, "sk-ant-single\r")
	if err != nil || got != "sk-ant-single" || !ok {
		t.Fatalf("single: %q %v restored=%v", got, err, ok)
	}
	_, err, ok = runPTY(t, "abc\x03")
	if err == nil || !ok {
		t.Fatalf("ctrl-c: %v restored=%v", err, ok)
	}
}

// Helper process: prompts on fd 3 until killed.
func TestReadHiddenHelper(t *testing.T) {
	if os.Getenv("FARM_PTY_HELPER") != "1" {
		t.Skip("helper")
	}
	readHidden(os.NewFile(3, "tty"))
}

func TestReadHiddenRestoresOnSignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		m, s, err := openPTY()
		if err != nil {
			t.Skipf("no pty: %v", err)
		}
		before, _ := unix.IoctlGetTermios(int(s.Fd()), ioctlGetTermios)
		cmd := exec.Command(os.Args[0], "-test.run=^TestReadHiddenHelper$")
		cmd.Env = append(os.Environ(), "FARM_PTY_HELPER=1")
		cmd.ExtraFiles = []*os.File{s}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(700 * time.Millisecond)
		raw, _ := unix.IoctlGetTermios(int(s.Fd()), ioctlGetTermios)
		if raw.Lflag == before.Lflag {
			t.Fatal("helper did not enter raw mode")
		}
		cmd.Process.Signal(sig)
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			cmd.Process.Kill()
			t.Fatalf("%v: helper did not exit", sig)
		}
		after, _ := unix.IoctlGetTermios(int(s.Fd()), ioctlGetTermios)
		if after.Lflag != before.Lflag || after.Iflag != before.Iflag {
			t.Fatalf("%v: terminal not restored", sig)
		}
		m.Close()
		s.Close()
	}
}
