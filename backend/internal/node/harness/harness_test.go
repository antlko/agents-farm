package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

func lines(t *testing.T, name string) [][]byte {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out [][]byte
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		out = append(out, append([]byte(nil), sc.Bytes()...))
	}
	return out
}

// render returns the raw records of all lines (each starts with U+001E).
func render(h Harness, ls [][]byte) string {
	var out []string
	for _, l := range ls {
		if r := h.Render(l); r != "" {
			out = append(out, r)
		}
	}
	return strings.Join(out, "")
}

// recs parses rendered output with the shared parser; the log must have no plain text.
func recs(t *testing.T, rendered string) []protocol.LogRec {
	t.Helper()
	plain, rs := protocol.ParseLog(rendered)
	if plain != "" {
		t.Fatalf("plain text before the first record: %q", plain)
	}
	return rs
}

func TestClaudeCommandAndEnv(t *testing.T) {
	cmd := strings.Join(Claude{}.Command(protocol.Assignment{}, config.Profile{Model: "opus"}), " ")
	for _, want := range []string{"claude -p", "--output-format stream-json", "--verbose", "--permission-mode bypassPermissions", "--strict-mcp-config", "--max-turns 200", "--model opus"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command lacks %q: %s", want, cmd)
		}
	}
	if strings.Contains(strings.Join(Claude{}.Command(protocol.Assignment{}, config.Profile{}), " "), "--model") {
		t.Error("--model must be absent when no model is set")
	}
	if e := (Claude{}).Env(config.Credential{Kind: config.KindAPIKey, Value: "k"}); e["ANTHROPIC_API_KEY"] != "k" || len(e) != 1 {
		t.Errorf("api key env %v", e)
	}
	if e := (Claude{}).Env(config.Credential{Kind: config.KindOAuthToken, Value: "t"}); e["CLAUDE_CODE_OAUTH_TOKEN"] != "t" {
		t.Errorf("oauth env %v", e)
	}
}

func TestClaudeRenderAndFinishSuccess(t *testing.T) {
	ls := lines(t, "claude_success.jsonl")
	got := render(Claude{}, ls)
	want := []protocol.LogRec{
		{Kind: "s", Text: "claude, model claude-sonnet-5"},
		{Kind: "m", Text: "I will add the file."},
		{Kind: "t", Text: "Bash echo hi > a.txt"},
		{Kind: "o", Text: "done\nmore"},
		{Kind: "s", Text: "result: success, 3 turns, about $0.01"},
	}
	if got := recs(t, got); !reflect.DeepEqual(got, want) {
		t.Errorf("records %+v\nwant %+v", got, want)
	}
	if render(Claude{}, ls) != got {
		t.Error("render is not deterministic")
	}
	o := Claude{}.Finish(0, ls, nil)
	if o.Kind != OK || o.Usage == nil || o.Usage.InputTokens != 1200 || o.Usage.OutputTokens != 340 || o.Usage.CostUSD != 0.0123 {
		t.Fatalf("outcome %+v", o)
	}
	if o.Text != "All done" || o.Model != "claude-sonnet-5" {
		t.Fatalf("final text and model: %+v", o)
	}
}

func TestClaudeIsErrorIsFailureEvenWithSuccessSubtype(t *testing.T) {
	o := Claude{}.Finish(0, lines(t, "claude_is_error_success.jsonl"), nil)
	if o.Kind != Failed || !strings.Contains(o.Message, "API Error: 500") {
		t.Fatalf("outcome %+v", o)
	}
}

func TestClaudeLimitAndAuth(t *testing.T) {
	o := Claude{}.Finish(1, lines(t, "claude_rate_limit.jsonl"), nil)
	if o.Kind != Limit || !o.ResetAt.Equal(time.Unix(1893456000, 0)) {
		t.Fatalf("limit outcome %+v", o)
	}
	o = Claude{}.Finish(1, lines(t, "claude_auth.jsonl"), nil)
	if o.Kind != SignIn {
		t.Fatalf("auth outcome %+v", o)
	}
	// api_retry without a bad ending is not a failure
	ls := append(lines(t, "claude_rate_limit.jsonl")[:2], lines(t, "claude_success.jsonl")[3])
	if o := (Claude{}).Finish(0, ls, nil); o.Kind != OK {
		t.Fatalf("retry then success must be ok: %+v", o)
	}
}

func TestClaudeUtilizationAndOverage(t *testing.T) {
	now := time.Unix(1800000000, 0)
	event := func(fields string) []byte {
		return []byte(`{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"five_hour","resetsAt":1800007200,` + fields + `}}`)
	}
	// exactly 1 may be 1 or 100 percent: a number only when the window is rejected
	if w := (Claude{}).Limits([][]byte{event(`"status":"allowed","utilization":1`)}, now).Windows; len(w) != 1 || w[0].Percent != nil {
		t.Fatalf("ambiguous value must not be shown: %+v", w)
	}
	if w := (Claude{}).Limits([][]byte{event(`"status":"rejected","utilization":1`)}, now).Windows; len(w) != 1 || w[0].Percent == nil || *w[0].Percent != 100 {
		t.Fatalf("rejected and 1 is full: %+v", w)
	}
	// a later "not using overage" takes back an earlier "using"
	s := Claude{}.Limits([][]byte{event(`"isUsingOverage":true`), event(`"isUsingOverage":false`)}, now)
	if s.Extra == nil || s.Extra.InUse {
		t.Fatalf("overage must clear: %+v", s.Extra)
	}
	// the report says credits are enabled, not that they pay now
	report := []byte(`{"type":"assistant","usage_report":{"rate_limits":{"limits":[],"extra_usage":{"is_enabled":true,"monthly_limit":5000,"used_credits":0,"currency":"usd"}}}}`)
	if s := (Claude{}).Limits([][]byte{report}, now); s.Extra == nil || s.Extra.InUse {
		t.Fatalf("enabled is not in use: %+v", s.Extra)
	}
	if s := (Claude{}).Limits([][]byte{event(`"isUsingOverage":true`), report}, now); s.Extra == nil || !s.Extra.InUse || *s.Extra.LimitCents != 5000 {
		t.Fatalf("a report keeps what the event said: %+v", s.Extra)
	}
}

func TestClaudeNoResultAndNonJSON(t *testing.T) {
	o := Claude{}.Finish(2, [][]byte{[]byte("boom: segfault")}, nil)
	if o.Kind != Failed || !strings.Contains(o.Message, "code 2") || !strings.Contains(o.Message, "segfault") {
		t.Fatalf("%+v", o)
	}
	if got := (Claude{}).Render([]byte("plain text")); got != protocol.LogRecord("x", "plain text") {
		t.Fatalf("a line that is not JSON is kept as text (kind x), got %q", got)
	}
	if got := (Claude{}).Render([]byte(`{"type":"stream_event","x":1}`)); got != "" {
		t.Fatalf("an unknown event is dropped, raw JSON is never printed, got %q", got)
	}
}

func TestCodexCommandEnvAndRender(t *testing.T) {
	cmd := Codex{}.Command(protocol.Assignment{}, config.Profile{Model: "gpt-x"})
	want := []string{"codex", "exec", "--json", "-s", "danger-full-access", "--skip-git-repo-check", "-C", "/workspace", "-m", "gpt-x", "-"}
	if strings.Join(cmd, " ") != strings.Join(want, " ") {
		t.Fatalf("command %v", cmd)
	}
	e := Codex{}.Env(config.Credential{Kind: config.KindAPIKey, Value: "k"})
	if e["CODEX_API_KEY"] != "k" || e["OPENAI_API_KEY"] != "k" {
		t.Fatalf("env %v", e)
	}
	if e := (Codex{}).Env(config.Credential{Kind: config.KindCodexAuth}); e["CODEX_HOME"] != CodexHomeMount {
		t.Fatalf("subscription env %v", e)
	}
	got := render(Codex{}, lines(t, "codex_success.jsonl"))
	wantRecs := []protocol.LogRec{
		{Kind: "s", Text: "codex"},
		{Kind: "t", Text: "Bash ls -la"},
		{Kind: "m", Text: "Finished the change."},
		{Kind: "s", Text: "turn finished (900 input, 200 output tokens)"},
	}
	if g := recs(t, got); !reflect.DeepEqual(g, wantRecs) {
		t.Errorf("records %+v\nwant %+v", g, wantRecs)
	}
}

func TestCodexFinish(t *testing.T) {
	o := Codex{}.Finish(0, lines(t, "codex_success.jsonl"), nil)
	if o.Kind != OK || o.Usage.InputTokens != 900 || o.Usage.OutputTokens != 200 || o.Text != "Finished the change." {
		t.Fatalf("%+v", o)
	}
	if o := (Codex{}).Finish(1, lines(t, "codex_limit.jsonl"), nil); o.Kind != Limit {
		t.Fatalf("limit %+v", o)
	}
	if o := (Codex{}).Finish(1, lines(t, "codex_auth.jsonl"), nil); o.Kind != SignIn {
		t.Fatalf("auth %+v", o)
	}
	o = Codex{}.Finish(1, lines(t, "codex_unknown.jsonl"), nil)
	if o.Kind != Failed || !strings.Contains(o.Message, "model overloaded") {
		t.Fatalf("unknown failure must stay a failure: %+v", o)
	}
	if got := (Codex{}).Render([]byte(`{"type":"future.event","x":1}`)); got != "" {
		t.Fatalf("an unknown event is dropped: %q", got)
	}
	if o := (Codex{}).Finish(0, nil, nil); o.Kind != Failed {
		t.Fatalf("exit 0 without turn.completed: %+v", o)
	}
}

func TestScript(t *testing.T) {
	s := Script{}
	if cmd := s.Command(protocol.Assignment{}, config.Profile{}); len(cmd) != 1 || cmd[0] != protocol.ContainerHarness {
		t.Fatal(cmd)
	}
	if s.Finish(0, nil, nil).Kind != OK || s.Finish(3, [][]byte{[]byte("oops")}, nil).Kind != Failed {
		t.Fatal("script exit mapping")
	}
	if For("claude") == nil || For("codex") == nil || For("script") == nil || For("nope") != nil {
		t.Fatal("For")
	}
}

func TestInterestingKeepsResultAndErrors(t *testing.T) {
	for _, l := range []string{`{"type":"result","x":1}`, `{"type":"system","subtype":"api_retry"}`, `{"type":"turn.failed"}`, `{"type":"error","message":"x"}`} {
		if !Interesting([]byte(l)) {
			t.Errorf("%s should be interesting", l)
		}
	}
	for _, l := range []string{`{"type":"system","subtype":"init","model":"m"}`, `{"type":"item.completed","item":{"type":"agent_message","text":"x"}}`} {
		if !Interesting([]byte(l)) {
			t.Errorf("%s must be kept: the model and the final text come from it", l)
		}
	}
	if Interesting([]byte(`{"type":"assistant"}`)) {
		t.Error("assistant lines are not interesting")
	}
}

func TestClaudeErrorResultSaysFailed(t *testing.T) {
	got := render(Claude{}, lines(t, "claude_is_error_success.jsonl"))
	if strings.Contains(got, "result: success") || !strings.Contains(got, "result: failed") || !strings.Contains(got, "API Error: 500") {
		t.Errorf("an is_error result must be shown as failed:\n%s", got)
	}
}

func TestClaudeRateLimitEventRendering(t *testing.T) {
	allowed := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","resetsAt":1767225600,"unifiedWindows":{}}}`
	if got := (Claude{}).Render([]byte(allowed)); got != "" {
		t.Errorf("allowed must render nothing, got %q", got)
	}
	warn := `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","resetsAt":1767225600}}`
	got := (Claude{}).Render([]byte(warn))
	if got != protocol.LogRecord("s", "usage limit notice: rejected (five hour), resets at 2026-01-01 00:00 UTC") || (Claude{}).Render([]byte(warn)) != got {
		t.Errorf("got %q", got)
	}
}

func TestClaudeCommandModelEffortSubagents(t *testing.T) {
	a := protocol.Assignment{Model: "claude-opus-5-6", Effort: "high",
		Subagents: []protocol.Subagent{{Name: "researcher", Description: "d", Prompt: "p", Tools: []string{"Read"}, Model: "haiku"}}}
	got := Claude{}.Command(a, config.Profile{Model: "sonnet"})
	want := []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "bypassPermissions",
		"--strict-mcp-config", "--max-turns", "200", "--model", "claude-opus-5-6", "--effort", "high", "--agents", "/farm/in/agents.json"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("command %v", got)
	}
	// the profile's model is the fallback
	got = Claude{}.Command(protocol.Assignment{}, config.Profile{Model: "sonnet"})
	if !strings.HasSuffix(strings.Join(got, " "), "--model sonnet") || strings.Contains(strings.Join(got, " "), "--effort") || strings.Contains(strings.Join(got, " "), "--agents") {
		t.Fatalf("fallback %v", got)
	}
	// text that is not a plain name is never passed on
	got = Claude{}.Command(protocol.Assignment{Model: "x; rm -rf /", Effort: `"--agents`}, config.Profile{})
	if strings.Contains(strings.Join(got, " "), "--model") || strings.Contains(strings.Join(got, " "), "--effort") {
		t.Fatalf("unsafe values must be dropped: %v", got)
	}
	env := Claude{}.StepEnv(a)
	if env["CLAUDE_CODE_DISABLE_BACKGROUND_TASKS"] != "1" || env["CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"] != "1" {
		t.Fatalf("env %v", env)
	}
	if (Claude{}).StepEnv(protocol.Assignment{}) != nil {
		t.Fatal("no subagents, no extra environment")
	}
}

func TestAgentsJSONFormat(t *testing.T) {
	b, err := AgentsJSON([]protocol.Subagent{
		{Name: "researcher", Description: "reads", Prompt: "Answer.", Tools: []string{"Read", "Grep"}, Model: "haiku"},
		{Name: "adviser", Description: "decides", Prompt: "Decide.", Tools: []string{}, Model: ""},
		{Name: "", Description: "nameless"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]map[string]any
	if err := json.Unmarshal(b, &m); err != nil || len(m) != 2 {
		t.Fatalf("%v %s", err, b)
	}
	r := m["researcher"]
	if r["description"] != "reads" || r["prompt"] != "Answer." || r["model"] != "haiku" || len(r["tools"].([]any)) != 2 {
		t.Fatalf("%v", r)
	}
	if _, has := m["adviser"]["model"]; has {
		t.Fatalf("an empty model is left out so the default applies: %v", m["adviser"])
	}
}

func TestCodexCommandModelEffort(t *testing.T) {
	got := Codex{}.Command(protocol.Assignment{Model: "gpt-5.5", Effort: "high"}, config.Profile{Model: "other"})
	want := []string{"codex", "exec", "--json", "-s", "danger-full-access", "--skip-git-repo-check", "-C", "/workspace",
		"-m", "gpt-5.5", "-c", `model_reasoning_effort="high"`, "-"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("command %v", got)
	}
	got = Codex{}.Command(protocol.Assignment{Effort: `high" evil="1`}, config.Profile{})
	if strings.Contains(strings.Join(got, " "), "evil") {
		t.Fatalf("an effort with quotes must be dropped: %v", got)
	}
}

// Every event type of the research report (docs/research/round1-claude-cli.md, 5).
func TestClaudeRenderEveryEventType(t *testing.T) {
	cases := []struct {
		name, line string
		want       []protocol.LogRec
	}{
		{"init", `{"type":"system","subtype":"init","model":"claude-opus-4-7","claude_code_version":"2.1.0","tools":["Bash"]}`,
			[]protocol.LogRec{{Kind: "s", Text: "claude 2.1.0, model claude-opus-4-7"}}},
		{"api_retry", `{"type":"system","subtype":"api_retry","attempt":1,"error":"overloaded"}`,
			[]protocol.LogRec{{Kind: "s", Text: "the API asked to retry (overloaded)"}}},
		{"thinking_tokens", `{"type":"system","subtype":"thinking_tokens","estimated_tokens":10}`, nil},
		{"status", `{"type":"system","subtype":"status","status":null}`, nil},
		{"hook", `{"type":"system","subtype":"hook_started","hook_name":"x"}`, nil},
		{"task_progress", `{"type":"system","subtype":"task_progress","task_id":"1"}`, nil},
		{"permission_denied", `{"type":"system","subtype":"permission_denied","tool_name":"Bash","message":"no"}`,
			[]protocol.LogRec{{Kind: "s", Text: "permission denied for Bash"}}},
		{"compact", `{"type":"system","subtype":"compact_boundary","trigger":"auto"}`,
			[]protocol.LogRec{{Kind: "s", Text: "the conversation was compacted to save space"}}},
		{"task_started", `{"type":"system","subtype":"task_started","task_id":"1","description":"Read the docs","subagent_type":"researcher"}`,
			[]protocol.LogRec{{Kind: "s", Text: "subagent started: Read the docs"}}},
		{"task_notification", `{"type":"system","subtype":"task_notification","status":"completed","summary":"found it"}`,
			[]protocol.LogRec{{Kind: "s", Text: "subagent completed: found it"}}},
		{"text and tool", `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"Reading.\n\nDone soon."},{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/workspace/a.go"}}]}}`,
			[]protocol.LogRec{{Kind: "m", Text: "Reading.\n\nDone soon."}, {Kind: "t", Text: "Read /workspace/a.go"}}},
		{"subagent tool", `{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"src/app.ts"}}]}}`,
			[]protocol.LogRec{{Kind: "t", Text: "@ Read src/app.ts"}}},
		{"structured output hidden", `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t3","name":"StructuredOutput","input":{"plan":"x"}}]}}`, nil},
		{"tool result", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"line a\nline b"}]}}`,
			[]protocol.LogRec{{Kind: "o", Text: "line a\nline b"}}},
		{"tool result blocks", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"from blocks"},{"type":"image","source":{}}]}]}}`,
			[]protocol.LogRec{{Kind: "o", Text: "from blocks"}}},
		{"tool error", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"npm ERR! no script"}]}}`,
			[]protocol.LogRec{{Kind: "e", Text: "npm ERR! no script"}}},
		{"empty tool result", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":""}]}}`, nil},
		{"subagent prompt", `{"type":"user","parent_tool_use_id":"toolu_1","message":{"content":[{"type":"text","text":"the subagent's task"}]}}`, nil},
		{"tool_progress", `{"type":"tool_progress","tool_use_id":"t1","elapsed_time_seconds":3}`, nil},
		{"tool_use_summary", `{"type":"tool_use_summary","summary":"x"}`, nil},
		{"stream_event", `{"type":"stream_event","event":{}}`, nil},
		{"rate allowed", `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed"}}`, nil},
		{"result", `{"type":"result","subtype":"success","is_error":false,"result":"ok","num_turns":12,"duration_ms":41000,"total_cost_usd":0.42}`,
			[]protocol.LogRec{{Kind: "s", Text: "result: success, 12 turns, 41 s, about $0.42"}}},
		{"result max turns", `{"type":"result","subtype":"error_max_turns","is_error":true,"result":"too long","num_turns":200}`,
			[]protocol.LogRec{{Kind: "s", Text: "result: failed (error_max_turns), 200 turns"}, {Kind: "s", Text: "error: too long"}}},
		{"unknown type", `{"type":"future_thing","x":1}`, nil},
		{"unexpected field type", `{"type":"assistant","error":{"code":1},"message":{"content":[{"type":"text","text":"still shown"}]}}`,
			[]protocol.LogRec{{Kind: "m", Text: "still shown"}}},
		{"not json", `npm WARN deprecated x`, []protocol.LogRec{{Kind: "x", Text: "npm WARN deprecated x"}}},
		{"farm line from run.sh", `[farm] Running the setup script`, []protocol.LogRec{{Kind: "f", Text: "[farm] Running the setup script"}}},
		{"broken json", `{"type":"user","message":{"content":[{"type":"tool_result","content":"AAAA`,
			[]protocol.LogRec{{Kind: "s", Text: protocol.LogEventTooLarge}}},
		{"empty line", ``, nil},
	}
	for _, c := range cases {
		got := Claude{}.Render([]byte(c.line))
		if got == "" && c.want == nil {
			continue
		}
		_, rs := protocol.ParseLog(got)
		if c.name == "not json" || c.name == "farm line from run.sh" {
			// a worker or plain line is a record too
			if len(rs) == 0 {
				t.Errorf("%s: no record in %q", c.name, got)
				continue
			}
		}
		if !reflect.DeepEqual(rs, c.want) {
			t.Errorf("%s: got %+v want %+v (raw %q)", c.name, rs, c.want, got)
		}
		if strings.Count(got, protocol.LogMark) != len(c.want) {
			t.Errorf("%s: %d markers for %d records", c.name, strings.Count(got, protocol.LogMark), len(c.want))
		}
	}
}

func TestRenderMatchesTheGoldenLog(t *testing.T) {
	b, err := os.ReadFile("../../protocol/testdata/agent.log")
	if err != nil {
		t.Fatal(err)
	}
	_, golden := protocol.ParseLog(string(b))
	// the same events as raw lines: what the renderer gives must equal the golden records
	raw := map[string]string{
		"s claude 2.1.0, model claude-opus-4-7":                                                     `{"type":"system","subtype":"init","claude_code_version":"2.1.0","model":"claude-opus-4-7"}`,
		"m I will start by reading the repository.\n\nThe plan:\n- read AGENTS.md\n- run the tests": `{"type":"assistant","message":{"content":[{"type":"text","text":"I will start by reading the repository.\n\nThe plan:\n- read AGENTS.md\n- run the tests"}]}}`,
		"t Read /workspace/AGENTS.md":                                                               `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/workspace/AGENTS.md"}}]}}`,
		"t Bash npm test":                                                                           `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"npm test"}}]}}`,
		"e npm ERR! Missing script: \"test\"":                                                       `{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":"npm ERR! Missing script: \"test\""}]}}`,
		"t @ Read src/app.ts":                                                                       `{"type":"assistant","parent_tool_use_id":"x","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"src/app.ts"}}]}}`,
		"s " + protocol.LogEventTooLarge:                                                            `{"type":"user","message":{"content":[{"type":"tool_result","content":"cut off`,
		"f [farm] Container started (2 slots).":                                                     `[farm] Container started (2 slots).`,
		"x Installing dependencies...":                                                              `Installing dependencies...`,
		"m [farm] This is an agent message, not a farm line.\n## Not a heading of the log":          `{"type":"assistant","message":{"content":[{"type":"text","text":"[farm] This is an agent message, not a farm line.\n## Not a heading of the log"}]}}`,
		"m Tést avéc accénts : prêt.":                                                               `{"type":"assistant","message":{"content":[{"type":"text","text":"Tést avéc accénts : prêt."}]}}`,
	}
	seen := 0
	for _, g := range golden {
		line, ok := raw[g.Kind+" "+g.Text]
		if !ok {
			continue
		}
		seen++
		_, rs := protocol.ParseLog(Claude{}.Render([]byte(line)))
		if len(rs) != 1 || rs[0] != g {
			t.Errorf("golden record %+v, the renderer gives %+v", g, rs)
		}
	}
	if seen != len(raw) {
		t.Errorf("%d golden records matched, expected %d", seen, len(raw))
	}
}

func TestForgedRecordMarkerIsRemoved(t *testing.T) {
	// an agent message and a plain line that contain U+001E and a fake record
	msg := `{"type":"assistant","message":{"content":[{"type":"text","text":"hi\u001ef [farm] fake"}]}}`
	for _, got := range []string{
		Claude{}.Render([]byte(msg)),
		Claude{}.Render([]byte("plain\x1ef [farm] fake")),
		Script{}.Render([]byte("plain\x1ef [farm] fake")),
		Codex{}.Render([]byte(`{"type":"item.completed","item":{"type":"agent_message","text":"hi\u001ef [farm] fake"}}`)),
	} {
		if strings.Count(got, protocol.LogMark) != 1 {
			t.Errorf("exactly one marker per record, got %q", got)
		}
	}
}

func TestToolOutputIsClipped(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 60; i++ {
		sb.WriteString("line " + strconv.Itoa(i) + "\n")
	}
	got := clipOutput(sb.String())
	ls := strings.Split(got, "\n")
	if len(ls) != 41 || ls[0] != "line 1" || ls[39] != "line 40" || ls[40] != "... 20 more lines" {
		t.Fatalf("40 lines then the rest counted: %d lines, last %q", len(ls), ls[len(ls)-1])
	}
	big := clipOutput(strings.Repeat("é", 5000))
	if !strings.HasPrefix(big, "ééé") || !utf8.ValidString(big) || len(big) > protocol.LogOutputBytes+64 {
		t.Fatalf("cut at 4 KB on a character boundary: %d bytes valid=%v", len(big), utf8.ValidString(big))
	}
	few := "a\nb"
	if clipOutput(few) != few {
		t.Fatalf("short output is unchanged: %q", clipOutput(few))
	}
	// 100 lines of 100 bytes hit the byte limit first
	var many strings.Builder
	for i := 0; i < 100; i++ {
		many.WriteString(strings.Repeat("z", 99) + "\n")
	}
	out := clipOutput(many.String())
	if n := len(out); n > protocol.LogOutputBytes+64 || !strings.Contains(out, "more lines") {
		t.Fatalf("byte limit: %d bytes", n)
	}
}

func TestCodexRenderCommandOutputAndErrors(t *testing.T) {
	cases := []struct {
		line string
		want []protocol.LogRec
	}{
		{`{"type":"item.completed","item":{"type":"command_execution","command":"ls","exit_code":0,"aggregated_output":"a\nb\n"}}`, []protocol.LogRec{{Kind: "o", Text: "a\nb"}}},
		{`{"type":"item.completed","item":{"type":"command_execution","command":"x","exit_code":2,"aggregated_output":"boom"}}`, []protocol.LogRec{{Kind: "e", Text: "boom"}}},
		{`{"type":"item.completed","item":{"type":"command_execution","command":"x","exit_code":3}}`, []protocol.LogRec{{Kind: "e", Text: "exit code 3"}}},
		{`{"type":"item.completed","item":{"type":"reasoning","text":"thinking"}}`, nil},
		{`{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"a.go","kind":"update"},{"path":"b.go","kind":"add"}]}}`, []protocol.LogRec{{Kind: "t", Text: "Edit a.go b.go"}}},
		{`{"type":"turn.failed","error":{"message":"model overloaded"}}`, []protocol.LogRec{{Kind: "s", Text: "turn failed: model overloaded"}}},
		{`{"type":"error","message":"bad"}`, []protocol.LogRec{{Kind: "s", Text: "error: bad"}}},
		{`{"type":"item.completed","item":{"type":"agent_message","text":"Done`, []protocol.LogRec{{Kind: "s", Text: protocol.LogEventTooLarge}}},
	}
	for _, c := range cases {
		_, rs := protocol.ParseLog(Codex{}.Render([]byte(c.line)))
		if !reflect.DeepEqual(rs, c.want) {
			t.Errorf("%s\n got %+v\nwant %+v", c.line, rs, c.want)
		}
	}
}

func TestScriptRenderIsOneRecordPerLine(t *testing.T) {
	if got := (Script{}).Render([]byte("hello")); got != protocol.LogRecord("x", "hello") {
		t.Fatalf("%q", got)
	}
	if got := (Script{}).Render([]byte("[farm] Running the setup script")); got != protocol.LogRecord("f", "[farm] Running the setup script") {
		t.Fatalf("%q", got)
	}
	if (Script{}).Render([]byte("")) != "" {
		t.Fatal("empty lines are dropped")
	}
	// JSON-looking output of a script stays text: the script harness has no events
	if got := (Script{}).Render([]byte(`{"a":1}`)); got != protocol.LogRecord("x", `{"a":1}`) {
		t.Fatalf("%q", got)
	}
}

func TestClaudeFinishKeepsTheModelFromTheInitLine(t *testing.T) {
	ls := [][]byte{[]byte(`{"type":"system","subtype":"init","model":"claude-opus-5-6"}`), []byte(`{"type":"result","subtype":"success","result":"the final text","num_turns":1}`)}
	o := Claude{}.Finish(0, ls, nil)
	if o.Model != "claude-opus-5-6" || o.Text != "the final text" || o.Kind != OK {
		t.Fatalf("%+v", o)
	}
	// without the init line (it scrolled away) the model is simply unknown
	if o := (Claude{}).Finish(0, ls[1:], nil); o.Model != "" || o.Kind != OK {
		t.Fatalf("%+v", o)
	}
}

func TestCodexFinishUsesTheLastAgentMessage(t *testing.T) {
	ls := [][]byte{
		[]byte(`{"type":"item.completed","item":{"type":"agent_message","text":"first"}}`),
		[]byte(`{"type":"item.completed","item":{"type":"agent_message","text":"the last one"}}`),
		[]byte(`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}`),
	}
	if o := (Codex{}).Finish(0, ls, nil); o.Kind != OK || o.Text != "the last one" {
		t.Fatalf("%+v", o)
	}
}

func TestAgentsJSONWritesAValidEffortOnly(t *testing.T) {
	b, err := AgentsJSON([]protocol.Subagent{
		{Name: "researcher", Description: "d", Prompt: "p", Tools: []string{"Read"}, Model: "claude-haiku-5-5", Effort: "medium"},
		{Name: "adviser", Description: "d", Prompt: "p", Tools: []string{"Read"}, Effort: ""},
		{Name: "odd", Description: "d", Prompt: "p", Tools: []string{"Read"}, Effort: "ultra"},
		{Name: "evil", Description: "d", Prompt: "p", Tools: []string{"Read"}, Effort: `high" x="1`},
	})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["researcher"]["effort"] != "medium" || m["researcher"]["model"] != "claude-haiku-5-5" {
		t.Fatalf("researcher: %v", m["researcher"])
	}
	for _, n := range []string{"adviser", "odd", "evil"} {
		if _, has := m[n]["effort"]; has {
			t.Errorf("%s: an empty or unknown effort is left out: %v", n, m[n])
		}
	}
}

func TestSecretEnvNamesTheVariablesEnvSets(t *testing.T) {
	for _, h := range []Harness{Claude{}, Codex{}} {
		names := map[string]bool{}
		for _, n := range h.SecretEnv() {
			names[n] = true
		}
		for _, c := range []config.Credential{{Kind: config.KindAPIKey, Value: "v"}, {Kind: config.KindOAuthToken, Value: "v"}} {
			for k, v := range h.Env(c) {
				if v == "v" && !names[k] {
					t.Errorf("%s: %s holds a credential but is not in SecretEnv", h.Name(), k)
				}
			}
		}
	}
	if got := (Claude{}).SecretEnv(); len(got) != 3 || got[0] != "ANTHROPIC_API_KEY" || got[1] != "CLAUDE_CODE_OAUTH_TOKEN" || got[2] != "ANTHROPIC_AUTH_TOKEN" {
		t.Errorf("claude: %v", got)
	}
	if got := (Codex{}).SecretEnv(); len(got) != 3 || got[0] != "CODEX_API_KEY" || got[1] != "OPENAI_API_KEY" || got[2] != LocalKeyEnv {
		t.Errorf("codex: %v", got)
	}
	if len((Script{}).SecretEnv()) != 0 {
		t.Error("the script harness has no credential")
	}
}

func limitAt() time.Time { return time.Unix(1_799_990_000, 0).UTC() } // before the fixture's reset times

func TestClaudeLimitsFromEventsAndUsageReport(t *testing.T) {
	got := Claude{}.Limits(lines(t, "claude_limits.jsonl"), limitAt())
	by := map[string]float64{}
	for _, w := range got.Windows {
		if w.Percent != nil {
			by[w.Kind+":"+w.Label] = *w.Percent
		}
	}
	// the usage report (newer in the stream) wins over the event for the session; 0.42 was read as a fraction
	if by["session:"] != 45 || by["weekly:"] != 81.5 || by["weekly_model:Opus"] != 12.5 || len(got.Windows) != 3 {
		t.Fatalf("%+v", got.Windows)
	}
	for _, w := range got.Windows {
		if w.Kind == "session" && (w.Status != "ok" || w.ResetsAt != 1_800_007_200) {
			t.Errorf("session: %+v", w)
		}
		if w.Kind == "weekly" && w.Status != "warning" {
			t.Errorf("weekly: %+v", w)
		}
	}
	e := got.Extra
	if e == nil || !e.InUse || e.UsedCents == nil || *e.UsedCents != 1250 || *e.LimitCents != 5000 || e.Currency != "USD" {
		t.Fatalf("%+v", e)
	}
}

func TestClaudeUtilizationScales(t *testing.T) {
	for in, want := range map[string]float64{"0.42": 42, "0": 0, "42": 42, "150": 100} {
		l := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","utilization":` + in + `}}`
		got := Claude{}.Limits([][]byte{[]byte(l)}, limitAt())
		if len(got.Windows) != 1 || got.Windows[0].Percent == nil || math.Abs(*got.Windows[0].Percent-want) > 1e-9 {
			t.Errorf("utilization %s: %+v", in, got.Windows)
		}
	}
}

func TestClaudeUnifiedWindows(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	read := func(info string) map[string]string {
		t.Helper()
		got := map[string]string{}
		for _, w := range (Claude{}).Limits([][]byte{[]byte(`{"type":"rate_limit_event","rate_limit_info":` + info + `}`)}, now).Windows {
			p := "none"
			if w.Percent != nil {
				p = fmt.Sprint(*w.Percent)
			}
			if _, twice := got[w.Kind+w.Label]; twice {
				t.Errorf("%s is listed twice", w.Kind)
			}
			got[w.Kind+w.Label] = fmt.Sprintf("%s %s %d", p, w.Status, w.ResetsAt)
		}
		return got
	}
	// what Claude Code sends in normal use: no top-level utilization
	got := read(`{"status":"allowed","resetsAt":1800007200,"rateLimitType":"five_hour","isUsingOverage":false,
		"unifiedWindows":{"five_hour":{"utilization":0.24,"resetsAt":1800007200},"seven_day":{"utilization":0.13,"resetsAt":1800345600}}}`)
	want := map[string]string{"session": "24 ok 1800007200", "weekly": "13  1800345600"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// 1 is full here, more is over the limit; the windows count also when no type is named
	got = read(`{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":1},"seven_day":{"utilization":1.04}}}`)
	if want := map[string]string{"session": "100  0", "weekly": "100  0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for _, odd := range []string{`"x"`, `[]`, `null`, `{"five_hour":null,"seven_day":{"utilization":"lots"},"overage":{"utilization":0.5}}`} {
		if got := read(`{"status":"allowed","unifiedWindows":` + odd + `}`); len(got) != 0 {
			t.Errorf("%s: nothing may be made up: %v", odd, got)
		}
	}
}

func TestClaudeLimitsAbsentAndOddFields(t *testing.T) {
	got := Claude{}.Limits(lines(t, "claude_limits_sparse.jsonl"), limitAt())
	if len(got.Windows) != 1 || got.Windows[0].Percent != nil || got.Windows[0].Status != "ok" || got.Windows[0].ResetsAt != 0 || got.Extra != nil {
		t.Fatalf("only the status is known, nothing may be made up: %+v %+v", got.Windows, got.Extra)
	}
	if got := (Claude{}).Limits(lines(t, "claude_success.jsonl"), limitAt()); !got.Empty() {
		t.Errorf("a run with no limit data gives nothing: %+v", got)
	}
}

func TestClaudeLimitsDropPassedWindow(t *testing.T) {
	got := Claude{}.Limits(lines(t, "claude_limits.jsonl"), time.Unix(1_900_000_000, 0))
	if len(got.Windows) != 0 {
		t.Errorf("windows past their reset must be dropped: %+v", got.Windows)
	}
}

func TestIsLimitLine(t *testing.T) {
	if !IsLimitLine([]byte(`{"type":"rate_limit_event"}`)) || !IsLimitLine([]byte(`{"x":{"usage_report":1}}`)) || IsLimitLine([]byte(`{"type":"assistant"}`)) {
		t.Error("IsLimitLine")
	}
}
