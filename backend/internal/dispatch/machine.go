package dispatch

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// Model machines in the dispatcher. A step with `machine` and `model` runs on the model the machine's share
// serves; the farm loads it when it is not loaded. MachineCode is pure: the claim
// adds the side effects (hold, load command, failing the step).

// ModelWaitAfterDoneS is how long a finished load command may wait for the report
// that shows the model loaded, before the step fails.
const ModelWaitAfterDoneS = 30

// LoadSilentFailS is how long a machine may be silent while a task waits for a
// load it asked for before the step fails (the hold goes with the task).
const LoadSilentFailS = 900

// MachineView is a model machine with what a step needs of it.
type MachineView struct {
	Node   store.LLMNode
	Online bool
	Rep    protocol.LLMReportRequest
	Cmd    store.LLMCommandRec
	Models []string
	// Contexts is the context length pipelines ask for per model name (absent: the
	// model server's own choice).
	Contexts map[string]int
}

// Name is the machine's name.
func (m MachineView) Name() string { return m.Node.Name }

// HeldBy is the task that holds the machine, 0 = free.
func (m MachineView) HeldBy() int64 {
	if m.Node.HeldByTask == nil {
		return 0
	}
	return *m.Node.HeldByTask
}

// NewMachineView parses a node row at a time.
func NewMachineView(n store.LLMNode, now time.Time) MachineView {
	return MachineView{Node: n, Online: store.LLMOnline(n, now), Rep: store.ParseLLMReport(n.Report),
		Cmd: store.ParseLLMCommand(n.Command).AtNode(n, now), Models: store.ParseLLMModels(n.Models), Contexts: store.ParseLLMModelContexts(n.ModelContexts)}
}

// Machines are all model machines by name.
type Machines struct {
	byName map[string]MachineView
	now    time.Time
}

// LoadMachines reads every registered machine.
func LoadMachines(ctx context.Context, q store.Q, now time.Time) (*Machines, error) {
	ns, err := q.ListLLMNodes(ctx)
	if err != nil {
		return nil, err
	}
	m := &Machines{byName: map[string]MachineView{}, now: now}
	for _, n := range ns {
		m.byName[n.Name] = NewMachineView(n, now)
	}
	return m, nil
}

// Now is the clock reading the set was loaded at (zero for a nil set).
func (m *Machines) Now() time.Time {
	if m == nil {
		return time.Time{}
	}
	return m.now
}

// Get finds a machine by name.
func (m *Machines) Get(name string) (MachineView, bool) {
	if m == nil {
		return MachineView{}, false
	}
	v, ok := m.byName[name]
	return v, ok
}

// Replace puts fresh rows (after a hold) in the set.
func (m *Machines) Replace(nodes []store.LLMNode) {
	for _, n := range nodes {
		m.byName[n.Name] = NewMachineView(n, m.now)
	}
}

// Of lists the machines a pipeline names that exist, in id order (the order holds are taken in).
func (m *Machines) Of(names []string) []MachineView {
	var out []MachineView
	for _, name := range names {
		if v, ok := m.Get(name); ok {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b MachineView) int { return int(a.Node.ID - b.Node.ID) })
	return out
}

// PipelineMachines are the machine names of a pipeline, each once, in step order.
func PipelineMachines(spec pipeline.Spec) []string {
	var out []string
	for _, st := range spec.Steps {
		if st.Machine != "" && !slices.Contains(out, st.Machine) {
			out = append(out, st.Machine)
		}
	}
	return out
}

// MachineResult is the outcome of MachineCode.
type MachineResult struct {
	Code string // dto.EligOK or one of the machine codes
	Text string // what a person reads
	// Load: the model is installed and nothing loads it: the claim issues a load.
	Load bool
	// Fail: the step cannot run on this machine; Text is the reason. The claim fails it.
	Fail bool
	// Context is the context length the load asks for (0: the model server's own choice).
	Context int
}

// wantContext is the context length the machine's list asks for this model, 0 when
// there is none or the machine's program cannot apply one (it would load the model
// and ignore the number, and the farm would ask again and again).
func wantContext(m MachineView, model string) int {
	if !m.Rep.CanContext || !protocol.LLMCaps(m.Rep.HostKind).Load {
		return 0
	}
	return m.Contexts[model]
}

// contextOK says whether a ready loaded entry has the context the step wants. It never
// asks for a reload it has no way to end: a load command of this model that was asked
// this context and finished is believed whatever the host says it loaded (the host may
// load less than asked); else the context asked at the load (when the host or the
// program said it) is compared, else the context that is loaded; with neither known
// the entry is accepted.
func contextOK(e protocol.LLMLoaded, want int, cmd store.LLMCommandRec, model string) bool {
	if want == 0 {
		return true
	}
	if cmd.Kind == protocol.LLMCommandLoad && cmd.State == protocol.LLMCmdDone && cmd.Context == want && (cmd.Model == model || cmd.Model == e.Model) {
		return true
	}
	if e.AskedContext != nil {
		return *e.AskedContext == want
	}
	if e.Context != nil {
		return *e.Context == want
	}
	return true
}

// MachineCode says whether the machine of a step can run it now, after the worker
// checks passed. Pure: it reads only the candidate's Machines. taskID is the task
// asking (0 in a preview).
func MachineCode(c Candidate, now time.Time) MachineResult {
	sp := c.Spec
	if sp.Machine == "" {
		return MachineResult{Code: dto.EligOK}
	}
	unavailable := func(format string, a ...any) MachineResult {
		return MachineResult{Code: dto.EligModelUnavailable, Text: fmt.Sprintf(format, a...)}
	}
	own, ok := c.Machines.Get(sp.Machine)
	if !ok {
		return unavailable("The machine %s no longer exists. Choose another one for the step.", sp.Machine)
	}
	// the hold takes every machine of the pipeline, so one that another task holds stops the step
	for _, v := range c.Machines.Of(c.PipelineMachines) {
		if h := v.HeldBy(); h != 0 && h != c.Task.ID {
			return MachineResult{Code: dto.EligMachineBusy, Text: fmt.Sprintf("%s is in use by task #%d", v.Name(), h)}
		}
	}
	name, model := own.Name(), sp.Model
	if !own.Online {
		if own.HeldBy() == c.Task.ID && own.Node.HeldCommandID != nil && own.Node.LastSeenAt != nil &&
			now.Sub(*own.Node.LastSeenAt) > LoadSilentFailS*time.Second {
			return MachineResult{Code: dto.EligMachineOffline, Fail: true,
				Text: fmt.Sprintf("%s stopped reporting while loading %s", name, model)}
		}
		text := name + " is offline"
		if ls := own.Node.LastSeenAt; ls != nil {
			text += " (last seen " + sinceText(now.Sub(*ls)) + ")"
		}
		if own.Cmd.State == protocol.LLMCmdFailed && own.Cmd.Message == store.LLMSilentText {
			text += ". It stopped reporting while a command ran"
		}
		return MachineResult{Code: dto.EligMachineOffline, Text: text}
	}
	if !own.Rep.HasModel(model, own.Models) {
		return unavailable("%s is not a model of %s. Check its name on the machine's page.", model, name)
	}
	rep := own.Rep
	kind := hostName(rep.HostKind)
	switch rep.Host {
	case protocol.HostNotRunning:
		return unavailable("The model server on %s is not running (Ollama, Strata or another)", name)
	case protocol.HostUnexpected:
		return unavailable("%s on %s answered in a way this version does not understand", kind, name)
	case protocol.HostNeedsKey:
		return unavailable("%s on %s wants an API key, and the farm sends none", kind, name)
	}
	// another command (a person's unload, a load of another model) must end first: it
	// could take the model away under the step
	if c := own.Cmd; c.Active() && !(c.Kind == protocol.LLMCommandLoad && c.Model == model) {
		return MachineResult{Code: dto.EligModelLoading, Text: fmt.Sprintf("%s is finishing another load", name)}
	}
	if e, ok := loadedEntry(rep, model); ok && !strings.EqualFold(e.Status, "error") && !strings.EqualFold(e.Status, "ready") {
		// loading or unloading: wait. An instance in the status error is not a load in
		// progress: it falls through to the command logic below (load once, then fail)
		return MachineResult{Code: dto.EligModelLoading, Text: fmt.Sprintf("Loading %s on %s", model, name)}
	}
	want := wantContext(own, model)
	e, isLoaded := loadedEntry(rep, model)
	mismatch := false
	if isLoaded && strings.EqualFold(e.Status, "ready") && !contextOK(e, want, own.Cmd, model) {
		// loaded with another context than the machine's list asks: it is loaded again, unless
		// there is no way to (not installed here): then it runs as it is
		for _, m := range rep.Installed {
			mismatch = mismatch || (m.Model == model && m.Ready)
		}
	}
	if isLoaded && strings.EqualFold(e.Status, "ready") && !mismatch {
		switch {
		case !strings.EqualFold(e.Status, "ready"):
			return MachineResult{Code: dto.EligModelLoading, Text: fmt.Sprintf("Loading %s on %s", model, name)}
		case rep.Share.State != protocol.ShareOn || rep.Share.URL == "":
			if rep.HostKind != protocol.HostStrata {
				return unavailable("Other machines cannot reach the model server on %s. Let it listen on the network", name)
			}
			return unavailable("Sharing is off on %s. Turn on Share with other devices in Strata.", name)
		case e.APIModelID == "":
			return unavailable("%s does not say which id to use for %s", name, model)
		case !plainURL(rep.Share.URL):
			return unavailable("The share address of %s (%s) is not a plain http or https address", name, rep.Share.URL)
		case !pipeline.MachineModelPattern.MatchString(e.APIModelID):
			return unavailable("The id %s of %s on %s has characters a worker does not accept", e.APIModelID, model, name)
		}
		return MachineResult{Code: dto.EligOK}
	}
	if !protocol.LLMCaps(rep.HostKind).Load {
		return unavailable("%s cannot switch models. Load %s there by hand.", name, model)
	}
	installed := false
	for _, m := range rep.Installed {
		if m.Model == model {
			installed = m.Ready
			if !m.Ready {
				return unavailable("%s is not ready on %s", model, name)
			}
		}
	}
	if !installed {
		return unavailable("%s is not installed on %s", model, name)
	}
	cmd := own.Cmd
	loading := MachineResult{Code: dto.EligModelLoading, Text: fmt.Sprintf("Loading %s on %s", model, name)}
	if want > 0 {
		loading.Text = fmt.Sprintf("Loading %s with a context of %d on %s", model, want, name)
	}
	if cmd.Active() {
		return loading
	}
	mine := own.HeldBy() == c.Task.ID && own.Node.HeldCommandID != nil && *own.Node.HeldCommandID == cmd.ID
	if mine && cmd.Kind == protocol.LLMCommandLoad && cmd.Model == model {
		switch {
		case cmd.State == protocol.LLMCmdFailed && cmd.Message != store.LLMNotPickedText:
			// a command the machine never took is not a refusal: it is issued again
			msg := strings.TrimSpace(cmd.Message)
			if msg == "" {
				msg = "No reason was given."
			}
			return MachineResult{Code: dto.EligModelUnavailable, Fail: true, Text: fmt.Sprintf("%s could not load %s: %s", name, model, msg)}
		case cmd.State == protocol.LLMCmdDone && cmd.FinishedAt != nil && cmd.Context == want:
			if now.Sub(*cmd.FinishedAt) <= ModelWaitAfterDoneS*time.Second {
				return loading
			}
			return MachineResult{Code: dto.EligModelUnavailable, Fail: true,
				Text: fmt.Sprintf("%s says it loaded %s, but the model is not ready there", name, model)}
		}
	}
	loading.Load, loading.Context = true, want
	return loading
}

// sinceText says how long ago in a few words ("just now", "5 min ago", "3 h ago", "2 d ago").
func sinceText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d d ago", int(d.Hours()/24))
}

// plainURL is true for an http or https address with a host and nothing a
// worker would refuse (user name, query, fragment, spaces or quotes).
func plainURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil &&
		u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(raw, " \t\r\n\"'`$\\")
}

// loadedEntry finds a ready or loading entry of the host's loaded list by the
// model id or the id on the share.
func loadedEntry(rep protocol.LLMReportRequest, name string) (protocol.LLMLoaded, bool) {
	var found protocol.LLMLoaded
	ok := false
	for _, m := range rep.Loaded {
		if m.Model == name || m.APIModelID == name {
			if !ok || strings.EqualFold(m.Status, "ready") {
				found, ok = m, true
			}
		}
	}
	return found, ok
}

// ModelState is the state of a name of a machine's list (dto.LLMModel*).
func ModelState(rep protocol.LLMReportRequest, name string) string {
	if e, ok := loadedEntry(rep, name); ok && strings.EqualFold(e.Status, "ready") {
		return dto.LLMModelLoaded
	}
	for _, m := range rep.Installed {
		if m.Model == name && m.Ready {
			return dto.LLMModelInstalled
		}
	}
	if protocol.LLMCaps(rep.HostKind).Installed {
		return dto.LLMModelMissing
	}
	return dto.LLMModelUnchecked
}

// LocalFor builds the assignment's model: the share without /v1, the id on the
// share and the context of the loaded entry (0 = unknown).
func LocalFor(c Candidate) *protocol.AssignmentLocal {
	own, ok := c.Machines.Get(c.Spec.Machine)
	if !ok {
		return nil
	}
	e, ok := loadedEntry(own.Rep, c.Spec.Model)
	if !ok {
		return nil
	}
	url := strings.TrimSuffix(strings.TrimRight(own.Rep.Share.URL, "/"), "/v1")
	ctx := 0
	if e.Context != nil && *e.Context > 0 {
		ctx = *e.Context
	}
	harness := c.Spec.Profile
	if harness == "" {
		harness = "opencode"
	}
	return &protocol.AssignmentLocal{Endpoint: url, Model: e.APIModelID, Context: ctx, Harness: harness, Effort: c.Spec.Effort}
}

// hostName is how a text names the model server of a kind.
func hostName(kind string) string {
	switch kind {
	case protocol.HostStrata:
		return "Strata"
	case protocol.HostOllama:
		return "Ollama"
	}
	return "The model server"
}

// MachineTasks is a task waiting for a machine.
type MachineTask struct {
	ID    int64
	Title string
}

// MachineQueue lists, for each machine name, the queued tasks whose next step runs
// on a machine of their pipeline and that do not hold it, in queue order.
func MachineQueue(ctx context.Context, q store.Q, holders map[string]int64) (map[string][]MachineTask, error) {
	out := map[string][]MachineTask{}
	var after store.QueueCursor
	seen := map[int64]bool{}
	for {
		page, err := q.QueuedSteps(ctx, after, store.QueuePage)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			return out, nil
		}
		ids := make([]int64, len(page))
		for i, s := range page {
			ids[i] = s.TaskID
		}
		tasks, err := q.TasksByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, s := range page {
			task, ok := tasks[s.TaskID]
			if !ok || seen[task.ID] {
				continue
			}
			spec, err := flow.SpecOf(task)
			if err != nil || s.Position >= len(spec.Steps) || spec.Steps[s.Position].Machine == "" {
				continue
			}
			seen[task.ID] = true
			for _, name := range flow.MachinesFrom(spec, s.Position) {
				if holders[name] != task.ID {
					out[name] = append(out[name], MachineTask{ID: task.ID, Title: task.Title})
				}
			}
		}
		if len(page) < store.QueuePage {
			return out, nil
		}
		after = page[len(page)-1].Cursor()
	}
}
