package llmnode

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/protocol"
)

type cliRig struct {
	*rig
	out, errb bytes.Buffer
	stdin     string
}

func newCLI(t *testing.T) *cliRig {
	return &cliRig{rig: newRig(t)}
}

func (c *cliRig) exec(args ...string) int {
	c.out.Reset()
	c.errb.Reset()
	env := Env{
		Getenv: func(string) string { return "" }, Stdin: strings.NewReader(c.stdin), Stdout: &c.out, Stderr: &c.errb,
		Exe: func() (string, error) { return filepath.Join(c.home, "farm-llm.exe"), nil }, Now: time.Now,
		Hostname: func() (string, error) { return "gaming-pc", nil }, Autostart: false,
		NewContext: func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 20*time.Second)
		},
	}
	return Execute("v-test", args, env)
}

func (c *cliRig) setup(extra ...string) int {
	args := []string{"setup", "--home", c.home, "--server", c.farm.srv.URL, "--token", "lreg_abc", "--model-port", strconv.Itoa(c.strata.port())}
	return c.exec(append(args, extra...)...)
}

func TestSetupRegistersAndSavesTheKey(t *testing.T) {
	c := newCLI(t)
	if code := c.setup("--share-url", "http://192.168.1.5:8792/v1"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, c.out.String(), c.errb.String())
	}
	p := Paths{Home: c.home}
	cfg, key, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	if key != c.farm.key || cfg.ID != 7 || cfg.Name != "gaming-pc" || cfg.ModelPort != c.strata.port() || cfg.ShareURL != "http://192.168.1.5:8792" {
		t.Errorf("%+v %q", cfg, key)
	}
	if strings.Contains(c.out.String()+c.errb.String(), c.farm.key) {
		t.Error("the key must never be printed")
	}
	if b, _ := os.ReadFile(p.Config()); strings.Contains(string(b), c.farm.key) {
		t.Error("the key belongs in node.key only")
	}
	if !strings.Contains(c.out.String(), "Strata: running") {
		t.Errorf("setup tells what it found: %s", c.out.String())
	}
}

func TestSetupErrorsAreClear(t *testing.T) {
	c := newCLI(t)
	if code := c.exec("setup", "--home", c.home); code != ExitUsage || !strings.Contains(c.errb.String(), "--server and --token") {
		t.Errorf("%d %s", code, c.errb.String())
	}
	if code := c.exec("setup", "--home", c.home, "--server", c.farm.srv.URL, "--token", "reg_workertoken"); code != ExitUsage || !strings.Contains(c.errb.String(), "lreg_") {
		t.Errorf("a worker token: %d %s", code, c.errb.String())
	}
	if code := c.exec("setup", "--home", c.home, "--server", "http://farm.example.com", "--token", "lreg_x"); code != ExitUsage || !strings.Contains(c.errb.String(), "https") {
		t.Errorf("plain http to a remote farm: %d %s", code, c.errb.String())
	}
	if code := c.setup("--model-port", "0"); code != ExitUsage {
		t.Errorf("port: %d", code)
	}
	if code := c.setup("--share-url", "ftp://x"); code != ExitUsage {
		t.Errorf("share url: %d", code)
	}
	c.farm.mu.Lock()
	c.farm.regErr = "token_used"
	c.farm.mu.Unlock()
	if code := c.setup(); code != ExitError || !strings.Contains(c.errb.String(), "already used") {
		t.Errorf("%d %s", code, c.errb.String())
	}
	c.farm.mu.Lock()
	c.farm.regErr = "token_expired"
	c.farm.mu.Unlock()
	if code := c.setup(); code != ExitError || !strings.Contains(c.errb.String(), "expired") {
		t.Errorf("%d %s", code, c.errb.String())
	}
	if _, _, err := (Paths{Home: c.home}).Load(); err == nil {
		t.Error("nothing is saved when registration fails")
	}
	c.farm.srv.Close()
	if code := c.setup(); code != ExitError || !strings.Contains(c.errb.String(), "cannot reach the farm") {
		t.Errorf("%d %s", code, c.errb.String())
	}
}

func TestCheckAndStatus(t *testing.T) {
	c := newCLI(t)
	if code := c.exec("check", "--home", c.home, "--model-port", strconv.Itoa(c.strata.port())); code != 0 {
		t.Fatalf("check before setup works on Strata alone: %d %s%s", code, c.out.String(), c.errb.String())
	}
	for _, want := range []string{"not set up yet", "Strata:   running", "VRAM 9.5 of 12.0 GB", "RAM 20.2 of 32.0 GB", "Loaded:   qwen3-coder (ready)", "3 installed, 2 ready"} {
		if !strings.Contains(c.out.String(), want) {
			t.Errorf("check misses %q:\n%s", want, c.out.String())
		}
	}
	if c.setup("--share-url", c.strata.srv.URL) != 0 {
		t.Fatal(c.errb.String())
	}
	if code := c.exec("check", "--home", c.home); code != 0 || !strings.Contains(c.out.String(), "Sharing:  on at "+c.strata.srv.URL) || !strings.Contains(c.out.String(), "answers") {
		t.Errorf("%d\n%s%s", code, c.out.String(), c.errb.String())
	}
	if code := c.exec("status", "--home", c.home); code != 0 || !strings.Contains(c.out.String(), `"gaming-pc", id 7`) || !strings.Contains(c.out.String(), "Running:  no") || !strings.Contains(c.out.String(), "Command:  none yet") {
		t.Errorf("%d\n%s", code, c.out.String())
	}
	c.strata.srv.Close()
	if code := c.exec("check", "--home", c.home); code != ExitError || !strings.Contains(c.out.String(), "not running") {
		t.Errorf("a missing Strata is a problem: %d\n%s", code, c.out.String())
	}
}

func TestCheckSaysWhenSharingIsOff(t *testing.T) {
	c := newCLI(t)
	if c.setup("--share-url", "http://127.0.0.1:1") != 0 {
		t.Fatal(c.errb.String())
	}
	c.exec("check", "--home", c.home)
	if !strings.Contains(c.out.String(), "Sharing:  off") || !strings.Contains(c.out.String(), "firewall") {
		t.Errorf("%s", c.out.String())
	}
}

func TestRunNeedsSetupAndStopsOnARevokedKey(t *testing.T) {
	c := newCLI(t)
	if code := c.exec("run", "--home", c.home); code != ExitError || !strings.Contains(c.errb.String(), "not set up") {
		t.Errorf("%d %s", code, c.errb.String())
	}
	if c.setup() != 0 {
		t.Fatal(c.errb.String())
	}
	c.farm.mu.Lock()
	c.farm.key = protocol.LLMKeyPrefix + "rotated"
	c.farm.mu.Unlock()
	if code := c.exec("run", "--home", c.home); code != ExitError || !strings.Contains(c.errb.String(), "no longer accepts") {
		t.Errorf("%d %s", code, c.errb.String())
	}
	if _, err := os.Stat((Paths{Home: c.home}).Lock()); !os.IsNotExist(err) {
		t.Error("lock left behind")
	}
}

func TestUninstallAsksAndRemoves(t *testing.T) {
	c := newCLI(t)
	if c.setup() != 0 {
		t.Fatal(c.errb.String())
	}
	c.stdin = "n\n"
	if code := c.exec("uninstall", "--home", c.home); code != 0 || !strings.Contains(c.out.String(), "Nothing was changed") {
		t.Errorf("%d %s", code, c.out.String())
	}
	if _, _, err := (Paths{Home: c.home}).Load(); err != nil {
		t.Errorf("declined: still set up: %v", err)
	}
	c.stdin = "y\n"
	if code := c.exec("uninstall", "--home", c.home); code != 0 {
		t.Fatalf("%d %s", code, c.errb.String())
	}
	if _, _, err := (Paths{Home: c.home}).Load(); err == nil {
		t.Error("the key must be gone")
	}
	if _, err := os.Stat(filepath.Join(c.home, "node.key")); !os.IsNotExist(err) {
		t.Error("node.key remains")
	}
}

func TestVersionHelpAndUnknown(t *testing.T) {
	c := newCLI(t)
	if code := c.exec("version"); code != 0 || strings.TrimSpace(c.out.String()) != "farm-llm v-test" {
		t.Errorf("%d %q", code, c.out.String())
	}
	if code := c.exec(); code != 0 || !strings.Contains(c.out.String(), "farm-llm setup") {
		t.Errorf("%d", code)
	}
	if code := c.exec("frobnicate"); code != ExitUsage {
		t.Errorf("%d", code)
	}
}

func TestRunArgsAndStartupFolder(t *testing.T) {
	if got := RunArgs(`C:\x`, true); got != "run" {
		t.Error(got)
	}
	if got := RunArgs(`D:\my data\farm`, false); got != `run --home "D:\my data\farm"` {
		t.Error(got)
	}
	got := StartupFolder(func(k string) string {
		if k == "APPDATA" {
			return "base"
		}
		return ""
	})
	if !strings.HasSuffix(filepath.ToSlash(got), "Microsoft/Windows/Start Menu/Programs/Startup") {
		t.Error(got)
	}
	if StartupFolder(func(string) string { return "" }) != "" {
		t.Error("no APPDATA, no folder")
	}
	// the scripts take every path from the environment, never from their text
	for _, s := range []string{shortcutScript, startScript} {
		if strings.Contains(s, `C:\`) || !strings.Contains(s, "$env:FARM_LLM_") {
			t.Errorf("script: %s", s)
		}
	}
}

func TestHomeResolution(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if h, _ := ResolveHome("rel", get(nil)); !filepath.IsAbs(h) {
		t.Error(h)
	}
	if h, _ := ResolveHome("", get(map[string]string{HomeEnv: "/tmp/x"})); h != "/tmp/x" && !strings.HasSuffix(filepath.ToSlash(h), "tmp/x") {
		t.Error(h)
	}
}

func TestSetupResetsTheCommandState(t *testing.T) {
	c := newCLI(t)
	p := Paths{Home: c.home}
	p.SaveState(CmdState{ID: 99, Kind: protocol.LLMCommandLoad, Model: "m", State: protocol.LLMCmdDone})
	if c.setup() != 0 {
		t.Fatal(c.errb.String())
	}
	if st := p.LoadState(); st.ID != 0 {
		t.Errorf("a re-registered node starts with command ids from the beginning: %+v", st)
	}
}

func TestRunWritesTheReasonItStoppedToTheLog(t *testing.T) {
	c := newCLI(t)
	if c.setup() != 0 {
		t.Fatal(c.errb.String())
	}
	c.farm.mu.Lock()
	c.farm.key = protocol.LLMKeyPrefix + "rotated"
	c.farm.mu.Unlock()
	c.exec("run", "--home", c.home)
	if b, _ := os.ReadFile(filepath.Join(c.home, "farm-llm.log")); !strings.Contains(string(b), "no longer accepts") {
		t.Errorf("revoked key not in the log: %q", b)
	}
	p := Paths{Home: c.home}
	p.AcquireLock(time.Now())
	defer p.ReleaseLock()
	c.exec("run", "--home", c.home)
	if b, _ := os.ReadFile(filepath.Join(c.home, "farm-llm.log")); !strings.Contains(string(b), "already running") {
		t.Errorf("already running not in the log: %q", b)
	}
}
