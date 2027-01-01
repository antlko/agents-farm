package harness

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// Codex adapts `codex exec --json`. Event types (spec/agent-clis, checked
// 2026-12-22 for @openai/codex 0.179.0): thread.started{thread_id},
// turn.started, turn.completed{usage}, turn.failed{error:{message}},
// item.started/updated/completed{item}, error{message}. There is no
// documented rate-limit or auth event, so those are classified from message
// text, conservatively; unknown events are kept as raw lines.
type Codex struct{}

func (Codex) Name() string { return protocol.HarnessCodex }

func (Codex) Command(a protocol.Assignment, p config.Profile) []string {
	cmd := []string{"codex", "exec", "--json", "-s", "danger-full-access", "--skip-git-repo-check", "-C", protocol.ContainerWorkspace}
	if p.Local() {
		cmd = append(cmd, "-m", p.Model)
		for _, kv := range [][2]string{
			{"model_provider", "local"}, {"model_providers.local.name", "Local model"},
			{"model_providers.local.base_url", p.Endpoint + "/v1"}, {"model_providers.local.wire_api", "responses"},
			{"model_providers.local.env_key", LocalKeyEnv},
		} {
			cmd = append(cmd, "-c", kv[0]+"="+tomlString(kv[1]))
		}
		cmd = append(cmd, "-c", "model_context_window="+strconv.Itoa(p.ContextTokens()),
			"-c", "check_for_update_on_startup=false", "-c", "model_providers.local.stream_idle_timeout_ms=600000")
		if p.Effort != "" {
			cmd = append(cmd, "-c", "model_reasoning_effort="+tomlString(p.Effort))
		}
		return append(cmd, "-")
	}
	if m := pick(a.Model, p.Model); m != "" {
		cmd = append(cmd, "-m", m)
	}
	if e := pick(a.Effort, ""); e != "" {
		cmd = append(cmd, "-c", `model_reasoning_effort="`+e+`"`)
	}
	return append(cmd, "-") // "-" reads the prompt from stdin
}

func (Codex) StepEnv(protocol.Assignment) map[string]string { return nil }

// SecretEnv: the variables Env can set that hold a secret (CODEX_HOME is a path).
func (Codex) SecretEnv() []string {
	return []string{"CODEX_API_KEY", "OPENAI_API_KEY", LocalKeyEnv} // the last: the key of a local model
}

func (Codex) VersionCommand() []string { return []string{"codex", "--version"} }

// Env: CODEX_API_KEY is documented for `codex exec`; another page names
// OPENAI_API_KEY, so both are passed (UNVERIFIED which one wins).
func (Codex) Env(c config.Credential) map[string]string {
	switch c.Kind {
	case config.KindAPIKey:
		return map[string]string{"CODEX_API_KEY": c.Value, "OPENAI_API_KEY": c.Value}
	case config.KindCodexAuth:
		return map[string]string{"CODEX_HOME": CodexHomeMount}
	}
	return map[string]string{}
}

type codexEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage struct {
		In     int64 `json:"input_tokens"`
		Cached int64 `json:"cached_input_tokens"`
		Out    int64 `json:"output_tokens"`
		Reason int64 `json:"reasoning_output_tokens"`
	} `json:"usage"`
	Item struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Command string `json:"command"`
		Status  string `json:"status"`
		Exit    *int   `json:"exit_code"`
		Output  string `json:"aggregated_output"`
		Changes []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"changes"`
	} `json:"item"`
}

// Render turns one `codex exec --json` line into log records.
func (c Codex) Render(line []byte) string { return c.RenderMasked(line, nil) }

// RenderMasked is Render with every text taken from the event masked first.
func (Codex) RenderMasked(line []byte, mask func(string) string) string {
	mk := maskFn(mask)
	if len(line) == 0 {
		return ""
	}
	if line[0] != '{' {
		return plainRecord(line, mk)
	}
	var ev codexEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		if json.Valid(line) {
			return ""
		}
		return tooLarge()
	}
	switch ev.Type {
	case "thread.started":
		return rec(protocol.LogStatus, "codex")
	case "turn.completed":
		return rec(protocol.LogStatus, fmt.Sprintf("turn finished (%d input, %d output tokens)", ev.Usage.In, ev.Usage.Out))
	case "turn.failed":
		return rec(protocol.LogStatus, "turn failed: "+oneLine(mk, ev.Error.Message, 300))
	case "error":
		return rec(protocol.LogStatus, "error: "+oneLine(mk, ev.Message, 300))
	case "item.completed", "item.started":
		switch ev.Item.Type {
		case "agent_message", "assistant_message":
			if ev.Type == "item.completed" {
				if t := strings.TrimSpace(mk(ev.Item.Text)); t != "" {
					return rec(protocol.LogMessage, t)
				}
			}
		case "command_execution":
			if ev.Type == "item.started" {
				return rec(protocol.LogTool, "Bash "+oneLine(mk, ev.Item.Command, 200))
			}
			out := strings.TrimSpace(mk(ev.Item.Output))
			failed := ev.Item.Exit != nil && *ev.Item.Exit != 0
			switch {
			case failed && out != "":
				return rec(protocol.LogError, clipOutput(out))
			case failed:
				return rec(protocol.LogError, fmt.Sprintf("exit code %d", *ev.Item.Exit))
			case out != "":
				return rec(protocol.LogOutput, clipOutput(out))
			}
		case "file_change":
			if ev.Type == "item.completed" {
				var paths []string
				for _, c := range ev.Item.Changes {
					paths = append(paths, c.Path)
				}
				return rec(protocol.LogTool, "Edit "+oneLine(mk, strings.Join(paths, " "), 200))
			}
		}
	}
	return "" // reasoning and unknown events are dropped; raw JSON is never printed
}

var codexLimitWords = []string{"usage limit", "rate limit", "quota", "too many requests"}
var codexAuthWords = []string{"unauthorized", "invalid api key", "incorrect api key", "not logged in", "log in", "login", "authentication", "401"}

func (Codex) Finish(exit int, tail [][]byte, mask func(string) string) Outcome {
	mk := maskFn(mask)
	var in, out, cached, reason int64
	var failMsg, text string
	completed := false
	for _, l := range tail {
		var ev codexEvent
		if len(l) == 0 || l[0] != '{' || json.Unmarshal(l, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "item.completed":
			if (ev.Item.Type == "agent_message" || ev.Item.Type == "assistant_message") && strings.TrimSpace(ev.Item.Text) != "" {
				text = strings.TrimSpace(ev.Item.Text)
			}
		case "turn.completed":
			completed = true
			in += ev.Usage.In
			out += ev.Usage.Out
			cached += ev.Usage.Cached
			reason += ev.Usage.Reason
		case "turn.failed":
			failMsg = ev.Error.Message
		case "error":
			if failMsg == "" {
				failMsg = ev.Message
			}
		}
	}
	usage := &protocol.Usage{InputTokens: in, OutputTokens: out}
	if in > 0 || out > 0 {
		// cached_input_tokens is a part of input_tokens, reasoning_output_tokens a part of
		// output_tokens; the model is not in the events (the runner names it)
		usage.Models = []protocol.ModelUsage{{InputTokens: max(in-cached, 0), CacheReadTokens: max(cached, 0), OutputTokens: out, ReasoningTokens: max(reason, 0)}}
	}
	if exit == 0 && failMsg == "" && completed {
		return Outcome{Kind: OK, Usage: usage, Text: text}
	}
	low := strings.ToLower(failMsg)
	for _, w := range codexLimitWords {
		if strings.Contains(low, w) {
			return Outcome{Kind: Limit, Message: "Codex hit its usage limit.", Usage: usage}
		}
	}
	for _, w := range codexAuthWords {
		if strings.Contains(low, w) {
			return Outcome{Kind: SignIn, Message: "Codex is not signed in or its key was rejected.", Usage: usage}
		}
	}
	if exit == 0 && failMsg == "" {
		// exit 0 but no turn.completed: treat a missing end as failure.
		return Outcome{Kind: Failed, Message: "Codex ended without finishing a turn.", Usage: usage}
	}
	msg := fmt.Sprintf("Codex exited with code %d.", exit)
	if failMsg != "" {
		msg = "Codex failed: " + oneLine(mk, failMsg, 300)
	} else if l := lastNonEmpty(tail, mk, Codex{}.RenderMasked); l != "" {
		msg += " Last output: " + l
	}
	return Outcome{Kind: Failed, Message: msg, Usage: usage}
}
