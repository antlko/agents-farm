// Package llmnode is the farm-llm program: an LLM node reports the memory and the
// models of a local model server (Strata, Ollama or any OpenAI-compatible server)
// to the farm and, where the server allows, loads or unloads a model on request. It is not a worker and takes no steps. The
// code is OS-neutral; only the Startup shortcut is Windows.
package llmnode

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"agent-farm/internal/protocol"
)

// clean removes control characters, direction marks and other unprintable text
// from a string that came from the host, and cuts it to max bytes at a rune
// boundary. Text from the host is never forwarded as it came.
func clean(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\t' {
			r = ' '
		}
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func cleanField(s string) string { return clean(s, protocol.MaxLLMString) }
