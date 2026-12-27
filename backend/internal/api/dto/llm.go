package dto

import "time"

// LLM nodes. A node is a machine that
// only serves a local model; it is not a worker. Every field is always present;
// a number the node did not report is null, never zero.

// LLM node status values, host states and host kinds (the latter two mirror protocol.Host*).
const (
	LLMOnline  = "online"
	LLMOffline = "offline"

	LLMHostOK         = "ok"
	LLMHostNotRunning = "not_running"
	LLMHostUnexpected = "unexpected"
	LLMHostNeedsKey   = "needs_key"
	LLMHostUnknown    = "" // no report yet

	LLMHostStrata = "strata"
	LLMHostOllama = "ollama"
	LLMHostOpenAI = "openai"

	LLMShareOn  = "on"
	LLMShareOff = "off"

	// LLMModelEntry.State (the state of a name in the machine's model list).
	LLMModelLoaded    = "loaded"    // a ready loaded entry has Model or APIModelID = name
	LLMModelInstalled = "installed" // installed and Ready, not loaded
	LLMModelMissing   = "missing"   // strata/ollama: neither loaded nor installed
	LLMModelUnchecked = "unchecked" // openai: not in /v1/models, cannot be told

	// MaxLLMModels is the longest model list of a machine.
	MaxLLMModels = 50

	LLMCmdPending = "pending"
	LLMCmdRunning = "running"
	LLMCmdDone    = "done"
	LLMCmdFailed  = "failed"
)

// LLM API error codes (ErrorBody.Error) of POST /api/llm-nodes/{id}/load.
const (
	ErrLLMOffline        = "llm_offline"         // 409: no report for 20 s
	ErrLLMBusy           = "llm_busy"            // 409: a command of this node is pending or running
	ErrModelNotInstalled = "model_not_installed" // 400: not in the last report, or not ready
	ErrModelNotLoaded    = "model_not_loaded"    // 400 (unload): not in the last report's loaded list
	// ErrLLMInUse (409): a task holds the machine, so load and unload are refused
	// ("<machine> is in use by task #N. Release it first.").
	ErrLLMInUse = "llm_in_use"
)

// LLMRef is a node id and name.
type LLMRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// LLMLoaded, LLMInstalled and LLMShare are the node's report as the server keeps it.
// LocalCommand (LLMLoaded only) is the ready command for a worker machine whose
// local profile uses exactly this loaded model ("" when the share is off, the
// model has no id on the share, or the id is not a safe shell word).
type LLMLoaded struct {
	Model        string `json:"model"`
	APIModelID   string `json:"api_model_id"`
	Label        string `json:"label"`
	Status       string `json:"status"`
	Context      *int   `json:"context"`
	LocalCommand string `json:"local_command"`
}

type LLMInstalled struct {
	Model  string   `json:"model"`
	Name   string   `json:"name"`
	Ready  bool     `json:"ready"`
	DiskGB *float64 `json:"disk_gb"`
}

type LLMShare struct {
	URL   string `json:"url"`
	State string `json:"state"`
}

// LLMCommandInfo is the newest command of a node (load or unload a model; Keep
// is true for a load that keeps the loaded models). State is
// pending, running, done or failed; Message is the machine's own text (the
// host's refusal as is) or the farm's reason for a command that was never
// delivered ("" otherwise).
type LLMCommandInfo struct {
	ID         int64      `json:"id"`
	Kind       string     `json:"kind"`
	Model      string     `json:"model"`
	Keep       bool       `json:"keep"`
	State      string     `json:"state"`
	Message    string     `json:"message"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// LLMCan is what the node's model server can do, from its kind. A thing it cannot
// do is not offered in the dashboard. All false before the first report. The
// load and unload routes answer 400 for a kind that cannot.
type LLMCan struct {
	Installed bool `json:"installed"` // it lists installed models, not only loaded ones
	Load      bool `json:"load"`
	Unload    bool `json:"unload"`
	Memory    bool `json:"memory"` // it reports VRAM and RAM
	// Context: the machine can load a model with a chosen context length. It needs a
	// model server that loads and a farm-llm new enough to say so (an older one is
	// not offered the choice). False before the first report.
	Context bool `json:"context"`
}

// LLMNode is GET /api/llm-nodes[/{id}] (a bare array for the list; registered
// nodes only, by name). The memory numbers, Loaded, Installed and Share come
// from the last report. While the node is offline the memory numbers are null
// and Loaded is empty (they were true then, not now; LastSeenAt says since
// when); Installed and Share are kept. Host (ok, not_running, unexpected or needs_key) and
// HostKind (strata, ollama or openai) are "" before the first report. LocalCommand is
// the command to run on a worker machine so its local profile follows whatever
// this node has loaded (--local-model auto). It is "" unless the share is on
// and has an address, and exactly one model is loaded (with several, auto would
// pick one by chance: use the command of each loaded model).
type LLMNode struct {
	ID           int64           `json:"id"`
	Name         string          `json:"name"`
	Status       string          `json:"status"`
	StatusText   string          `json:"status_text"`
	LastSeenAt   *time.Time      `json:"last_seen_at"`
	OS           string          `json:"os"`
	Arch         string          `json:"arch"`
	Version      string          `json:"version"`
	Host         string          `json:"host"`
	HostKind     string          `json:"host_kind"`
	Can          LLMCan          `json:"can"`
	VRAMUsedGB   *float64        `json:"vram_used_gb"`
	VRAMTotalGB  *float64        `json:"vram_total_gb"`
	RAMUsedGB    *float64        `json:"ram_used_gb"`
	RAMTotalGB   *float64        `json:"ram_total_gb"`
	Loaded       []LLMLoaded     `json:"loaded"`
	Installed    []LLMInstalled  `json:"installed"`
	Share        LLMShare        `json:"share"`
	LocalCommand string          `json:"local_command"`
	Command      *LLMCommandInfo `json:"command"`
	// Models is the one list of this machine's models: what it has loaded, what is
	// installed and ready, and the names added by hand (Saved), each once, with its
	// state. Pipelines may use every one of them. Never nil.
	Models []LLMModelEntry `json:"models"`
	// HeldBy is the task whose pipeline has the machine now; null = free.
	HeldBy *LLMHeldBy `json:"held_by"`
	// Waiting are the tasks whose next step needs this machine and cannot start
	// because of it (another task holds it, or it is being loaded), in queue
	// order. Never nil.
	Waiting []LLMWaiting `json:"waiting"`
}

// LLMWaiting is a task waiting for a machine.
type LLMWaiting struct {
	TaskID int64  `json:"task_id"`
	Title  string `json:"title"`
}

// LLMModelEntry is a name of the machine's model list and its state (LLMModel*).
type LLMModelEntry struct {
	Model string `json:"model"`
	State string `json:"state"`
	// Context is the context length in tokens that pipelines ask for when the farm loads
	// this model on this machine; null = the model server's own choice.
	Context *int `json:"context"`
	// Efforts are the reasoning levels (low, medium, high, xhigh, max) this model
	// takes on this machine, as the machine reports them. Never nil; empty = none
	// known, and then a step offers no effort.
	Efforts []string `json:"efforts"`
	// Saved: the name was added by hand on the machine's page (it can be removed there).
	// A name the machine itself lists is not saved and needs no setup.
	Saved bool `json:"saved"`
	// DiskGB is the size of the installed model on disk; null = not known (loaded only,
	// or the server does not say). It is what the model server reports, not a promise.
	DiskGB *float64 `json:"disk_gb"`
	// Install says a worker can be given this model now (the share is on and the id the
	// model has on it is known). When false, InstallNote says why in a few words.
	Install     bool   `json:"install"`
	InstallNote string `json:"install_note"`
}

// LLMHeldBy says which task holds a machine and since when.
type LLMHeldBy struct {
	TaskID int64     `json:"task_id"`
	Title  string    `json:"title"`
	Since  time.Time `json:"since"`
}

// LLMModelsInput is PUT /api/llm-nodes/{id}/models: the whole list, in order.
// 200 with the LLMNode; 400 invalid with fields.models for a name that does not
// match pipeline.MachineModelPattern, a repeated name or more than MaxLLMModels.
type LLMModelsInput struct {
	Models []string `json:"models"`
}

// LLMModelContextInput is PUT /api/llm-nodes/{id}/model-context: it saves the context
// length (tokens) for one name of the machine's list; Context null removes it (the
// model server's own choice). 200 with the LLMNode; 400 invalid with fields.context
// (out of range: MinLLMContext..MaxLLMContext tokens) or fields.model (not in the list).
type LLMModelContextInput struct {
	Model   string `json:"model"`
	Context *int   `json:"context"`
}

// Limits of a context length (mirror protocol.MinLLMContext and MaxLLMContext).
const (
	MinLLMContext = 1024
	MaxLLMContext = 1048576
)

// POST /api/llm-nodes/{id}/release (no body) lets go of the task's hold: 200 with the LLMNode.

// LLMNodePatch is PATCH /api/llm-nodes/{id}: rename. Name is 1..60 bytes after
// trimming; a name another node has is 400 invalid with fields.name.
type LLMNodePatch struct {
	Name string `json:"name"`
}

// LLMTokenCreated is the 201 of POST /api/llm-tokens (shown once). Command is
// the PowerShell line for the Windows machine, CommandSh the shell line for Linux and macOS.
type LLMTokenCreated struct {
	ID        int64     `json:"id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Command   string    `json:"command"`
	// CommandSh is the line for a Linux or macOS machine (it installs farm-llm and runs it).
	CommandSh string `json:"command_sh"`
}

// LLMTokenStatus is GET /api/llm-tokens/{id}: waiting, used or expired.
type LLMTokenStatus struct {
	Status string  `json:"status"`
	Node   *LLMRef `json:"node"`
}

// LLMLoadRequest is POST /api/llm-nodes/{id}/load. Model is an id from
// LLMNode.Installed with Ready true. Keep true loads it alongside the models
// that are loaded; false replaces them. The answer is 202 with the LLMNode.
//
// Context is the context length in tokens for this load only (nothing is saved);
// 0 (or absent) is the model server's own choice. 400 invalid with fields.context when
// it is out of range or the machine cannot apply one (LLMCan.Context false).
type LLMLoadRequest struct {
	Model   string `json:"model"`
	Keep    bool   `json:"keep"`
	Context int    `json:"context"`
}

// LLMUnloadRequest is POST /api/llm-nodes/{id}/unload. Model is the Model of an
// entry of LLMNode.Loaded. The answer is 202 with the LLMNode; errors are those
// of load, with model_not_loaded (400) in place of model_not_installed.
type LLMUnloadRequest struct {
	Model string `json:"model"`
}

// HintLLMNode is the `llm_node` event (data: {"id":N}); fetch the node again.
type HintLLMNode struct {
	ID int64 `json:"id"`
}
