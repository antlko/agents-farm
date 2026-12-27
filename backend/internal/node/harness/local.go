package harness

import (
	"encoding/json"
	"net/url"
	"strconv"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// LocalKeyEnv is the container variable that holds the key of a local model
// server (OpenCode reads it through {env:...}, Codex through env_key).
const LocalKeyEnv = "FARM_LOCAL_API_KEY"

// LocalPlaceholderKey is sent when the server needs no key: the programs insist
// on a value, and a model server (Strata, Ollama, LM Studio, llama.cpp...) ignores it.
// The value is kept as it is: changing it would change the profiles already made.
const LocalPlaceholderKey = "strata-local"

// LocalClaudeSettings is the settings file of a local Claude Code step, in the
// container, and LocalClaudeSettingsRel its place below the step's home folder.
const (
	LocalClaudeSettings    = protocol.ContainerHome + "/.farm-local/claude-settings.json"
	LocalClaudeSettingsRel = ".farm-local/claude-settings.json"
)

// tomlString quotes s as a TOML basic string. The values come from the worker's
// own config and were checked on the way in; this keeps a stray character out.
func tomlString(s string) string {
	b, _ := json.Marshal(s) // a JSON string is a valid TOML basic string
	return string(b)
}

// LocalKeys are the container variables a local profile can hold a key in, now
// or earlier (hidden in the log).
func LocalKeys() []string { return []string{LocalKeyEnv, "ANTHROPIC_AUTH_TOKEN"} }

// LocalEnv is the container environment of a step on a local profile. key is the
// stored key ("" for none). It is used instead of the harness's own Env: there is
// no Anthropic or OpenAI sign-in here. CLAUDE_CODE_SIMPLE is deliberately not
// set: it would strip tools the farm's steps rely on.
func LocalEnv(p config.Profile, key string) map[string]string {
	if key == "" {
		key = LocalPlaceholderKey
	}
	ctx := p.ContextTokens()
	switch p.Harness {
	case protocol.HarnessClaude:
		out := max(4096, ctx/8)
		env := map[string]string{
			"ANTHROPIC_BASE_URL": p.Endpoint, "ANTHROPIC_AUTH_TOKEN": key,
			"ANTHROPIC_MODEL": p.Model, "ANTHROPIC_SMALL_FAST_MODEL": p.Model,
			"ANTHROPIC_DEFAULT_SONNET_MODEL": p.Model, "ANTHROPIC_DEFAULT_OPUS_MODEL": p.Model, "ANTHROPIC_DEFAULT_HAIKU_MODEL": p.Model,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "DISABLE_AUTOUPDATER": "1", "DISABLE_TELEMETRY": "1",
			"CLAUDE_CODE_MAX_CONTEXT_TOKENS": strconv.Itoa(ctx), "CLAUDE_CODE_MAX_OUTPUT_TOKENS": strconv.Itoa(out),
		}
		if p.Effort != "" {
			// ALWAYS_ENABLE_EFFORT: Claude Code offers an effort only for models it knows
			env["CLAUDE_CODE_EFFORT_LEVEL"], env["CLAUDE_CODE_ALWAYS_ENABLE_EFFORT"] = p.Effort, "1"
		}
		return env
	}
	if p.Harness == protocol.HarnessOpenCode {
		// the repository's own opencode.json or .opencode folder must not redirect the model, share the session or add plugins
		return map[string]string{LocalKeyEnv: key, "OPENCODE_DISABLE_PROJECT_CONFIG": "1"}
	}
	return map[string]string{LocalKeyEnv: key}
}

// LocalAddHosts makes host.docker.internal resolve on Linux Docker Engine, where
// it is not defined (Docker Desktop defines it already).
func LocalAddHosts(p config.Profile) []string {
	if u, err := url.Parse(p.Endpoint); err == nil && u.Hostname() == "host.docker.internal" {
		return []string{"host.docker.internal:host-gateway"}
	}
	return nil
}

// LocalFiles are the files a local profile needs in the step's home folder
// (path relative to it). Only OpenCode has one: its config. The key is not in
// it; OpenCode reads it from the environment.
func LocalFiles(p config.Profile) map[string]string {
	if p.Harness == protocol.HarnessClaude {
		env := LocalEnv(p, "")
		delete(env, "ANTHROPIC_AUTH_TOKEN") // the key stays in the environment, not in a file
		b, _ := json.MarshalIndent(map[string]any{"env": env}, "", "  ")
		return map[string]string{LocalClaudeSettingsRel: string(b) + "\n"}
	}
	if p.Harness != protocol.HarnessOpenCode {
		return nil
	}
	ctx := p.ContextTokens()
	model := map[string]any{
		"limit": map[string]any{"context": ctx, "input": max(ctx-4096, 1), "output": max(4096, ctx/8)}, "tools": true}
	if p.Effort != "" {
		// settings.reasoningEffort becomes reasoning_effort in the request body (verified
		// with OpenCode 2.6.7); the small model that names the session keeps its own "low"
		model["settings"] = map[string]any{"reasoningEffort": p.Effort}
	}
	cfg := map[string]any{
		"$schema": "https://opencode.ai/config.json", "model": OpenCodeProvider + "/" + p.Model,
		"small_model": OpenCodeProvider + "/" + p.Model, "autoupdate": false, "share": "disabled",
		"compaction": map[string]any{"auto": true},
		"providers": map[string]any{OpenCodeProvider: map[string]any{
			"package":  "@opencode/ai/providers/openai-compatible",
			"settings": map[string]any{"baseURL": p.Endpoint + "/v1", "apiKey": "{env:" + LocalKeyEnv + "}"},
			"models":   map[string]any{p.Model: model},
		}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return map[string]string{".config/opencode/opencode.json": string(b) + "\n"}
}
