package questions

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseTable(t *testing.T) {
	long := strings.Repeat("é", 120)
	tests := []struct {
		name    string
		in      string
		n       int
		title   string
		details string
		options []string
		rec     int // -1 = none
	}{
		{"blank", "  \n", 0, "", "", nil, -1},
		{"no heading, one line", "Which database should I use?", 1, "Which database should I use?", "", nil, -1},
		{"no heading, several lines", "**Which DB?**\nI looked at the code and found two.", 1, "Which DB?", "**Which DB?**\nI looked at the code and found two.", nil, -1},
		{"heading with options", "## Which DB?\nChecked go.mod.\nOptions:\n- Postgres (recommended)\n- SQLite\n", 1, "Which DB?", "Checked go.mod.", []string{"Postgres", "SQLite"}, 0},
		{"heading in code fence is not a heading", "## Real\ntext\n```\n## not a heading\n```\nmore", 1, "Real", "text\n```\n## not a heading\n```\nmore", nil, -1},
		{"text before first heading goes to the first question", "Some context.\n\n## One\nbody", 1, "One", "Some context.\n\nbody", nil, -1},
		{"accented", "## Quélle base chôisir?\nVérifié go.mod.\nOptions:\n- Postgres\n- SQLite (recommended)", 1, "Quélle base chôisir?", "Vérifié go.mod.", []string{"Postgres", "SQLite"}, 1},
		{"long title is cut", "## " + long + "\nx", 1, strings.Repeat("é", 80), "x", nil, -1},
		{"markdown marks removed", "## **Use `redis`?**\n", 1, "Use redis?", "", nil, -1},
		{"options without list stays details", "## Q\nOptions:\nnone really", 1, "Q", "Options:\nnone really", nil, -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			qs := Parse(tc.in)
			if len(qs) != tc.n {
				t.Fatalf("got %d questions: %+v", len(qs), qs)
			}
			if tc.n == 0 {
				return
			}
			q := qs[0]
			if q.Title != tc.title || q.Details != tc.details {
				t.Fatalf("title %q details %q", q.Title, q.Details)
			}
			want := tc.options
			if want == nil {
				want = []string{}
			}
			if !reflect.DeepEqual(q.Options, want) {
				t.Fatalf("options %#v", q.Options)
			}
			if tc.rec < 0 && q.Recommended != nil || tc.rec >= 0 && (q.Recommended == nil || *q.Recommended != tc.rec) {
				t.Fatalf("recommended %v", q.Recommended)
			}
		})
	}
}

// The marker is also understood in Russian, in both forms and any case.
func TestParseRussianRecommendedMarker(t *testing.T) {
	for _, mark := range []string{"\u0440\u0435\u043a\u043e\u043c\u0435\u043d\u0434\u0443\u044e", "\u0440\u0435\u043a\u043e\u043c\u0435\u043d\u0434\u0443\u0435\u0442\u0441\u044f", "\u0420\u0435\u043a\u043e\u043c\u0435\u043d\u0434\u0443\u044e"} {
		qs := Parse("## Q\nOptions:\n- A\n- B (" + mark + ")\n")
		if len(qs) != 1 || qs[0].Recommended == nil || *qs[0].Recommended != 1 || !reflect.DeepEqual(qs[0].Options, []string{"A", "B"}) {
			t.Errorf("%q: %+v", mark, qs)
		}
	}
}

func TestParseTwelveQuestionsKeepsTen(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 12; i++ {
		b.WriteString("## Question ")
		b.WriteString(string(rune('A' + i - 1)))
		b.WriteString("\nbody\n")
	}
	qs := Parse(b.String())
	if len(qs) != 10 {
		t.Fatalf("got %d", len(qs))
	}
	d := qs[9].Details
	if !strings.Contains(d, "## Question K") || !strings.Contains(d, "## Question L") {
		t.Fatalf("the last two must be appended to the last kept question: %q", d)
	}
}

func TestParseSeveralQuestions(t *testing.T) {
	qs := Parse("## First\na\n## Second\nOptions:\n- x\n- y (recommended)\n")
	if len(qs) != 2 || qs[0].Title != "First" || qs[1].Title != "Second" {
		t.Fatalf("%+v", qs)
	}
	if qs[1].Recommended == nil || *qs[1].Recommended != 1 || qs[1].Options[1] != "y" {
		t.Fatalf("%+v", qs[1])
	}
}
