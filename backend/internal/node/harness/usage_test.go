package harness

import (
	"reflect"
	"testing"

	"agent-farm/internal/protocol"
)

func jl(ss ...string) [][]byte {
	out := make([][]byte, len(ss))
	for i, s := range ss {
		out[i] = []byte(s)
	}
	return out
}

const claudeInit = `{"type":"system","subtype":"init","model":"claude-opus-5","session_id":"s1"}`

// Claude: the result event's modelUsage names every model of the run, subagents and helper
// models too, with the cache split. The sums in Usage stay what the event's own usage says.
func TestClaudeUsageByModelFromModelUsage(t *testing.T) {
	res := `{"type":"result","subtype":"success","is_error":false,"result":"ok","total_cost_usd":1.5,"usage":{"input_tokens":100,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":50},` +
		`"modelUsage":{"claude-sonnet-5":{"inputTokens":7,"outputTokens":9,"cacheReadInputTokens":11,"cacheCreationInputTokens":13,"costUSD":0.25,"contextWindow":200000},` +
		`"claude-opus-5":{"inputTokens":100,"outputTokens":50,"cacheReadInputTokens":300,"cacheCreationInputTokens":20,"costUSD":1.25}}}`
	o := Claude{}.Finish(0, jl(claudeInit, res), nil)
	if o.Kind != OK || o.Usage.InputTokens != 420 || o.Usage.OutputTokens != 50 || o.Usage.CostUSD != 1.5 {
		t.Fatalf("the three sums keep their meaning (input with the cached part): %+v", o.Usage)
	}
	want := []protocol.ModelUsage{
		{Model: "claude-opus-5", InputTokens: 100, CacheReadTokens: 300, CacheWriteTokens: 20, OutputTokens: 50, CostUSD: 1.25},
		{Model: "claude-sonnet-5", InputTokens: 7, CacheReadTokens: 11, CacheWriteTokens: 13, OutputTokens: 9, CostUSD: 0.25},
	}
	if !reflect.DeepEqual(o.Usage.Models, want) {
		t.Fatalf("models %+v\nwant %+v", o.Usage.Models, want)
	}
}

func TestClaudeUsageWithoutModelUsageIsOneEntryUnderTheRunsModel(t *testing.T) {
	res := `{"type":"result","subtype":"success","is_error":false,"result":"ok","total_cost_usd":0.5,"usage":{"input_tokens":10,"cache_creation_input_tokens":2,"cache_read_input_tokens":30,"output_tokens":5}}`
	o := Claude{}.Finish(0, jl(claudeInit, res), nil)
	want := []protocol.ModelUsage{{Model: "claude-opus-5", InputTokens: 10, CacheReadTokens: 30, CacheWriteTokens: 2, OutputTokens: 5, CostUSD: 0.5}}
	if !reflect.DeepEqual(o.Usage.Models, want) {
		t.Fatalf("%+v", o.Usage.Models)
	}
	// no init event: the model is not known
	if o2 := (Claude{}).Finish(0, jl(res), nil); len(o2.Usage.Models) != 1 || o2.Usage.Models[0].Model != "" {
		t.Fatalf("%+v", o2.Usage.Models)
	}
	// nothing used: no entry
	if o3 := (Claude{}).Finish(0, jl(`{"type":"result","subtype":"success","is_error":false,"result":"ok"}`), nil); len(o3.Usage.Models) != 0 {
		t.Fatalf("%+v", o3.Usage.Models)
	}
}

// A run that fails or hits a limit reports its usage as before, with the split.
func TestClaudeFailedAndLimitRunsKeepTheSplit(t *testing.T) {
	res := `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom","total_cost_usd":0.1,"usage":{"input_tokens":1,"output_tokens":2},` +
		`"modelUsage":{"claude-opus-5":{"inputTokens":1,"outputTokens":2,"cacheReadInputTokens":3,"cacheCreationInputTokens":4,"costUSD":0.1}}}`
	o := Claude{}.Finish(1, jl(claudeInit, res), nil)
	if o.Kind != Failed || len(o.Usage.Models) != 1 || o.Usage.Models[0].CacheReadTokens != 3 {
		t.Fatalf("%+v", o)
	}
	limit := `{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached|1760000000","usage":{"input_tokens":5,"output_tokens":1},"modelUsage":{"claude-opus-5":{"inputTokens":5,"outputTokens":1,"cacheReadInputTokens":0,"cacheCreationInputTokens":9,"costUSD":0}}}`
	o = Claude{}.Finish(1, jl(claudeInit, limit), nil)
	if o.Kind != Limit || len(o.Usage.Models) != 1 || o.Usage.Models[0].CacheWriteTokens != 9 {
		t.Fatalf("%+v", o)
	}
}

// Codex: cached_input_tokens is a part of input_tokens and reasoning a part of output.
func TestCodexUsageSplitsCachedAndReasoning(t *testing.T) {
	ls := jl(`{"type":"turn.completed","usage":{"input_tokens":900,"cached_input_tokens":100,"output_tokens":200,"reasoning_output_tokens":50}}`,
		`{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":80,"output_tokens":10,"reasoning_output_tokens":0}}`)
	o := Codex{}.Finish(0, ls, nil)
	if o.Kind != OK || o.Usage.InputTokens != 1000 || o.Usage.OutputTokens != 210 {
		t.Fatalf("%+v", o.Usage)
	}
	want := []protocol.ModelUsage{{InputTokens: 820, CacheReadTokens: 180, OutputTokens: 210, ReasoningTokens: 50}}
	if !reflect.DeepEqual(o.Usage.Models, want) {
		t.Fatalf("%+v", o.Usage.Models)
	}
}

func TestCodexCachedAboveInputNeverGoesBelowZero(t *testing.T) {
	o := Codex{}.Finish(0, jl(`{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":50,"output_tokens":3}}`), nil)
	if m := o.Usage.Models[0]; m.InputTokens != 0 || m.CacheReadTokens != 50 || m.OutputTokens != 3 {
		t.Fatalf("%+v", m)
	}
	// a failed turn still reports what it used
	o = Codex{}.Finish(1, jl(`{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":3}}`, `{"type":"turn.failed","error":{"message":"usage limit"}}`), nil)
	if o.Kind != Limit || o.Usage.Models[0].InputTokens != 6 || o.Usage.Models[0].CacheReadTokens != 4 {
		t.Fatalf("%+v", o)
	}
}

func TestOpenCodeUsageKeepsTheCacheApart(t *testing.T) {
	ls := jl(`{"type":"step_finish","part":{"reason":"tool-calls","tokens":{"input":100,"output":20,"reasoning":5,"cache":{"read":40,"write":10}}}}`,
		`{"type":"step_finish","part":{"reason":"stop","tokens":{"input":50,"output":8,"reasoning":0,"cache":{"read":60,"write":0}}}}`)
	o := OpenCode{}.Finish(0, ls, nil)
	if o.Usage.InputTokens != 260 || o.Usage.OutputTokens != 28 {
		t.Fatalf("sums keep their meaning: %+v", o.Usage)
	}
	want := []protocol.ModelUsage{{InputTokens: 150, CacheReadTokens: 100, CacheWriteTokens: 10, OutputTokens: 28}}
	if !reflect.DeepEqual(o.Usage.Models, want) {
		t.Fatalf("%+v (reasoning is not reported: it is not verified to be inside output)", o.Usage.Models)
	}
}

func TestNoUsageNoModels(t *testing.T) {
	if o := (Codex{}).Finish(1, jl(`{"type":"error","message":"x"}`), nil); len(o.Usage.Models) != 0 {
		t.Fatalf("%+v", o.Usage)
	}
}
