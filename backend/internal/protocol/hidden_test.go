package protocol_test

import (
	"testing"

	"agent-farm/internal/protocol"
)

// A line or paragraph separator is a line break for YAML and nothing on a page, so
// it can hide a key behind what looks like a comment.
func TestHidden(t *testing.T) {
	for _, r := range "\u2028\u2029\u0085\r\x00\u202E\u200B\uFEFF\U000E0041\U000E0100\u3164" {
		if !protocol.Hidden(r) {
			t.Errorf("U+%04X is not hidden", r)
		}
	}
	for _, r := range "a \n\t\u00a0\u200c\u200d\u4e2d\U0001F468" {
		if protocol.Hidden(r) {
			t.Errorf("U+%04X is hidden", r)
		}
	}
}
