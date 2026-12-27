package masker

import (
	"bytes"
	"testing"
)

func TestNewMultilineHidesOnlySecretsThatSpanLines(t *testing.T) {
	var out bytes.Buffer
	m := NewMultiline(&out, []string{"user", "\nsingle\n", "k1\r\nk2\r\n", `x"` + "\ny"})
	m.Write([]byte("user single k1\nk2\n{\"v\":\"k1\\nk2 x\\\"\\ny\"}\n"))
	m.Flush()
	if want := "user single ***\n{\"v\":\"k1\\nk2 x\\\"\\ny\"}\n"; out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
}

func TestDropPartial(t *testing.T) {
	secrets := []string{"abcdefgh", "ghij1234", "zzzzzz"}
	for in, want := range map[string]string{
		"text abcd":     "text ",
		"text abcdefg":  "text ",
		"text abcdefgh": "text ", // the end may also start ghij1234
		"zzzzzz1":       "zzzzzz1",
		"text zzzzzzzz": "text ",
		"no match":      "no match",
		"":              "",
	} {
		if got := string(DropPartial([]byte(in), secrets)); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
