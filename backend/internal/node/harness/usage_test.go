package harness

import "testing"

// Cached prompt tokens are input too: without them a long run shows a handful.
func TestUsageCountsCachedInput(t *testing.T) {
	claude := Claude{}.Finish(0, [][]byte{[]byte(`{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"input_tokens":114,"cache_creation_input_tokens":2000,"cache_read_input_tokens":300000,"output_tokens":91000}}`)}, nil)
	if claude.Usage == nil || claude.Usage.InputTokens != 302114 || claude.Usage.OutputTokens != 91000 {
		t.Fatalf("claude usage %+v", claude.Usage)
	}
	oc := OpenCode{}.Finish(0, [][]byte{[]byte(`{"type":"step_finish","part":{"reason":"stop","tokens":{"input":10,"output":5,"cache":{"read":200,"write":30}}}}`)}, nil)
	if oc.Usage == nil || oc.Usage.InputTokens != 240 || oc.Usage.OutputTokens != 5 {
		t.Fatalf("opencode usage %+v", oc.Usage)
	}
}
