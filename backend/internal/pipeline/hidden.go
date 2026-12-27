package pipeline

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"agent-farm/internal/protocol"
)

// Hidden finds the characters of a pipeline text that nobody sees
// (protocol.Hidden): in the text itself, and in a value that writes one as an
// escape ("\u202E"). plain is the text without the first kind and with plain line
// ends, so that its other problems can be found at their lines. Whoever takes a
// text from a person or a file asks this first; Parse and Read accept these
// characters, because a pipeline of an older farm must stay readable.
func Hidden(src string) (plain string, found []Error) {
	plain = strings.ReplaceAll(src, "\r\n", "\n")
	if strings.ContainsFunc(plain, protocol.Hidden) {
		line := 0
		for l := range strings.SplitSeq(plain, "\n") {
			line++
			if i := strings.IndexFunc(l, protocol.Hidden); i >= 0 {
				r, _ := utf8.DecodeRuneInString(l[i:])
				found = append(found, Error{Line: line, Message: fmt.Sprintf("There is a hidden character (U+%04X) in this line. Remove it.", r)})
			}
		}
		plain = strings.Map(func(r rune) rune {
			if protocol.Hidden(r) {
				return -1
			}
			return r
		}, plain)
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(plain), &doc) != nil || len(doc.Content) == 0 {
		return plain, found
	}

	raw := len(found)
	var keys []Error // where each key stands: line, step and field
	var walk func(n *yaml.Node, step, field string)
	walk = func(n *yaml.Node, step, field string) {
		if i := strings.IndexFunc(n.Value, protocol.Hidden); n.Kind == yaml.ScalarNode && i >= 0 {
			r, _ := utf8.DecodeRuneInString(n.Value[i:])
			found = append(found, Error{Line: n.Line, Step: step, Field: field,
				Message: fmt.Sprintf("There is a hidden character (U+%04X) in this line, written as an escape. Remove it.", r)})
		}
		for _, c := range n.Content {
			walk(c, step, field)
		}
	}
	// pairs walks a mapping whose keys are the fields of a step or of the pipeline
	pairs := func(n *yaml.Node, step string, skip func(key, val *yaml.Node) bool) {
		if n.Kind != yaml.MappingNode {
			walk(n, step, "")
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			field := k.Value
			if strings.ContainsFunc(field, protocol.Hidden) {
				field = ""
			}
			keys = append(keys, Error{Line: k.Line, Step: step, Field: field})
			walk(k, step, field)
			if skip == nil || !skip(k, v) {
				walk(v, step, field)
			}
		}
	}
	pairs(doc.Content[0], "", func(key, val *yaml.Node) bool {
		if key.Value != "steps" {
			return false
		}
		keys[len(keys)-1].Field = "" // as in the errors of Read
		if val.Kind != yaml.SequenceNode {
			return false
		}
		for _, st := range val.Content {
			id := ""
			for i := 0; st.Kind == yaml.MappingNode && i+1 < len(st.Content); i += 2 {
				if st.Content[i].Value == "id" && !strings.ContainsFunc(st.Content[i+1].Value, protocol.Hidden) {
					id = st.Content[i+1].Value
				}
			}
			pairs(st, id, nil)
		}
		return true
	})
	// a character in the text itself belongs to the last key before it; when several
	// keys stand on that line, only the step is sure
	for i := range found[:raw] {
		at := sort.Search(len(keys), func(k int) bool { return keys[k].Line > found[i].Line }) - 1
		if at < 0 {
			continue
		}
		found[i].Step, found[i].Field = keys[at].Step, keys[at].Field
		if at > 0 && keys[at-1].Line == keys[at].Line {
			found[i].Field = ""
			if keys[at-1].Step != keys[at].Step {
				found[i].Step = ""
			}
		}
	}
	return plain, sorted(found)
}
