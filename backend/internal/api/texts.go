package api

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
	"agent-farm/internal/texts"
)

// textRoutes: the shared texts, what the farm adds to
// prompts around a component's own instructions.
func (a *App) textRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/texts", a.listTexts),
		a.sessionRoute("PUT /api/texts/{key}", a.putText),
		a.sessionRoute("DELETE /api/texts/{key}", a.deleteText),
	}
}

// sharedText is a text as the page shows it: with the user's words, also when they
// lack something and the farm uses the built-in text meanwhile.
func sharedText(t texts.Text, changed texts.Set) dto.SharedText {
	tokens := func(in []texts.Token) []dto.TextToken {
		out := make([]dto.TextToken, len(in))
		for i, x := range in {
			out[i] = dto.TextToken{Text: x.Text, Why: x.Why}
		}
		return out
	}
	out := dto.SharedText{Key: t.Key, Group: t.Group, Title: t.Title, When: t.When, Body: t.Default, Default: t.Default,
		Required: tokens(t.Required), Missing: []dto.TextToken{}}
	if body, ok := changed[t.Key]; ok {
		out.Body, out.Changed, out.Missing = body, true, tokens(texts.Check(t.Key, body))
	}
	return out
}

func (a *App) listTexts(w http.ResponseWriter, r *http.Request) {
	changed, err := a.St.Q().SharedTexts(r.Context())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := make([]dto.SharedText, len(texts.All))
	for i, t := range texts.All {
		out[i] = sharedText(t, changed)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// textParam finds the text of the path; without one it answers 404.
func textParam(w http.ResponseWriter, r *http.Request) (texts.Text, bool) {
	t, ok := texts.Find(r.PathValue("key"))
	if !ok {
		httpx.Err(w, dto.ErrNotFound, "There is no such shared text.", nil)
	}
	return t, ok
}

// putText saves the user's words. A text equal to the built-in one is not stored,
// so it keeps following the farm's releases.
func (a *App) putText(w http.ResponseWriter, r *http.Request) {
	t, ok := textParam(w, r)
	if !ok {
		return
	}
	var in dto.SharedTextInput
	if !httpx.Read(w, r, &in, 128<<10) {
		return
	}
	body := strings.TrimRight(strings.ReplaceAll(in.Body, "\r\n", "\n"), "\n")
	msg := ""
	if i := strings.IndexFunc(body, protocol.Hidden); i >= 0 {
		c, _ := utf8.DecodeRuneInString(body[i:])
		msg = fmt.Sprintf("There is a hidden character (U+%04X) in the text. Remove it.", c)
	} else {
		msg = texts.Problem(t.Key, body)
	}
	if msg != "" {
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"body": msg})
		return
	}
	q := a.St.Q()
	var err error
	if body == t.Default {
		_, err = q.DeleteSharedText(r.Context(), t.Key)
	} else {
		err = q.PutSharedText(r.Context(), t.Key, body, a.F.Now())
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.publishAgents(nil)
	changed := texts.Set{}
	if body != t.Default {
		changed[t.Key] = body
	}
	httpx.JSON(w, http.StatusOK, sharedText(t, changed))
}

// deleteText goes back to the built-in text; doing it twice is fine.
func (a *App) deleteText(w http.ResponseWriter, r *http.Request) {
	t, ok := textParam(w, r)
	if !ok {
		return
	}
	if _, err := a.St.Q().DeleteSharedText(r.Context(), t.Key); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.publishAgents(nil)
	w.WriteHeader(http.StatusNoContent)
}
