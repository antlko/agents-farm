package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/httpx"
	"agent-farm/internal/store"
)

var skillNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// skillRoutes: /api/projects/{id}/skills/{name} routes (S2, spec 5.13).
func (a *App) skillRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/projects/{id}/skills/{name}", a.getSkill),
		a.sessionRoute("PUT /api/projects/{id}/skills/{name}", a.putSkill),
		a.sessionRoute("DELETE /api/projects/{id}/skills/{name}", a.deleteSkill),
	}
}

// skillDescription takes the description: line of the YAML front matter,
// otherwise the first non-empty text line, cut to dto.SkillDescriptionMax.
func skillDescription(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	start := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if t == "---" {
				start = i + 1
				break
			}
			if v, ok := strings.CutPrefix(t, "description:"); ok {
				v = strings.Trim(strings.TrimSpace(v), `"'`)
				if v != "" {
					return cutRunes(v, dto.SkillDescriptionMax)
				}
			}
		}
	}
	for _, l := range lines[start:] {
		if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#")); t != "" && t != "---" {
			return cutRunes(t, dto.SkillDescriptionMax)
		}
	}
	return ""
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func (a *App) skillTarget(w http.ResponseWriter, r *http.Request) (pid int64, name string, ok bool) {
	pid, ok = pathID(w, r, "id")
	if !ok {
		return
	}
	if _, err := a.St.Q().ProjectByID(r.Context(), pid); err != nil {
		httpx.FromError(w, err)
		return 0, "", false
	}
	name = r.PathValue("name")
	if !skillNameRe.MatchString(name) {
		httpx.Err(w, dto.ErrInvalid, "Use a skill name of lowercase letters, digits and dashes, starting with a letter, like style-guide.", map[string]string{"name": "Use a name like style-guide."})
		return 0, "", false
	}
	return pid, name, true
}

func (a *App) skillDTO(ctx context.Context, q store.Q, s store.ProjectSkill) (dto.Skill, error) {
	out := dto.Skill{Name: s.Name, Description: s.Description, Body: s.Body, UpdatedAt: utc(s.UpdatedAt),
		Offer: s.Offer, SourcePath: s.SourcePath}
	if s.SourceTaskID != nil {
		titles, err := q.TaskTitles(ctx, []int64{*s.SourceTaskID})
		if err != nil {
			return out, err
		}
		out.SourceTask = taskRefOf(s.SourceTaskID, titles)
	}
	return out, nil
}

func (a *App) getSkill(w http.ResponseWriter, r *http.Request) {
	pid, name, ok := a.skillTarget(w, r)
	if !ok {
		return
	}
	q := a.St.Q()
	s, err := q.SkillByName(r.Context(), pid, name)
	if errors.Is(err, store.ErrNotFound) {
		httpx.Err(w, dto.ErrNotFound, "That skill does not exist in this project.", nil)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	d, err := a.skillDTO(r.Context(), q, s)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (a *App) putSkill(w http.ResponseWriter, r *http.Request) {
	pid, name, ok := a.skillTarget(w, r)
	if !ok {
		return
	}
	var req dto.SkillInput
	if !httpx.Read(w, r, &req, dto.MaxSkillBytes+4096) {
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		httpx.Err(w, dto.ErrInvalid, "The skill text is empty.", map[string]string{"body": "Write or paste the skill text."})
		return
	}
	if len(req.Body) > dto.MaxSkillBytes {
		httpx.Err(w, dto.ErrInvalid, "The skill is too long (at most 64 KB).", map[string]string{"body": "At most 64 KB."})
		return
	}
	if !utf8.ValidString(req.Body) || strings.ContainsRune(req.Body, 0) {
		httpx.Err(w, dto.ErrInvalid, "The skill must be plain text.", map[string]string{"body": "Use plain text."})
		return
	}
	ctx, q := r.Context(), a.St.Q()
	old, err := q.SkillByName(ctx, pid, name)
	exists := err == nil
	if errors.Is(err, store.ErrNotFound) {
		n, err := q.CountSkills(ctx, pid)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		if n >= dto.MaxSkillsPerProject {
			httpx.Err(w, dto.ErrInvalid, "A project can have at most 50 skills. Delete one first.", map[string]string{"name": "Too many skills."})
			return
		}
	} else if err != nil {
		httpx.FromError(w, err)
		return
	}
	// offer: omitted keeps the stored value; a new skill is offered (round 2)
	offer := req.Offer
	if offer == nil && !exists {
		yes := true
		offer = &yes
	}
	wr := store.SkillWrite{ProjectID: pid, Name: name, Description: skillDescription(req.Body), Body: req.Body, Offer: offer}
	if exists && old.SourcePath != "" && old.Body != req.Body {
		// an edit in the farm makes an imported skill the farm's own (amendment 12)
		none := ""
		wr.SourcePath = &none
		if wr.Offer == nil {
			// it was found in the repository by the agents that read that folder; as the
			// farm's own copy it must be offered, or no step of the other program sees it
			yes := true
			wr.Offer = &yes
		}
	}
	s, err := q.SaveSkill(ctx, wr, a.F.Now())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: pid})
	d, err := a.skillDTO(ctx, q, s)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (a *App) deleteSkill(w http.ResponseWriter, r *http.Request) {
	pid, name, ok := a.skillTarget(w, r)
	if !ok {
		return
	}
	found, err := a.St.Q().DeleteSkill(r.Context(), pid, name)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !found {
		httpx.Err(w, dto.ErrNotFound, "That skill does not exist in this project.", nil)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: pid})
	w.WriteHeader(http.StatusNoContent)
}
