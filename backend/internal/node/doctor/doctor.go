// Package doctor checks the machine and shares one catalogue of codes,
// messages and fixes with the daemon (heartbeat problems) and the dashboard
// alerts (spec 7.6). Messages come from protocol.ProblemCatalog.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/state"
	"agent-farm/internal/node/sysinfo"
	"agent-farm/internal/protocol"
)

// Levels.
const (
	OK    = "ok"
	Warn  = "warn"
	Error = "error"
)

// Check is one doctor line.
type Check struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Level    string `json:"level"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
	Blocking bool   `json:"blocking"`
}

// Report is the result of Run.
type Report struct {
	Checks            []Check `json:"checks"`
	Errors            int     `json:"errors"`
	Warnings          int     `json:"warnings"`
	NotSetUp          bool    `json:"not_set_up"`
	ServerUnreachable bool    `json:"server_unreachable"`
	// BrowserChecked is true when the browser image was looked for and Docker
	// answered; BrowserReady is true when the worker is set up for the browser
	// and its image exists, so it may say it has the capability.
	BrowserChecked bool `json:"browser_checked"`
	BrowserReady   bool `json:"browser_ready"`
}

// ServiceState describes the background service for the doctor.
type ServiceState struct {
	Installed bool
	Running   bool
	Detail    string
	// LingerFix is set when the service stops as soon as the user signs out
	// (Linux without lingering): the command that changes it.
	LingerFix string
}

// Deps are the collaborators; every one can be replaced in tests.
type Deps struct {
	Paths   config.Paths
	Cfg     config.Config
	Key     string
	SetUp   bool
	Client  *client.Client
	Docker  *container.Docker
	Git     *gitx.Git
	State   *state.DB
	Now     func() time.Time
	Version string
	// Local skips the checks that talk to the server or ask the service
	// manager (the daemon runs only the local ones every 30 s).
	Local   bool
	Geteuid func() int
	// Hello is sent to the server to test the key; it returns the latency.
	Hello func(ctx context.Context) (time.Duration, error)
	// Service reports the service state (nil: not checked).
	Service func(ctx context.Context) ServiceState
	// WSL2MemMB returns the memory WSL2 gives Linux (0 when not WSL2).
	WSL2MemMB func() int
	DiskFree  func(path string) int // MB
	// RetryDelay is the wait before a failed Docker check is repeated once
	// (0: one second, negative: no wait; tests use it).
	RetryDelay time.Duration
	// Probe asks a local model server from inside a container (nil: with Docker).
	Probe func(ctx context.Context, image string, p config.Profile, key string) Probe
}

func (d *Deps) defaults() {
	if d.RetryDelay == 0 {
		d.RetryDelay = time.Second
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Geteuid == nil {
		d.Geteuid = os.Geteuid
	}
	if d.DiskFree == nil {
		d.DiskFree = sysinfo.DiskFreeMB
	}
	if d.WSL2MemMB == nil {
		d.WSL2MemMB = func() int {
			if sysinfo.IsWSL2() {
				return sysinfo.Memory().TotalMB
			}
			return 0
		}
	}
}

// Catalogue builds a check for a code in the shared catalogue; detail, when
// set, replaces the default message.
func Catalogue(code, level, name, detail string) Check {
	def := protocol.ProblemCatalog[code]
	msg := def.Message
	if detail != "" {
		msg = detail
	}
	return Check{Code: code, Name: name, Level: level, Message: msg, Fix: def.Fix, Blocking: def.Blocking && level == Error}
}

func okCheck(name, msg string) Check { return Check{Name: name, Level: OK, Message: msg} }

// SlotSize returns the slot cpu/memory announced by the server, or defaults.
func SlotSize(st *state.DB) (cpus, memMB int) {
	cpus, memMB = 2, 4096
	if st == nil {
		return
	}
	if v, ok, _ := st.Get(state.KeySlotCPUs); ok {
		fmt.Sscan(v, &cpus)
	}
	if v, ok, _ := st.Get(state.KeySlotMemoryMB); ok {
		fmt.Sscan(v, &memMB)
	}
	if cpus < 1 {
		cpus = 2
	}
	if memMB < 256 {
		memMB = 4096
	}
	return
}

// Slots computes the usable slot count: the configured number, or
// min(Docker CPUs / slot cpus, Docker RAM / slot memory), at least 1.
func Slots(cfg config.Config, info container.Info, cpus, memMB int) int {
	if cfg.Slots > 0 {
		return int(cfg.Slots)
	}
	n := 1
	if info.NCPU > 0 && memMB > 0 {
		n = info.NCPU / cpus
		if m := info.MemTotalMB() / memMB; m < n {
			n = m
		}
	}
	if n < 1 {
		n = 1
	}
	return n
}

// EffectiveSlots is the slot count the worker uses: the number the farm sent
// (kept in state.db by the daemon), otherwise the local rule.
func EffectiveSlots(cfg config.Config, info container.Info, st *state.DB, cpus, memMB int) int {
	if st != nil {
		if v, ok, _ := st.Get(state.KeyFarmSlots); ok {
			var n int
			if _, err := fmt.Sscan(v, &n); err == nil && n > 0 {
				return n
			}
		}
	}
	return Slots(cfg, info, cpus, memMB)
}

// dockerInfo asks Docker; a failure other than "not installed" is asked once more
// after a short wait, so a passing hiccup is not reported as a problem.
func (d *Deps) dockerInfo(ctx context.Context) (container.Info, error) {
	info, err := d.Docker.Info(ctx)
	if err == nil || errors.Is(err, container.ErrNotInstalled) || ctx.Err() != nil {
		return info, err
	}
	if d.RetryDelay > 0 {
		select {
		case <-ctx.Done():
			return info, err
		case <-time.After(d.RetryDelay):
		}
	}
	return d.Docker.Info(ctx)
}

// imageExists is ImageExists with the same single retry for a Docker error.
func (d *Deps) imageExists(ctx context.Context, image string) (bool, error) {
	ok, err := d.Docker.ImageExists(ctx, image)
	if err == nil || errors.Is(err, container.ErrNotInstalled) || ctx.Err() != nil {
		return ok, err
	}
	if d.RetryDelay > 0 {
		select {
		case <-ctx.Done():
			return ok, err
		case <-time.After(d.RetryDelay):
		}
	}
	return d.Docker.ImageExists(ctx, image)
}

// Run performs the checks in the order of spec 7.6.
func Run(ctx context.Context, d Deps) Report {
	d.defaults()
	var r Report
	add := func(c Check) {
		r.Checks = append(r.Checks, c)
		switch c.Level {
		case Error:
			r.Errors++
		case Warn:
			r.Warnings++
		}
	}

	// 1. set up
	if !d.SetUp {
		r.NotSetUp = true
		add(Check{Name: "Setup", Level: Error, Message: "This machine is not set up as a worker.",
			Fix: "Run: farm-node setup --server URL --token reg_...   (the dashboard shows the exact command under Connect worker)", Blocking: true})
		return r
	}
	add(okCheck("Setup", fmt.Sprintf("registered as %s", d.Cfg.Name)))

	// 2-3. server and key
	if !d.Local && d.Hello != nil {
		lat, err := d.Hello(ctx)
		switch {
		case err == nil:
			add(okCheck("Server", fmt.Sprintf("%s answered in %d ms; the key is accepted", d.Cfg.Server, lat.Milliseconds())))
		case client.IsUnauthorized(err):
			add(Catalogue(protocol.ProblemKeyRejected, Error, "Server key", ""))
		case client.IsUpgradeRequired(err):
			var ae *client.APIError
			msg := "The server needs a newer farm-node."
			if errors.As(err, &ae) && ae.Message != "" {
				msg = ae.Message
			}
			add(Check{Code: "upgrade_required", Name: "Server", Level: Error, Message: msg, Fix: "Update farm-node: re-run the install command from the dashboard (Connect worker)", Blocking: true})
		default:
			r.ServerUnreachable = true
			add(Check{Code: "server_unreachable", Name: "Server", Level: Error,
				Message: fmt.Sprintf("Cannot reach %s (%s).", d.Cfg.Server, shorten(err.Error())),
				Fix:     "Check the network (is Tailscale connected?), then run: farm-node doctor. If the address changed: farm-node set-server URL"})
		}
	}

	// 4. docker
	info, derr := d.dockerInfo(ctx)
	dockerOK := derr == nil
	if dockerOK {
		add(okCheck("Docker", "running, "+info.ServerVersion))
	} else if errors.Is(derr, container.ErrNotInstalled) {
		c := Catalogue(protocol.ProblemDockerDown, Error, "Docker", "Docker is not installed")
		c.Fix = "Install Docker (Docker Desktop on macOS, Docker Engine on Linux), then run: farm-node doctor"
		add(c)
	} else {
		add(Catalogue(protocol.ProblemDockerDown, Error, "Docker", ""))
	}

	// 5. docker memory vs slots
	if dockerOK {
		cpus, mem := SlotSize(d.State)
		slots := EffectiveSlots(d.Cfg, info, d.State, cpus, mem)
		need := slots * mem
		if have := info.MemTotalMB(); have > 0 && have < need {
			c := Catalogue(protocol.ProblemDockerMemoryLow, Warn, "Docker memory",
				fmt.Sprintf("Docker has %d MB, %s need %d MB", have, SlotsText(slots), need))
			c.Fix = fmt.Sprintf("Give Docker more memory, or lower the slots on the worker's page in the dashboard (about %d fit)", maxInt(1, have/mem))
			add(c)
		} else {
			add(okCheck("Docker memory", fmt.Sprintf("%d MB for %s", info.MemTotalMB(), SlotsText(slots))))
		}
	}

	// 6. git
	if v, err := d.Git.Version(ctx); err != nil {
		add(Catalogue(protocol.ProblemGitMissing, Error, "git", ""))
	} else {
		add(okCheck("git", v))
	}

	// 7. runner image
	image := d.Cfg.Runner.Image
	if image == "" {
		image = container.RunnerTag()
	}
	if dockerOK {
		switch ok, err := d.imageExists(ctx, image); {
		case err != nil:
			// Docker failed to answer: that is a Docker problem, not a missing image.
			add(Catalogue(protocol.ProblemDockerDown, Error, "Docker image check", "Docker did not answer when asked for the runner image ("+shorten(err.Error())+")"))
		case ok:
			add(okCheck("Runner image", image))
		default:
			c := Catalogue(protocol.ProblemRunnerImageMissing, Error, "Runner image", "The runner image "+image+" is not available")
			if d.Cfg.Runner.Image != "" {
				c.Fix = "Pull or build it (docker pull " + image + "), or change runner.image in " + d.Paths.ConfigFile()
			}
			add(c)
		}
	}

	// 7b. browser (optional, spec 7.3): one line
	switch {
	case !d.Cfg.Runner.Browser:
		r.BrowserChecked = true
		add(okCheck("Browser", "not set up (optional). To add Chromium for tests that look at a page: farm-node setup --browser"))
	case dockerOK:
		tag := BrowserImage(d.Cfg)
		switch ok, err := d.imageExists(ctx, tag); {
		case err != nil:
			// Docker did not answer; the Docker problem is reported once, above.
		case ok:
			r.BrowserChecked, r.BrowserReady = true, true
			add(okCheck("Browser", "Chromium image "+tag))
		default:
			r.BrowserChecked = true
			add(Catalogue(protocol.ProblemBrowserMissing, Warn, "Browser", ""))
		}
	}

	// 7c. OpenCode image and local model servers (only for profiles that use them)
	if dockerOK && !d.Local {
		d.localChecks(ctx, add)
	}

	// 8. disk
	free := d.DiskFree(d.Paths.Home)
	if min := d.Cfg.MinFreeDiskGB * 1024; free < min {
		add(Catalogue(protocol.ProblemLowDisk, Error, "Disk",
			fmt.Sprintf("Low disk space: %.1f GB free, %d GB needed", float64(free)/1024, d.Cfg.MinFreeDiskGB)))
	} else {
		add(okCheck("Disk", fmt.Sprintf("%.0f GB free", float64(free)/1024)))
	}

	// 9. agent sign-in
	for _, p := range Profiles(d.Cfg, d.Paths, d.State, d.Now()) {
		switch p.Status {
		case protocol.ProfileReady:
			add(okCheck("Agent "+p.Name, signInText(p)))
		case protocol.ProfileLimitReached:
			c := Catalogue(protocol.ProblemLimitReached, Warn, "Agent "+p.Name, p.Name+" hit its usage limit")
			if p.AvailableInS != nil {
				c.Message += fmt.Sprintf(" and resets in %s", Duration(*p.AvailableInS))
			}
			add(c)
		case protocol.ProfileModelMissing:
			add(Check{Code: "local_model_not_loaded", Name: "Agent " + p.Name, Level: Warn, Message: p.Name + ": the model server does not have the model loaded, so it gets no steps until it is", Fix: "Load the model on the server (the farm's LLM node page, or the server's own app); this clears by itself within about 2 minutes"})
		case protocol.ProfileUnreachable:
			add(Check{Code: "local_model_unreachable", Name: "Agent " + p.Name, Level: Warn, Message: p.Name + ": the local model did not answer, so it gets no steps until it does", Fix: "See the Local model line below, then wait about 2 minutes"})
		default:
			c := Catalogue(protocol.ProblemSignInRequired, Warn, "Agent "+p.Name, p.Name+" is not signed in")
			c.Fix = "Run: farm-node login " + p.Harness
			if p.Local {
				c.Message = p.Name + ": the model server rejected the key"
				c.Fix = "Run: farm-node login " + p.Name
			}
			add(c)
		}
	}

	// 10. service
	if !d.Local && d.Service != nil {
		s := d.Service(ctx)
		switch {
		case s.Running && s.LingerFix != "":
			add(Check{Code: "service_linger", Name: "Service", Level: Warn, Message: "The worker stops when you sign out of this machine and is offline until you sign in again.", Fix: "Run once: " + s.LingerFix})
		case s.Running:
			add(okCheck("Service", "running in the background"))
		case s.Installed:
			add(Check{Code: "service_stopped", Name: "Service", Level: Warn, Message: "The background service is installed but not running.", Fix: "Run: farm-node service start"})
		case d.Cfg.NoService:
			add(okCheck("Service", "none (chosen with --no-service). The worker runs while `farm-node run` is open"))
		default:
			add(Check{Code: "service_missing", Name: "Service", Level: Warn, Message: "No background service. The worker only runs while `farm-node run` is open.", Fix: "Run: farm-node service install"})
		}
	}

	// 11. not root
	if d.Geteuid() == 0 {
		add(Catalogue(protocol.ProblemRunningAsRoot, Error, "User", ""))
	} else {
		add(okCheck("User", "not root"))
	}

	// 12. WSL2 memory
	if mb := d.WSL2MemMB(); mb > 0 && dockerOK {
		cpus, mem := SlotSize(d.State)
		slots := EffectiveSlots(d.Cfg, info, d.State, cpus, mem)
		if need := slots * mem; mb < need {
			add(Check{Code: protocol.ProblemDockerMemoryLow, Name: "WSL2 memory", Level: Warn,
				Message: fmt.Sprintf("WSL2 has %d GB RAM, %s need %d GB.", mb/1024, SlotsText(slots), need/1024),
				Fix:     fmt.Sprintf("Set memory=%dGB in .wslconfig (in your Windows user folder), then run in PowerShell: wsl --shutdown", need/1024+1)})
		} else {
			add(okCheck("WSL2 memory", fmt.Sprintf("%d GB", mb/1024)))
		}
	}
	return r
}

func signInText(p protocol.Profile) string {
	switch p.Auth {
	case protocol.AuthAPIKey:
		return "API key stored; checked when the first task runs"
	case protocol.AuthSubscription:
		return "subscription token stored; checked when the first task runs"
	}
	if p.Local {
		return "local model " + p.Model
	}
	return "ready"
}

func shorten(s string) string {
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Duration renders seconds as "2 h", "45 min" or "30 s".
func Duration(s int) string {
	switch {
	case s >= 3600:
		return fmt.Sprintf("%d h", (s+1800)/3600)
	case s >= 60:
		return fmt.Sprintf("%d min", (s+30)/60)
	}
	return fmt.Sprintf("%d s", s)
}

// SlotsText is "1 slot" or "2 slots".
func SlotsText(n int) string {
	if n == 1 {
		return "1 slot"
	}
	return fmt.Sprintf("%d slots", n)
}

// Problems converts failed checks that carry a code into heartbeat problems.
// Checks without a catalogue entry are skipped except the two extra codes the
// server treats generically.
func (r Report) Problems() []protocol.Problem {
	out := make([]protocol.Problem, 0)
	for _, c := range r.Checks {
		if c.Level == OK || c.Code == "" || c.Code == "server_unreachable" || c.Code == "service_stopped" || c.Code == "service_missing" || c.Code == "service_linger" {
			continue
		}
		out = append(out, protocol.Problem{Code: c.Code, Message: c.Message, Fix: c.Fix, Blocking: c.Blocking})
	}
	return out
}

// Blocking reports whether any problem stops the worker taking tasks.
func (r Report) Blocking() bool {
	for _, c := range r.Checks {
		if c.Blocking && c.Level == Error {
			return true
		}
	}
	return false
}

// Profiles builds the profile list for hello and doctor from config,
// stored credentials and the limit/sign-in flags in state.db.
func Profiles(cfg config.Config, paths config.Paths, st *state.DB, now time.Time) []protocol.Profile {
	names := make([]string, 0, len(cfg.Profiles))
	for n := range cfg.Profiles {
		names = append(names, n)
	}
	sortStrings(names)
	out := make([]protocol.Profile, 0, len(names))
	for _, n := range names {
		p := cfg.Profiles[n]
		if p.Local() && p.Model == "" {
			continue // not usable until it has a model (farm-node doctor says so)
		}
		pr := protocol.Profile{Name: n, Harness: p.Harness, Model: p.Model, Auth: protocol.AuthNone,
			Status: protocol.ProfileReady, MaxConcurrent: cfg.MaxConcurrentFor(n)}
		if st != nil {
			pr.Version = st.Version(p.Harness)
		}
		if p.Local() {
			// ready without a key; no usage limits, no subscription logic
			pr.Local = true
			if st != nil && st.SignInRequired(n) {
				pr.Status = protocol.ProfileSignInRequired
			} else if st != nil && st.Unreachable(n) {
				pr.Status = protocol.ProfileUnreachable
			} else if st != nil && st.ModelMissing(n) {
				pr.Status = protocol.ProfileModelMissing
			}
		} else if p.Harness != protocol.HarnessScript {
			c, ok, _ := config.LoadCredential(paths, p.Harness)
			switch {
			case !ok:
				pr.Status = protocol.ProfileSignInRequired
			case c.Subscription():
				pr.Auth = protocol.AuthSubscription
				pr.MaxConcurrent = 1
			default:
				pr.Auth = protocol.AuthAPIKey
			}
			if ok && st != nil && st.SignInRequired(n) {
				pr.Status = protocol.ProfileSignInRequired
			}
			if st != nil && pr.Auth == protocol.AuthSubscription && pr.Status != protocol.ProfileSignInRequired {
				pr.Limits = st.Limits(n, now).Protocol(now)
			}
			if st != nil && pr.Status == protocol.ProfileReady {
				if until := st.LimitUntil(n); until > now.Unix() {
					pr.Status = protocol.ProfileLimitReached
					s := int(until - now.Unix())
					pr.AvailableInS = &s
				}
			}
		}
		out = append(out, pr)
	}
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// BaseImage is the runner image of the worker: runner.image or the bundled one.
func BaseImage(cfg config.Config) string { return cfg.BaseImage(container.RunnerTag()) }

// OpenCodeImage is the tag of the OpenCode image: on top of the browser image when
// the worker has the browser, else on top of the runner image.
func OpenCodeImage(cfg config.Config) string {
	if cfg.Runner.Browser {
		return container.OpenCodeTag(BrowserImage(cfg))
	}
	return container.OpenCodeTag(BaseImage(cfg))
}

// UsesOpenCode reports whether a profile uses the opencode harness.
func UsesOpenCode(cfg config.Config) bool {
	for _, p := range cfg.Profiles {
		if p.Harness == protocol.HarnessOpenCode {
			return true
		}
	}
	return false
}

// BrowserImage is the tag of the browser image on top of the worker's runner image.
func BrowserImage(cfg config.Config) string { return container.BrowserTag(BaseImage(cfg)) }

// HelloRequest builds the hello the daemon (and doctor) send. browser says the
// worker is set up for the browser and its image exists (capability "browser").
// slots is what to
// put in the request: the worker's own config value (0 = auto) or, for a farm that
// does not answer a slot count, the number computed locally. dockerCPUs and
// dockerMemoryMB are what Docker can give containers (0 = unknown).
func HelloRequest(cfg config.Config, paths config.Paths, st *state.DB, version string, slots, dockerCPUs, dockerMemoryMB int, browser bool, now time.Time) protocol.HelloRequest {
	caps := []string{protocol.CapDocker}
	if cfg.AllowLocalRepos {
		caps = append(caps, protocol.CapLocalRepos)
	}
	if browser { // set up for the browser and its image exists
		caps = append(caps, protocol.CapBrowser)
	}
	return protocol.HelloRequest{OS: runtime.GOOS, Arch: runtime.GOARCH, NodeVersion: version, Cores: runtime.NumCPU(),
		RAMTotalMB: sysinfo.Memory().TotalMB, Slots: slots, Capabilities: caps, Profiles: Profiles(cfg, paths, st, now),
		Revision: protocol.Revision, DockerCPUs: dockerCPUs, DockerMemoryMB: dockerMemoryMB}
}

// SendHello sends the request. A farm older than round 1 answers no slot count
// (0) and takes the number in the request as the total, so when the request left
// the number to the worker (Slots 0), a second hello follows with the number
// computed locally (local). legacy reports that the farm is old; sent is the
// request that was accepted last.
func SendHello(ctx context.Context, c *client.Client, req protocol.HelloRequest, local func() int) (resp protocol.HelloResponse, sent protocol.HelloRequest, legacy bool, err error) {
	resp, err = c.Hello(ctx, req)
	if err != nil {
		return resp, req, false, err
	}
	if resp.Slots > 0 || req.Slots != 0 {
		return resp, req, false, nil
	}
	req.Slots = local()
	resp, err = c.Hello(ctx, req)
	return resp, req, true, err
}
