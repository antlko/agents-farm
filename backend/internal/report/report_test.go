package report

import (
	"strings"
	"testing"
)

const sample = "# Added the card limit\n## Summary\nDone.\n## Decisions\n- chose 10\n## Checks run\n`make test`: passed\n## Not done\nNothing\n## Details\nLong text\n```\n## Not a heading\n```\nend\n"

func TestParse(t *testing.T) {
	r := Parse(sample, "Task title")
	if r.Title != "Added the card limit" {
		t.Fatal(r.Title)
	}
	if !strings.HasPrefix(r.Body, "## Summary") || strings.Contains(r.Body, "Long text") {
		t.Fatalf("body %q", r.Body)
	}
	if !strings.HasPrefix(r.Details, "Long text") || !strings.Contains(r.Details, "## Not a heading") || !strings.HasSuffix(r.Details, "end") {
		t.Fatalf("details %q", r.Details)
	}
}

func TestParseFallbackTitleAndCut(t *testing.T) {
	r := Parse("## Summary\nhi", "Task")
	if r.Title != "Task" || r.Body != "## Summary\nhi" || r.Details != "" {
		t.Fatalf("%+v", r)
	}
	long := strings.Repeat("é", 100)
	if got := Parse("# "+long+"\nx", "t").Title; len([]rune(got)) != 70 {
		t.Fatalf("title has %d characters", len([]rune(got)))
	}
}

func TestSection(t *testing.T) {
	if got := Section(sample, "Decisions"); got != "- chose 10" {
		t.Fatalf("%q", got)
	}
	if got := Section(sample, "checks run"); got != "`make test`: passed" {
		t.Fatalf("%q", got)
	}
	if got := Section(sample, "Missing"); got != "" {
		t.Fatalf("%q", got)
	}
	if got := Section(sample, "Details"); !strings.Contains(got, "## Not a heading") {
		t.Fatalf("a heading inside a fence must not end the section: %q", got)
	}
}
