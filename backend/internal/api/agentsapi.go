package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

// agentRoutes: components and helpers: the farm's
// list at /api/agents and each project's at /api/projects/{id}/agents.
func (a *App) agentRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/agents", a.listAgents),
		a.sessionRoute("PUT /api/agents/{name}", a.putAgent),
		a.sessionRoute("DELETE /api/agents/{name}", a.deleteAgent),
		a.sessionRoute("POST /api/agents/convert", a.convertAgent),
		a.sessionRoute("GET /api/projects/{id}/agents", a.listAgents),
		a.sessionRoute("PUT /api/projects/{id}/agents/{name}", a.putAgent),
		a.sessionRoute("DELETE /api/projects/{id}/agents/{name}", a.deleteAgent),
		a.sessionRoute("PUT /api/projects/{id}/agents/{name}/enabled", a.enableAgent),
	}
}

// agentScope reads the project id of the path: nil is the farm. A project must
// exist and not be archived.
func (a *App) agentScope(w http.ResponseWriter, r *http.Request) (*int64, bool) {
	if r.PathValue("id") == "" {
		return nil, true
	}
	id, ok := pathID(w, r, "id")
	if !ok {
		return nil, false
	}
	if _, err := a.St.Q().ProjectByID(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return nil, false
	}
	return &id, true
}

func (a *App) publishAgents(scope *int64) {
	if scope == nil {
		a.Hub.Publish(dto.EventPipeline, dto.HintPipeline{})
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: *scope})
}

// agentUsage maps an agent's name to the saved pipelines that use it: as the
// component of a step (named, or the built-in one of its type) or as a helper.
func agentUsage(ctx context.Context, q store.Q) (map[string][]string, error) {
	ps, err := q.ListPipelines(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, p := range ps {
		spec, errs := pipeline.Parse(p.YAML)
		if len(errs) > 0 {
			continue
		}
		seen := map[string]bool{"": true}
		for _, st := range spec.Steps {
			for _, n := range append([]string{agents.ComponentName(st)}, st.Subagents...) {
				if !seen[n] {
					seen[n] = true
					out[n] = append(out[n], p.Name)
				}
			}
		}
	}
	for _, v := range out {
		sort.Strings(v)
	}
	return out, nil
}

// resolveAgents loads the rows of the farm (nil) or of a project with its
// switches and resolves them.
func resolveAgents(ctx context.Context, q store.Q, scope *int64) ([]store.AgentRow, []agents.Agent, error) {
	rows, err := q.AgentRows(ctx, scope)
	if err != nil {
		return nil, nil, err
	}
	var off []string
	if scope != nil {
		if off, err = q.AgentsOff(ctx, *scope); err != nil {
			return nil, nil, err
		}
	}
	return rows, agents.Resolve(rows, off), nil
}

// agentDTOs resolves the agents of the farm (nil) or of a project and adds what
// only the server knows: the pipelines that use an agent, the task an added one
// came from and, for the farm's list, the projects that changed it.
func (a *App) agentDTOs(ctx context.Context, q store.Q, scope *int64) ([]dto.Agent, error) {
	_, list, err := resolveAgents(ctx, q, scope)
	if err != nil {
		return nil, err
	}
	usage, err := agentUsage(ctx, q)
	if err != nil {
		return nil, err
	}
	changedIn := map[string][]string{}
	if scope == nil {
		if changedIn, err = q.AgentProjects(ctx); err != nil {
			return nil, err
		}
	}
	var taskIDs []int64
	for _, ag := range list {
		if ag.SourceTaskID != nil {
			taskIDs = append(taskIDs, *ag.SourceTaskID)
		}
	}
	titles, err := q.TaskTitles(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	out := make([]dto.Agent, 0, len(list))
	for _, ag := range list {
		d := dto.Agent{Name: ag.Name, Title: ag.Title, Kind: ag.Kind, StepType: ag.StepType, Description: ag.Description,
			Model: ag.Model, Effort: ag.Effort, CodexModel: ag.CodexModel, CodexEffort: ag.CodexEffort, Tools: append([]string{}, ag.Tools...),
			Files: ag.Files, Receives: append([]string{}, ag.Receives...), Asks: ag.Asks, Instructions: ag.Instructions, MD: agents.Render(ag),
			Source: ag.Source, Replaces: ag.Replaces, Changed: append([]string{}, ag.Changed...), Enabled: !ag.Off, SourcePath: ag.SourcePath,
			UsedBy: append([]string{}, usage[ag.Name]...), ChangedIn: append([]string{}, changedIn[ag.Name]...), UpdatedAt: utcp(ag.UpdatedAt)}
		if ag.SourceTaskID != nil {
			if t, ok := titles[*ag.SourceTaskID]; ok {
				d.SourceTask = &dto.TaskRef{ID: *ag.SourceTaskID, Title: t}
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func (a *App) listAgents(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.agentScope(w, r)
	if !ok {
		return
	}
	out, err := a.agentDTOs(r.Context(), a.St.Q(), scope)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// agentNameHelp is the message for a name that cannot be used.
const agentNameHelp = "Use a name of lowercase letters, digits and dashes, starting with a letter, like reviewer-db. The names planner, coder, reviewer, tester and analyst belong to the built-in components."

// agentName reads and checks the name of the path: a built-in agent or a valid
// name for an added one.
func agentName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("name")
	if agents.IsBuiltin(name) || agents.ValidName(name) {
		return name, true
	}
	httpx.Err(w, dto.ErrInvalid, agentNameHelp, map[string]string{"name": agentNameHelp})
	return "", false
}

// agentEdit is a checked AgentInput.
type agentEdit struct {
	row     store.AgentRow // what differs from the level below, without project, source and times
	full    agents.Agent   // the agent with every value, as it will be used
	differs bool           // false: row holds nothing, so there is no version to keep
}

// agentFields checks an AgentInput the way every edit form does. rows are the rows
// of the scope (store.AgentRows).
func agentFields(rows []store.AgentRow, scope *int64, name string, in dto.AgentInput) (agentEdit, fieldErrs) {
	f := fieldErrs{}
	text := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	ag := agents.Agent{Name: name, Title: text(in.Title), Kind: strings.TrimSpace(in.Kind), StepType: strings.TrimSpace(in.StepType),
		Description: text(in.Description), Model: strings.TrimSpace(in.Model), Effort: strings.TrimSpace(in.Effort),
		CodexModel: strings.TrimSpace(in.CodexModel), CodexEffort: strings.TrimSpace(in.CodexEffort), Tools: in.Tools, Files: strings.TrimSpace(in.Files),
		Asks: strings.TrimSpace(in.Asks), Instructions: text(in.Instructions)}
	if in.Receives != nil {
		ag.Receives = append([]string{}, *in.Receives...)
	}
	if ag.Kind != "" && ag.Kind != agents.KindComponent && ag.Kind != agents.KindHelper {
		f["kind"] = "Choose component or helper."
		return agentEdit{}, f
	}
	if have, ok := agents.Find(agents.Resolve(rows, nil), name); ok {
		// what an agent is and works as is fixed once it exists
		if (ag.Kind != "" && ag.Kind != have.Kind) || (ag.StepType != "" && ag.StepType != have.StepType) {
			f["step_type"] = "Use Copy to make a component that works differently."
			return agentEdit{}, f
		}
		ag.Kind, ag.StepType = have.Kind, have.StepType
	} else {
		if ag.Kind == "" {
			ag.Kind = agents.KindHelper
		}
		if ag.Kind == agents.KindComponent && scope != nil {
			f["name"] = "Add components on the Agents page. A project can change them or switch them off."
			return agentEdit{}, f
		}
	}
	if ag.Kind == agents.KindComponent {
		ag.Tools = nil
	} else {
		ag.StepType = ""
	}
	below := agents.Below(rows, scope != nil, name, ag.Kind)
	for _, p := range agents.Problems(ag) {
		f[p.Field] = p.Message
	}
	full := agents.Complete(ag, below)
	if full.Description == "" {
		f["description"] = "Say in one sentence what this component does."
		if full.Kind == agents.KindHelper {
			f["description"] = "Say in one sentence when to call this helper."
		}
	}
	if full.Instructions == "" {
		f["instructions"] = "Write the instructions."
	}
	for field, s := range map[string]string{"title": ag.Title, "description": ag.Description, "instructions": ag.Instructions} {
		if !utf8.ValidString(s) {
			f[field] = "Use plain text."
		}
	}
	return agentEdit{row: agents.Row(ag, below), full: full, differs: below == nil || len(agents.Differences(full, *below)) > 0}, f
}

// addedCount counts the rows of a scope that are added agents (not a built-in one
// that was changed).
func addedCount(rows []store.AgentRow, scope *int64) int {
	n := 0
	for _, r := range rows {
		if (r.ProjectID == nil) != (scope == nil) || (scope != nil && *r.ProjectID != *scope) {
			continue
		}
		if !agents.IsBuiltin(r.Name) {
			n++
		}
	}
	return n
}

func (a *App) putAgent(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.agentScope(w, r)
	if !ok {
		return
	}
	name, ok := agentName(w, r)
	if !ok {
		return
	}
	var in dto.AgentInput
	if !httpx.Read(w, r, &in, 64<<10) {
		return
	}
	ctx := r.Context()
	var fields fieldErrs
	err := a.St.Tx(ctx, func(q store.Q) error {
		rows, list, err := resolveAgents(ctx, q, scope)
		if err != nil {
			return err
		}
		e, f := agentFields(rows, scope, name, in)
		if len(f) > 0 {
			fields = f
			return nil
		}
		old, err := q.AgentByName(ctx, scope, name)
		switch {
		case err == nil:
			// an edit in the farm makes an imported helper the farm's own (amendment 12);
			// saving it unchanged does not
			e.row.SourceTaskID = old.SourceTaskID
			if was, ok := agents.Find(list, name); ok && old.SourcePath != "" && len(agents.Differences(was, e.full)) == 0 {
				e.row.SourcePath, e.differs = old.SourcePath, true
			}
		case errors.Is(err, store.ErrNotFound):
			if !agents.IsBuiltin(name) && addedCount(rows, scope) >= agents.MaxAddedPerScope {
				return &limitError{"You can add at most 50 helpers and components here. Delete one first."}
			}
		default:
			return err
		}
		if !e.differs {
			_, err = q.DeleteAgent(ctx, scope, name)
			return err
		}
		e.row.ProjectID = scope
		_, err = q.UpsertAgent(ctx, e.row, a.F.Now())
		return err
	})
	if fields.send(w) {
		return
	}
	var le *limitError
	if errors.As(err, &le) {
		httpx.Err(w, dto.ErrInvalid, le.msg, map[string]string{"name": le.msg})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.publishAgents(scope)
	a.sendAgent(w, r, scope, name)
}

// sendAgent answers with one agent of the scope.
func (a *App) sendAgent(w http.ResponseWriter, r *http.Request, scope *int64, name string) {
	list, err := a.agentDTOs(r.Context(), a.St.Q(), scope)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	for _, d := range list {
		if d.Name == name {
			httpx.JSON(w, http.StatusOK, d)
			return
		}
	}
	httpx.Err(w, dto.ErrNotFound, "That agent does not exist.", nil)
}

// enableAgent switches an agent on or off in one project. A task that already
// exists keeps its components; a helper that is off is left out from the next step.
func (a *App) enableAgent(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.agentScope(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	var in dto.AgentEnabled
	if !httpx.Read(w, r, &in, 4<<10) {
		return
	}
	ctx := r.Context()
	err := a.St.Tx(ctx, func(q store.Q) error {
		_, list, err := resolveAgents(ctx, q, scope)
		if err != nil {
			return err
		}
		if _, ok := agents.Find(list, name); !ok {
			return store.ErrNotFound
		}
		return q.SetAgentOff(ctx, *scope, name, !in.Enabled)
	})
	if errors.Is(err, store.ErrNotFound) {
		httpx.Err(w, dto.ErrNotFound, "That agent does not exist.", nil)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.publishAgents(scope)
	a.sendAgent(w, r, scope, name)
}

type limitError struct{ msg string }

func (e *limitError) Error() string { return e.msg }

func (a *App) deleteAgent(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.agentScope(w, r)
	if !ok {
		return
	}
	name, ok := agentName(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := a.St.Tx(ctx, func(q store.Q) error {
		row, err := q.AgentByName(ctx, scope, name)
		if err != nil {
			return err
		}
		if scope != nil {
			_, err := q.DeleteAgent(ctx, scope, name)
			return err
		}
		rows, err := q.AgentRows(ctx, nil)
		if err != nil {
			return err
		}
		if agents.Below(rows, false, name, row.Kind) != nil {
			_, err := q.DeleteAgent(ctx, nil, name) // a reset: the projects keep their versions
			return err
		}
		// an agent the farm added disappears, with its versions in the projects: a
		// saved pipeline must not name it
		usage, err := agentUsage(ctx, q)
		if err != nil {
			return err
		}
		if names := usage[name]; len(names) > 0 {
			return &inUseError{row.Kind, name, names}
		}
		_, err = q.DeleteFarmAgent(ctx, name)
		return err
	})
	var iu *inUseError
	switch {
	case errors.As(err, &iu):
		httpx.Err(w, dto.ErrInUse, "The "+iu.kind+" "+iu.name+" is used by "+pipelineNames(iu.pipelines)+". Remove it from the steps first.", nil)
		return
	case errors.Is(err, store.ErrNotFound):
		httpx.Err(w, dto.ErrNotFound, "There is nothing to reset or delete: "+name+" has no changes here.", nil)
		return
	case err != nil:
		httpx.FromError(w, err)
		return
	}
	a.publishAgents(scope)
	w.WriteHeader(http.StatusNoContent)
}

type inUseError struct {
	kind      string
	name      string
	pipelines []string
}

func (e *inUseError) Error() string { return e.name + " is in use" }

func pipelineNames(names []string) string {
	if len(names) == 1 {
		return "the pipeline " + names[0]
	}
	return "the pipelines " + strings.Join(names, ", ")
}

// agentErrors checks the component and helper names of a pipeline text against
// the farm's agents: a saved pipeline may not name an agent that exists in one
// project only. The errors have the lines of the text.
func agentErrors(spec pipeline.Spec, src string, list []agents.Agent) []pipeline.Error {
	return pipeline.Locate(src, flow.AgentProblems(spec, list, flow.ScopeFarm))
}
