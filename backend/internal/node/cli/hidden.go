package cli

import (
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// pasteSettle is how long readHidden keeps listening after Enter for more
// pasted lines. A secret that wraps over several lines arrives as several
// lines at once; anything still in the tty buffer would reach the shell. It
// is generous so a slow paste over ssh is still captured.
const pasteSettle = time.Second

// readHidden reads a secret from the terminal without echo. It captures a
// paste that spans several lines and leaves nothing in the input buffer.
func readHidden(tty io.ReadWriteCloser) (string, error) {
	f, ok := tty.(*os.File)
	if !ok {
		return "", errors.New("hidden input needs a terminal")
	}
	fd := int(f.Fd())            // also puts the descriptor in blocking mode
	old, err := term.MakeRaw(fd) // no echo, no line buffering: every byte is readable
	if err != nil {
		return "", err
	}
	defer term.Restore(fd, old)

	// Restore the terminal if the process is terminated while prompting.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	defer close(done)
	defer signal.Stop(sigs)
	go func() {
		select {
		case sig := <-sigs:
			term.Restore(fd, old)
			signal.Stop(sigs)
			signal.Reset(sig.(syscall.Signal))
			syscall.Kill(os.Getpid(), sig.(syscall.Signal))
		case <-done:
		}
	}()

	// poll(2) on a tty device is unreliable (macOS reports POLLNVAL for
	// /dev/tty), so the quiet window uses VMIN=0/VTIME: read returns 0 when
	// no byte arrives within the window.
	setWait := func(wait time.Duration) {
		t, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
		if err != nil {
			return
		}
		if wait < 0 {
			t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
		} else {
			ds := (wait + 99*time.Millisecond) / (100 * time.Millisecond)
			if ds < 1 {
				ds = 1
			}
			if ds > 255 {
				ds = 255
			}
			t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 0, uint8(ds)
		}
		unix.IoctlSetTermios(fd, ioctlSetTermios, t)
	}
	defer setWait(-1)
	cur := time.Duration(-2)
	read := func(p []byte, wait time.Duration) (int, error) {
		if wait != cur {
			setWait(wait)
			cur = wait
		}
		for {
			n, err := unix.Read(fd, p)
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				return 0, err
			}
			if n == 0 {
				if wait >= 0 {
					return 0, nil // quiet: nothing more is coming
				}
				return 0, io.EOF
			}
			return n, nil
		}
	}
	return collectSecret(read, pasteSettle)
}

// collectSecret reads bytes until Enter, then keeps reading while more input
// arrives within settle. read(p, wait) blocks when wait < 0; with wait >= 0 it
// returns 0, nil when nothing arrived in time.
func collectSecret(read func(p []byte, wait time.Duration) (int, error), settle time.Duration) (string, error) {
	var buf []byte
	enter := false
	chunk := make([]byte, 4096)
	for {
		wait := time.Duration(-1)
		if enter {
			wait = settle
		}
		n, err := read(chunk, wait)
		if err != nil && n == 0 {
			if err == io.EOF && (enter || len(buf) > 0) {
				break
			}
			return "", err
		}
		if n == 0 {
			if enter {
				break
			}
			continue
		}
		for _, c := range chunk[:n] {
			switch c {
			case '\r', '\n':
				enter = true
			case 3: // Ctrl-C
				return "", errors.New("interrupted")
			case 4: // Ctrl-D
				if len(buf) == 0 && !enter {
					return "", io.EOF
				}
			case 0x7f, 0x08:
				if !enter && len(buf) > 0 {
					buf = buf[:len(buf)-1]
				}
			default:
				buf = append(buf, c)
			}
		}
	}
	return cleanSecret(string(buf)), nil
}

// cleanSecret removes every whitespace and control character, and the
// bracketed-paste markers some terminals add. A secret never contains them.
func cleanSecret(s string) string {
	s = strings.NewReplacer("\x1b[200~", "", "\x1b[201~", "").Replace(s)
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
