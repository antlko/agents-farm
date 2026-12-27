package api

import (
	"net/http"
	"slices"
	"strings"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/prompt"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// promptRoutes: the prompt preview (round 2, spec 5.7 and amendment 33).
func (a *App) promptRoutes() []Route {
	return []Route{a.sessionRoute("POST /api/prompts/preview", a.previewPrompt)}
}

// previewHarness says which program a step surely runs on: the preview has no
// worker to ask, so only a profile or a model that names Codex counts.
func previewHarness(st pipeline.Step) string {
	if st.Profile == protocol.HarnessCodex || strings.HasPrefix(st.Model, "gpt-") {
		return protocol.HarnessCodex
	}
	return protocol.HarnessClaude
}

// previewPrompt answers with the prompt the agent of a step would get, part by
// part, built by the function the claim uses (prompt.Parts). What only a real
// task has (the task text, plan, notes, diff) is a placeholder line.
func (a *App) previewPrompt(w http.ResponseWriter, r *http.Request) {
	var req dto.PromptPreviewRequest
	if !httpx.Read(w, r, &req, 256<<10) {
		return
	}
	spec := req.Pipeline.Normalize()
	i := spec.Index(req.StepID)
	if i < 0 {
		httpx.Err(w, dto.ErrInvalid, "The pipeline has no step "+req.StepID+".", map[string]string{"step_id": "Choose a step of the pipeline."})
		return
	}
	st := spec.Steps[i]
	if !st.RunsAgent() {
		httpx.Err(w, dto.ErrInvalid, "This step does not start an agent, so it has no prompt.", map[string]string{"step_id": "This step has no prompt."})
		return
	}
	ctx, q := r.Context(), a.St.Q()
	var proj store.Project
	var scope *int64
	if req.ProjectID != 0 {
		var err error
		if proj, err = q.ProjectByID(ctx, req.ProjectID); err != nil {
			httpx.Err(w, dto.ErrInvalid, "Choose a project.", map[string]string{"project_id": "Choose a project."})
			return
		}
		scope = &proj.ID
	}
	rows, list, err := resolveAgents(ctx, q, scope)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if req.Draft != nil {
		list = withDraft(rows, list, scope, st, *req.Draft)
	}
	comp, ok := agents.ForStep(list, st)
	if !ok {
		msg := "The component of this step does not exist or works differently."
		if errs := flow.AgentProblems(pipeline.Spec{Steps: []pipeline.Step{st}}, list, flow.ScopeFarm); len(errs) > 0 {
			msg = errs[0].Message
		}
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"step_id": msg})
		return
	}
	in := prompt.PreviewInput(proj, spec, i, list, req.Draft != nil)
	if in.Texts, err = q.SharedTexts(ctx); err != nil {
		httpx.FromError(w, err)
		return
	}
	if scope != nil {
		skills, err := q.ListSkills(ctx, proj.ID)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		harness, total := previewHarness(st), 0
		for _, n := range st.Skills {
			if i := slices.IndexFunc(skills, func(s store.ProjectSkill) bool { return s.Name == n }); i >= 0 {
				total += len(skills[i].Body)
			}
		}
		for _, s := range skills {
			if slices.Contains(st.Skills, s.Name) || !dispatch.OfferedTo(s, harness) || total+len(s.Body) > dispatch.MaxOfferedSkillBytes {
				continue
			}
			total += len(s.Body)
			in.Offered = append(in.Offered, prompt.OfferedSkill{Name: s.Name, Description: s.Description})
		}
	}
	if scope != nil {
		// own services in full, a worker's by name: the preview has no worker
		svcs, err := dispatch.LoadServices(ctx, q)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		in.Services = svcs.Preview(proj.ID, st, "")
	}
	out := dto.PromptPreview{Parts: []dto.PromptPart{}}
	out.Model, out.Effort = dispatch.StepModel(comp, st, previewHarness(st))
	for _, p := range prompt.Parts(in) {
		out.Parts = append(out.Parts, dto.PromptPart{Source: p.Source, Title: p.Title, Text: p.Text, Link: p.Link,
			Fixed: p.Link == "" && p.Source == dto.PromptSourceFarm})
		out.Bytes += len(p.Text)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// withDraft puts the component of an open editor, not saved yet, into a resolved
// list: a value the draft leaves out comes from the level below.
func withDraft(rows []store.AgentRow, list []agents.Agent, scope *int64, st pipeline.Step, in dto.AgentInput) []agents.Agent {
	d := agents.Agent{Name: agents.ComponentName(st), Kind: agents.KindComponent, StepType: st.Type, Title: strings.TrimSpace(in.Title),
		Description: strings.TrimSpace(in.Description), Model: strings.TrimSpace(in.Model), Effort: strings.TrimSpace(in.Effort),
		CodexModel: strings.TrimSpace(in.CodexModel), CodexEffort: strings.TrimSpace(in.CodexEffort), Files: strings.TrimSpace(in.Files),
		Asks: strings.TrimSpace(in.Asks), Instructions: strings.TrimSpace(in.Instructions)}
	if in.Receives != nil {
		d.Receives = append([]string{}, *in.Receives...)
	}
	d = agents.Complete(d, agents.Below(rows, scope != nil, d.Name, d.Kind))
	d.Source = agents.SourceFarm
	if scope != nil {
		d.Source = agents.SourceProject
	}
	out := slices.DeleteFunc(slices.Clone(list), func(a agents.Agent) bool { return a.Name == d.Name })
	return append(out, d)
}
