package flow

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

// StepProblem is something about a pipeline that stops a task from being
// created in a project. StepID is the pipeline step it belongs to and Field the
// YAML key to change.
type StepProblem struct {
	StepID string
	Field  string
	Text   string
}

// Scopes of AgentProblems.
const (
	ScopeFarm    = ""        // a saved pipeline: only the farm's agents count
	ScopeProject = "project" // a task: the project's agents and its switches count
)

// AgentProblems checks the component and helper names of a spec against a
// resolved list of agents. The parser cannot do it, because it needs the
// database. Names the parser refuses anyway are left out. The errors have no
// line; see pipeline.Locate.
func AgentProblems(spec pipeline.Spec, list []agents.Agent, scope string) []pipeline.Error {
	out := []pipeline.Error{}
	for _, st := range spec.Normalize().Steps {
		if !st.RunsAgent() {
			continue
		}
		add := func(field, format string, a ...any) {
			out = append(out, pipeline.Error{Step: st.ID, Field: field, Message: fmt.Sprintf(format, a...)})
		}
		if name := agents.ComponentName(st); agents.NamePattern.MatchString(name) {
			a, ok := agents.Find(list, name)
			switch {
			case !ok:
				add("component", "The component %s does not exist. Add it on the Agents page or choose another one for the step %s.", name, st.Name)
			case a.Kind != agents.KindComponent:
				add("component", "%s is a helper, not a component. Choose a component for the step %s.", name, st.Name)
			case a.StepType != st.Type:
				add("component", "The component %s works as %s, so the step %s must have type: %s.", name, worksAs(a.StepType), st.Name, a.StepType)
			case a.Off && scope == ScopeProject:
				add("component", "%s is switched off in this project. Switch it on (project, Agents) or choose another component for the step %s.", a.Title, st.Name)
			}
		}
		for _, n := range st.Subagents {
			if a, ok := agents.Find(list, n); (ok && a.Kind == agents.KindHelper) || !agents.NamePattern.MatchString(n) {
				continue
			}
			if scope == ScopeProject {
				add("subagents", "The helper %s does not exist in this project. Add it on the Agents tab or remove it from the step %s.", n, st.Name)
			} else {
				add("subagents", "The helper %s does not exist. Add it on the Agents page or remove it from the step %s.", n, st.Name)
			}
		}
	}
	return out
}

// worksAs is a step type with its article: "a reviewer", "an agent".
func worksAs(stepType string) string {
	if stepType == pipeline.TypeAgent {
		return "an " + stepType
	}
	return "a " + stepType
}

// CheckSpec checks a validated pipeline against a project (spec 5.7) and
// returns the pipeline to store. A check step with neither a script nor a prompt
// gets the project's legacy test command as its script (round 2, amendment 4);
// it is a problem only when all three are empty. Missing secrets,
// setup secrets, skills, components and helpers are problems that name what is missing. The
// same function serves task creation and the preview, so they cannot disagree.
func CheckSpec(ctx context.Context, q store.Q, proj store.Project, spec pipeline.Spec) (pipeline.Spec, []StepProblem, error) {
	spec = spec.Normalize()
	var problems []StepProblem
	var secretNames, skillNames []string
	firstSetup := ""
	for i := range spec.Steps {
		st := &spec.Steps[i]
		if st.Type == pipeline.TypeCheck && strings.TrimSpace(st.Run) == "" && strings.TrimSpace(st.Prompt) == "" {
			if legacy := strings.TrimSpace(proj.TestCommand); legacy != "" {
				st.Run = legacy
			} else {
				problems = append(problems, StepProblem{st.ID, "run", fmt.Sprintf("The step %s needs a script or a prompt.", st.Name)})
			}
		}
		secretNames = append(secretNames, st.Secrets...)
		skillNames = append(skillNames, st.Skills...)
	}
	rows, err := q.AgentRows(ctx, &proj.ID)
	if err != nil {
		return spec, nil, err
	}
	off, err := q.AgentsOff(ctx, proj.ID)
	if err != nil {
		return spec, nil, err
	}
	list := agents.Resolve(rows, off)
	for _, e := range AgentProblems(spec, list, ScopeProject) {
		problems = append(problems, StepProblem{e.Step, e.Field, e.Message})
	}
	more, err := workerProblems(ctx, q, proj, spec)
	if err != nil {
		return spec, nil, err
	}
	problems = append(problems, more...)
	files := agents.FilesOf(list)
	for _, st := range spec.Steps {
		if RunsSetup(st.Type, files(st)) {
			firstSetup = st.ID
			break
		}
	}
	setup := proj.SetupSecrets
	if firstSetup == "" {
		setup = nil
	}
	all := append(append([]string{}, secretNames...), setup...)
	if len(all) > 0 {
		have, err := q.SecretsByNames(ctx, proj.ID, all)
		if err != nil {
			return spec, nil, err
		}
		set := map[string]bool{}
		for _, s := range have {
			set[s.Name] = true
		}
		for _, st := range spec.Steps {
			for _, n := range st.Secrets {
				if !set[n] {
					problems = append(problems, StepProblem{st.ID, "secrets", fmt.Sprintf("The secret %s is not set in this project. Add it in the project settings.", n)})
				}
			}
		}
		for _, n := range setup {
			if !set[n] {
				problems = append(problems, StepProblem{firstSetup, "secrets", fmt.Sprintf("The setup script secret %s is not set in this project. Add it in the project settings.", n)})
			}
		}
	}
	if len(skillNames) > 0 {
		have, err := q.SkillsByNames(ctx, proj.ID, skillNames)
		if err != nil {
			return spec, nil, err
		}
		set := map[string]bool{}
		for _, s := range have {
			set[s.Name] = true
		}
		for _, st := range spec.Steps {
			for _, n := range st.Skills {
				if !set[n] {
					problems = append(problems, StepProblem{st.ID, "skills", fmt.Sprintf("The skill %s does not exist in this project. Add it in the project settings or remove it from the step %s.", n, st.Name)})
				}
			}
		}
	}
	return spec, problems, nil
}

// workerProblems checks the names a step pins against the database: its worker
// (it must exist and the project must use it), its model machine and the model
// (it must be in the machine's list).
func workerProblems(ctx context.Context, q store.Q, proj store.Project, spec pipeline.Spec) ([]StepProblem, error) {
	var out []StepProblem
	var workers []store.Worker
	var allowed []int64
	var machines []store.LLMNode
	loaded := false
	for _, st := range spec.Steps {
		if st.Worker == "" && st.Machine == "" {
			continue
		}
		if !loaded {
			var err error
			if workers, err = q.ListWorkers(ctx); err != nil {
				return nil, err
			}
			if allowed, err = q.ProjectWorkerIDs(ctx, proj.ID); err != nil {
				return nil, err
			}
			if machines, err = q.ListLLMNodes(ctx); err != nil {
				return nil, err
			}
			loaded = true
		}
		if st.Worker != "" {
			i := slices.IndexFunc(workers, func(w store.Worker) bool { return w.Name == st.Worker && w.RevokedAt == nil })
			switch {
			case i < 0:
				out = append(out, StepProblem{st.ID, "worker", fmt.Sprintf("The worker %s does not exist. Choose another one for the step %s.", st.Worker, st.Name)})
			case !proj.AllWorkers && !slices.Contains(allowed, workers[i].ID):
				out = append(out, StepProblem{st.ID, "worker", fmt.Sprintf("This project does not use %s. Allow it in the project settings or choose another worker for the step %s.", st.Worker, st.Name)})
			}
		}
		if st.Machine != "" {
			i := slices.IndexFunc(machines, func(n store.LLMNode) bool { return n.Name == st.Machine })
			switch {
			case i < 0:
				out = append(out, StepProblem{st.ID, "machine", fmt.Sprintf("The model machine %s does not exist. Choose another one for the step %s.", st.Machine, st.Name)})
			case !store.ParseLLMReport(machines[i].Report).HasModel(st.Model, store.ParseLLMModels(machines[i].Models)):
				out = append(out, StepProblem{st.ID, "model", fmt.Sprintf("%s is not a model of %s. Choose another model for the step %s, or add the name on the machine's page.", st.Model, st.Machine, st.Name)})
			case st.Effort != "":
				// only a machine that says what the model takes can refuse: no answer is no refusal
				if levels, known := store.ParseLLMReport(machines[i].Report).EffortsOf(st.Model); known && !slices.Contains(levels, st.Effort) {
					out = append(out, StepProblem{st.ID, "effort", effortProblem(st, levels)})
				}
			}
		}
	}
	return out, nil
}

// effortProblem says that a machine's model does not take the effort of a step.
func effortProblem(st pipeline.Step, levels []string) string {
	if len(levels) == 0 {
		return fmt.Sprintf("%s on %s has no effort levels. Remove the effort from the step %s.", st.Model, st.Machine, st.Name)
	}
	return fmt.Sprintf("%s on %s does not take the effort %s. It takes: %s. Change the effort of the step %s.", st.Model, st.Machine, st.Effort, strings.Join(levels, ", "), st.Name)
}

// RunsSetup reports whether the project's setup script runs in a step, and so
// whether the step gets the setup secrets: it works in a workspace it may write.
func RunsSetup(stepType, files string) bool {
	return slices.Contains(agents.StepTypes, stepType) && files != agents.FilesRead
}

// PlannedBefore reports whether a plan step stands before the step at index i.
func PlannedBefore(spec pipeline.Spec, i int) bool {
	return HasPlanStep(pipeline.Spec{Steps: spec.Steps[:i]})
}

// HasPlanStep reports whether the pipeline has a plan step.
func HasPlanStep(spec pipeline.Spec) bool {
	for _, s := range spec.Steps {
		if s.Type == pipeline.TypePlan {
			return true
		}
	}
	return false
}

// FailSkillMissing ends a queued step whose skill was deleted from the project
// after the task was created (spec 5.6). The dispatcher calls it at claim time.
func (t *Tx) FailSkillMissing(ctx context.Context, task *store.Task, step *store.Step, name string) error {
	return t.failStep(ctx, task, step, dto.FailSkillMissing, fmt.Sprintf("The skill %s no longer exists in this project.", name))
}

// FailStep ends a queued step that cannot run on this server, and the task with
// it. The dispatcher calls it at claim time (for example when the project
// function of the task is not known to this server).
func (t *Tx) FailStep(ctx context.Context, task *store.Task, step *store.Step, code, msg string) error {
	return t.failStep(ctx, task, step, code, msg)
}
