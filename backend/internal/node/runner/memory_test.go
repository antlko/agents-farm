package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/protocol"
)

// Docker says OOMKilled when any process of the container was killed. Only a step that
// failed is out of memory; one that went on and ended well keeps its result.
func TestAProgramKilledForMemoryDoesNotFailAStepThatEndedWell(t *testing.T) {
	e := newEnv(t)
	s := unitStep(t, e, "reviewer", nil)
	s.a.Limits.MemoryMB = 10752
	writeFile(t, filepath.Join(s.dir, "out", "review.json"), `{"verdict":"ok","remarks":"fine"}`)
	f := s.classify(context.Background(), container.State{OOMKilled: true}, nil)
	if f.res.Outcome != protocol.OutcomePassed || f.res.ReasonCode != nil {
		t.Fatalf("exit 0 counts: %+v", f.res)
	}
	f = s.classify(context.Background(), container.State{OOMKilled: true, ExitCode: 137}, nil)
	if f.res.ReasonCode == nil || *f.res.ReasonCode != protocol.ReasonOutOfMemory || f.res.Message == nil || !strings.Contains(*f.res.Message, "10.5 GB") {
		t.Fatalf("a failed step names its limit: %+v", f.res)
	}
}

func TestDockerStepSurvivesAProgramThatRanOutOfMemory(t *testing.T) {
	e := dockerEnv(t)
	hog := `sh -c 'x=a; while :; do x=$x$x; done' || echo "child-gone"` + "\n"
	e.script("hog.sh", hog+"echo went-on\n")
	a := e.assign(1, "agent")
	a.Limits.MemoryMB = 256
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || !strings.Contains(log, "went-on") || !strings.Contains(log, "reached its memory limit of 0.2 GB") {
		t.Fatalf("%+v %s\n%s", res, msg(res), log)
	}
	e.script("hog.sh", hog+"exit 1\n")
	a = e.assign(2, "agent")
	a.Limits.MemoryMB = 256
	if res = e.runStep(a); res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonOutOfMemory {
		t.Fatalf("%+v %s", res, msg(res))
	}
	e.noLeftovers()
}
