package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/compose"
	"agent-farm/internal/node/container"
	"agent-farm/internal/protocol"
)

// Limits of a service container (docs/SECURITY.md says why each one is there).
const (
	servicePids     = 512
	serviceCPUs     = 1
	serviceDefaultM = 512 // MB, when the farm sent none
	// serviceReadyWait is how long all the services of a step together may take to
	// become ready.
	serviceReadyWait = 120 * time.Second
	// serviceNoCheckRun is how long an image without a health check must have been
	// running to count as ready.
	serviceNoCheckRun = 2 * time.Second
	servicePoll       = 500 * time.Millisecond
	serviceLogLines   = 30
)

// serviceCaps are the capabilities a service container keeps (all in Docker's
// default set). The official database images start as root, change the owner of the
// data folder and then drop to their own user; Redis also lowers its bounding set.
var serviceCaps = []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "SETGID", "SETUID", "SETPCAP", "NET_BIND_SERVICE"}

// ServiceCaps returns the capabilities a service container is given (for tests and docs).
func ServiceCaps() []string { return slices.Clone(serviceCaps) }

// stopCtx is ctx that also ends when the step is asked to stop. After it ends,
// stopResult says what to do.
func (s *Step) stopCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	c, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-s.stopCh:
			cancel()
		case <-c.Done():
		}
	}()
	return c, cancel
}

// stopResult is the end of a step that was interrupted (the worker shuts down) or
// stopped (canceled or stale: nothing is sent; local: stopped_on_worker). nil when
// neither happened.
func (s *Step) stopResult(ctx context.Context) *finish {
	if ctx.Err() != nil {
		return &finish{interrupted: true}
	}
	switch s.stopped() {
	case "":
		return nil
	case StopLocal:
		s.log.Line("[farm] Stopped on this worker with: farm-node stop")
		f := s.fail(protocol.ReasonStoppedOnWorker, "The step was stopped on the worker with farm-node stop.")
		return &f
	}
	return &finish{silent: true}
}

// newPassword is the password of one attempt: 24 random bytes in hex.
func newPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// prepareServices checks the services again (the worker trusts nothing it is sent)
// and pulls the images it does not have. It runs before the server is told the step
// started, so a long pull is covered by the server's time limit for preparing.
func (s *Step) prepareServices(ctx context.Context) *finish {
	a := s.a
	if len(a.Services) == 0 {
		return nil
	}
	if err := compose.Validate(a.Services); err != nil {
		s.log.Line("[farm] The farm sent services this worker refuses: " + err.Error())
		f := s.fail(protocol.ReasonSetupFailed, "The farm sent services this worker refuses: "+s.log.Mask(err.Error()))
		return &f
	}
	// every secret a service references must have a value before anything starts
	have := s.expandSecrets()
	for _, n := range compose.SecretRefs(a.Services) {
		if _, ok := have[n]; !ok {
			s.log.Line("[farm] The farm has no value for the secret " + n + ".")
			f := s.fail(protocol.ReasonSetupFailed, "A service needs the secret "+n+", which the project no longer has. Add it in the project's secrets, then run the step again.")
			return &f
		}
	}
	if s.farmPassword == "" {
		p, err := newPassword()
		if err != nil {
			f := s.fail(protocol.ReasonSetupFailed, "Cannot make a password for the services: "+err.Error())
			return &f
		}
		s.farmPassword = p
		s.updateMasker()
	}
	pctx, cancel := s.stopCtx(ctx)
	defer cancel()
	done := map[string]bool{}
	for _, sv := range a.Services {
		if done[sv.Image] {
			continue
		}
		done[sv.Image] = true
		container.HoldImage(sv.Image) // a clear of the disk must not remove it before the service starts
		ok, err := s.r.Docker.ImageExists(pctx, sv.Image)
		if err != nil {
			if f := s.stopResult(ctx); f != nil {
				return f
			}
			return s.serviceFailed(sv.Name, "Docker did not answer: "+err.Error())
		}
		if ok {
			continue
		}
		s.log.Line("[farm] Pulling the image " + sv.Image + " for the service " + sv.Name + ". The first time this can take a few minutes.")
		var out bytes.Buffer
		if err := s.r.Docker.Pull(pctx, sv.Image, &out); err != nil {
			if f := s.stopResult(ctx); f != nil {
				return f
			}
			return s.serviceFailed(sv.Name, "Docker could not pull "+sv.Image+": "+lastLine(out.String()))
		}
		// the image was not here and this worker brought it: the disk card may offer it
		if s.r.State != nil {
			_ = s.r.State.AddPulledImage(sv.Image)
		}
		container.HoldImage(sv.Image)
	}
	return nil
}

// serviceFailed is the end of a step whose service did not start. The text is masked.
func (s *Step) serviceFailed(name, why string) *finish {
	why = s.log.Mask(why)
	s.log.Line("[farm] The service " + name + " did not start: " + why)
	f := s.fail(protocol.ReasonServiceFailed, "The service "+name+" did not start: "+why)
	return &f
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	l := strings.TrimSpace(ls[len(ls)-1])
	if len(l) > 300 {
		l = l[:300]
	}
	if l == "" {
		return "no reason was given"
	}
	return l
}

// serviceSecretPrefix starts the name of the variable that holds a project secret in the
// container of a service that uses it. protocol.ReservedSecretName refuses FARM_.
const serviceSecretPrefix = "FARM_SECRET_"

// expandSecrets are the project secret values ${NAME} stands for in a service's
// environment and in the x-farm-env values: the step's own secrets and the ones only
// services use.
func (s *Step) expandSecrets() map[string]string {
	out := make(map[string]string, len(s.secretVals)+len(s.serviceVals))
	for k, v := range s.secretVals {
		out[k] = v
	}
	for k, v := range s.serviceVals {
		out[k] = v
	}
	return out
}

// usesRef says whether a service's environment or x-farm-env references the secret.
func usesRef(sv protocol.Service, name string) bool {
	return slices.Contains(compose.SecretRefs([]protocol.Service{sv}), name)
}

// serviceSecretsFromContainers reads back the values kept by serviceSpec from the
// service containers of this attempt.
func (s *Step) serviceSecretsFromContainers(ctx context.Context) (map[string]string, error) {
	items, err := s.r.Docker.StepContainers(ctx, s.r.Paths.Home, s.a.StepID, s.a.Attempt)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, it := range items {
		if it.Service == "" {
			continue
		}
		env, err := s.r.Docker.Env(ctx, it.ID)
		if err != nil {
			if container.IsNoSuchObject(err) {
				continue
			}
			return nil, err
		}
		for _, n := range s.a.ServiceSecrets {
			if v, ok := env[serviceSecretPrefix+n]; ok {
				out[n] = v
			}
		}
	}
	return out, nil
}

// serviceName is the container name of a service: the step's name and the service's.
func (s *Step) serviceName(svc string) string { return s.containerName() + "-" + svc }

// serviceSpec is the docker container of one service. It keeps the image's own user
// (the official entrypoints need to start as root), drops all capabilities but seven,
// and has no mounts, no published ports, no restart policy and no host entry.
func (s *Step) serviceSpec(sv protocol.Service, netName string) container.RunSpec {
	mem := sv.MemoryMB
	if mem <= 0 {
		mem = serviceDefaultM
	}
	labels := s.labels()
	labels[protocol.LabelService] = sv.Name
	env := make(map[string]string, len(sv.Env))
	secrets := s.expandSecrets()
	for k, v := range sv.Env {
		env[k] = compose.ExpandWith(v, s.farmPassword, secrets)
	}
	// The values of the secrets that only services use are also kept in the service's
	// environment under FARM_SECRET_<NAME> (a name no secret can have), so that after a
	// worker restart they can be read back and masked before any output is uploaded.
	for _, n := range s.a.ServiceSecrets {
		if usesRef(sv, n) {
			if v, ok := s.serviceVals[n]; ok {
				env[serviceSecretPrefix+n] = v
			}
		}
	}
	tmpfs := make([]string, 0, len(sv.Tmpfs))
	for _, t := range sv.Tmpfs {
		tmpfs = append(tmpfs, t+":size="+strconv.Itoa(mem)+"m") // it counts towards the memory limit
	}
	args := slices.Clone(sv.Command)
	entry := ""
	if len(sv.Entrypoint) > 0 {
		entry = sv.Entrypoint[0]
		args = append(slices.Clone(sv.Entrypoint[1:]), args...)
	}
	return container.RunSpec{
		Name: s.serviceName(sv.Name), Image: sv.Image, Network: netName, NetworkAliases: []string{sv.Name}, Labels: labels,
		User: sv.User, CPUs: serviceCPUs, MemoryMB: mem, PidsLimit: servicePids, Tmpfs: tmpfs, Env: env, Workdir: sv.Workdir,
		Entrypoint: entry, Args: args, NoNewPrivs: true, DropAllCaps: true, CapAdd: serviceCaps, Health: sv.Health,
	}
}

// startServices starts the services of the step in depends_on order and waits for
// each to be ready. It runs after the network exists and before the step container.
// A service that fails ends the step with service_failed; the containers and the
// network are removed here for every end but a worker shutdown (the next start
// releases that step).
func (s *Step) startServices(ctx context.Context, netName string) *finish {
	if len(s.a.Services) == 0 {
		return nil
	}
	sctx, cancel := s.stopCtx(ctx)
	defer cancel()
	wctx, cancelWait := context.WithTimeout(sctx, serviceReadyWait)
	defer cancelWait()
	for _, sv := range compose.Order(s.a.Services) {
		container.HoldImage(sv.Image)
		s.log.Line("[farm] Starting the service " + sv.Name + " (" + sv.Image + ").")
		id, err := s.r.Docker.Start(wctx, s.serviceSpec(sv, netName))
		if err == nil {
			err = s.waitReady(wctx, id, sv)
		}
		if err == nil {
			continue
		}
		if f := s.stopResult(ctx); f != nil {
			if !f.interrupted {
				s.abortLaunch(netName)
			}
			return f
		}
		msg := err.Error()
		if wctx.Err() != nil {
			msg = fmt.Sprintf("it was not ready after %d seconds", int(serviceReadyWait/time.Second))
		}
		if tail := s.serviceLogTail(id, sv.Name); tail != "" {
			msg += ". Last line: " + tail
		}
		s.abortLaunch(netName)
		return s.serviceFailed(sv.Name, msg)
	}
	return nil
}

// serviceLogTail writes the last lines of a service's output (masked) to the step
// log. It returns the last one.
func (s *Step) serviceLogTail(id, name string) string {
	if id == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, _ := s.r.Docker.LogTail(ctx, id, serviceLogLines)
	out = strings.TrimRight(s.log.Mask(out), "\n")
	if out == "" {
		return ""
	}
	s.log.Line("[farm] The last lines of the service " + name + ":")
	for _, l := range strings.Split(out, "\n") {
		s.log.Output(l)
	}
	return lastLine(out)
}

// waitReady waits until the service is healthy (its check says so) or, for an image
// without a check, has been running for serviceNoCheckRun. An error says why it is not.
func (s *Step) waitReady(ctx context.Context, id string, sv protocol.Service) error {
	var runningSince time.Time
	for {
		st, err := s.r.Docker.Inspect(ctx, id)
		if err != nil {
			return err
		}
		switch {
		case !st.Running:
			return fmt.Errorf("it stopped (exit code %d)", st.ExitCode)
		case st.Health != nil:
			switch st.Health.Status {
			case "healthy":
				return nil
			case "unhealthy":
				return fmt.Errorf("its health check failed")
			}
		default:
			if runningSince.IsZero() {
				runningSince = s.r.Now()
			}
			if s.r.Now().Sub(runningSince) >= serviceNoCheckRun {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(servicePoll):
		}
	}
}

// abortLaunch removes every container of the attempt and its network, after the log
// of the failed service has been read.
func (s *Step) abortLaunch(netName string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if items, err := s.r.Docker.StepContainers(ctx, s.r.Paths.Home, s.a.StepID, s.a.Attempt); err == nil {
		for _, it := range items {
			_ = s.r.Docker.Remove(ctx, it.ID)
		}
	}
	_ = s.r.Docker.NetworkRemove(ctx, netName)
}

// withHostGateway adds host.docker.internal:host-gateway when a value the step
// receives names that host (an existing service on this machine), once.
func (s *Step) withHostGateway(hosts []string, env map[string]string) []string {
	const entry = "host.docker.internal:host-gateway"
	if slices.Contains(hosts, entry) {
		return hosts
	}
	for _, v := range env {
		if strings.Contains(v, "host.docker.internal") {
			return append(slices.Clone(hosts), entry)
		}
	}
	return hosts
}
