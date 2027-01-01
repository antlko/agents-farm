package api

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func usageRow(model string, u protocol.Usage) store.RunUsage {
	b, _ := json.Marshal(u)
	r := store.RunUsage{Usage: b}
	if model != "" {
		r.Model = &model
	}
	return r
}

func TestModelTokensAddUpRetriesAndKeepOldRunsApart(t *testing.T) {
	got := modelTokens([]store.RunUsage{
		// attempt 1, stored before the split existed
		usageRow("opus", protocol.Usage{InputTokens: 1000, OutputTokens: 200, CostUSD: 1}),
		usageRow("", protocol.Usage{InputTokens: 5, OutputTokens: 1}),
		// attempt 2 and 3 have a split
		usageRow("opus", protocol.Usage{InputTokens: 70, OutputTokens: 30, Models: []protocol.ModelUsage{
			{Model: "opus", InputTokens: 10, CacheReadTokens: 50, CacheWriteTokens: 10, OutputTokens: 20, ReasoningTokens: 5, CostUSD: 0.4},
			{Model: "haiku", InputTokens: 1, OutputTokens: 10, CostUSD: 0.1}}}),
		usageRow("opus", protocol.Usage{Models: []protocol.ModelUsage{{Model: "opus", InputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 4, OutputTokens: 5, ReasoningTokens: 1, CostUSD: 0.2}}}),
		// nothing reported
		usageRow("opus", protocol.Usage{}),
		{Usage: []byte("not json")},
	})
	want := []dto.ModelTokens{
		{Model: "opus", Input: 1000, Output: 200, CostUSD: 1},
		{Model: "opus", Split: true, Input: 12, CacheRead: 53, CacheWrite: 14, Output: 25, Reasoning: 6, CostUSD: 0.6000000000000001},
		{Model: "haiku", Split: true, Input: 1, Output: 10, CostUSD: 0.1},
		{Model: "", Input: 5, Output: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		g := got[i]
		g.CostUSD = math.Round(g.CostUSD*1e6) / 1e6
		w := want[i]
		w.CostUSD = math.Round(w.CostUSD*1e6) / 1e6
		if g != w {
			t.Errorf("row %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if none := modelTokens(nil); none == nil || len(none) != 0 {
		t.Errorf("never null: %#v", none)
	}
}

func TestCleanUsageIsNotTrusted(t *testing.T) {
	in := protocol.Usage{InputTokens: -5, OutputTokens: 1 << 62, CostUSD: math.Inf(1)}
	for i := 0; i < protocol.MaxUsageModels+10; i++ {
		in.Models = append(in.Models, protocol.ModelUsage{Model: "m" + string(rune('a'+i%26)) + strings.Repeat("x", i), InputTokens: 1})
	}
	got := flow.CleanUsage(in)
	if got.InputTokens != 0 || got.OutputTokens != 1<<50 || got.CostUSD != 0 || len(got.Models) != protocol.MaxUsageModels {
		t.Fatalf("%+v", got)
	}
	one := flow.CleanUsage(protocol.Usage{Models: []protocol.ModelUsage{
		{Model: "  " + strings.Repeat("é", 200) + "\x00", InputTokens: -1, CacheReadTokens: -2, CacheWriteTokens: 1 << 62, OutputTokens: 4, ReasoningTokens: 9, CostUSD: -3},
		{Model: strings.Repeat("é", 200)[:protocol.MaxUsageModelName-1], InputTokens: 7}, // another name after the cut
	}})
	m := one.Models[0]
	if len(m.Model) > protocol.MaxUsageModelName || strings.ContainsRune(m.Model, 0) || m.InputTokens != 0 || m.CacheReadTokens != 0 || m.CacheWriteTokens != 1<<50 || m.ReasoningTokens != 4 || m.CostUSD != 0 {
		t.Fatalf("%+v", m)
	}
	// the same name twice is counted once
	dup := flow.CleanUsage(protocol.Usage{Models: []protocol.ModelUsage{{Model: "a", InputTokens: 1, OutputTokens: 2}, {Model: "a", InputTokens: 3, OutputTokens: 4}}})
	if len(dup.Models) != 1 || dup.Models[0].InputTokens != 4 || dup.Models[0].OutputTokens != 6 {
		t.Fatalf("%+v", dup.Models)
	}
	// an older worker: no models, nothing invented
	if old := flow.CleanUsage(protocol.Usage{InputTokens: 3, OutputTokens: 4, CostUSD: 0.5}); old.Models != nil || old.InputTokens != 3 || old.CostUSD != 0.5 {
		t.Fatalf("%+v", old)
	}
}
