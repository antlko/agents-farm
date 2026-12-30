package pipeline

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// unsupported keys and their specific messages (spec section 4).
var unsupportedKeys = map[string]string{
	"visual_test": "'visual_test' is not supported in this version.",
	"output":      "'output' is not supported in this version.",
	"when":        "'when' (conditional steps) is not supported in this version.",
	"project":     "'project' is not set in the pipeline. Choose the project when you create a task.",
	"nodes":       "'nodes' is not set in the pipeline. Choose workers in the project settings, or pick one worker when you create a task.",
}

var stepKeys = []string{"id", "type", "component", "name", "profile", "worker", "machine", "prompt", "run", "slots", "needs", "secrets", "model", "effort", "asks", "skills", "subagents", "blocking", "browser", "on_fail", "on_reject"}
var topKeys = []string{"name", "description", "on_node_lost", "steps"}

var yamlLineRe = regexp.MustCompile(`line (\d+): (.*)`)

type pair struct{ key, val *yaml.Node }

type parser struct {
	e   errs
	pos positions
	// where the parser is now: the step index (noStep = outside the steps) and
	// the YAML key it is reading, for the errors it adds
	step int
	key  string
}

// add records an error at the place the parser is reading.
func (p *parser) add(line int, format string, a ...any) {
	p.e.add(line, p.step, p.key, format, a...)
}

// Parse decodes pipeline YAML strictly: unknown keys, wrong value types and
// every rule of the pipeline produce an Error with a line number. When there
// are errors the returned Spec is nil.
func Parse(src string) (*Spec, []Error) {
	spec, errs := Read(src)
	if len(errs) > 0 {
		return nil, errs
	}
	return spec, nil
}

// Read is Parse for a text that may break rules: the spec is not nil whenever
// the text is readable, that is valid YAML with known keys, the right types and
// an id of its own for every step. The errors are the same as Parse's.
func Read(src string) (*Spec, []Error) {
	raw, _, errs := read(src)
	if raw == nil {
		return nil, errs
	}
	return raw.outward(), errs
}

// slotsBelowOne stands for a `slots` number below 1 inside this package: a Spec
// has no value for it (0 is "not set" and -1 is the whole worker). Read and
// ApplySpec report the error and give 0, so that a form shows that the step has
// no valid number, and ApplySpec leaves the text alone until the form sets one.
const slotsBelowOne = -2

// outward is a copy of the spec as the callers of this package see it.
func (s Spec) outward() *Spec {
	out := s.Normalize()
	for i := range out.Steps {
		if out.Steps[i].Slots == slotsBelowOne {
			out.Steps[i].Slots = 0
		}
	}
	return &out
}

// read is Read before the last step: a text that sets slots below 1 keeps
// slotsBelowOne, so that ApplySpec sees that the text differs from a wanted 1.
func read(src string) (*Spec, *positions, []Error) {
	if len(src) > MaxYAMLBytes {
		return nil, nil, []Error{{Line: 1, Message: fmt.Sprintf("The pipeline is too large (at most %d KB).", MaxYAMLBytes>>10)}}
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil, []Error{{Line: 1, Message: "The pipeline is empty. Start from the Default pipeline."}}
		}
		return nil, nil, []Error{yamlError(err, src)}
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, nil, []Error{{Line: extra.Line, Message: "Only one YAML document is allowed. Remove the extra '---' section."}}
	} else if !errors.Is(err, io.EOF) {
		return nil, nil, []Error{yamlError(err, src)}
	}
	root := doc.Content[0]

	p := &parser{pos: positions{top: map[string]int{}}, step: noStep}
	spec := p.top(root)
	if len(p.e.list) > 0 {
		// Semantic rules run only on a structurally sound document so one
		// typo does not bury the user in follow-up errors.
		return nil, &p.pos, p.e.done(spec)
	}
	n := spec.Normalize()
	errs := validate(n, &p.pos)
	seen := map[string]bool{}
	for _, st := range n.Steps {
		if st.ID == "" || seen[st.ID] {
			return nil, &p.pos, errs
		}
		seen[st.ID] = true
	}
	return &n, &p.pos, errs
}

// Locate fills in the line of errors that were found without the text (a check
// against the database, for example): the line of the step's key, else the
// step's first line. Errors that have a line, or whose step is not in the text,
// stay as they are. The result is in line order.
func Locate(src string, list []Error) []Error {
	out := append([]Error{}, list...)
	spec, pos, _ := read(src)
	if spec == nil {
		return out
	}
	for i := range out {
		if j := spec.Index(out[i].Step); out[i].Line == 0 && j >= 0 {
			out[i].Line = pos.stepLine(j, out[i].Field)
		}
	}
	return sorted(out)
}

func yamlError(err error, src string) Error {
	line, msg := YAMLProblem(err, src)
	return Error{Line: line, Message: "Invalid YAML: " + msg}
}

// yamlParserMessage matches the errors that the YAML library's parser reports
// (not its scanner): it numbers their lines from 0.
var yamlParserMessage = regexp.MustCompile(`^did not find expected (<|node content|'-' indicator|key$|',' or)`)

// YAMLProblem returns the line of src (from 1) and the message of an error of the
// YAML library.
func YAMLProblem(err error, src string) (line int, msg string) {
	line, msg = 1, strings.TrimPrefix(err.Error(), "yaml: ")
	if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
		line, _ = strconv.Atoi(m[1])
		msg = m[2]
		if yamlParserMessage.MatchString(msg) {
			line++
		}
	}
	return max(min(line, len(splitLines(src))), 1), msg
}

// pairs lists a mapping's entries and reports duplicate keys.
func (p *parser) pairs(n *yaml.Node, where string) []pair {
	if n.Kind == yaml.AliasNode {
		p.add(n.Line, "Anchors and aliases are not supported in a pipeline.")
		return nil
	}
	if n.Kind != yaml.MappingNode {
		p.add(n.Line, "%s must be a mapping of 'key: value' lines.", where)
		return nil
	}
	var out []pair
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			p.add(k.Line, "Keys must be plain words.")
			continue
		}
		if seen[k.Value] {
			p.add(k.Line, "The key '%s' appears twice. Keep one.", k.Value)
			continue
		}
		seen[k.Value] = true
		out = append(out, pair{k, v})
	}
	return out
}

func (p *parser) unknownKey(k *yaml.Node, allowed []string) {
	defer func(key string) { p.key = key }(p.key)
	if p.step != noStep && p.key == "" {
		p.key = k.Value
	}
	if k.Value == "skill" {
		p.add(k.Line, "\"skill\" is not a field. Use skills: [name].")
		return
	}
	if msg, ok := unsupportedKeys[k.Value]; ok {
		p.add(k.Line, "%s", msg)
		return
	}
	p.add(k.Line, "Unknown key '%s'. Allowed here: %s.", k.Value, strings.Join(allowed, ", "))
}

// text reads a string scalar. Quoted numbers count as text. A key with no value
// is an empty text (the rules say what is missing), or an error of the text
// itself when allowEmpty is false.
func (p *parser) text(n *yaml.Node, key string, allowEmpty bool) (string, bool) {
	if n.Kind != yaml.ScalarNode || (n.ShortTag() != "!!str" && n.ShortTag() != "!!null") {
		if n.Kind == yaml.ScalarNode && (n.ShortTag() == "!!int" || n.ShortTag() == "!!float" || n.ShortTag() == "!!bool") {
			return n.Value, true // `id: 1` and `run: true` are read as their text
		}
		p.add(n.Line, "'%s' must be text.", key)
		return "", false
	}
	if n.ShortTag() == "!!null" {
		if !allowEmpty {
			p.add(n.Line, "'%s' is empty. Give it a value.", key)
			return "", false
		}
		return "", true
	}
	return n.Value, true
}

func (p *parser) stringList(n *yaml.Node, key string) []string {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		return []string{}
	}
	if n.Kind != yaml.SequenceNode {
		p.add(n.Line, "'%s' must be a list, for example: %s: [A, B]", key, key)
		return nil
	}
	out := []string{}
	for _, it := range n.Content {
		if s, ok := p.text(it, key, false); ok {
			out = append(out, s)
		}
	}
	return out
}

func (p *parser) top(n *yaml.Node) Spec {
	var s Spec
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		p.add(1, "The pipeline is empty. Start from the Default pipeline.")
		return s
	}
	for _, kv := range p.pairs(n, "The pipeline") {
		k, v := kv.key, kv.val
		p.pos.top[k.Value] = k.Line
		p.key = ""
		if k.Value == "name" || k.Value == "description" || k.Value == "on_node_lost" {
			p.key = k.Value
		}
		switch k.Value {
		case "name":
			s.Name, _ = p.text(v, "name", true)
		case "description":
			s.Description, _ = p.text(v, "description", true)
		case "on_node_lost":
			s.OnNodeLost, _ = p.text(v, "on_node_lost", true)
		case "steps":
			s.Steps = p.steps(v)
		default:
			p.unknownKey(k, topKeys)
		}
	}
	p.key = ""
	if _, ok := p.pos.top["steps"]; !ok && len(p.e.list) == 0 {
		p.add(n.Line, "The pipeline has no 'steps:' list.")
	}
	return s
}

func (p *parser) steps(n *yaml.Node) []Step {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		return []Step{} // `steps:` with nothing after it: the rules ask for a step
	}
	if n.Kind != yaml.SequenceNode {
		p.add(n.Line, "'steps' must be a list. Start each step with '- '.")
		return nil
	}
	out := make([]Step, 0, len(n.Content))
	for i, sn := range n.Content {
		p.step, p.key = i, ""
		out = append(out, p.readStep(sn))
	}
	p.step, p.key = noStep, ""
	return out
}

func (p *parser) readStep(n *yaml.Node) Step {
	st := Step{Slots: 1, Needs: []string{}, Secrets: []string{}, Skills: []string{}, Subagents: []string{}}
	fields := map[string]int{}
	p.pos.step = append(p.pos.step, n.Line)
	p.pos.field = append(p.pos.field, fields)
	for _, kv := range p.pairs(n, "A step") {
		k, v := kv.key, kv.val
		fields[k.Value] = k.Line
		p.key = k.Value
		switch k.Value {
		case "id":
			st.ID, _ = p.text(v, "id", false)
		case "type":
			st.Type, _ = p.text(v, "type", true)
		case "component":
			st.Component, _ = p.text(v, "component", true)
		case "name":
			st.Name, _ = p.text(v, "name", true)
		case "profile":
			st.Profile, _ = p.text(v, "profile", true)
		case "worker":
			st.Worker, _ = p.text(v, "worker", true)
		case "machine":
			st.Machine, _ = p.text(v, "machine", true)
		case "prompt":
			st.Prompt, _ = p.text(v, "prompt", true)
		case "run":
			st.Run, _ = p.text(v, "run", true)
		case "slots":
			st.Slots = p.slots(v)
		case "needs":
			st.Needs = p.stringList(v, "needs")
		case "secrets":
			st.Secrets = p.stringList(v, "secrets")
		case "model":
			st.Model, _ = p.text(v, "model", true)
		case "effort":
			st.Effort, _ = p.text(v, "effort", true)
		case "asks":
			st.Asks, _ = p.text(v, "asks", true)
		case "skills":
			st.Skills = p.stringList(v, "skills")
		case "subagents":
			st.Subagents = p.stringList(v, "subagents")
		case "blocking":
			var b bool
			if v.Kind == yaml.ScalarNode && v.ShortTag() == "!!bool" && v.Decode(&b) == nil {
				st.Blocking = &b
			} else {
				p.add(v.Line, "'blocking' must be true or false.")
			}
		case "browser":
			var b bool
			if v.Kind == yaml.ScalarNode && v.ShortTag() == "!!bool" && v.Decode(&b) == nil {
				st.Browser = &b
			} else {
				p.add(v.Line, "'browser' must be true or false.")
			}
		case "on_fail", "on_reject":
			if st.OnFail != nil {
				p.add(k.Line, "Use either 'on_fail' (check) or 'on_reject' (review), not both.")
				continue
			}
			st.OnFail = p.onFail(k, v, fields)
		default:
			p.unknownKey(k, stepKeys)
		}
	}
	return st
}

func (p *parser) slots(n *yaml.Node) int {
	if n.Kind == yaml.ScalarNode {
		if n.ShortTag() == "!!int" {
			if v, err := strconv.Atoi(n.Value); err == nil {
				if v < 1 {
					return slotsBelowOne // validate reports it
				}
				return v
			}
		}
		if n.ShortTag() == "!!str" && n.Value == "all" {
			return SlotsWholeWorker
		}
	}
	p.add(n.Line, "slots must be a whole number from 1 to %d, or 'all' for the whole worker.", MaxSlots)
	return 1
}

// onFail reads on_fail/on_reject. Whether the key suits the step type is
// checked by validate.
func (p *parser) onFail(k, v *yaml.Node, fields map[string]int) *OnFail {
	of := &OnFail{}
	fields[k.Value+".goto"] = v.Line
	fields[k.Value+".max"] = v.Line
	for _, kv := range p.pairs(v, "'"+k.Value+"'") {
		fields[k.Value+"."+kv.key.Value] = kv.key.Line
		switch kv.key.Value {
		case "goto":
			of.Goto, _ = p.text(kv.val, "goto", true)
		case "max":
			if kv.val.Kind == yaml.ScalarNode && kv.val.ShortTag() == "!!int" {
				of.Max, _ = strconv.Atoi(kv.val.Value)
			} else {
				p.add(kv.val.Line, "'max' must be a whole number from 1 to %d.", MaxLoops)
				of.Max = 1
			}
		default:
			p.unknownKey(kv.key, []string{"goto", "max"})
		}
	}
	return of
}
