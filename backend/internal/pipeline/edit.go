package pipeline

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// CannotEditMessage is the text of the one error ApplySpec returns when the
// YAML cannot be changed from the form (the API answers 422 cannot_edit).
const CannotEditMessage = "This YAML cannot be edited from the form. Edit the text instead."

// IsCannotEdit reports whether errs is the "cannot edit from the form" answer.
func IsCannotEdit(errs []Error) bool {
	return len(errs) == 1 && errs[0].Line == 0 && errs[0].Message == CannotEditMessage
}

func cannotEdit(src string) (string, *Spec, []Error) {
	return src, nil, []Error{{Line: 0, Message: CannotEditMessage}}
}

// ApplySpec returns src changed so that it means want, touching only what
// differs (spec round 2, 5.8):
//
//   - an unchanged step keeps its bytes, a moved step moves as a block (its own
//     lines, the comment lines directly above it and the blank lines after it),
//     a removed step's block is dropped;
//   - a changed step has only its changed keys set, added or deleted on its
//     yaml.Node, and that one node is encoded in place of its lines;
//   - `name`, `description` and `on_node_lost` replace only the value on their
//     line.
//
// Neither src nor want has to follow the rules of a pipeline (round 3): src has
// to be readable (see Read), and want is written whenever it can be encoded.
// The answer is the new text, the spec it means, and the rule errors of that
// text with their lines. spec is nil when nothing was written: src is then
// returned as it is, and errs say why src cannot be read, or hold the single
// error CannotEditMessage (see IsCannotEdit) when the result would not mean
// want or two steps share a line. There is no fallback that encodes the whole
// document: that loses blank lines and moves comments.
//
// Slots 0 in want is "not set", which means 1, with one exception: Read gives 0
// for a number below 1 in the text, so for such a step 0 leaves the text alone.
func ApplySpec(src string, want Spec) (out string, spec *Spec, errs []Error) {
	cur, _, errs := read(src)
	if cur == nil {
		return src, nil, errs
	}
	w := want.Normalize()
	match := matchSteps(cur.Steps, w.Steps)
	for j, m := range match {
		if want.Steps[j].Slots == 0 && m >= 0 && cur.Steps[m].Slots == slotsBelowOne {
			w.Steps[j].Slots = slotsBelowOne
		}
	}
	if specKey(*cur) == specKey(w) {
		return src, cur.outward(), errs
	}
	crlf := strings.Contains(src, "\r\n")
	work := src
	if crlf {
		work = strings.ReplaceAll(src, "\r\n", "\n")
	}
	trailingNL := strings.HasSuffix(work, "\n")

	lines := splitLines(work)
	if stepsKey(*cur) != stepsKey(w) {
		var ok bool
		if lines, ok = applySteps(lines, *cur, w, match); !ok {
			return cannotEdit(src)
		}
	}
	if cur.Name != w.Name || cur.Description != w.Description || cur.OnNodeLost != w.OnNodeLost {
		var ok bool
		if lines, ok = applyTop(lines, *cur, w); !ok {
			return cannotEdit(src)
		}
	}
	out = strings.Join(lines, "\n")
	if trailingNL {
		out += "\n"
	}
	for j := range w.Steps {
		if w.Steps[j].Slots < SlotsWholeWorker {
			w.Steps[j].Slots = slotsBelowOne // the number was written, reading tells only this
		}
	}
	got, _, gotErrs := read(out)
	if got == nil || specKey(*got) != specKey(w) {
		return cannotEdit(src)
	}
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return out, got.outward(), gotErrs
}

func specKey(s Spec) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func stepsKey(s Spec) string {
	b, _ := json.Marshal(s.Steps)
	return string(b)
}

func stepKey(s Step) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ---- steps ----

type block struct {
	head, tailEnd int // 1-based inclusive: comment lines above, step, blank lines after
	it            item
}

// matchSteps finds the step of cur that every wanted step was (-1 = it is new):
// by id, and what is left by position, when as many are left on both sides (a
// renamed id).
func matchSteps(cur, want []Step) []int {
	oldByID := map[string]int{}
	for i, st := range cur {
		oldByID[st.ID] = i
	}
	match := make([]int, len(want))
	usedOld := make([]bool, len(cur))
	var newIdx []int
	for j, st := range want {
		if m, ok := oldByID[st.ID]; ok {
			match[j] = m
			usedOld[m] = true
		} else {
			match[j] = -1
			newIdx = append(newIdx, j)
		}
	}
	var freeOld []int
	for i := range cur {
		if !usedOld[i] {
			freeOld = append(freeOld, i)
		}
	}
	if len(freeOld) == len(newIdx) {
		for k, j := range newIdx {
			match[j] = freeOld[k]
		}
	}
	return match
}

// applySteps writes the wanted steps; match is matchSteps of both.
func applySteps(lines []string, cur, want Spec, match []int) ([]string, bool) {
	text := strings.Join(lines, "\n") + "\n"
	lay := layoutOf(text)
	if lay == nil || len(lay.items) != len(cur.Steps) {
		return nil, false
	}
	if len(cur.Steps) == 0 {
		return firstSteps(lines, lay, want)
	}
	stepsLine := lay.steps.Line
	for i, k := range lay.root.Content {
		if i%2 == 0 && k.Value == "steps" {
			stepsLine = k.Line
		}
	}
	// the layout is only reliable when every step has lines of its own
	prevEnd := stepsLine
	for _, it := range lay.items {
		if it.start <= prevEnd || it.end < it.start {
			return nil, false
		}
		prevEnd = it.end
	}

	blocks := make([]block, len(lay.items))
	prevEnd = stepsLine
	for i, it := range lay.items {
		h := it.start
		for h-1 > prevEnd && isComment(lay.lines[h-2]) {
			h--
		}
		blocks[i] = block{head: h, it: it}
		prevEnd = it.end
	}
	for i := range blocks {
		if i+1 < len(blocks) {
			blocks[i].tailEnd = blocks[i+1].head - 1
			continue
		}
		j := blocks[i].it.end
		for j < lay.areaEnd && isBlank(lay.lines[j]) {
			j++
		}
		blocks[i].tailEnd = j
	}

	var out []string
	out = append(out, lines[:blocks[0].head-1]...)
	if len(want.Steps) == 0 {
		// the list becomes empty: `steps:` alone would mean "no value"
		line := out[stepsLine-1]
		i := strings.Index(line, "steps:")
		if i < 0 || strings.TrimSpace(stripComment(line[i+len("steps:"):])) != "" {
			return nil, false
		}
		out[stepsLine-1] = line[:i] + "steps: []" + line[i+len("steps:"):]
	}
	// A removed step takes its comment lines above and the blank lines after it
	// with it; a stray note after it (a comment that is not directly above the
	// next step) is kept, after the nearest step before it that stays.
	keptOld := make([]bool, len(blocks))
	for _, m := range match {
		if m >= 0 {
			keptOld[m] = true
		}
	}
	stray := make([][]string, len(blocks)+1) // index i+1 = after old block i, 0 = before all
	for i, bl := range blocks {
		if keptOld[i] {
			continue
		}
		k := bl.it.end
		for k < bl.tailEnd && isBlank(lines[k]) {
			k++
		}
		if k >= bl.tailEnd {
			continue
		}
		at := 0
		for p := i - 1; p >= 0; p-- {
			if keptOld[p] {
				at = p + 1
				break
			}
		}
		stray[at] = append(stray[at], lines[k:bl.tailEnd]...)
	}
	out = append(out, stray[0]...)
	for j, ws := range want.Steps {
		m := match[j]
		if m >= 0 {
			b := blocks[m]
			cs := cur.Steps[m]
			if stepKey(cs) == stepKey(ws) {
				out = append(out, lines[b.head-1:b.tailEnd]...)
				out = append(out, stray[m+1]...)
				continue
			}
			prefix := dashIndent(lines[b.it.start-1])
			if prefix == nil {
				return nil, false
			}
			node := b.it.node
			prepareForEncode(node)
			patchStep(node, cs, ws)
			enc, ok := encodeItem(node, *prefix)
			if !ok {
				return nil, false
			}
			out = append(out, lines[b.head-1:b.it.start-1]...)
			out = append(out, enc...)
			out = append(out, lines[b.it.end:b.tailEnd]...)
			out = append(out, stray[m+1]...)
			continue
		}
		// a new step, written like its neighbour
		flow, prefix := false, "  "
		ref := -1
		for k := j - 1; k >= 0 && ref < 0; k-- {
			ref = match[k]
		}
		for k := j + 1; k < len(match) && ref < 0; k++ {
			ref = match[k]
		}
		if ref >= 0 {
			flow = blocks[ref].it.flow
			if p := dashIndent(lines[blocks[ref].it.start-1]); p != nil {
				prefix = *p
			}
		}
		enc, ok := encodeItem(newStepNode(ws, flow), prefix)
		if !ok {
			return nil, false
		}
		out = append(out, enc...)
	}
	out = append(out, lines[blocks[len(blocks)-1].tailEnd:]...)
	return out, true
}

// firstSteps writes steps into a pipeline whose list is empty. That is only
// possible when the list is written on one line, as `steps: []` or as `steps:`
// with nothing after it.
func firstSteps(lines []string, lay *layout, want Spec) ([]string, bool) {
	at := lay.steps.Line - 1
	i := strings.Index(lines[at], "steps:")
	if i != 0 {
		return nil, false
	}
	line := lines[at]
	if lay.steps.Kind == yaml.SequenceNode {
		rest := strings.TrimLeft(line[len("steps:"):], " ")
		if !strings.HasPrefix(rest, "[]") {
			return nil, false
		}
		line = strings.TrimRight("steps:"+rest[len("[]"):], " ")
	} else if strings.TrimSpace(stripComment(line[len("steps:"):])) != "" {
		return nil, false // `steps: null` or `steps: ~`
	}
	out := append(append([]string{}, lines[:at]...), line)
	for _, ws := range want.Steps {
		enc, ok := encodeItem(newStepNode(ws, false), "  ")
		if !ok {
			return nil, false
		}
		out = append(out, enc...)
	}
	return append(out, lines[at+1:]...), true
}

// dashIndent returns the text before the `-` that opens a list item.
func dashIndent(line string) *string {
	i := strings.Index(line, "-")
	if i < 0 || strings.TrimSpace(line[:i]) != "" {
		return nil
	}
	p := line[:i]
	return &p
}

// prepareForEncode drops the comments the encoder would write twice: the head
// comment (its lines stay in the text above the step) and the foot comments at
// the end of the step (their lines stay in the text below it).
func prepareForEncode(n *yaml.Node) {
	n.HeadComment = ""
	clearFoot(n)
}

func clearFoot(n *yaml.Node) {
	n.FootComment = ""
	switch n.Kind {
	case yaml.MappingNode:
		if len(n.Content) >= 2 {
			k, v := n.Content[len(n.Content)-2], n.Content[len(n.Content)-1]
			k.FootComment = ""
			clearFoot(v)
		}
	case yaml.SequenceNode:
		if len(n.Content) > 0 {
			clearFoot(n.Content[len(n.Content)-1])
		}
	}
}

// encodeItem writes one list item (`- key: value ...`) with the given indent in
// front of every line.
func encodeItem(n *yaml.Node, prefix string) ([]string, bool) {
	wrap := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{n}}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(wrap); err != nil {
		return nil, false
	}
	if err := enc.Close(); err != nil {
		return nil, false
	}
	var out []string
	for _, l := range strings.Split(strings.TrimRight(b.String(), "\n"), "\n") {
		if l == "" {
			out = append(out, "")
		} else {
			out = append(out, prefix+l)
		}
	}
	return out, true
}

// keyOrder is the order keys are written in when a step gets a new one.
var keyOrder = []string{"id", "type", "component", "name", "profile", "worker", "machine", "prompt", "run", "slots", "needs", "secrets", "model", "effort", "asks", "skills", "subagents", "blocking", "browser", "on_fail"}

func keyRank(k string) int {
	if k == "on_reject" {
		k = "on_fail"
	}
	for i, o := range keyOrder {
		if o == k {
			return i
		}
	}
	return len(keyOrder)
}

func strNode(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if s == "" {
		n.Style = yaml.DoubleQuotedStyle
	} else if strings.Contains(s, "\n") {
		n.Style = multilineStyle(s)
	}
	return n
}

// multilineStyle is how a text with a line break is written: as a `|` block, or
// in double quotes when a block would not read back as the same text. That is so
// for blank lines at the end (they belong to the step's surroundings, see
// encodeItem), for a tab at the start and for the other characters that YAML
// reads as a line break.
func multilineStyle(s string) yaml.Style {
	if s == "\n" || strings.HasSuffix(s, "\n\n") || strings.HasPrefix(s, "\t") || strings.ContainsAny(s, "\r\u0085\u2028\u2029") {
		return yaml.DoubleQuotedStyle
	}
	return yaml.LiteralStyle
}

func listNode(items []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, s := range items {
		n.Content = append(n.Content, strNode(s))
	}
	return n
}

func slotsNode(v int) *yaml.Node {
	if v == SlotsWholeWorker {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "all"}
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(v)}
}

func boolNode(v bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(v)}
}

func onFailNode(o OnFail) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle, Content: []*yaml.Node{
		strNode("goto"), strNode(o.Goto),
		strNode("max"), {Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(o.Max)},
	}}
}

// mapper edits one mapping node.
type mapper struct {
	n       *yaml.Node
	restyle bool // a value with a line break needs block style
}

func (m *mapper) index(key string) int {
	for i := 0; i+1 < len(m.n.Content); i += 2 {
		if m.n.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func hasNewline(v *yaml.Node) bool {
	return v.Kind == yaml.ScalarNode && strings.Contains(v.Value, "\n")
}

// set replaces the value of key, keeping the comments and style of the old
// value where they still fit, or inserts the key in the usual order.
func (m *mapper) set(key string, v *yaml.Node) {
	if hasNewline(v) {
		m.restyle = true
	}
	if i := m.index(key); i >= 0 {
		old := m.n.Content[i+1]
		switch {
		case old.Kind == yaml.ScalarNode && v.Kind == yaml.ScalarNode:
			old.Value, old.Tag = v.Value, v.Tag
			switch {
			case strings.Contains(v.Value, "\n"):
				old.Style = multilineStyle(v.Value)
			case v.Value == "" && old.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0:
				old.Style = yaml.DoubleQuotedStyle
			case old.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
				old.Style = v.Style
			case v.Tag != "!!str":
				old.Style = 0
			}
			return
		case old.Kind == yaml.SequenceNode && v.Kind == yaml.SequenceNode:
			old.Content = v.Content
			return
		}
		v.HeadComment, v.LineComment, v.FootComment = old.HeadComment, old.LineComment, old.FootComment
		m.n.Content[i+1] = v
		return
	}
	at := 0
	for i := 0; i+1 < len(m.n.Content); i += 2 {
		if keyRank(m.n.Content[i].Value) < keyRank(key) {
			at = i + 2
		}
	}
	m.n.Content = append(m.n.Content[:at], append([]*yaml.Node{strNode(key), v}, m.n.Content[at:]...)...)
}

func (m *mapper) del(key string) {
	if i := m.index(key); i >= 0 {
		m.n.Content = append(m.n.Content[:i], m.n.Content[i+2:]...)
	}
}

func (m *mapper) finish() {
	if !m.restyle || m.n.Style&yaml.FlowStyle == 0 {
		return
	}
	m.n.Style &^= yaml.FlowStyle
	// a flow step's trailing comment would vanish: move it above the step
	if m.n.LineComment != "" {
		if m.n.HeadComment != "" {
			m.n.HeadComment += "\n"
		}
		m.n.HeadComment += m.n.LineComment
		m.n.LineComment = ""
	}
}

func sameList(a, b []string) bool { return strings.Join(a, "\x00") == strings.Join(b, "\x00") }

// patchStep sets, adds or deletes only the keys whose value differs between
// cs (what the YAML says now) and ws (what is wanted).
func patchStep(n *yaml.Node, cs, ws Step) {
	m := &mapper{n: n}
	if cs.ID != ws.ID {
		m.set("id", strNode(ws.ID))
	}
	if cs.Type != ws.Type {
		m.set("type", strNode(ws.Type))
	}
	if cs.Name != ws.Name || cs.Type != ws.Type {
		if ws.Name == DefaultName(ws.Type) {
			m.del("name")
		} else {
			m.set("name", strNode(ws.Name))
		}
	}
	for _, f := range []struct {
		key      string
		cur, new string
	}{
		{"component", cs.Component, ws.Component}, {"profile", cs.Profile, ws.Profile}, {"worker", cs.Worker, ws.Worker}, {"machine", cs.Machine, ws.Machine}, {"prompt", cs.Prompt, ws.Prompt}, {"run", cs.Run, ws.Run},
	} {
		if f.cur != f.new {
			if f.new == "" {
				m.del(f.key)
			} else {
				m.set(f.key, strNode(f.new))
			}
		}
	}
	if cs.Slots != ws.Slots {
		m.set("slots", slotsNode(ws.Slots))
	}
	for _, f := range []struct {
		key      string
		cur, new []string
	}{
		{"needs", cs.Needs, ws.Needs}, {"secrets", cs.Secrets, ws.Secrets},
	} {
		if !sameList(f.cur, f.new) {
			if len(f.new) == 0 {
				m.del(f.key)
			} else {
				m.set(f.key, listNode(f.new))
			}
		}
	}
	for _, f := range []struct {
		key      string
		cur, new string
	}{
		{"model", cs.Model, ws.Model}, {"effort", cs.Effort, ws.Effort}, {"asks", cs.Asks, ws.Asks},
	} {
		if f.cur != f.new {
			if f.new == "" {
				m.del(f.key)
			} else {
				m.set(f.key, strNode(f.new))
			}
		}
	}
	for _, f := range []struct {
		key      string
		cur, new []string
	}{
		{"skills", cs.Skills, ws.Skills}, {"subagents", cs.Subagents, ws.Subagents},
	} {
		if !sameList(f.cur, f.new) {
			if len(f.new) == 0 {
				m.del(f.key)
			} else {
				m.set(f.key, listNode(f.new))
			}
		}
	}
	if cs.IsBlocking() != ws.IsBlocking() {
		m.set("blocking", boolNode(ws.IsBlocking()))
	}
	if cs.UsesBrowser() != ws.UsesBrowser() {
		if ws.UsesBrowser() {
			m.del("browser")
		} else {
			m.set("browser", boolNode(false))
		}
	}
	patchOnFail(m, cs, ws)
	m.finish()
}

func patchOnFail(m *mapper, cs, ws Step) {
	same := (cs.OnFail == nil && ws.OnFail == nil) || (cs.OnFail != nil && ws.OnFail != nil && *cs.OnFail == *ws.OnFail)
	if same && cs.Type == ws.Type {
		return
	}
	if ws.OnFail == nil {
		m.del("on_fail")
		m.del("on_reject")
		return
	}
	key, other := "on_fail", "on_reject"
	if ws.Type == TypeReviewer {
		key, other = other, key
	}
	if i := m.index(other); i >= 0 && m.index(key) < 0 {
		m.n.Content[i].Value = key // keep the position and comments
	} else {
		m.del(other)
	}
	if i := m.index(key); i >= 0 && m.n.Content[i+1].Kind == yaml.MappingNode {
		sub := &mapper{n: m.n.Content[i+1]}
		if cs.OnFail == nil || cs.OnFail.Goto != ws.OnFail.Goto {
			sub.set("goto", strNode(ws.OnFail.Goto))
		}
		if cs.OnFail == nil || cs.OnFail.Max != ws.OnFail.Max {
			sub.set("max", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(ws.OnFail.Max)})
		}
		return
	}
	m.set(key, onFailNode(*ws.OnFail))
}

// newStepNode builds a step that has only the keys that are not defaults.
func newStepNode(ws Step, flow bool) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if flow {
		n.Style = yaml.FlowStyle
	}
	t := true
	base := Step{ID: ws.ID, Type: ws.Type, Name: DefaultName(ws.Type), Slots: 1, Blocking: &t,
		Needs: []string{}, Secrets: []string{}, Skills: []string{}, Subagents: []string{}}
	n.Content = []*yaml.Node{strNode("id"), strNode(ws.ID), strNode("type"), strNode(ws.Type)}
	patchStep(n, base, ws)
	return n
}

// ---- top level: name, description and on_node_lost ----

// topOrder is the order of the one-line keys at the top of a pipeline.
var topOrder = []string{"name", "description", "on_node_lost"}

// applyTop writes the changed one-line keys: a new value on the key's line, a
// new line after the nearest key that stands before it in topOrder (or at the
// top), or no line at all when the value became empty.
func applyTop(lines []string, cur, want Spec) ([]string, bool) {
	out := append([]string{}, lines...)
	vals := func(s Spec) map[string]string {
		return map[string]string{"name": s.Name, "description": s.Description, "on_node_lost": s.OnNodeLost}
	}
	have, wanted := vals(cur), vals(want)
	for n, key := range topOrder {
		if have[key] == wanted[key] {
			continue
		}
		// parsed again for every key: the edit before may have moved the lines
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(strings.Join(out, "\n")+"\n"), &doc); err != nil || len(doc.Content) == 0 ||
			doc.Content[0].Kind != yaml.MappingNode || len(doc.Content[0].Content) == 0 {
			return nil, false
		}
		root := doc.Content[0]
		find := func(name string) (k, v *yaml.Node) {
			for i := 0; i+1 < len(root.Content); i += 2 {
				if root.Content[i].Value == name {
					return root.Content[i], root.Content[i+1]
				}
			}
			return nil, nil
		}
		k, v := find(key)
		switch {
		case k != nil && wanted[key] == "" && key != "name":
			if v.Line != k.Line || v.Kind != yaml.ScalarNode {
				return nil, false
			}
			out = append(out[:k.Line-1], out[k.Line:]...)
		case k != nil && v.Kind == yaml.ScalarNode && v.Value == "" && v.Style == 0:
			// `description:` with no value: there is no scalar to replace
			tok, ok := oneLineToken(wanted[key])
			i := strings.Index(out[k.Line-1], ":")
			if !ok || i < 0 {
				return nil, false
			}
			out[k.Line-1] = out[k.Line-1][:i+1] + " " + tok + out[k.Line-1][i+1:]
		case k != nil:
			if !replaceValue(out, v, wanted[key]) {
				return nil, false
			}
		default:
			tok, ok := oneLineToken(wanted[key])
			if !ok || root.Style&yaml.FlowStyle != 0 {
				return nil, false
			}
			at := root.Content[0].Line - 1 // lines before the new one
			for _, before := range topOrder[:n] {
				if bk, bv := find(before); bk != nil {
					if bv.Line != bk.Line || bv.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
						return nil, false
					}
					at = bk.Line
				}
			}
			out = append(out[:at], append([]string{key + ": " + tok}, out[at:]...)...)
		}
	}
	return out, true
}

// oneLineToken encodes text as a YAML scalar on one line.
func oneLineToken(s string) (string, bool) {
	n := strNode(s)
	if strings.ContainsAny(s, "\r\n") {
		n.Style = yaml.DoubleQuotedStyle
	}
	b, err := yaml.Marshal(n)
	if err != nil {
		return "", false
	}
	tok := strings.TrimRight(string(b), "\n")
	return tok, !strings.Contains(tok, "\n")
}

// replaceValue changes the scalar v on its own line to s and keeps the rest of
// the line (a trailing comment). It works on single-line scalars only.
func replaceValue(lines []string, v *yaml.Node, s string) bool {
	if v.Kind != yaml.ScalarNode || v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || v.Line < 1 || v.Line > len(lines) {
		return false
	}
	newTok, ok := oneLineToken(s)
	if !ok {
		return false
	}
	line := []rune(lines[v.Line-1])
	start := v.Column - 1
	if start < 0 || start >= len(line) {
		return false
	}
	end := start
	switch line[start] {
	case '"':
		end = start + 1
		for end < len(line) && line[end] != '"' {
			if line[end] == '\\' {
				end++
			}
			end++
		}
		end++
	case '\'':
		end = start + 1
		for end < len(line) {
			if line[end] == '\'' {
				if end+1 < len(line) && line[end+1] == '\'' {
					end += 2
					continue
				}
				break
			}
			end++
		}
		end++
	default:
		end = len(line)
		for i := start; i+1 < len(line); i++ {
			if line[i] == ' ' && line[i+1] == '#' {
				end = i
				break
			}
		}
		for end > start && line[end-1] == ' ' {
			end--
		}
	}
	if end > len(line) {
		return false
	}
	lines[v.Line-1] = string(line[:start]) + newTok + string(line[end:])
	return true
}
