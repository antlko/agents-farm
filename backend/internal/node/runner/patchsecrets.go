package runner

import (
	"bytes"
	"fmt"
	"sort"

	"agent-farm/internal/node/masker"
)

// addedText is the text a patch adds, line by line (without the "+"): what the
// changes put into the repository. Removed and unchanged lines are not new, a
// secret that is only there already is not leaked by this step.
func addedText(patch []byte) string {
	var b bytes.Buffer
	for _, l := range bytes.Split(patch, []byte("\n")) {
		if len(l) > 0 && l[0] == '+' && !bytes.HasPrefix(l, []byte("+++ ")) {
			b.Write(l[1:])
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// patchSecretProblem checks the changes for the secret values this step knows
// (the project secrets it was given, the repository token, the agent's key and
// login) in any form the log masker hides. It returns a sentence naming the
// secret, never its value, or "" when the changes are clean. A value shorter
// than the masker's minimum is not looked for, like in the log.
func (s *Step) patchSecretProblem(patch []byte) string {
	if len(patch) == 0 {
		return ""
	}
	s.refreshCodexTokens()
	text := addedText(patch)
	if text == "" {
		return ""
	}
	names := make([]string, 0, len(s.secretVals))
	for n := range s.secretVals {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if masker.Contains(text, s.secretVals[n]) {
			return fmt.Sprintf("The changes contain the value of the secret %s. Secrets must stay out of the code: remove it and run the step again.", n)
		}
	}
	svcNames := make([]string, 0, len(s.serviceVals))
	for n := range s.serviceVals {
		svcNames = append(svcNames, n)
	}
	sort.Strings(svcNames)
	for _, n := range svcNames {
		if masker.Contains(text, s.serviceVals[n]) {
			return fmt.Sprintf("The changes contain the value of the secret %s. Secrets must stay out of the code: remove it and run the step again.", n)
		}
	}
	if s.gitCred != nil && masker.Contains(text, s.gitCred.Password) {
		return "The changes contain the repository's access token. Remove it and run the step again."
	}
	if s.cred.Value != "" && masker.Contains(text, s.cred.Value) {
		return "The changes contain the agent's key. Remove it and run the step again."
	}
	s.tokMu.Lock()
	others := append(append([]string{}, s.leftover...), s.codexTokens...)
	s.tokMu.Unlock()
	for _, v := range others {
		if masker.Contains(text, v) {
			return "The changes contain the agent's login. Remove it and run the step again."
		}
	}
	return ""
}
