package api

import (
	"encoding/json"
	"sort"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// modelTokens adds up the usage of every run of a task (retries included) by model, the
// biggest first. A run that has a split (protocol revision 13) adds its models as they
// are. A run stored before, or sent by an older worker, has only sums: it becomes an entry
// under the model the run said it used, flagged without a split, and the cache columns
// stay 0 instead of guessing: its input is the whole prompt. A model can be listed twice,
// once with and once without a split, so the numbers of the two are never mixed.
func modelTokens(runs []store.RunUsage) []dto.ModelTokens {
	type key struct {
		model string
		split bool
	}
	sums := map[key]*dto.ModelTokens{}
	add := func(m dto.ModelTokens) {
		k := key{m.Model, m.Split}
		if s, ok := sums[k]; ok {
			s.Input += m.Input
			s.CacheRead += m.CacheRead
			s.CacheWrite += m.CacheWrite
			s.Output += m.Output
			s.Reasoning += m.Reasoning
			s.CostUSD += m.CostUSD
			return
		}
		sums[k] = &m
	}
	for _, r := range runs {
		var u protocol.Usage
		if json.Unmarshal(r.Usage, &u) != nil {
			continue
		}
		if len(u.Models) > 0 {
			for _, m := range u.Models {
				add(dto.ModelTokens{Model: m.Model, Split: true, Input: m.InputTokens, CacheRead: m.CacheReadTokens, CacheWrite: m.CacheWriteTokens,
					Output: m.OutputTokens, Reasoning: m.ReasoningTokens, CostUSD: m.CostUSD})
			}
			continue
		}
		if u.InputTokens == 0 && u.OutputTokens == 0 && u.CostUSD == 0 {
			continue
		}
		model := ""
		if r.Model != nil {
			model = *r.Model
		}
		add(dto.ModelTokens{Model: model, Input: u.InputTokens, Output: u.OutputTokens, CostUSD: u.CostUSD})
	}
	out := make([]dto.ModelTokens, 0, len(sums))
	for _, s := range sums {
		out = append(out, *s)
	}
	total := func(m dto.ModelTokens) int64 { return m.Input + m.CacheRead + m.CacheWrite + m.Output }
	sort.Slice(out, func(i, j int) bool {
		if ti, tj := total(out[i]), total(out[j]); ti != tj {
			return ti > tj
		}
		if out[i].Model != out[j].Model {
			return out[i].Model < out[j].Model
		}
		return out[i].Split && !out[j].Split
	})
	return out
}
