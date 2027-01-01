package runner

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/compose"
	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/node/masker"
	"agent-farm/internal/protocol"
)

// savePrelude writes what the log holds now to prelude.log: the part of the log
// that is not the container's output, which a restart replays in front of it.
func (s *Step) savePrelude() error {
	prelude, err := s.log.Snapshot()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, "prelude.log"), prelude, 0o600)
}

func isStale(err error) bool { return client.IsStale(err) }

// execute runs the step to a decision.
func (s *Step) execute(ctx context.Context) finish {
	if s.resumed {
		return s.executeResumed(ctx)
	}
	if s.a.Step.Type == "pull_request" {
		return s.executePR(ctx)
	}
	if f, ok := s.prepare(ctx); !ok {
		return *f
	}
	if err := s.savePrelude(); err != nil {
		return s.fail(protocol.ReasonSetupFailed, "Cannot save the step log: "+err.Error())
	}
	id, f := s.launch(ctx)
	if f != nil {
		return *f
	}
	return s.watchAndClassify(ctx, id)
}

// executeResumed picks a step up after a worker restart (spec 7.2).
func (s *Step) executeResumed(ctx context.Context) finish {
	a := s.a
	if s.row.Container == "" {
		// Died while preparing: nothing is running. Give the step back.
		return s.release(protocol.ReasonDraining, "The worker restarted while it was preparing this step. It will be tried again.")
	}
	id := s.row.Container
	if _, err := s.r.Docker.Inspect(ctx, id); err != nil {
		if ctx.Err() != nil {
			return finish{interrupted: true}
		}
		if container.IsNoSuchObject(err) {
			found, ok, ferr := s.r.Docker.FindContainer(ctx, s.r.Paths.Home, a.StepID, a.Attempt)
			if ferr == nil && ok {
				id = found
			} else if ferr == nil {
				return s.fail(protocol.ReasonContainerGone, "The container of this step is gone (it was removed while the worker was down).")
			}
		}
	}
	if runsAgent(a) {
		if f, ok := s.loadHarness(); !ok {
			return *f
		}
	}
	if s.h == nil && runsAgent(a) {
		return s.fail(protocol.ReasonHarnessFailed, "Unknown agent profile after restart.")
	}
	// Nothing of the container's output may be replayed, uploaded or reported
	// before every secret value is known to the masker.
	s.updateMasker() // at least the local agent credential
	if f := s.fetchSecretsResumed(ctx); f != nil {
		return *f
	}
	if f := s.secretsFromContainer(ctx, id); f != nil {
		return *f
	}
	return s.watchAndClassify(ctx, id)
}

// fetchSecretsResumed loads the masking values of a resumed step. The step may
// be `lost` on the server (the worker was away longer than the lease), and the
// server then refuses the secrets call: a heartbeat that lists the step revives
// it, then the call is retried. If the values cannot be had, the step ends
// without any container output being uploaded.
func (s *Step) fetchSecretsResumed(ctx context.Context) *finish {
	var err error
	for try := 0; try < reviveTries; try++ {
		if err = s.fetchSecrets(ctx); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return &finish{interrupted: true}
		}
		if s.stopped() != "" {
			return &finish{silent: true}
		}
		s.r.Log.Warn("secrets for masking were not fetched after restart", "err", err, "try", try+1)
		if s.r.HeartbeatNow != nil {
			s.r.HeartbeatNow(ctx)
		}
		d := s.r.ReviveDelay
		if d <= 0 {
			d = time.Second
		}
		sleepCtx(ctx, d)
	}
	if isStale(err) {
		return &finish{silent: true} // the server no longer holds this attempt
	}
	f := s.fail(protocol.ReasonSetupFailed, "The worker restarted and could not get the secret values from the server, so the output of this step was not uploaded.")
	return &f
}

const reviveTries = 6

// secretsFromContainer replaces the masking values by the ones the container
// was started with. A secret may have been changed or deleted on the server
// since then, but the container still holds and prints the old value. The same
// holds for the agent's key: it may have been replaced on the worker since the
// container started, so the values of the harness's credential variables are
// read from the container too, also when the step has no secrets (spec 7.5).
// They are added to the masker and never replace s.cred. The log is also masked
// exactly as before the restart, so its offsets stay the same. Without these
// values no container output is uploaded.
func (s *Step) secretsFromContainer(ctx context.Context, id string) *finish {
	var credNames []string
	if s.h != nil {
		credNames = s.h.SecretEnv()
	}
	if len(s.a.Secrets) == 0 && len(s.a.ServiceSecrets) == 0 && len(credNames) == 0 && len(s.a.Services) == 0 {
		return nil
	}
	for {
		env, err := s.r.Docker.Env(ctx, id)
		var svcVals map[string]string
		if err == nil && len(s.a.ServiceSecrets) > 0 {
			svcVals, err = s.serviceSecretsFromContainers(ctx)
		}
		if err == nil {
			for n, v := range svcVals { // the values the service containers were started with
				s.serviceVals[n] = v
			}
			if len(s.a.Services) > 0 { // the password of the services: it is only hidden
				s.farmPassword = env[protocol.EnvFarmPassword]
			}
			for _, n := range s.a.Secrets {
				if v, ok := env[n]; ok {
					s.secretVals[n] = v
				}
			}
			var left []string
			for _, n := range credNames {
				if v := env[n]; v != "" {
					left = append(left, v)
				}
			}
			s.tokMu.Lock()
			s.leftover = left
			s.tokMu.Unlock()
			s.updateMasker()
			return nil
		}
		if ctx.Err() != nil {
			return &finish{interrupted: true}
		}
		if s.stopped() != "" {
			return &finish{silent: true}
		}
		if container.IsNoSuchObject(err) {
			f := s.fail(protocol.ReasonContainerGone, "The container of this step disappeared.")
			return &f
		}
		if errors.Is(err, container.ErrUnreadable) {
			f := s.fail(protocol.ReasonSetupFailed, "The worker restarted and could not read the secret values of the running container, so the output of this step was not uploaded.")
			return &f
		}
		sleepCtx(ctx, 2*time.Second) // Docker does not answer: it may still be starting
	}
}

// maxLine is how much of one output line is kept.
const maxLine = 1 << 20

func (s *Step) limits() (int, int) {
	cpus, mem := s.a.Limits.CPUs, s.a.Limits.MemoryMB
	if cpus < 1 {
		cpus = 2
	}
	if mem < 256 {
		mem = 4096
	}
	return cpus, mem
}

// memoryText is the memory limit of the step for a person: "4 GB" or "9.4 GB".
func (s *Step) memoryText() string {
	_, mb := s.limits()
	return strings.TrimSuffix(strconv.FormatFloat(float64(mb)/1024, 'f', 1, 64), ".0") + " GB"
}

func (s *Step) user() string { return strconv.Itoa(s.r.UID) + ":" + strconv.Itoa(s.r.GID) }

func (s *Step) labels() map[string]string {
	return map[string]string{
		protocol.LabelHome:    s.r.Paths.Home,
		protocol.LabelStep:    strconv.FormatInt(s.a.StepID, 10),
		protocol.LabelAttempt: strconv.Itoa(s.a.Attempt),
	}
}

// buildSpec is the container of an agent, reviewer or check step (spec 7.2,
// 7.5): only /workspace, /farm/in, /farm/out and /farm/home are mounted (never
// docker.sock, the home directory, node.key or credentials/); harness
// credentials go to agent and reviewer containers only; project secrets only
// to steps that name them.
func (s *Step) buildSpec(netName string) (container.RunSpec, error) {
	a := s.a
	cpus, mem := s.limits()
	env := map[string]string{
		"HOME": protocol.ContainerHome, "FARM_TASK_ID": strconv.FormatInt(a.TaskID, 10), "FARM_STEP_KEY": a.Step.Key,
		"FARM_STEP_TYPE": a.Step.Type, "FARM_ATTEMPT": strconv.Itoa(a.Attempt),
	}
	// Order: the base, the plain values of services, what the started services give
	// the step, the password of this attempt, the secrets, and last the harness's
	// credential (below). checkSecretNames has refused a name from two sources.
	for k, v := range a.Env {
		env[k] = v
	}
	if len(a.Services) > 0 {
		secrets := s.expandSecrets()
		for _, sv := range a.Services {
			for k, v := range sv.FarmEnv {
				env[k] = compose.ExpandWith(v, s.farmPassword, secrets)
			}
		}
		env[protocol.EnvFarmPassword] = s.farmPassword
	}
	for k, v := range s.secretVals {
		env[k] = v // only the secrets this step names
	}
	mounts := []container.Mount{
		{Host: filepath.Join(s.dir, "repo"), Container: protocol.ContainerWorkspace, ReadOnly: readOnlyWorkspace(a)},
		{Host: filepath.Join(s.dir, "in"), Container: protocol.ContainerIn, ReadOnly: true},
		{Host: filepath.Join(s.dir, "out"), Container: protocol.ContainerOut},
		{Host: filepath.Join(s.dir, "home"), Container: protocol.ContainerHome},
	}
	args := []string{"/farm/in/run.sh"}
	var addHosts []string
	if runsAgent(a) { // harness credentials never go to script-only checks (spec 7.5 rule 5)
		credEnv := s.h.Env(s.cred)
		if s.profile.Local() {
			credEnv = harness.LocalEnv(s.profile, s.cred.Value)
			addHosts = harness.LocalAddHosts(s.profile)
		}
		for k, v := range credEnv {
			env[k] = v
		}
		for k, v := range s.h.StepEnv(a) {
			env[k] = v
		}
		args = append(args, s.h.Command(a, s.profile)...)
		if s.profile.Harness == protocol.HarnessScript {
			mounts = append(mounts, container.Mount{Host: s.profile.Path, Container: protocol.ContainerHarness, ReadOnly: true})
		}
		if s.cred.Kind == config.KindCodexAuth {
			if err := s.prepareCodexHome(); err != nil {
				return container.RunSpec{}, fmt.Errorf("Cannot prepare the Codex login: %w", err)
			}
			mounts = append(mounts, container.Mount{Host: filepath.Join(s.dir, "codex-home"), Container: harness.CodexHomeMount})
		}
	}
	addHosts = s.withHostGateway(addHosts, env)
	return container.RunSpec{
		Name: s.containerName(), Image: s.image(), Network: netName, Labels: s.labels(), User: s.user(),
		CPUs: cpus, MemoryMB: mem, PidsLimit: 1024, Mounts: mounts, Env: env, Workdir: protocol.ContainerWorkspace,
		Entrypoint: "sh", Args: args, NoNewPrivs: true, DropAllCaps: true, AddHosts: addHosts,
	}, nil
}

// checkImage fails a step that needs the browser image when this worker does
// not have it (it was removed after the worker said it had one). The server
// would not have given the step to a worker without the capability.
func (s *Step) checkImage(ctx context.Context) *finish {
	oc := s.profile.Harness == protocol.HarnessOpenCode && runsAgent(s.a)
	if !usesBrowser(s.a) && !oc {
		return nil
	}
	img := s.image()
	ok, err := s.r.Docker.ImageExists(ctx, img)
	if err != nil {
		if ctx.Err() != nil {
			return &finish{interrupted: true}
		}
		return nil // Docker will say what is wrong when the container starts
	}
	if ok {
		return nil
	}
	if oc {
		f := s.fail(protocol.ReasonSetupFailed, "This worker has no OpenCode image ("+img+"). Run on the worker: farm-node setup")
		return &f
	}
	f := s.fail(protocol.ReasonSetupFailed, "This worker has no browser image ("+img+"). Run on the worker: farm-node setup --browser")
	return &f
}

// launch starts the step container (step 2).
func (s *Step) launch(ctx context.Context) (string, *finish) {
	a := s.a
	s.setPhase(map[bool]string{true: protocol.PhaseAgent, false: protocol.PhaseCheck}[runsAgent(a)])
	if f := s.checkImage(ctx); f != nil {
		return "", f
	}
	netName := s.networkName()
	// recorded before it exists: a crash between the two leaves a name that the
	// cleanup and the janitor know, never a network that nobody does
	_ = s.r.State.SetNetwork(a.StepID, a.Attempt, netName)
	if err := s.r.Docker.NetworkCreate(ctx, netName, s.labels()); err != nil {
		f := s.fail(protocol.ReasonSetupFailed, s.log.Mask("Docker could not create the step network: "+err.Error()))
		return "", &f
	}
	if f := s.startServices(ctx, netName); f != nil {
		return "", f
	}
	if len(a.Services) > 0 {
		// The log of the services was written after execute saved the prelude. The
		// log is rewound to the prelude when the container's output is read, so the
		// prelude must hold those lines too.
		if err := s.savePrelude(); err != nil {
			s.abortLaunch(netName)
			f := s.fail(protocol.ReasonSetupFailed, "Cannot save the step log: "+err.Error())
			return "", &f
		}
	}
	spec, err := s.buildSpec(netName)
	if err != nil {
		s.abortLaunch(netName)
		f := s.fail(protocol.ReasonSetupFailed, err.Error())
		return "", &f
	}
	id, err := s.r.Docker.Start(ctx, spec)
	if err != nil {
		if ctx.Err() != nil {
			return "", &finish{interrupted: true}
		}
		s.abortLaunch(netName)
		f := s.fail(protocol.ReasonHarnessFailed, s.log.Mask("Docker could not start the step: "+err.Error()+". Check that the runner image exists (farm-node doctor)."))
		return "", &f
	}
	_ = s.r.State.SetContainer(a.StepID, a.Attempt, id, netName, s.r.Now().Unix())
	s.row.RunStartedUnix = s.r.Now().Unix()
	s.row.Container = id
	return id, nil
}

// watchAndClassify streams the log until the container stops, then decides.
func (s *Step) watchAndClassify(ctx context.Context, id string) finish {
	a := s.a
	if s.row.RunStartedUnix == 0 {
		if row, ok, _ := s.r.State.Step(a.StepID, a.Attempt); ok {
			s.row = row
		}
	}
	runStart := time.Unix(s.row.RunStartedUnix, 0)
	if s.row.RunStartedUnix == 0 {
		runStart = s.r.Now()
	}
	if s.phase.Load().(string) == protocol.PhasePrepare || s.phase.Load().(string) == "" {
		s.setPhase(map[bool]string{true: protocol.PhaseAgent, false: protocol.PhaseCheck}[runsAgent(a)])
	}
	prelude, _ := os.ReadFile(filepath.Join(s.dir, "prelude.log"))

	wctx, wcancel := context.WithCancel(ctx)
	defer wcancel()
	if a.TimeoutS > 0 {
		remaining := time.Until(runStart.Add(time.Duration(a.TimeoutS) * time.Second))
		timer := time.AfterFunc(remaining, func() {
			kctx, c := context.WithTimeout(context.Background(), 30*time.Second)
			defer c()
			if st, err := s.r.Docker.Inspect(kctx, id); err == nil && !st.Running {
				return // it had already ended
			}
			s.timedOut.Store(true)
			_ = s.r.Docker.Kill(kctx, id)
		})
		defer timer.Stop()
	}
	go func() { // stop requests
		select {
		case <-s.stopCh:
			kctx, c := context.WithTimeout(context.Background(), 30*time.Second)
			defer c()
			_ = s.r.Docker.Kill(kctx, id)
		case <-wctx.Done():
		}
	}()
	go s.watchCodexTokens(wctx)
	go func() { // peak memory
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-wctx.Done():
				return
			case <-t.C:
				if mb := int64(s.r.Docker.MemoryMB(wctx, id)); mb > s.peakMB.Load() {
					s.peakMB.Store(mb)
				}
			}
		}
	}()

	var col *collector
	var st container.State
	for {
		if ctx.Err() != nil {
			return finish{interrupted: true}
		}
		if err := s.log.Reset(prelude); err != nil {
			return s.fail(protocol.ReasonSetupFailed, "Cannot rewrite the step log: "+err.Error())
		}
		col = newCollector()
		ls, err := s.r.Docker.Logs(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return finish{interrupted: true}
			}
			sleepCtx(ctx, 2*time.Second)
			continue
		}
		br := bufio.NewReaderSize(ls.R, 64<<10)
		// Layer 1: the raw stream is masked before it is split into lines and
		// before a long line is cut, so a value that spans lines (a key) is
		// hidden. Every line goes through it, in order. In an agent log it
		// knows only the values that span lines: a short one such as "user"
		// would break the JSON of an event. Layer 2: the decoded text of an
		// event is masked before it is cut (harness.RenderMasked).
		// Layer 3: the sink's own masker.
		agent, secrets := runsAgent(a), s.log.Secrets()
		lw := &lineWriter{max: maxLine, fn: func(raw []byte, cut bool) {
			if !agent {
				s.log.Output(string(raw))
				return
			}
			if cut { // layer 2 cannot see a value the cut left half of
				raw = masker.DropPartial(raw, secrets)
			}
			col.Add(raw)
			if r := harness.RenderMasked(s.h, raw, s.log.Mask); r != "" {
				s.log.Raw(r)
			}
		}}
		pm := masker.New(lw, secrets)
		if agent {
			pm = masker.NewMultiline(lw, secrets)
		}
		copyLines(pm, br, func() { s.lastOut.Store(s.r.Now().UnixNano()) })
		_ = pm.Flush()
		lw.flush()
		_ = ls.Close()
		_ = ls.Wait()
		if ctx.Err() != nil {
			return finish{interrupted: true}
		}
		st, err = s.r.Docker.Inspect(ctx, id)
		if err != nil {
			if container.IsNoSuchObject(err) {
				return s.fail(protocol.ReasonContainerGone, "The container of this step disappeared.")
			}
			sleepCtx(ctx, 2*time.Second)
			continue
		}
		if !st.Running {
			break
		}
		sleepCtx(ctx, time.Second) // the log stream ended early; replay it
	}

	s.log.Line(fmt.Sprintf("[farm] The container exited with code %d.", st.ExitCode))
	// before any early return: a stopped or timed out run has spent the limit too
	s.limitLines = col.LimitLines()
	s.recordLimits()
	if reason := s.stopped(); reason != "" {
		if reason == StopLocal {
			s.log.Line("[farm] Stopped on this worker with: farm-node stop")
			f := s.fail(protocol.ReasonStoppedOnWorker, "The step was stopped on the worker with farm-node stop.")
			s.carryOnError(ctx, &f)
			return f
		}
		if reason == StopCanceled {
			s.keepCanceledWork(ctx)
		}
		return finish{silent: true}
	}
	return s.classify(ctx, st, col.Lines())
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// classify turns the end of the container into a result (spec 6.6, 7.3).
func (s *Step) classify(ctx context.Context, st container.State, tail [][]byte) finish {
	a := s.a
	exit := st.ExitCode
	// Codex may have refreshed its tokens: hide the new ones in every text below.
	if s.refreshCodexTokens() {
		s.updateMasker()
	}
	timedOut := s.timedOut.Load()
	if !timedOut && exit == 137 && a.TimeoutS > 0 && s.row.RunStartedUnix > 0 &&
		s.r.Now().Unix()-s.row.RunStartedUnix >= int64(a.TimeoutS) {
		timedOut = true
	}
	if st.OOMKilled && exit == 0 {
		// Docker sets the flag when any process of the container was killed, for example a
		// test or a browser tab. The step itself went on and ended well, so its result counts.
		s.log.Line("[farm] A program in this step was stopped because the step reached its memory limit of " + s.memoryText() + ". The step went on.")
	}
	res := protocol.ResultRequest{ExitCode: intp(exit)}
	switch {
	case timedOut:
		s.log.Line("[farm] The step ran over its time limit and was stopped.")
		f := s.fail(protocol.ReasonTimeout, fmt.Sprintf("The step ran over its time limit of %d minutes and was stopped.", (a.TimeoutS+59)/60))
		f.res.ExitCode = intp(exit)
		s.carryOnError(ctx, &f)
		return f
	case st.OOMKilled && exit != 0:
		limit := s.memoryText()
		s.log.Line("[farm] The step ran out of memory. Its limit is " + limit + ".")
		f := s.fail(protocol.ReasonOutOfMemory, "It reached its limit of "+limit+".")
		f.res.ExitCode = intp(exit)
		s.carryOnError(ctx, &f)
		return f
	case exit == setupFailedExit:
		f := s.fail(protocol.ReasonSetupFailed, "The project's setup script failed. See the log for its output.")
		f.res.ExitCode = intp(exit)
		return f
	}

	switch a.Step.Type {
	case "check":
		if runsAgent(a) { // a tester: classified like a reviewer (spec 7.2)
			if exit == scriptFailedExit {
				return s.classifyScriptFailed()
			}
			return s.classifyAgent(ctx, exit, tail, res)
		}
		if exit == 0 {
			res.Outcome = protocol.OutcomePassed
			return finish{res: res}
		}
		res.Outcome = protocol.OutcomeRejected
		res.Message = str(fmt.Sprintf("The check exited with code %d.", exit))
		return finish{res: res}
	default:
		return s.classifyAgent(ctx, exit, tail, res)
	}
}

// classifyAgent decides the result of a plan, agent or reviewer step and adds
// the model the agent says it used.
func (s *Step) classifyAgent(ctx context.Context, exit int, tail [][]byte, res protocol.ResultRequest) finish {
	out := s.h.Finish(exit, tail, s.log.Mask)
	out.Usage = s.nameUsageModels(out.Usage, out.Model)
	f := s.classifyAgentOutcome(ctx, exit, out, res)
	if m := cleanModel(out.Model, s.log.Mask); m != "" && f.res.Model == nil {
		f.res.Model = &m
	}
	return f
}

// nameUsageModels gives a name to the entries of Usage.Models that the harness could not
// name (Codex and OpenCode do not say the model in their events): the model the agent
// reported, else the one the step asked for, else the profile's (on a model machine that
// is the machine's model). Every name is cleaned like the model of the run. The harness's
// own Usage is not changed.
func (s *Step) nameUsageModels(u *protocol.Usage, reported string) *protocol.Usage {
	if u == nil || len(u.Models) == 0 {
		return u
	}
	fallback := cleanModel(reported, s.log.Mask)
	if fallback == "" {
		fallback = cleanModel(s.a.Model, s.log.Mask)
	}
	if fallback == "" {
		fallback = cleanModel(s.profile.Model, s.log.Mask)
	}
	c := *u
	c.Models = make([]protocol.ModelUsage, len(u.Models))
	for i, m := range u.Models {
		m.Model = cleanModel(m.Model, s.log.Mask)
		if m.Model == "" {
			m.Model = fallback
		}
		c.Models[i] = m
	}
	return &c
}

// cleanModel makes the model name from the agent's init event fit for storage.
// It is masked before it is cut.
func cleanModel(m string, mask func(string) string) string {
	m = strings.TrimSpace(mask(protocol.CleanText(protocol.StripLogMark(m))))
	if len(m) > 100 {
		m = cutUTF8(m, 100)
	}
	return m
}

// localOutcome adapts an outcome to a profile on a local model: it costs nothing,
// has no usage limits (a "limit" is just a failure), and a key or connection
// problem names the local server and the fix, not "farm-node login claude".
func (s *Step) localOutcome(out harness.Outcome) harness.Outcome {
	if out.Usage != nil {
		u := *out.Usage
		u.CostUSD = 0
		u.Models = slices.Clone(u.Models)
		for i := range u.Models {
			u.Models[i].CostUSD = 0
		}
		out.Usage = &u
	}
	where := " Local model: " + s.profile.Endpoint + "."
	if out.Kind == harness.Failed && connectionError(out.Message) {
		// the server went away: no more steps for this profile until the daemon's probe sees it again
		if s.a.Local == nil {
			_ = s.r.State.SetUnreachable(s.a.Profile, true)
			s.r.OnProfileChange()
		}
	}
	switch out.Kind {
	case harness.SignIn:
		out.Message = "The model server at " + s.profile.Endpoint + " rejected the key."
	case harness.Limit:
		out.Kind = harness.Failed
		out.Message = "The model server at " + s.profile.Endpoint + " answered with a rate limit or quota error." + where
	case harness.Failed:
		if connectionError(out.Message) {
			out.Message += where + " Is the server running and reachable from Docker? Check with: farm-node doctor"
		} else {
			out.Message += where
		}
	}
	return out
}

func (s *Step) classifyAgentOutcome(ctx context.Context, exit int, out harness.Outcome, res protocol.ResultRequest) finish {
	a := s.a
	if s.profile.Local() {
		out = s.localOutcome(out)
	}
	res.Usage = out.Usage
	switch out.Kind {
	case harness.Limit:
		now := s.r.Now()
		reset := out.ResetAt
		// the time the agent named wins; only when it named none (or a past one) does a window
		// that the run saw used up say when the limit resets
		if a.Local == nil && (reset.IsZero() || !reset.After(now)) {
			if r := s.exhaustedUntil(now); r.After(now) {
				reset = r
			}
		}
		if reset.IsZero() || !reset.After(now) {
			reset = now.Add(harness.DefaultLimitReset)
		}
		if a.Local == nil {
			// The worker waits for the real reset. "Try again now" on the task (the farm's clear_limit
			// instruction) makes it forget the limit earlier, for instance after usage credits were turned on.
			_ = s.r.State.SetLimitUntil(a.Profile, reset.Unix())
			s.r.OnProfileChange()
		}
		s.log.Line("[farm] The agent hit its usage limit. This worker stops using the profile until it resets, or until you press Try again now on the task.")
		f := s.release(protocol.ReasonUsageLimit, s.log.Mask(out.Message))
		if a.Local == nil {
			n := max(int(reset.Sub(now).Seconds()), 1)
			f.res.LimitResetsInS = &n
		}
		f.res.Usage = out.Usage
		s.carryWork(ctx, &f)
		return f
	case harness.SignIn:
		login := s.profile.Harness
		if a.Local == nil {
			_ = s.r.State.SetSignInRequired(a.Profile, true)
			s.r.OnProfileChange()
			if s.profile.Local() {
				login = a.Profile
			}
		}
		s.log.Line("[farm] The agent is not signed in. Run on the worker: farm-node login " + login)
		f := s.release(protocol.ReasonSignInRequired, s.log.Mask(out.Message+" Run on the worker: farm-node login "+login))
		f.res.Usage = out.Usage
		s.carryWork(ctx, &f)
		return f
	}
	if a.Local == nil {
		_ = s.r.State.SetSignInRequired(a.Profile, false)
	}

	outDir := filepath.Join(s.dir, "out")
	if a.Step.Type == "reviewer" {
		f := s.classifyReview(outDir, out, res, "reviewer")
		// a reviewer that has the browser takes screenshots like a test does
		if usesBrowser(a) && (f.res.Outcome == protocol.OutcomePassed || f.res.Outcome == protocol.OutcomeRejected) {
			s.uploadArtifacts(ctx, outDir)
		}
		return f
	}
	if a.Step.Type == "check" { // a tester
		f := s.classifyReview(outDir, out, res, "tester")
		if f.res.Outcome == protocol.OutcomePassed || f.res.Outcome == protocol.OutcomeRejected {
			s.uploadArtifacts(ctx, outDir)
		}
		return f
	}
	// plan or agent
	if out.Kind != harness.OK {
		msg := out.Message
		if exit == 127 && s.profile.Harness != protocol.HarnessScript {
			msg += " The agent program was not found in the runner image. Rebuild the image with: farm-node setup"
		}
		f := s.fail(protocol.ReasonHarnessFailed, s.log.Mask(msg))
		f.res.ExitCode, f.res.Usage = intp(exit), out.Usage
		s.carryOnError(ctx, &f)
		return f
	}
	q, err := ReadOutFile(outDir, protocol.FileQuestion, 64<<10)
	if err != nil {
		s.log.Line("[farm] Ignored question.md: " + err.Error())
		q = nil
	}
	if a.Proposals == protocol.ProposalsProject && len(q) > 0 { // a project function cannot ask questions
		s.log.Line("[farm] Ignored question.md: this step cannot ask questions.")
		q = nil
	}
	s.setPhase(protocol.PhaseUpload)
	f := finish{res: res}
	if collectsPatch(a) {
		s.log.Line("[farm] Collecting the changes.")
		patch, add, del, perr := s.collectPatch(ctx)
		if perr != nil {
			if ctx.Err() != nil {
				return finish{interrupted: true}
			}
			s.log.Line("[farm] Could not collect the changes: " + s.log.Mask(perr.Error()))
			return s.fail(protocol.ReasonPatchFailed, s.log.Mask(perr.Error()))
		}
		if why := s.patchSecretProblem(patch); why != "" {
			s.log.Line("[farm] " + why)
			return s.fail(protocol.ReasonPatchFailed, why)
		}
		s.log.Line(fmt.Sprintf("[farm] Changes: +%d -%d.", add, del))
		f.patch, f.patchInfo = patch, &protocol.PatchInfo{Additions: add, Deletions: del}
	}
	if rep, src := s.readReport(outDir, out.Text); rep != "" {
		f.res.Report, f.res.ReportSource = &rep, &src
	}
	if a.Step.Type == "agent" || (a.Step.Type == "plan" && usesBrowser(a)) {
		s.uploadArtifacts(ctx, outDir)
	}
	if t := strings.TrimSpace(string(q)); t != "" {
		f.res.Outcome = protocol.OutcomeQuestion
		f.res.Question = str(s.log.Mask(protocol.CleanText(t)))
		return f
	}
	f.res.Outcome = protocol.OutcomePassed
	f.res.Proposals = s.readProposals(outDir)
	return f
}

// classifyScriptFailed is the end of a test step whose script failed before the
// agent started (exit 198 of run.sh): rejected, with the script's exit code.
func (s *Step) classifyScriptFailed() finish {
	code, ok := s.readScriptExit(filepath.Join(s.dir, "out"))
	msg := "The script exited with an error."
	res := protocol.ResultRequest{Outcome: protocol.OutcomeRejected, ExitCode: intp(scriptFailedExit)}
	if ok {
		msg = fmt.Sprintf("The script exited with code %d.", code)
		res.ExitCode = intp(code)
	}
	res.Message = str(msg)
	return finish{res: res}
}

// readScriptExit reads script.exit: at most 16 bytes, digits only.
func (s *Step) readScriptExit(outDir string) (int, bool) {
	b, err := ReadOutFile(outDir, scriptExitFile, 16)
	if err != nil || b == nil {
		return 0, false
	}
	t := strings.TrimSpace(string(b))
	if t == "" || len(t) > 5 {
		return 0, false
	}
	for _, c := range t {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(t)
	return n, err == nil
}

// readReport returns the cleaned report and its source: /farm/out/report.md,
// otherwise the harness's final text (the script harness has none). The text
// is cleaned, masked and cut to protocol.MaxReportBytes on a UTF-8 boundary.
func (s *Step) readReport(outDir, finalText string) (string, string) {
	b, err := ReadOutFile(outDir, protocol.FileReport, 256<<10) // read more, then cut
	if err != nil {
		s.log.Line("[farm] Ignored report.md: " + err.Error())
		b = nil
	}
	if t := s.cleanReport(string(b)); t != "" {
		return t, protocol.ReportFile
	}
	if t := s.cleanReport(finalText); t != "" {
		return t, protocol.ReportFinalMessage
	}
	return "", ""
}

func (s *Step) cleanReport(t string) string {
	t = s.log.Mask(protocol.CleanText(t))
	t = cutUTF8(t, protocol.MaxReportBytes)
	return strings.TrimSpace(protocol.CleanText(t))
}

// carryWork attaches the cumulative patch to a released agent step so the
// work done so far is kept for the next attempt. Best effort: a release must
// not fail because the patch could not be made. Other steps keep no changes.
func (s *Step) carryWork(ctx context.Context, f *finish) {
	if !collectsPatch(s.a) || ctx.Err() != nil {
		return
	}
	patch, add, del, err := s.collectPatch(ctx)
	if err != nil || len(patch) == 0 {
		if err != nil && ctx.Err() == nil {
			s.log.Line("[farm] Could not keep the changes made so far: " + s.log.Mask(err.Error()))
		}
		return
	}
	if why := s.patchSecretProblem(patch); why != "" {
		s.log.Line("[farm] The changes made so far are not kept. " + why)
		return
	}
	s.log.Line(fmt.Sprintf("[farm] Keeping the changes made so far: +%d -%d.", add, del))
	f.patch = patch
	f.patchInfo = &protocol.PatchInfo{Additions: add, Deletions: del}
}

// carryOnError keeps the work of an agent step that ended in an error whose container ran:
// the changes go to the server with the error, and the next attempt starts from them.
// Best effort: when the patch cannot be made or sent, the error is reported as it is.
func (s *Step) carryOnError(ctx context.Context, f *finish) {
	s.carryWork(ctx, f)
	f.carried = f.patch != nil
}

// keepCanceledWork sends the changes of a step the server canceled, after its container
// is dead. Nothing else is sent for it. It is bounded (two minutes) and best effort: a
// refusal (an older server, a task that started again) or any error is only logged.
func (s *Step) keepCanceledWork(ctx context.Context) {
	if !collectsPatch(s.a) || ctx.Err() != nil {
		return
	}
	kctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var f finish
	s.carryWork(kctx, &f)
	if f.patch == nil {
		return
	}
	if _, err := s.r.Client.PutPatch(kctx, s.a.StepID, s.a.Attempt, f.patch); err != nil && !client.IsStale(err) && ctx.Err() == nil {
		s.r.Log.Warn("the changes of a canceled step were not sent", "step", s.a.StepID, "err", err)
	}
}

// classifyReview reads /farm/out/review.json of a reviewer or a tester (who is
// "reviewer" or "tester").
func (s *Step) classifyReview(outDir string, out harness.Outcome, res protocol.ResultRequest, who string) finish {
	exit := 0
	if res.ExitCode != nil {
		exit = *res.ExitCode
	}
	// The author's unreviewed code may have run in this container and left a
	// review.json. An agent that did not end cleanly then has no verdict, whatever
	// file is there (run.sh also removes the file before the agent starts).
	if strictVerdict(s.a) && (out.Kind != harness.OK || exit != 0) {
		msg := out.Message
		if msg == "" {
			msg = fmt.Sprintf("The %s exited with code %d.", who, exit)
		}
		f := s.fail(protocol.ReasonHarnessFailed, s.log.Mask(msg))
		f.res.ExitCode, f.res.Usage = intp(exit), out.Usage
		return f
	}
	b, err := ReadOutFile(outDir, protocol.FileReview, 256<<10)
	var rv protocol.Review
	valid := false
	if err == nil && b != nil {
		if jerr := json.Unmarshal(b, &rv); jerr == nil && (rv.Verdict == protocol.VerdictOK || rv.Verdict == protocol.VerdictChanges) {
			valid = true
		}
	}
	if !valid {
		if out.Kind != harness.OK {
			f := s.fail(protocol.ReasonHarnessFailed, s.log.Mask(out.Message))
			f.res.ExitCode, f.res.Usage = intp(exit), out.Usage
			return f
		}
		why := "The " + who + " did not write a valid /farm/out/review.json."
		if err != nil {
			why = "The " + who + "'s review.json was refused: " + err.Error()
		}
		s.log.Line("[farm] " + why)
		f := s.fail(protocol.ReasonNoVerdict, why)
		f.res.ExitCode, f.res.Usage = intp(exit), out.Usage
		return f
	}
	rv.Remarks = s.log.Mask(protocol.CleanText(rv.Remarks))
	res.Review = &rv
	if rv.Verdict == protocol.VerdictOK {
		res.Outcome = protocol.OutcomePassed
	} else {
		res.Outcome = protocol.OutcomeRejected
	}
	return finish{res: res}
}

// diffScript builds the patch inside a no-network container using a pristine
// git directory that never was inside the agent's mounts (spec 7.5 rule 1).
func diffScript(sha string) string {
	g := `git -c core.fsmonitor=false -c core.hooksPath=/dev/null -c core.autocrlf=false -c core.safecrlf=false -c core.quotepath=off --git-dir=/pristine --work-tree=/workspace`
	return strings.Join([]string{
		"set -e",
		"export GIT_INDEX_FILE=/tmp/farm.index",
		g + " read-tree " + sha,
		g + " add -A",
		g + " diff --cached --binary --full-index --no-ext-diff --no-textconv " + sha + " > /out/patch.diff",
		g + " diff --cached --numstat --no-ext-diff " + sha + " > /out/numstat.txt",
	}, "\n")
}

// collectPatch makes the cumulative patch since base_sha (step 4).
func (s *Step) collectPatch(ctx context.Context) ([]byte, int, int, error) {
	if !isSHA(s.baseSHA) {
		if row, ok, _ := s.r.State.Step(s.a.StepID, s.a.Attempt); ok {
			s.baseSHA = row.BaseSHA
		}
	}
	if !isSHA(s.baseSHA) {
		return nil, 0, 0, errors.New("the base commit of this step is unknown")
	}
	outDir := filepath.Join(s.dir, "diffout")
	_ = ForceRemoveAll(outDir)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, 0, 0, err
	}
	spec := container.RunSpec{
		Image: s.r.Image(), Network: "none", Labels: s.labels(), User: s.user(), CPUs: 2, MemoryMB: 2048, PidsLimit: 256,
		Mounts: []container.Mount{
			{Host: filepath.Join(s.dir, "repo"), Container: protocol.ContainerWorkspace, ReadOnly: true},
			{Host: filepath.Join(s.dir, "pristine.git"), Container: "/pristine"},
			{Host: outDir, Container: "/out"},
		},
		Tmpfs: []string{"/tmp"},
		Env: map[string]string{"HOME": "/tmp", "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_TERMINAL_PROMPT": "0",
			"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "safe.directory", "GIT_CONFIG_VALUE_0": "*"},
		Workdir: "/tmp", Entrypoint: "sh", Args: []string{"-c", diffScript(s.baseSHA)}, NoNewPrivs: true, DropAllCaps: true,
	}
	code, output, err := s.r.Docker.RunOnce(ctx, spec)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("docker could not run the diff: %w", err)
	}
	if code != 0 {
		return nil, 0, 0, fmt.Errorf("computing the changes failed (exit %d): %s", code, lastLines(s.log.Mask(output), 3))
	}
	fi, err := os.Lstat(filepath.Join(outDir, "patch.diff"))
	if err != nil || !fi.Mode().IsRegular() {
		return nil, 0, 0, errors.New("the diff container produced no patch")
	}
	if fi.Size() > protocol.MaxPatchBytes {
		return nil, 0, 0, fmt.Errorf("the changes are %d MB, over the 20 MB limit. Ask the agent for a smaller change", fi.Size()>>20)
	}
	patch, err := os.ReadFile(filepath.Join(outDir, "patch.diff"))
	if err != nil {
		return nil, 0, 0, err
	}
	ns, _ := os.ReadFile(filepath.Join(outDir, "numstat.txt"))
	add, del := ParseNumstat(string(ns))
	if patch == nil {
		patch = []byte{}
	}
	return patch, add, del, nil
}

func isSHA(s string) bool { return len(s) == 40 || len(s) == 64 }

func lastLines(s string, n int) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, " | ")
}

// ParseNumstat sums `git diff --numstat` (binary files count as 0).
func ParseNumstat(s string) (add, del int) {
	for _, ln := range strings.Split(s, "\n") {
		f := strings.Fields(ln)
		if len(f) < 3 {
			continue
		}
		if a, err := strconv.Atoi(f[0]); err == nil {
			add += a
		}
		if d, err := strconv.Atoi(f[1]); err == nil {
			del += d
		}
	}
	return
}

// prepareCodexHome gives the step its own CODEX_HOME with the stored auth.json.
func (s *Step) prepareCodexHome() error {
	dst := s.codexHome()
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	b, err := ReadOutFile(s.r.Paths.CodexHomeDir(), "auth.json", 1<<20)
	if err != nil || b == nil {
		return fmt.Errorf("no stored Codex login (run: farm-node login codex): %v", err)
	}
	return os.WriteFile(filepath.Join(dst, "auth.json"), b, 0o600)
}

// copyBackCodexAuth saves the refreshed auth.json after a step (spec 7.4). The
// step's copy is written by the agent, so it is only accepted when it still is
// the same login (see sameCodexLogin); otherwise the stored login stays.
func (s *Step) copyBackCodexAuth() {
	if s.cred.Kind != config.KindCodexAuth {
		return
	}
	b, err := ReadOutFile(filepath.Join(s.dir, "codex-home"), "auth.json", 1<<20)
	if err != nil || len(b) == 0 || !jsonValid(b) {
		return
	}
	stored, err := ReadOutFile(s.r.Paths.CodexHomeDir(), "auth.json", 1<<20)
	if err != nil || len(stored) == 0 {
		s.r.Log.Warn("the stored Codex login could not be read; the step's copy was not saved", "step", s.a.StepID, "err", err)
		return
	}
	if ok, why := sameCodexLogin(stored, b); !ok {
		s.r.Log.Warn("the step changed the Codex login; the stored login was kept", "step", s.a.StepID, "why", why)
		return
	}
	_ = config.WriteFileAtomic(filepath.Join(s.r.Paths.CodexHomeDir(), "auth.json"), b, 0o600)
}

// sameCodexLogin reports whether a refreshed auth.json is still the stored
// login: the same login kind (auth_mode and whether it has tokens), the same
// account id, no API key that the stored login did not have, and no new
// top-level key (last_refresh is the one a refresh may add). A login with
// tokens needs a non-empty access and refresh token, and when the tokens are
// JWTs their account claim must be the stored one. Tokens and the refresh time
// may differ: that is what a refresh changes. It does not prove that the
// tokens work or belong to the account when they are not JWTs
// (docs/SECURITY.md, point 23, says what remains).
func sameCodexLogin(stored, fresh []byte) (bool, string) {
	var a, b map[string]any
	if json.Unmarshal(stored, &a) != nil {
		return false, "the stored login is not a JSON object"
	}
	if json.Unmarshal(fresh, &b) != nil {
		return false, "the new login is not a JSON object"
	}
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return v }
	tokens := func(m map[string]any) (map[string]any, bool) { t, ok := m["tokens"].(map[string]any); return t, ok }
	if str(a, "auth_mode") != str(b, "auth_mode") {
		return false, "the login kind changed"
	}
	for k := range b {
		if _, had := a[k]; !had && k != "last_refresh" {
			return false, "a new key was added: " + k
		}
	}
	ta, hasA := tokens(a)
	tb, hasB := tokens(b)
	if hasA != hasB {
		return false, "the login kind changed"
	}
	if str(ta, "account_id") != str(tb, "account_id") {
		return false, "the account changed"
	}
	if k := str(b, "OPENAI_API_KEY"); k != "" && k != str(a, "OPENAI_API_KEY") {
		return false, "an API key was added"
	}
	if hasA {
		for _, k := range []string{"access_token", "refresh_token"} {
			if str(tb, k) == "" {
				return false, "the new login has no " + k
			}
		}
		for _, k := range []string{"access_token", "id_token"} {
			want, ok := jwtAccountID(str(ta, k))
			if !ok {
				continue
			}
			if got, ok := jwtAccountID(str(tb, k)); !ok || got != want {
				return false, "the account in the " + k + " changed"
			}
		}
	}
	return true, ""
}

// jwtAccountID reads the ChatGPT account id from the claims of a token (the
// payload is not verified here: this only compares the new token with the
// stored one). ok is false when the text is not a JWT or has no such claim.
func jwtAccountID(tok string) (string, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", false
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return "", false
	}
	if auth, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
		if id, _ := auth["chatgpt_account_id"].(string); id != "" {
			return id, true
		}
	}
	if id, _ := claims["chatgpt_account_id"].(string); id != "" {
		return id, true
	}
	return "", false
}

// exhaustedUntil is when the last window that the runs of this sign-in saw used up
// ("rejected") resets, among the windows that apply to the model that ran: the windows
// of all models, and a window of one model family only when it is the family that ran
// (a used-up Opus week does not stop Sonnet). Zero when none is known with a reset time.
func (s *Step) exhaustedUntil(now time.Time) time.Time {
	var until time.Time
	model := strings.ToLower(s.a.Model)
	for _, w := range s.r.State.Limits(s.a.Profile, now).Windows {
		if w.Status != protocol.LimitRejected || w.ResetsAt <= now.Unix() {
			continue
		}
		if w.Kind == protocol.LimitWeeklyModel && (model == "" || w.Label == "" || !strings.Contains(model, strings.ToLower(w.Label))) {
			continue
		}
		if t := time.Unix(w.ResetsAt, 0); t.After(until) {
			until = t
		}
	}
	return until
}

// recordLimits keeps what the run showed about the usage limits of the sign-in
// (also when the run succeeded) and tells the farm when it changed. Only a
// subscription has such limits; an API key is billed, not capped this way.
func (s *Step) recordLimits() {
	lr, ok := s.h.(harness.LimitReader)
	if !ok || !s.cred.Subscription() || len(s.limitLines) == 0 {
		return
	}
	now := s.r.Now()
	obs := lr.Limits(s.limitLines, now)
	if obs.Empty() {
		return
	}
	if changed, err := s.r.State.MergeLimits(s.a.Profile, obs, now); err == nil && changed {
		s.r.OnProfileChange()
	}
}

// connectionError says whether an agent's failure text is about reaching the model
// server (not about what it answered).
func connectionError(msg string) bool {
	m := strings.ToLower(msg)
	for _, w := range []string{"did not answer", "econnrefused", "unable to connect", "etimedout", "enotfound", "ehostunreach", "connection refused",
		"connection error", "no such host", "fetch failed", "connection reset", "network is unreachable"} {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}
