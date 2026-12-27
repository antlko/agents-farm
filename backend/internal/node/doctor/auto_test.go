package doctor

import (
	"strings"
	"testing"

	"agent-farm/internal/node/config"
)

func TestExplainAutoModel(t *testing.T) {
	p := config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8792", Model: config.LocalModelAuto}
	msg, _, ok := Explain(p, "local", Probe{Ran: true, Reached: true, Status: 200, Models: []string{"qwen3-coder"}}, false)
	if !ok || !strings.Contains(msg, "qwen3-coder") {
		t.Errorf("auto with a loaded model is fine: %v %q", ok, msg)
	}
	msg, fix, ok := Explain(p, "local", Probe{Ran: true, Reached: true, Status: 200}, false)
	if ok || !strings.Contains(msg, "no model loaded") || fix == "" {
		t.Errorf("auto with nothing loaded must say so: %v %q %q", ok, msg, fix)
	}
	if _, _, ok := Explain(p, "local", Probe{Ran: true, Err: "refused"}, false); ok {
		t.Error("unreachable is not ok")
	}
}
