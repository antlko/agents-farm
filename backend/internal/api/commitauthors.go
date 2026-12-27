package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/store"
)

// commitAuthorRoutes: commit author profiles and the pull request text of a task
// (migration 0016).
func (a *App) commitAuthorRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/commit-authors", a.listCommitAuthors),
		a.sessionRoute("POST /api/commit-authors", a.createCommitAuthor),
		a.sessionRoute("DELETE /api/commit-authors/{id}", a.deleteCommitAuthor),
		a.sessionRoute("GET /api/tasks/{id}/pr-text", a.getPRText),
		a.sessionRoute("PUT /api/tasks/{id}/pr-text", a.putPRText),
		a.sessionRoute("DELETE /api/tasks/{id}/pr-text", a.deletePRText),
	}
}

func commitAuthorDTO(c store.CommitAuthor) dto.CommitAuthor {
	return dto.CommitAuthor{ID: c.ID, Name: c.Name, Email: c.Email}
}

func (a *App) listCommitAuthors(w http.ResponseWriter, r *http.Request) {
	list, err := a.St.Q().ListCommitAuthors(r.Context())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := dto.CommitAuthors{Bot: dto.CommitAuthorBot{Name: a.F.Set.CommitName, Email: a.F.Set.CommitEmail}, Authors: make([]dto.CommitAuthor, len(list))}
	for i, c := range list {
		out.Authors[i] = commitAuthorDTO(c)
	}
	httpx.JSON(w, http.StatusOK, out)
}

var emailShape = regexp.MustCompile(`^[^@\s<>]+@[^@\s<>]+\.[^@\s<>]+$`)

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) })
}

func (a *App) createCommitAuthor(w http.ResponseWriter, r *http.Request) {
	var req dto.CommitAuthorCreate
	if !httpx.Read(w, r, &req, 8<<10) {
		return
	}
	name, email := strings.TrimSpace(req.Name), strings.TrimSpace(req.Email)
	f := fieldErrs{}
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 || hasControl(name) || strings.ContainsAny(name, "<>") || !strings.ContainsFunc(name, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		f["name"] = "Use a name of 1 to 100 characters with a letter or digit, without < or >."
	}
	if len(email) > 254 || !emailShape.MatchString(email) || hasControl(email) || strings.ContainsAny(email, " <>") {
		f["email"] = "Enter an email address like name@example.com."
	}
	if f.send(w) {
		return
	}
	c, err := a.St.Q().InsertCommitAuthor(r.Context(), name, email, a.F.Now())
	if errors.Is(err, store.ErrDuplicate) {
		httpx.Err(w, dto.ErrInvalid, "This author already exists.", map[string]string{"email": "This author already exists."})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, commitAuthorDTO(c))
}

func (a *App) deleteCommitAuthor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	found, err := a.St.Q().DeleteCommitAuthor(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !found {
		httpx.Err(w, dto.ErrNotFound, "That author does not exist (it may have been removed).", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func prTextDTO(in flow.PRTextInfo) dto.PRText {
	removed := in.Text.Removed
	if removed == nil {
		removed = []string{}
	}
	return dto.PRText{Title: in.Text.Title, Body: in.Text.Body, CommitMessage: in.Text.CommitMessage, Edited: in.Edited,
		Editable: in.Editable, AuthorID: in.AuthorID, HasPullRequest: in.HasPullRequest, Removed: removed}
}

func (a *App) respondPRText(w http.ResponseWriter, r *http.Request, id int64, status int) {
	in, err := a.F.PRTextInfoFor(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, status, prTextDTO(in))
}

func (a *App) getPRText(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		a.respondPRText(w, r, id, http.StatusOK)
	}
}

func (a *App) putPRText(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.PRTextUpdate
	if !httpx.Read(w, r, &req, 1<<20) {
		return
	}
	var text *flow.PRTextEdit
	if req.Text != nil {
		text = &flow.PRTextEdit{Title: req.Text.Title, Body: req.Text.Body, CommitMessage: req.Text.CommitMessage}
	}
	if err := a.F.SetPRText(r.Context(), id, req.AuthorID, text); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondPRText(w, r, id, http.StatusOK)
}

func (a *App) deletePRText(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.F.ResetPRText(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondPRText(w, r, id, http.StatusOK)
}
