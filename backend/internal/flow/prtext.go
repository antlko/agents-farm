package flow

import (
	"context"
	"fmt"
	"strings"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/report"
	"agent-farm/internal/store"
)

// PRText is the text of a pull request or merge request and of the commit
// behind it. It holds no credential and no secret.
type PRText struct {
	Title         string // also the commit subject
	Body          string
	CommitMessage string // subject, blank line, body
}

// prSections are the report sections that go into the pull request.
var prSections = []string{"Summary", "Decisions", "Checks run", "Not done"}

// PRTextFor builds the text for a task. With a report written to a file (not
// the agent's last message) the title is the report title and the body holds
// Summary, Decisions, Checks run and Not done, then the task link. Details,
// the plan, a final_message report and the report of a step whose changes are not
// kept never go in. Without one, the title is
// the task title and the body is the task description.
func (f *Flow) PRTextFor(ctx context.Context, q store.Q, task store.Task) (PRText, error) {
	run, _, ok, err := q.LatestReportRun(ctx, task.ID, pipeline.TypeAgent, true)
	if err != nil {
		return PRText{}, err
	}
	md := ""
	if ok && run.Report != nil && run.ReportSource != nil && *run.ReportSource == protocol.ReportFile {
		md = *run.Report
	}
	return BuildPRText(task, md, f.Set.PublicURL), nil
}

// BuildPRText is PRTextFor without the database; md is the report file text
// ("" = none).
func BuildPRText(task store.Task, md, publicURL string) PRText {
	link := fmt.Sprintf("Created by Agent Farm (task #%d).", task.ID)
	if u := strings.TrimRight(publicURL, "/"); u != "" {
		link = fmt.Sprintf("Created by Agent Farm: %s/tasks/%d", u, task.ID)
	}
	var title, body, commit string
	if strings.TrimSpace(md) != "" {
		rep := report.Parse(md, task.Title)
		title = rep.Title
		var parts []string
		for _, name := range prSections {
			if s := report.Section(md, name); s != "" {
				parts = append(parts, "## "+name+"\n\n"+s)
			}
		}
		if len(parts) == 0 {
			parts = append(parts, rep.Body)
		}
		parts = append(parts, link)
		body = strings.TrimSpace(strings.Join(parts, "\n\n"))
		commit = title + "\n\n" + body
	} else {
		title = task.Title
		var b strings.Builder
		b.WriteString(task.Description)
		if task.DoneWhen != "" {
			b.WriteString("\n\nDone when: " + task.DoneWhen)
		}
		b.WriteString("\n\n" + link)
		body = b.String()
		commit = title + "\n\n" + link
	}
	return PRText{Title: title, Body: body, CommitMessage: commit}
}
