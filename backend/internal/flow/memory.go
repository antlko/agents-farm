package flow

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/report"
	"agent-farm/internal/store"
)

// Task summaries (spec 5.2). The server builds them from the report the agent
// already wrote, so they cost no tokens.
const (
	// SummaryMaxBytes is the most a summary body holds.
	SummaryMaxBytes = 2 << 10
	// SummaryFinalMessageChars is how much of a final-message report is kept.
	SummaryFinalMessageChars = 600
	backfillBatch            = 200
)

// remember writes the summary of a task that has just completed. A task that
// is reopened and finished again replaces its row (the user's "hidden" stays).
func (t *Tx) remember(ctx context.Context, task store.Task) error {
	s, err := buildSummary(ctx, t.Q, task)
	if err != nil {
		return err
	}
	_, err = t.Q.UpsertSummary(ctx, s, t.now)
	return err
}

// buildSummary makes the summary row of a completed task from the newest report
// of an agent step, else from the plan. InPrompts is true only if an approval
// passed and no agent or plan step after it: otherwise no person approved the text, so it
// is searchable but never put into prompts.
func buildSummary(ctx context.Context, q store.Q, task store.Task) (store.TaskSummary, error) {
	s := store.TaskSummary{TaskID: task.ID, ProjectID: task.ProjectID, Title: task.Title}
	run, _, ok, err := q.LatestReportRun(ctx, task.ID, pipeline.TypeAgent, false)
	if err != nil {
		return s, err
	}
	if !ok { // a task that only planned: the plan is its result
		if run, _, ok, err = q.LatestReportRun(ctx, task.ID, pipeline.TypePlan, false); err != nil {
			return s, err
		}
	}
	steps, err := q.StepsOfTask(ctx, task.ID)
	if err != nil {
		return s, err
	}
	var parts []string
	if ok && run.Report != nil && strings.TrimSpace(*run.Report) != "" {
		md := *run.Report
		rep := report.Parse(md, task.Title)
		s.Title = rep.Title
		if run.ReportSource != nil && *run.ReportSource == protocol.ReportFinalMessage {
			text := rep.Body // without the title line: it is the title of the row already
			if text == "" {
				text = strings.TrimSpace(md)
			}
			parts = append(parts, clipChars(text, SummaryFinalMessageChars))
		} else {
			if sum := report.Section(md, "Summary"); sum != "" {
				parts = append(parts, flatten(sum, " "))
			} else if rep.Body != "" {
				parts = append(parts, clipChars(flatten(rep.Body, " "), SummaryFinalMessageChars))
			}
			if d := report.Section(md, "Decisions"); d != "" && !nothing(d) {
				parts = append(parts, "Decisions:\n"+bullets(d))
			}
			if n := report.Section(md, "Not done"); n != "" && !nothing(n) {
				parts = append(parts, "Not done:\n"+bullets(n))
			}
		}
	}
	if len(parts) == 0 {
		parts = append(parts, clipChars(flatten(task.Description, " "), SummaryFinalMessageChars))
	}
	if way := onTheWay(steps); way != "" {
		parts = append(parts, "On the way: "+way+".")
	}
	s.Body = cutUTF8(strings.Join(parts, "\n\n"), SummaryMaxBytes)
	if s.InPrompts, err = q.ApprovalPassed(ctx, task.ID); err != nil {
		return s, err
	}
	return s, nil
}

// onTheWay counts the loops: "Tests failed 2 times; Review asked for changes once".
func onTheWay(steps []store.Step) string {
	var out []string
	for _, st := range steps {
		if st.LoopsUsed <= 0 {
			continue
		}
		times := fmt.Sprintf("%d times", st.LoopsUsed)
		if st.LoopsUsed == 1 {
			times = "once"
		}
		switch st.Type {
		case pipeline.TypeCheck:
			out = append(out, fmt.Sprintf("%s failed %s", st.Name, times))
		case pipeline.TypeReviewer:
			out = append(out, fmt.Sprintf("%s asked for changes %s", st.Name, times))
		}
	}
	return strings.Join(out, "; ")
}

// nothing is true for a "Not done" or "Decisions" section that says there is none.
func nothing(s string) bool {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), ".!- "))
	return s == "nothing" || s == "none" || s == "n/a" || s == ""
}

// flatten joins the lines of a section into one line, leaving out list marks.
func flatten(s, sep string) string { return strings.Join(plainLines(s), sep) }

// bullets writes a section as a markdown list. A section that has a list or a code
// block already is markdown and stays as it is; otherwise every line is an item.
func bullets(s string) string {
	if strings.Contains(s, "```") || strings.Contains(s, "~~~") || listLine.MatchString(s) {
		return strings.TrimSpace(s)
	}
	return "- " + strings.Join(plainLines(s), "\n- ")
}

var (
	// listLine is a line that starts a list item: "- x", "* x", "+ x", "1. x".
	listLine = regexp.MustCompile(`(?m)^[ \t]*([-*+]|\d+[.)])[ \t]+\S`)
	// listMark is one such mark at the start of a trimmed line. "**bold**", "--flag"
	// and "-1" are text.
	listMark = regexp.MustCompile(`^[-*+](\s+|$)`)
)

// plainLines are the lines of a section without list marks and empty lines.
func plainLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(listMark.ReplaceAllString(strings.TrimSpace(l), ""))
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func clipChars(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n]))
}

// BackfillSummaries builds the summary of every completed task that has none,
// 200 per transaction. It is idempotent: a second call finds nothing to do.
// The server calls it once after the migrations; an error is logged by the
// caller and does not stop the server.
func (f *Flow) BackfillSummaries(ctx context.Context) error {
	for {
		var n int
		err := f.Run(ctx, func(t *Tx) error {
			ids, err := t.Q.CompletedWithoutSummary(ctx, backfillBatch)
			if err != nil {
				return err
			}
			n = len(ids)
			for _, id := range ids {
				task, err := t.Q.TaskByID(ctx, id)
				if err != nil {
					return err
				}
				s, err := buildSummary(ctx, t.Q, task)
				if err != nil {
					return err
				}
				when := t.now
				if task.FinishedAt != nil {
					when = *task.FinishedAt
				}
				// every listed task gets a row, so the next batch is a new one
				if _, err := t.Q.UpsertSummary(ctx, s, when); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if n < backfillBatch {
			return nil
		}
	}
}
