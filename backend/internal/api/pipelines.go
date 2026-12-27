package api

import (
	"net/http"
	"sort"
	"strings"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

// pipelineDTO is a saved pipeline with its spec and warnings; list are the
// farm's agents.
func pipelineDTO(p store.Pipeline, list []agents.Agent) dto.Pipeline {
	spec, errs := pipeline.Parse(p.YAML)
	out := dto.Pipeline{ID: p.ID, Name: p.Name, YAML: p.YAML, Version: p.Version, Warnings: []pipeline.Warning{}, UpdatedAt: utc(p.UpdatedAt)}
	if len(errs) == 0 {
		out.Spec, out.Description = *spec, spec.Description
		out.Warnings = pipeline.Warnings(*spec, p.YAML, agents.FilesOf(list))
	} else {
		out.Spec = pipeline.Spec{Name: p.Name, Steps: []pipeline.Step{}}
	}
	return out
}

func (a *App) listPipelines(w http.ResponseWriter, r *http.Request) {
	ps, err := a.St.Q().ListPipelines(r.Context())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	_, list, err := resolveAgents(r.Context(), a.St.Q(), nil)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := make([]dto.Pipeline, len(ps))
	for i, p := range ps {
		out[i] = pipelineDTO(p, list)
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (a *App) getPipeline(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, err := a.St.Q().PipelineByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.sendPipeline(w, r, http.StatusOK, p)
}

// sendPipeline answers with a saved pipeline.
func (a *App) sendPipeline(w http.ResponseWriter, r *http.Request, status int, p store.Pipeline) {
	_, list, err := resolveAgents(r.Context(), a.St.Q(), nil)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, status, pipelineDTO(p, list))
}

// agentsExist answers with an error, and false, when the pipeline names an agent
// the farm does not have.
func (a *App) agentsExist(w http.ResponseWriter, r *http.Request, spec pipeline.Spec, yaml string) bool {
	_, list, err := resolveAgents(r.Context(), a.St.Q(), nil)
	if err != nil {
		httpx.FromError(w, err)
		return false
	}
	if errs := agentErrors(spec, yaml, list); len(errs) > 0 {
		yamlError(w, errs)
		return false
	}
	return true
}

func yamlError(w http.ResponseWriter, errs []pipeline.Error) {
	e := errs[0]
	msg := e.Message
	if e.Line > 0 {
		msg = "Line " + itoa(e.Line) + ": " + msg
	}
	httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"yaml": msg})
}

// parsePipeline reads a pipeline that somebody wants to save, or answers with what
// is wrong with it.
func parsePipeline(w http.ResponseWriter, yaml string) (*pipeline.Spec, bool) {
	_, errs := pipeline.Hidden(yaml)
	var spec *pipeline.Spec
	if len(errs) == 0 {
		spec, errs = pipeline.Parse(yaml)
	}
	if len(errs) > 0 {
		yamlError(w, errs)
		return nil, false
	}
	return spec, true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func (a *App) createPipeline(w http.ResponseWriter, r *http.Request) {
	var req dto.PipelineCreate
	if !httpx.Read(w, r, &req, 128<<10) {
		return
	}
	spec, ok := parsePipeline(w, req.YAML)
	if !ok {
		return
	}
	if !a.agentsExist(w, r, *spec, req.YAML) {
		return
	}
	p, err := a.St.Q().CreatePipeline(r.Context(), strings.TrimSpace(spec.Name), req.YAML, a.F.Now())
	if err == store.ErrDuplicate {
		httpx.Err(w, dto.ErrInvalid, "A pipeline named "+spec.Name+" already exists. Change the name in the YAML.", map[string]string{"yaml": "A pipeline with this name already exists."})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventPipeline, dto.HintPipeline{ID: p.ID})
	a.sendPipeline(w, r, http.StatusCreated, p)
}

func (a *App) updatePipeline(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.PipelineUpdate
	if !httpx.Read(w, r, &req, 128<<10) {
		return
	}
	spec, ok := parsePipeline(w, req.YAML)
	if !ok {
		return
	}
	q := a.St.Q()
	if _, err := q.PipelineByID(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	}
	if !a.agentsExist(w, r, *spec, req.YAML) {
		return
	}
	p, ok, err := q.UpdatePipeline(r.Context(), id, req.Version, strings.TrimSpace(spec.Name), req.YAML, a.F.Now())
	if err == store.ErrDuplicate {
		httpx.Err(w, dto.ErrInvalid, "A pipeline named "+spec.Name+" already exists. Change the name in the YAML.", map[string]string{"yaml": "A pipeline with this name already exists."})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !ok {
		httpx.Err(w, dto.ErrVersionConflict, "Someone else changed this pipeline. Reload it and apply your edit again.", nil)
		return
	}
	a.Hub.Publish(dto.EventPipeline, dto.HintPipeline{ID: p.ID})
	a.sendPipeline(w, r, http.StatusOK, p)
}

func (a *App) deletePipeline(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := a.St.Q()
	if _, err := q.PipelineByID(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	}
	if used, err := q.PipelineIsDefault(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	} else if used {
		httpx.Err(w, dto.ErrDefaultPipeline, "A project uses this pipeline as its default. Choose another default in the project settings first.", nil)
		return
	}
	if err := q.DeletePipeline(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventPipeline, dto.HintPipeline{ID: id})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) validatePipeline(w http.ResponseWriter, r *http.Request) {
	var req dto.ValidateRequest
	if !httpx.Read(w, r, &req, 128<<10) {
		return
	}
	spec, errs := pipeline.Read(req.YAML)
	errs, warnings, err := a.checkText(r, spec, req.YAML, errs)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, dto.ValidateResponse{OK: len(errs) == 0, Errors: errs, Spec: spec, Ranges: rangesOf(req.YAML), Warnings: warnings})
}

// checkText adds hidden characters and the names the farm does not have to the
// errors of a text and finds its warnings. spec nil = the text cannot be read. The
// lists are never nil.
func (a *App) checkText(r *http.Request, spec *pipeline.Spec, yaml string, errs []pipeline.Error) ([]pipeline.Error, []pipeline.Warning, error) {
	_, hidden := pipeline.Hidden(yaml)
	errs = append(append([]pipeline.Error{}, hidden...), errs...)
	if spec == nil {
		sort.SliceStable(errs, func(i, j int) bool { return errs[i].Line < errs[j].Line })
		return errs, []pipeline.Warning{}, nil
	}
	_, list, err := resolveAgents(r.Context(), a.St.Q(), nil)
	if err != nil {
		return nil, nil, err
	}
	all := append(errs, agentErrors(*spec, yaml, list)...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Line < all[j].Line })
	return all, pipeline.Warnings(*spec, yaml, agents.FilesOf(list)), nil
}

// rangesOf is pipeline.Ranges, never null in JSON.
func rangesOf(src string) []pipeline.StepRange {
	r := pipeline.Ranges(src)
	if r == nil {
		return []pipeline.StepRange{}
	}
	return r
}

// editPipeline is POST /api/pipelines/edit: the YAML changed so that it means the
// wanted spec, with only the difference touched. The spec is written also when it
// breaks a rule: the answer is then ok:false with the new text and its errors. A
// YAML that cannot be read is ok:false with spec null and the text as sent; one
// that cannot be changed from the form is 422 cannot_edit.
func (a *App) editPipeline(w http.ResponseWriter, r *http.Request) {
	var req dto.EditRequest
	if !httpx.Read(w, r, &req, 256<<10) {
		return
	}
	out, spec, errs := pipeline.ApplySpec(req.YAML, req.Spec)
	if pipeline.IsCannotEdit(errs) {
		httpx.Err(w, dto.ErrCannotEdit, pipeline.CannotEditMessage, nil)
		return
	}
	errs, warnings, err := a.checkText(r, spec, out, errs)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, dto.EditResponse{OK: len(errs) == 0, YAML: out, Errors: errs, Spec: spec, Ranges: rangesOf(out), Warnings: warnings})
}
