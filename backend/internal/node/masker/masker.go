// Package masker replaces secret values with *** in a byte stream, even when
// a secret is split across writes (spec 6.6, 7.2 step 3).
package masker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Mask is what a secret is replaced with.
const Mask = "***"

// MinLength is the shortest value that is masked. Shorter values would mangle
// ordinary text; the server enforces the same minimum for project secrets.
const MinLength = 4

// MinLineLength is the shortest line of a multi-line secret that is masked on
// its own. Shorter ones ("{", "}", the rest of a base64 block) stay readable.
const MinLineLength = 8

// Masker is a streaming filter. It is not safe for concurrent use.
//
// Every byte that belongs to any occurrence of any form of a secret is hidden,
// also where occurrences overlap; overlapping ones become one Mask. The result
// does not depend on how the stream is split into writes.
type Masker struct {
	w       io.Writer
	secrets [][]byte
	hold    []byte // trailing raw bytes that may belong to a secret still being written
}

// New returns a Masker writing to w. Empty and too short values are ignored.
// Each secret is also masked in its trimmed form, with LF and CRLF line ends,
// with every run of whitespace as one space (`echo $KEY`), and in the encodings
// of encodedForms. Of a secret that spans lines each line of at least
// MinLineLength bytes is masked too, so numbered, indented, quoted or partly
// printed lines are hidden.
func New(w io.Writer, secrets []string) *Masker {
	m := &Masker{w: w}
	m.SetSecrets(secrets)
	return m
}

// NewMultiline returns a Masker that hides only secrets that span lines, as
// they are printed on several lines: trimmed (a form that starts or ends with a
// newline would join lines) and with LF line ends. It is safe on a stream of
// JSON events: no form fits inside one line, so an event is never changed.
func NewMultiline(w io.Writer, secrets []string) *Masker {
	var forms []string
	for _, s := range secrets {
		if t := toLF(strings.TrimSpace(s)); strings.Contains(t, "\n") {
			forms = append(forms, t)
		}
	}
	m := &Masker{w: w}
	m.setForms(forms)
	return m
}

// SetSecrets replaces the set of values to hide.
func (m *Masker) SetSecrets(secrets []string) {
	var forms []string
	for _, s := range secrets {
		t := strings.TrimSpace(s)
		values := []string{s, t, toLF(t), strings.ReplaceAll(toLF(t), "\n", "\r\n"), strings.Join(strings.Fields(t), " ")}
		if lines := strings.Split(t, "\n"); len(lines) > 1 {
			for _, l := range lines {
				if l = strings.TrimSpace(l); len(l) >= MinLineLength {
					values = append(values, l)
				}
			}
		}
		for _, f := range values {
			if len(f) >= MinLength { // a short value is not hidden in its longer encoded form either
				forms = append(append(forms, f), encodedForms(f)...)
			}
		}
	}
	m.setForms(forms)
}

func (m *Masker) setForms(forms []string) {
	seen := map[string]bool{}
	m.secrets = nil
	for _, f := range forms {
		if len(f) >= MinLength && !seen[f] {
			seen[f] = true
			m.secrets = append(m.secrets, []byte(f))
		}
	}
}

func toLF(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// encodedForms are the common ways to write s in other text: inside a JSON
// string (also with "/" as "\/", like PHP), percent-encoded (Go's QueryEscape
// and PathEscape, JavaScript's encodeURIComponent and encodeURI, form
// encoding, each with upper-case and lower-case hex), and inside single quotes
// of a shell trace. The list has no repeats.
func encodedForms(s string) []string {
	out := jsonForms(s)
	for _, f := range out {
		out = append(out, strings.ReplaceAll(f, "/", `\/`))
	}
	q := url.QueryEscape(s)
	out = append(out, q, strings.ReplaceAll(q, "+", "%20"), url.PathEscape(s), strings.ReplaceAll(s, "'", `'\''`))
	for _, f := range percentForms(s) {
		out = append(out, f, lowerHex(f))
	}
	out = append(out, lowerHex(q), lowerHex(strings.ReplaceAll(q, "+", "%20")), lowerHex(url.PathEscape(s)))
	return dedupe(out)
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, f := range in {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// Characters that encodeURIComponent, encodeURI and form encoding leave as
// they are, besides letters and digits.
const (
	keepComponent = "-_.!~*'()"
	keepURI       = keepComponent + ";,/?:@&=+$#"
	keepForm      = "*-._"
)

// percentForms are the other common percent encodings with upper-case hex:
// encodeURIComponent, encodeURI, and form encoding (a space is "+").
func percentForms(s string) []string {
	return []string{percentEncode(s, keepComponent, false), percentEncode(s, keepURI, false), percentEncode(s, keepForm, true)}
}

func percentEncode(s, keep string, spacePlus bool) string {
	const hexUpper = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte(keep, c) >= 0:
			b.WriteByte(c)
		case c == ' ' && spacePlus:
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hexUpper[c>>4])
			b.WriteByte(hexUpper[c&15])
		}
	}
	return b.String()
}

// lowerHex writes the hex digits of every %XX in s in lower case.
func lowerHex(s string) string {
	b := []byte(s)
	for i := 0; i+2 < len(b); i++ {
		if b[i] == '%' && isHex(b[i+1]) && isHex(b[i+2]) {
			b[i+1], b[i+2] = lowerByte(b[i+1]), lowerByte(b[i+2])
			i += 2
		}
	}
	return string(b)
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'F' {
		return c + 'a' - 'A'
	}
	return c
}

// jsonForms are the ways common encoders write s inside a JSON string, without
// the quotes: only the necessary escapes, encoding/json with and without HTML
// escaping, JSON.stringify, and with every non-ASCII character as \uXXXX.
func jsonForms(s string) []string {
	out := []string{jsonEscape(s)}
	for _, html := range []bool{false, true} {
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(html)
		if e.Encode(s) != nil {
			continue
		}
		f := strings.TrimSuffix(b.String(), "\n")
		f = f[1 : len(f)-1]
		// JSON.stringify leaves U+2028 and U+2029 as they are
		out = append(out, f, asciiOnly(f), rawSeparators.Replace(f))
	}
	return out
}

var rawSeparators = strings.NewReplacer(`\\`, `\\`, `\u2028`, "\u2028", `\u2029`, "\u2029")

func jsonEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return r.Replace(s)
}

// asciiOnly writes non-ASCII characters as \uXXXX (a surrogate pair above U+FFFF).
func asciiOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < utf8.RuneSelf:
			b.WriteRune(r)
		case r > 0xFFFF:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// span is a range of bytes to hide.
type span struct{ from, to int }

// spans finds every occurrence of every form in buf, in order, with overlapping
// ones merged.
func (m *Masker) spans(buf []byte) []span {
	var all []span
	for _, s := range m.secrets {
		for at := 0; ; {
			i := bytes.Index(buf[at:], s)
			if i < 0 {
				break
			}
			from := at + i
			if n := len(all); n > 0 && all[n-1].from <= from && from < all[n-1].to {
				all[n-1].to = max(all[n-1].to, from+len(s))
			} else {
				all = append(all, span{from, from + len(s)})
			}
			at = from + 1
		}
	}
	if len(all) == 0 {
		return nil
	}
	sort.Slice(all, func(i, j int) bool { return all[i].from < all[j].from })
	var out []span
	for _, x := range all {
		if n := len(out); n > 0 && x.from < out[n-1].to {
			out[n-1].to = max(out[n-1].to, x.to)
		} else {
			out = append(out, x)
		}
	}
	return out
}

// settled is how many leading bytes of buf are decided: what follows may be the
// start of a secret, or is a secret that such a start overlaps.
func (m *Masker) settled(buf []byte, found []span) int {
	k := len(buf) - m.partialSuffix(buf)
	for _, x := range found {
		if x.from < k && k < x.to {
			return x.from
		}
	}
	return k
}

// Write masks p and forwards everything that cannot be the start of a secret.
func (m *Masker) Write(p []byte) (int, error) {
	if len(m.secrets) == 0 && len(m.hold) == 0 {
		return m.w.Write(p)
	}
	buf := append(m.hold, p...)
	found := m.spans(buf)
	k := m.settled(buf, found)
	m.hold = append([]byte(nil), buf[k:]...)
	if err := m.emit(buf[:k], found); err != nil {
		return 0, err
	}
	return len(p), nil
}

// emit writes buf with the spans that lie in it hidden.
func (m *Masker) emit(buf []byte, found []span) error {
	if len(buf) == 0 {
		return nil
	}
	var out []byte
	at := 0
	for _, x := range found {
		if x.to > len(buf) {
			break
		}
		out = append(append(out, buf[at:x.from]...), Mask...)
		at = x.to
	}
	_, err := m.w.Write(append(out, buf[at:]...))
	return err
}

// partialSuffix is the length of the longest suffix of buf that is a proper
// prefix of some secret.
func (m *Masker) partialSuffix(buf []byte) int {
	best := 0
	if len(buf) == 0 {
		return 0
	}
	last := buf[len(buf)-1]
	for _, s := range m.secrets {
		for n := min(len(s)-1, len(buf)); n > best; n-- {
			if s[n-1] == last && bytes.HasSuffix(buf, s[:n]) {
				best = n
				break
			}
		}
	}
	return best
}

// Flush writes the held bytes. Call it when the stream ends.
func (m *Masker) Flush() error {
	buf := m.hold
	m.hold = nil
	return m.emit(buf, m.spans(buf))
}

// DropPartial removes the end of a text that was cut when it could be the first
// part of a secret whose rest is gone. Complete secrets are left to be masked.
func DropPartial(b []byte, secrets []string) []byte {
	m := New(nil, secrets)
	return b[:m.settled(b, m.spans(b))]
}

// Text masks a complete text at once, apart from the stream. It reuses the
// forms made by SetSecrets, so it is cheap to call for every line.
func (m *Masker) Text(s string) string { return m.TextWith(s, Mask) }

// TextWith is Text with another replacement for each hidden value.
func (m *Masker) TextWith(s, mask string) string {
	found := m.spans([]byte(s))
	if len(found) == 0 {
		return s
	}
	var b strings.Builder
	at := 0
	for _, x := range found {
		b.WriteString(s[at:x.from])
		b.WriteString(mask)
		at = x.to
	}
	b.WriteString(s[at:])
	return b.String()
}

// String masks a complete string at once.
func String(s string, secrets []string) string { return New(nil, secrets).Text(s) }

// Contains reports whether text holds secret in any form the masker hides (so
// a value shorter than MinLength never matches).
func Contains(text, secret string) bool {
	m := New(nil, []string{secret})
	return len(m.spans([]byte(text))) > 0
}
