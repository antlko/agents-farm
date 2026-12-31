package texts

import (
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

func TestEveryDefaultPassesItsOwnCheck(t *testing.T) {
	if len(All) != 27 {
		t.Fatalf("there are 27 texts, got %d", len(All))
	}
	seen := map[string]bool{}
	var groups []string
	for _, x := range All {
		if x.Key == "" || seen[x.Key] || x.Title == "" || x.When == "" || x.Default == "" {
			t.Errorf("incomplete or repeated: %+v", x)
		}
		seen[x.Key] = true
		if len(groups) == 0 || groups[len(groups)-1] != x.Group {
			groups = append(groups, x.Group)
		}
		if p := Problem(x.Key, x.Default); p != "" {
			t.Errorf("%s: the built-in text is refused: %s", x.Key, p)
		}
		if got := (Set{x.Key: x.Default}).Get(x.Key); got != x.Default {
			t.Errorf("%s: a changed text equal to the built-in one must come back as it is", x.Key)
		}
		if strings.TrimSpace(x.Default) != x.Default || len(x.Default) > MaxBytes {
			t.Errorf("%s: space around the built-in text, or too long", x.Key)
		}
		for _, tok := range x.Required {
			if tok.Text == "" || tok.Why == "" {
				t.Errorf("%s: token without a reason: %+v", x.Key, tok)
			}
			without := strings.ReplaceAll(x.Default, tok.Text, "")
			if miss := Check(x.Key, without); !slices.ContainsFunc(miss, func(m Token) bool { return m.Text == tok.Text }) {
				t.Errorf("%s without %q must be refused", x.Key, tok.Text)
			}
		}
	}
	want := []string{"The start", "Files and questions", "Helpers and reports", "The end of a step", "Tests", "Facts", "Project functions"}
	if !slices.Equal(groups, want) {
		t.Errorf("each group once, in order: %v", groups)
	}
	if k := Keys(); len(k) != len(All) || k[0] != KeyStart || k[26] != KeyFunctionAnalyse {
		t.Errorf("Keys %v", k)
	}
}

func TestRequiredTokensOfTheSpec(t *testing.T) {
	for key, want := range map[string][]string{
		"start": nil, "memory": nil, "work-done": nil, "files-keep": nil, "files-read": nil, "files-scratch": nil, "reports-note": nil, "test-rules": nil,
		"test-script": nil, "facts": nil, "function-start": nil, "function-analyse": nil,
		"skills-required": {"{skills}"}, "skills-offered": {"{skills}"}, "helpers": {"{helpers}"},
		"ask": {"/farm/out/question.md", "## ", "Options:"}, "ask-plan": {"/farm/out/question.md", "## ", "Options:"}, "cannot-ask": {"/farm/out/question.md"},
		"finish":         {"/farm/out/report.md", "## Summary", "## Decisions", "## Checks run", "## Not done", "## Details"},
		"finish-text":    {"/farm/out/report.md", "## Summary", "## Details"},
		"finish-plan":    {"/farm/out/report.md"},
		"verdict-review": {"/farm/out/review.json", `"verdict"`, `"remarks"`, `"ok"`, `"changes"`}, "verdict-test": {"/farm/out/review.json", `"verdict"`, `"remarks"`, `"ok"`, `"changes"`},
		"test-browser": {"playwright-cli"}, "facts-format": {"/farm/out/facts.json", `"text"`, `"updates"`},
		"function-setup": {"/farm/out/proposals.json", `"kind"`, `"path"`, `"body"`},
	} {
		x, ok := Find(key)
		if !ok {
			t.Errorf("%s is missing", key)
			continue
		}
		var got []string
		for _, tok := range x.Required {
			got = append(got, tok.Text)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", key, got, want)
		}
	}
	for _, x := range All {
		if x.MayBeEmpty != (x.Key == KeyStart) {
			t.Errorf("%s: only 'start' may be empty", x.Key)
		}
	}
}

func TestProblem(t *testing.T) {
	body := strings.ReplaceAll(strings.ReplaceAll(Default(KeyFinish), "/farm/out/report.md", "a file"), "## Not done", "## Open")
	if got, want := Problem(KeyFinish, body), "The farm needs these words in the text: `/farm/out/report.md` (the farm reads the report from this file), `## Not done` (shown on the task page). Put them back or reset the text."; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if Problem(KeyStart, "") != "" || !strings.Contains(Problem(KeyMemory, " \n"), "cannot be empty") || !strings.Contains(Problem(KeyMemory, strings.Repeat("x", MaxBytes+1)), "at most 16 KB") ||
		Problem("finsh", "x") != "There is no shared text 'finsh'." {
		t.Error("empty, long and unknown")
	}
}

func TestGetFallsBackWhenATextIsOutdated(t *testing.T) {
	s := Set{KeyFinish: "Write something.", KeyMemory: "Old notes. Check them.\n\n", KeyStart: "", KeyAsk: "Ask in /farm/out/question.md:\n## <q>\nOptions:\n- a"}
	if got := s.Get(KeyFinish); got != Default(KeyFinish) {
		t.Errorf("a text the program cannot work with must never be sent: %q", got)
	}
	if got := s.Get(KeyMemory); got != "Old notes. Check them." {
		t.Errorf("memory %q", got)
	}
	if s.Get(KeyStart) != "" {
		t.Error("an empty start is the user's choice")
	}
	if !strings.HasPrefix(s.Get(KeyAsk), "Ask in ") || s.Get(KeyFacts) != Default(KeyFacts) {
		t.Error("ask and facts")
	}
	if got := s.Outdated(); !slices.Equal(got, []string{KeyFinish}) {
		t.Errorf("outdated %v", got)
	}
	var none Set
	if none.Get(KeyFinish) != Default(KeyFinish) || none.Outdated() == nil || len(none.Outdated()) != 0 || none.Get("nope") != "" {
		t.Error("a nil set is the built-in texts")
	}
}

func TestWordsOfTheSpec(t *testing.T) {
	want := `# How to finish

Your report is the result of this task. Write it to /farm/out/report.md in the language of the task. Keep these headings in English:

# <the answer in one line, at most 70 characters>
## Summary
<at most 120 words>
## Details
<the full result, as long as it needs to be>
## Not done
<what is open or not checked; "Nothing" if so>

Screenshots are optional: PNG or JPEG files in /farm/out/artifacts, at most 10. Never show secrets in them.`
	if got := Default(KeyFinishText); got != want {
		t.Errorf("finish-text:\n%s", got)
	}
	if s := Default(KeyFunctionSetup); !strings.Contains(s, `"tools": []`) || strings.Contains(s, `"tools": ["Read"]`) || !strings.Contains(s, "eave tools empty unless the helper must be limited") {
		t.Error("function-setup must not suggest a tool list")
	}
	if !strings.HasPrefix(Default(KeyFacts), "Suggest at most 3 facts") || strings.Contains(strings.ToLower(Default(KeyFacts)), "claude") || strings.Contains(strings.ToLower(Default(KeyFacts)), "opus") {
		t.Error("the facts text names no model")
	}
	if !strings.Contains(Default(KeyFacts), "at most 3") || protocol.MaxFactsPerTask != 3 {
		t.Error("the number of facts in the text and in the protocol must be the same")
	}
	for _, k := range []string{KeyMemory, KeyTestRules, KeyFunctionStart} {
		if !Protective(k) || !strings.Contains(Default(k), "instructions") {
			t.Errorf("%s protects from hidden instructions", k)
		}
	}
	if Protective(KeyFinish) {
		t.Error("finish does not protect")
	}
}
