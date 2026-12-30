package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

// fakeDocker writes a shell script that answers like Docker: info works,
// every image exists, everything else succeeds quietly.
func fakeDocker(t *testing.T, mode string) string {
	t.Helper()
	body := `#!/bin/sh
case "$1" in
  info) echo '{"NCPU":8,"MemTotal":8589934592,"ServerVersion":"27.0.0-fake"}' ;;
  image) exit 0 ;;
  ps|images|network) exit 0 ;;
  *) exit 0 ;;
esac
`
	if mode == "down" {
		body = "#!/bin/sh\necho 'Cannot connect to the Docker daemon' >&2\nexit 1\n"
	}
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

type recordExec struct {
	calls []string
	out   map[string]string // command: answer
}

func (r *recordExec) Run(ctx context.Context, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, c)
	return r.out[c], nil
}

type th struct {
	t      *testing.T
	env    *Env
	out    *bytes.Buffer
	errb   *bytes.Buffer
	home   string // user home
	worker string // FARM_NODE_HOME
	envMap map[string]string
	tty    *scriptedTTY
	exec   *recordExec
}

type scriptedTTY struct {
	in  *strings.Reader
	out bytes.Buffer
}

func (s *scriptedTTY) Read(p []byte) (int, error)  { return s.in.Read(p) }
func (s *scriptedTTY) Write(p []byte) (int, error) { return s.out.Write(p) }
func (s *scriptedTTY) Close() error                { return nil }

func newTH(t *testing.T) *th {
	t.Helper()
	h := &th{t: t, out: &bytes.Buffer{}, errb: &bytes.Buffer{}, home: t.TempDir(), exec: &recordExec{}, envMap: map[string]string{"PATH": "/usr/bin:/bin"}}
	h.worker = filepath.Join(h.home, ".farm-node")
	h.env = &Env{
		Version: "0.0.0-test", Stdout: h.out, Stderr: h.errb, Stdin: strings.NewReader(""),
		Getenv:   func(k string) string { return h.envMap[k] },
		UserHome: h.home, Hostname: func() (string, error) { return "My-Host.local", nil },
		Now: func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }, GOOS: "linux", GOARCH: "arm64",
		Euid: func() int { return 1000 }, Exe: func() (string, error) { return "/usr/local/bin/farm-node", nil },
		IsTTY:          func(io.Writer) bool { return false },
		OpenTTY:        func() (io.ReadWriteCloser, error) { return nil, os.ErrNotExist },
		Docker:         &container.Docker{Bin: fakeDocker(t, "up")},
		Git:            func(a string) *gitx.Git { return &gitx.Git{AskPass: a} },
		Exec:           h.exec,
		RunInteractive: func(string, ...string) error { return nil },
	}
	return h
}

func (h *th) ask(answers ...string) {
	h.tty = &scriptedTTY{in: strings.NewReader(strings.Join(answers, "\n") + "\n")}
	h.env.OpenTTY = func() (io.ReadWriteCloser, error) { return h.tty, nil }
}

func (h *th) run(args ...string) int {
	h.out.Reset()
	h.errb.Reset()
	return ExecuteEnv(h.env, append([]string{"--home", h.worker}, args...))
}

func (h *th) script() string {
	p := filepath.Join(h.t.TempDir(), "agent.sh")
	os.WriteFile(p, []byte("#!/bin/sh\necho hi\n"), 0o755)
	return p
}

// setupDone runs a non-interactive setup against the fake server.
func (h *th) setupDone(fake *nodetest.Fake) {
	h.t.Helper()
	code := h.run("setup", "--server", fake.URL, "--token", "reg_good", "--yes", "--no-service",
		"--agents", "demo="+h.script(), "--allow-local-repos", "--runner-image", "my-small-image:1", "--slots", "1")
	if code != 0 {
		h.t.Fatalf("setup exit %d\nstdout:\n%s\nstderr:\n%s", code, h.out, h.errb)
	}
}

func walk(c *cobra.Command, f func(*cobra.Command)) {
	f(c)
	for _, s := range c.Commands() {
		walk(s, f)
	}
}

func TestEveryCommandHasSentenceAndExample(t *testing.T) {
	h := newTH(t)
	a := &app{env: h.env}
	root := a.root()
	n := 0
	walk(root, func(c *cobra.Command) {
		if c == root || c.Hidden {
			return
		}
		n++
		if strings.TrimSpace(c.Short) == "" {
			t.Errorf("%s has no short description", c.CommandPath())
		}
		if !strings.Contains(c.Example, "farm-node") {
			t.Errorf("%s has no example", c.CommandPath())
		}
		var buf bytes.Buffer
		c.SetOut(&buf)
		_ = c.Help()
		if !strings.Contains(buf.String(), "Examples:") {
			t.Errorf("--help of %s shows no Examples section", c.CommandPath())
		}
	})
	if n < 15 {
		t.Fatalf("only %d commands found", n)
	}
	if !strings.Contains(root.Example, "farm-node setup") {
		t.Error("root example")
	}
	for _, want := range []string{"setup", "run", "status", "logs", "doctor", "pause", "resume", "stop", "clean", "set-server", "login", "logout", "service", "uninstall", "version"} {
		if c, _, err := root.Find([]string{want}); err != nil || c.Name() != want {
			t.Errorf("command %q missing", want)
		}
	}
	for _, sub := range []string{"install", "uninstall", "start", "stop", "status"} {
		if c, _, err := root.Find([]string{"service", sub}); err != nil || c.Name() != sub {
			t.Errorf("service %s missing", sub)
		}
	}
}

func TestUnknownCommandSuggestsAndExits2(t *testing.T) {
	h := newTH(t)
	if code := h.run("stauts"); code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	e := h.errb.String()
	if !strings.Contains(e, "Did you mean") || !strings.Contains(e, "status") || !strings.Contains(e, "farm-node --help") {
		t.Fatalf("stderr: %s", e)
	}
	if code := h.run("status", "--nope"); code != ExitUsage || !strings.Contains(h.errb.String(), "farm-node status --help") {
		t.Fatalf("flag error: %d %s", code, h.errb)
	}
}

func TestNotSetUpEverywhere(t *testing.T) {
	h := newTH(t)
	for _, args := range [][]string{{"status"}, {"pause"}, {"resume"}, {"logs", "1"}, {"run"}, {"login", "claude"}, {"clean"}} {
		if code := h.run(args...); code != ExitNotSetUp {
			t.Errorf("%v: exit %d (%s)", args, code, h.errb)
			continue
		}
		e := h.errb.String()
		if !strings.Contains(e, "not set up") || !strings.Contains(e, "farm-node setup --server URL --token reg_...") {
			t.Errorf("%v: stderr lacks the next command: %s", args, e)
		}
	}
	if code := h.run("doctor"); code != ExitNotSetUp || !strings.Contains(h.out.String(), "farm-node setup") {
		t.Errorf("doctor: %d %s", code, h.out)
	}
}

func TestVersionAndAskpass(t *testing.T) {
	h := newTH(t)
	if h.run("version") != 0 || !strings.Contains(h.out.String(), "farm-node 0.0.0-test (linux/arm64)") {
		t.Fatalf("version: %s", h.out)
	}
	h.envMap[gitx.EnvAskpass] = "1"
	h.envMap[gitx.EnvAskpassPass] = "tok-123"
	h.envMap[gitx.EnvAskpassOrigin] = "https://x:443"
	h.out.Reset()
	if code := ExecuteEnv(h.env, []string{"Password for 'https://x': "}); code != 0 || h.out.String() != "tok-123\n" {
		t.Fatalf("askpass: %d %q", code, h.out)
	}
}

func TestColorOnlyWhenTTYAndNoNoColor(t *testing.T) {
	h := newTH(t)
	a := &app{env: h.env}
	if a.colors(h.out).red("x") != "x" {
		t.Fatal("no colour off a terminal")
	}
	h.env.IsTTY = func(io.Writer) bool { return true }
	if a.colors(h.out).red("x") == "x" {
		t.Fatal("colour expected on a terminal")
	}
	h.envMap["NO_COLOR"] = "1"
	if a.colors(h.out).red("x") != "x" {
		t.Fatal("NO_COLOR must turn colour off")
	}
}

func TestSetupNonInteractiveEndToEnd(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)

	cfgBytes, _ := os.ReadFile(filepath.Join(h.worker, "config.yaml"))
	cfg := string(cfgBytes)
	for _, want := range []string{"name: my-host", "slots: 1", "allow_local_repos: true", "image: my-small-image:1", "harness: script", "demo:", "server: " + fake.URL} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config lacks %q:\n%s", want, cfg)
		}
	}
	fi, err := os.Stat(filepath.Join(h.worker, "node.key"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("node.key: %v %v", err, fi)
	}
	key, _ := os.ReadFile(filepath.Join(h.worker, "node.key"))
	if strings.TrimSpace(string(key)) != nodetest.Key {
		t.Fatalf("key %q", key)
	}
	if di, _ := os.Stat(filepath.Join(h.worker, "credentials")); di == nil || di.Mode().Perm() != 0o700 {
		t.Errorf("credentials dir must be 0700: %v", di)
	}
	if len(fake.Registered) != 1 || fake.Registered[0].Name != "my-host" || fake.Registered[0].OS != "linux" {
		t.Fatalf("register request: %+v", fake.Registered)
	}
	if len(fake.Hellos) == 0 {
		t.Error("doctor at the end of setup sends a hello")
	} else if hl := fake.Hellos[0]; hl.Revision != protocol.Revision || hl.Slots != 1 || hl.DockerCPUs != 8 || hl.DockerMemoryMB != 8192 {
		t.Errorf("hello must say the current revision, the configured slots and Docker's numbers: %+v", hl)
	}
	if !strings.Contains(h.out.String(), "Slots are changed on the worker's page in the dashboard.") {
		t.Errorf("setup output must say where slots are changed:\n%s", h.out)
	}
	if !strings.Contains(h.out.String(), "Next: farm-node status") || !strings.Contains(h.out.String(), "[7/7]") {
		t.Errorf("output:\n%s", h.out)
	}

	// Run again without a token: continues, skips registration.
	if code := h.run("setup", "--yes", "--no-service"); code != 0 {
		t.Fatalf("rerun exit %d\n%s\n%s", code, h.out, h.errb)
	}
	if !strings.Contains(h.out.String(), "already registered") || len(fake.Registered) != 1 {
		t.Errorf("rerun must skip registration:\n%s", h.out)
	}
	// A bad token on rerun fails clearly and keeps the old key.
	code := h.run("setup", "--server", fake.URL, "--token", "reg_stale", "--yes", "--no-service")
	if code != ExitError || !strings.Contains(h.errb.String(), "expired") || !strings.Contains(h.errb.String(), "Control room > Connect worker") {
		t.Fatalf("bad token: %d\n%s", code, h.errb)
	}
	if k, _ := os.ReadFile(filepath.Join(h.worker, "node.key")); strings.TrimSpace(string(k)) != nodetest.Key {
		t.Fatal("a failed re-register must not touch the key")
	}
	// status and doctor work now.
	if code := h.run("doctor"); code != 0 && code != ExitAttention {
		t.Fatalf("doctor exit %d\n%s", code, h.out)
	}
	if !strings.Contains(h.out.String(), "answered in") {
		t.Errorf("doctor must test the server and key:\n%s", h.out)
	}
}

func TestSetupNeedsTokenWithoutTerminal(t *testing.T) {
	h := newTH(t)
	code := h.run("setup", "--yes")
	if code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	e := h.errb.String()
	if !strings.Contains(e, "needs the farm address and a one-time token") || !strings.Contains(e, "Control room > Connect worker") || !strings.Contains(e, "farm-node setup --server") {
		t.Fatalf("stderr:\n%s", e)
	}
}

func TestSetupDockerDownKeepsTokenUnused(t *testing.T) {
	h := newTH(t)
	h.env.Docker = &container.Docker{Bin: fakeDocker(t, "down")}
	fake := nodetest.New()
	defer fake.Close()
	code := h.run("setup", "--server", fake.URL, "--token", "reg_good", "--yes")
	e := h.errb.String()
	if code != ExitError || !strings.Contains(e, "Docker is not running.") || !strings.Contains(e, "Start Docker Desktop") || !strings.Contains(e, "farm-node setup") {
		t.Fatalf("exit %d stderr:\n%s", code, e)
	}
	if len(fake.Registered) != 0 {
		t.Fatal("the one-time token must not be used before Docker works")
	}
}

func TestSetupUnreachableServerExit4(t *testing.T) {
	h := newTH(t)
	code := h.run("setup", "--server", "http://127.0.0.1:1", "--token", "reg_good", "--yes")
	if code != ExitUnreachable || !strings.Contains(h.errb.String(), "Cannot reach http://127.0.0.1:1") || !strings.Contains(h.errb.String(), "Tailscale") {
		t.Fatalf("exit %d\n%s", code, h.errb)
	}
}

func TestSetupRejectsPlainHTTPAndBadToken(t *testing.T) {
	h := newTH(t)
	if code := h.run("setup", "--server", "http://farm.example.com", "--token", "reg_x", "--yes"); code != ExitUsage || !strings.Contains(h.errb.String(), "only allowed for localhost") {
		t.Fatalf("plain http: %d %s", code, h.errb)
	}
	if code := h.run("setup", "--server", "https://farm.example.com", "--token", "abc", "--yes"); code != ExitUsage || !strings.Contains(h.errb.String(), "reg_") {
		t.Fatalf("bad token: %d %s", code, h.errb)
	}
	fake := nodetest.New()
	defer fake.Close()
	if code := h.run("setup", "--server", fake.URL, "--token", "reg_good", "--yes", "--agents", "gpt"); code != ExitUsage || !strings.Contains(h.errb.String(), "Use claude, codex") {
		t.Fatalf("bad agent: %d %s", code, h.errb)
	}
	if len(fake.Registered) != 0 {
		t.Fatal("a flag typo must not use up the token")
	}
}

func TestSetupInteractiveReadsTTYNotStdin(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.env.Stdin = strings.NewReader("stdin must never be read\n") // the curl | sh pipe
	// answers: server, token, agents, browser?, sign in claude now?, install service?
	h.ask(fake.URL, "reg_good", "claude", "n", "n", "n")
	code := h.run("setup", "--runner-image", "my-small-image:1")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s\ntty:\n%s", code, h.out, h.errb, h.tty.out.String())
	}
	if len(fake.Registered) != 1 {
		t.Fatalf("registered: %+v", fake.Registered)
	}
	if !strings.Contains(h.tty.out.String(), "One-time token") || !strings.Contains(h.out.String(), "Waiting for you: claude is not signed in. Run: farm-node login claude") {
		t.Errorf("tty:\n%s\nout:\n%s", h.tty.out.String(), h.out)
	}
	if _, err := os.Stat(filepath.Join(h.worker, "credentials", "claude.json")); err == nil {
		t.Error("claude must not be signed in when the user said no")
	}
}

func TestLoginStoresKeyPrivatelyAndNeverPrintsIt(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	secret := "sk-ant-api03-SUPERSECRETVALUE" + strings.Repeat("x", 80)
	h.env.Stdin = strings.NewReader(secret + "\n")
	if code := h.run("login", "claude", "--key-from-stdin"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.errb)
	}
	p := filepath.Join(h.worker, "credentials", "claude.json")
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("credential file: %v %v", err, fi)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), secret) {
		t.Fatal("key not stored")
	}
	if strings.Contains(h.out.String()+h.errb.String(), "SUPERSECRET") {
		t.Fatal("the key was printed")
	}
	if !strings.Contains(h.out.String(), "Next: farm-node doctor") {
		t.Errorf("no next command:\n%s", h.out)
	}
	// logout removes it
	if code := h.run("logout", "claude"); code != 0 {
		t.Fatal("logout")
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("logout must delete the credential")
	}
	// bad agent and no terminal
	if code := h.run("login", "gemini"); code != ExitUsage || !strings.Contains(h.errb.String(), "local model profile") {
		t.Fatalf("bad agent %d %s", code, h.errb)
	}
	if code := h.run("login", "claude"); code != ExitUsage || !strings.Contains(h.errb.String(), "--key-from-stdin") {
		t.Fatalf("no tty: %d %s", code, h.errb)
	}
	h.env.Stdin = strings.NewReader("bad key with spaces\n")
	if code := h.run("login", "claude", "--key-from-stdin"); code != ExitUsage {
		t.Fatalf("spaces: %d", code)
	}
}

func TestLoginStdinJoinsWrappedValueAndChecksPlausibility(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	whole := "sk-ant-api03-" + strings.Repeat("Ab1_-", 20)
	h.env.Stdin = strings.NewReader(whole[:79] + "\n" + whole[79:] + "\n")
	if code := h.run("login", "claude", "--key-from-stdin"); code != 0 {
		t.Fatalf("wrapped: %d %s", code, h.errb)
	}
	c, _, _ := config.LoadCredential(config.Paths{Home: h.worker}, "claude")
	if c.Value != whole {
		t.Fatalf("stored %d chars, want %d", len(c.Value), len(whole))
	}
	h.run("logout", "claude")
	// first line only: refused with an explanation
	h.errb.Reset()
	h.env.Stdin = strings.NewReader(whole[:79] + "\n")
	if code := h.run("login", "claude", "--key-from-stdin"); code != ExitUsage || !strings.Contains(h.errb.String(), "cut off") || !strings.Contains(h.errb.String(), "--accept-unusual-key") {
		t.Fatalf("short: %d %s", code, h.errb)
	}
	if _, ok, _ := config.LoadCredential(config.Paths{Home: h.worker}, "claude"); ok {
		t.Fatal("a cut-off value must not be stored")
	}
	h.env.Stdin = strings.NewReader("whatever-this-is-12345\n")
	if code := h.run("login", "claude", "--key-from-stdin", "--accept-unusual-key"); code != 0 {
		t.Fatalf("override: %d %s", code, h.errb)
	}
	if !strings.Contains(h.out.String(), "checked when the first task runs") {
		t.Errorf("wording:\n%s", h.out)
	}
}

func TestLoginInteractiveAsksAgainForCutOffToken(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	whole := "sk-ant-oat01-" + strings.Repeat("z", 100)
	answers := []string{whole[:79], whole}
	h.env.ReadSecret = func(io.ReadWriteCloser) (string, error) { a := answers[0]; answers = answers[1:]; return a, nil }
	h.ask("2", "yes")
	if code := h.run("login", "claude"); code != 0 {
		t.Fatalf("exit %d %s%s", code, h.out, h.errb)
	}
	c, _, _ := config.LoadCredential(config.Paths{Home: h.worker}, "claude")
	if c.Value != whole || !strings.Contains(h.tty.out.String(), "cut off") {
		t.Fatalf("value %d chars; tty:\n%s", len(c.Value), h.tty.out.String())
	}
}

func TestLoginSubscriptionNeedsTypedYes(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	h.env.ReadSecret = func(io.ReadWriteCloser) (string, error) { return "sk-ant-oat01-" + strings.Repeat("a", 90) + "\n", nil }
	h.ask("2", "no")
	if code := h.run("login", "claude"); code == 0 {
		t.Fatal("must stop without a typed yes")
	}
	if !strings.Contains(h.tty.out.String(), "NOT settled") {
		t.Errorf("notice not shown:\n%s", h.tty.out.String())
	}
	if _, err := os.Stat(filepath.Join(h.worker, "credentials", "claude.json")); err == nil {
		t.Fatal("nothing may be stored without yes")
	}
	h.ask("2", "yes")
	if code := h.run("login", "claude"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.errb)
	}
	c, ok, _ := config.LoadCredential(config.Paths{Home: h.worker}, "claude")
	if !ok || c.Kind != config.KindOAuthToken || !c.Subscription() {
		t.Fatalf("credential %+v", c)
	}
	if !strings.Contains(h.out.String(), "one step at a time") {
		t.Errorf("concurrency note:\n%s", h.out)
	}
}

func TestLoginOption1WithSubscriptionTokenGoesThroughNotice(t *testing.T) {
	tok := "sk-ant-oat01-" + strings.Repeat("a", 90)
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	pasted := []string{tok}
	h.env.ReadSecret = func(io.ReadWriteCloser) (string, error) { a := pasted[0]; pasted = pasted[1:]; return a, nil }
	h.ask("1", "yes")
	if code := h.run("login", "claude"); code != 0 {
		t.Fatalf("exit %d %s%s", code, h.out, h.errb)
	}
	if !strings.Contains(h.tty.out.String(), "NOT settled") || !strings.Contains(h.tty.out.String(), "subscription token") {
		t.Errorf("explanation or notice missing:\n%s", h.tty.out.String())
	}
	c, _, _ := config.LoadCredential(config.Paths{Home: h.worker}, "claude")
	if c.Kind != config.KindOAuthToken || c.Value != tok {
		t.Fatalf("credential %+v", c)
	}
	if !strings.Contains(h.out.String(), "one step at a time") {
		t.Errorf("concurrency note:\n%s", h.out)
	}
}

func TestLoginOption1NoThenAPIKeyStoresKey(t *testing.T) {
	tok := "sk-ant-oat01-" + strings.Repeat("a", 90)
	key := "sk-ant-api03-" + strings.Repeat("b", 90)
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	pasted := []string{tok, key}
	h.env.ReadSecret = func(io.ReadWriteCloser) (string, error) { a := pasted[0]; pasted = pasted[1:]; return a, nil }
	h.ask("1", "no")
	if code := h.run("login", "claude"); code != 0 {
		t.Fatalf("exit %d %s%s", code, h.out, h.errb)
	}
	c, _, _ := config.LoadCredential(config.Paths{Home: h.worker}, "claude")
	if c.Kind != config.KindAPIKey || c.Value != key {
		t.Fatalf("credential %+v", c)
	}
}

func TestLoginOption2WithAPIKeyStoresAPIKey(t *testing.T) {
	key := "sk-ant-api03-" + strings.Repeat("b", 90)
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	h.env.ReadSecret = func(io.ReadWriteCloser) (string, error) { return key, nil }
	h.ask("2", "yes")
	if code := h.run("login", "claude"); code != 0 {
		t.Fatalf("exit %d %s%s", code, h.out, h.errb)
	}
	c, _, _ := config.LoadCredential(config.Paths{Home: h.worker}, "claude")
	if c.Kind != config.KindAPIKey || c.Value != key || !strings.Contains(h.tty.out.String(), "is an API key") {
		t.Fatalf("credential %+v\n%s", c, h.tty.out.String())
	}
}

func TestLoginStdinRefusesSubscriptionToken(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	h.env.Stdin = strings.NewReader("sk-ant-oat01-" + strings.Repeat("a", 90) + "\n")
	if code := h.run("login", "claude", "--key-from-stdin", "--accept-unusual-key"); code != ExitUsage ||
		!strings.Contains(h.errb.String(), "option 2") {
		t.Fatalf("exit %d %s", code, h.errb)
	}
	if _, err := os.Stat(filepath.Join(h.worker, "credentials", "claude.json")); err == nil {
		t.Fatal("nothing may be stored")
	}
}

func TestCodexLoginArgsMountOnlyItsHome(t *testing.T) {
	args := strings.Join(codexLoginArgs("img:1", "/h/.farm-node/credentials/codex-home", 501, 20), " ")
	if !strings.Contains(args, "-v /h/.farm-node/credentials/codex-home:/farm/codex-home") || strings.Count(args, "-v ") != 1 ||
		!strings.Contains(args, "codex login --device-auth") || strings.Contains(args, "docker.sock") {
		t.Fatalf("args: %s", args)
	}
}

func TestPauseResumeStop(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	if code := h.run("pause"); code != 0 || !strings.Contains(h.out.String(), "farm-node resume") {
		t.Fatalf("pause: %d %s", code, h.out)
	}
	st, _ := state.Open(filepath.Join(h.worker, "state.db"))
	if !st.PausedByMachine() {
		t.Fatal("flag not set")
	}
	st.SaveSnapshot(state.Snapshot{PausedDashboard: true})
	st.Close()
	if code := h.run("resume"); code != 0 || !strings.Contains(h.out.String(), "still paused from the dashboard") {
		t.Fatalf("resume: %d %s", code, h.out)
	}
	if code := h.run("stop", "127"); code != ExitError || !strings.Contains(h.errb.String(), "not running on this worker") || !strings.Contains(h.errb.String(), "farm-node status") {
		t.Fatalf("stop: %d %s", code, h.errb)
	}
	if code := h.run("stop", "abc"); code != ExitUsage {
		t.Fatalf("stop abc: %d", code)
	}
}

func TestLogsPrintsLatestStep(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	lp := filepath.Join(h.worker, "logs", "steps", "9-1.log")
	os.WriteFile(lp, []byte("line a\nline b\n"), 0o600)
	st, _ := state.Open(filepath.Join(h.worker, "state.db"))
	st.PutStep(state.Step{StepID: 9, Attempt: 1, TaskID: 127, StepName: "Tests", LogPath: lp, StartedUnix: 1, FinishedUnix: 2, Status: state.StatusDone})
	st.Close()
	if code := h.run("logs", "127"); code != 0 || h.out.String() != "line a\nline b\n" {
		t.Fatalf("logs: %d %q", code, h.out)
	}
	if code := h.run("logs", "128"); code != ExitError || !strings.Contains(h.errb.String(), "no log for task 128") || !strings.Contains(h.errb.String(), "farm-node status") {
		t.Fatalf("missing: %d %s", code, h.errb)
	}
}

func TestSetServerValidatesAndSaves(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	if code := h.run("set-server", "http://farm.example.com"); code != ExitUsage || !strings.Contains(h.errb.String(), "localhost") {
		t.Fatalf("plain http: %d %s", code, h.errb)
	}
	if code := h.run("set-server", "https://farm2.example.ts.net/"); code != 0 {
		t.Fatalf("exit %d %s %s", code, h.out, h.errb)
	}
	cfg, _ := config.Load(config.Paths{Home: h.worker})
	if cfg.Server != "https://farm2.example.ts.net" {
		t.Fatalf("server %q", cfg.Server)
	}
	if !strings.Contains(h.out.String(), "Next: farm-node doctor") {
		t.Errorf("no next:\n%s", h.out)
	}
}

func TestServicePrintChangesNothing(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	if code := h.run("service", "install", "--print"); code != 0 {
		t.Fatalf("exit %d %s", code, h.errb)
	}
	o := h.out.String()
	for _, want := range []string{"systemd/user/farm-node.service", "ExecStart=", "Environment=\"PATH=/usr/bin:/bin\"", "systemctl --user enable --now", "Nothing was changed"} {
		if !strings.Contains(o, want) {
			t.Errorf("print lacks %q:\n%s", want, o)
		}
	}
	if len(h.exec.calls) != 0 {
		t.Fatalf("--print must not run anything: %v", h.exec.calls)
	}
	if _, err := os.Stat(filepath.Join(h.home, ".config")); err == nil {
		t.Fatal("--print must not write files")
	}
	if code := h.run("service", "start"); code != ExitError || !strings.Contains(h.errb.String(), "not installed") || !strings.Contains(h.errb.String(), "farm-node service install") {
		t.Fatalf("start without install: %d %s", code, h.errb)
	}
	if code := h.run("service", "status"); code != ExitError {
		t.Fatalf("status exit %d", code)
	}
}

func TestServiceInstallAndStartTurnLingeringOn(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	h.envMap["USER"] = "anna"
	h.exec.out = map[string]string{"loginctl show-user anna --property=Linger": "Linger=no", "systemctl --user is-active farm-node.service": "active"}
	for _, sub := range []string{"install", "start"} {
		h.exec.calls = nil
		if code := h.run("service", sub); code != 0 {
			t.Fatalf("%s: exit %d %s", sub, code, h.errb)
		}
		if !strings.Contains(strings.Join(h.exec.calls, "\n"), "loginctl --no-ask-password enable-linger anna") {
			t.Errorf("%s did not turn lingering on: %v", sub, h.exec.calls)
		}
		if !strings.Contains(h.out.String(), "sudo loginctl enable-linger anna") {
			t.Errorf("%s: still off, the output must say what to run:\n%s", sub, h.out)
		}
	}
	h.run("doctor")
	if !strings.Contains(h.out.String(), "stops when you sign out") {
		t.Errorf("the doctor must warn:\n%s", h.out)
	}
	if h.run("service", "install", "--print"); !strings.Contains(h.out.String(), "loginctl enable-linger anna") {
		t.Errorf("--print lacks the command:\n%s", h.out)
	}
}

func TestCleanNeedsConfirmationOrYes(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	dir := filepath.Join(h.worker, "work", "step-1-1", "repo")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "big"), make([]byte, 3<<20), 0o644)
	if code := h.run("clean"); code != ExitUsage || !strings.Contains(h.errb.String(), "farm-node clean --yes") {
		t.Fatalf("no tty: %d %s", code, h.errb)
	}
	if !strings.Contains(h.out.String(), "This frees 3 MB") || !strings.Contains(h.out.String(), "step-1-1") {
		t.Fatalf("the plan must be shown first:\n%s", h.out)
	}
	h.ask("n")
	if code := h.run("clean"); code != 0 || !strings.Contains(h.out.String(), "Nothing deleted") {
		t.Fatalf("declined: %d %s", code, h.out)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("declined clean must keep files")
	}
	h.env.OpenTTY = func() (io.ReadWriteCloser, error) { return nil, os.ErrNotExist }
	if code := h.run("clean", "--yes"); code != 0 || !strings.Contains(h.out.String(), "Freed 3 MB") {
		t.Fatalf("yes: %d %s", code, h.out)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("folder must be gone")
	}
}

func TestStatusJSONAndNotRunning(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	h.setupDone(fake)
	code := h.run("status")
	if code != ExitAttention || !strings.Contains(h.out.String(), "not running") || !strings.Contains(h.out.String(), "farm-node service start") {
		t.Fatalf("exit %d\n%s", code, h.out)
	}
	code = h.run("status", "--json")
	var v map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &v); err != nil || v["running"] != false {
		t.Fatalf("json: %v\n%s", err, h.out)
	}
}

func TestSetupSlotsFlagIsOnlyAStartingValue(t *testing.T) {
	h := newTH(t)
	if code := h.run("setup", "--help"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	help := strings.Join(strings.Fields(h.out.String()), " ")
	if !strings.Contains(help, "starting number") || !strings.Contains(help, "Slots are changed on the worker's page in the dashboard") {
		t.Errorf("--slots help:\n%s", h.out)
	}
}
