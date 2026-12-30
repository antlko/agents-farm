package llmnode

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"agent-farm/internal/protocol"
)

// ErrRevoked means the farm no longer accepts this node's key.
var ErrRevoked = errors.New("the farm no longer accepts this machine's key (the node was removed in the dashboard). Run: farm-llm setup --server URL --token TOKEN with a new token")

// loadWait is how long a load is followed before it is called failed. The farm
// gives up at protocol.LLMCommandMaxRunS; this is a little earlier so the farm
// hears the node's own words first.
const loadWait = (protocol.LLMCommandMaxRunS - 20) * time.Second

// Node is one running LLM node: it reads the model server, reports, and carries
// out the one command it knows.
type Node struct {
	Paths Paths
	Host  Host
	Farm  *Farm
	Share *Sharer
	Now   func() time.Time
	Log   func(format string, args ...any)

	cmd   CmdState
	retry bool             // a load was refused with a retryable word: ask again
	async chan asyncResult // the end of a load or unload that took long
}

// asyncResult is how a load or unload ended.
type asyncResult struct {
	cmdID   int64
	refusal string
	err     error
	jobID   string // the host's job of an accepted load ("" when none was named)
}

// NewNode loads the command state kept on disk.
func NewNode(p Paths, h Host, f *Farm, sh *Sharer) *Node {
	return &Node{Paths: p, Host: h, Farm: f, Share: sh, Now: time.Now, Log: func(string, ...any) {}, cmd: p.LoadState(),
		async: make(chan asyncResult, 4)}
}

// Command is the last command taken (for status).
func (n *Node) Command() CmdState { return n.cmd }

// BuildReport makes the report of a snapshot. When the server is not ok the
// numbers are null and the lists empty: a failure never turns into a zero.
func (n *Node) BuildReport(ctx context.Context, s Snapshot) protocol.LLMReportRequest {
	r := protocol.LLMReportRequest{Host: s.State, HostKind: n.Host.Kind(), Share: n.Share.Check(ctx, n.Now()), Command: n.cmd.Report(),
		CanContext: protocol.LLMCaps(n.Host.Kind()).Load} // this program applies the context of a load wherever a load is possible
	if s.State == protocol.HostOK {
		r.VRAMUsedGB, r.VRAMTotalGB, r.RAMUsedGB, r.RAMTotalGB = s.VRAMUsedGB, s.VRAMTotalGB, s.RAMUsedGB, s.RAMTotalGB
		r.Loaded, r.Installed = s.Loaded, s.Installed
	}
	return protocol.EnsureLLMReport(r)
}

// Tick is one cycle: read the host, follow a running load, report, and take a
// command from the answer. It returns the farm's error (ErrRevoked for a 401).
func (n *Node) Tick(ctx context.Context) error {
	s := n.Host.Snapshot(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	n.drainAsync()
	n.follow(s)
	if n.retry {
		n.retry = false
		// follow may just have ended the command: then there is nothing to ask again
		if n.cmd.State == protocol.LLMCmdRunning {
			n.retryLoad(ctx, s)
		}
	}
	resp, err := n.Farm.Report(ctx, n.BuildReport(ctx, s))
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
			return ErrRevoked
		}
		return err
	}
	if resp.Command != nil {
		n.take(ctx, *resp.Command)
	}
	return nil
}

// drainAsync takes in the ends of operations that ran long.
func (n *Node) drainAsync() {
	for {
		select {
		case r := <-n.async:
			n.apply(r)
		default:
			return
		}
	}
}

// apply ends the running command when its load or unload failed, with the
// server's words. A success needs nothing here: follow finishes the command when
// a snapshot shows the result.
func (n *Node) apply(r asyncResult) {
	if r.cmdID != n.cmd.ID || n.cmd.State != protocol.LLMCmdRunning {
		return
	}
	if r.err == nil && r.refusal == "" {
		cs := n.cmd
		cs.JobID, cs.LoadAccepted = cmp.Or(r.jobID, cs.JobID), cs.LoadAccepted || cs.Kind == protocol.LLMCommandLoad
		n.setCmd(cs)
	}
	switch {
	case errors.Is(r.err, context.Canceled):
		// the program is stopping: the command stays running on disk
	case errors.Is(r.err, context.DeadlineExceeded):
		verb := "loading"
		if n.cmd.Kind == protocol.LLMCommandUnload {
			verb = "unloading"
		}
		n.finish(protocol.LLMCmdFailed, HostName(n.Host.Kind())+" did not finish "+verb+" the model in time.")
	case r.err != nil:
		n.finish(protocol.LLMCmdFailed, r.err.Error())
	case r.refusal != "":
		if n.cmd.Kind == protocol.LLMCommandLoad && n.retryableText(r.refusal) {
			n.retry = true // the immediate 409 of a busy host is asked again like a job error
			return
		}
		n.finish(protocol.LLMCmdFailed, r.refusal)
	}
}

func (n *Node) setCmd(c CmdState) {
	n.cmd = c
	if err := n.Paths.SaveState(c); err != nil {
		n.Log("cannot save %s: %v", n.Paths.State(), err)
	}
}

func (n *Node) finish(state, msg string) {
	c := n.cmd
	c.State, c.Message = state, cleanField(msg)
	n.setCmd(c)
	n.Log("command %d (%s %s): %s %s", c.ID, c.Kind, c.Model, c.State, c.Message)
}

// staleErrGrace is how long an instance that was already in the status error when
// a load started is believed to be old news; after it the error is the answer.
const staleErrGrace = 60 * time.Second

// follow advances a running command. A load is done when the host lists the model
// as ready ("loading" keeps waiting, "error" fails it with the host's words); an
// unload is done when every instance asked about is gone ("unloading" is still
// there). Either is failed when it did not happen within loadWait.
func (n *Node) follow(s Snapshot) {
	if n.cmd.State != protocol.LLMCmdRunning || s.State != protocol.HostOK && n.Now().Sub(time.Unix(n.cmd.StartedAt, 0)) <= loadWait {
		return
	}
	if s.State == protocol.HostOK {
		if n.cmd.Kind == protocol.LLMCommandUnload {
			gone := true
			for _, id := range n.cmd.Instances {
				if s.HasInstance(id) {
					gone = false
				}
			}
			if gone {
				n.finish(protocol.LLMCmdDone, "")
				return
			}
		} else {
			// with a context, an instance of another context is the old one until the host
			// has taken the load; after that the host's word wins (it may load less)
			if s.HasLoadedWith(n.cmd.Model, n.cmd.Context) || n.cmd.Context > 0 && n.cmd.LoadAccepted && s.HasLoaded(n.cmd.Model) {
				n.finish(protocol.LLMCmdDone, "")
				return
			}
			if j, ok := n.jobOf(s); ok && j.failed() {
				if n.retryable(j) {
					n.retry = true
					return
				}
				msg := j.text
				if msg == "" {
					msg = HostName(n.Host.Kind()) + " could not load the model (its job ended in " + strings.ToLower(j.state) + ")."
				}
				n.finish(protocol.LLMCmdFailed, msg)
				return
			}
			if id, msg, ok := s.ErrorOf(n.cmd.Model); ok {
				old := n.cmd.StaleErr && id == n.cmd.StaleErrID && n.Now().Sub(time.Unix(n.cmd.StartedAt, 0)) <= staleErrGrace
				if !old {
					n.finish(protocol.LLMCmdFailed, msg)
					return
				}
			}
		}
	}
	if n.Now().Sub(time.Unix(n.cmd.StartedAt, 0)) > loadWait {
		if n.cmd.Kind == protocol.LLMCommandUnload {
			n.finish(protocol.LLMCmdFailed, "The model was not unloaded in time.")
		} else {
			n.finish(protocol.LLMCmdFailed, "The model was not loaded in time.")
		}
	}
}

// jobOf finds the host's job of the running load: by the id the host gave, else
// the newest load job of the model that was not there before the load was asked.
func (n *Node) jobOf(s Snapshot) (jobRef, bool) {
	if n.cmd.JobID != "" {
		return s.jobByID(n.cmd.JobID)
	}
	if n.cmd.BeforeSet {
		return s.newestLoadJob(n.cmd.Model, n.cmd.JobsBefore)
	}
	return jobRef{}, false
}

// retryWindow is how long a load that the host refuses with "finish or cancel ..."
// is asked again (something else, often a request of a task, is still running).
const retryWindow = 90 * time.Second

func (n *Node) retryable(j jobRef) bool { return n.retryableText(j.text) }

// retryableText is true for a refusal worth asking again (the host is busy with
// something else), while the retry window of the command lasts.
func (n *Node) retryableText(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "finish or cancel") && n.cmd.Retries < 30 && n.Now().Sub(time.Unix(n.cmd.StartedAt, 0)) <= retryWindow
}

// retryLoad asks the host for the running load again after a retryable refusal.
func (n *Node) retryLoad(ctx context.Context, s Snapshot) {
	cs := n.cmd
	// someone else's load of this model is under way: follow it instead of asking
	if j, ok := s.runningLoadJob(cs.Model); ok {
		cs.JobID = j.id
		n.setCmd(cs)
		return
	}
	cs.JobID, cs.JobsBefore, cs.BeforeSet, cs.Retries, cs.LoadAccepted = "", s.JobIDs(), true, cs.Retries+1, false
	n.setCmd(cs)
	model, keep, ctxLen := cs.Model, cs.Keep, cs.Context
	n.Log("command %d: %s refused the load, asking again (%d)", cs.ID, HostName(n.Host.Kind()), cs.Retries)
	n.run(ctx, func(octx context.Context) (string, error) { return n.Host.Load(octx, model, keep, ctxLen, s) })
}

// take carries out a command from the farm. An id at or below the last one taken
// is never run again (the farm gives a command once; this guards a restart).
func (n *Node) take(ctx context.Context, c protocol.LLMCommand) {
	if c.ID <= n.cmd.ID {
		n.Log("command %d ignored: already taken", c.ID)
		return
	}
	n.setCmd(CmdState{ID: c.ID, Kind: c.Kind, Model: cleanField(c.Model), Keep: c.Keep && c.Kind == protocol.LLMCommandLoad,
		Context: c.Context, State: protocol.LLMCmdRunning, StartedAt: n.Now().Unix()})
	if c.Kind != protocol.LLMCommandLoad && c.Kind != protocol.LLMCommandUnload {
		n.finish(protocol.LLMCmdFailed, "This command is not known to this version of farm-llm.")
		return
	}
	if c.Model == "" || n.cmd.Model != c.Model {
		n.finish(protocol.LLMCmdFailed, "The model name is not usable.")
		return
	}
	if c.Context != 0 && (c.Kind != protocol.LLMCommandLoad || c.Context < protocol.MinLLMContext || c.Context > protocol.MaxLLMContext) {
		n.finish(protocol.LLMCmdFailed, "The context length is not usable.")
		return
	}
	name := HostName(n.Host.Kind())
	caps := protocol.LLMCaps(n.Host.Kind())
	if c.Kind == protocol.LLMCommandLoad && !caps.Load || c.Kind == protocol.LLMCommandUnload && !caps.Unload {
		n.finish(protocol.LLMCmdFailed, name+" cannot load or unload models from here.")
		return
	}
	n.Log("command %d: %s %s", c.ID, c.Kind, c.Model)
	s := n.Host.Snapshot(ctx)
	switch s.State {
	case protocol.HostNotRunning:
		n.finish(protocol.LLMCmdFailed, "The model server is not running on this machine (Ollama, Strata or another).")
		return
	case protocol.HostUnexpected:
		n.finish(protocol.LLMCmdFailed, name+" answered, but not in a form this version of farm-llm understands.")
		return
	case protocol.HostNeedsKey:
		n.finish(protocol.LLMCmdFailed, name+" wants an API key, and farm-llm sends none.")
		return
	}
	if c.Kind == protocol.LLMCommandUnload {
		ids, present := s.InstanceIDs(c.Model)
		if !present { // already gone: what was asked is true
			n.finish(protocol.LLMCmdDone, "")
			return
		}
		for _, id := range ids {
			if !n.Host.UsableInstance(id) {
				n.finish(protocol.LLMCmdFailed, name+" gave this model an instance id that farm-llm will not use, so it cannot be unloaded from here.")
				return
			}
		}
		cs := n.cmd
		cs.Instances = ids
		n.setCmd(cs)
		n.run(ctx, func(octx context.Context) (refusal string, err error) {
			for _, id := range ids {
				if refusal, err = n.Host.Unload(octx, id); refusal != "" || err != nil {
					break
				}
			}
			return refusal, err
		})
	} else {
		m, ok := s.FindInstalled(c.Model)
		if !ok || !m.Ready {
			n.finish(protocol.LLMCmdFailed, "The model is not installed and ready on this machine.")
			return
		}
		if s.HasLoadedWith(c.Model, c.Context) {
			n.finish(protocol.LLMCmdDone, "")
			return
		}
		if id, _, bad := s.ErrorOf(c.Model); bad {
			// a stuck error instance is not a load: ask the server again, and do not
			// let that old instance end the new load at once
			cs := n.cmd
			cs.StaleErr, cs.StaleErrID = true, id
			n.setCmd(cs)
		} else if j, running := s.runningLoadJob(c.Model); running || s.IsLoading(c.Model) {
			// the server is already loading it (its instance may not be listed yet):
			// follow that load, by its job so that its failure is seen
			if running {
				cs := n.cmd
				cs.JobID = j.id
				n.setCmd(cs)
			}
			return
		}
		cs := n.cmd
		cs.JobsBefore, cs.BeforeSet = s.JobIDs(), true
		n.setCmd(cs)
		keep := n.cmd.Keep
		n.run(ctx, func(octx context.Context) (string, error) { return n.Host.Load(octx, c.Model, keep, c.Context, s) })
	}
}

// inlineWait is how long run waits for an answer before it goes on without it.
var inlineWait = time.Second

// run carries out a load or an unload. It may take minutes, so it runs on its
// own and the reports keep flowing; a quick answer is taken in at once. It is
// bounded by preloadTimeout.
func (n *Node) run(ctx context.Context, do func(context.Context) (string, error)) {
	id := n.cmd.ID
	done := make(chan asyncResult, 1)
	go func() {
		octx, cancel := context.WithTimeout(ctx, preloadTimeout)
		defer cancel()
		var refusal string
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("internal error: %v", r)
				}
			}()
			refusal, err = do(octx)
		}()
		res := asyncResult{cmdID: id, refusal: refusal, err: err}
		if jr, ok := n.Host.(JobReporter); ok && err == nil && refusal == "" {
			res.jobID = jr.LastJobID()
		}
		done <- res
	}()
	select {
	case r := <-done:
		n.apply(r)
	case <-time.After(inlineWait):
		go func() {
			select {
			case n.async <- <-done:
			default:
			}
		}()
	}
}

// safeTick is Tick that cannot end the program: a panic in one cycle is logged
// (with its stack, in farm-llm.log) and the next cycle starts as usual.
func (n *Node) safeTick(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			n.Log("internal error in one cycle (it is tried again): %v\n%s", r, debug.Stack())
			err = fmt.Errorf("internal error: %v", r)
		}
	}()
	return n.Tick(ctx)
}

// lockTouchEvery is how often the lock file is touched (it goes stale after 20 s).
var lockTouchEvery = 5 * time.Second

// Run ticks every protocol.LLMReportEveryS seconds until ctx ends or the key is
// revoked. A farm that cannot be reached is not an error: it is tried again.
func (n *Node) Run(ctx context.Context) error {
	if err := n.Paths.AcquireLock(n.Now()); err != nil {
		return err
	}
	defer n.Paths.ReleaseLock()
	var lastErr string
	t := time.NewTicker(protocol.LLMReportEveryS * time.Second)
	defer t.Stop()
	// the lock is kept fresh from its own ticker: a slow tick (the model server and the
	// farm each may take seconds) must not let it look abandoned
	lockDone := make(chan struct{})
	defer close(lockDone)
	every := lockTouchEvery
	go func() {
		lt := time.NewTicker(every)
		defer lt.Stop()
		for {
			select {
			case <-lockDone:
				return
			case <-lt.C:
				n.Paths.TouchLock(n.Now())
			}
		}
	}()
	for {
		n.Paths.TouchLock(n.Now())
		err := n.safeTick(ctx)
		switch {
		case errors.Is(err, ErrRevoked):
			return err
		case ctx.Err() != nil:
			return nil
		case err != nil:
			if msg := cleanField(err.Error()); msg != lastErr {
				n.Log("cannot report: %s (trying again)", msg)
				lastErr = msg
			}
		case lastErr != "":
			n.Log("reporting again")
			lastErr = ""
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
