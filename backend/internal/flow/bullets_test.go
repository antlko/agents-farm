package flow

import "testing"

func TestBulletsKeepTheTextAndTheMarkdownOfASection(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"chose 10\nkept the old API", "- chose 10\n- kept the old API"},
		{"**Storage:** Redis, not memcached.", "- **Storage:** Redis, not memcached."},
		{"--force is off by default\n-1 means no limit", "- --force is off by default\n- -1 means no limit"},
		{"*Not* covered: Windows", "- *Not* covered: Windows"},
		// already markdown: wrapped and nested items and code stay together
		{"- chose Redis because the farm\n  already runs it\n- kept the API", "- chose Redis because the farm\n  already runs it\n- kept the API"},
		{"- a\n  - b\n  - c", "- a\n  - b\n  - c"},
		{"1. first\n2. second", "1. first\n2. second"},
		{"Use it:\n```go\nx := -1\n```", "Use it:\n```go\nx := -1\n```"},
		{"~~~\ncode\n  indented\n~~~", "~~~\ncode\n  indented\n~~~"},
	} {
		if got := bullets(c.in); got != c.want {
			t.Errorf("bullets(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	if got := flatten("- a\n**b** c\n-", " "); got != "a **b** c" {
		t.Errorf("flatten: %q", got)
	}
}
