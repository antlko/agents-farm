package flow

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/redact"
	"agent-farm/internal/report"
	"agent-farm/internal/store"
)

// Limits of the pull request text. GitHub refuses a body of 65536 characters.
const (
	PRTitleMax  = 256
	PRBodyMax   = 60000
	PRCommitMax = 60000
)

// PRText is the text of a pull request or merge request and of the commit
// behind it. It holds no credential and no secret: everything went through
// redact.Clean.
type PRText struct {
	Title         string // also the commit subject
	Body          string
	CommitMessage string // subject, blank line, body
	Removed       []string
}

// PRTextFor is the text to use for a task: what a person edited (when the task
// has an edit), else the text written from the task and the report file. Both
// pass through redact.Clean at the time of use. Call it with the Q of the
// transaction that locks the task when the answer must agree with the claim.
func (f *Flow) PRTextFor(ctx context.Context, q store.Q, task store.Task) (PRText, error) {
	known, err := f.known(ctx, q, task)
	if err != nil {
		return PRText{}, err
	}
	if task.PRTitle != "" {
		return cleanText(PRText{Title: task.PRTitle, Body: task.PRBody, CommitMessage: task.CommitMessage}, known), nil
	}
	return f.generated(ctx, q, task, known)
}

// known collects what must not be public for a task (nil hook = patterns only).
func (f *Flow) known(ctx context.Context, q store.Q, task store.Task) (redact.Known, error) {
	if f.KnownFor == nil {
		return redact.Known{}, nil
	}
	return f.KnownFor(ctx, q, task)
}

// generated writes the text from the task and the report file.
func (f *Flow) generated(ctx context.Context, q store.Q, task store.Task, known redact.Known) (PRText, error) {
	run, _, ok, err := q.LatestReportRun(ctx, task.ID, pipeline.TypeAgent, true)
	if err != nil {
		return PRText{}, err
	}
	md := ""
	if ok && run.Report != nil && run.ReportSource != nil && *run.ReportSource == protocol.ReportFile {
		md = *run.Report
	}
	return cleanText(BuildPRText(task, md), known), nil
}

// BuildPRText is the text written without the database; md is the report file text
// ("" = none). The title is the title of the report, else of the task. The body is
// the task (title, description, "Done when") and the Summary of the report, then a
// line that says where it came from. Decisions, checks, the rest of the report and
// any address stay out. It is not cleaned: PRTextFor does that.
func BuildPRText(task store.Task, md string) PRText {
	title := task.Title
	summary := ""
	if strings.TrimSpace(md) != "" {
		title = report.Parse(md, task.Title).Title
		summary = report.Section(md, "Summary")
	}
	title = oneLine(title)
	if title == "" {
		title = oneLine(Title(task.Description))
	}
	if title == "" {
		title = "Task #" + itoa(task.ID)
	}
	var parts []string
	var t strings.Builder
	t.WriteString("## Task\n\n")
	desc := strings.TrimSpace(task.Description)
	if task.Action != "" {
		desc = "" // a project function has a long internal text: only its name
	}
	if tt := strings.TrimSpace(task.Title); tt != "" && !strings.HasPrefix(desc, tt) {
		t.WriteString(tt)
		if desc != "" {
			t.WriteString("\n\n")
		}
	}
	t.WriteString(desc)
	if d := strings.TrimSpace(task.DoneWhen); d != "" && task.Action == "" {
		t.WriteString("\n\nDone when: " + d)
	}
	parts = append(parts, strings.TrimSpace(t.String()))
	if summary != "" {
		parts = append(parts, "## Summary\n\n"+summary)
	}
	parts = append(parts, "Created by Agent Farm (task #"+itoa(task.ID)+").")
	body := strings.Join(parts, "\n\n")
	return PRText{Title: title, Body: body, CommitMessage: title + "\n\n" + body}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// oneLine makes a single line of at most PRTitleMax runes.
func oneLine(s string) string {
	return clipRunes(strings.Join(strings.Fields(s), " "), PRTitleMax)
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}

// cleanText passes the three texts through redact.Clean and clips them.
func cleanText(t PRText, known redact.Known) PRText {
	var kinds []string
	add := func(s string) string {
		out, k := redact.Clean(s, known)
		kinds = append(kinds, k...)
		return out
	}
	t.Title = oneLine(add(t.Title))
	t.Body = clipRunes(add(t.Body), PRBodyMax)
	t.CommitMessage = clipRunes(add(t.CommitMessage), PRCommitMax)
	if t.Title == "" {
		t.Title = "Agent Farm task"
	}
	t.Removed = uniqueSorted(kinds)
	return t
}

func uniqueSorted(in []string) []string {
	out := []string{}
	for _, k := range in {
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// BranchName is the branch a pull_request step pushes: farm/task-<id>-<slug>. The
// slug comes from the title without what the patterns of redact remove.
func BranchName(task store.Task) string { return branchName(task, redact.Known{}) }

// BranchFor is BranchName that also leaves out what is known to be secret.
func (f *Flow) BranchFor(ctx context.Context, q store.Q, task store.Task) (string, error) {
	known, err := f.known(ctx, q, task)
	if err != nil {
		return "", err
	}
	return branchName(task, known), nil
}

func branchName(task store.Task, known redact.Known) string {
	title, _ := redact.Clean(task.Title, known)
	title = strings.ReplaceAll(title, redact.Removed, " ")
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return protocol.BranchPrefix + "task-" + itoa(task.ID)
	}
	return protocol.BranchPrefix + "task-" + itoa(task.ID) + "-" + slug
}

// ---- reading and editing ----

// PRTextInfo is what the pull request card shows.
type PRTextInfo struct {
	Text           PRText
	Edited         bool
	Editable       bool
	AuthorID       *int64
	HasPullRequest bool // the repository takes a pull request (GitHub, GitLab)
}

// prStep returns the pull_request step of the task, if its pipeline has one.
func prStep(steps []store.Step) (store.Step, bool) {
	for _, s := range steps {
		if s.Type == pipeline.TypePullRequest {
			return s, true
		}
	}
	return store.Step{}, false
}

// prTextEditable says whether the text may still change: the task is alive, and
// the pull request step has not started and has not passed (a failed one may be
// edited, so that Retry uses the edit).
func prTextEditable(task store.Task, steps []store.Step) bool {
	if task.Status == dto.TaskCanceled || task.Status == dto.TaskCompleted {
		return false
	}
	st, ok := prStep(steps)
	if !ok {
		return false
	}
	switch st.Status {
	case dto.StepPending, dto.StepQueued, dto.StepError:
		return true
	}
	return false
}

// notFoundPR is the error for a task without a pull request step.
func notFoundPR() error {
	return &Error{Code: dto.ErrNotFound, Msg: "This task has no pull request step."}
}

// PRTextInfoFor reads the text, with whether it is edited and may be edited.
func (f *Flow) PRTextInfoFor(ctx context.Context, taskID int64) (PRTextInfo, error) {
	q := f.St.Q()
	task, err := q.TaskByID(ctx, taskID)
	if err != nil {
		return PRTextInfo{}, err
	}
	steps, err := q.StepsOfTask(ctx, taskID)
	if err != nil {
		return PRTextInfo{}, err
	}
	if _, ok := prStep(steps); !ok {
		return PRTextInfo{}, notFoundPR()
	}
	repo, err := q.RepositoryByID(ctx, task.RepositoryID)
	if err != nil {
		return PRTextInfo{}, err
	}
	text, err := f.PRTextFor(ctx, q, task)
	if err != nil {
		return PRTextInfo{}, err
	}
	return PRTextInfo{
		Text: text, Edited: task.PRTitle != "", Editable: prTextEditable(task, steps), AuthorID: task.CommitAuthorID,
		HasPullRequest: repo.Provider == dto.ProviderGitHub || repo.Provider == dto.ProviderGitLab,
	}, nil
}

// PRTextEdit is the text a person wrote.
type PRTextEdit struct {
	Title, Body, CommitMessage string
}

// checkPRText validates and cleans an edit; a text that holds something redact
// would remove is refused with a field error that names the kind.
func (f *Flow) checkPRText(ctx context.Context, q store.Q, task store.Task, e PRTextEdit) (PRTextEdit, error) {
	known, err := f.known(ctx, q, task)
	if err != nil {
		return e, err
	}
	e.Title = strings.TrimSpace(e.Title)
	e.Body = strings.TrimSpace(e.Body)
	e.CommitMessage = strings.TrimSpace(e.CommitMessage)
	fields := map[string]string{}
	check := func(field, label, text string, min, max int, oneLn bool) {
		n := utf8.RuneCountInString(text)
		switch {
		case strings.ContainsRune(text, 0):
			fields[field] = "The " + label + " has a character that is not allowed."
		case n < min:
			fields[field] = "Write the " + label + "."
		case n > max:
			fields[field] = "The " + label + " is too long."
		case oneLn && strings.ContainsAny(text, "\r\n"):
			fields[field] = "The " + label + " must be one line."
		default:
			if _, kinds := redact.Clean(text, known); len(kinds) > 0 {
				fields[field] = "The " + label + " has a " + strings.Join(kinds, ", ") + ". Remove it."
			}
		}
	}
	check("title", "title", e.Title, 1, PRTitleMax, true)
	check("body", "description", e.Body, 0, PRBodyMax, false)
	check("commit_message", "commit message", e.CommitMessage, 1, PRCommitMax, false)
	if len(fields) > 0 {
		first := ""
		for _, k := range []string{"title", "body", "commit_message"} {
			if m, ok := fields[k]; ok {
				first = m
				break
			}
		}
		return e, &Error{Code: dto.ErrInvalid, Msg: first, Fields: fields}
	}
	return e, nil
}

// SetPRText saves the author (nil = the farm's own) and, when text is not nil, the
// edited text. The check of the state and the write are one transaction that holds
// the task lock, as the claim does when it reads the text.
func (f *Flow) SetPRText(ctx context.Context, taskID int64, authorID *int64, text *PRTextEdit) error {
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		if _, ok := prStep(steps); !ok {
			return notFoundPR()
		}
		if !prTextEditable(task, steps) {
			return wrongState("The pull request text cannot change now.")
		}
		if authorID != nil {
			if _, err := t.Q.CommitAuthorByID(ctx, *authorID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return invalid("author_id", "That author does not exist.")
				}
				return err
			}
		}
		var clean PRTextEdit
		if text != nil {
			if clean, err = f.checkPRText(ctx, t.Q, task, *text); err != nil {
				return err
			}
		}
		if err := t.Q.SetCommitAuthor(ctx, task.ID, authorID); err != nil {
			return err
		}
		line := "Commit author changed"
		if text != nil {
			if err := t.Q.SetPRText(ctx, task.ID, clean.Title, clean.Body, clean.CommitMessage); err != nil {
				return err
			}
			line = "Pull request text edited"
		}
		t.hint(dto.EventTask, task.ID)
		return t.event(ctx, task, "", line)
	})
}

// ResetPRText goes back to the generated text; the author stays.
func (f *Flow) ResetPRText(ctx context.Context, taskID int64) error {
	return f.Run(ctx, func(t *Tx) error {
		task, steps, err := t.load(ctx, taskID)
		if err != nil {
			return err
		}
		if _, ok := prStep(steps); !ok {
			return notFoundPR()
		}
		if !prTextEditable(task, steps) {
			return wrongState("The pull request text cannot change now.")
		}
		if err := t.Q.SetPRText(ctx, task.ID, "", "", ""); err != nil {
			return err
		}
		t.hint(dto.EventTask, task.ID)
		return t.event(ctx, task, "", "Pull request text reset")
	})
}

// CommitAuthorFor is the name and email commits of the task are made as.
func (f *Flow) CommitAuthorFor(ctx context.Context, q store.Q, task store.Task) (name, email string, err error) {
	if task.CommitAuthorID != nil {
		a, err := q.CommitAuthorByID(ctx, *task.CommitAuthorID)
		if err == nil {
			return a.Name, a.Email, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return "", "", err
		}
	}
	return f.Set.CommitName, f.Set.CommitEmail, nil
}
