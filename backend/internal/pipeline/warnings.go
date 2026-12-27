package pipeline

import "fmt"

// Warning codes. A warning never blocks saving or starting.
const (
	WarnPushWithoutApproval = "push_without_approval"
	WarnPushAfterApproval   = "push_after_approval"
	WarnNothingToPush       = "nothing_to_push"
	WarnAfterPush           = "after_push"
	WarnNothingToApprove    = "nothing_to_approve"
	WarnNothingToReview     = "nothing_to_review"
)

// Warning is something about a valid pipeline that its author should know.
// Line, Step and Field are as in Error.
type Warning struct {
	Line    int    `json:"line"`
	Step    string `json:"step"`
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// FilesKeep is the file right of a component whose changes are the result of
// its step (agents.FilesKeep).
const FilesKeep = "keep"

// Warnings lists what is allowed but probably not meant, in step order. files
// gives the file rights of a step's component ("read", "scratch", "keep"); nil
// means the usual value of the type, which is "keep" for an agent step. src is
// the text s was read from, for the line numbers; "" = no lines.
//
// A way back (on_fail, on_reject) never hides a case: when a check after an
// approval sends the task back across it, the approval is asked again.
func Warnings(s Spec, src string, files func(Step) string) []Warning {
	s = s.Normalize()
	var pos *positions
	if src != "" {
		_, pos, _ = read(src)
	}
	out := []Warning{}
	add := func(i int, code, format string, a ...any) {
		out = append(out, Warning{Line: pos.stepLine(i, "type"), Step: s.Steps[i].ID, Field: "type", Code: code, Message: fmt.Sprintf(format, a...)})
	}
	changes := func(st Step) bool {
		return st.Type == TypeAgent && (files == nil || files(st) == FilesKeep)
	}
	push := -1 // the first pull_request step
	for i, st := range s.Steps {
		if st.Type == TypePullRequest {
			push = i
			break
		}
	}
	for i, st := range s.Steps {
		switch st.Type {
		case TypeApproval:
			if i == 0 {
				add(i, WarnNothingToApprove, "'%s' is the first step, so there is nothing to approve yet.", st.Name)
			}
		case TypeReviewer:
			work := false
			for _, b := range s.Steps[:i] {
				work = work || b.Type == TypePlan || b.Type == TypeAgent
			}
			if !work {
				add(i, WarnNothingToReview, "There is nothing before '%s' for it to read.", st.Name)
			}
		case TypeAgent:
			if push >= 0 && i > push && changes(st) {
				add(i, WarnAfterPush, "Files that '%s' changes are not added to the pull request, because it runs after it.", st.Name)
			}
		case TypePullRequest:
			if i != push {
				continue
			}
			approval, anyChange, late := -1, false, -1
			for j, b := range s.Steps[:i] {
				switch {
				case b.Type == TypeApproval:
					approval, late = j, -1
				case changes(b):
					anyChange = true
					if approval >= 0 && late < 0 {
						late = j
					}
				}
			}
			switch {
			case approval < 0:
				add(i, WarnPushWithoutApproval, "'%s' runs without your approval: the branch is pushed as soon as the steps before it pass.", st.Name)
			case late >= 0:
				add(i, WarnPushAfterApproval, "'%s' pushes changes made after your last approval: '%s' runs after '%s'.", st.Name, s.Steps[late].Name, s.Steps[approval].Name)
			}
			if !anyChange {
				add(i, WarnNothingToPush, "No step before '%s' changes files, so it will be skipped.", st.Name)
			}
		}
	}
	return out
}
