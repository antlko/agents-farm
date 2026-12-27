package prompt

import (
	"slices"

	"agent-farm/internal/agents"
	"agent-farm/internal/catalog"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

// HelpersFor lists the helpers a step gets, in order, the names it lists that no
// longer exist, and the titles of those it lists that are switched off in the
// project (spec 5.7, amendments 11 and 12).
//
// Only a step whose own list is not empty gets helpers. Then the project's own
// added helpers (a project row that replaces nothing) go to every plan and
// agent step, after the listed ones. A helper that is an unchanged import
// (source_path set) is a readable copy: Claude finds the file in the repository
// itself, and a copy sent with --agents would override a newer file, so it is
// not returned.
func HelpersFor(list []agents.Agent, st pipeline.Step) (helpers []agents.Agent, missing, off []string) {
	if len(st.Subagents) == 0 {
		return nil, nil, nil
	}
	seen := map[string]bool{}
	add := func(a agents.Agent) {
		if seen[a.Name] {
			return
		}
		seen[a.Name] = true
		if a.SourcePath != "" {
			return
		}
		helpers = append(helpers, a)
	}
	for _, n := range st.Subagents {
		a, ok := agents.Find(list, n)
		if !ok || a.Kind != agents.KindHelper {
			missing = append(missing, n)
			continue
		}
		if a.Off {
			off = append(off, a.Title)
			continue
		}
		add(a)
	}
	if st.Type == pipeline.TypePlan || st.Type == pipeline.TypeAgent {
		for _, a := range list {
			if a.Kind == agents.KindHelper && a.Source == agents.SourceProject && a.Replaces == "" && !a.Off {
				add(a)
			}
		}
	}
	return helpers, missing, off
}

// HelperLines turns helpers into the lines the prompt shows.
func HelperLines(helpers []agents.Agent) []Helper {
	out := make([]Helper, 0, len(helpers))
	for _, a := range helpers {
		out = append(out, Helper{Name: a.Name, Description: a.Description})
	}
	return out
}

// HelperDefs builds the helpers for a Claude step the way a worker of revision 3
// and older expects them; it writes /farm/in/agents.json from them itself. A newer
// worker gets the file (ClaudeFile). A model of another program is sent as no model, and then its
// effort goes too; an effort that is not a level is dropped.
func HelperDefs(helpers []agents.Agent) []protocol.Subagent {
	out := []protocol.Subagent{}
	for _, a := range helpers {
		model, effort := a.Model, a.Effort
		if h := catalog.HarnessOf(model); model != "" && h != "" && h != protocol.HarnessClaude {
			model, effort = "", ""
		}
		if !slices.Contains(pipeline.Efforts, effort) {
			effort = ""
		}
		out = append(out, protocol.Subagent{
			Name: a.Name, Description: oneLine(a.Description, MaxLineChars), Prompt: a.Instructions,
			Tools: append([]string{}, a.Tools...), Model: model, Effort: effort,
		})
	}
	return out
}

// ClaudeFiles is the file with the helpers of a Claude step, written by the same
// function the agent page shows (agents.ClaudeFile). It says the same as HelperDefs.
// No helpers, no file.
func ClaudeFiles(helpers []agents.Agent) []protocol.HelperFile {
	if len(helpers) == 0 {
		return []protocol.HelperFile{}
	}
	list := slices.Clone(helpers)
	for i, d := range HelperDefs(helpers) {
		list[i].Model, list[i].Effort = d.Model, d.Effort
	}
	name, body := agents.ClaudeFile(list)
	return []protocol.HelperFile{{Name: name, Body: body}}
}

// CodexFiles are the helpers of a Codex step, one file each.
func CodexFiles(helpers []agents.Agent) []protocol.HelperFile {
	out := make([]protocol.HelperFile, 0, len(helpers))
	for _, h := range helpers {
		name, body := agents.CodexFile(h)
		out = append(out, protocol.HelperFile{Name: name, Body: body})
	}
	return out
}
