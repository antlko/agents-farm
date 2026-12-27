package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// ProposalsFor says which suggestions file the worker reads after a step: "facts"
// for the last agent step of a task that suggests facts, "project" for the step
// of a project function, "" for every other step (spec 5.4, "Asking"). The
// dispatcher puts it in the assignment and Result uses it to ignore what the
// assignment did not ask for.
func ProposalsFor(task store.Task, spec pipeline.Spec, stepKey string) string {
	i := spec.Index(stepKey)
	if i < 0 || spec.Steps[i].Type != pipeline.TypeAgent {
		return protocol.ProposalsNone
	}
	if task.Action != "" {
		return protocol.ProposalsProject
	}
	if !task.SuggestFacts {
		return protocol.ProposalsNone
	}
	for j := len(spec.Steps) - 1; j >= 0; j-- {
		if spec.Steps[j].Type == pipeline.TypeAgent {
			if j == i {
				return protocol.ProposalsFacts
			}
			break
		}
	}
	return protocol.ProposalsNone
}

// allowedPaths are the repository files a suggestion may be an import of
// (spec 7.4); the server checks again what the worker already checked.
var allowedPaths = []string{
	"AGENTS.md", "CLAUDE.md", "docs/agents/*.md",
	".claude/skills/*/SKILL.md", ".agents/skills/*/SKILL.md", ".claude/agents/*.md",
}

// AllowedImportPath reports whether p is one of the files that can be imported.
func AllowedImportPath(p string) bool {
	if p == "" || strings.Contains(p, "..") || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsRune(p, 0) {
		return false
	}
	// the name goes into prompts and onto the screen: plain characters only, so it
	// cannot hold a line break, a direction override or a look-alike filler
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' || r == '/') {
			return false
		}
	}
	for _, pat := range allowedPaths {
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
	}
	return false
}

// Limits the server puts on a suggestion's text, by kind.
const (
	maxRulesBytes       = 20000    // projects.instructions
	maxSetupScriptBytes = 32 << 10 // projects.setup_script
	maxNoteChars        = 300
	maxNameChars        = 64
)

// Invisible is protocol.Invisible.
func Invisible(r rune) bool { return protocol.Invisible(r) }

// Hidden reports whether the server removes r from a suggestion. The worker keeps
// its own copy (runner.hiddenRune); a test compares the two for every character.
func Hidden(r rune) bool { return protocol.Hidden(r) }

// cleanBody cleans a multi-line text: valid UTF-8, no NUL, no hidden
// characters, no carriage returns; surrounding space is trimmed.
func cleanBody(s string) string {
	s = protocol.CleanText(strings.ReplaceAll(s, "\r\n", "\n"))
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if protocol.Hidden(r) {
			return -1
		}
		return r
	}, s))
}

// cleanLine cleans a text that must be one line, cut to max characters.
func cleanLine(s string, max int) string {
	s = strings.Join(strings.Fields(cleanBody(s)), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max]))
	}
	return s
}

// cleanProposals applies the limits of 4.4 and the rules of spec 5.4 step 1 and
// 2 to what a worker sent: only the kinds the assignment asked for, every text
// cleaned again; an invalid item is dropped, never the whole result.
func cleanProposals(in []protocol.Proposal, mode string, kinds []string) []protocol.Proposal {
	var out []protocol.Proposal
	total := 0
	maxItems := protocol.MaxProposals
	if mode == protocol.ProposalsFacts {
		maxItems = protocol.MaxFactsPerTask
		kinds = []string{protocol.ProposalFact}
	}
	for _, p := range in {
		if len(out) >= maxItems {
			break
		}
		if !slices.Contains(kinds, p.Kind) {
			continue
		}
		c := protocol.Proposal{Kind: p.Kind, Body: cleanBody(p.Body), Note: cleanLine(p.Note, maxNoteChars), Tools: []string{}}
		if c.Body == "" {
			continue
		}
		switch p.Kind {
		case protocol.ProposalFact:
			c.Body = cutUTF8(c.Body, protocol.MaxFactBytes)
			if p.Updates > 0 {
				c.Updates = p.Updates
			}
		case protocol.ProposalRules:
			if len(c.Body) > maxRulesBytes {
				continue
			}
		case protocol.ProposalSetupScript:
			if len(c.Body) > maxSetupScriptBytes {
				continue
			}
		case protocol.ProposalRepoRules:
			if len(c.Body) > protocol.MaxImportFileBytes {
				continue
			}
		case protocol.ProposalSkill:
			if len(c.Body) > dto.MaxSkillBytes {
				continue
			}
			c.Name = cleanLine(p.Name, maxNameChars)
			if !pipeline.SkillNamePattern.MatchString(c.Name) {
				continue
			}
			c.Description = cleanLine(p.Description, dto.SkillDescriptionMax)
		case protocol.ProposalAgent:
			if len(c.Body) > agents.MaxInstructionsBytes {
				continue
			}
			c.Name = cleanLine(p.Name, maxNameChars)
			if !agents.ValidName(c.Name) {
				continue
			}
			c.Description = cleanLine(p.Description, agents.MaxDescriptionChars)
			model, effort, tools := p.Model, p.Effort, p.Tools
			if p.Path != "" {
				// an imported helper keeps what its file says (spec 7.4); what the agent wrote beside it does not count
				fm, _ := FrontMatter(c.Body)
				c.Description = cleanLine(fm["description"], agents.MaxDescriptionChars)
				model, effort = fm["model"], fm["effort"]
				tools = FileTools(fm)
			}
			if m := cleanLine(model, 100); pipeline.ModelPattern.MatchString(m) && m != "inherit" {
				c.Model = m
			}
			if e := cleanLine(effort, 16); slices.Contains(pipeline.Efforts, e) {
				c.Effort = e
			}
			c.Tools = FilterTools(tools)
		}
		if p.Path != "" {
			// an import: only these kinds, only these files (the worker read the file)
			if mode != protocol.ProposalsProject || !slices.Contains([]string{protocol.ProposalRepoRules, protocol.ProposalSkill, protocol.ProposalAgent}, p.Kind) || !AllowedImportPath(p.Path) {
				continue
			}
			c.Path = p.Path
		} else if p.Kind == protocol.ProposalRepoRules {
			continue // a copy of a repository file has to name the file
		}
		size := len(c.Body) + len(c.Name) + len(c.Path) + len(c.Note) + len(c.Description)
		if total+size > protocol.MaxProposalsTotal {
			break
		}
		total += size
		out = append(out, c)
	}
	return out
}

// readOnlyTools is what a helper gets whose tool list cannot be used.
func readOnlyTools() []string { return []string{"Read", "Grep", "Glob"} }

// FilterTools keeps the known helper tools, once each, in the order given. No list
// at all is an empty list: the helper may use every tool of the step. A list in
// which no tool is known becomes the read-only one, so a typing error never widens
// what a helper may do.
func FilterTools(in []string) []string {
	out := []string{}
	for _, tl := range in {
		tl = strings.Trim(strings.TrimSpace(tl), `"'`)
		if slices.Contains(agents.HelperTools, tl) && !slices.Contains(out, tl) {
			out = append(out, tl)
		}
	}
	if len(in) > 0 && len(out) == 0 {
		return readOnlyTools()
	}
	return out
}

// FileTools returns the tools of a helper file from what FrontMatter read. Only a
// file without a limit gives every tool: one with the key and nothing the farm can
// use, or with a limit of Claude Code that the farm does not have, gives the
// read-only list.
func FileTools(vals map[string]string) []string {
	v, ok := vals["tools"]
	if !ok {
		for _, k := range []string{"disallowedTools", "permissionMode"} {
			if _, limited := vals[k]; limited {
				return readOnlyTools() // the farm does not know this limit, but one was meant
			}
		}
		return []string{}
	}
	return FilterTools(strings.Split(v, ","))
}

// FrontMatter reads the header of a file that starts with a `---` block, and
// returns its values with the text after the block. A list is its items with
// commas between them; a value that is neither text nor a list is "". A file
// without a header returns no values and the whole text. Claude Code writes and
// accepts headers that are not YAML (a description with ": " in it); those are read
// line by line.
func FrontMatter(text string) (map[string]string, string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	fence := func(l string) bool { return strings.TrimRight(l, " \t") == "---" } // as in agents.Parse: an indented one belongs to a text
	if !fence(lines[0]) {
		return nil, text
	}
	end := slices.IndexFunc(lines[1:], fence)
	if end < 0 {
		if _, ok := headerLines(lines[1:])["tools"]; ok {
			return map[string]string{"tools": ""}, text // the header has no end, but its list was meant to limit the helper
		}
		return nil, text
	}
	vals, ok := headerYAML(strings.Join(lines[1:end+1], "\n"))
	if !ok {
		vals = headerLines(lines[1 : end+1])
	}
	return vals, strings.TrimSpace(strings.Join(lines[end+2:], "\n"))
}

// headerYAML reads a header with the YAML library; false = it is not YAML with one
// `key: value` on each line.
func headerYAML(header string) (map[string]string, bool) {
	dec := yaml.NewDecoder(strings.NewReader(header))
	var doc, more yaml.Node
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return map[string]string{}, true
	} else if err != nil || doc.Content[0].Kind != yaml.MappingNode || !errors.Is(dec.Decode(&more), io.EOF) {
		return nil, false
	}
	word := func(n *yaml.Node) string {
		if n.Kind != yaml.ScalarNode || n.ShortTag() == "!!null" {
			return ""
		}
		return strings.TrimSpace(n.Value)
	}
	vals := map[string]string{}
	for i, kv := 0, doc.Content[0].Content; i+1 < len(kv); i += 2 {
		v := word(kv[i+1])
		if kv[i+1].Kind == yaml.SequenceNode {
			var items []string
			for _, it := range kv[i+1].Content {
				items = append(items, word(it))
			}
			v = strings.Join(items, ",")
		}
		setHeader(vals, word(kv[i]), v)
	}
	return vals, true
}

// headerLines reads the simple `key: value` lines of a header, with one item per
// line ("- Read") for a list.
func headerLines(lines []string) map[string]string {
	vals := map[string]string{}
	for i := 0; i < len(lines); i++ {
		k, v, ok := strings.Cut(strings.TrimSpace(lines[i]), ":")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		k, v = strings.Trim(strings.TrimSpace(k), `"'`), strings.TrimSpace(v)
		switch {
		case strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]"):
			v = strings.TrimSpace(v[1 : len(v)-1]) // [Read, Bash] is the same as Read, Bash
		case v == "" || strings.HasPrefix(v, "#"):
			var items []string
			for j := i + 1; j < len(lines); j++ {
				line := strings.TrimSpace(lines[j])
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				item, ok := strings.CutPrefix(line, "-")
				if !ok {
					break
				}
				items = append(items, strings.TrimSpace(item))
				i = j
			}
			v = strings.Join(items, ",")
		default:
			v = strings.Trim(v, `"'`)
		}
		setHeader(vals, k, v)
	}
	return vals
}

// setHeader sets a value. Two tool lists say nothing: which one was meant?
func setHeader(vals map[string]string, key, val string) {
	if _, twice := vals[key]; twice && key == "tools" {
		val = ""
	}
	vals[key] = val
}

// SameText reports whether two texts are the same apart from case and spacing.
func SameText(a, b string) bool { return sameText(a, b) }

func sameText(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// takeProposals is spec 5.4 "Receiving". It returns how many suggestions were
// stored. It does nothing when the assignment did not ask for any, and an empty
// list keeps the suggestions the task already has: a retry that only fixed a
// remark may have nothing new to say.
func (t *Tx) takeProposals(ctx context.Context, task store.Task, spec pipeline.Spec, step store.Step, req protocol.ResultRequest) (int, error) {
	mode := ProposalsFor(task, spec, step.Key)
	if mode == protocol.ProposalsNone || len(req.Proposals) == 0 {
		return 0, nil
	}
	var kinds []string
	if mode == protocol.ProposalsProject {
		if t.F.ActionPrompt == nil {
			return 0, nil
		}
		_, ks, ok := t.F.ActionPrompt(task.Action)
		if !ok {
			return 0, nil
		}
		kinds = ks
	}
	items := cleanProposals(req.Proposals, mode, kinds)
	var out []store.NewProposal
	var seen []string
	usedFact := map[int64]bool{}
	for _, p := range items {
		n := store.NewProposal{ProjectID: task.ProjectID, TaskID: task.ID, Kind: p.Kind, Name: p.Name, Body: p.Body, Path: p.Path, Note: p.Note}
		if p.Kind == protocol.ProposalFact {
			if slices.ContainsFunc(seen, func(b string) bool { return sameText(b, p.Body) }) {
				continue
			}
			var upd *store.Fact
			if p.Updates > 0 {
				if f, err := t.Q.FactByID(ctx, task.ProjectID, p.Updates); err == nil {
					upd = &f
				} else if !errors.Is(err, store.ErrNotFound) {
					return 0, err
				}
			}
			if upd != nil && sameText(upd.Body, p.Body) {
				continue
			}
			// a text like one the user rejected is not suggested again, also as a correction
			if s, err := t.Q.SimilarRejected(ctx, task.ProjectID, p.Body); err != nil {
				return 0, err
			} else if s >= store.SameFactThreshold {
				continue
			}
			if upd == nil {
				f, score, err := t.Q.SimilarFact(ctx, task.ProjectID, p.Body)
				if err != nil {
					return 0, err
				}
				if f != nil && score >= store.SameFactThreshold {
					if sameText(f.Body, p.Body) {
						continue
					}
					upd = f
				}
			}
			if upd != nil {
				if usedFact[upd.ID] {
					continue
				}
				usedFact[upd.ID] = true
				id := upd.ID
				n.UpdatesID = &id
			}
			seen = append(seen, p.Body)
		}
		if p.Kind == protocol.ProposalAgent || p.Kind == protocol.ProposalSkill {
			meta := map[string]any{"description": p.Description}
			if p.Kind == protocol.ProposalAgent {
				meta["title"] = agentTitle(p.Name)
				meta["model"], meta["effort"], meta["tools"] = p.Model, p.Effort, p.Tools
			}
			n.Meta, _ = json.Marshal(meta)
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return 0, nil
	}
	if _, err := t.Q.DeleteOpenProposals(ctx, task.ID); err != nil {
		return 0, err
	}
	if _, err := t.Q.InsertProposals(ctx, out, t.now); err != nil {
		return 0, err
	}
	what := "items"
	if mode == protocol.ProposalsFacts {
		what = "facts"
		if len(out) == 1 {
			what = "fact"
		}
		return len(out), t.event(ctx, task, step.Key, fmt.Sprintf("The agent suggested %d %s for the project memory", len(out), what))
	}
	if len(out) == 1 {
		what = "item"
	}
	return len(out), t.event(ctx, task, step.Key, fmt.Sprintf("The agent suggested %d %s for the project", len(out), what))
}

// agentTitle makes a title of at most 60 characters out of a helper name:
// "reviewer-db" becomes "Reviewer db".
func agentTitle(name string) string {
	s := strings.ReplaceAll(name, "-", " ")
	if s != "" {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	if len(s) > agents.MaxTitleChars {
		s = s[:agents.MaxTitleChars]
	}
	return s
}
