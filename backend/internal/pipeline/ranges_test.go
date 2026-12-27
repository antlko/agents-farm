package pipeline

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRangesCommentsBlocksAndFlow(t *testing.T) {
	src := `# top
name: Demo
steps:
  # the coder
  - id: code # beside
    type: agent
    profile: claude

    prompt: |
      line one
      # still the prompt
  - {id: test, type: check, run: make} # beside

  # stray

  # review it
  - {id: review, type: reviewer,
     profile: claude}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}

other: 1
`
	want := []StepRange{{"code", 0, 5, 11}, {"test", 1, 12, 12}, {"review", 2, 17, 18}, {"approve", 3, 19, 19}, {"pr", 4, 20, 20}}
	got := Ranges(src)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ranges\n got %+v\nwant %+v", got, want)
	}
	b, _ := json.Marshal(got[0])
	if string(b) != `{"id":"code","index":0,"start":5,"end":11}` {
		t.Errorf("JSON: %s", b)
	}
}

func TestRangesWorkWhenRulesFail(t *testing.T) {
	// no approval, bad type, duplicate ids: Parse refuses it, Ranges still reads the list
	src := "name: X\nsteps:\n  - {id: a, type: robot}\n  - {id: a}\n  - {}\n"
	if _, errs := Parse(src); len(errs) == 0 {
		t.Fatal("should be invalid")
	}
	got := Ranges(src)
	if len(got) != 3 || got[0].ID != "a" || got[1].ID != "a" || got[2].ID != "" || got[2].Start != 5 {
		t.Errorf("ranges: %+v", got)
	}
	for _, bad := range []string{"", "not: [yaml", "name: X\n", "steps: 3\n", "steps:\n  - plain\n", "- a\n- b\n"} {
		if r := Ranges(bad); r == nil || len(r) != 0 {
			t.Errorf("Ranges(%q) = %#v, want an empty, non-nil list", bad, r)
		}
	}
}

func TestRangesFoldedAndLastStepAtEndOfFile(t *testing.T) {
	src := "name: X\nsteps:\n- id: a\n  type: check\n  run: >\n    one\n    two\n\n    three\n- id: b\n  type: approval"
	got := Ranges(src)
	want := []StepRange{{"a", 0, 3, 9}, {"b", 1, 10, 11}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	// a step with a lone dash above the mapping
	got = Ranges("steps:\n  -\n    id: a\n    type: approval\n")
	if len(got) != 1 || got[0].Start != 2 || got[0].End != 4 {
		t.Errorf("lone dash: %+v", got)
	}
	// the parsed spec and the ranges agree on the number of steps
	spec, errs := Parse(strings.Replace(valid, "name: T", "name: T # c", 1))
	if len(errs) != 0 || len(Ranges(valid)) != len(spec.Steps) {
		t.Errorf("count: %v", errs)
	}
}
