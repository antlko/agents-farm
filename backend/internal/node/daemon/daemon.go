// Package daemon is `farm-node run`: it keeps a heartbeat, claims work when
// slots are free, runs steps through package runner, recovers steps after a
// restart and writes a status snapshot to state.db (spec 7.1, 7.2).
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/node/janitor"
	"agent-farm/internal/node/runner"
	"agent-farm/internal/node/state"
	"agent-farm/internal/node/sysinfo"
	"agent-farm/internal/protocol"
)

// Daemon is the long-running worker.
type Daemon struct {
	Paths   config.Paths
	Cfg     config.Config // read it through config() once Run has started
	Version string
	Client  *client.Client
	Docker  *container.Docker
	Git     *gitx.Git
	State   *state.DB
	Log     *slog.Logger
	Now     func() time.Time
	// Geteuid is os.Geteuid; tests replace it.
	Geteuid func() int

	run *runner.Runner

	mu          sync.Mutex
	steps       map[[2]int64]*runner.Step
	hello       protocol.HelloResponse
	helloOK     bool
	helloSent   string
	problems    []protocol.Problem
	blocking    bool
	slots       int  // in use: farmSlots, otherwise localSlots
	farmSlots   int  // the number the farm sent (0: none yet, or an old farm)
	localSlots  int  // the local rule: the config value, or from Docker's CPUs and memory
	legacy      bool // the farm does not decide slots: send the local number in hello
	dockerInfo  container.Info
	dockerOK    bool
	keyRejected bool
	upgradeMsg  string
	online      bool
	lastOK      time.Time
	latency     time.Duration
	lastErr     string
	pausedDash  bool
	problemSet  map[string]protocol.Problem // for "appeared" and "gone" log lines
	lastClean   time.Time
	idleReason  string
	reservedFor int64
	startedAt   time.Time
	recovered   bool
	// browserReady: set up for the browser and the image exists; sent as the
	// capability "browser" (spec 7.3).
	browserReady bool

	cfgMu sync.RWMutex // guards Cfg once Run has started (instructions change it)

	helloDirty atomic.Bool

	instr instrState
	cache cacheState
}

func (d *Daemon) defaults() {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Geteuid == nil {
		d.Geteuid = os.Geteuid
	}
	if d.Docker == nil {
		d.Docker = &container.Docker{}
	}
	d.steps = map[[2]int64]*runner.Step{}
	d.hello = protocol.HelloResponse{HeartbeatS: protocol.HeartbeatEveryS, ClaimIntervalS: 3, LeaseS: 60, SlotCPUs: 2, SlotMemoryMB: 4096}
}

func (d *Daemon) image() string {
	if d.config().Runner.Image != "" {
		return d.config().Runner.Image
	}
	return container.RunnerTag()
}

// browserImage is the image of steps that need a browser.
func (d *Daemon) browserImage() string { return container.BrowserTag(d.image()) }

// Run runs until ctx ends. Containers of running steps are left running so a
// restart can pick them up.
func (d *Daemon) Run(ctx context.Context) error {
	d.defaults()
	d.startedAt = d.Now()
	if d.Geteuid() == 0 {
		return errors.New("farm-node refuses to run as root. Run it as a normal user")
	}
	d.run = runner.New(runner.Deps{
		Paths: d.Paths, Config: d.config, Client: d.Client, Docker: d.Docker, Git: d.Git,
		State: d.State, Now: d.Now, Image: d.image, BrowserImage: d.browserImage, OpenCodeImage: func() string { return doctor.OpenCodeImage(d.config()) }, Log: d.Log, UID: os.Getuid(), GID: os.Getgid(),
		OnProfileChange: func() { d.helloDirty.Store(true) },
		HeartbeatNow:    func(c context.Context) { d.heartbeatOnce(c) },
	})
	d.Log.Info("farm-node starting", "version", d.Version, "home", d.Paths.Home, "server", d.config().Server)
	d.run.ResumeCleanups() // finish the removal a restart interrupted
	d.refreshProblems(ctx)
	go d.detectVersions(ctx)
	go d.probeLocalLoop(ctx)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); d.heartbeatLoop(ctx) }()
	go func() { defer wg.Done(); d.claimLoop(ctx) }()
	d.localLoop(ctx)
	wg.Wait()
	// Cleanup of finished steps runs in the background; wait for it on a normal
	// shutdown. What does not finish is finished at the next start.
	if !d.run.Wait(45 * time.Second) {
		d.Log.Warn("cleanup of finished steps is still running; it is finished at the next start")
	}
	d.writeSnapshot()
	d.Log.Info("farm-node stopped; running steps keep going and are picked up on the next start")
	return nil
}

// ---- hello and slots -------------------------------------------------------

func (d *Daemon) slotSize() (int, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hello.SlotCPUs, d.hello.SlotMemoryMB
}

// helloRequest is the hello this worker sends: the slot number from its own
// config (0 = auto), or, for a farm that does not decide slots, the local number.
func (d *Daemon) helloRequest() protocol.HelloRequest {
	d.mu.Lock()
	legacy, local := d.legacy, d.localSlots
	cpus, mem := d.dockerInfo.NCPU, d.dockerInfo.MemTotalMB()
	browser := d.browserReady
	d.mu.Unlock()
	slots := int(d.config().Slots)
	if legacy && slots == 0 {
		slots = local
	}
	return doctor.HelloRequest(d.config(), d.Paths, d.State, d.Version, slots, cpus, mem, browser, d.Now())
}

func (d *Daemon) sendHello(ctx context.Context) error {
	d.recomputeSlots(ctx) // fresh Docker numbers for the request
	resp, req, legacy, err := doctor.SendHello(ctx, d.Client, d.helloRequest(), func() int {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.localSlots
	})
	if err != nil {
		return err
	}
	b, _ := json.Marshal(req)
	d.mu.Lock()
	if resp.HeartbeatS < 1 {
		resp.HeartbeatS = protocol.HeartbeatEveryS
	}
	if resp.ClaimIntervalS < 1 {
		resp.ClaimIntervalS = 3
	}
	if legacy && !d.legacy {
		d.Log.Info("the farm is older and does not decide slots; this worker uses its own number", "slots", req.Slots)
	}
	d.legacy = (d.legacy || legacy) && resp.Slots < 1
	d.hello, d.helloOK, d.helloSent = resp, true, string(b)
	d.setFarmSlotsLocked(resp.Slots)
	d.mu.Unlock()
	_ = d.State.Set(state.KeySlotCPUs, fmt.Sprint(resp.SlotCPUs))
	_ = d.State.Set(state.KeySlotMemoryMB, fmt.Sprint(resp.SlotMemoryMB))
	d.recomputeSlots(ctx)
	return nil
}

// setFarmSlotsLocked takes the slot count the farm sent (0 or less: keep the last).
func (d *Daemon) setFarmSlotsLocked(n int) {
	if n > 0 && n != d.farmSlots {
		d.farmSlots = n
		_ = d.State.Set(state.KeyFarmSlots, fmt.Sprint(n))
	}
	d.applySlotsLocked()
}

func (d *Daemon) applySlotsLocked() {
	d.slots = d.localSlots
	if d.farmSlots > 0 {
		d.slots = d.farmSlots
	}
}

// recomputeSlots refreshes what Docker offers and the local slot rule.
func (d *Daemon) recomputeSlots(ctx context.Context) {
	cpus, mem := d.slotSize()
	info, err := d.Docker.Info(ctx)
	n := int(d.config().Slots)
	if n < 1 {
		n = 1
		if err == nil {
			n = doctor.Slots(d.config(), info, cpus, mem)
		}
	}
	d.mu.Lock()
	d.localSlots, d.dockerOK = n, err == nil
	if err == nil {
		d.dockerInfo = info
	}
	d.applySlotsLocked()
	d.mu.Unlock()
}

// ---- problems --------------------------------------------------------------

func (d *Daemon) refreshProblems(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	deps := doctor.Deps{Paths: d.Paths, Cfg: d.config(), SetUp: true, Docker: d.Docker, Git: d.Git, State: d.State, Now: d.Now,
		Version: d.Version, Local: true, Geteuid: d.Geteuid}
	rep := doctor.Run(cctx, deps)
	if low := lowDisk(rep); low {
		// try to clean before reporting ("even after cleanup");
		// at most every 5 minutes, because this check also runs every 5 s while blocked
		d.mu.Lock()
		due := d.Now().Sub(d.lastClean) > 5*time.Minute
		if due {
			d.lastClean = d.Now()
		}
		d.mu.Unlock()
		if due {
			d.cleanNow(cctx)
			rep = doctor.Run(cctx, deps)
		}
	}
	d.recomputeSlots(ctx)
	problems := rep.Problems()
	d.mu.Lock()
	d.logProblemChangesLocked(problems)
	d.problems = problems
	d.blocking = rep.Blocking()
	if rep.BrowserChecked { // a Docker hiccup does not take the capability away
		d.browserReady = rep.BrowserReady
	}
	d.mu.Unlock()
}

// logProblemChangesLocked writes one log line when a problem appears and one
// when it goes away.
func (d *Daemon) logProblemChangesLocked(now []protocol.Problem) {
	next := make(map[string]protocol.Problem, len(now))
	for _, p := range now {
		next[p.Code] = p
		if _, had := d.problemSet[p.Code]; !had {
			d.Log.Warn("problem found: "+p.Message, "code", p.Code, "blocking", p.Blocking, "fix", p.Fix)
		}
	}
	for code, p := range d.problemSet {
		if _, still := next[code]; !still {
			d.Log.Info("problem gone: "+p.Message, "code", code)
		}
	}
	d.problemSet = next
}

func lowDisk(r doctor.Report) bool {
	for _, c := range r.Checks {
		if c.Code == protocol.ProblemLowDisk && c.Level == doctor.Error {
			return true
		}
	}
	return false
}

func (d *Daemon) cleanNow(ctx context.Context) {
	jd := janitor.Deps{Paths: d.Paths, Cfg: d.config(), State: d.State, Docker: d.Docker, Now: d.Now(), Image: d.image()}
	if d.config().Runner.Browser {
		jd.BrowserImage = d.browserImage()
	}
	if doctor.UsesOpenCode(d.config()) {
		jd.OpenCodeImage = doctor.OpenCodeImage(d.config())
	}
	items, err := janitor.Plan(ctx, jd, janitor.Options{})
	if err != nil {
		return
	}
	if freed, _ := janitor.Apply(ctx, jd, items); freed > 0 {
		d.Log.Info("cleaned old files", "freed_mb", freed>>20, "items", len(items))
		d.cacheScan(ctx)
	}
}

// detectVersions asks the runner image for the agent versions, once.
func (d *Daemon) detectVersions(ctx context.Context) {
	if _, err := d.Docker.Info(ctx); err != nil {
		return
	}
	if ok, err := d.Docker.ImageExists(ctx, d.image()); err != nil || !ok {
		return
	}
	seen := map[string]bool{}
	for _, p := range d.config().Profiles {
		h := harness.For(p.Harness)
		if h == nil || h.VersionCommand() == nil || seen[p.Harness] {
			continue
		}
		image := d.image()
		if p.Harness == protocol.HarnessOpenCode { // lives in its own image layer
			image = doctor.OpenCodeImage(d.config())
			if ok, err := d.Docker.ImageExists(ctx, image); err != nil || !ok {
				continue
			}
		}
		seen[p.Harness] = true
		vc := h.VersionCommand()
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		code, out, err := d.Docker.RunOnce(cctx, container.RunSpec{Image: image, Entrypoint: vc[0], Args: vc[1:],
			Labels: map[string]string{protocol.LabelHome: d.Paths.Home}, NoNewPrivs: true, DropAllCaps: true, Network: "none"})
		cancel()
		if err == nil && code == 0 {
			if line := firstLine(out); line != "" {
				_ = d.State.SetVersion(p.Harness, line)
				d.helloDirty.Store(true)
			}
		}
	}
}

func firstLine(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			s = s[:i]
			break
		}
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

// ---- loops -----------------------------------------------------------------

func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (d *Daemon) pausedMachine() bool { return d.State.PausedByMachine() }

func (d *Daemon) heartbeatLoop(ctx context.Context) {
	for {
		delay := d.heartbeatOnce(ctx)
		if !wait(ctx, delay) {
			return
		}
	}
}

// heartbeatOnce does one hello-if-needed plus heartbeat and returns the
// delay before the next one.
func (d *Daemon) heartbeatOnce(ctx context.Context) time.Duration {
	d.mu.Lock()
	needHello := !d.helloOK
	d.mu.Unlock()

	start := d.Now()
	if !needHello && d.helloDirty.Swap(false) {
		needHello = true
	}
	var err error
	if needHello {
		err = d.sendHello(ctx)
	}
	var resp protocol.HeartbeatResponse
	var sentResults []protocol.InstructionResult
	if err == nil {
		req := d.heartbeatRequest()
		req.Cache = d.cacheForHeartbeat(ctx)
		sentResults = req.InstructionResults
		resp, err = d.Client.Heartbeat(ctx, req)
		if err != nil {
			d.cacheUnsent(req.Cache)
		}
	}
	d.mu.Lock()
	hb := time.Duration(d.hello.HeartbeatS) * time.Second // the server may have just changed it
	d.mu.Unlock()
	if ctx.Err() != nil {
		return hb
	}
	if err != nil {
		return d.heartbeatFailed(err, hb)
	}
	d.mu.Lock()
	d.online, d.lastOK, d.latency, d.lastErr = true, d.Now(), d.Now().Sub(start), ""
	d.keyRejected, d.upgradeMsg = false, ""
	d.pausedDash = resp.Paused
	d.setFarmSlotsLocked(resp.Slots)
	steps := make(map[[2]int64]*runner.Step, len(d.steps))
	for k, v := range d.steps {
		steps[k] = v
	}
	d.mu.Unlock()
	d.ackResults(sentResults)
	d.takeInstructions(ctx, resp.Instructions)
	d.cacheTake(ctx, resp.CacheClears)
	for _, st := range resp.Stop {
		if s := steps[[2]int64{st.StepID, int64(st.Attempt)}]; s != nil {
			d.Log.Info("server asked to stop a step", "step", st.StepID, "reason", st.Reason)
			s.Stop(st.Reason)
		}
	}
	return hb
}

func (d *Daemon) heartbeatFailed(err error, hb time.Duration) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.online = false
	switch {
	case client.IsUnauthorized(err):
		// A new `farm-node setup` may have written a new key: pick it up.
		if k, kerr := config.LoadKey(d.Paths); kerr == nil && k != "" && k != d.Client.Key {
			d.Client.Key = k
			d.helloOK = false
			d.Log.Info("node.key changed on disk, retrying with the new key")
			return time.Second
		}
		if !d.keyRejected {
			d.Log.Error("the server rejected this worker's key")
		}
		d.keyRejected = true
		d.lastErr = "The server rejected this worker's key."
		return 30 * time.Second
	case client.IsUpgradeRequired(err):
		var ae *client.APIError
		d.upgradeMsg = "The server needs a newer farm-node."
		if errors.As(err, &ae) && ae.Message != "" {
			d.upgradeMsg = ae.Message
		}
		d.lastErr = d.upgradeMsg
		return 60 * time.Second
	}
	d.lastErr = err.Error()
	d.Log.Warn("heartbeat failed", "err", err)
	return hb
}

func (d *Daemon) heartbeatRequest() protocol.HeartbeatRequest {
	mem := sysinfo.Memory()
	d.mu.Lock()
	steps := make([]protocol.RunningStep, 0, len(d.steps))
	for _, s := range d.steps {
		steps = append(steps, s.Info())
	}
	problems := append([]protocol.Problem{}, d.problems...)
	d.mu.Unlock()
	state := protocol.StateReady
	if d.pausedMachine() {
		state = protocol.StatePaused
	}
	return protocol.HeartbeatRequest{State: state, UptimeS: int(d.Now().Sub(d.startedAt) / time.Second), RAMFreeMB: mem.FreeMB,
		DiskFreeMB: sysinfo.DiskFreeMB(d.Paths.Home), Steps: steps, Problems: problems, InstructionResults: d.resultsToSend()}
}

func (d *Daemon) canClaim() (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case !d.helloOK:
		return false, "not connected yet"
	case d.keyRejected:
		return false, "key rejected"
	case d.upgradeMsg != "":
		return false, "upgrade required"
	case d.blocking:
		return false, "needs attention"
	case d.pausedDash:
		return false, "paused from the dashboard"
	case !d.recovered:
		return false, "recovering steps"
	}
	return true, ""
}

func (d *Daemon) claimLoop(ctx context.Context) {
	for {
		d.mu.Lock()
		iv := time.Duration(d.hello.ClaimIntervalS) * time.Second
		d.mu.Unlock()
		if !wait(ctx, iv) {
			return
		}
		if d.pausedMachine() {
			d.setIdle(protocol.IdlePaused, 0)
			continue
		}
		if ok, _ := d.canClaim(); !ok {
			continue
		}
		d.mu.Lock()
		free := d.slots - d.usedSlotsLocked()
		d.mu.Unlock()
		if free <= 0 {
			continue
		}
		resp, err := d.Client.Claim(ctx)
		if err != nil {
			if ctx.Err() == nil {
				d.Log.Warn("claim failed", "err", err)
			}
			continue
		}
		if resp.Assignment == nil {
			idle, res := "", int64(0)
			if resp.IdleReason != nil {
				idle = *resp.IdleReason
			}
			if resp.ReservedFor != nil {
				res = *resp.ReservedFor
			}
			d.setIdle(idle, res)
			continue
		}
		d.setIdle("", 0)
		d.startAssignment(ctx, *resp.Assignment)
	}
}

func (d *Daemon) usedSlotsLocked() int {
	n := 0
	for _, s := range d.steps {
		n += s.Assignment().Slots
	}
	return n
}

func (d *Daemon) setIdle(r string, reserved int64) {
	d.mu.Lock()
	d.idleReason, d.reservedFor = r, reserved
	d.mu.Unlock()
}

func (d *Daemon) startAssignment(ctx context.Context, a protocol.Assignment) {
	d.Log.Info("claimed a step", "step", a.StepID, "attempt", a.Attempt, "task", a.TaskID, "type", a.Step.Type)
	s := d.run.Start(ctx, a)
	d.mu.Lock()
	d.steps[[2]int64{a.StepID, int64(a.Attempt)}] = s
	d.mu.Unlock()
}

func (d *Daemon) localLoop(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var n int
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n++
		d.recover(ctx)
		d.handleStops()
		d.reap()
		if n%2 == 0 {
			d.writeSnapshot()
		}
		every := 30
		d.mu.Lock()
		if d.blocking {
			every = 5 // a problem that blocks the worker: notice the fix quickly
		}
		d.mu.Unlock()
		if n%every == 0 {
			d.refreshProblems(ctx)
		}
		if n%10 == 0 { // picks up `farm-node login` and limit resets quickly
			d.checkHelloChanged(ctx)
		}
		if n%600 == 0 {
			d.cleanNow(ctx)
		}
	}
}

// recover resumes steps recorded in state.db (once Docker answers).
func (d *Daemon) recover(ctx context.Context) {
	d.mu.Lock()
	done := d.recovered
	d.mu.Unlock()
	if done {
		return
	}
	rows, err := d.State.Running()
	if err != nil {
		return
	}
	if len(rows) > 0 {
		if _, err := d.Docker.Info(ctx); err != nil {
			return // Docker is not up yet; try again next second
		}
	}
	for _, r := range rows {
		s, err := d.run.Resume(ctx, r)
		if err != nil {
			d.Log.Error("cannot resume a step", "step", r.StepID, "err", err)
			continue
		}
		d.Log.Info("resuming a step after restart", "step", r.StepID, "attempt", r.Attempt)
		d.mu.Lock()
		d.steps[[2]int64{r.StepID, int64(r.Attempt)}] = s
		d.mu.Unlock()
	}
	d.mu.Lock()
	d.recovered = true
	d.mu.Unlock()
}

func (d *Daemon) handleStops() {
	stops, err := d.State.Stops()
	if err != nil {
		return
	}
	for _, st := range stops {
		d.mu.Lock()
		s := d.steps[[2]int64{st.StepID, int64(st.Attempt)}]
		d.mu.Unlock()
		if s != nil {
			s.Stop(runner.StopLocal)
		}
		_ = d.State.ClearStop(st.StepID, st.Attempt)
	}
}

func (d *Daemon) reap() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, s := range d.steps {
		select {
		case <-s.Done():
			delete(d.steps, k)
			d.cacheStepEnded()
		default:
		}
	}
}

func (d *Daemon) checkHelloChanged(ctx context.Context) {
	d.mu.Lock()
	ok := d.helloOK
	sent := d.helloSent
	d.mu.Unlock()
	if !ok {
		return
	}
	b, _ := json.Marshal(d.helloRequest())
	if string(b) != sent {
		d.helloDirty.Store(true)
	}
}

// ---- snapshot --------------------------------------------------------------

func (d *Daemon) writeSnapshot() {
	mem := sysinfo.Memory()
	d.mu.Lock()
	running := make([]state.RunningInfo, 0, len(d.steps))
	used := 0
	for _, s := range d.steps {
		a, in := s.Assignment(), s.Info()
		used += a.Slots
		running = append(running, state.RunningInfo{TaskID: a.TaskID, StepID: a.StepID, Title: a.TaskTitle, StepName: a.Step.Name,
			Profile: a.Profile, Phase: in.Phase, Slots: a.Slots, RunningS: in.RunningS, IdleS: in.IdleS})
	}
	snap := state.Snapshot{
		UpdatedUnix: d.Now().Unix(), StartedUnix: d.startedAt.Unix(), PID: os.Getpid(), Version: d.Version,
		Name: d.config().Name, Server: d.config().Server, Online: d.online, LastError: d.lastErr, KeyRejected: d.keyRejected,
		UpgradeRequired: d.upgradeMsg, SlotsTotal: d.slots, SlotsUsed: used, RAMTotalMB: mem.TotalMB, RAMFreeMB: mem.FreeMB,
		PausedDashboard: d.pausedDash, IdleReason: d.idleReason, ReservedFor: d.reservedFor,
		Problems: append([]protocol.Problem{}, d.problems...), Running: running, LatencyMS: int(d.latency / time.Millisecond),
	}
	if !d.lastOK.IsZero() {
		snap.LastOKUnix = d.lastOK.Unix()
	}
	keyRej := d.keyRejected
	d.mu.Unlock()
	if keyRej {
		snap.Problems = append(snap.Problems, protocol.Problem{Code: protocol.ProblemKeyRejected,
			Message: protocol.ProblemCatalog[protocol.ProblemKeyRejected].Message, Fix: protocol.ProblemCatalog[protocol.ProblemKeyRejected].Fix, Blocking: true})
	}
	snap.PausedMachine = d.pausedMachine()
	snap.DiskFreeMB = sysinfo.DiskFreeMB(d.Paths.Home)
	snap.FarmDiskMB = int(sysinfo.DirBytes(d.Paths.WorkDir()) >> 20)
	snap.Profiles = doctor.Profiles(d.config(), d.Paths, d.State, d.Now())
	_ = d.State.SaveSnapshot(snap)
}

// LocalProbeEvery is how often the model servers of local profiles are asked.
const LocalProbeEvery = 2 * time.Minute

// probeLocalLoop asks the model server of every local profile from a container at
// start and about every two minutes. It runs on its own, so a sleeping PC never
// holds up a heartbeat or a step.
func (d *Daemon) probeLocalLoop(ctx context.Context) {
	for {
		local := false // a local profile may be added later (by the farm)
		for _, p := range d.config().Profiles {
			local = local || (p.Local() && p.Model != "")
		}
		if local {
			d.probeLocalOnce(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(LocalProbeEvery):
		}
	}
}

func (d *Daemon) probeLocalOnce(ctx context.Context) {
	if _, err := d.Docker.Info(ctx); err != nil {
		return
	}
	for name, p := range d.config().Profiles {
		if !p.Local() || p.Model == "" || ctx.Err() != nil {
			continue
		}
		key, _, _ := config.LoadCredential(d.Paths, name)
		pr := doctor.ProbeEndpoint(ctx, d.Docker, d.image(), p, key.Value, "")
		if ctx.Err() != nil {
			return
		}
		if !pr.Ran { // Docker could not run the probe: that says nothing about the server
			continue
		}
		changed := false
		if was := d.State.Unreachable(name); was != pr.Down() {
			_ = d.State.SetUnreachable(name, pr.Down())
			changed = true
		}
		// the model is missing only when the server answered with a list that lacks it
		if missing := pr.Missing(p); d.State.ModelMissing(name) != missing {
			_ = d.State.SetModelMissing(name, missing)
			changed = true
		}
		if pr.Reached {
			switch {
			case pr.Status == 401 && !d.State.SignInRequired(name):
				_ = d.State.SetSignInRequired(name, true)
				changed = true
			case pr.Status > 0 && pr.Status < 400 && d.State.SignInRequired(name):
				_ = d.State.SetSignInRequired(name, false)
				changed = true
			}
		}
		if changed {
			d.helloDirty.Store(true)
		}
	}
}
