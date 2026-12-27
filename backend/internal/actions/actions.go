// Package actions is the registry of project functions (round 2, spec 5.6):
// things the farm does with a whole project, such as "Set up project". A
// function runs as a task with a one-step pipeline made in code, so a new
// function is one entry in All: no route, table, page or migration changes.
package actions

import (
	"strings"

	"agent-farm/internal/catalog"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/texts"
)

// StepKey is the id of the one step of a function's pipeline.
const StepKey = "study"

// Action is one project function.
type Action struct {
	ID          string // "setup": the value in tasks.action and in the URL
	Title       string // the task title, "Set up project"
	Description string // what it does, shown on the project page and put in the task
	Button      string // the label of the button, "Set up"
	StepName    string // the name of its one step on the task page
	Prompt      string // the function's text: the built-in shared text "function-<ID>"
	// Model is the default model per harness (the exact ID). A harness that is not
	// listed uses the farm's default (catalog.Default).
	Model  map[string]string
	Effort string // the default effort for the harnesses in Model
	// Kinds are the suggestions the function may make (protocol.Proposal*);
	// empty means it only writes a report.
	Kinds []string
}

// All is the registry, in display order.
var All = []Action{setup, analyse}

// Find returns the function with the id.
func Find(id string) (Action, bool) {
	for _, a := range All {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// Lookup has the shape of flow.Flow.ActionPrompt: the function's text and the
// suggestion kinds it may make.
func Lookup(id string) (text string, kinds []string, ok bool) {
	a, ok := Find(id)
	if !ok {
		return "", nil, false
	}
	return a.Prompt, append([]string{}, a.Kinds...), true
}

// DefaultModel returns the model and effort a function starts with on a
// harness: the registry's exact model and effort for it, else the farm's default
// for the program; ("", "") for a program without models.
func (a Action) DefaultModel(harness string) (model, effort string) {
	if m := a.Model[harness]; m != "" {
		return m, a.Effort
	}
	return catalog.Default(harness)
}

// Spec is the one-step pipeline of a function: {id: study, type: agent}. The
// task gets this spec as it is, without the rules about approval and pull
// request (spec 5.6).
func (a Action) Spec(profile, model, effort string) pipeline.Spec {
	return pipeline.Spec{Name: a.Title, Steps: []pipeline.Step{
		{ID: StepKey, Type: pipeline.TypeAgent, Name: a.StepName, Profile: profile, Model: model, Effort: effort},
	}}.Normalize()
}

// Describe is the task description: the function's own description, then the
// owner's notes if there are any.
func (a Action) Describe(notes string) string {
	d := strings.TrimSpace(a.Description)
	if n := strings.TrimSpace(notes); n != "" {
		d += "\n\n" + n
	}
	return d
}

var setup = Action{
	ID:          "setup",
	Title:       "Set up project",
	Description: "Reads the repository and suggests what agents need to work in it: rules, skills, helpers and a setup script. Existing rules files are imported. You approve each item; nothing is written to the repository.",
	Button:      "Set up",
	StepName:    "Study the project",
	Model:       map[string]string{protocol.HarnessClaude: "claude-sonnet-5-6", protocol.HarnessCodex: "gpt-6.2-sol"},
	Effort:      "medium",
	Kinds: []string{protocol.ProposalRules, protocol.ProposalRepoRules, protocol.ProposalSkill,
		protocol.ProposalAgent, protocol.ProposalSetupScript},
	Prompt: texts.Default(texts.KeyFunctionSetup),
}

var analyse = Action{
	ID:          "analyse",
	Title:       "Analyse project",
	Description: "Studies the code, tests and history and reports the most important risks and next improvements. It suggests nothing and changes nothing.",
	Button:      "Analyse",
	StepName:    "Study the project",
	Model:       map[string]string{protocol.HarnessClaude: "claude-sonnet-5-6", protocol.HarnessCodex: "gpt-6.2-sol"},
	Effort:      "medium",
	Prompt:      texts.Default(texts.KeyFunctionAnalyse),
}
