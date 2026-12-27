package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/protocol"
)

// Instructions from the farm (protocol revision 7): add or remove a local OpenCode
// profile. This is the only change the farm can make to config.yaml, and only to a
// profile that points at a model address. A cloud profile (claude, codex), a key, a
// path, the server address and every other setting are out of its reach, and so is
// a profile this code does not recognise as a local OpenCode one (docs/SECURITY.md).

// instrState is the daemon's memory of the instructions it was given: the ones it is
// working on or has finished in this run (never applied twice), and the results that
// the farm has not acknowledged yet.
type instrState struct {
	mu      sync.Mutex
	seen    map[int64]bool
	queue   []protocol.Instruction
	running bool
	results []protocol.InstructionResult
}

// config is the worker's configuration now: a copy, so a caller may read its profiles
// while an instruction changes them.
func (d *Daemon) config() config.Config {
	d.cfgMu.RLock()
	defer d.cfgMu.RUnlock()
	c := d.Cfg
	c.Profiles = make(map[string]config.Profile, len(d.Cfg.Profiles))
	for k, v := range d.Cfg.Profiles {
		c.Profiles[k] = v
	}
	return c
}

// setProfile puts (p non-nil) or removes (p nil) one profile in the running config.
func (d *Daemon) setProfile(name string, p *config.Profile) {
	d.cfgMu.Lock()
	defer d.cfgMu.Unlock()
	next := make(map[string]config.Profile, len(d.Cfg.Profiles)+1)
	for k, v := range d.Cfg.Profiles {
		next[k] = v
	}
	if p == nil {
		delete(next, name)
	} else {
		next[name] = *p
	}
	d.Cfg.Profiles = next
}

// takeInstructions queues the instructions of a heartbeat answer that are new to this
// run and starts the worker that applies them one by one (an image build may take
// minutes, so it never runs inside the heartbeat).
func (d *Daemon) takeInstructions(ctx context.Context, list []protocol.Instruction) {
	s := &d.instr
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[int64]bool{}
	}
	for _, in := range list {
		if s.seen[in.ID] {
			continue
		}
		s.seen[in.ID] = true
		s.queue = append(s.queue, in)
	}
	if s.running || len(s.queue) == 0 {
		return
	}
	s.running = true
	go d.runInstructions(ctx)
}

func (d *Daemon) runInstructions(ctx context.Context) {
	s := &d.instr
	for {
		s.mu.Lock()
		if len(s.queue) == 0 || ctx.Err() != nil {
			s.running = false
			s.mu.Unlock()
			return
		}
		in := s.queue[0]
		s.queue = s.queue[1:]
		s.mu.Unlock()

		res := protocol.InstructionResult{ID: in.ID, State: protocol.InstructionDone}
		if err := d.applyInstruction(ctx, in); err != nil {
			if ctx.Err() != nil { // shutting down: the farm gives it again at the next start
				s.mu.Lock()
				delete(s.seen, in.ID)
				s.running = false
				s.mu.Unlock()
				return
			}
			res.State, res.Message = protocol.InstructionFailed, cleanMessage(err.Error())
			d.Log.Warn("instruction from the farm failed", "id", in.ID, "kind", in.Kind, "profile", in.Name, "err", err)
		} else {
			d.Log.Info("instruction from the farm done", "id", in.ID, "kind", in.Kind, "profile", in.Name)
		}
		s.mu.Lock()
		s.results = append(s.results, res)
		s.mu.Unlock()
	}
}

// resultsToSend is the outbox for the next heartbeat; ackResults removes what that
// heartbeat carried once the farm answered.
func (d *Daemon) resultsToSend() []protocol.InstructionResult {
	d.instr.mu.Lock()
	defer d.instr.mu.Unlock()
	// at most 20 in one heartbeat; the rest go in the next ones (each is acked by id)
	return append([]protocol.InstructionResult(nil), d.instr.results[:min(len(d.instr.results), 20)]...)
}

func (d *Daemon) ackResults(sent []protocol.InstructionResult) {
	if len(sent) == 0 {
		return
	}
	d.instr.mu.Lock()
	defer d.instr.mu.Unlock()
	keep := d.instr.results[:0:0]
	for _, r := range d.instr.results {
		acked := false
		for _, x := range sent {
			acked = acked || x.ID == r.ID
		}
		if !acked {
			keep = append(keep, r)
		}
	}
	d.instr.results = keep
}

// clearableName is any profile name the config allows; a clear_limit changes no file.
var clearableName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

var localProfileName = regexp.MustCompile(`^local-[a-z0-9][a-z0-9_-]{0,25}$`)

// maxInstructionContext mirrors protocol.MaxLLMContext.
const maxInstructionContext = protocol.MaxLLMContext

// validateInstruction is the allow-list: two kinds, a name that starts with local-, an
// address, a model and a window that pass the same checks as the hand-made profile.
func validateInstruction(in protocol.Instruction) (endpoint string, err error) {
	if in.Kind == protocol.InstructionClearLimit {
		if !clearableName.MatchString(in.Name) {
			return "", fmt.Errorf("The name %q is not a profile name.", in.Name)
		}
		return "", nil
	}
	if in.Kind != protocol.InstructionAddLocal && in.Kind != protocol.InstructionRemoveLocal {
		return "", fmt.Errorf("This worker does not know the request %q. Update farm-node.", in.Kind)
	}
	if !localProfileName.MatchString(in.Name) {
		return "", fmt.Errorf("The name %q is not a local model name (local- and up to 26 letters, digits, - or _).", in.Name)
	}
	if in.Kind == protocol.InstructionRemoveLocal {
		return "", nil
	}
	if endpoint, err = config.ValidateEndpoint(in.Endpoint); err != nil {
		return "", errors.New("The farm sent a model address this worker refuses: " + err.Error())
	}
	if err = config.ValidateModelName(in.Model); err != nil {
		return "", errors.New("The farm sent a model name this worker refuses: " + err.Error())
	}
	if in.Context < 0 || in.Context > maxInstructionContext {
		return "", fmt.Errorf("The farm sent a context of %d tokens, which is out of range.", in.Context)
	}
	return endpoint, nil
}

func (d *Daemon) applyInstruction(ctx context.Context, in protocol.Instruction) error {
	endpoint, err := validateInstruction(in)
	if err != nil {
		return err
	}
	if in.Kind == protocol.InstructionClearLimit {
		// "Try again now": forget the limit this worker holds for the profile (the usage windows
		// too, so the farm's text does not go on naming a used-up window), and say so in a hello
		if _, ok := d.config().Profiles[in.Name]; !ok {
			return nil // no such profile here: nothing to forget
		}
		if err := d.State.ClearLimit(in.Name); err != nil {
			return fmt.Errorf("Cannot clear the limit: %v", err)
		}
		_ = d.State.ClearLimits(in.Name)
		d.helloDirty.Store(true)
		return nil
	}
	if in.Kind == protocol.InstructionRemoveLocal {
		removed := false
		err := config.Update(d.Paths, func(c *config.Config) error {
			old, ok := c.Profiles[in.Name]
			if !ok {
				return nil // nothing to remove: it is what was asked
			}
			if !old.Local() || old.Harness != protocol.HarnessOpenCode {
				return fmt.Errorf("%s is not a local OpenCode model, so the farm does not remove it. Remove it in config.yaml.", in.Name)
			}
			delete(c.Profiles, in.Name)
			removed = true
			return nil
		})
		if err != nil {
			return wrapConfigErr(err)
		}
		d.setProfile(in.Name, nil)
		if removed {
			// its key goes with it: a new profile of the same name must never inherit it
			_ = config.DeleteCredential(d.Paths, in.Name)
		}
		_ = d.State.SetUnreachable(in.Name, false)
		_ = d.State.SetModelMissing(in.Name, false)
		d.helloDirty.Store(true)
		return nil
	}

	// The OpenCode image may take minutes to build, and config.yaml may change meanwhile
	// (setup, another instruction): so the build comes first, with no lock held, and the
	// file is read, checked and written again afterwards, under the lock.
	disk, err := config.Load(d.Paths)
	if err != nil {
		return fmt.Errorf("Cannot read config.yaml: %v", err)
	}
	probe := disk.Clone()
	probe.Profiles[in.Name] = config.Profile{Harness: protocol.HarnessOpenCode, Endpoint: endpoint, Model: in.Model, Context: in.Context}
	if err := d.ensureOpenCode(ctx, probe); err != nil {
		return err
	}
	var next config.Profile
	changed := false
	err = config.Update(d.Paths, func(c *config.Config) error {
		old, had := c.Profiles[in.Name]
		if had && (!old.Local() || old.Harness != protocol.HarnessOpenCode) {
			return fmt.Errorf("The profile %s already exists and is not a local OpenCode model. Remove or rename it in config.yaml.", in.Name)
		}
		next = old
		next.Harness, next.Endpoint, next.Model, next.Context = protocol.HarnessOpenCode, endpoint, in.Model, in.Context
		changed = !had || old != next
		// A key stored under this name was given for another address, or for a profile that is gone
		// (removed by hand): it is deleted BEFORE the file is saved, and a failure stops the request,
		// so a key never reaches an address it was not given for.
		if !had || old.Endpoint != endpoint {
			if err := config.DeleteCredential(d.Paths, in.Name); err != nil {
				return fmt.Errorf("Cannot delete the old key of %s: %v", in.Name, err)
			}
		}
		if changed {
			c.Profiles[in.Name] = next
		}
		return nil
	})
	if err != nil {
		return wrapConfigErr(err)
	}
	d.setProfile(in.Name, &next)
	if !changed {
		return nil
	}
	d.helloDirty.Store(true)
	go func() { // tell the farm whether the model answers, and the OpenCode version
		d.probeLocalOnce(ctx)
		d.detectVersions(ctx)
	}()
	return nil
}

// wrapConfigErr keeps our own sentences and explains a file or lock error.
func wrapConfigErr(err error) error {
	if strings.HasPrefix(err.Error(), "The profile ") || strings.HasPrefix(err.Error(), "Cannot delete") || strings.Contains(err.Error(), "so the farm does not remove it") {
		return err
	}
	return fmt.Errorf("Cannot change config.yaml: %v", err)
}

// ensureOpenCode builds the OpenCode image when this worker has none yet (the same
// build `farm-node setup` and the first step on a model machine make).
func (d *Daemon) ensureOpenCode(ctx context.Context, cfg config.Config) error {
	if _, err := d.Docker.Info(ctx); err != nil {
		return errors.New("Docker is not running on this worker. Start it, then add the model again.")
	}
	tag := doctor.OpenCodeImage(cfg)
	ok, err := d.Docker.ImageExists(ctx, tag)
	if err != nil {
		return errors.New("Docker did not answer when asked for the OpenCode image: " + err.Error())
	}
	if ok {
		return nil
	}
	base := cfg.BaseImage(container.RunnerTag())
	if cfg.Runner.Browser {
		base = container.BrowserTag(base)
	}
	d.Log.Info("building the OpenCode image for a local model (a few hundred MB)", "tag", tag)
	var buf bytes.Buffer
	if err := d.Docker.BuildOpenCode(ctx, tag, base, &buf); err != nil {
		tail := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		if len(tail) > 8 {
			tail = tail[len(tail)-8:]
		}
		return errors.New("Building the OpenCode image failed. " + strings.Join(tail, " | "))
	}
	return nil
}

// cleanMessage cuts a failure text to 500 characters (never in the middle of one) and keeps
// out characters the farm's database would refuse.
func cleanMessage(s string) string {
	s = strings.ToValidUTF8(s, "?")
	r := make([]rune, 0, 500)
	for _, c := range s {
		if len(r) >= 500 {
			break
		}
		if c == 0 || (c < 32 && c != '\n' && c != '\t') {
			continue
		}
		r = append(r, c)
	}
	return string(r)
}
