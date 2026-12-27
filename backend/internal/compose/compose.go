// Package compose reads the small subset of Docker Compose the farm allows for a
// service that a worker starts next to a step, and checks the typed result again on
// the worker (protocol revision 9; revision 10 adds ${NAME}, a project secret in a value).
//
// The text is parsed into a list of protocol.Service. The worker never sees the text and
// never runs a compose program: it re-validates the list with Validate and runs plain
// "docker run". Things that would give access to the machine (volumes, ports,
// privileged, networks, ...) cannot be written at all: every key outside the subset
// is an error with its line.
package compose

import (
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

// Limits.
const (
	MaxTextBytes     = 16 << 10
	MaxServices      = 8
	DefaultMemoryMB  = 512
	MinMemoryMB      = 64
	MaxMemoryMB      = 4096
	maxHealthSeconds = 600
	maxRetries       = 100
	maxEnvValueBytes = 16 << 10
)

var (
	// NamePattern is the rule for a service name and a compose service name.
	NamePattern     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	pathPattern     = regexp.MustCompile(`^/[A-Za-z0-9_./-]*$`)
	serviceEnvName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]{0,127}$`)
	imagePattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,254}$`)
	userPattern     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,63})?$`)
	memoryPattern   = regexp.MustCompile(`^([0-9]{1,10})(m|mb|g|gb)?$`)
	passwordMarker  = "${" + protocol.EnvFarmPassword + "}"
	allowedKeysText = "image, command, entrypoint, environment, healthcheck, tmpfs, depends_on, mem_limit, user, working_dir, x-farm-env"
)

// Problem is one thing wrong with a compose text. Line is 1-based (0: the whole text).
type Problem struct {
	Line    int
	Message string
}

// String is "Line 7: ..." (or only the message when there is no line).
func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("Line %d: %s", p.Line, p.Message)
	}
	return p.Message
}

// Parse reads a compose text. It returns the services in the order of the file, or
// nil and the problems. Whatever it returns without a problem passes Validate.
func Parse(text string) ([]protocol.Service, []Problem) {
	p := &parser{}
	svcs := p.parse(text)
	if len(p.problems) > 0 {
		return nil, p.problems
	}
	if err := Validate(svcs); err != nil { // safety net: the two must agree
		return nil, []Problem{{Message: err.Error()}}
	}
	return svcs, nil
}

type parser struct{ problems []Problem }

func (p *parser) add(n *yaml.Node, format string, a ...any) {
	line := 0
	if n != nil {
		line = n.Line
	}
	p.problems = append(p.problems, Problem{Line: line, Message: fmt.Sprintf(format, a...)})
}

func (p *parser) parse(text string) []protocol.Service {
	if len(text) > MaxTextBytes {
		p.add(nil, "The text is longer than %d KB.", MaxTextBytes>>10)
		return nil
	}
	if strings.ContainsRune(text, 0) {
		p.add(nil, "The text contains a NUL character.")
		return nil
	}
	if strings.TrimSpace(text) == "" {
		p.add(nil, "Write at least one service under \"services:\".")
		return nil
	}
	dec := yaml.NewDecoder(strings.NewReader(text))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		p.problems = append(p.problems, yamlProblem(err))
		return nil
	}
	var second yaml.Node
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		p.add(&second, "Only one YAML document is allowed (no second \"---\").")
		return nil
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		p.add(nil, "Write at least one service under \"services:\".")
		return nil
	}
	if !p.plain(doc.Content[0]) {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		p.add(root, "The text must start with \"services:\".")
		return nil
	}
	var servicesNode *yaml.Node
	for _, kv := range p.pairs(root) {
		switch kv.key {
		case "services":
			servicesNode = kv.val
		case "version", "name":
		default:
			p.add(kv.keyNode, "%s is not available here. Only \"services\" is read.", kv.key)
		}
	}
	if servicesNode == nil {
		if len(p.problems) == 0 {
			p.add(root, "Write at least one service under \"services:\".")
		}
		return nil
	}
	if servicesNode.Kind != yaml.MappingNode || len(servicesNode.Content) == 0 {
		p.add(servicesNode, "\"services\" must list at least one service, each with its name.")
		return nil
	}
	var out []protocol.Service
	names := map[string]bool{}
	for _, kv := range p.pairs(servicesNode) {
		if !NamePattern.MatchString(kv.key) {
			p.add(kv.keyNode, "The service name %q must be lowercase letters, digits and dashes, start with a letter and be at most 32 characters.", kv.key)
			continue
		}
		names[kv.key] = true
		out = append(out, p.service(kv.key, kv.keyNode, kv.val))
	}
	if len(out) > MaxServices {
		p.add(servicesNode, "At most %d containers can start for one step; there are %d.", MaxServices, len(out))
	}
	if len(p.problems) > 0 {
		return nil
	}
	for _, s := range out {
		for _, d := range s.DependsOn {
			if !names[d] {
				p.add(nil, "%s depends on %s, which is not in this text.", s.Name, d)
			}
		}
	}
	if len(p.problems) == 0 {
		if c := cycle(out); c != "" {
			p.add(nil, "depends_on goes in a circle through %s.", c)
		}
	}
	farmSeen := map[string]string{}
	for _, s := range out {
		for _, k := range sortedKeys(s.FarmEnv) {
			if prev, ok := farmSeen[k]; ok {
				p.add(nil, "%s is set in x-farm-env of both %s and %s.", k, prev, s.Name)
			}
			farmSeen[k] = s.Name
		}
	}
	return out
}

// yamlProblem turns a yaml error into a problem with its line when it has one.
func yamlProblem(err error) Problem {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "yaml: ")
	if strings.HasPrefix(msg, "line ") {
		rest := msg[5:]
		if i := strings.Index(rest, ":"); i > 0 {
			if n, e := strconv.Atoi(rest[:i]); e == nil {
				return Problem{Line: n, Message: "This is not valid YAML: " + strings.TrimSpace(rest[i+1:])}
			}
		}
	}
	return Problem{Message: "This is not valid YAML: " + msg}
}

type pair struct {
	key     string
	keyNode *yaml.Node
	val     *yaml.Node
}

// pairs lists the entries of a mapping, refusing duplicates, merge keys and keys that
// are not plain words.
func (p *parser) pairs(m *yaml.Node) []pair {
	var out []pair
	seen := map[string]bool{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			p.add(k, "A key must be a plain word.")
			continue
		}
		if k.Tag == "!!merge" || k.Value == "<<" {
			p.add(k, "Merge keys (<<) are not available here. Write the lines out.")
			continue
		}
		if seen[k.Value] {
			p.add(k, "%s is written twice.", k.Value)
			continue
		}
		seen[k.Value] = true
		out = append(out, pair{k.Value, k, v})
	}
	return out
}

// plain refuses anchors, aliases and tags anywhere below n.
func (p *parser) plain(n *yaml.Node) bool {
	ok := true
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.AliasNode {
			p.add(n, "Aliases (*name) are not available here. Write the lines out.")
			ok = false
			return
		}
		if n.Anchor != "" {
			p.add(n, "Anchors (&name) are not available here. Write the lines out.")
			ok = false
		}
		if n.Style&yaml.TaggedStyle != 0 {
			p.add(n, "YAML tags (!...) are not available here.")
			ok = false
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return ok
}

func (p *parser) service(name string, keyNode, n *yaml.Node) protocol.Service {
	s := protocol.Service{Name: name, Env: map[string]string{}, Command: []string{}, Entrypoint: []string{}, Tmpfs: []string{},
		DependsOn: []string{}, FarmEnv: map[string]string{}, MemoryMB: DefaultMemoryMB}
	if n.Kind != yaml.MappingNode {
		p.add(n, "%s must list its settings (at least image).", name)
		return s
	}
	sawImage := false
	for _, kv := range p.pairs(n) {
		switch kv.key {
		case "image":
			sawImage = true
			if v, ok := p.scalar(kv.val, "image"); ok {
				s.Image = v
				p.checkImage(kv.val, v)
			}
		case "command":
			s.Command = p.argv(kv.val, "command")
		case "entrypoint":
			s.Entrypoint = p.argv(kv.val, "entrypoint")
		case "environment":
			s.Env = p.env(kv.val, "environment", false)
		case "x-farm-env":
			s.FarmEnv = p.env(kv.val, "x-farm-env", true)
		case "healthcheck":
			s.Health = p.health(kv.val)
		case "tmpfs":
			s.Tmpfs = p.tmpfs(kv.val)
		case "depends_on":
			s.DependsOn = p.dependsOn(kv.val, name)
		case "mem_limit":
			if v, ok := p.scalar(kv.val, "mem_limit"); ok {
				if mb, ok := parseMemory(v); ok {
					s.MemoryMB = mb
				} else {
					p.add(kv.val, "mem_limit %q must be between %dm and %dg, written like 512m or 1g.", v, MinMemoryMB, MaxMemoryMB/1024)
				}
			}
		case "user":
			if v, ok := p.scalar(kv.val, "user"); ok {
				s.User = v
				if p.noDollar(kv.val, v, "user") && !userPattern.MatchString(v) {
					p.add(kv.val, "user %q must be a name or a number, like postgres or 999:999.", v)
				}
			}
		case "working_dir":
			if v, ok := p.scalar(kv.val, "working_dir"); ok {
				s.Workdir = v
				if p.noDollar(kv.val, v, "working_dir") && !cleanAbs(v) {
					p.add(kv.val, "working_dir %q must be a clean absolute path.", v)
				}
			}
		default:
			p.add(kv.keyNode, "%s", refusedKey(kv.key, name))
		}
	}
	if !sawImage {
		p.add(keyNode, "%s needs an image, for example image: postgres:17.", name)
	}
	return s
}

// refusedKey explains why a key is not in the subset.
func refusedKey(key, service string) string {
	switch key {
	case "volumes", "volumes_from", "configs", "secrets":
		return key + " are not available here. A service gets no files from the machine; the data lives in memory (tmpfs) and is removed after the step."
	case "ports", "expose":
		return key + " is not needed: the step reaches this service as " + service + "."
	case "privileged", "cap_add", "cap_drop", "security_opt", "devices", "pid", "ipc", "userns_mode", "sysctls", "ulimits", "device_cgroup_rules", "cgroup", "cgroup_parent", "uts":
		return key + " is not available here: a service never gets extra rights."
	case "network_mode", "networks", "extra_hosts", "dns", "hostname", "domainname", "links", "external_links", "mac_address":
		return key + " is not available here: every service joins the private network of the step."
	case "build":
		return "build is not available here. Use an image that already exists."
	case "env_file":
		return "env_file is not available here: it reads files from the machine. Write the values under environment."
	case "restart", "deploy", "scale", "profiles", "extends", "init", "labels", "logging", "stop_signal", "stop_grace_period", "container_name":
		return key + " is not available here: the worker decides how a service runs."
	case "cpus", "cpu_shares", "cpu_quota", "memswap_limit", "mem_reservation", "pids_limit", "shm_size":
		return key + " is not available here. Use mem_limit (64m to 4g)."
	}
	return key + " is not available here. These are: " + allowedKeysText + "."
}

func (p *parser) scalar(n *yaml.Node, what string) (string, bool) {
	if n.Kind != yaml.ScalarNode {
		p.add(n, "%s must be a single value.", what)
		return "", false
	}
	if n.Tag == "!!null" {
		p.add(n, "%s needs a value.", what)
		return "", false
	}
	if bad := badChars(n.Value); bad != "" {
		p.add(n, "%s must not contain %s.", what, bad)
		return "", false
	}
	return n.Value, true
}

// badChars names a control character that has no place in a value.
func badChars(s string) string {
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r':
			return "a line break"
		case r < 0x20 && r != '\t', r == 0x7f:
			return "a control character"
		}
	}
	return ""
}

func (p *parser) noDollar(n *yaml.Node, v, what string) bool {
	if strings.Contains(v, "$") {
		p.add(n, "$ is not available in %s. Only environment and x-farm-env values may use $$ (a dollar sign) and %s.", what, passwordMarker)
		return false
	}
	return true
}

func (p *parser) checkImage(n *yaml.Node, v string) {
	if !p.noDollar(n, v, "image") {
		return
	}
	if !imagePattern.MatchString(v) {
		p.add(n, "image %q is not a valid image name, for example postgres:17.", v)
	}
}

// argv reads command or entrypoint: a list, or a string split like a shell does.
func (p *parser) argv(n *yaml.Node, what string) []string {
	out := []string{}
	switch n.Kind {
	case yaml.ScalarNode:
		v, ok := p.scalar(n, what)
		if !ok || !p.noDollar(n, v, what) {
			return out
		}
		parts, err := splitCommand(v)
		if err != nil {
			p.add(n, "%s: %s.", what, err.Error())
			return out
		}
		return parts
	case yaml.SequenceNode:
		for _, it := range n.Content {
			v, ok := p.scalar(it, what)
			if !ok || !p.noDollar(it, v, what) {
				continue
			}
			out = append(out, v)
		}
		return out
	}
	p.add(n, "%s must be a text or a list.", what)
	return out
}

// env reads environment or x-farm-env: a map, or a list of NAME=value.
func (p *parser) env(n *yaml.Node, what string, forStep bool) map[string]string {
	out := map[string]string{}
	set := func(at *yaml.Node, k, v string) {
		if err := checkEnvName(k, forStep); err != nil {
			p.add(at, "%s", err.Error())
			return
		}
		if _, dup := out[k]; dup {
			p.add(at, "%s is set twice.", k)
			return
		}
		if err := checkEnvValue(v); err != nil {
			p.add(at, "%s: %s", k, err.Error())
			return
		}
		out[k] = v
	}
	switch n.Kind {
	case yaml.MappingNode:
		for _, kv := range p.pairs(n) {
			v, ok := p.scalar(kv.val, what+" "+kv.key)
			if ok {
				set(kv.keyNode, kv.key, v)
			}
		}
	case yaml.SequenceNode:
		for _, it := range n.Content {
			v, ok := p.scalar(it, what)
			if !ok {
				continue
			}
			k, val, found := strings.Cut(v, "=")
			if !found {
				p.add(it, "%s: write %s=value; a name alone would copy it from the machine.", what, k)
				continue
			}
			set(it, k, val)
		}
	default:
		p.add(n, "%s must be a list of NAME=value or a map.", what)
	}
	return out
}

func (p *parser) health(n *yaml.Node) *protocol.ServiceHealth {
	if n.Kind != yaml.MappingNode {
		p.add(n, "healthcheck must list its settings (test, interval, ...).")
		return nil
	}
	h := &protocol.ServiceHealth{Test: []string{}}
	secs := func(kv pair, dst *int) {
		v, ok := p.scalar(kv.val, "healthcheck "+kv.key)
		if !ok {
			return
		}
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 || d%time.Second != 0 || d > maxHealthSeconds*time.Second {
			p.add(kv.val, "healthcheck %s %q must be whole seconds up to 10 minutes, like 2s or 1m.", kv.key, v)
			return
		}
		*dst = int(d / time.Second)
	}
	for _, kv := range p.pairs(n) {
		switch kv.key {
		case "test":
			switch kv.val.Kind {
			case yaml.ScalarNode:
				v, ok := p.scalar(kv.val, "healthcheck test")
				if ok && p.noDollar(kv.val, v, "healthcheck test") {
					h.Test = []string{"CMD-SHELL", v}
				}
			case yaml.SequenceNode:
				var t []string
				good := true
				for _, it := range kv.val.Content {
					v, ok := p.scalar(it, "healthcheck test")
					if !ok || !p.noDollar(it, v, "healthcheck test") {
						good = false
						continue
					}
					t = append(t, v)
				}
				if good {
					if len(t) == 0 || (t[0] != "CMD" && t[0] != "CMD-SHELL" && t[0] != "NONE") {
						p.add(kv.val, "healthcheck test must start with CMD, CMD-SHELL or NONE.")
					} else if t[0] == "NONE" {
						h.Disable = true
					} else {
						h.Test = t
					}
				}
			default:
				p.add(kv.val, "healthcheck test must be a text or a list.")
			}
		case "interval":
			secs(kv, &h.IntervalS)
		case "timeout":
			secs(kv, &h.TimeoutS)
		case "start_period":
			secs(kv, &h.StartPeriodS)
		case "retries":
			if v, ok := p.scalar(kv.val, "healthcheck retries"); ok {
				r, err := strconv.Atoi(v)
				if err != nil || r < 0 || r > maxRetries {
					p.add(kv.val, "healthcheck retries must be a number from 0 to %d.", maxRetries)
				} else {
					h.Retries = r
				}
			}
		case "disable":
			if v, ok := p.scalar(kv.val, "healthcheck disable"); ok {
				switch v {
				case "true":
					h.Disable = true
				case "false":
				default:
					p.add(kv.val, "healthcheck disable must be true or false.")
				}
			}
		default:
			p.add(kv.keyNode, "healthcheck %s is not available here. These are: test, interval, timeout, retries, start_period, disable.", kv.key)
		}
	}
	if h.Disable {
		h.Test = []string{}
	}
	return h
}

func (p *parser) tmpfs(n *yaml.Node) []string {
	out := []string{}
	add := func(it *yaml.Node) {
		v, ok := p.scalar(it, "tmpfs")
		if !ok {
			return
		}
		if err := checkTmpfs(v); err != nil {
			p.add(it, "%s", err.Error())
			return
		}
		out = append(out, v)
	}
	switch n.Kind {
	case yaml.ScalarNode:
		add(n)
	case yaml.SequenceNode:
		for _, it := range n.Content {
			add(it)
		}
	default:
		p.add(n, "tmpfs must be a path or a list of paths.")
	}
	return out
}

func (p *parser) dependsOn(n *yaml.Node, self string) []string {
	out := []string{}
	add := func(at *yaml.Node, d string) {
		if !NamePattern.MatchString(d) {
			p.add(at, "depends_on %q is not a service name.", d)
			return
		}
		if d == self {
			p.add(at, "%s cannot depend on itself.", self)
			return
		}
		out = append(out, d)
	}
	switch n.Kind {
	case yaml.SequenceNode:
		for _, it := range n.Content {
			if v, ok := p.scalar(it, "depends_on"); ok {
				add(it, v)
			}
		}
	case yaml.MappingNode:
		for _, kv := range p.pairs(n) {
			add(kv.keyNode, kv.key)
			switch kv.val.Kind {
			case yaml.MappingNode:
				for _, c := range p.pairs(kv.val) {
					if c.key != "condition" {
						p.add(c.keyNode, "depends_on %s: only condition is read.", c.key)
					}
				}
			case yaml.ScalarNode:
				if kv.val.Tag != "!!null" {
					p.add(kv.val, "depends_on %s must list condition, or nothing.", kv.key)
				}
			default:
				p.add(kv.val, "depends_on %s must list condition, or nothing.", kv.key)
			}
		}
	default:
		p.add(n, "depends_on must be a list of service names.")
	}
	return out
}

// parseMemory reads 512m, 1g, 512mb, 1gb or a number of bytes that is whole megabytes.
func parseMemory(v string) (int, bool) {
	m := memoryPattern.FindStringSubmatch(strings.ToLower(v))
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, false
	}
	var mb int64
	switch m[2] {
	case "m", "mb":
		mb = n
	case "g", "gb":
		mb = n * 1024
	default:
		if n%(1<<20) != 0 {
			return 0, false
		}
		mb = n >> 20
	}
	if mb < MinMemoryMB || mb > MaxMemoryMB {
		return 0, false
	}
	return int(mb), true
}

// splitCommand splits a text like a shell does (quotes and backslashes) without
// running one. "" gives no words; "a ”" gives a and an empty word.
func splitCommand(s string) ([]string, error) {
	out := []string{}
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		case c == '\'':
			inWord = true
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, errors.New("a ' is not closed")
			}
			cur.WriteString(s[i+1 : i+1+j])
			i += j + 1
		case c == '"':
			inWord = true
			i++
			closed := false
			for ; i < len(s); i++ {
				if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
					cur.WriteByte(s[i+1])
					i++
					continue
				}
				if s[i] == '"' {
					closed = true
					break
				}
				cur.WriteByte(s[i])
			}
			if !closed {
				return nil, errors.New("a \" is not closed")
			}
		case c == '\\':
			if i+1 >= len(s) {
				return nil, errors.New("a \\ at the end has nothing to escape")
			}
			inWord = true
			i++
			cur.WriteByte(s[i])
		default:
			inWord = true
			cur.WriteByte(c)
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out, nil
}

// Expand turns "$$" into "$" and "${FARM_PASSWORD}" into password. A project secret
// reference ${NAME} stays as it is (see ExpandWith).
func Expand(value, password string) string {
	return ExpandWith(value, password, nil)
}

// ExpandWith is Expand that also turns ${NAME} into secrets[NAME]. A reference whose
// name is not in secrets stays as written, so a missing value never becomes an empty
// one. It looks at the text once from left to right, so a value is never expanded
// again. Any other $ stays as it is (Validate refuses it before).
func ExpandWith(value, password string, secrets map[string]string) string {
	if !strings.Contains(value, "$") {
		return value
	}
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '$' {
			if i+1 < len(value) && value[i+1] == '$' {
				b.WriteByte('$')
				i++
				continue
			}
			if name, n := refAt(value, i); n > 0 {
				switch {
				case name == protocol.EnvFarmPassword:
					b.WriteString(password)
					i += n - 1
					continue
				case secretRefName(name):
					if v, ok := secrets[name]; ok {
						b.WriteString(v)
						i += n - 1
						continue
					}
				}
			}
		}
		b.WriteByte(value[i])
	}
	return b.String()
}

// refAt reads "${NAME}" at v[i]. n is its length in bytes, 0 when v[i:] does not start
// with one.
func refAt(v string, i int) (name string, n int) {
	if !strings.HasPrefix(v[i:], "${") {
		return "", 0
	}
	end := strings.IndexByte(v[i:], '}')
	if end < 0 {
		return "", 0
	}
	return v[i+2 : i+end], end + 1
}

// secretRefName says whether name may be referenced as a project secret: the secret
// name pattern, and not a name the worker keeps for itself.
func secretRefName(name string) bool {
	return pipeline.SecretNamePattern.MatchString(name) && !protocol.ReservedSecretName(name)
}

// Refs lists the project secrets a value references as ${NAME}, in order, without
// ${FARM_PASSWORD}. It reads the text as Expand and checkEnvValue do.
func Refs(value string) []string {
	var out []string
	for i := 0; i < len(value); i++ {
		if value[i] != '$' {
			continue
		}
		if i+1 < len(value) && value[i+1] == '$' {
			i++
			continue
		}
		if name, n := refAt(value, i); n > 0 {
			if secretRefName(name) && !slices.Contains(out, name) {
				out = append(out, name)
			}
			i += n - 1
		}
	}
	return out
}

// SecretRefs lists, sorted and once, the project secrets the environment and the
// x-farm-env values of the services reference.
func SecretRefs(svcs []protocol.Service) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range svcs {
		for _, m := range []map[string]string{s.Env, s.FarmEnv} {
			for _, v := range m {
				for _, n := range Refs(v) {
					if !seen[n] {
						seen[n] = true
						out = append(out, n)
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// checkEnvValue accepts only $$, ${FARM_PASSWORD} and ${NAME} of a project secret as
// uses of the dollar sign.
func checkEnvValue(v string) error {
	if len(v) > maxEnvValueBytes {
		return errors.New("the value is too long")
	}
	if bad := badChars(v); bad != "" {
		return fmt.Errorf("the value must not contain %s", bad)
	}
	for i := 0; i < len(v); i++ {
		if v[i] != '$' {
			continue
		}
		if i+1 < len(v) && v[i+1] == '$' {
			i++
			continue
		}
		if name, n := refAt(v, i); n > 0 {
			if name == protocol.EnvFarmPassword || secretRefName(name) {
				i += n - 1
				continue
			}
			if pipeline.SecretNamePattern.MatchString(name) {
				return fmt.Errorf("%s is a reserved name: use another secret name", name)
			}
		}
		return fmt.Errorf("a $ must be written $$, or be %s or ${SECRET_NAME} of a project secret", passwordMarker)
	}
	return nil
}

func checkEnvName(k string, forStep bool) error {
	if forStep {
		if !pipeline.SecretNamePattern.MatchString(k) {
			return fmt.Errorf("the variable name %q must be capital letters, digits and _, like DATABASE_URL", k)
		}
		if protocol.ReservedServiceEnv(k) {
			return errors.New(protocol.ReservedServiceEnvMessage(k))
		}
		return nil
	}
	if !serviceEnvName.MatchString(k) {
		return fmt.Errorf("the variable name %q must be letters, digits, _ and .", k)
	}
	return nil
}

func cleanAbs(p string) bool {
	return pathPattern.MatchString(p) && path.Clean(p) == p
}

func checkTmpfs(p string) error {
	if !cleanAbs(p) || p == "/" {
		return fmt.Errorf("tmpfs %q must be a clean absolute path, like /var/lib/postgresql/data", p)
	}
	for _, bad := range []string{"/proc", "/sys", "/dev"} {
		if p == bad || strings.HasPrefix(p, bad+"/") {
			return fmt.Errorf("tmpfs %q is not available here", p)
		}
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// cycle returns the name of a service on a depends_on circle, or "".
func cycle(svcs []protocol.Service) string {
	deps := map[string][]string{}
	for _, s := range svcs {
		deps[s.Name] = s.DependsOn
	}
	state := map[string]int{} // 1 on the path, 2 done
	var visit func(n string) string
	visit = func(n string) string {
		switch state[n] {
		case 1:
			return n
		case 2:
			return ""
		}
		state[n] = 1
		for _, d := range deps[n] {
			if c := visit(d); c != "" {
				return c
			}
		}
		state[n] = 2
		return ""
	}
	for _, s := range svcs {
		if c := visit(s.Name); c != "" {
			return c
		}
	}
	return ""
}

// Validate checks a typed list again. The worker calls it before it runs anything, and
// the server calls it on what it is about to send. It accepts everything Parse returns.
func Validate(svcs []protocol.Service) error {
	if len(svcs) > MaxServices {
		return fmt.Errorf("at most %d containers can start for one step; there are %d", MaxServices, len(svcs))
	}
	names := map[string]bool{}
	for _, s := range svcs {
		if !NamePattern.MatchString(s.Name) {
			return fmt.Errorf("the service name %q is not valid", s.Name)
		}
		if names[s.Name] {
			return fmt.Errorf("the service %s is listed twice", s.Name)
		}
		names[s.Name] = true
	}
	farm := map[string]string{}
	for _, s := range svcs {
		if err := validateOne(s, names); err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
		for k := range s.FarmEnv {
			if prev, ok := farm[k]; ok {
				return fmt.Errorf("%s is set for the step by both %s and %s", k, prev, s.Name)
			}
			farm[k] = s.Name
		}
	}
	if c := cycle(svcs); c != "" {
		return fmt.Errorf("depends_on goes in a circle through %s", c)
	}
	return nil
}

func validateOne(s protocol.Service, names map[string]bool) error {
	if s.Image == "" || strings.HasPrefix(s.Image, "-") || !imagePattern.MatchString(s.Image) {
		return fmt.Errorf("the image %q is not valid", s.Image)
	}
	for name, v := range s.Env {
		if err := checkEnvName(name, false); err != nil {
			return err
		}
		if err := checkEnvValue(v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	for name, v := range s.FarmEnv {
		if err := checkEnvName(name, true); err != nil {
			return err
		}
		if err := checkEnvValue(v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if len(s.Entrypoint) > 0 && s.Entrypoint[0] == "" {
		return errors.New("the entrypoint starts with an empty word")
	}
	for _, list := range [][]string{s.Command, s.Entrypoint} {
		for _, a := range list {
			if strings.Contains(a, "$") || badChars(a) != "" {
				return errors.New("a command word has a $ or a control character")
			}
		}
	}
	if s.User != "" && !userPattern.MatchString(s.User) {
		return fmt.Errorf("the user %q is not valid", s.User)
	}
	if s.Workdir != "" && !cleanAbs(s.Workdir) {
		return fmt.Errorf("the working directory %q is not valid", s.Workdir)
	}
	for _, t := range s.Tmpfs {
		if err := checkTmpfs(t); err != nil {
			return err
		}
	}
	if s.MemoryMB < MinMemoryMB || s.MemoryMB > MaxMemoryMB {
		return fmt.Errorf("the memory %d MB must be between %d and %d", s.MemoryMB, MinMemoryMB, MaxMemoryMB)
	}
	for _, d := range s.DependsOn {
		if !names[d] || d == s.Name {
			return fmt.Errorf("depends_on %q is not another service of this step", d)
		}
	}
	if h := s.Health; h != nil {
		if err := validateHealth(h); err != nil {
			return err
		}
	}
	return nil
}

func validateHealth(h *protocol.ServiceHealth) error {
	for _, v := range []int{h.IntervalS, h.TimeoutS, h.StartPeriodS} {
		if v < 0 || v > maxHealthSeconds {
			return errors.New("a health check time must be 0 to 600 seconds")
		}
	}
	if h.Retries < 0 || h.Retries > maxRetries {
		return fmt.Errorf("health check retries must be 0 to %d", maxRetries)
	}
	for _, a := range h.Test {
		if strings.Contains(a, "$") || badChars(a) != "" {
			return errors.New("a health check word has a $ or a control character")
		}
	}
	if h.Disable {
		if len(h.Test) > 0 {
			return errors.New("a disabled health check has no test")
		}
		return nil
	}
	if len(h.Test) > 0 {
		if h.Test[0] != "CMD" && h.Test[0] != "CMD-SHELL" {
			return errors.New("a health check test must start with CMD or CMD-SHELL")
		}
		if len(h.Test) < 2 {
			return errors.New("a health check test needs a command")
		}
	}
	return nil
}

// Order returns the services so that each comes after the ones it depends on, and
// otherwise in the given order. A list with a circle (Validate refuses it) comes back
// with the rest in the given order.
func Order(svcs []protocol.Service) []protocol.Service {
	out := make([]protocol.Service, 0, len(svcs))
	done := map[string]bool{}
	left := append([]protocol.Service(nil), svcs...)
	for len(left) > 0 {
		progressed := false
		var rest []protocol.Service
		for _, s := range left {
			ready := true
			for _, d := range s.DependsOn {
				if !done[d] && has(svcs, d) {
					ready = false
					break
				}
			}
			if ready {
				out = append(out, s)
				done[s.Name] = true
				progressed = true
			} else {
				rest = append(rest, s)
			}
		}
		if !progressed {
			return append(out, rest...)
		}
		left = rest
	}
	return out
}

func has(svcs []protocol.Service, name string) bool {
	for _, s := range svcs {
		if s.Name == name {
			return true
		}
	}
	return false
}
