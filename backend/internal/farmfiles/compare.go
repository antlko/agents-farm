package farmfiles

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"agent-farm/internal/agents"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/texts"
)

// yamlOf is the text of a pipeline as Write puts it into a file, with plain line
// ends.
func yamlOf(p Pipeline) string { return endLine(lineEnds(p.YAML)) }

func (s State) pipeline(name string) (Pipeline, bool) {
	for _, p := range s.Pipelines {
		if p.Name == name {
			return p, true
		}
	}
	return Pipeline{}, false
}

// builtin returns the built-in agent below an agent of the farm, nil for one the
// farm added.
func builtin(a agents.Agent) *agents.Agent { return agents.Below(nil, false, a.Name, a.Kind) }

// Compare lists what is different, and what is the same, between the farm (now)
// and files read by ReadFiles (next): pipelines, agents, texts, in each the files
// first and then what only the farm has. If a whole folder is missing, nothing of
// its kind is proposed for removal.
func Compare(now, next State) []Item {
	out := []Item{}
	add := func(it Item) {
		it.ID = it.Kind + ":" + it.Name
		it.File = next.files[it.ID]
		if it.Action == ActionSame || it.Blocked != "" || it.Warnings == nil {
			it.Warnings = []Warning{} // nothing changes, or it cannot be applied
		}
		out = append(out, it)
	}

	pushes := pushWarnings(now)
	after := next.agentsOver(now)
	for _, p := range next.Pipelines {
		it := Item{Kind: KindPipeline, Name: p.Name, Action: ActionAdd, Next: yamlOf(p)}
		have, ok := now.pipeline(p.Name)
		if ok {
			it.Current = yamlOf(have)
			it.Action = changed(it.Current, it.Next)
		}
		it.Warnings = pipelineWarnings(have, p, now.Agents, after)
		add(it)
	}
	for _, p := range now.Pipelines {
		if _, ok := next.files[KindPipeline+":"+p.Name]; ok || !next.folders[folderPipelines] {
			continue
		}
		add(Item{Kind: KindPipeline, Name: p.Name, Action: ActionRemove, Current: yamlOf(p), Blocked: defaultOf(p.DefaultOf)})
	}

	for _, a := range next.Agents {
		it := Item{Kind: KindAgent, Name: a.Name, Action: ActionAdd, Next: agents.Render(a)}
		if have, ok := agents.Find(now.Agents, a.Name); ok {
			it.Current = agents.Render(have)
			it.Action = changed(it.Current, it.Next)
			it.Blocked = otherWork(have, a)
			it.Warnings = append(agentWarnings(&have, a), pushes(&have, a)...)
		} else {
			it.Warnings = append(agentWarnings(nil, a), pushes(nil, a)...)
		}
		add(it)
	}
	for _, a := range now.Agents {
		if _, ok := next.files[KindAgent+":"+a.Name]; ok || !next.folders[folderAgents] {
			continue
		}
		it := Item{Kind: KindAgent, Name: a.Name, Action: ActionRemove, Current: agents.Render(a)}
		if b := builtin(a); b != nil {
			if agents.Render(*b) == it.Current {
				continue // nobody changed it
			}
			it.Warnings = append(agentWarnings(&a, *b), pushes(&a, *b)...)
		} else if in := now.ChangedIn[a.Name]; len(in) > 0 {
			it.Warnings = []Warning{{WarnRemovesVersions, "Also removes its versions in: " + strings.Join(in, ", ") + "."}}
		}
		add(it)
	}

	for _, t := range texts.All {
		it := Item{Kind: KindText, Name: t.Key, Current: now.text(t.Key), Next: next.text(t.Key)}
		_, ok := next.files[KindText+":"+t.Key]
		switch it.Action = changed(it.Current, it.Next); {
		case !ok && (!next.folders[folderTexts] || it.Action == ActionSame):
			continue
		case !ok:
			it.Action, it.Next = ActionRemove, ""
		case texts.Protective(t.Key) && it.Next != plain(t.Default):
			it.Warnings = []Warning{{WarnProtectiveText,
				"This text also protects the agent from instructions hidden in notes, pages and files. Check that this part is still there."}}
		}
		add(it)
	}
	return out
}

func changed(current, next string) string {
	if current == next {
		return ActionSame
	}
	return ActionChange
}

// agentsOver returns the farm's agents with those of the files in their place. A
// built-in agent that the files do not have is the built-in one again; one the
// farm added stays, because no pipeline may lose it.
func (s State) agentsOver(now State) []agents.Agent {
	out := slices.Clone(now.Agents)
	for i, a := range out {
		if _, ok := s.files[KindAgent+":"+a.Name]; ok || !s.folders[folderAgents] {
			continue
		}
		if b := builtin(a); b != nil {
			out[i] = *b
		}
	}
	for _, a := range s.Agents {
		out = putAgent(out, a)
	}
	return out
}

func putAgent(list []agents.Agent, a agents.Agent) []agents.Agent {
	if i := slices.IndexFunc(list, func(x agents.Agent) bool { return x.Name == a.Name }); i >= 0 {
		list[i] = a
		return list
	}
	return append(list, a)
}

// defaultOf says why a pipeline cannot be removed, or "".
func defaultOf(projects []string) string {
	switch len(projects) {
	case 0:
		return ""
	case 1:
		return "The project " + projects[0] + " uses it as its default."
	}
	return "The projects " + strings.Join(projects, ", ") + " use it as their default."
}

// otherWork says why a file cannot replace an agent that is something else, or "".
func otherWork(have, a agents.Agent) string {
	if have.Kind == a.Kind && have.StepType == a.StepType {
		return ""
	}
	as := func(x agents.Agent) string {
		article := "a "
		if x.StepType == pipeline.TypeAgent {
			article = "an "
		}
		return "as " + article + x.StepType
	}
	here, there := "works "+as(have), as(a)
	if have.Kind == agents.KindHelper {
		here, there = "is a helper", "works "+as(a)
	} else if a.Kind == agents.KindHelper {
		there = "is a helper"
	}
	return clean(have.Title) + " " + here + " here and " + there + " in the file. Give the file another name."
}

// pipelineWarnings says what grows with a pipeline: a script or secrets that the
// farm's version of the same step does not have, and pushing without an approval.
// An agent of the files may or may not be applied together with the pipeline, so
// the file rights of its steps are looked at in both ways.
func pipelineWarnings(have, next Pipeline, agentsNow, agentsAfter []agents.Agent) []Warning {
	out := []Warning{}
	spec, _ := pipeline.Read(next.YAML)
	if spec == nil {
		return out
	}
	was := map[string]pipeline.Step{}
	if old, _ := pipeline.Read(have.YAML); old != nil {
		for _, st := range old.Steps {
			was[st.ID] = st
		}
	}
	script := false
	var secrets []string
	for _, st := range spec.Steps {
		old := was[st.ID]
		script = script || (strings.TrimSpace(st.Run) != "" && st.Run != old.Run)
		for _, name := range st.Secrets {
			if !slices.Contains(old.Secrets, name) && !slices.Contains(secrets, name) {
				secrets = append(secrets, name)
			}
		}
	}
	if script {
		out = append(out, Warning{WarnRunsScript, "Has a script that runs on your workers."})
	}
	if len(secrets) > 0 {
		out = append(out, Warning{WarnUsesSecrets, "Uses the secrets " + strings.Join(secrets, ", ") + "."})
	}
	for _, list := range [][]agents.Agent{agentsNow, agentsAfter} {
		for _, w := range pipeline.Warnings(*spec, "", agents.FilesOf(list)) {
			x := Warning{w.Code, clean(w.Message)}
			if (w.Code == pipeline.WarnPushWithoutApproval || w.Code == pipeline.WarnPushAfterApproval) && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out
}

// pushWarnings returns a function that says, at the agent that causes it, which
// pipelines of the farm start to push changes nobody approved: a pipeline whose
// text is the same has no item of its own to say it. The farm's versions count,
// also of a pipeline that the files change or do not have, because each item is
// chosen alone; what a changed pipeline does is said at its own item.
func pushWarnings(now State) func(have *agents.Agent, next agents.Agent) []Warning {
	specs := sync.OnceValue(func() []*pipeline.Spec {
		out := make([]*pipeline.Spec, len(now.Pipelines))
		for i, p := range now.Pipelines {
			out[i], _ = pipeline.Read(p.YAML)
		}
		return out
	})
	return func(have *agents.Agent, next agents.Agent) []Warning {
		var out []Warning
		if next.Files != agents.FilesKeep || (have != nil && have.Files == agents.FilesKeep) {
			return nil // it kept no changes before, so all that it pushes is new
		}
		// only the steps of this agent count: another one may push already
		files := func(st pipeline.Step) string {
			if agents.ComponentName(st) == next.Name && st.Type == next.StepType {
				return next.Files
			}
			return agents.FilesRead
		}
		for i, spec := range specs() {
			if spec == nil {
				continue
			}
			found := pipeline.Warnings(*spec, "", files)
			if slices.ContainsFunc(found, func(w pipeline.Warning) bool { return w.Code == pipeline.WarnNothingToPush }) {
				continue
			}
			name := "'" + clean(now.Pipelines[i].Name) + "'"
			for _, w := range found {
				switch w.Code {
				case pipeline.WarnPushWithoutApproval:
					out = append(out, Warning{w.Code, name + " then pushes changes without your approval."})
				case pipeline.WarnPushAfterApproval:
					out = append(out, Warning{w.Code, name + " then pushes changes made after your last approval."})
				}
			}
		}
		return out
	}
}

// agentWarnings says what an agent may do more than now. have nil = a new agent:
// a component is compared with the usual values of its step type.
func agentWarnings(have *agents.Agent, next agents.Agent) []Warning {
	out := []Warning{}
	if next.Kind == agents.KindHelper {
		switch {
		case len(next.Tools) == 0:
			if have == nil || len(have.Tools) > 0 {
				out = append(out, Warning{WarnTools, "May use every tool of the step."})
			}
		case have != nil && len(have.Tools) > 0:
			more := slices.DeleteFunc(slices.Clone(next.Tools), func(t string) bool { return slices.Contains(have.Tools, t) })
			if len(more) > 0 {
				out = append(out, Warning{WarnTools, "May now also use: " + strings.Join(more, ", ") + "."})
			}
		}
		return out
	}
	files, receives := agents.UsualFiles(next.StepType), agents.UsualReceives(next.StepType)
	if have != nil {
		files, receives = have.Files, have.Receives
	}
	switch {
	case files == agents.FilesRead && next.Files != agents.FilesRead:
		out = append(out, Warning{WarnFiles,
			"Can now change files. Its step also gets the setup secrets and runs the setup script, which the author may have changed."})
	case files == agents.FilesScratch && next.Files == agents.FilesKeep:
		out = append(out, Warning{WarnFiles, "Its changes are now kept as the result of the step. Until now they were thrown away."})
	}
	var more []string
	for _, k := range []struct{ key, words string }{{agents.ReceiveMemory, "project memory"}, {agents.ReceiveDiff, "the changes"}} {
		if next.Receive(k.key) && !slices.Contains(receives, k.key) {
			more = append(more, k.words)
		}
	}
	if len(more) > 0 {
		out = append(out, Warning{WarnReceives, "Now receives: " + strings.Join(more, ", ") + "."})
	}
	return out
}

// Change is what applying one chosen item writes. The value of a pipeline is
// YAML, of an agent Agent, of a text Text. Reset: the farm's own version goes
// away, and the built-in agent or text, if there is one, is used again.
type Change struct {
	Item  Item
	Agent agents.Agent
	YAML  string
	Text  string
	Reset bool
}

// Problems of a selection, by item id. The field of an id that is not in the
// comparison is "select".
type Problems map[string]string

// Select checks the chosen items of the comparison of now and next as a whole and
// returns what to write, removals first. The farm that would result must be
// sound: every component and helper that a pipeline of it names exists and fits
// (check, which is flow.AgentProblems), and the limits hold. With any problem
// nothing may be written.
func Select(now, next State, ids []string, check func(pipeline.Spec, []agents.Agent) []pipeline.Error) ([]Change, Problems) {
	bad := Problems{}
	items := Compare(now, next)
	chosen := map[string]bool{}
	for _, id := range ids {
		if !slices.ContainsFunc(items, func(it Item) bool { return it.ID == id }) {
			bad["select"] = "'" + clean(id) + "' is not in this comparison. Compare again."
			continue
		}
		chosen[id] = true
	}

	var changes []Change
	list := slices.Clone(now.Agents)
	pipelines := slices.Clone(now.Pipelines)
	for _, it := range items {
		if !chosen[it.ID] || it.Action == ActionSame {
			continue
		}
		if it.Blocked != "" {
			bad[it.ID] = it.Blocked
			continue
		}
		c := Change{Item: it, Reset: it.Action == ActionRemove}
		switch it.Kind {
		case KindPipeline:
			pipelines = slices.DeleteFunc(pipelines, func(p Pipeline) bool { return p.Name == it.Name })
			if !c.Reset {
				c.YAML = it.Next
				pipelines = append(pipelines, Pipeline{Name: it.Name, YAML: it.Next})
			}
		case KindAgent:
			if !c.Reset {
				c.Agent, _ = agents.Find(next.Agents, it.Name)
				b := builtin(c.Agent)
				c.Reset = b != nil && len(agents.Differences(c.Agent, *b)) == 0
				list = putAgent(list, c.Agent)
				break
			}
			list = slices.DeleteFunc(list, func(a agents.Agent) bool { return a.Name == it.Name })
			// the built-in one is used again, also a component that a helper of the
			// farm with the same name had hidden
			if b, ok := agents.Builtin(it.Name); ok {
				list = append(list, b)
			}
		case KindText:
			c.Text = it.Next
			c.Reset = c.Reset || it.Next == plain(texts.Default(it.Name))
		}
		changes = append(changes, c)
	}

	// the user's limit of added agents, only when this selection goes over it
	if n := addedAgents(list); n > agents.MaxAddedPerScope && n > addedAgents(now.Agents) {
		for _, c := range changes {
			if c.Item.Kind == KindAgent && c.Item.Action == ActionAdd {
				bad[c.Item.ID] = fmt.Sprintf("You can add at most %d helpers and components here. Choose fewer, or remove one.", agents.MaxAddedPerScope)
			}
		}
	}
	for _, p := range pipelines {
		spec, _ := pipeline.Read(p.YAML)
		if spec == nil {
			continue // an old one that cannot be read; it is not part of this
		}
		id := KindPipeline + ":" + p.Name
		found := check(*spec, list)
		if !chosen[id] { // what was wrong before is not the fault of this selection
			before := check(*spec, now.Agents)
			found = slices.DeleteFunc(found, func(e pipeline.Error) bool { return slices.Contains(before, e) })
		}
		if len(found) == 0 {
			continue
		}
		bad[id] = clean(found[0].Message)
		if chosen[id] {
			continue
		}
		// the user did not choose the pipeline: say it at the agent too
		for _, c := range changes {
			if c.Item.Kind == KindAgent && c.Item.Action == ActionRemove && uses(*spec, c.Item.Name) && bad[c.Item.ID] == "" {
				bad[c.Item.ID] = "The pipeline " + clean(p.Name) + " uses it. Choose another one there first."
			}
		}
	}
	if len(bad) > 0 {
		return nil, bad
	}
	slices.SortStableFunc(changes, func(a, b Change) int { return rank(a) - rank(b) })
	return changes, nil
}

func rank(c Change) int {
	if c.Item.Action == ActionRemove {
		return 0
	}
	return 1
}

func uses(spec pipeline.Spec, name string) bool {
	return slices.ContainsFunc(spec.Steps, func(st pipeline.Step) bool {
		return agents.ComponentName(st) == name || slices.Contains(st.Subagents, name)
	})
}

func addedAgents(list []agents.Agent) int {
	n := 0
	for _, a := range list {
		if !agents.IsBuiltin(a.Name) {
			n++
		}
	}
	return n
}
