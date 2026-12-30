package doctor

import (
	"agent-farm/internal/node/limits"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

func fakeDocker(t *testing.T, up bool, imageExists bool) *container.Docker {
	body := "#!/bin/sh\ncase \"$1\" in\n info) echo '{\"NCPU\":8,\"MemTotal\":4294967296,\"ServerVersion\":\"27\"}' ;;\n image) " +
		map[bool]string{true: "exit 0", false: "echo 'No such image' >&2; exit 1"}[imageExists] + " ;;\n *) exit 0;;\nesac\n"
	if !up {
		body = "#!/bin/sh\necho 'Cannot connect to the Docker daemon' >&2\nexit 1\n"
	}
	p := filepath.Join(t.TempDir(), "docker")
	os.WriteFile(p, []byte(body), 0o755)
	return &container.Docker{Bin: p}
}

func deps(t *testing.T, up, img bool) Deps {
	home := t.TempDir()
	paths := config.Paths{Home: home}
	paths.EnsureDirs()
	st, _ := state.Open(paths.StateDB())
	t.Cleanup(func() { st.Close() })
	cfg := config.Default()
	cfg.Name, cfg.Server = "pve", "https://farm.example"
	cfg.Profiles["claude"] = config.Profile{Harness: "claude"}
	return Deps{Paths: paths, Cfg: cfg, SetUp: true, Docker: fakeDocker(t, up, img), Git: &gitx.Git{}, State: st,
		Now: time.Now, RetryDelay: -1, Geteuid: func() int { return 1000 }, DiskFree: func(string) int { return 50000 }, WSL2MemMB: func() int { return 0 }}
}

func find(r Report, name string) *Check {
	for i := range r.Checks {
		if r.Checks[i].Name == name {
			return &r.Checks[i]
		}
	}
	return nil
}

func TestNotSetUp(t *testing.T) {
	r := Run(context.Background(), Deps{SetUp: false})
	if !r.NotSetUp || r.Errors != 1 || !strings.Contains(r.Checks[0].Fix, "farm-node setup --server URL --token reg_...") {
		t.Fatalf("%+v", r)
	}
}

func TestHealthyMachineWarnsOnlyAboutSignIn(t *testing.T) {
	d := deps(t, true, true)
	d.Hello = func(context.Context) (time.Duration, error) { return 42 * time.Millisecond, nil }
	d.Service = func(context.Context) ServiceState { return ServiceState{Installed: true, Running: true} }
	r := Run(context.Background(), d)
	if r.Errors != 0 || r.Warnings != 1 {
		t.Fatalf("%+v", r)
	}
	if c := find(r, "Server"); c == nil || !strings.Contains(c.Message, "42 ms") {
		t.Fatalf("%+v", c)
	}
	c := find(r, "Agent claude")
	if c == nil || c.Level != Warn || c.Code != protocol.ProblemSignInRequired || !strings.Contains(c.Fix, "farm-node login claude") {
		t.Fatalf("%+v", c)
	}
	if r.Blocking() {
		t.Fatal("a missing sign-in does not block")
	}
	ps := r.Problems()
	if len(ps) != 1 || ps[0].Code != protocol.ProblemSignInRequired || ps[0].Blocking {
		t.Fatalf("%+v", ps)
	}
}

func TestServiceThatStopsAtSignOutIsAWarning(t *testing.T) {
	d := deps(t, true, true)
	d.Service = func(context.Context) ServiceState {
		return ServiceState{Installed: true, Running: true, LingerFix: "sudo loginctl enable-linger anna"}
	}
	r := Run(context.Background(), d)
	c := find(r, "Service")
	if c == nil || c.Level != Warn || c.Blocking || c.Code != "service_linger" || !strings.Contains(c.Fix, "sudo loginctl enable-linger anna") {
		t.Fatalf("%+v", c)
	}
	for _, p := range r.Problems() {
		if p.Code == "service_linger" {
			t.Fatal("only the doctor shows it, the server has no such code")
		}
	}
}

func TestEveryProblemUsesTheCatalogue(t *testing.T) {
	d := deps(t, false, false)
	d.Git = &gitx.Git{Bin: "/no/git"}
	d.Geteuid = func() int { return 0 }
	d.DiskFree = func(string) int { return 8000 }
	r := Run(context.Background(), d)
	want := map[string]bool{protocol.ProblemDockerDown: false, protocol.ProblemGitMissing: false, protocol.ProblemLowDisk: false, protocol.ProblemRunningAsRoot: false}
	for _, c := range r.Checks {
		if _, ok := want[c.Code]; ok {
			want[c.Code] = true
			def := protocol.ProblemCatalog[c.Code]
			if !strings.HasPrefix(c.Message, strings.SplitN(def.Message, ":", 2)[0]) || c.Fix != def.Fix || !c.Blocking {
				t.Errorf("%s: %+v differs from the catalogue %+v", c.Code, c, def)
			}
		}
	}
	for code, seen := range want {
		if !seen {
			t.Errorf("missing %s in %+v", code, r.Checks)
		}
	}
	if !r.Blocking() || find(r, "Runner image") != nil {
		t.Fatalf("blocking=%v", r.Blocking())
	}
}

func TestRunnerImageMissingAndKeyRejectedAndUnreachable(t *testing.T) {
	d := deps(t, true, false)
	d.Hello = func(context.Context) (time.Duration, error) {
		return 0, &client.APIError{Status: 401, Code: protocol.ErrUnauthorized}
	}
	r := Run(context.Background(), d)
	if c := find(r, "Runner image"); c == nil || c.Code != protocol.ProblemRunnerImageMissing || c.Fix != "Run: farm-node setup" {
		t.Fatalf("%+v", c)
	}
	if c := find(r, "Server key"); c == nil || c.Code != protocol.ProblemKeyRejected || !strings.Contains(c.Fix, "reg_") {
		t.Fatalf("%+v", c)
	}
	d.Hello = func(context.Context) (time.Duration, error) { return 0, errors.New("dial tcp: connection refused") }
	r = Run(context.Background(), d)
	if !r.ServerUnreachable || !strings.Contains(find(r, "Server").Fix, "Tailscale") {
		t.Fatalf("%+v", r)
	}
}

func TestDockerMemoryAndWSL2(t *testing.T) {
	d := deps(t, true, true)
	d.Cfg.Slots = 3 // 3 x 4096 MB needed, Docker has 4096
	r := Run(context.Background(), d)
	if c := find(r, "Docker memory"); c == nil || c.Level != Warn || c.Code != protocol.ProblemDockerMemoryLow || !strings.Contains(c.Fix, "dashboard") {
		t.Fatalf("%+v", c)
	}
	d.WSL2MemMB = func() int { return 4096 }
	d.Cfg.Slots = 2
	r = Run(context.Background(), d)
	c := find(r, "WSL2 memory")
	if c == nil || !strings.Contains(c.Message, "WSL2 has 4 GB RAM, 2 slots need 8 GB") || !strings.Contains(c.Fix, ".wslconfig") || !strings.Contains(c.Fix, "wsl --shutdown") {
		t.Fatalf("%+v", c)
	}
}

func TestSlotsAuto(t *testing.T) {
	cfg := config.Default()
	if n := Slots(cfg, container.Info{NCPU: 8, MemTotal: 16 << 30}, 2, 4096); n != 4 {
		t.Fatalf("auto %d", n)
	}
	if n := Slots(cfg, container.Info{NCPU: 8, MemTotal: 6 << 30}, 2, 4096); n != 1 {
		t.Fatalf("memory-bound %d", n)
	}
	if n := Slots(cfg, container.Info{NCPU: 1, MemTotal: 1 << 30}, 2, 4096); n != 1 {
		t.Fatalf("at least 1: %d", n)
	}
	cfg.Slots = 5
	if n := Slots(cfg, container.Info{NCPU: 1, MemTotal: 1 << 30}, 2, 4096); n != 5 {
		t.Fatalf("explicit %d", n)
	}
}

func TestProfilesStatus(t *testing.T) {
	d := deps(t, true, true)
	now := time.Now()
	config.SaveCredential(d.Paths, "claude", config.Credential{Kind: config.KindOAuthToken, Value: "tok-123456789"})
	d.Cfg.Profiles["demo"] = config.Profile{Harness: "script", Path: "/x"}
	ps := Profiles(d.Cfg, d.Paths, d.State, now)
	if len(ps) != 2 || ps[0].Name != "claude" || ps[0].Auth != protocol.AuthSubscription || ps[0].MaxConcurrent != 1 || ps[0].Status != protocol.ProfileReady {
		t.Fatalf("%+v", ps)
	}
	if ps[1].Auth != protocol.AuthNone || ps[1].Status != protocol.ProfileReady {
		t.Fatalf("script %+v", ps[1])
	}
	if ps[0].Limits != nil {
		t.Fatalf("nothing known yet: %+v", ps[0].Limits)
	}
	pct := 61.0
	d.State.MergeLimits("claude", limits.Snapshot{Windows: []limits.Window{{Kind: "session", Percent: &pct, ResetsAt: now.Unix() + 600, Seen: now.Unix() - 30}}}, now)
	ps = Profiles(d.Cfg, d.Paths, d.State, now)
	if l := ps[0].Limits; l == nil || len(l.Windows) != 1 || *l.Windows[0].ResetsInS != 600 || l.AgeS < 30 || ps[1].Limits != nil {
		t.Fatalf("%+v", ps[0].Limits)
	}
	d.State.SetLimitUntil("claude", now.Unix()+7200)
	ps = Profiles(d.Cfg, d.Paths, d.State, now)
	if ps[0].Status != protocol.ProfileLimitReached || ps[0].AvailableInS == nil || *ps[0].AvailableInS < 7100 {
		t.Fatalf("%+v", ps[0])
	}
	d.State.SetSignInRequired("claude", true)
	if ps = Profiles(d.Cfg, d.Paths, d.State, now); ps[0].Status != protocol.ProfileSignInRequired {
		t.Fatalf("%+v", ps[0])
	}
}

func TestSlotsText(t *testing.T) {
	if SlotsText(1) != "1 slot" || SlotsText(2) != "2 slots" {
		t.Fatal(SlotsText(1), SlotsText(2))
	}
}

// scriptDocker is a docker stand-in whose `info` and `image inspect` answers are scripted.
func scriptDocker(t *testing.T, body string) *container.Docker {
	t.Helper()
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return &container.Docker{Bin: p}
}

const infoJSON = `echo '{"NCPU":8,"MemTotal":17179869184,"ServerVersion":"27"}'`

// Only "no such image" counts as a missing image; any other Docker error is a Docker problem.
func TestOtherDockerErrorsAreNotAMissingImage(t *testing.T) {
	d := deps(t, true, true)
	d.Docker = scriptDocker(t, "case \"$1\" in info) "+infoJSON+" ;; image) echo 'error during connect: i/o timeout' >&2; exit 1 ;; *) exit 0 ;; esac")
	r := Run(context.Background(), d)
	if find(r, "Runner image") != nil {
		t.Fatalf("a timeout must not be reported as a missing runner image: %+v", r.Checks)
	}
	c := find(r, "Docker image check")
	if c == nil || c.Code != protocol.ProblemDockerDown || !strings.Contains(c.Message, "i/o timeout") || !c.Blocking {
		t.Fatalf("%+v", c)
	}
	for _, p := range r.Problems() {
		if p.Code == protocol.ProblemRunnerImageMissing {
			t.Fatalf("problem list: %+v", r.Problems())
		}
	}
	// "No such image" is still a missing image
	d.Docker = scriptDocker(t, "case \"$1\" in info) "+infoJSON+" ;; image) echo 'Error response from daemon: No such image: x' >&2; exit 1 ;; *) exit 0 ;; esac")
	if c := find(Run(context.Background(), d), "Runner image"); c == nil || c.Code != protocol.ProblemRunnerImageMissing {
		t.Fatalf("%+v", c)
	}
}

// A passing Docker hiccup is not reported: the check is repeated once.
func TestDockerCheckIsRetriedOnce(t *testing.T) {
	d := deps(t, true, true)
	flag := filepath.Join(t.TempDir(), "failed-once")
	d.Docker = scriptDocker(t, "case \"$1\" in info) if [ ! -e '"+flag+"' ]; then touch '"+flag+"'; echo 'Cannot connect' >&2; exit 1; fi; "+infoJSON+" ;; *) exit 0 ;; esac")
	r := Run(context.Background(), d)
	if c := find(r, "Docker"); c == nil || c.Level != OK {
		t.Fatalf("one failure then success must be fine: %+v", r.Checks)
	}
	// two failures in a row are reported
	d.Docker = scriptDocker(t, "case \"$1\" in info) echo 'Cannot connect' >&2; exit 1 ;; *) exit 0 ;; esac")
	if c := find(Run(context.Background(), d), "Docker"); c == nil || c.Code != protocol.ProblemDockerDown {
		t.Fatalf("%+v", c)
	}
	// the same for the image check
	d.Docker = scriptDocker(t, "case \"$1\" in info) "+infoJSON+" ;; image) if [ ! -e '"+flag+".img' ]; then touch '"+flag+".img'; echo 'timeout' >&2; exit 1; fi; exit 0 ;; *) exit 0 ;; esac")
	if c := find(Run(context.Background(), d), "Runner image"); c == nil || c.Level != OK {
		t.Fatalf("%+v", c)
	}
}

func TestEffectiveSlotsPreferWhatTheFarmSent(t *testing.T) {
	d := deps(t, true, true)
	info := container.Info{NCPU: 8, MemTotal: 16 << 30}
	if n := EffectiveSlots(d.Cfg, info, d.State, 2, 4096); n != 4 {
		t.Fatalf("local rule %d", n)
	}
	d.State.Set(state.KeyFarmSlots, "7")
	if n := EffectiveSlots(d.Cfg, info, d.State, 2, 4096); n != 7 {
		t.Fatalf("farm %d", n)
	}
	// the memory check follows the farm's number: Docker has 4 GB for 3 slots of 4 GB
	d.State.Set(state.KeyFarmSlots, "3")
	r := Run(context.Background(), d)
	if c := find(r, "Docker memory"); c == nil || c.Level != Warn || !strings.Contains(c.Message, "3 slots need 12288 MB") || !strings.Contains(c.Fix, "dashboard") {
		t.Fatalf("%+v", c)
	}
}

func TestHelloRequestCarriesRevisionAndDockerNumbers(t *testing.T) {
	d := deps(t, true, true)
	req := HelloRequest(d.Cfg, d.Paths, d.State, "v", 0, 8, 16384, false, time.Now())
	if req.Revision != protocol.Revision || req.DockerCPUs != 8 || req.DockerMemoryMB != 16384 || req.Slots != 0 {
		t.Fatalf("%+v", req)
	}
}

func TestBrowserLineIsOptionalAndTellsHowToAddIt(t *testing.T) {
	d := deps(t, true, true)
	r := Run(context.Background(), d)
	c := find(r, "Browser")
	if c == nil || c.Level != OK || !strings.Contains(c.Message, "farm-node setup --browser") || r.BrowserReady || !r.BrowserChecked {
		t.Fatalf("%+v %+v", c, r)
	}
}

func TestBrowserImagePresentAndMissing(t *testing.T) {
	d := deps(t, true, true)
	d.Cfg.Runner.Browser = true
	r := Run(context.Background(), d)
	if c := find(r, "Browser"); c == nil || c.Level != OK || !strings.Contains(c.Message, "-browser") || !r.BrowserReady {
		t.Fatalf("%+v %+v", c, r)
	}
	if h := HelloRequest(d.Cfg, d.Paths, d.State, "v", 0, 8, 16384, r.BrowserReady, time.Now()); !contains(h.Capabilities, protocol.CapBrowser) {
		t.Errorf("capabilities %v", h.Capabilities)
	}

	d = deps(t, true, false) // no image at all: the runner image is the blocking problem, the browser a warning
	d.Cfg.Runner.Browser = true
	r = Run(context.Background(), d)
	c := find(r, "Browser")
	if c == nil || c.Level != Warn || c.Code != protocol.ProblemBrowserMissing || c.Blocking || r.BrowserReady || !r.BrowserChecked ||
		c.Message != "The browser image is not built. Steps that need a browser go to other workers." || c.Fix != "Run: farm-node setup" {
		t.Fatalf("%+v %+v", c, r)
	}
	found := false
	for _, p := range r.Problems() {
		if p.Code == protocol.ProblemBrowserMissing {
			found = !p.Blocking
		}
	}
	if !found {
		t.Errorf("a non-blocking heartbeat problem: %+v", r.Problems())
	}
}

func TestBrowserIsNotCheckedWhileDockerIsDown(t *testing.T) {
	d := deps(t, false, false)
	d.Cfg.Runner.Browser = true
	r := Run(context.Background(), d)
	if find(r, "Browser") != nil || r.BrowserChecked || r.BrowserReady {
		t.Fatalf("a Docker hiccup must not take the capability away or invent a problem: %+v", r)
	}
}

func TestBrowserImageIsBuiltOnTheWorkersRunnerImage(t *testing.T) {
	cfg := config.Default()
	if BaseImage(cfg) != container.RunnerTag() || BrowserImage(cfg) != container.BrowserTag(container.RunnerTag()) {
		t.Errorf("%s %s", BaseImage(cfg), BrowserImage(cfg))
	}
	cfg.Runner.Image = "mine:1"
	if BaseImage(cfg) != "mine:1" || BrowserImage(cfg) != container.BrowserTag("mine:1") {
		t.Errorf("%s %s", BaseImage(cfg), BrowserImage(cfg))
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestLocalProfileIsReadyWithoutAKeyAndHasNoLimits(t *testing.T) {
	d := deps(t, true, true)
	d.Cfg.Profiles["local"] = config.Profile{Harness: "claude", Endpoint: "http://host.docker.internal:8791", Model: "m1"}
	d.Cfg.Profiles["nomodel"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8791"}
	ps := Profiles(d.Cfg, d.Paths, d.State, time.Now())
	var got *protocol.Profile
	for i, p := range ps {
		if p.Name == "nomodel" {
			t.Error("a local profile without a model is not offered")
		}
		if p.Name == "local" {
			got = &ps[i]
		}
	}
	if got == nil || !got.Local || got.Status != protocol.ProfileReady || got.Auth != protocol.AuthNone || got.Limits != nil || got.MaxConcurrent != 1 || got.Model != "m1" {
		t.Fatalf("%+v", got)
	}
	// a rejected key makes it sign_in_required, and the fix names the profile
	d.State.SetSignInRequired("local", true)
	d.Cfg.Profiles["local"] = config.Profile{Harness: "claude", Endpoint: "http://host.docker.internal:8791", Model: "m1"}
	r := Run(context.Background(), d)
	c := find(r, "Agent local")
	if c == nil || !strings.Contains(c.Fix, "farm-node login local") {
		t.Errorf("%+v", c)
	}
}

func TestProbeParsingAndExplanation(t *testing.T) {
	p := ParseProbe("@@200\n@@curl=0\n{\"data\":[{\"id\":\"a\"},{\"id\":\"b\"},{\"id\":\"bad name\\u001b[31m\"}]}\n\n\n@@extra=404\n")
	if !p.Ran || !p.Reached || p.Status != 200 || len(p.Models) != 2 || p.Extra != 404 {
		t.Fatalf("%+v", p)
	}
	un := ParseProbe("@@000\n@@curl=7\n\ncurl: (7) Failed to connect to host.docker.internal port 8791\x1b[31m\n")
	if strings.Contains(un.Err, "\x1b") || un.Reached || !strings.Contains(un.Err, "Failed to connect") {
		t.Fatalf("%+v", un)
	}
	pr := config.Profile{Harness: "claude", Endpoint: "http://host.docker.internal:8791", Model: "a"}
	if msg, fix, ok := Explain(pr, "local", un, false); ok || !strings.Contains(msg, "Cannot reach") || !strings.Contains(fix, "Docker Desktop") {
		t.Errorf("%q %q", msg, fix)
	}
	if _, fix, ok := Explain(pr, "local", Probe{Reached: true, Status: 401}, false); ok || !strings.Contains(fix, "farm-node login local") {
		t.Errorf("401 without key: %q", fix)
	}
	if msg, _, ok := Explain(pr, "local", Probe{Reached: true, Status: 401}, true); ok || !strings.Contains(msg, "rejected") {
		t.Errorf("401 with key: %q", msg)
	}
	pr.Harness = "codex"
	if msg, fix, ok := Explain(pr, "local", p, false); ok || !strings.Contains(msg, "/v1/responses") || !strings.Contains(fix, "OpenCode or Claude Code") {
		t.Errorf("no responses: %q %q", msg, fix)
	}
	pr.Harness = "claude"
	if msg, fix, ok := Explain(pr, "local", p, false); ok || !strings.Contains(msg, "/v1/messages") || !strings.Contains(fix, "OpenCode") {
		t.Errorf("no messages: %q %q", msg, fix)
	}
	if _, _, ok := Explain(pr, "local", Probe{Reached: true, Status: 403}, true); ok {
		t.Error("403 is not a missing key")
	}
	if Clean("a\x1b[31m b\u202e\n", 50) != "a[31m b" && Clean("a\x1b[31m b\u202e\n", 50) != "a[31m b" {
		t.Errorf("%q", Clean("a\x1b[31m b\u202e\n", 50))
	}
	pr.Harness, pr.Model = "opencode", "zzz"
	if msg, _, ok := Explain(pr, "local", p, false); ok || !strings.Contains(msg, "does not list the model zzz") {
		t.Errorf("unknown model: %q", msg)
	}
	pr.Model = "b"
	if _, _, ok := Explain(pr, "local", p, false); !ok {
		t.Error("a listed model is fine")
	}
}

func TestDoctorChecksALocalModelFromAContainer(t *testing.T) {
	d := deps(t, true, true)
	d.Cfg.Profiles["local"] = config.Profile{Harness: "claude", Endpoint: "http://host.docker.internal:8791", Model: "m1"}
	d.Probe = func(_ context.Context, _ string, _ config.Profile, _ string) Probe { return Probe{Err: "refused"} }
	c := find(Run(context.Background(), d), "Local model local")
	if c == nil || c.Level != Warn || !strings.Contains(c.Message, "Cannot reach http://host.docker.internal:8791") {
		t.Fatalf("%+v", c)
	}
	d.Probe = func(_ context.Context, _ string, _ config.Profile, _ string) Probe {
		return Probe{Reached: true, Status: 200, Models: []string{"m1"}}
	}
	if c := find(Run(context.Background(), d), "Local model local"); c == nil || c.Level != OK {
		t.Fatalf("%+v", c)
	}
	d.Local = true // the daemon's 30 s checks must not start containers
	d.Probe = func(context.Context, string, config.Profile, string) Probe { t.Fatal("probed"); return Probe{} }
	Run(context.Background(), d)
}

func TestUnreachableLocalProfileGetsTheStatusAndRecovers(t *testing.T) {
	d := deps(t, true, true)
	d.Cfg.Profiles["local"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8791", Model: "m1"}
	status := func() string {
		for _, p := range Profiles(d.Cfg, d.Paths, d.State, time.Now()) {
			if p.Name == "local" {
				return p.Status
			}
		}
		return ""
	}
	d.State.SetUnreachable("local", true)
	if status() != protocol.ProfileUnreachable {
		t.Fatalf("status %q", status())
	}
	if c := find(Run(context.Background(), d), "Agent local"); c == nil || c.Level != Warn {
		t.Errorf("doctor says so: %+v", c)
	}
	d.State.SetUnreachable("local", false)
	if status() != protocol.ProfileReady {
		t.Fatalf("status %q", status())
	}
}

func TestMissingModelCheckListsTheServersModels(t *testing.T) {
	d := deps(t, true, true)
	d.Cfg.Profiles["local"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8791"}
	d.Probe = func(context.Context, string, config.Profile, string) Probe {
		return Probe{Ran: true, Reached: true, Status: 200, Models: []string{"qwen3", "llama"}}
	}
	c := find(Run(context.Background(), d), "Local model local")
	if c == nil || c.Level != Warn || !strings.Contains(c.Fix, "qwen3, llama") {
		t.Fatalf("%+v", c)
	}
	d.Probe = func(context.Context, string, config.Profile, string) Probe {
		return Probe{Ran: true, Reached: true, Status: 401}
	}
	if c := find(Run(context.Background(), d), "Local model local"); c == nil || !strings.Contains(c.Fix, "farm-node login local") {
		t.Fatalf("%+v", c)
	}
}

func TestModelMissingIsDecidedOnlyFromAReadableList(t *testing.T) {
	pinned := config.Profile{Harness: "opencode", Endpoint: "http://h:8792", Model: "qwen"}
	auto := config.Profile{Harness: "opencode", Endpoint: "http://h:8792", Model: config.LocalModelAuto}
	list := func(ids ...string) Probe {
		body := ""
		for i, id := range ids {
			if i > 0 {
				body += ","
			}
			body += `{"id":"` + id + `"}`
		}
		return ParseProbe("@@200\n@@curl=0\n{\"data\":[" + body + "]}\n\n\n")
	}
	cases := []struct {
		name string
		p    Probe
		prof config.Profile
		want bool
	}{
		{"pinned and listed", list("qwen", "gemma"), pinned, false},
		{"pinned, another model listed", list("gemma"), pinned, true},
		{"pinned, empty list", list(), pinned, true},
		{"auto, a model listed", list("gemma"), auto, false},
		{"auto, empty list", list(), auto, true},
		{"not reached", ParseProbe("@@000\n@@curl=7\n\ncurl: (7) refused\n"), pinned, false},
		{"unreadable body", ParseProbe("@@200\n@@curl=0\nnot json\n\n\n"), pinned, false},
		{"unreadable body, auto", ParseProbe("@@200\n@@curl=0\nnot json\n\n\n"), auto, false},
		{"another shape", ParseProbe("@@200\n@@curl=0\n{\"models\":[]}\n\n\n"), auto, false},
		{"error status with a list", ParseProbe("@@500\n@@curl=0\n{\"data\":[]}\n\n\n"), auto, false},
		{"401", ParseProbe("@@401\n@@curl=0\n{\"data\":[]}\n\n\n"), pinned, false},
		{"auto, only unplain ids", ParseProbe("@@200\n@@curl=0\n{\"data\":[{\"id\":\"bad name\"}]}\n\n\n"), auto, false},
	}
	for _, c := range cases {
		if got := c.p.Missing(c.prof); got != c.want {
			t.Errorf("%s: Missing = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDownMeansNoAnswerOrAServerError(t *testing.T) {
	for _, c := range []struct {
		out  string
		want bool
	}{
		{"@@000\n@@curl=7\n\ncurl: (7) refused\n", true},
		{"@@503\n@@curl=0\n{\"error\":\"no model loaded\"}\n\n", true},
		{"@@200\n@@curl=0\n{\"data\":[]}\n\n\n", false},
		{"@@401\n@@curl=0\n{}\n\n\n", false},
		{"@@404\n@@curl=0\n{}\n\n\n", false},
	} {
		if got := ParseProbe(c.out).Down(); got != c.want {
			t.Errorf("%q: Down = %v, want %v", c.out, got, c.want)
		}
	}
}

func TestModelMissingProfileGetsTheStatusAndRecovers(t *testing.T) {
	d := deps(t, true, true)
	d.Cfg.Profiles["local"] = config.Profile{Harness: "opencode", Endpoint: "http://host.docker.internal:8792", Model: "qwen"}
	status := func() string {
		for _, p := range Profiles(d.Cfg, d.Paths, d.State, time.Now()) {
			if p.Name == "local" {
				return p.Status
			}
		}
		return ""
	}
	d.State.SetModelMissing("local", true)
	if status() != protocol.ProfileModelMissing {
		t.Fatalf("status %q", status())
	}
	if c := find(Run(context.Background(), d), "Agent local"); c == nil || c.Level != Warn || c.Code != "local_model_not_loaded" {
		t.Errorf("doctor says so: %+v", c)
	}
	d.State.SetUnreachable("local", true) // the server stopped answering: that comes first
	if status() != protocol.ProfileUnreachable {
		t.Fatalf("status %q", status())
	}
	d.State.SetUnreachable("local", false)
	d.State.SetModelMissing("local", false)
	if status() != protocol.ProfileReady {
		t.Fatalf("status %q", status())
	}
}

func TestExplainPinnedModelNotListedNamesTheFix(t *testing.T) {
	p := config.Profile{Harness: "opencode", Endpoint: "http://h:8792", Model: "qwen"}
	empty := ParseProbe("@@200\n@@curl=0\n{\"data\":[]}\n\n\n")
	if msg, fix, ok := Explain(p, "local-qwen", empty, false); ok || !strings.Contains(msg, "lists no model") || !strings.Contains(fix, "LLM node") {
		t.Errorf("empty list: %q %q %v", msg, fix, ok)
	}
	other := ParseProbe("@@200\n@@curl=0\n{\"data\":[{\"id\":\"gemma\"}]}\n\n\n")
	if msg, _, ok := Explain(p, "local-qwen", other, false); ok || !strings.Contains(msg, "does not list the model qwen") {
		t.Errorf("other model: %q %v", msg, ok)
	}
}
