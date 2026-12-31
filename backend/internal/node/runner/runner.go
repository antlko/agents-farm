// Package runner executes one assignment: prepare on the host, run in a
// container, stream and upload the log, collect the patch, report, clean up
// (spec 7.2). A step survives a worker restart: its container is found again
// by label and its log is rebuilt by replaying `docker logs`.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

// Stop reasons passed to Step.Stop.
const (
	StopCanceled = protocol.StopCanceled // server canceled it: no result is sent
	StopStale    = protocol.StopStale    // server says it is stale: no result is sent
	StopLocal    = "local"               // `farm-node stop`: reported as stopped_on_worker
)

// Deps are the collaborators of a Runner.
type Deps struct {
	Paths  config.Paths
	Config func() config.Config
	Client *client.Client
	Docker *container.Docker
	Git    *gitx.Git
	State  *state.DB
	Now    func() time.Time
	Image  func() string
	// BrowserImage is the image of a step that needs a browser (nil: the
	// browser image of Image()).
	BrowserImage func() string
	// OpenCodeImage is the image of a step on an OpenCode profile (nil: derived
	// from the runner image, on top of the browser image when the worker has one).
	OpenCodeImage func() string
	Log           *slog.Logger
	// Probe asks a local model server for its models from a container (nil:
	// doctor.ProbeEndpoint with Docker). Used for --local-model auto.
	Probe func(ctx context.Context, image string, p config.Profile, key string) doctor.Probe
	// OnProfileChange is called after a limit or sign-in problem was recorded
	// for a profile, so the daemon can send a new hello.
	OnProfileChange func()
	// HeartbeatNow sends a heartbeat at once (optional). A resumed step uses it
	// to be listed, and so revived, before it asks for its secrets.
	HeartbeatNow func(ctx context.Context)
	UID, GID     int
}

// Runner starts and resumes steps. After a result is accepted, the cleanup of
// the step (container, network, folder) runs in the background; Wait waits for it.
type Runner struct {
	Deps
	// CleanupTimeout bounds the Docker commands of one cleanup (default 60 s).
	CleanupTimeout time.Duration
	// ReviveDelay is the wait between tries to get the secrets of a resumed step (default 1 s).
	ReviveDelay time.Duration
	bg          sync.WaitGroup
}

// New returns a Runner.
func New(d Deps) *Runner {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.OnProfileChange == nil {
		d.OnProfileChange = func() {}
	}
	if d.Image == nil {
		d.Image = container.RunnerTag
	}
	return &Runner{Deps: d, CleanupTimeout: 60 * time.Second}
}

// Step is one running step attempt.
type Step struct {
	r   *Runner
	a   protocol.Assignment
	dir string
	// limitLines are the raw lines with usage-limit data of the run (see collector).
	limitLines [][]byte
	done       chan struct{}

	phase   atomic.Value // string
	startAt time.Time
	lastOut atomic.Int64 // unix nanoseconds of the last output line
	peakMB  atomic.Int64

	stopMu     sync.Mutex
	stopReason string
	stopCh     chan struct{}
	timedOut   atomic.Bool

	log *sink
	up  *uploader

	h          harness.Harness
	profile    config.Profile
	cred       config.Credential
	secretVals map[string]string
	// serviceVals are the values of Assignment.ServiceSecrets: project secrets that
	// only the service containers (and the x-farm-env values) use. They are masked and
	// kept out of patches, but they are not variables of the step.
	serviceVals map[string]string
	// farmPassword is the password of this attempt for the started services. It is
	// only masked: it is worthless after the step, so it is not a secret of the step
	// (a patch that holds it is no problem).
	farmPassword string
	gitCred      *gitx.Cred
	// leftover holds the values of the harness's credential variables that the
	// container was started with (read after a restart), and codexTokens the
	// long strings of the step's Codex login. Both are only masked.
	tokMu       sync.Mutex
	leftover    []string
	codexTokens []string
	baseSHA     string
	resumed     bool
	row         state.Step
}

func (r *Runner) newStep(a protocol.Assignment) *Step {
	s := &Step{r: r, a: a, done: make(chan struct{}), stopCh: make(chan struct{}), secretVals: map[string]string{}, serviceVals: map[string]string{}}
	s.dir = r.Paths.StepDir(a.StepID, a.Attempt)
	s.phase.Store(protocol.PhasePrepare)
	return s
}

// Start begins executing a freshly claimed assignment in the background.
func (r *Runner) Start(ctx context.Context, a protocol.Assignment) *Step {
	s := r.newStep(a)
	s.startAt = r.Now()
	s.lastOut.Store(s.startAt.UnixNano())
	go s.main(ctx)
	return s
}

// Resume continues a step recorded in state.db after a restart.
func (r *Runner) Resume(ctx context.Context, row state.Step) (*Step, error) {
	b, err := os.ReadFile(filepath.Join(r.Paths.StepDir(row.StepID, row.Attempt), "in", protocol.FileAssignment))
	var a protocol.Assignment
	if err == nil {
		err = json.Unmarshal(b, &a)
	}
	if err != nil {
		// Nothing to recover from: report it as interrupted.
		a = protocol.Assignment{StepID: row.StepID, Attempt: row.Attempt, TaskID: row.TaskID, TaskTitle: row.Title,
			Step: protocol.AssignmentStep{Key: row.StepKey, Type: row.StepType, Name: row.StepName}, Profile: row.Profile, Slots: row.Slots}
	}
	s := r.newStep(a)
	s.resumed, s.row = true, row
	s.startAt = time.Unix(row.StartedUnix, 0)
	s.lastOut.Store(r.Now().UnixNano())
	if row.Phase != "" {
		s.phase.Store(row.Phase)
	}
	go s.main(ctx)
	return s, nil
}

// Done is closed when the step goroutine ends.
func (s *Step) Done() <-chan struct{} { return s.done }

// Assignment returns the assignment.
func (s *Step) Assignment() protocol.Assignment { return s.a }

// Info is the heartbeat entry of this step.
func (s *Step) Info() protocol.RunningStep {
	now := s.r.Now()
	return protocol.RunningStep{
		StepID: s.a.StepID, Attempt: s.a.Attempt, Phase: s.phase.Load().(string), Slots: s.a.Slots,
		RunningS: secs(now.Sub(s.startAt)),
		IdleS:    secs(now.Sub(time.Unix(0, s.lastOut.Load()))),
	}
}

func secs(d time.Duration) int {
	if d < 0 {
		return 0
	}
	return int(d / time.Second)
}

// Stop asks the step to end. For canceled/stale the container is killed, the
// folder deleted and no result is sent (a canceled step first sends its changes, see keepCanceledWork); for local a stopped_on_worker error
// is reported.
func (s *Step) Stop(reason string) {
	s.stopMu.Lock()
	defer s.stopMu.Unlock()
	if s.stopReason != "" {
		return
	}
	s.stopReason = reason
	close(s.stopCh)
}

func (s *Step) stopped() string {
	s.stopMu.Lock()
	defer s.stopMu.Unlock()
	return s.stopReason
}

func (s *Step) setPhase(p string) {
	s.phase.Store(p)
	_ = s.r.State.SetPhase(s.a.StepID, s.a.Attempt, p)
}

// finish is what execute decides.
type finish struct {
	res         protocol.ResultRequest
	patch       []byte // upload before the result when non-nil
	patchInfo   *protocol.PatchInfo
	interrupted bool // shutting down: leave everything for the next start
	silent      bool // stop/stale: clean up, send nothing
	keepDir     bool
	// carried: the patch is the work of a step that ended in an error. When the server
	// does not take it, the error is reported without it (not as patch_failed).
	carried bool
}

func str(s string) *string { return &s }
func intp(i int) *int      { return &i }

func (s *Step) fail(reason, msg string) finish {
	return finish{res: protocol.ResultRequest{Outcome: protocol.OutcomeError, ReasonCode: str(reason), Message: str(msg)}, keepDir: true}
}

func (s *Step) release(reason, msg string) finish {
	return finish{res: protocol.ResultRequest{Outcome: protocol.OutcomeReleased, ReasonCode: str(reason), Message: str(msg)}}
}

func (s *Step) main(ctx context.Context) {
	defer close(s.done)
	a := s.a
	logPath := s.r.Paths.StepLog(a.StepID, a.Attempt)
	// The step is recorded as running before its folder exists: a clear of the cache
	// that comes now must never see the folder without its row.
	if !s.resumed {
		_ = s.r.State.PutStep(state.Step{StepID: a.StepID, Attempt: a.Attempt, TaskID: a.TaskID, Title: a.TaskTitle,
			StepKey: a.Step.Key, StepName: a.Step.Name, StepType: a.Step.Type, Profile: a.Profile, Slots: a.Slots,
			Phase: protocol.PhasePrepare, Dir: s.dir, LogPath: logPath, StartedUnix: s.startAt.Unix(), Status: state.StatusRunning})
	}
	forget := func() {
		if !s.resumed {
			_ = s.r.State.Forget(a.StepID, a.Attempt)
		}
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		s.r.Log.Error("cannot create the step folder", "step", a.StepID, "err", err)
		forget()
		return
	}
	var err error
	if s.log, err = newSink(logPath, runsAgent(a)); err != nil {
		s.r.Log.Error("cannot open the step log", "step", a.StepID, "err", err)
		forget()
		return
	}
	defer s.log.Close()
	s.up = newUploader(s.r.Client, a.StepID, a.Attempt, logPath)
	upCtx, stopUp := context.WithCancel(ctx)
	go s.up.Run(upCtx)
	defer stopUp()

	f := s.execute(ctx)
	if f.interrupted || ctx.Err() != nil {
		// leave container, folder and state.db row for the next start; but a container
		// that has ended already holds a refreshed Codex login that nobody may read later
		s.copyBackIfContainerEnded()
		return
	}
	if f.silent {
		s.endSilently()
		s.r.Log.Info("step stopped, no result sent", "step", a.StepID, "attempt", a.Attempt)
		return
	}

	s.setPhase(protocol.PhaseUpload)
	if f.patch != nil {
		sha, err := s.r.Client.PutPatch(ctx, a.StepID, a.Attempt, f.patch)
		switch {
		case ctx.Err() != nil:
			return
		case client.IsStale(err):
			s.endSilently()
			return
		case err != nil && f.carried:
			s.log.Line("[farm] The changes made so far could not be sent: " + s.log.Mask(err.Error()))
		case err != nil:
			f = s.fail(protocol.ReasonPatchFailed, s.log.Mask("The server did not accept the patch: "+err.Error()))
		default:
			if f.patchInfo != nil {
				f.patchInfo.SHA256 = sha
				f.res.Patch = f.patchInfo
			}
		}
	}
	s.log.Flush()
	if err := s.up.Drain(ctx); err != nil {
		return // shutting down
	}
	f.res.LogSize = s.log.Size()
	f.res.DurationS = secs(s.r.Now().Sub(s.startAt))
	f.res.PeakRAMMB = int(s.peakMB.Load())
	// Order (amendment 7): copy the refreshed Codex login back, send the result,
	// free the slot, then clean up in the background. The login must be saved
	// before the slot is free, or the next Codex step could start with the old one.
	s.copyBackCodexAuth()
	err = s.r.Client.Result(ctx, a.StepID, a.Attempt, f.res)
	if ctx.Err() != nil {
		return
	}
	if err != nil && !client.IsStale(err) {
		// Kept on purpose: the step is cleaned up and its slot freed even if the
		// server may not hold the result. Keeping a running step the server no
		// longer expects would hold the slot for ever; the lease on the server
		// ends the attempt (lost) if it never got a result.
		s.r.Log.Error("result was refused", "step", a.StepID, "err", err)
	}
	s.afterResult(f)
	s.r.Log.Info("step finished", "step", a.StepID, "attempt", a.Attempt, "task", a.TaskID, "outcome", f.res.Outcome)
}

// endSilently ends a step that was stopped, canceled or taken away from this
// worker: nothing is sent. A Codex login that the agent refreshed is saved first
// (the old refresh token is spent), then the folder goes.
func (s *Step) endSilently() {
	s.copyBackCodexAuth()
	s.cleanup(true)
	_ = s.r.State.Forget(s.a.StepID, s.a.Attempt)
}

// copyBackIfContainerEnded saves the refreshed Codex login when the worker is
// shutting down and the step's container has already ended. A container that is
// still running is left alone: the next start picks the step up and saves the
// login when it ends.
func (s *Step) copyBackIfContainerEnded() {
	if s.cred.Kind != config.KindCodexAuth {
		return
	}
	row, ok, _ := s.r.State.Step(s.a.StepID, s.a.Attempt)
	if !ok || row.Container == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if st, err := s.r.Docker.Inspect(ctx, row.Container); err == nil && !st.Running {
		s.copyBackCodexAuth()
	}
}

// scrubCredentials removes the step's copies of credentials from its folder
// (the Codex login, and any env file), keeping the rest for debugging: a failed
// step's folder stays for 24 hours.
func scrubCredentials(dir string) {
	_ = ForceRemoveAll(filepath.Join(dir, "codex-home"))
	_ = os.Remove(filepath.Join(dir, "home", ".codex", "auth.json"))
	for _, d := range []string{dir, filepath.Join(dir, "in")} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if n := e.Name(); !e.IsDir() && (n == ".env" || n == "env" || strings.HasSuffix(n, ".env") || strings.HasPrefix(n, "farm-env-")) {
				_ = os.Remove(filepath.Join(d, n))
			}
		}
	}
}

// outcomeRemovesDir reports whether the folder of a step with this outcome is
// removed (a failed step keeps its folder for debugging).
func outcomeRemovesDir(outcome string) bool {
	switch outcome {
	case protocol.OutcomePassed, protocol.OutcomeQuestion, protocol.OutcomeRejected, protocol.OutcomeReleased:
		return true
	}
	return false
}

// afterResult is called once the server has the result. It marks the step as
// being cleaned up (so a restart finishes the removal and the janitor leaves
// it alone) and starts the cleanup in the background, so main returns at once:
// the step leaves the heartbeat list and its slot is free.
func (s *Step) afterResult(f finish) {
	a := s.a
	removeDir := outcomeRemovesDir(f.res.Outcome) && !f.keepDir
	outcome := f.res.Outcome
	if err := s.r.State.SetCleanup(a.StepID, a.Attempt, outcome, s.r.Now().Unix()); err != nil {
		s.r.Log.Warn("cannot record the cleanup of a step", "step", a.StepID, "err", err)
	}
	s.r.background(func() { s.r.finishCleanup(a.StepID, a.Attempt, s.dir, removeDir, outcome) })
}

// background runs f in a goroutine that Wait waits for.
func (r *Runner) background(f func()) {
	r.bg.Add(1)
	go func() {
		defer r.bg.Done()
		f()
	}()
}

// Wait waits for background cleanups, at most d (a normal shutdown). It
// reports whether they all finished; an interrupted cleanup is finished at the
// next start (ResumeCleanups).
func (r *Runner) Wait(d time.Duration) bool {
	done := make(chan struct{})
	go func() { r.bg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// ResumeCleanups finishes the cleanup of steps whose result was accepted but
// whose removal was interrupted by a restart. It returns at once.
func (r *Runner) ResumeCleanups() {
	rows, err := r.State.Cleaning()
	if err != nil {
		return
	}
	for _, row := range rows {
		row := row
		r.background(func() { r.finishCleanup(row.StepID, row.Attempt, row.Dir, outcomeRemovesDir(row.Outcome), row.Outcome) })
	}
}

// finishCleanup removes what a step left and marks it done.
func (r *Runner) finishCleanup(stepID int64, attempt int, dir string, removeDir bool, outcome string) {
	r.cleanupStep(stepID, attempt, dir, removeDir)
	_ = r.State.Finish(stepID, attempt, outcome, r.Now().Unix())
}

// cleanup removes the container and network and, when removeDir, the folder
// (used where no result is sent).
func (s *Step) cleanup(removeDir bool) {
	s.r.cleanupStep(s.a.StepID, s.a.Attempt, s.dir, removeDir)
}

func (r *Runner) cleanupStep(stepID int64, attempt int, dir string, removeDir bool) {
	timeout := r.CleanupTimeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if row, ok, _ := r.State.Step(stepID, attempt); ok {
		if row.Container != "" {
			_ = r.Docker.Remove(ctx, row.Container)
		}
		if row.Network != "" {
			_ = r.Docker.NetworkRemove(ctx, row.Network)
		}
	}
	// the step container and every service container of the attempt, by label
	if items, err := r.Docker.StepContainers(ctx, r.Paths.Home, stepID, attempt); err == nil {
		for _, it := range items {
			_ = r.Docker.Remove(ctx, it.ID)
		}
	}
	_ = r.Docker.NetworkRemove(ctx, r.names(stepID, attempt))
	if removeDir {
		_ = ForceRemoveAll(dir)
	} else {
		scrubCredentials(dir)
	}
}

// names is the container and network name of a step attempt (the same).
func (r *Runner) names(stepID int64, attempt int) string {
	return fmt.Sprintf("farm-%s-step-%d-%d", homeID(r.Paths.Home), stepID, attempt)
}

func (s *Step) networkName() string   { return s.r.names(s.a.StepID, s.a.Attempt) }
func (s *Step) containerName() string { return s.r.names(s.a.StepID, s.a.Attempt) }

// ForceRemoveAll deletes a folder an agent may have made read-only.
func ForceRemoveAll(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

var errInterrupted = errors.New("interrupted")
