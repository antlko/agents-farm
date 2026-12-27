package protocol

import "unicode"

// Invisible is true for characters that show nothing but can carry text: the
// variation selectors U+E0100..U+E01EF (a whole sentence fits in them) and the
// blank letters U+115F, U+1160, U+17B4, U+17B5, U+3164 and U+FFA0.
func Invisible(r rune) bool {
	switch {
	case r >= 0xE0100 && r <= 0xE01EF:
		return true
	case r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x3164, r == 0xFFA0:
		return true
	}
	return false
}

// Hidden is true for the characters that can hide text from a reader or flip
// its direction: control characters other than a line break and a tab,
// bidirectional overrides (U+202A..U+202E, U+2066..U+2069), tag characters
// (U+E0000..U+E007F), zero-width marks, and the line and paragraph separators
// (U+2028, U+2029), which a page shows as nothing and YAML reads as a line break,
// so that a key can hide behind what looks like a comment. The server removes them from an
// agent's suggestions and refuses them in agent and farm files.
func Hidden(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20, r >= 0x7f && r <= 0x9f:
		return true
	case r >= 0x2028 && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	case r >= 0xE0000 && r <= 0xE007F, Invisible(r):
		return true
	case r == 0x200C || r == 0x200D:
		return false // emoji sequences use them
	case r == 0x200B, r == 0x200E, r == 0x200F, r == 0x061C, r == 0x2060, r == 0xFEFF:
		return true
	}
	return !unicode.IsPrint(r) && !unicode.IsSpace(r)
}
