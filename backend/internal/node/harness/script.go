package harness

import (
	"fmt"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// Script runs any executable, mounted read-only at /farm/harness/agent. It is
// the extension point and what the tests use. It gets the prompt on stdin and
// reads /farm/in/assignment.json; it needs no credential.
type Script struct{}

func (Script) Name() string { return protocol.HarnessScript }
func (Script) Command(protocol.Assignment, config.Profile) []string {
	return []string{protocol.ContainerHarness}
}
func (Script) SecretEnv() []string                           { return nil }
func (Script) VersionCommand() []string                      { return nil }
func (Script) Env(config.Credential) map[string]string       { return map[string]string{} }
func (Script) StepEnv(protocol.Assignment) map[string]string { return nil }

// Render: a script agent prints plain text; every line is a log record.
func (Script) Render(line []byte) string { return plainRecord(line, identity) }

// RenderMasked masks the line before it is rendered.
func (Script) RenderMasked(line []byte, mask func(string) string) string {
	return plainRecord(line, maskFn(mask))
}

// Finish: exit 0 is success.
func (Script) Finish(exit int, tail [][]byte, mask func(string) string) Outcome {
	if exit == 0 {
		return Outcome{Kind: OK}
	}
	msg := fmt.Sprintf("The script agent exited with code %d.", exit)
	if l := lastNonEmpty(tail, maskFn(mask), nil); l != "" {
		msg += " Last output: " + l
	}
	return Outcome{Kind: Failed, Message: msg}
}
