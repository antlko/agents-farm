package protocol_test

import (
	"testing"

	"agent-farm/internal/protocol"
)

func TestGoldenLLM(t *testing.T) {
	golden(t, "llm_register_request", protocol.LLMRegisterRequest{Token: "lreg_abc", Name: "gaming-pc", OS: "windows", Arch: "amd64", Version: "0.1.0"})
	golden(t, "llm_register_response", protocol.LLMRegisterResponse{ID: 2, Name: "gaming-pc", NodeKey: "flk_secret"})
	golden(t, "llm_report_request", protocol.LLMReportRequest{
		Host: protocol.HostOK, HostKind: protocol.HostStrata, VRAMUsedGB: fptr(9.4), VRAMTotalGB: fptr(12), RAMUsedGB: fptr(18.2), RAMTotalGB: fptr(32),
		Loaded: []protocol.LLMLoaded{{Model: "qwen3-coder-30b", APIModelID: "qwen3-coder-30b", Label: "Qwen3 Coder", Status: "ready", Context: ptr(32768), AskedContext: ptr(65536), Efforts: []string{"low", "medium", "high"}}},
		Installed: []protocol.LLMInstalled{
			{Model: "qwen3-coder-30b", Name: "Qwen3 Coder 30B", Ready: true, DiskGB: fptr(17.5), Efforts: []string{"low", "medium", "high"}},
			{Model: "gemma-3-12b", Name: "", Ready: false, DiskGB: nil}},
		Share:      protocol.LLMShare{URL: "http://192.168.1.20:8792", State: protocol.ShareOn},
		Command:    &protocol.LLMCommandReport{ID: 4, State: protocol.LLMCmdFailed, Message: "Finish or cancel native requests before switching models."},
		CanContext: true,
	})
	golden(t, "llm_report_request_down", protocol.EnsureLLMReport(protocol.LLMReportRequest{
		Host: protocol.HostNotRunning, HostKind: protocol.HostOllama, Share: protocol.LLMShare{URL: "", State: protocol.ShareOff}}))
	golden(t, "llm_report_response", protocol.LLMReportResponse{Command: &protocol.LLMCommand{ID: 5, Kind: protocol.LLMCommandLoad, Model: "gemma-3-12b"}})
	golden(t, "llm_report_response_keep", protocol.LLMReportResponse{Command: &protocol.LLMCommand{ID: 6, Kind: protocol.LLMCommandLoad, Model: "gemma-3-12b", Keep: true}})
	golden(t, "llm_report_response_context", protocol.LLMReportResponse{Command: &protocol.LLMCommand{ID: 8, Kind: protocol.LLMCommandLoad, Model: "gemma-3-12b", Context: 32768}})
	golden(t, "llm_report_response_unload", protocol.LLMReportResponse{Command: &protocol.LLMCommand{ID: 7, Kind: protocol.LLMCommandUnload, Model: "qwen3-coder-30b"}})
	golden(t, "llm_report_response_idle", protocol.LLMReportResponse{Command: nil})
}

func TestEffortsOf(t *testing.T) {
	r := protocol.LLMReportRequest{
		Loaded:    []protocol.LLMLoaded{{Model: "a", APIModelID: "a-api", Efforts: []string{"low", "high"}}, {Model: "old", APIModelID: "old"}},
		Installed: []protocol.LLMInstalled{{Model: "b", Efforts: []string{}}, {Model: "c"}, {Model: "a", Efforts: []string{"medium"}}},
	}
	for _, c := range []struct {
		name  string
		want  []string
		known bool
	}{
		{"a", []string{"low", "high"}, true}, // loaded wins over installed
		{"a-api", []string{"low", "high"}, true},
		{"b", []string{}, true}, // known: none
		{"c", nil, false},       // an older farm-llm: not known
		{"old", nil, false},
		{"missing", nil, false},
	} {
		got, known := r.EffortsOf(c.name)
		if known != c.known || len(got) != len(c.want) {
			t.Errorf("%s: %v %v, want %v %v", c.name, got, known, c.want, c.known)
		}
	}
}
