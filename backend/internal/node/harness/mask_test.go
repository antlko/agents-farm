package harness

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-farm/internal/node/masker"
	"agent-farm/internal/protocol"
)

func maskWith(secret string) func(string) string {
	return func(s string) string { return masker.String(s, []string{secret}) }
}

func claudeToolResult(t *testing.T, text string) []byte {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_result", "content": text}}}})
	return b
}

// A secret is hidden whole even where the output is cut: the mask is applied
// to the decoded text before the 40-line / 4 KB cut.
func TestClaudeToolOutputIsMaskedBeforeItIsCut(t *testing.T) {
	var lines []string
	for i := 0; i < 52; i++ {
		lines = append(lines, "KEYBODYLINE"+strings.Repeat("Z", 20)+string(rune('a'+i%26))+string(rune('A'+i/26)))
	}
	key := strings.Join(lines, "\n")
	got := Claude{}.RenderMasked(claudeToolResult(t, "start\n"+key+"\nend"), maskWith(key))
	if strings.Contains(got, "KEYBODYLINE") || !strings.Contains(got, "***") || !strings.Contains(got, "start") {
		t.Fatalf("multi-line key leaked:\n%s", got)
	}
	// without the mask the cut would have left most lines in clear
	if plain := (Claude{}).Render(claudeToolResult(t, "start\n"+key+"\nend")); !strings.Contains(plain, "KEYBODYLINE") {
		t.Fatal("test premise: unmasked output shows the key")
	}

	api := "sk-" + strings.Repeat("Q", 80)
	text := strings.Repeat("x", protocol.LogOutputBytes-40) + api + "\nafter"
	got = Claude{}.RenderMasked(claudeToolResult(t, text), maskWith(api))
	if strings.Contains(got, "QQQQ") || !strings.Contains(got, "***") {
		t.Fatalf("a key crossing the 4 KB cut leaked:\n%s", got)
	}
}

func TestClaudeToolSummaryAndTextAreMaskedBeforeTheCut(t *testing.T) {
	api := "tok-" + strings.Repeat("R", 60)
	cmd := strings.Repeat("y", 180) + api
	b, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": cmd}},
		map[string]any{"type": "text", "text": "the key is " + api}}}})
	got := Claude{}.RenderMasked(b, maskWith(api))
	if strings.Contains(got, "RRRR") || strings.Contains(got, "tok-") {
		t.Fatalf("leaked:\n%s", got)
	}
}

func TestCodexOutputAndPlainLinesAreMasked(t *testing.T) {
	api := "tok-" + strings.Repeat("S", 60)
	out := strings.Repeat("x", protocol.LogOutputBytes-30) + api
	b, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]any{"type": "command_execution", "output": out, "exit_code": 0}})
	for _, h := range []MaskRenderer{Codex{}, Claude{}, Script{}} {
		if got := h.RenderMasked(b, maskWith(api)); strings.Contains(got, "SSSS") {
			t.Fatalf("%T leaked:\n%s", h, got)
		}
		if got := h.RenderMasked([]byte("plain "+api), maskWith(api)); strings.Contains(got, "SSSS") || !strings.Contains(got, "plain ***") {
			t.Fatalf("%T plain line: %q", h, got)
		}
	}
	if got := RenderMasked(Script{}, []byte("hi"), nil); got != protocol.LogRecord("x", "hi") {
		t.Fatalf("nil mask: %q", got)
	}
}

// Tool names, the result subtype and the usage limit notice come from the event
// too. (The runner's test covers the same through the uploaded log.)
func TestClaudeNamesAreMaskedBeforeUse(t *testing.T) {
	ev := func(v map[string]any) []byte { b, _ := json.Marshal(v); return b }
	const secret = "LEAK_NAME_1"
	for name, line := range map[string][]byte{
		"tool":    ev(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "name": secret}}}}),
		"subtype": ev(map[string]any{"type": "result", "subtype": secret}),
		"failed":  ev(map[string]any{"type": "result", "subtype": secret, "is_error": true}),
		"status":  ev(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": secret}}),
		"type":    ev(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "rejected", "rateLimitType": secret}}),
	} {
		if got := (Claude{}).RenderMasked(line, maskWith(secret)); strings.Contains(got, "LEAK") || !strings.Contains(got, "***") {
			t.Errorf("%s: %q", name, got)
		}
	}
}
