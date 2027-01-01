package harness

import (
	"encoding/json"
	"fmt"
	"strings"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// OpenCodeVersion is the @opencode/cli version the farm builds into its extra
// image layer. Verified on 2026-12-25 against 2.6.7 with a fake OpenAI-compatible
// server (testdata/opencode_*.jsonl are real captured runs). The package
// "opencode-ai" is the old 1.x line: do not use it.
const OpenCodeVersion = "2.6.7"

// OpenCodeProvider is the provider id written into opencode.json.
const OpenCodeProvider = "local"

// OpenCode adapts `opencode run --format json`. Only for a local profile (a model
// on a URL): the profile's endpoint and model go into opencode.json in the
// step's home (LocalFiles). Events are JSON lines {type, timestamp, sessionID,
// part|error}: step_start, text, reasoning, tool_use, step_finish, retry, error.
// It exits 0 even when a tool call failed, and 1 for any error.
type OpenCode struct{}

func (OpenCode) Name() string { return protocol.HarnessOpenCode }

// Command: --standalone keeps OpenCode from starting a background service; the
// prompt comes from stdin (verified with a file redirect); the working folder is
// the container's, /workspace.
func (OpenCode) Command(a protocol.Assignment, p config.Profile) []string {
	return []string{"opencode", "run", "--standalone", "--format", "json", "--auto", "-m", OpenCodeProvider + "/" + p.Model}
}

func (OpenCode) StepEnv(protocol.Assignment) map[string]string { return nil }
func (OpenCode) SecretEnv() []string                           { return []string{LocalKeyEnv} }
func (OpenCode) VersionCommand() []string                      { return []string{"opencode", "--version"} }

// Env: there is no sign-in of its own; the key of a local profile is set by LocalEnv.
func (OpenCode) Env(config.Credential) map[string]string { return map[string]string{} }

type opencodeEvent struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Status  int    `json:"status"`
	} `json:"error"`
	Part struct {
		Text   string   `json:"text"`
		Tool   string   `json:"tool"`
		Reason string   `json:"reason"`
		Cost   float64  `json:"cost"`
		Tokens ocTokens `json:"tokens"`
		State  struct {
			Status string          `json:"status"`
			Input  json.RawMessage `json:"input"`
			Output looseString     `json:"output"`
			Error  looseString     `json:"error"`
		} `json:"state"`
	} `json:"part"`
}

// ocTokens is what one OpenCode step used. Input leaves the cached tokens out.
type ocTokens struct {
	Input  int64 `json:"input"`
	Output int64 `json:"output"`
	Cache  struct {
		Read  int64 `json:"read"`
		Write int64 `json:"write"`
	} `json:"cache"`
}

func (t ocTokens) in() int64 { return t.Input + t.Cache.Read + t.Cache.Write }

// ocToolSummary is the one-line view of a tool's input: the command or the path.
func ocToolSummary(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "path", "filePath", "pattern", "url", "query", "description"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func (o OpenCode) Render(line []byte) string { return o.RenderMasked(line, nil) }

// RenderMasked turns one `opencode run --format json` line into log records.
func (OpenCode) RenderMasked(line []byte, mask func(string) string) string {
	mk := maskFn(mask)
	if len(line) == 0 {
		return ""
	}
	if line[0] != '{' {
		return plainRecord(line, mk)
	}
	var ev opencodeEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		if json.Valid(line) {
			return ""
		}
		return tooLarge()
	}
	switch ev.Type {
	case "text":
		if t := strings.TrimSpace(mk(ev.Part.Text)); t != "" {
			return rec(protocol.LogMessage, t)
		}
	case "tool_use":
		st := ev.Part.State
		if st.Status != "completed" && st.Status != "error" {
			return ""
		}
		head := rec(protocol.LogTool, oneLine(mk, ev.Part.Tool+" "+ocToolSummary(st.Input), 200))
		if st.Status == "error" {
			return head + rec(protocol.LogError, clipOutput(strings.TrimSpace(mk(string(st.Error)))))
		}
		if out := strings.TrimSpace(mk(string(st.Output))); out != "" {
			return head + rec(protocol.LogOutput, clipOutput(out))
		}
		return head
	case "step_finish":
		if ev.Part.Reason == "stop" {
			return rec(protocol.LogStatus, fmt.Sprintf("finished (%d input, %d output tokens)", ev.Part.Tokens.in(), ev.Part.Tokens.Output))
		}
	case "retry":
		return rec(protocol.LogStatus, "retrying: "+oneLine(mk, ev.Error.Message, 200))
	case "error":
		return rec(protocol.LogStatus, "error: "+oneLine(mk, ev.Error.Message, 300))
	}
	return "" // steps start, reasoning and unknown events are dropped; raw JSON is never printed
}

// Finish classifies the end of the run. A model that cannot be reached or that
// rejects the key ends with an error event and exit code 1; the runner adds where
// the local server is and how to fix it.
func (OpenCode) Finish(exit int, tail [][]byte, mask func(string) string) Outcome {
	mk := maskFn(mask)
	var in, out int64
	var fresh, cacheRead, cacheWrite int64
	var errEv *opencodeEvent
	var text string
	for _, l := range tail {
		var ev opencodeEvent
		if len(l) == 0 || l[0] != '{' || json.Unmarshal(l, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "text":
			if t := strings.TrimSpace(ev.Part.Text); t != "" {
				text = t
			}
		case "step_finish":
			in += ev.Part.Tokens.in()
			out += ev.Part.Tokens.Output
			fresh += ev.Part.Tokens.Input
			cacheRead += ev.Part.Tokens.Cache.Read
			cacheWrite += ev.Part.Tokens.Cache.Write
		case "error":
			e := ev
			errEv = &e
		}
	}
	usage := &protocol.Usage{InputTokens: in, OutputTokens: out}
	if in > 0 || out > 0 {
		// Input already leaves the cache out. The events have a "reasoning" count, but whether
		// it is inside output is not verified, so it is not reported (0 = unknown).
		usage.Models = []protocol.ModelUsage{{InputTokens: max(fresh, 0), CacheReadTokens: max(cacheRead, 0), CacheWriteTokens: max(cacheWrite, 0), OutputTokens: out}}
	}
	if exit == 0 && errEv == nil {
		return Outcome{Kind: OK, Usage: usage, Text: text}
	}
	if errEv != nil {
		e := errEv.Error
		if e.Status == 401 {
			return Outcome{Kind: SignIn, Message: "The model server rejected the key.", Usage: usage}
		}
		msg := e.Message
		if strings.Contains(e.Type, "transport") {
			msg = "The model server did not answer (" + msg + ")"
		}
		return Outcome{Kind: Failed, Message: "OpenCode failed: " + oneLine(mk, msg, 300), Usage: usage}
	}
	msg := fmt.Sprintf("OpenCode exited with code %d.", exit)
	if l := lastNonEmpty(tail, mk, OpenCode{}.RenderMasked); l != "" {
		msg += " Last output: " + l
	}
	return Outcome{Kind: Failed, Message: msg, Usage: usage}
}
