package pipeline

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

// StepRange is where one step sits in the YAML text. Index is the 0-based
// position in the steps list; Start and End are 1-based, inclusive line
// numbers. The range holds the step's own lines: the comment lines directly
// above it, the blank lines after it and comments that belong to the next step
// are not part of it.
type StepRange struct {
	ID    string `json:"id"`
	Index int    `json:"index"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// Ranges returns the line range of every step. It works whenever `steps` is a
// readable list, also when semantic rules fail; it returns an empty list when the text
// is not YAML or has no steps list. The result is never nil, so it marshals as [].
func Ranges(src string) []StepRange {
	lay := layoutOf(src)
	if lay == nil {
		return []StepRange{}
	}
	out := make([]StepRange, len(lay.items))
	for i, it := range lay.items {
		out[i] = StepRange{ID: it.id, Index: i, Start: it.start, End: it.end}
	}
	return out
}

// item is one entry of the steps list with the lines that make it up.
type item struct {
	node       *yaml.Node
	id         string
	start, end int // the step's own lines, 1-based inclusive
	flow       bool
}

// layout is the line structure of a pipeline text.
type layout struct {
	lines []string // the text without line breaks
	root  *yaml.Node
	steps *yaml.Node
	items []item
	// rootKeyEnd is the line before the next top-level key after `steps` (or
	// the last line): the end of the area the steps may use.
	areaEnd int
}

func splitLines(src string) []string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// layoutOf parses src and finds the steps. nil when there is no readable list.
func layoutOf(src string) *layout {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	lay := &layout{lines: splitLines(src), root: root}
	nextKey := 0
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "steps" {
			lay.steps = root.Content[i+1]
			if i+2 < len(root.Content) {
				nextKey = root.Content[i+2].Line
			}
		}
	}
	if lay.steps == nil || (lay.steps.Kind != yaml.SequenceNode && lay.steps.ShortTag() != "!!null") {
		return nil
	}
	lay.areaEnd = len(lay.lines)
	if nextKey > 0 {
		lay.areaEnd = nextKey - 1
		// comment lines directly above that key belong to it
		for lay.areaEnd > 0 && isComment(lay.lines[lay.areaEnd-1]) {
			lay.areaEnd--
		}
	}
	for _, n := range lay.steps.Content {
		if n.Kind != yaml.MappingNode {
			return nil
		}
		it := item{node: n, flow: n.Style&yaml.FlowStyle != 0}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "id" && n.Content[i+1].Kind == yaml.ScalarNode {
				it.id = n.Content[i+1].Value
			}
		}
		it.start = n.Line
		for it.start > 1 && strings.TrimSpace(stripComment(lay.lines[it.start-2])) == "-" {
			it.start-- // `-` alone on the line above the mapping
		}
		lay.items = append(lay.items, it)
	}
	for i := range lay.items {
		limit := lay.areaEnd
		if i+1 < len(lay.items) {
			limit = lay.items[i+1].start - 1
		}
		lay.items[i].end = lay.contentEnd(lay.items[i], limit)
	}
	return lay
}

func isComment(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "#") }

func isBlank(line string) bool { return strings.TrimSpace(line) == "" }

// stripComment removes a trailing ` # ...` that starts a comment (quotes are
// not tracked; callers use it only to look for a lone dash).
func stripComment(line string) string {
	if i := strings.Index(line, " #"); i >= 0 {
		return line[:i]
	}
	if strings.HasPrefix(strings.TrimSpace(line), "#") {
		return ""
	}
	return line
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// contentEnd is the last line of the step: the deepest line a node sits on,
// the lines of block scalars, then the continuation lines of a scalar or flow
// mapping that runs over several lines. limit is the last line it may use.
func (l *layout) contentEnd(it item, limit int) int {
	end := it.start
	var walk func(n *yaml.Node, parentCol int)
	walk = func(n *yaml.Node, parentCol int) {
		if n.Line > end {
			end = n.Line
		}
		if n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 && n.Line >= 1 {
			if e := l.blockScalarEnd(n.Line, parentCol, limit); e > end {
				end = e
			}
		}
		switch n.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				walk(n.Content[i], n.Column)
				walk(n.Content[i+1], n.Content[i].Column)
			}
		case yaml.SequenceNode:
			for _, c := range n.Content {
				walk(c, n.Column-2)
			}
		}
	}
	walk(it.node, it.node.Column)
	if end > limit {
		end = limit
	}
	// continuation lines: no key can follow the deepest node, so a line that is
	// neither blank nor a comment is part of a multi-line scalar or flow value
	for end < limit {
		next := l.lines[end] // line end+1
		if isBlank(next) || isComment(next) {
			break
		}
		end++
	}
	return end
}

// blockScalarEnd is the last non-blank line of the block scalar whose
// indicator is on line `line` and whose parent key sits in column parentCol
// (1-based): the content is indented more than the key.
func (l *layout) blockScalarEnd(line, parentCol, limit int) int {
	last := line
	for i := line + 1; i <= limit && i <= len(l.lines); i++ {
		t := l.lines[i-1]
		if isBlank(t) {
			continue
		}
		if indentOf(t) <= parentCol-1 {
			break
		}
		last = i
	}
	return last
}
