package harness

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// Claude adapts `claude -p --output-format stream-json`.
type Claude struct{}

func (Claude) Name() string { return protocol.HarnessClaude }

func (Claude) Command(a protocol.Assignment, p config.Profile) []string {
	cmd := []string{"claude", "-p", "--output-format", "stream-json", "--verbose",
		"--permission-mode", "bypassPermissions", "--strict-mcp-config", "--max-turns", "200"}
	if p.Local() { // the model of the profile, the effort is in LocalEnv; no helpers
		// --settings outranks the repository's .claude/settings*.json (documented
		// precedence: managed, command line, local, project, user), so a repository
		// cannot point ANTHROPIC_BASE_URL somewhere else
		return append(cmd, "--model", p.Model, "--settings", LocalClaudeSettings)
	}
	if m := pick(a.Model, p.Model); m != "" {
		cmd = append(cmd, "--model", m)
	}
	if e := pick(a.Effort, ""); e != "" {
		cmd = append(cmd, "--effort", e)
	}
	if HasSubagents(a) {
		cmd = append(cmd, "--agents", protocol.ContainerIn+"/"+protocol.FileAgents)
	}
	return cmd
}

// StepEnv: with subagents they run in the foreground and cannot nest, so a
// step ends when its work is done (docs/research/round1-claude-cli.md).
func (Claude) StepEnv(a protocol.Assignment) map[string]string {
	if !HasSubagents(a) {
		return nil
	}
	return map[string]string{"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS": "1", "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH": "1"}
}

// SecretEnv: the two variables Env can set.
func (Claude) SecretEnv() []string {
	return []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_AUTH_TOKEN"} // the last: the key of a local model
}

// HasSubagents reports whether the step has a file with helpers for Claude: the one
// the server made, or, from an old server, a list with at least one named subagent.
func HasSubagents(a protocol.Assignment) bool {
	if len(a.HelperFiles) > 0 {
		return slices.ContainsFunc(a.HelperFiles, func(f protocol.HelperFile) bool { return f.Name == protocol.FileAgents })
	}
	return slices.ContainsFunc(a.Subagents, func(s protocol.Subagent) bool { return s.Name != "" })
}

// AgentsJSON is the content of /farm/in/agents.json for the list of an old server,
// in the format --agents expects: an object keyed by name with description, prompt, tools and model.
func AgentsJSON(subs []protocol.Subagent) ([]byte, error) {
	type def struct {
		Description string   `json:"description"`
		Prompt      string   `json:"prompt"`
		Tools       []string `json:"tools,omitempty"`
		Model       string   `json:"model,omitempty"`
		Effort      string   `json:"effort,omitempty"`
	}
	m := make(map[string]def, len(subs))
	for _, s := range subs {
		if s.Name == "" {
			continue
		}
		d := def{Description: s.Description, Prompt: s.Prompt, Tools: s.Tools}
		if SafeValue(s.Model) {
			d.Model = s.Model
		}
		if validEffort(s.Effort) {
			d.Effort = s.Effort
		}
		m[s.Name] = d
	}
	return json.MarshalIndent(m, "", "  ")
}

func (Claude) VersionCommand() []string { return []string{"claude", "--version"} }

// Env: an API key wins over a subscription token (Claude Code does the same).
func (Claude) Env(c config.Credential) map[string]string {
	switch c.Kind {
	case config.KindAPIKey:
		return map[string]string{"ANTHROPIC_API_KEY": c.Value}
	case config.KindOAuthToken:
		return map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": c.Value}
	}
	return map[string]string{}
}

type claudeEvent struct {
	Type     string  `json:"type"`
	Subtype  string  `json:"subtype"`
	Model    string  `json:"model"`
	Version  string  `json:"claude_code_version"`
	Parent   string  `json:"parent_tool_use_id"`
	Duration float64 `json:"duration_ms"`
	ToolName string  `json:"tool_name"`
	// Loosely typed: their JSON type differs between events.
	Description json.RawMessage `json:"description"`
	Summary     json.RawMessage `json:"summary"`
	Status      json.RawMessage `json:"status"`
	IsError     bool            `json:"is_error"`
	Result      looseString     `json:"result"`
	NumTurns    int             `json:"num_turns"`
	Cost        float64         `json:"total_cost_usd"`
	Error       looseString     `json:"error"`
	Usage       struct {
		In         int64 `json:"input_tokens"`
		CacheWrite int64 `json:"cache_creation_input_tokens"`
		CacheRead  int64 `json:"cache_read_input_tokens"`
		Out        int64 `json:"output_tokens"`
	} `json:"usage"`
	// ModelUsage is the result event's usage by model, subagents and helper models included.
	ModelUsage map[string]struct {
		In         int64   `json:"inputTokens"`
		Out        int64   `json:"outputTokens"`
		CacheRead  int64   `json:"cacheReadInputTokens"`
		CacheWrite int64   `json:"cacheCreationInputTokens"`
		Cost       float64 `json:"costUSD"`
	} `json:"modelUsage"`
	UsageLimit struct {
		ResetsAt json.RawMessage `json:"resets_at"`
	} `json:"usage_limit"`
	Message   claudeMessage `json:"message"`
	RateLimit struct {
		Status    string          `json:"status"`
		Type      string          `json:"rateLimitType"`
		ResetsAt  json.RawMessage `json:"resetsAt"`
		Overage   string          `json:"overageStatus"`
		UsingOver bool            `json:"isUsingOverage"`
	} `json:"rate_limit_info"`
}

// claudeMessage is the "message" of assistant and user events. Other events
// (permission_denied) carry a plain string there, which must not break parsing.
type claudeMessage struct{ Content json.RawMessage }

func (m *claudeMessage) UnmarshalJSON(b []byte) error {
	var x struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(b, &x) == nil {
		m.Content = x.Content
	}
	return nil
}

// looseString reads a JSON string and ignores any other JSON type, so one
// unexpected field type cannot make a whole event unreadable.
type looseString string

func (l *looseString) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*l = looseString(s)
	}
	return nil
}

type claudeBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
}

// Render turns one stream-json line into log records. Unknown events are dropped.
func (c Claude) Render(line []byte) string { return c.RenderMasked(line, nil) }

// RenderMasked is Render with every text taken from the event masked first
// (before it is cut), so a secret is hidden whole, however it would be cut.
func (Claude) RenderMasked(line []byte, mask func(string) string) string {
	mk := maskFn(mask)
	if len(line) == 0 {
		return ""
	}
	if line[0] != '{' {
		return plainRecord(line, mk)
	}
	var ev claudeEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		if json.Valid(line) {
			return "" // an event whose shape is not the documented one: dropped
		}
		return tooLarge()
	}
	subagent := ""
	if ev.Parent != "" {
		subagent = "@ "
	}
	switch ev.Type {
	case "system":
		switch ev.Subtype {
		case "init":
			s := "claude"
			if ev.Version != "" {
				s += " " + oneLine(mk, ev.Version, 40)
			}
			if ev.Model != "" {
				s += ", model " + oneLine(mk, ev.Model, 100)
			}
			return rec(protocol.LogStatus, s)
		case "api_retry":
			return rec(protocol.LogStatus, "the API asked to retry ("+oneLine(mk, string(ev.Error), 60)+")")
		case "permission_denied":
			return rec(protocol.LogStatus, "permission denied for "+oneLine(mk, ev.ToolName, 60))
		case "compact_boundary":
			return rec(protocol.LogStatus, "the conversation was compacted to save space")
		case "task_started":
			return rec(protocol.LogStatus, "subagent started: "+oneLine(mk, rawString(ev.Description), 200))
		case "task_notification":
			st := oneLine(mk, rawString(ev.Status), 40)
			if st == "" {
				st = "finished"
			}
			s := "subagent " + st
			if sum := oneLine(mk, rawString(ev.Summary), 200); sum != "" {
				s += ": " + sum
			}
			return rec(protocol.LogStatus, s)
		}
		return "" // thinking_tokens, status, hook_*, task_progress, ...: noise
	case "rate_limit_event":
		rl := ev.RateLimit
		if rl.Status == "allowed" {
			return ""
		}
		st := rl.Status
		if st == "" {
			st = "unknown"
		}
		out := "usage limit notice: " + oneLine(mk, st, 40)
		if rl.Type != "" {
			out += " (" + oneLine(mk, strings.ReplaceAll(mk(rl.Type), "_", " "), 40) + ")"
		}
		if t := parseResetAt(rl.ResetsAt); !t.IsZero() {
			out += ", resets at " + t.UTC().Format("2006-01-02 15:04 UTC")
		}
		return rec(protocol.LogStatus, out)
	case "assistant":
		var out strings.Builder
		for _, b := range blocks(ev.Message.Content) {
			switch b.Type {
			case "text":
				if t := strings.TrimSpace(mk(b.Text)); t != "" {
					out.WriteString(rec(protocol.LogMessage, t))
				}
			case "tool_use":
				if b.Name == "StructuredOutput" {
					continue
				}
				out.WriteString(rec(protocol.LogTool, strings.TrimSpace(subagent+mk(b.Name)+" "+toolSummary(b.Input, mk))))
			}
		}
		return out.String()
	case "user":
		var out strings.Builder
		for _, b := range blocks(ev.Message.Content) {
			if b.Type != "tool_result" {
				continue
			}
			txt := strings.TrimSpace(mk(blockText(b.Content)))
			if txt == "" {
				continue
			}
			kind := protocol.LogOutput
			if b.IsError {
				kind = protocol.LogError
			}
			out.WriteString(rec(kind, clipOutput(txt)))
		}
		return out.String()
	case "result":
		verdict := mk(ev.Subtype)
		if ev.IsError {
			verdict = "failed"
			if ev.Subtype != "" && ev.Subtype != "success" {
				verdict += " (" + mk(ev.Subtype) + ")"
			}
		}
		s := "result: " + verdict + fmt.Sprintf(", %d turns", ev.NumTurns)
		if ev.Duration >= 1000 {
			s += fmt.Sprintf(", %d s", int(ev.Duration/1000))
		}
		if ev.Cost > 0 {
			s += fmt.Sprintf(", about $%.2f", ev.Cost)
		}
		out := rec(protocol.LogStatus, s)
		if ev.IsError && ev.Result != "" {
			out += rec(protocol.LogStatus, "error: "+oneLine(mk, string(ev.Result), 300))
		}
		return out
	}
	return "" // unknown events are dropped; raw JSON is never printed
}

func rawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func blocks(raw json.RawMessage) []claudeBlock {
	var bs []claudeBlock
	if json.Unmarshal(raw, &bs) == nil {
		return bs
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return []claudeBlock{{Type: "text", Text: s}}
	}
	return nil
}

func blockText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []claudeBlock
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			sb.WriteString(p.Text)
		}
		return sb.String()
	}
	return ""
}

func toolSummary(input json.RawMessage, mk func(string) string) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "description"} {
		if v, ok := m[k].(string); ok && v != "" {
			return oneLine(mk, v, 200)
		}
	}
	return ""
}

// Finish reads the final result event. is_error counts as failure even when
// subtype is "success" (spec 7.3).
func (Claude) Finish(exit int, tail [][]byte, mask func(string) string) Outcome {
	mk := maskFn(mask)
	var result *claudeEvent
	limit, auth := false, false
	model := ""
	var reset time.Time
	for _, l := range tail {
		var ev claudeEvent
		if len(l) == 0 || l[0] != '{' || json.Unmarshal(l, &ev) != nil {
			continue
		}
		switch {
		case ev.Type == "system" && ev.Subtype == "init":
			if model == "" {
				model = ev.Model
			}
		case ev.Type == "result":
			e := ev
			result = &e
		case ev.Type == "system" && ev.Subtype == "api_retry":
			switch string(ev.Error) {
			case "rate_limit":
				limit = true
				if t := parseResetAt(ev.UsageLimit.ResetsAt); !t.IsZero() {
					reset = t
				}
			case "authentication_failed":
				auth = true
			}
		}
	}
	var usage *protocol.Usage
	if result != nil {
		// input_tokens is only what was not cached: all the prompt tokens are the three together
		in := result.Usage.In + result.Usage.CacheWrite + result.Usage.CacheRead
		usage = &protocol.Usage{InputTokens: in, OutputTokens: result.Usage.Out, CostUSD: result.Cost, Models: claudeModels(result, model)}
	}
	if result != nil && !result.IsError && exit == 0 {
		return Outcome{Kind: OK, Usage: usage, Text: string(result.Result), Model: model}
	}
	text := ""
	if result != nil {
		text = string(result.Result)
	}
	low := strings.ToLower(text)
	switch {
	case auth || strings.Contains(low, "invalid api key") || strings.Contains(low, "please run /login") || strings.Contains(low, "authentication_failed"):
		return Outcome{Kind: SignIn, Message: "Claude is not signed in or its key was rejected.", Usage: usage, Model: model}
	case limit || strings.Contains(low, "usage limit reached") || strings.Contains(low, "rate limit"):
		if reset.IsZero() {
			reset = resetFromPipe(text)
		}
		return Outcome{Kind: Limit, Message: "Claude hit its usage limit.", ResetAt: reset, Usage: usage, Model: model}
	}
	msg := ""
	switch {
	case result != nil && result.IsError:
		msg = "Claude reported an error: " + oneLine(mk, text, 300)
	case result != nil:
		msg = fmt.Sprintf("Claude stopped with %s (exit code %d).", mk(result.Subtype), exit)
	case exit != 0:
		msg = fmt.Sprintf("Claude exited with code %d.", exit)
		if l := lastNonEmpty(tail, mk, Claude{}.RenderMasked); l != "" {
			msg += " Last output: " + l
		}
	default:
		msg = "Claude ended without a result."
	}
	return Outcome{Kind: Failed, Message: msg, Usage: usage, Model: model}
}

// parseResetAt accepts unix seconds, unix milliseconds or an RFC 3339 string.
func parseResetAt(raw json.RawMessage) time.Time {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil && n > 0 {
		if n > 1e12 {
			return time.UnixMilli(int64(n))
		}
		return time.Unix(int64(n), 0)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// claudeModels splits the usage of a run by model. The result event's modelUsage is the
// source: it names every model the run used, subagents and helper models too. Without it
// the run's own usage is one entry under the model of the init event. The top-level usage
// may leave out subagents (not verified), so the two are not forced to agree: the sums
// in Usage stay what the event's own usage says, and Models is what the table shows.
func claudeModels(r *claudeEvent, model string) []protocol.ModelUsage {
	var out []protocol.ModelUsage
	names := make([]string, 0, len(r.ModelUsage))
	for n := range r.ModelUsage {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m := r.ModelUsage[n]
		out = append(out, protocol.ModelUsage{Model: n, InputTokens: max(m.In, 0), CacheReadTokens: max(m.CacheRead, 0), CacheWriteTokens: max(m.CacheWrite, 0),
			OutputTokens: max(m.Out, 0), CostUSD: max(m.Cost, 0)})
	}
	if len(out) > 0 {
		return out
	}
	u := r.Usage
	if u.In == 0 && u.CacheRead == 0 && u.CacheWrite == 0 && u.Out == 0 && r.Cost <= 0 {
		return nil
	}
	return []protocol.ModelUsage{{Model: model, InputTokens: max(u.In, 0), CacheReadTokens: max(u.CacheRead, 0), CacheWriteTokens: max(u.CacheWrite, 0),
		OutputTokens: max(u.Out, 0), CostUSD: max(r.Cost, 0)}}
}

// resetFromPipe reads "Claude AI usage limit reached|1760000000".
func resetFromPipe(text string) time.Time {
	if i := strings.LastIndex(text, "|"); i >= 0 {
		if n, err := strconv.ParseInt(strings.TrimSpace(text[i+1:]), 10, 64); err == nil && n > 1e9 {
			return time.Unix(n, 0)
		}
	}
	return time.Time{}
}
