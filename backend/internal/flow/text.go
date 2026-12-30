package flow

import (
	"strings"

	"agent-farm/internal/protocol"
)

// ReasonText is the plain-language meaning of a node reason code.
var ReasonText = map[string]string{
	protocol.ReasonSetupFailed:     "The project's setup script failed.",
	protocol.ReasonTimeout:         "The step ran out of time.",
	protocol.ReasonHarnessFailed:   "The agent stopped with an error.",
	protocol.ReasonNoVerdict:       "The reviewer finished without writing a verdict.",
	protocol.ReasonCloneFailed:     "The worker could not fetch the repository.",
	protocol.ReasonPatchFailed:     "The worker could not apply or create the patch.",
	protocol.ReasonPushFailed:      "The worker could not push the branch. Check the repository's token or git account in the project settings (Repositories): it needs permission to push.",
	protocol.ReasonOutOfMemory:     "The step ran out of memory.",
	protocol.ReasonStoppedOnWorker: "The step was stopped on the worker.",
	protocol.ReasonContainerGone:   "The container disappeared while the worker was restarting.",
	protocol.ReasonUsageLimit:      "The agent reached its usage limit.",
	protocol.ReasonSignInRequired:  "The agent is not signed in on the worker.",
	protocol.ReasonModelMissing:    "The model is not loaded on the model server.",
	protocol.ReasonDraining:        "The worker was shutting down.",
	protocol.ReasonServiceFailed:   "A service did not start.",
}

// workflowScopeText replaces the general push text when GitHub refused the push
// because it changes a workflow file, which needs a permission of its own.
const workflowScopeText = "GitHub refused the branch: the task changes a file in .github/workflows, and the token may not do that. " +
	"On GitHub give the classic token the scope workflow, or the fine-grained token the permission Workflows (read and write). " +
	"Or send the task back and ask to leave these files alone."

// errorText is ReasonText, more exact where the worker's message tells the cause.
// GitHub writes: refusing to allow a Personal Access Token to create or update
// workflow `.github/workflows/ci.yml` without `workflow` scope.
func errorText(code, workerMessage string) string {
	if code == protocol.ReasonPushFailed && strings.Contains(workerMessage, "refusing to allow") &&
		strings.Contains(workerMessage, "create or update workflow") {
		return workflowScopeText
	}
	return ReasonText[code]
}
