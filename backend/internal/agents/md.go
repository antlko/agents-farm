package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"agent-farm/internal/catalog"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

// The file of an agent is a Claude Code subagent file: YAML front matter and the
// text. What only the farm knows is in one extra key, `farm`, so it never
// collides with a key of Claude Code, which ignores unknown keys. The same
// package writes what a program receives for a helper: agents.json for Claude,
// one TOML file per helper for Codex.

// CodexHelpers says whether helper files are sent to steps that run in Codex.
// Nobody has confirmed yet that `codex exec` starts custom agents, and Codex must
// not be told to delegate to agents it may not start.
const CodexHelpers = false

// MaxFileBytes is the size limit of an agent file.
const MaxFileBytes = 32 << 10

// FileError is a problem in a file of the farm. File is "" when there is only
// one; Line is 1-based, 0 = the whole file. Field is the JSON name of the agent's
// value ("codex_model", "step_type"), or the key as written when it is not one.
type FileError struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e FileError) Error() string {
	s := e.Message
	if e.Line > 0 {
		s = fmt.Sprintf("Line %d: %s", e.Line, s)
	}
	if e.File != "" {
		s = e.File + ": " + s
	}
	return s
}

const fence = "---"

// ---- writing ----

func scalar(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if s == "" || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || !unicode.IsPrint(r) }) >= 0 {
		n.Style = yaml.DoubleQuotedStyle // on one line, with escapes
	}
	return n
}

func flowList(items []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, s := range items {
		n.Content = append(n.Content, scalar(s))
	}
	return n
}

func mapping(style yaml.Style, kv ...any) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: style}
	for i := 0; i+1 < len(kv); i += 2 {
		v, ok := kv[i+1].(*yaml.Node)
		if !ok {
			v = scalar(kv[i+1].(string))
		}
		n.Content = append(n.Content, scalar(kv[i].(string)), v)
	}
	return n
}

// Render writes the file of a complete agent (see Complete). It is canonical:
// the keys in a fixed order, every value of the farm written out, one blank line
// after the header, the text as it is and one line break at the end. Parse reads
// it back to the same agent.
func Render(a Agent) string {
	head := mapping(0, "name", a.Name, "description", a.Description, "model", a.Model, "effort", a.Effort)
	if a.Kind == KindHelper && len(a.Tools) > 0 {
		head.Content = append(head.Content, scalar("tools"), flowList(a.Tools))
	}
	farm := mapping(0, "title", a.Title)
	if a.Kind == KindComponent {
		farm.Content = append(farm.Content, mapping(0, "component", a.StepType, "files", a.Files, "receives", flowList(a.Receives), "asks", a.Asks).Content...)
	}
	farm.Content = append(farm.Content, scalar("codex"), mapping(yaml.FlowStyle, "model", a.CodexModel, "effort", a.CodexEffort))
	head.Content = append(head.Content, scalar("farm"), farm)

	var b bytes.Buffer
	b.WriteString(fence + "\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	_ = enc.Encode(head) // scalars and lists into memory: it cannot fail
	_ = enc.Close()
	b.WriteString(fence + "\n\n" + strings.TrimSpace(a.Instructions) + "\n")
	return b.String()
}

// ---- reading ----

// otherKeys are keys of Claude Code that would change what the agent does and
// that the farm does not use.
var otherKeys = []string{"hooks", "mcpServers", "permissionMode", "disallowedTools", "skills", "memory", "maxTurns", "autoCompactWindow",
	"background", "omitClaudeMd", "isolation", "initialPrompt", "experimental"}

var unknownAnchor = regexp.MustCompile(`^unknown anchor '(.*)' referenced$`)

const noAnchors = "Anchors and aliases are not supported in the header."

// mdParser collects what Parse finds. at is the line of every value read so far,
// by the JSON name of the field.
type mdParser struct {
	a     Agent
	notes []string
	errs  []FileError
	at    map[string]int
}

func (p *mdParser) add(line int, field, format string, args ...any) {
	p.errs = append(p.errs, FileError{Line: line, Field: field, Message: fmt.Sprintf(format, args...)})
}

func (p *mdParser) note(line int, format string, args ...any) {
	p.notes = append(p.notes, fmt.Sprintf("Line %d: ", line)+fmt.Sprintf(format, args...))
}

// Parse reads an agent file. A value the file leaves out stays empty (Receives:
// nil), so that Complete can take it from the level below. notes say what was
// read but is not kept; they are no reason to refuse the file. errs holds every
// problem, by line; with any, a is not to be used.
func Parse(src string) (a Agent, notes []string, errs []FileError) {
	return ParseFor(src, nil)
}

// ParseFor is Parse for the page of an existing agent: the name and what a
// component works as cannot be changed there. have nil = a new agent.
func ParseFor(src string, have *Agent) (a Agent, notes []string, errs []FileError) {
	p := &mdParser{at: map[string]int{}, notes: []string{}}
	p.parse(src)
	if have != nil && p.at["name"] > 0 {
		if p.a.Name != "" && p.a.Name != have.Name { // an empty one has its own message
			p.add(p.at["name"], "name", "The name cannot be changed here. Use Copy to make a new agent.")
		}
		if p.a.Kind != have.Kind || p.a.StepType != have.StepType {
			line := p.at["step_type"]
			if line == 0 {
				line = max(p.at["farm"], p.at["name"])
			}
			if !slices.ContainsFunc(p.errs, func(e FileError) bool { return e.Field == "step_type" }) {
				p.add(line, "step_type", "'component' cannot be changed here. Use Copy to make one that works differently.")
			}
		}
	}
	sort.SliceStable(p.errs, func(i, j int) bool { return p.errs[i].Line < p.errs[j].Line })
	return p.a, p.notes, p.errs
}

func (p *mdParser) parse(src string) {
	if len(src) > MaxFileBytes {
		p.add(0, "", "The file is too large (at most %d KB).", MaxFileBytes>>10)
		return
	}
	if !utf8.ValidString(src) {
		p.add(0, "", "The file is not text in UTF-8.")
		return
	}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if j := strings.IndexFunc(l, protocol.Hidden); j >= 0 {
			r, _ := utf8.DecodeRuneInString(l[j:])
			p.add(i+1, "", "There is a hidden character (U+%04X) in this line. Remove it.", r)
			// go on without them, to find the other problems too
			lines[i] = strings.Map(func(r rune) rune {
				if protocol.Hidden(r) {
					return -1
				}
				return r
			}, l)
		}
	}
	end := -1
	if strings.TrimRight(lines[0], " \t") == fence {
		for i := 1; i < len(lines) && end < 0; i++ {
			if strings.TrimRight(lines[i], " \t") == fence {
				end = i
			}
		}
	}
	if end < 0 {
		p.add(1, "", "The file must start with a line '---', then the header, then another '---'.")
		return
	}
	p.header(lines[1:end])
	p.a.Instructions = strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	p.at["instructions"] = end + 1
	for i := end + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "" {
			p.at["instructions"] = i + 1
			break
		}
	}
	if p.a.Instructions == "" {
		p.add(end+1, "instructions", "Write the instructions under the header.")
	}
	if p.a.Kind == "" {
		return // the header could not be read
	}
	for _, pr := range Problems(p.a) {
		line := p.at[pr.Field]
		if slices.ContainsFunc(p.errs, func(e FileError) bool { return e.Line == line && e.Field == pr.Field }) {
			continue
		}
		p.add(line, pr.Field, "%s", pr.Message)
	}
}

// header reads the lines between the two fences. Line 1 of the header is line 2
// of the file.
func (p *mdParser) header(lines []string) {
	text := strings.Join(lines, "\n") + "\n"
	var doc yaml.Node
	err := yaml.NewDecoder(strings.NewReader(text)).Decode(&doc)
	if err != nil && !errors.Is(err, io.EOF) {
		line, msg := pipeline.YAMLProblem(err, text)
		if m := unknownAnchor.FindStringSubmatch(msg); m != nil {
			// the library does not say where: find the alias where a value can start
			alias := regexp.MustCompile(`^(?:\s*([\w-]+):)?(?:.*[:\[{,-])?\s*\*` + regexp.QuoteMeta(m[1]) + `(?:[\s\]},]|$)`)
			for i, l := range lines {
				if a := alias.FindStringSubmatch(l); a != nil {
					p.add(i+2, a[1], noAnchors)
					return
				}
			}
			p.add(line+1, "", noAnchors)
			return
		}
		p.add(line+1, "", "Invalid header: %s", msg)
		return
	}
	root := &yaml.Node{Kind: yaml.MappingNode}
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	if root.Kind == yaml.ScalarNode && root.ShortTag() == "!!null" {
		root = &yaml.Node{Kind: yaml.MappingNode, HeadComment: root.HeadComment, FootComment: root.FootComment}
	}
	if root.Kind != yaml.MappingNode {
		p.add(root.Line+1, "", "Invalid header: write one 'key: value' on each line.")
		return
	}
	p.comments(&doc, lines)

	p.a.Kind = KindHelper
	p.a.Tools, p.a.Receives = []string{}, []string{}
	pairs := p.pairs(root)
	for _, kv := range pairs {
		if kv.key == "farm" && kv.val.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(kv.val.Content); i += 2 {
				if kv.val.Content[i].Value == "component" {
					p.a.Kind, p.a.Receives = KindComponent, nil
				}
			}
		}
	}
	for _, kv := range pairs {
		switch kv.key {
		case "name":
			p.a.Name = p.text(kv, "name")
		case "description":
			p.a.Description = p.text(kv, "description")
		case "model":
			if p.a.Model = p.text(kv, "model"); p.a.Model == "inherit" {
				p.a.Model, _ = catalog.Default(protocol.HarnessClaude)
				p.note(kv.line, "The farm always names the model, so %s is used instead of 'inherit'.", p.a.Model)
			}
		case "effort":
			p.a.Effort = p.text(kv, "effort")
		case "tools":
			if p.a.Kind == KindComponent {
				p.add(kv.line, "tools", "'tools' is only for helpers. What a component may do is set under 'farm'.")
				continue
			}
			p.a.Tools = p.list(kv, "tools", true)
		case "farm":
			p.farm(kv)
		case "color":
			p.note(kv.line, "'color' is ignored. The farm does not keep it.")
		default:
			if slices.Contains(otherKeys, kv.key) {
				p.add(kv.line, kv.key, "The farm does not use '%s'. Remove this line.", kv.key)
			} else {
				p.add(kv.line, kv.key, "Unknown key '%s'. Allowed here: name, description, model, effort, tools, farm.", kv.key)
			}
		}
	}
	bad := func(field string) bool {
		return slices.ContainsFunc(p.errs, func(e FileError) bool { return e.Field == field })
	}
	headLine := func(field string) int { return max(p.at[field], 1) }
	switch {
	case bad("name"):
	case p.a.Name == "":
		p.add(headLine("name"), "name", "The header needs 'name'.")
	case !NamePattern.MatchString(p.a.Name):
		p.add(headLine("name"), "name", "'%s' is not a valid name. Use lowercase letters, digits and '-', starting with a letter.", p.a.Name)
	case slices.Contains(reservedNames, p.a.Name):
		p.add(headLine("name"), "name", "The name '%s' is reserved. Choose another one.", p.a.Name)
	}
	if p.a.Description == "" && !bad("description") {
		p.add(headLine("description"), "description", "The header needs 'description': one sentence on what this agent does.")
	}
}

// farm reads the farm's own keys.
func (p *mdParser) farm(farm mdPair) {
	p.at["farm"] = farm.line
	if farm.val.Kind == yaml.ScalarNode && farm.val.ShortTag() == "!!null" {
		return
	}
	if farm.val.Kind != yaml.MappingNode {
		p.add(farm.line, "farm", "'farm' must hold 'key: value' lines.")
		return
	}
	for _, kv := range p.pairs(farm.val) {
		if p.a.Kind == KindHelper && slices.Contains([]string{"files", "receives", "asks"}, kv.key) {
			p.add(kv.line, kv.key, "'%s' is only for components. Remove this line.", kv.key)
			continue
		}
		switch kv.key {
		case "title":
			p.a.Title = p.text(kv, "title")
		case "component":
			p.a.StepType = p.text(kv, "step_type")
		case "files":
			p.a.Files = p.text(kv, "files")
		case "receives":
			list := p.list(kv, "receives", false)
			for _, k := range list {
				if !slices.Contains(ReceiveKeys, k) {
					p.a.Receives = list // Problems names the key
				}
			}
			if list != nil && p.a.Receives == nil {
				p.a.Receives = orderReceives(list)
			}
		case "asks":
			p.a.Asks = p.text(kv, "asks")
		case "codex":
			if kv.val.Kind == yaml.ScalarNode && kv.val.ShortTag() == "!!null" {
				continue
			}
			if kv.val.Kind != yaml.MappingNode {
				p.add(kv.line, "codex", "'codex' must be written like: codex: {model: gpt-6.2-sol, effort: medium}")
				continue
			}
			for _, x := range p.pairs(kv.val) {
				switch x.key {
				case "model":
					p.a.CodexModel = p.text(x, "codex_model")
				case "effort":
					p.a.CodexEffort = p.text(x, "codex_effort")
				default:
					p.add(x.line, x.key, "Unknown key '%s'. Allowed here: model, effort.", x.key)
				}
			}
		default:
			allowed := "title, component, files, receives, asks, codex"
			if p.a.Kind == KindHelper {
				allowed = "title, codex"
			}
			p.add(kv.line, kv.key, "Unknown key '%s'. Allowed here: %s.", kv.key, allowed)
		}
	}
}

// mdPair is one key of the header with its line in the file.
type mdPair struct {
	key  string
	line int
	val  *yaml.Node
}

func (p *mdParser) pairs(n *yaml.Node) []mdPair {
	var out []mdPair
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		line := k.Line + 1
		switch {
		case k.Kind == yaml.AliasNode || v.Kind == yaml.AliasNode || k.Anchor != "" || v.Anchor != "":
			p.add(line, k.Value, noAnchors)
			continue
		case k.Kind != yaml.ScalarNode:
			p.add(line, "", "Keys must be plain words.")
			continue
		case seen[k.Value]:
			p.add(line, k.Value, "The key '%s' appears twice. Keep one.", k.Value)
			continue
		}
		seen[k.Value] = true
		out = append(out, mdPair{k.Value, line, v})
	}
	return out
}

// text reads a value that is text. Numbers and true/false count as their text.
func (p *mdParser) text(kv mdPair, field string) string {
	p.at[field] = kv.line
	if kv.val.Kind != yaml.ScalarNode {
		p.add(kv.line, field, "'%s' must be text.", kv.key)
		return ""
	}
	if kv.val.ShortTag() == "!!null" {
		return ""
	}
	return strings.TrimSpace(kv.val.Value)
}

// list reads a list of names; with commas also `Read, Grep`, as Claude Code
// writes it. nil = the value is missing or not a list.
func (p *mdParser) list(kv mdPair, field string, commas bool) []string {
	p.at[field] = kv.line
	out := []string{}
	switch {
	case kv.val.Kind == yaml.ScalarNode && kv.val.ShortTag() == "!!null":
		return nil
	case kv.val.Kind == yaml.ScalarNode && commas:
		for _, s := range strings.Split(kv.val.Value, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case kv.val.Kind == yaml.SequenceNode:
		for _, it := range kv.val.Content {
			if it.Kind != yaml.ScalarNode || it.Anchor != "" {
				p.add(it.Line+1, field, "'%s' must be a list of words.", kv.key)
				return nil
			}
			out = append(out, strings.TrimSpace(it.Value))
		}
	default:
		p.add(kv.line, field, "'%s' must be a list, for example: %s: [%s]", kv.key, kv.key, map[bool]string{true: "Read, Grep", false: "rules, memory"}[commas])
		return nil
	}
	return out
}

// comments reports every comment of the header: the file is written anew from
// the agent, so they would be lost. The library does not say where a comment
// stands. The header is untrusted and can be full of them, so every line is looked
// at once.
func (p *mdParser) comments(doc *yaml.Node, lines []string) {
	texts, sizes := map[string]int{}, map[int]bool{}
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		for _, c := range []string{n.HeadComment, n.LineComment, n.FootComment} {
			for _, l := range strings.Split(c, "\n") {
				if l = strings.TrimSpace(l); l != "" {
					texts[l]++
					sizes[len(l)] = true
				}
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(doc)
	if len(texts) == 0 {
		return
	}
	for i, l := range lines {
		l = strings.TrimSpace(l)
		for at := strings.IndexByte(l, '#'); at >= 0; {
			// the size first: it is cheap, and a line can be full of these signs
			if c := l[at:]; sizes[len(c)] && texts[c] > 0 {
				texts[c]--
				p.add(i+2, "", "Comments in the header are not kept. Move the note into the text below.")
				break
			}
			next := strings.IndexByte(l[at+1:], '#')
			if next < 0 {
				break
			}
			at += 1 + next
		}
	}
}

// ---- what a program receives ----

// flat is a text on one line.
func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

// ClaudeFile is the file with the step's helpers that Claude Code receives
// through --agents: a JSON object keyed by name, whose fields are the keys of the
// front matter with the text as `prompt`. A repository file of the same name does
// not replace a helper passed this way.
func ClaudeFile(helpers []Agent) (name, body string) {
	type def struct {
		Description string   `json:"description"`
		Prompt      string   `json:"prompt"`
		Tools       []string `json:"tools,omitempty"`
		Model       string   `json:"model,omitempty"`
		Effort      string   `json:"effort,omitempty"`
	}
	enc := func(v any) string {
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		e.SetIndent("  ", "  ")
		_ = e.Encode(v) // strings into memory: it cannot fail
		return strings.TrimRight(b.String(), "\n")
	}
	parts := make([]string, len(helpers))
	for i, h := range helpers {
		parts[i] = "  " + enc(h.Name) + ": " + enc(def{flat(h.Description), h.Instructions, h.Tools, h.Model, h.Effort})
	}
	if len(parts) == 0 {
		return protocol.FileAgents, "{}\n"
	}
	return protocol.FileAgents, "{\n" + strings.Join(parts, ",\n") + "\n}\n"
}

// CodexFile is a helper as a custom agent file of Codex. Codex has no list of
// tools for an agent: the helper can use everything the step can.
func CodexFile(helper Agent) (name, body string) {
	var b strings.Builder
	fmt.Fprintf(&b, "name = \"%s\"\n", tomlText(helper.Name, false))
	fmt.Fprintf(&b, "description = \"%s\"\n", tomlText(flat(helper.Description), false))
	if helper.CodexModel != "" {
		fmt.Fprintf(&b, "model = \"%s\"\n", tomlText(helper.CodexModel, false))
	}
	if slices.Contains(pipeline.Efforts, helper.CodexEffort) {
		fmt.Fprintf(&b, "model_reasoning_effort = \"%s\"\n", helper.CodexEffort)
	}
	fmt.Fprintf(&b, "developer_instructions = \"\"\"\n%s\n\"\"\"\n", tomlText(helper.Instructions, true))
	return helper.Name + ".toml", b.String()
}

// tomlText escapes text for a TOML basic string. Every quote and backslash is
// escaped, so the text cannot end the string; multi keeps line breaks and tabs as
// they are, for a multi-line string.
func tomlText(s string, multi bool) string {
	var b strings.Builder
	for _, r := range s { // an invalid byte becomes U+FFFD
		switch {
		case r == '\\' || r == '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case multi && (r == '\n' || r == '\t'):
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
