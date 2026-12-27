package masker

import (
	"bytes"
	"strings"
	"testing"
)

func TestMaskWholeAndSplit(t *testing.T) {
	secret := "sk-test-1234567890"
	input := "before " + secret + " after\nline two " + secret + "\n"
	for chunk := 1; chunk <= len(input); chunk++ {
		var out bytes.Buffer
		m := New(&out, []string{secret})
		for i := 0; i < len(input); i += chunk {
			end := i + chunk
			if end > len(input) {
				end = len(input)
			}
			if _, err := m.Write([]byte(input[i:end])); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Flush(); err != nil {
			t.Fatal(err)
		}
		want := "before *** after\nline two ***\n"
		if out.String() != want {
			t.Fatalf("chunk %d: got %q want %q", chunk, out.String(), want)
		}
	}
}

func TestPartialPrefixAtEndIsNotLostOrLeaked(t *testing.T) {
	var out bytes.Buffer
	m := New(&out, []string{"abcdefgh"})
	m.Write([]byte("x abc"))
	if strings.Contains(out.String(), "abc") {
		t.Fatalf("possible secret prefix leaked early: %q", out.String())
	}
	m.Write([]byte("zzz\n"))
	m.Flush()
	if out.String() != "x abczzz\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestPlainTextHasNoLatency(t *testing.T) {
	var out bytes.Buffer
	m := New(&out, []string{"supersecret"})
	m.Write([]byte("hello world\n"))
	if out.String() != "hello world\n" {
		t.Fatalf("complete lines must pass at once, got %q", out.String())
	}
}

func TestShortAndEmptyIgnored(t *testing.T) {
	if got := String("abc 12 xyz", []string{"", "12", "abc"}); got != "abc 12 xyz" {
		t.Fatalf("got %q", got)
	}
}

func TestLongestFirstAndJSONEscaped(t *testing.T) {
	got := String("key=abcd1234 and abcd1234-extra", []string{"abcd1234", "abcd1234-extra"})
	if got != "key=*** and ***" {
		t.Fatalf("got %q", got)
	}
	multi := "line1\nline2 secret"
	got = String(`{"v":"line1\nline2 secret"}`, []string{multi})
	if strings.Contains(got, "line2") {
		t.Fatalf("json-escaped form leaked: %q", got)
	}
}

func TestMultilineSecretAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	m := New(&out, []string{"-----BEGIN KEY-----\nabcdef\n-----END KEY-----"})
	m.Write([]byte("k: -----BEGIN KEY-----\n"))
	m.Write([]byte("abcdef\n-----END"))
	m.Write([]byte(" KEY-----\ndone\n"))
	m.Flush()
	if out.String() != "k: ***\ndone\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestJSONFormsAreHidden(t *testing.T) {
	const s = "a<b>&c\"\\\t\x01\u00e9\u2028\U0001F600z"
	plain := `a<b>&c\"\\\t\u0001`
	html := `a\u003cb\u003e\u0026c\"\\\t\u0001`
	for name, form := range map[string]string{
		"JSON.stringify":        plain + "\u00e9\u2028\U0001F600z",
		"encoding/json no html": plain + "\u00e9" + `\u2028` + "\U0001F600z",
		"encoding/json":         html + "\u00e9" + `\u2028` + "\U0001F600z",
		"python json.dumps":     plain + `\u00e9\u2028\ud83d\ude00z`,
		"ascii and html":        html + `\u00e9\u2028\ud83d\ude00z`,
	} {
		if got := String(`{"v":"`+form+`"}`, []string{s + "\n"}); got != `{"v":"***"}` {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := String(`x "a\u003cb"`, []string{"a<b"}); got != `x "a\u003cb"` {
		t.Errorf("a value under the minimum length is not hidden in a longer form: %q", got)
	}
}

// The output must not depend on how the stream is split, also when one secret
// is part of, or overlaps, another.
func TestOverlappingSecretsAreHiddenForEverySplit(t *testing.T) {
	secrets := []string{"admin", "user: admin\npass: hunter2", "hunter2-xyz", "aaaa"}
	in := "admin\nuser: admin\npass: hunter2-xyz\nuser: admin\nother aaaaaa user: adm"
	want := "***\n***\n***\nother *** user: adm" // "user: admin" is also a line of a secret
	for chunk := 1; chunk <= len(in); chunk++ {
		var out bytes.Buffer
		m := New(&out, secrets)
		for i := 0; i < len(in); i += chunk {
			m.Write([]byte(in[i:min(i+chunk, len(in))]))
		}
		m.Flush()
		if out.String() != want {
			t.Fatalf("chunk %d: got %q want %q", chunk, out.String(), want)
		}
	}
}

func TestLinesOfAMultiLineSecret(t *testing.T) {
	secrets := []string{"{\n  \"id\": 1,\n  \"key\": \"LONGVALUE\"\n}\n"}
	for in, want := range map[string]string{
		"1 {\n2   \"key\": \"LONGVALUE\"\n3 }": "1 {\n2   ***\n3 }", // short lines stay
		`x { "id": 1, "key": "LONGVALUE" } y`:  "x *** y",
	} {
		if got := String(in, secrets); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}

func TestTextDoesNotTouchTheStream(t *testing.T) {
	var out bytes.Buffer
	m := New(&out, []string{"abcdefgh"})
	m.Write([]byte("x abcd"))
	if got := m.Text("abcdefgh abcd"); got != "*** abcd" {
		t.Fatalf("got %q", got)
	}
	m.Write([]byte("efgh\n"))
	m.Flush()
	if out.String() != "x ***\n" {
		t.Fatalf("got %q", out.String())
	}
}

// Every URL encoding of a secret is hidden, with upper-case and lower-case hex
// (spec 7.5 rule 3), for every way the stream is split.
func TestURLEncodingsAreHiddenInEveryForm(t *testing.T) {
	const s = "tok en/é+*~!'()&;"
	forms := map[string]string{
		"QueryEscape":         "tok+en%2F%C3%A9%2B%2A~%21%27%28%29%26%3B",
		"QueryEscape %20":     "tok%20en%2F%C3%A9%2B%2A~%21%27%28%29%26%3B",
		"PathEscape":          "tok%20en%2F%C3%A9+%2A~%21%27%28%29&%3B",
		"encodeURIComponent":  "tok%20en%2F%C3%A9%2B*~!'()%26%3B",
		"encodeURI":           "tok%20en/%C3%A9+*~!'()&;",
		"form encoding":       "tok+en%2F%C3%A9%2B*%7E%21%27%28%29%26%3B",
		"QueryEscape lower":   "tok+en%2f%c3%a9%2b%2a~%21%27%28%29%26%3b",
		"PathEscape lower":    "tok%20en%2f%c3%a9+%2a~%21%27%28%29&%3b",
		"encodeURIComp lower": "tok%20en%2f%c3%a9%2b*~!'()%26%3b",
		"form lower":          "tok+en%2f%c3%a9%2b*%7e%21%27%28%29%26%3b",
	}
	for name, form := range forms {
		in := "url?q=" + form + "&x=1\n"
		if got := String(in, []string{s}); got != "url?q=***&x=1\n" {
			t.Errorf("%s: %q", name, got)
		}
		for chunk := 1; chunk <= len(in); chunk += 3 {
			var out bytes.Buffer
			m := New(&out, []string{s})
			for i := 0; i < len(in); i += chunk {
				m.Write([]byte(in[i:min(i+chunk, len(in))]))
			}
			m.Flush()
			if out.String() != "url?q=***&x=1\n" {
				t.Fatalf("%s, chunk %d: %q", name, chunk, out.String())
			}
		}
	}
}

func TestEncodedFormsHaveNoRepeats(t *testing.T) {
	for _, s := range []string{"plainvalue123", "a b/c+é"} {
		seen := map[string]bool{}
		for _, f := range encodedForms(s) {
			if seen[f] {
				t.Errorf("%q: %q is listed twice", s, f)
			}
			seen[f] = true
		}
	}
}
