// Package farmfiles turns the farm into files and back: the pipelines, agents
// and shared texts as a folder that can live in a repository. It uses no database and no network.
//
//	README.md               written by the farm, not read
//	pipelines/README.md     index of the pipelines, written by the farm, not read
//	pipelines/<slug>.yaml   one pipeline
//	agents/<name>.md        one component or helper (agents.Render)
//	texts/<key>.md          one shared text, only the text
//
// The types that carry JSON names are part of the dashboard API
// (dto.FarmFilesPlan).
package farmfiles

import (
	"agent-farm/internal/agents"
	"agent-farm/internal/texts"
)

// File is one text file; Path is relative, with "/".
type File struct {
	Path string `json:"path"`
	Body string `json:"body"`
}

// Pipeline is a saved pipeline. Pipelines are matched by Name, which is the
// `name:` of the YAML, not by file name.
type Pipeline struct {
	Name string
	YAML string
	// DefaultOf names the projects that use the pipeline as their default (only in
	// the state of the farm): it cannot be removed then.
	DefaultOf []string
}

// State is what the files describe: every pipeline, every agent of the farm
// (complete, see agents.Resolve) and the shared texts that were changed.
type State struct {
	Pipelines []Pipeline
	Agents    []agents.Agent
	Texts     texts.Set
	// ChangedIn maps an agent to the projects that changed it or switched it off
	// (only in the state of the farm; store.AgentProjects).
	ChangedIn map[string][]string

	// Only in a state that ReadFiles returns: the file of every item, by item id,
	// and which of the three folders exist. An agent or a text without a file is
	// "not there", also when Agents or Texts say nothing about it.
	files   map[string]string
	folders map[string]bool
}

// Item.Kind values.
const (
	KindPipeline = "pipeline"
	KindAgent    = "agent"
	KindText     = "text"
)

// Item.Action values: what applying the item does to the farm.
const (
	ActionAdd    = "add"
	ActionChange = "change"
	ActionRemove = "remove" // for a built-in agent and a text: back to the built-in one
	ActionSame   = "same"
)

// Warning says what grows when an item is applied: rights, scripts, secrets,
// pushing without approval.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Warning.Code values of this package; those about pushing are the push_* codes of
// package pipeline.
const (
	WarnRunsScript      = "runs_script"
	WarnUsesSecrets     = "uses_secrets"
	WarnFiles           = "files"
	WarnReceives        = "receives"
	WarnTools           = "tools"
	WarnProtectiveText  = "protective_text"
	WarnRemovesVersions = "removes_versions"
)

// Item is one difference between the farm and the files. ID is
// "<kind>:<name>"; File is the path in the files ("" for a removal). Current and
// Next are the whole texts ("" when there is none; Next is always "" for a
// removal, also when that goes back to a built-in agent or text). Blocked says
// why the item cannot be applied ("" = it can).
type Item struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Action   string    `json:"action"`
	File     string    `json:"file"`
	Current  string    `json:"current"`
	Next     string    `json:"next"`
	Warnings []Warning `json:"warnings"`
	Blocked  string    `json:"blocked"`
}

// Note is something worth knowing about the files that stops nothing. File is
// "" when it is about all of them.
type Note struct {
	File    string `json:"file"`
	Message string `json:"message"`
}
