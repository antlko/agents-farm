package cli

import (
	"strings"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

func TestStatusAsksToCheckAModelThatDoesNotAnswer(t *testing.T) {
	v := &statusView{HasSnap: true, Running: true, Now: time.Now()}
	v.Snap.Profiles = []protocol.Profile{{Name: "local", Harness: "opencode", Local: true, Status: protocol.ProfileUnreachable}}
	code := v.build()
	if code == 0 || len(v.Todo) == 0 || !strings.Contains(strings.Join(v.Todo, "\n"), "local: the model server does not answer") {
		t.Fatalf("code %d, todo %v", code, v.Todo)
	}
}

func TestStatusAsksToLoadAMissingModel(t *testing.T) {
	v := &statusView{HasSnap: true, Running: true, Now: time.Now()}
	v.Snap.Profiles = []protocol.Profile{{Name: "local-qwen", Harness: "opencode", Local: true, Status: protocol.ProfileModelMissing}}
	code := v.build()
	if code == 0 || !strings.Contains(strings.Join(v.Todo, "\n"), "local-qwen: the model is not loaded") {
		t.Fatalf("code %d, todo %v", code, v.Todo)
	}
}
