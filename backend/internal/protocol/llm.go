package protocol

// The LLM node protocol. An LLM node is
// a small program (farm-llm) on a machine that runs a local model server (the
// Strata desktop app, Ollama or any OpenAI-compatible server). It is not a worker: it takes no steps. It connects
// outbound, reports memory and models every few seconds and may be told to load
// installed models (alongside or replacing) and to unload one. It is part of the frozen protocol like the worker's.
//
// Conventions are those of protocol.go: snake_case, every field always present,
// unknown values are explicit nulls (never a zero), slices are never nil when
// marshalled. Errors use ErrorBody and the Err* codes of protocol.go.

// LLM node routes, headers and key prefixes. The worker API and the LLM API
// reject each other's keys (a worker key does not start with LLMKeyPrefix).
const (
	PathLLMRegister = "/api/llm/register"
	PathLLMReport   = "/api/llm/report"
	PathInstallLLM  = "/install-llm.ps1" // ASCII PowerShell installer, public
	// PathInstallLLMSh is the Linux and macOS installer of the model machine program (public).
	PathInstallLLMSh = "/install-llm.sh"
	LLMDownload      = "farm-llm-windows-amd64.exe"
	LLMKeyPrefix     = "flk_"  // LLM node key (bearer)
	LLMTokenPrefix   = "lreg_" // one-time registration token
)

// LLM node limits. The server rejects a body above them with too_large or
// invalid; the program cuts to them before sending.
const (
	MaxLLMReportBytes = 64 << 10
	MaxLLMModels      = 100 // entries of Loaded and of Installed, each
	MaxLLMString      = 200 // bytes of every string
	LLMReportEveryS   = 5
	LLMOfflineAfterS  = 20  // no report for this long: offline
	LLMCommandExpireS = 60  // a command not delivered in this time fails
	LLMCommandMaxRunS = 900 // a command not finished in this time after delivery fails
	LLMNameMaxBytes   = 60
)

// Host states in LLMReportRequest.Host (the state of the model server on the node).
const (
	HostOK         = "ok"          // answered with the shape the program understands
	HostNotRunning = "not_running" // nothing answered on the loopback port
	HostUnexpected = "unexpected"  // answered, but not with a shape we know (never read as zeros)
	HostNeedsKey   = "needs_key"   // answered 401 or 403: it wants an API key, which farm-llm does not send
)

// Host kinds in LLMReportRequest.HostKind: which model server the node talks to.
const (
	HostStrata = "strata" // the Strata desktop app (native API: installed, load, unload, memory)
	HostOllama = "ollama" // Ollama (/api/tags, /api/ps, /api/generate keep_alive)
	HostOpenAI = "openai" // any OpenAI-compatible server (LM Studio, llama.cpp, vLLM, Basalt...): /v1/models only
)

// LLMHostCaps says what a kind of model server can do from here. A thing it
// cannot do is absent in the dashboard, never disabled.
type LLMHostCaps struct {
	Installed bool // it lists installed models (not only loaded ones)
	Load      bool
	Unload    bool
	Memory    bool // it reports VRAM and RAM
}

// LLMCaps returns the capabilities of a host kind; an unknown kind ("" before the
// first report) can do nothing.
func LLMCaps(kind string) LLMHostCaps {
	switch kind {
	case HostStrata:
		return LLMHostCaps{Installed: true, Load: true, Unload: true, Memory: true}
	case HostOllama:
		return LLMHostCaps{Installed: true, Load: true, Unload: true}
	}
	return LLMHostCaps{}
}

// ValidHostKind reports whether kind is one of HostStrata, HostOllama, HostOpenAI.
func ValidHostKind(kind string) bool {
	return kind == HostStrata || kind == HostOllama || kind == HostOpenAI
}

// Share states in LLMShare.State. "" URL with state off means no address known.
const (
	ShareOn  = "on"
	ShareOff = "off"
)

// Command kinds and the states a node reports for a command. The server has one
// more state, "pending" (see store/llm.go): the node never reports it.
const (
	LLMCommandLoad   = "load"   // Keep true: keep the other loaded models (Strata multiple:true); false: replace them
	LLMCommandUnload = "unload" // unload one loaded model (LLMLoaded.Model)

	LLMCmdPending = "pending"
	LLMCmdRunning = "running"
	LLMCmdDone    = "done"
	LLMCmdFailed  = "failed"
)

// LLMRegisterRequest is POST /api/llm/register (no auth, the token is the
// credential). Name is 1..LLMNameMaxBytes bytes, unique among nodes.
type LLMRegisterRequest struct {
	Token   string `json:"token"`
	Name    string `json:"name"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
}

// LLMRegisterResponse is the 201. NodeKey is shown once and starts with LLMKeyPrefix.
type LLMRegisterResponse struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	NodeKey string `json:"node_key"`
}

// LLMLoaded is a model the host has loaded now. Model is the id that
// LLMCommand.Model accepts. APIModelID is the id on the share's /v1 ("" when the
// host does not say). Status and Label are the host's words ("" unknown).
// Context is null when unknown. AskedContext is the context that was requested
// when it was loaded, when the host or farm-llm knows it (the host may load less
// than asked, then Context is lower); null otherwise, and in the reports of a
// farm-llm that is older than this field.
type LLMLoaded struct {
	Model      string `json:"model"`
	APIModelID string `json:"api_model_id"`
	Label      string `json:"label"`
	Status     string `json:"status"`
	Context    *int   `json:"context"`
	// AskedContext is added after Context (additive; absent in older reports).
	AskedContext *int `json:"asked_context"`
	// Efforts are the reasoning levels the host takes for this model (see
	// LLMInstalled.Efforts).
	Efforts []string `json:"efforts"`
}

// Limits of a context length (tokens) a load may ask for.
const (
	MinLLMContext = 1024
	MaxLLMContext = 1048576
)

// LLMInstalled is a model that is installed on the host. Only Ready models can
// be loaded. DiskGB is null when unknown.
type LLMInstalled struct {
	Model  string   `json:"model"`
	Name   string   `json:"name"`
	Ready  bool     `json:"ready"`
	DiskGB *float64 `json:"disk_gb"`
	// Efforts are the reasoning levels (LLMEfforts, in that order) the host takes for
	// this model: null = not known (a farm-llm older than the field, or a host that
	// does not say), [] = the model has none. Never an invented list.
	Efforts []string `json:"efforts"`
}

// LLMEfforts are the reasoning levels a model machine may report, weakest first.
var LLMEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// EffortsOf returns the reasoning levels the report lists for a model name (a
// model id, or the id on the share). known is false when the report does not
// have the model or does not say; levels is then nil. A loaded entry is asked
// first, then an installed one.
func (r LLMReportRequest) EffortsOf(name string) (levels []string, known bool) {
	for _, m := range r.Loaded {
		if (m.Model == name || m.APIModelID == name) && m.Efforts != nil {
			return m.Efforts, true
		}
	}
	for _, m := range r.Installed {
		if m.Model == name && m.Efforts != nil {
			return m.Efforts, true
		}
	}
	return nil, false
}

// LLMShare is the OpenAI-compatible listener other machines use. URL is the
// base address without /v1 ("" when unknown).
type LLMShare struct {
	URL   string `json:"url"`
	State string `json:"state"`
}

// LLMCommandReport is what a node says about the command it holds. State is
// running, done or failed. Message is the host's own refusal text, as is.
type LLMCommandReport struct {
	ID      int64  `json:"id"`
	State   string `json:"state"`
	Message string `json:"message"`
}

// LLMReportRequest is POST /api/llm/report, every LLMReportEveryS seconds,
// Authorization: Bearer flk_... . The four memory numbers are GB, finite and
// >= 0, or null when the server does not give them (Ollama and plain OpenAI
// servers never do). When Host is not "ok" the program sends nulls and empty lists. Command is the command the node holds, or
// null.
type LLMReportRequest struct {
	Host        string            `json:"host"`
	HostKind    string            `json:"host_kind"`
	VRAMUsedGB  *float64          `json:"vram_used_gb"`
	VRAMTotalGB *float64          `json:"vram_total_gb"`
	RAMUsedGB   *float64          `json:"ram_used_gb"`
	RAMTotalGB  *float64          `json:"ram_total_gb"`
	Loaded      []LLMLoaded       `json:"loaded"`
	Installed   []LLMInstalled    `json:"installed"`
	Share       LLMShare          `json:"share"`
	Command     *LLMCommandReport `json:"command"`
	// CanContext says this farm-llm applies LLMCommand.Context when it loads a
	// model. A farm-llm older than the field never sends it (false): the farm
	// then sends no context to it.
	CanContext bool `json:"can_context"`
}

// LLMCommand is a command given to a node. It is given at most once. For a
// load, Model is an installed model id and Keep says whether the models that
// are loaded stay loaded (false: they are unloaded first). For an unload, Model
// is the Model of a loaded entry and Keep is false. Context is the context length
// in tokens a load asks for (MinLLMContext..MaxLLMContext); 0 or absent: the model
// server's own choice. It is only given to a node that reported CanContext.
type LLMCommand struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	Model   string `json:"model"`
	Keep    bool   `json:"keep"`
	Context int    `json:"context,omitempty"`
}

// LLMReportResponse is the 200 of a report.
type LLMReportResponse struct {
	Command *LLMCommand `json:"command"`
}

// EnsureLLMReport makes the slices non-nil.
func EnsureLLMReport(r LLMReportRequest) LLMReportRequest {
	if r.Loaded == nil {
		r.Loaded = []LLMLoaded{}
	}
	if r.Installed == nil {
		r.Installed = []LLMInstalled{}
	}
	return r
}

// ModelNames are the names a pipeline step may use on a machine: the models it has
// loaded, the ones installed and ready, then the names saved on the machine's page,
// each once, in that order. Nothing has to be set up first: whatever the machine says
// it has can be chosen. The id on the share of a loaded model is accepted as well.
func (r LLMReportRequest) ModelNames(saved []string) []string {
	out := make([]string, 0, len(r.Loaded)+len(r.Installed)+len(saved))
	add := func(n string) {
		if n == "" {
			return
		}
		for _, o := range out {
			if o == n {
				return
			}
		}
		out = append(out, n)
	}
	for _, m := range r.Loaded {
		add(m.Model)
	}
	for _, m := range r.Installed {
		if m.Ready {
			add(m.Model)
		}
	}
	for _, n := range saved {
		add(n)
	}
	return out
}

// HasModel reports whether name is one of ModelNames (or the id on the share of a loaded model).
func (r LLMReportRequest) HasModel(name string, saved []string) bool {
	for _, m := range r.Loaded {
		if m.APIModelID == name {
			return true
		}
	}
	for _, n := range r.ModelNames(saved) {
		if n == name {
			return true
		}
	}
	return false
}
