package pipeline

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// noStep is the step index of an error that belongs to the whole pipeline.
const noStep = -1

// positions maps spec fields to YAML lines. A nil *positions (Spec from JSON)
// yields line 0 everywhere.
type positions struct {
	top   map[string]int // name, on_node_lost, steps
	step  []int          // line of each step's mapping
	field []map[string]int
}

func (p *positions) topLine(k string) int {
	if p == nil {
		return 0
	}
	if l, ok := p.top[k]; ok {
		return l
	}
	return p.top["steps"]
}

// has reports whether the YAML of step i wrote the key (false for a Spec that
// did not come from YAML).
func (p *positions) has(i int, field string) bool {
	if p == nil || i >= len(p.step) {
		return false
	}
	_, ok := p.field[i][field]
	return ok
}

func (p *positions) stepLine(i int, field string) int {
	if p == nil || i >= len(p.step) {
		return 0
	}
	if l, ok := p.field[i][field]; ok {
		return l
	}
	return p.step[i]
}

// ValidateSpec checks a Spec that did not come from YAML (API input, task
// copies). It returns the normalised copy and every error (Line is 0).
func ValidateSpec(s Spec) (Spec, []Error) {
	n := s.Normalize()
	return n, validate(n, nil)
}

// errs collects problems with the step they belong to.
type errs struct {
	list []Error
	at   []int // step index of each error, noStep = the whole pipeline
}

// add records a problem of step i (noStep = the whole pipeline) at a YAML key.
func (e *errs) add(line, i int, field, format string, a ...any) {
	e.list = append(e.list, Error{Line: line, Field: field, Message: fmt.Sprintf(format, a...)})
	e.at = append(e.at, i)
}

// done names the step of every error and returns them in line order.
func (e *errs) done(s Spec) []Error {
	for k, i := range e.at {
		if i >= 0 && i < len(s.Steps) {
			e.list[k].Step = s.Steps[i].ID
		}
	}
	return sorted(e.list)
}

// validate applies every rule of a pipeline to a
// normalised Spec.
func validate(s Spec, p *positions) []Error {
	var e errs
	if strings.TrimSpace(s.Name) == "" {
		e.add(p.topLine("name"), noStep, "name", "The pipeline needs a name. Add a line like: name: My pipeline")
	} else if len([]rune(s.Name)) > MaxNameLen {
		e.add(p.topLine("name"), noStep, "name", "The pipeline name is too long (at most %d characters).", MaxNameLen)
	}
	if s.OnNodeLost != "" && !slices.Contains(NodeLostPolicies, s.OnNodeLost) {
		e.add(p.topLine("on_node_lost"), noStep, "on_node_lost", "on_node_lost must be one of: ask, wait, retry (not '%s').", s.OnNodeLost)
	}
	if len([]rune(s.Description)) > MaxDescriptionChars || strings.ContainsAny(s.Description, "\r\n") {
		e.add(p.topLine("description"), noStep, "description", "The description must be one line of at most %d characters.", MaxDescriptionChars)
	}
	if len(s.Steps) == 0 {
		e.add(p.topLine("steps"), noStep, "", "The pipeline has no steps. Add a step under 'steps:'.")
		return e.done(s)
	}
	if len(s.Steps) > MaxSteps {
		e.add(p.topLine("steps"), noStep, "", "Too many steps (at most %d).", MaxSteps)
	}

	seen := map[string]int{}
	agentBefore := false // an agent step stands before the step being checked
	works, unknown := false, false
	pr := -1 // the first pull_request step
	for i, st := range s.Steps {
		id := st.ID
		switch {
		case id == "":
			e.add(p.stepLine(i, "id"), i, "id", "Step %d has no id. Add: id: code", i+1)
		case !IDPattern.MatchString(id):
			e.add(p.stepLine(i, "id"), i, "id", "The step id '%s' is not valid. Use lowercase letters, digits, '-' or '_', starting with a letter (at most 32 characters).", id)
		default:
			if first, dup := seen[id]; dup {
				e.add(p.stepLine(i, "id"), i, "id", "The step id '%s' is already used by step %d. Ids must be unique.", id, first+1)
			} else {
				seen[id] = i
			}
		}

		if len([]rune(st.Name)) > MaxNameLen {
			e.add(p.stepLine(i, "name"), i, "name", "The step name is too long (at most %d characters).", MaxNameLen)
		}

		switch st.Type {
		case TypePlan, TypeCheck, TypeReviewer:
			works = true
		case TypeAgent:
			works, agentBefore = true, true
		case TypeApproval:
		case TypePullRequest:
			switch {
			case pr >= 0:
				e.add(p.stepLine(i, "type"), i, "type", "Only one pull_request step is allowed.")
			case !agentBefore:
				e.add(p.stepLine(i, "type"), i, "type", "There is no agent step before '%s'. Add one or remove the pull request.", st.Name)
			}
			if pr < 0 {
				pr = i
			}
		case "visual_test":
			e.add(p.stepLine(i, "type"), i, "type", "'visual_test' is not a step type. Use type: check with a prompt and needs: [browser].")
			unknown = true
			continue
		case "":
			e.add(p.stepLine(i, "type"), i, "type", "Step '%s' has no type. Use one of: %s.", id, strings.Join(Types, ", "))
			unknown = true
			continue
		default:
			e.add(p.stepLine(i, "type"), i, "type", "Unknown step type '%s'. Use one of: %s.", st.Type, strings.Join(Types, ", "))
			unknown = true
			continue
		}

		// A step "uses an agent" when it is plan, agent or reviewer, or a check
		// with a prompt (Step.RunsAgent). Those need a profile.
		usesProfile := st.RunsAgent()
		isCheck := st.Type == TypeCheck
		switch {
		case usesProfile && st.Profile == "" && st.Machine != "":
			// "" = opencode on a model machine
		case usesProfile && st.Profile == "" && isCheck:
			e.add(p.stepLine(i, "prompt"), i, "profile", "The check step '%s' has a prompt, so it needs a profile, for example: profile: claude", id)
		case usesProfile && st.Profile == "":
			e.add(p.stepLine(i, "profile"), i, "profile", "The %s step '%s' needs a profile, for example: profile: claude", st.Type, id)
		}
		if st.Component != "" {
			switch {
			case isCheck && !usesProfile:
				e.add(p.stepLine(i, "component"), i, "component", "'component' is used only with a 'prompt'; the check step '%s' has none.", id)
			case !usesProfile:
				e.add(p.stepLine(i, "component"), i, "component", "'component' is only for steps that run an agent; step '%s' is a %s step.", id, st.Type)
			case !SubagentNamePattern.MatchString(st.Component):
				e.add(p.stepLine(i, "component"), i, "component", "'%s' is not a valid component name. Use lowercase letters, digits and '-', starting with a letter.", st.Component)
			}
		}
		if isCheck && !usesProfile {
			// Without a prompt a check is a plain script.
			for _, f := range []struct {
				key string
				set bool
			}{
				{"profile", st.Profile != ""},
				{"model", st.Model != ""},
				{"effort", st.Effort != ""},
				{"skills", len(st.Skills) > 0},
				{"subagents", len(st.Subagents) > 0},
			} {
				if f.set {
					e.add(p.stepLine(i, f.key), i, f.key, "'%s' is used only with a 'prompt'; the check step '%s' has none.", f.key, id)
				}
			}
		}
		if !isCheck && !usesProfile {
			if st.Profile != "" {
				e.add(p.stepLine(i, "profile"), i, "profile", "'profile' is only for plan, agent and reviewer steps; step '%s' is a %s step.", id, st.Type)
			}
			if st.Prompt != "" {
				e.add(p.stepLine(i, "prompt"), i, "prompt", "'prompt' is only for plan, agent and reviewer steps; step '%s' is a %s step.", id, st.Type)
			}
			switch {
			case st.Model != "":
				e.add(p.stepLine(i, "model"), i, "model", "'model' is only for plan, agent and reviewer steps; step '%s' is a %s step.", id, st.Type)
			case st.Effort != "":
				e.add(p.stepLine(i, "effort"), i, "effort", "'effort' is only for plan, agent and reviewer steps; step '%s' is a %s step.", id, st.Type)
			case len(st.Skills) > 0:
				e.add(p.stepLine(i, "skills"), i, "skills", "'skills' is only for plan, agent and reviewer steps; step '%s' is a %s step.", id, st.Type)
			case len(st.Subagents) > 0:
				e.add(p.stepLine(i, "subagents"), i, "subagents", "'subagents' is only for plan, agent and reviewer steps; step '%s' is a %s step.", id, st.Type)
			}
		}
		if st.Type != TypeCheck && st.Run != "" {
			e.add(p.stepLine(i, "run"), i, "run", "'run' is only for check steps; step '%s' is a %s step. Agents and reviewers take a 'prompt'.", id, st.Type)
		}
		if len(st.Run) > MaxRunBytes {
			e.add(p.stepLine(i, "run"), i, "run", "'run' is too long (at most %d KB).", MaxRunBytes>>10)
		}
		// blocking: an error on another type only when it says false, or when
		// the YAML names the key (Normalize puts true on every step).
		if !isCheck && ((st.Blocking != nil && !*st.Blocking) || p.has(i, "blocking")) {
			e.add(p.stepLine(i, "blocking"), i, "blocking", "'blocking' is only for check steps; step '%s' is a %s step.", id, st.Type)
		}
		if st.Browser != nil || p.has(i, "browser") {
			switch {
			case !st.RunsAgent():
				e.add(p.stepLine(i, "browser"), i, "browser", "'browser' is only for steps that run an agent; step '%s' is a %s step.", id, st.Type)
			case st.Browser != nil && !*st.Browser && slices.Contains(st.Needs, "browser"):
				e.add(p.stepLine(i, "browser"), i, "browser", "'browser: false' and 'needs: [browser]' cannot be used together on step '%s'. Remove one of them.", id)
			}
		}
		if isCheck && st.Blocking != nil && !*st.Blocking && st.OnFail != nil {
			e.add(p.stepLine(i, "on_fail"), i, "on_fail", "The step '%s' only reports (blocking: false), so 'on_fail' has no effect. Remove one of them.", id)
		}
		if st.Worker != "" && len([]rune(st.Worker)) > MaxWorkerNameLen {
			e.add(p.stepLine(i, "worker"), i, "worker", "The worker name is too long (at most %d characters).", MaxWorkerNameLen)
		}
		if st.Machine != "" {
			machineRules(&e, p, i, st, usesProfile)
		}
		if st.Machine == "" && st.Model != "" && !ModelPattern.MatchString(st.Model) {
			e.add(p.stepLine(i, "model"), i, "model", "'%s' is not a valid model name. Use letters, digits and . _ : / [ ] - (at most 100 characters), or remove the line to use the component's model.", st.Model)
		}
		if st.Asks != "" {
			switch {
			case !slices.Contains(AsksValues, st.Asks):
				e.add(p.stepLine(i, "asks"), i, "asks", "asks must be one of: %s (not '%s').", strings.Join(AsksValues, ", "), st.Asks)
			case st.Type != TypePlan && st.Type != TypeAgent:
				e.add(p.stepLine(i, "asks"), i, "asks", "'asks' is only for plan and agent steps; step '%s' is a %s step.", id, st.Type)
			}
		}
		if st.Effort != "" && !slices.Contains(Efforts, st.Effort) {
			e.add(p.stepLine(i, "effort"), i, "effort", "effort must be one of: %s (not '%s').", strings.Join(Efforts, ", "), st.Effort)
		}
		if len(st.Skills) > MaxSkills {
			e.add(p.stepLine(i, "skills"), i, "skills", "At most %d skills per step.", MaxSkills)
		}
		for j, sk := range st.Skills {
			switch {
			case !SkillNamePattern.MatchString(sk):
				e.add(p.stepLine(i, "skills"), i, "skills", "'%s' is not a valid skill name. Use lowercase letters, digits and '-', starting with a letter.", sk)
			case slices.Contains(st.Skills[:j], sk):
				e.add(p.stepLine(i, "skills"), i, "skills", "The skill '%s' is listed twice.", sk)
			}
		}
		if len(st.Subagents) > MaxSubagents {
			e.add(p.stepLine(i, "subagents"), i, "subagents", "At most %d helpers per step.", MaxSubagents)
		}
		for j, sa := range st.Subagents {
			switch {
			case !SubagentNamePattern.MatchString(sa):
				e.add(p.stepLine(i, "subagents"), i, "subagents", "'%s' is not a valid helper name. Use lowercase letters, digits and '-', starting with a letter.", sa)
			case slices.Contains(st.Subagents[:j], sa):
				e.add(p.stepLine(i, "subagents"), i, "subagents", "The helper '%s' is listed twice.", sa)
			}
		}

		runs := st.Type == TypePlan || st.Type == TypeAgent || st.Type == TypeCheck || st.Type == TypeReviewer
		if st.Slots == slotsBelowOne {
			e.add(p.stepLine(i, "slots"), i, "slots", "slots must be 1 or more, or 'all' for the whole worker.")
		} else if st.Slots != SlotsWholeWorker && (st.Slots < 1 || st.Slots > MaxSlots) {
			e.add(p.stepLine(i, "slots"), i, "slots", "slots must be a whole number from 1 to %d, or 'all' for the whole worker.", MaxSlots)
		} else if !runs && st.Slots != 1 {
			e.add(p.stepLine(i, "slots"), i, "slots", "'slots' cannot be set on a %s step.", st.Type)
		}
		if len(st.Secrets) > 0 && !runs {
			e.add(p.stepLine(i, "secrets"), i, "secrets", "'secrets' cannot be set on a %s step.", st.Type)
		}
		if len(st.Needs) > 0 && st.Type == TypeApproval {
			e.add(p.stepLine(i, "needs"), i, "needs", "'needs' cannot be set on an approval step.")
		}
		for _, nd := range st.Needs {
			if !needPattern.MatchString(nd) {
				e.add(p.stepLine(i, "needs"), i, "needs", "'%s' is not a valid capability name in 'needs' (for example: docker).", nd)
			}
		}
		for _, sec := range st.Secrets {
			if !SecretNamePattern.MatchString(sec) {
				e.add(p.stepLine(i, "secrets"), i, "secrets", "'%s' is not a valid secret name. Use capital letters, digits and '_' (for example: STRIPE_TEST_KEY).", sec)
			}
		}

		if st.OnFail != nil {
			switch {
			case p.has(i, "on_reject") && st.Type != TypeReviewer:
				e.add(p.stepLine(i, "on_reject"), i, "on_reject", "'on_reject' is for review steps. A check step uses 'on_fail'.")
			case p.has(i, "on_fail") && st.Type == TypeReviewer:
				e.add(p.stepLine(i, "on_fail"), i, "on_fail", "'on_fail' is for check steps. A review step uses 'on_reject'.")
			case st.Type != TypeCheck && st.Type != TypeReviewer:
				e.add(p.stepLine(i, "on_fail"), i, "on_fail", "'on_fail' is only for check steps (and 'on_reject' for review steps).")
			}
			if st.Type == TypeCheck || st.Type == TypeReviewer {
				validateOnFail(&e, p, s, i, st, pr)
			}
		}
	}

	if !works && !unknown {
		e.add(p.topLine("steps"), noStep, "", "The pipeline needs at least one step that does work: plan, agent, check or reviewer.")
	}
	return e.done(s)
}

// onFailKey is the YAML key of the way back of a step.
func onFailKey(st Step) string {
	if st.Type == TypeReviewer {
		return "on_reject"
	}
	return "on_fail"
}

// validateOnFail checks the way back of a check or reviewer step. pr is the
// first pull_request step before it, or -1.
func validateOnFail(e *errs, p *positions, s Spec, i int, st Step, pr int) {
	key := onFailKey(st)
	add := func(sub, format string, a ...any) {
		written := key // the text may use the other key; that is an error of its own
		if other := "on_fail"; p.has(i, other) && key != other {
			written = other
		} else if other := "on_reject"; p.has(i, other) && key != other {
			written = other
		}
		e.add(p.stepLine(i, written+sub), i, key, format, a...)
	}
	if st.OnFail.Goto == "" {
		add("", "'%s' needs a 'goto' naming an earlier agent step, for example: {goto: code, max: 3}", key)
	} else {
		j := s.Index(st.OnFail.Goto)
		switch {
		case j < 0:
			add(".goto", "'goto: %s' does not match any step id.", st.OnFail.Goto)
		case j >= i:
			add(".goto", "'goto: %s' must name an earlier step; step '%s' comes first.", st.OnFail.Goto, st.ID)
		case s.Steps[j].Type != TypeAgent:
			add(".goto", "'goto: %s' names a %s step; it must name an agent step.", st.OnFail.Goto, s.Steps[j].Type)
		case j < pr:
			add(".goto", "'goto: %s' is before the pull request. A step after the pull request cannot send the task back across it.", st.OnFail.Goto)
		}
	}
	if st.OnFail.Max < 1 || st.OnFail.Max > MaxLoops {
		add(".max", "'max' must be a whole number from 1 to %d.", MaxLoops)
	}
}

func sorted(l []Error) []Error {
	sort.SliceStable(l, func(a, b int) bool { return l[a].Line < l[b].Line })
	return l
}

// machineRules checks the fields that go with Step.Machine (a model machine).
func machineRules(e *errs, p *positions, i int, st Step, usesProfile bool) {
	id := st.ID
	if !usesProfile {
		e.add(p.stepLine(i, "machine"), i, "machine", "'machine' is only for steps that run an agent; step '%s' does not.", id)
		return
	}
	if len([]rune(st.Machine)) > MaxWorkerNameLen {
		e.add(p.stepLine(i, "machine"), i, "machine", "The machine name is too long (at most %d characters).", MaxWorkerNameLen)
	}
	switch {
	case st.Model == "":
		e.add(p.stepLine(i, "model"), i, "model", "The step '%s' runs on the machine '%s', so it needs a model, for example: model: qwen3-30b", id, st.Machine)
	case !MachineModelPattern.MatchString(st.Model):
		e.add(p.stepLine(i, "model"), i, "model", "'%s' is not a valid model name. Use letters, digits and . _ : / @ + - (at most 128 characters).", st.Model)
	}
	if st.Profile != "" && !slices.Contains(MachineProfiles, st.Profile) {
		e.add(p.stepLine(i, "profile"), i, "profile", "With a machine the profile must be one of: %s (not '%s'). Leave it out for opencode.", strings.Join(MachineProfiles, ", "), st.Profile)
	}
	if len(st.Subagents) > 0 {
		e.add(p.stepLine(i, "subagents"), i, "subagents", "'subagents' cannot be set on a step that runs on a machine ('%s').", st.Machine)
	}
}
