package dispatch

import (
	"testing"

	"agent-farm/internal/protocol"
)

func TestAStepGetsTheMemoryItsWorkerHas(t *testing.T) {
	pg := []protocol.Service{{Name: "postgres", MemoryMB: 512}, {Name: "own"}} // the second has the usual 512 MB
	for _, tc := range []struct {
		name                 string
		slots, total, docker int
		services             []protocol.Service
		want                 int
	}{
		{"one slot on 12 GB: not only 4 GB", 1, 1, 12288, nil, 10752},
		{"two slots share it", 1, 2, 12288, nil, 5376},
		{"a step with both slots", 2, 2, 12288, nil, 10752},
		{"services come out of the share", 1, 1, 12288, pg, 9728},
		{"never less than the slot size", 1, 3, 12288, nil, 4096},
		{"services do not go below it either", 1, 2, 12288, []protocol.Service{{MemoryMB: 4096}}, 4096},
		{"a small worker keeps the slot size", 1, 1, 4096, nil, 4096},
		{"1 GB stays free on a small machine", 1, 1, 6144, nil, 5120},
		{"the worker did not say", 2, 2, 0, nil, 8192},
	} {
		if got := stepMemoryMB(4096, tc.slots, tc.total, tc.docker, tc.services); got != tc.want {
			t.Errorf("%s: %d MB, want %d", tc.name, got, tc.want)
		}
	}
}
