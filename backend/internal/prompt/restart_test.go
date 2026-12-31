package prompt

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/texts"
)

func TestTheMessagesOfARestartStandUnderDoneWhenInEveryStepType(t *testing.T) {
	for _, typ := range []string{pipeline.TypePlan, pipeline.TypeAgent, pipeline.TypeReviewer, pipeline.TypeCheck} {
		p := Build(Input{StepType: typ, Title: "T", Description: "Do it", DoneWhen: "It works", Restarts: []string{"first", " ", "second"}})
		want := "## Done when\n\nIt works\n\n## Added by the user later\n\nfirst\n\nsecond\n\n"
		if !strings.Contains(p, want) || strings.Count(p, "Added by the user later") != 1 {
			t.Errorf("%s:\n%s", typ, p)
		}
		if q := Build(Input{StepType: typ, Title: "T", Description: "Do it", Restarts: []string{"  "}}); strings.Contains(q, "Added by the user later") {
			t.Errorf("%s: an empty message adds no heading", typ)
		}
	}
}

func TestWorkAlreadyDoneIsForPlanAndAgentStepsAndLeftOutWhenEmpty(t *testing.T) {
	files := []string{"a.go", "b_test.go"}
	reports := []StepReport{{Name: "Code", Text: "# Built\n## Summary\nThe check."}}
	for _, typ := range []string{pipeline.TypePlan, pipeline.TypeAgent} {
		p := Build(Input{StepType: typ, Title: "T", Description: "Do it", WorkFiles: files, WorkReports: reports})
		for _, want := range []string{"# Work already done in this task\n\nThe workspace already holds", "- a.go\n- b_test.go\n", "## Code\n\n# Built"} {
			if !strings.Contains(p, want) {
				t.Errorf("%s lacks %q:\n%s", typ, want, p)
			}
		}
		if q := Build(Input{StepType: typ, Title: "T", Description: "Do it"}); strings.Contains(q, "Work already done") {
			t.Errorf("%s: nothing to say, no part", typ)
		}
		if q := Build(Input{StepType: typ, Title: "T", Description: "Do it", WorkReports: reports}); !strings.Contains(q, "Work already done") || strings.Contains(q, "Files changed so far") {
			t.Errorf("%s: a report alone is enough:\n%s", typ, q)
		}
	}
	for _, typ := range []string{pipeline.TypeReviewer, pipeline.TypeCheck} {
		if p := Build(Input{StepType: typ, Title: "T", Description: "Do it", WorkFiles: files, WorkReports: reports}); strings.Contains(p, "Work already done") {
			t.Errorf("%s has no such part", typ)
		}
	}
}

func TestWorkAlreadyDoneListsAtMostTheUsualNumberOfFilesAndTheSentenceCanBeChanged(t *testing.T) {
	var many []string
	for i := 0; i < MaxChangedFiles+5; i++ {
		many = append(many, fmt.Sprintf("f%d.go", i))
	}
	in := Input{StepType: pipeline.TypeAgent, Title: "T", Description: "Do it", WorkFiles: many,
		Texts: texts.Set{texts.KeyWorkDone: "Your own words about the work."}}
	p := Build(in)
	if !strings.Contains(p, "- and 5 more\n") || strings.Contains(p, fmt.Sprintf("f%d.go", MaxChangedFiles)) || !strings.Contains(p, "Your own words about the work.") {
		t.Errorf("%s", p)
	}
}
