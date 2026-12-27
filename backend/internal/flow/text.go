package flow

import "agent-farm/internal/protocol"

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
