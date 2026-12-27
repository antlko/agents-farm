package api

import (
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/actions"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/catalog"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// actionRoutes: project functions (round 2, spec 5.6): the list of a project's
// functions and the start of one. The functions themselves are the registry in
// the actions package; nothing here changes when one is added.
func (a *App) actionRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/projects/{id}/actions", a.listActions),
		{"POST /api/projects/{id}/actions/{action}", "session", a.session(func(w http.ResponseWriter, r *http.Request, u store.User, _ string) { a.startAction(w, r, u) })},
	}
}

func (a *App) listActions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	out := make([]dto.ProjectAction, 0, len(actions.All))
	for _, act := range actions.All {
		d := dto.ProjectAction{ID: act.ID, Title: act.Title, Description: act.Description, Button: act.Button}
		active, found, err := q.ActiveActionTask(ctx, p.ID, act.ID)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		if found {
			d.RunningTask = &dto.TaskRef{ID: active.ID, Title: active.Title}
		}
		last, found, err := q.LastActionTask(ctx, p.ID, act.ID)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		if found {
			d.LastTask = &dto.ActionTask{ID: last.ID, Title: last.Title, At: utc(last.UpdatedAt)}
		}
		out = append(out, d)
	}
	httpx.JSON(w, http.StatusOK, out)
}

var profileRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// profileHarness guesses the program of a profile from its name: workers name
// their profiles after the program ("claude", "codex"). Any other name gives "".
func profileHarness(profile string) string {
	switch profile {
	case protocol.HarnessClaude, protocol.HarnessCodex, protocol.HarnessOpenCode:
		return profile
	}
	return ""
}

func (a *App) startAction(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	act, found := actions.Find(r.PathValue("action"))
	if !found {
		httpx.Err(w, dto.ErrNotFound, "That project function does not exist.", nil)
		return
	}
	var in dto.ActionStart
	if !readOptional(w, r, &in, 64<<10) {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	f := fieldErrs{}
	if utf8.RuneCountInString(in.Notes) > dto.MaxActionNotes {
		f["notes"] = "Use at most 4000 characters."
	}
	repoID := in.RepositoryID
	if repoID == 0 {
		repos, err := q.ListRepositories(ctx, p.ID)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		if len(repos) == 1 {
			repoID = repos[0].ID
		} else {
			f["repository_id"] = "Choose a repository."
		}
	}
	profile := firstNonEmpty(strings.TrimSpace(in.Profile), protocol.HarnessClaude)
	harness := profileHarness(profile)
	model, effort := strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	if model == "" {
		var def string
		model, def = act.DefaultModel(harness)
		if effort == "" {
			effort = def
		}
	}
	if model != "" {
		if h := catalog.HarnessOf(model); h != "" && harness != "" && h != harness {
			f["model"] = "The model " + model + " does not run on the profile " + profile + "."
		}
	}
	if effort != "" && !catalog.ValidEffort(model, effort) {
		f["effort"] = "This model does not support that effort."
	}
	if !profileRe.MatchString(profile) {
		f["profile"] = "That is not a profile name. Use the name of a profile of a worker, for example claude."
	}
	if model != "" && !pipeline.ModelPattern.MatchString(model) {
		f["model"] = "That is not a model name."
	}
	spec := act.Spec(profile, model, effort)
	if f.send(w) {
		return
	}
	t, err := a.F.CreateTask(ctx, flow.NewTaskInput{
		ProjectID: p.ID, RepositoryID: repoID, CreatedBy: &u.ID, Title: act.Title, Description: act.Describe(in.Notes),
		PipelineName: act.Title, Spec: spec, Action: act.ID, WorkerID: in.WorkerID,
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	d, err := a.detail(ctx, q, t.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.refreshProject(p.ID)
	httpx.JSON(w, http.StatusCreated, d)
}
