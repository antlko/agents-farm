package harness

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/protocol"
)

func localProfile(h string) config.Profile {
	return config.Profile{Harness: h, Model: "qwen3-coder", Endpoint: "http://host.docker.internal:8791", Context: 65536}
}

func TestOpenCodeFinishOnRealRuns(t *testing.T) {
	ok := OpenCode{}.Finish(0, lines(t, "opencode_success.jsonl"), nil)
	if ok.Kind != OK || ok.Text != "Done: wrote hello.txt" || ok.Usage.InputTokens != 250 || ok.Usage.OutputTokens != 28 {
		t.Errorf("success: %+v", ok)
	}
	// a failed tool call is the agent's business: exit 0 and a final text
	if te := (OpenCode{}).Finish(0, lines(t, "opencode_tool_error.jsonl"), nil); te.Kind != OK {
		t.Errorf("tool error: %+v", te)
	}
	if a := (OpenCode{}).Finish(1, lines(t, "opencode_auth.jsonl"), nil); a.Kind != SignIn {
		t.Errorf("401: %+v", a)
	}
	u := OpenCode{}.Finish(1, lines(t, "opencode_unreachable.jsonl"), nil)
	if u.Kind != Failed || !strings.Contains(u.Message, "did not answer") || !strings.Contains(u.Message, "ECONNREFUSED") {
		t.Errorf("unreachable: %+v", u)
	}
	if f := (OpenCode{}).Finish(1, nil, nil); f.Kind != Failed {
		t.Errorf("no output: %+v", f)
	}
}

func TestOpenCodeForbiddenIsNotASignInProblem(t *testing.T) {
	l := [][]byte{[]byte(`{"type":"error","error":{"type":"provider.auth","message":"Forbidden","status":403}}`)}
	if out := (OpenCode{}).Finish(1, l, nil); out.Kind != Failed {
		t.Errorf("only 401 means sign in: %+v", out)
	}
}

func TestOpenCodeRenderHasNoRawJSON(t *testing.T) {
	for _, f := range []string{"opencode_success.jsonl", "opencode_tool_error.jsonl", "opencode_unreachable.jsonl", "opencode_auth.jsonl"} {
		out := render(OpenCode{}, lines(t, f))
		if strings.Contains(out, `"sessionID"`) {
			t.Errorf("%s: raw JSON in the log: %s", f, out)
		}
		recs(t, out)
	}
	got := recs(t, render(OpenCode{}, lines(t, "opencode_success.jsonl")))
	var kinds []string
	for _, r := range got {
		kinds = append(kinds, r.Kind)
	}
	want := []string{protocol.LogTool, protocol.LogOutput, protocol.LogMessage, protocol.LogStatus}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Errorf("kinds %v, want %v", kinds, want)
	}
}

func TestInterestingKeepsOpenCodeResultLines(t *testing.T) {
	for _, l := range lines(t, "opencode_success.jsonl") {
		if strings.Contains(string(l), `"type":"text"`) && !Interesting(l) {
			t.Error("the final text must be kept")
		}
	}
}

func TestOpenCodeCommandAndConfig(t *testing.T) {
	p := localProfile("opencode")
	cmd := strings.Join(OpenCode{}.Command(protocol.Assignment{Model: "ignored"}, p), " ")
	if cmd != "opencode run --standalone --format json --auto -m local/qwen3-coder" {
		t.Errorf("command: %s", cmd)
	}
	files := LocalFiles(p)
	body := files[".config/opencode/opencode.json"]
	var cfg map[string]any
	if err := json.Unmarshal([]byte(body), &cfg); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	for _, want := range []string{`"baseURL": "http://host.docker.internal:8791/v1"`, `"apiKey": "{env:FARM_LOCAL_API_KEY}"`, `"model": "local/qwen3-coder"`, `"context": 65536`, `"input": 61440`, `"autoupdate": false`} {
		if !strings.Contains(body, want) {
			t.Errorf("config lacks %s:\n%s", want, body)
		}
	}
	if LocalFiles(localProfile("codex")) != nil {
		t.Error("Codex has no config file")
	}
	env := LocalEnv(p, "")
	// the repository's own opencode.json must not win (verified: it redirected the model)
	if env[LocalKeyEnv] != LocalPlaceholderKey || env["OPENCODE_DISABLE_PROJECT_CONFIG"] != "1" || len(env) != 2 {
		t.Errorf("env %v", env)
	}
	if LocalEnv(p, "sekret")[LocalKeyEnv] != "sekret" {
		t.Error("the stored key is used")
	}
}

func TestClaudeLocalCommandAndEnv(t *testing.T) {
	p := localProfile("claude")
	cmd := strings.Join(Claude{}.Command(protocol.Assignment{Model: "claude-opus-5-6", Effort: "high", Subagents: []protocol.Subagent{{Name: "x"}}}, p), " ")
	if !strings.Contains(cmd, "--model qwen3-coder") || strings.Contains(cmd, "opus") || strings.Contains(cmd, "--effort") || strings.Contains(cmd, "--agents") {
		t.Errorf("a local claude uses the profile's model only: %s", cmd)
	}
	env := LocalEnv(p, "k1234567")
	for k, v := range map[string]string{"ANTHROPIC_BASE_URL": "http://host.docker.internal:8791", "ANTHROPIC_AUTH_TOKEN": "k1234567", "ANTHROPIC_MODEL": "qwen3-coder",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL": "qwen3-coder", "CLAUDE_CODE_MAX_CONTEXT_TOKENS": "65536", "CLAUDE_CODE_MAX_OUTPUT_TOKENS": "8192", "DISABLE_TELEMETRY": "1"} {
		if env[k] != v {
			t.Errorf("%s=%q, want %q", k, env[k], v)
		}
	}
	if !strings.Contains(cmd, "--settings /farm/home/.farm-local/claude-settings.json") {
		t.Errorf("the settings of the command line outrank the repository's: %s", cmd)
	}
	var st struct{ Env map[string]string }
	body := LocalFiles(p)[LocalClaudeSettingsRel]
	if err := json.Unmarshal([]byte(body), &st); err != nil || st.Env["ANTHROPIC_BASE_URL"] != "http://host.docker.internal:8791" || strings.Contains(body, "AUTH_TOKEN") {
		t.Errorf("settings file (no key in it): %v %s", err, body)
	}
	if _, ok := env["CLAUDE_CODE_SIMPLE"]; ok {
		t.Error("CLAUDE_CODE_SIMPLE must stay off")
	}
	if _, ok := env["ANTHROPIC_API_KEY"]; ok {
		t.Error("no Anthropic key for a local model")
	}
}

func TestCodexLocalCommand(t *testing.T) {
	cmd := Codex{}.Command(protocol.Assignment{Model: "gpt-6.2-sol", Effort: "high"}, localProfile("codex"))
	s := strings.Join(cmd, "\x00")
	for _, want := range []string{"-s\x00danger-full-access", "-m\x00qwen3-coder", `model_provider="local"`, `model_providers.local.base_url="http://host.docker.internal:8791/v1"`,
		`model_providers.local.wire_api="responses"`, `model_providers.local.env_key="FARM_LOCAL_API_KEY"`, "model_context_window=65536", "check_for_update_on_startup=false"} {
		if !strings.Contains(s, want) {
			t.Errorf("lacks %q: %q", want, cmd)
		}
	}
	if strings.Contains(s, "gpt-") || strings.Contains(s, "reasoning_effort") || cmd[len(cmd)-1] != "-" {
		t.Errorf("the step's model and effort are ignored, the prompt is read from stdin: %q", cmd)
	}
}

func TestLocalAddHostsOnlyForDockerInternal(t *testing.T) {
	if got := LocalAddHosts(localProfile("claude")); len(got) != 1 || got[0] != "host.docker.internal:host-gateway" {
		t.Errorf("%v", got)
	}
	p := localProfile("claude")
	p.Endpoint = "http://gpu-box.tail1234.ts.net:8792"
	if LocalAddHosts(p) != nil {
		t.Error("another machine needs no host entry")
	}
}

// The OpenCode version in the image recipe is the one that was verified.
func TestOpenCodeVersionMatchesTheImage(t *testing.T) {
	m := regexp.MustCompile(`OPENCODE_VERSION=(\S+)`).FindSubmatch(container.OpenCodeTemplate())
	if m == nil || string(m[1]) != OpenCodeVersion {
		t.Fatalf("image recipe has %q, harness says %s", m, OpenCodeVersion)
	}
	if !strings.Contains(string(container.OpenCodeTemplate()), "@opencode/cli@") || strings.Contains(string(container.OpenCodeTemplate()), "opencode-ai@") {
		t.Error("the package is @opencode/cli")
	}
	_ = os.Stdout
}

func TestLocalEffortPerProgram(t *testing.T) {
	// OpenCode: settings.reasoningEffort on the model; verified against a real OpenCode 2.6.7,
	// which then sends reasoning_effort in the chat request. Nothing is written without an effort.
	p := localProfile("opencode")
	var cfg struct {
		Providers map[string]struct {
			Models map[string]struct {
				Settings map[string]any `json:"settings"`
			} `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal([]byte(LocalFiles(p)[".config/opencode/opencode.json"]), &cfg); err != nil || cfg.Providers["local"].Models["qwen3-coder"].Settings != nil {
		t.Fatalf("no effort, no settings: %v %+v", err, cfg)
	}
	p.Effort = "xhigh"
	if err := json.Unmarshal([]byte(LocalFiles(p)[".config/opencode/opencode.json"]), &cfg); err != nil || cfg.Providers["local"].Models["qwen3-coder"].Settings["reasoningEffort"] != "xhigh" {
		t.Fatalf("%v %+v", err, cfg)
	}
	// Claude Code: two variables, in the environment and in the settings file
	c := localProfile("claude")
	c.Effort = "medium"
	if env := LocalEnv(c, ""); env["CLAUDE_CODE_EFFORT_LEVEL"] != "medium" || env["CLAUDE_CODE_ALWAYS_ENABLE_EFFORT"] != "1" {
		t.Errorf("%v", env)
	}
	if body := LocalFiles(c)[LocalClaudeSettingsRel]; !strings.Contains(body, `"CLAUDE_CODE_EFFORT_LEVEL": "medium"`) || strings.Contains(body, "ANTHROPIC_AUTH_TOKEN") {
		t.Errorf("%s", body)
	}
	c.Effort = ""
	if env := LocalEnv(c, ""); env["CLAUDE_CODE_EFFORT_LEVEL"] != "" || env["CLAUDE_CODE_ALWAYS_ENABLE_EFFORT"] != "" {
		t.Errorf("%v", env)
	}
	// Codex: a -c setting on the command line
	x := localProfile("codex")
	x.Effort = "low"
	cmd := strings.Join(Codex{}.Command(protocol.Assignment{}, x), " ")
	if !strings.Contains(cmd, `-c model_reasoning_effort="low"`) {
		t.Errorf("%s", cmd)
	}
	x.Effort = ""
	if strings.Contains(strings.Join(Codex{}.Command(protocol.Assignment{}, x), " "), "reasoning") {
		t.Error("an effort that was not set is not sent")
	}
}
