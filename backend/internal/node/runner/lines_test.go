package runner

import (
	"bufio"
	"fmt"
	"strings"
	"testing"
)

func TestCopyLinesAndLineWriter(t *testing.T) {
	cr := strings.Repeat("\r", 20) // longer than the reader's buffer
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"a\nb", "[a][b]"},
		{"a\r\n\n\r\nb\r\r\n", "[a][][][b]"},
		{"a\rb\r\n", "[a\rb]"},
		{"a" + cr + "\nb", "[a][b]"},
		{"a" + cr + "b\n", "[a" + cr + "b]"},
		{strings.Repeat("y", 100) + "\nz\n", "[" + strings.Repeat("y", 60) + "+][z]"},
		{strings.Repeat("y", 60) + "\r\n", "[" + strings.Repeat("y", 60) + "]"},
	} {
		var got strings.Builder
		lw := &lineWriter{max: 60, fn: func(l []byte, cut bool) {
			fmt.Fprintf(&got, "[%s%s]", l, map[bool]string{true: "+"}[cut])
		}}
		copyLines(lw, bufio.NewReaderSize(strings.NewReader(c.in), 16), func() {})
		lw.flush()
		if got.String() != c.want {
			t.Errorf("%q: got %q want %q", c.in, got.String(), c.want)
		}
	}
}
