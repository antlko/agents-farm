package api

import (
	"net/http"
	"slices"
	"strings"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
)

// convertAgent is POST /api/agents/convert: the file of an agent from its form, or
// the form from its file, with every value and what the programs receive for a
// helper. It saves nothing and checks what saving checks.
func (a *App) convertAgent(w http.ResponseWriter, r *http.Request) {
	var req dto.AgentConvert
	if !httpx.Read(w, r, &req, 128<<10) {
		return
	}
	if (req.MD == nil) == (req.Input == nil) {
		httpx.Err(w, dto.ErrInvalid, "Send either the file or the form.", nil)
		return
	}
	ctx, q := r.Context(), a.St.Q()
	var scope *int64
	if req.ProjectID != 0 {
		if _, err := q.ProjectByID(ctx, req.ProjectID); err != nil {
			httpx.Err(w, dto.ErrInvalid, "Choose a project.", map[string]string{"project_id": "Choose a project."})
			return
		}
		scope = &req.ProjectID
	}
	rows, list, err := resolveAgents(ctx, q, scope)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := dto.AgentConverted{Errors: []agents.FileError{}, Notes: []string{}}
	name, in := req.Name, dto.AgentInput{}
	if req.MD != nil {
		out.MD = *req.MD
		var have *agents.Agent
		if x, ok := agents.Find(list, req.Name); ok {
			have = &x
		}
		parsed, notes, errs := agents.ParseFor(*req.MD, have)
		out.Notes = append(out.Notes, notes...)
		out.Errors = append(out.Errors, errs...)
		name, in = parsed.Name, inputOf(parsed)
		if parsed.Receives == nil {
			in.Receives = nil
		}
	} else {
		in = *req.Input
	}
	var e agentEdit
	if len(out.Errors) == 0 {
		var f fieldErrs
		e, f = agentFields(rows, scope, name, in)
		if !agents.IsBuiltin(name) && !agents.ValidName(name) {
			f["name"] = agentNameHelp
		} else if _, ok := agents.Find(list, name); ok && req.Name != name {
			f["name"] = "There is already an agent named " + name + ". Choose another name."
		}
		fields := make([]string, 0, len(f))
		for field := range f {
			fields = append(fields, field)
		}
		slices.Sort(fields)
		for _, field := range fields {
			fe := agents.FileError{Field: field, Message: f[field]}
			if field == "name" {
				fe.Line = nameLine(out.MD)
			}
			out.Errors = append(out.Errors, fe)
		}
	}
	if len(out.Errors) > 0 {
		httpx.JSON(w, http.StatusOK, out)
		return
	}
	full := inputOf(e.full)
	out.OK, out.Input, out.MD = true, &full, agents.Render(e.full)
	if e.full.Kind == agents.KindHelper {
		file, body := agents.ClaudeFile([]agents.Agent{e.full})
		out.Claude = &dto.AgentFile{Path: protocol.ContainerIn + "/" + file, Body: body, Notes: []string{}}
		file, body = agents.CodexFile(e.full)
		out.Codex = &dto.AgentFile{Path: protocol.ContainerHome + "/.codex/agents/" + file, Body: body, Notes: []string{}}
		if !agents.CodexHelpers {
			out.Codex.Notes = append(out.Codex.Notes, "Codex steps run without helpers. This is the file in Codex's format.")
		}
		if len(e.full.Tools) > 0 {
			out.Codex.Notes = append(out.Codex.Notes, "Codex has no tool list. This helper can use everything the step can.")
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// inputOf is the form of an agent.
func inputOf(a agents.Agent) dto.AgentInput {
	receives := append([]string{}, a.Receives...)
	return dto.AgentInput{Title: a.Title, Kind: a.Kind, StepType: a.StepType, Description: a.Description, Model: a.Model, Effort: a.Effort,
		CodexModel: a.CodexModel, CodexEffort: a.CodexEffort, Tools: append([]string{}, a.Tools...), Files: a.Files, Receives: &receives,
		Asks: a.Asks, Instructions: a.Instructions}
}

// nameLine is the line of the key `name` in the header of an agent file, 0 when it
// is not found there (or there is no file).
func nameLine(md string) int {
	for i, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(l, "name:") {
			return i + 1
		}
	}
	return 0
}
