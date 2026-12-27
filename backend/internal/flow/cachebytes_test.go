package flow

import (
	"math"
	"testing"

	"agent-farm/internal/protocol"
)

func TestCleanCacheReportKeepsSizesSummable(t *testing.T) {
	out := CleanCacheReport(protocol.CacheReport{
		Mirrors: []protocol.CacheMirror{{Name: "0123456789abcdef.git", Bytes: math.MaxInt64}},
		Steps:   []protocol.CacheStep{{StepID: 1, Bytes: -5}},
	})
	if out.Mirrors[0].Bytes != 1<<50 || out.Steps[0].Bytes != 0 {
		t.Fatalf("got %d and %d", out.Mirrors[0].Bytes, out.Steps[0].Bytes)
	}
}
