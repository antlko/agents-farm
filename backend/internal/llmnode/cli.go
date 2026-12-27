package llmnode

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// Exit codes.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

// Env is what the commands use from the machine; tests replace it.
type Env struct {
	Getenv     func(string) string
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
	Exe        func() (string, error)
	Now        func() time.Time
	Hostname   func() (string, error)
	Autostart  bool // false: never touch the Startup folder or start a process (tests)
	NewContext func() (context.Context, context.CancelFunc)
}

// DefaultEnv is the real machine.
func DefaultEnv(stdout, stderr io.Writer) Env {
	return Env{Getenv: os.Getenv, Stdin: os.Stdin, Stdout: stdout, Stderr: stderr, Exe: os.Executable, Now: time.Now,
		Hostname: os.Hostname, Autostart: true,
		NewContext: func() (context.Context, context.CancelFunc) {
			return signal.NotifyContext(context.Background(), os.Interrupt)
		}}
}

const usageText = `farm-llm: the model machine program of Agent Farm. It reports the models (and the memory,
when the server says it) of the local model server on this machine to the farm: Strata, Ollama
or any OpenAI-compatible server (LM Studio, llama.cpp, vLLM, Basalt). With Strata and Ollama it
also loads and unloads a model when asked.

Usage:
  farm-llm setup --server URL --token TOKEN   connect this machine (token from the dashboard)
                 [--model-app strata|ollama|openai] [--model-port N]
                                               without them setup looks for the server itself
  farm-llm run                                report to the farm (on Windows setup starts it for you)
  farm-llm check                              test the model server, the farm and sharing, change nothing
  farm-llm status                             show what this node is doing
  farm-llm uninstall                          remove the Windows autostart shortcut and the saved key
  farm-llm version

Every command takes --home DIR (data folder; default %LOCALAPPDATA%\FarmLLM on Windows, ~/.config/farm-llm on Linux, ~/Library/Application Support/farm-llm on macOS).`

type app struct {
	env     Env
	version string
}

// Execute runs one command line and returns the exit code.
func Execute(version string, args []string, env Env) int {
	a := &app{env: env, version: version}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(env.Stdout, usageText)
		return ExitOK
	}
	var err error
	switch args[0] {
	case "setup":
		err = a.setup(args[1:])
	case "run":
		err = a.run(args[1:])
	case "check":
		err = a.check(args[1:])
	case "status":
		err = a.status(args[1:])
	case "uninstall":
		err = a.uninstall(args[1:])
	case "version", "--version":
		fmt.Fprintln(env.Stdout, "farm-llm "+version)
		return ExitOK
	default:
		fmt.Fprintf(env.Stderr, "Unknown command %q.\n\n%s\n", args[0], usageText)
		return ExitUsage
	}
	var ue usageError
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, flag.ErrHelp):
		return ExitOK
	case errors.As(err, &ue):
		fmt.Fprintln(env.Stderr, "Error: "+string(ue))
		return ExitUsage
	}
	fmt.Fprintln(env.Stderr, "Error: "+err.Error())
	return ExitError
}

type usageError string

func (u usageError) Error() string { return string(u) }

func (a *app) flags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.env.Stderr)
	home := fs.String("home", "", "data folder (default %LOCALAPPDATA%\\FarmLLM)")
	return fs, home
}

func (a *app) paths(flagHome string) (Paths, bool, error) {
	h, err := ResolveHome(flagHome, a.env.Getenv)
	if err != nil {
		return Paths{}, false, err
	}
	def, _ := ResolveHome("", func(k string) string {
		if k == HomeEnv {
			return ""
		}
		return a.env.Getenv(k)
	})
	return Paths{Home: h}, h == def, nil
}

func (a *app) printf(f string, args ...any) { fmt.Fprintf(a.env.Stdout, f, args...) }

func checkPort(name string, p int) error {
	if p < 1 || p > 65535 {
		return usageError(fmt.Sprintf("--%s must be a port between 1 and 65535", name))
	}
	return nil
}

func (a *app) setup(args []string) error {
	fs, home := a.flags("setup")
	server := fs.String("server", "", "address of the farm, as the dashboard shows it")
	token := fs.String("token", "", "one-time token from the dashboard")
	name := fs.String("name", "", "name of this machine in the farm (default: the computer name)")
	modelApp := fs.String("model-app", "", "the model server: strata, ollama or openai (any OpenAI-compatible one); default: found by looking")
	modelPort := fs.Int("model-port", 0, "port of the model server on this machine; default: found by looking")
	sharePort := fs.Int("share-port", 0, "port other machines use to reach the model server (default: the model port plus one for Strata, else the model port)")
	shareURL := fs.String("share-url", "", "address other machines use for sharing, when it cannot be found by itself")
	noAuto := fs.Bool("no-autostart", false, "do not start at sign-in")
	noStart := fs.Bool("no-start", false, "do not start it now")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *server == "" || *token == "" {
		return usageError("--server and --token are needed. Create the token in the dashboard: Connect a machine, Only a model.")
	}
	if !strings.HasPrefix(*token, protocol.LLMTokenPrefix) {
		return usageError("The token must start with " + protocol.LLMTokenPrefix + ". A token for a worker (reg_...) does not work here; create one for a model machine.")
	}
	base, err := config.ValidateServerURL(*server)
	if err != nil {
		return usageError(capitalize(err.Error()) + ".")
	}
	if err := checkApp(*modelApp); err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["model-port"] {
		if err := checkPort("model-port", *modelPort); err != nil {
			return err
		}
	}
	if set["share-port"] {
		if err := checkPort("share-port", *sharePort); err != nil {
			return err
		}
	}
	share := ""
	if *shareURL != "" {
		if share, err = ValidateShareURL(*shareURL); err != nil {
			return usageError("--share-url: " + err.Error() + ".")
		}
	}
	p, def, err := a.paths(*home)
	if err != nil {
		return err
	}
	if p.Running(a.env.Now()) {
		return errors.New("farm-llm is running on this machine. Close its window first, then run setup again")
	}
	nm := *name
	if nm == "" {
		h, _ := a.env.Hostname()
		nm = h
	}
	if nm = clean(nm, protocol.LLMNameMaxBytes); nm == "" {
		nm = "llm-pc"
	}
	ctx, cancel := a.env.NewContext()
	defer cancel()
	// the model server is looked for BEFORE the farm is asked: a token works once,
	// so a failure here must not use it up
	a.printf("[1/4] Looking for the model server\n")
	app, mport, err := resolveHost(ctx, *modelApp, *modelPort)
	if err != nil {
		return err
	}
	s := NewHost(app, mport).Snapshot(ctx)
	a.printf("      %s: %s\n", HostName(app), describeHost(app, s, mport))
	if s.State != protocol.HostOK {
		a.printf("      Start it and load a model; the farm shows it when it answers.\n")
	}
	spt := *sharePort
	if spt == 0 {
		spt = shareDefault(app, mport)
	}
	a.printf("[2/4] Registering with %s\n", base)
	resp, err := NewFarm(base, "", a.version).Register(ctx, protocol.LLMRegisterRequest{
		Token: *token, Name: nm, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: a.version})
	if err != nil {
		return registerError(err, base)
	}
	cfg := Config{Server: base, ID: resp.ID, Name: resp.Name, ModelApp: app, ModelPort: mport, SharePort: spt, ShareURL: share}
	if err := p.Save(cfg, resp.NodeKey); err != nil {
		return fmt.Errorf("the farm accepted this machine, but the key could not be saved in %s: %v. The token is used; create a new one in the dashboard and try again", p.Home, err)
	}
	// a new registration is a new node for the farm: its command ids start again,
	// so the ids of the old one must not make the program ignore them
	if err := os.Remove(p.State()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the farm accepted this machine, but the old %s could not be removed: %v. Delete it and run farm-llm run", p.State(), err)
	}
	a.printf("      registered as %q (the key is saved in %s)\n", resp.Name, p.Home)
	exe, exeErr := a.env.Exe()
	lnk := ""
	if sf := StartupFolder(a.env.Getenv); sf != "" {
		lnk = filepath.Join(sf, ShortcutName)
	}
	args2 := RunArgs(p.Home, def)
	a.printf("[3/4] Autostart\n")
	switch {
	case *noAuto:
		a.printf("      skipped (--no-autostart)\n")
		if lnk != "" && a.env.Autostart && runtime.GOOS == "windows" {
			if err := removeShortcuts(lnk); err != nil {
				a.printf("      could not remove the old Startup shortcut: %v\n", err)
			}
		}
	case !a.env.Autostart || runtime.GOOS != "windows":
		a.printf("      none on this system: after a restart, start it with: farm-llm run\n")
	case exeErr != nil || lnk == "":
		a.printf("      skipped: cannot find the program or the Startup folder\n")
	default:
		if err := InstallShortcut(lnk, exe, args2); err != nil {
			a.printf("      could not make the Startup shortcut: %v\n      Start it yourself after sign-in: farm-llm run\n", err)
		} else {
			_ = RemoveShortcut(filepath.Join(filepath.Dir(lnk), LegacyShortcutName)) // else two copies start
			a.printf("      it starts minimized when you sign in (remove with: farm-llm uninstall)\n")
		}
	}
	a.printf("[4/4] Start\n")
	switch {
	case *noStart || !a.env.Autostart || runtime.GOOS != "windows" || exeErr != nil || lnk == "":
		a.printf("      Run it now in this window: farm-llm run\n")
	default:
		if err := StartNow(lnk, exe, args2); err != nil {
			a.printf("      could not start it: %v\n      Run it now in this window: farm-llm run\n", err)
		} else {
			a.printf("      started in a minimized window\n")
		}
	}
	a.printf("Done. Check it with: farm-llm check\n")
	return nil
}

func checkApp(app string) error {
	if app != "" && !protocol.ValidHostKind(app) {
		return usageError("--model-app must be strata, ollama or openai.")
	}
	return nil
}

func registerError(err error, base string) error {
	var ae *APIError
	if errors.As(err, &ae) {
		switch ae.Code {
		case protocol.ErrTokenUsed:
			return errors.New("This token was already used. Create a new one in the dashboard")
		case protocol.ErrTokenExpired:
			return errors.New("This token has expired (they last one hour). Create a new one in the dashboard")
		case protocol.ErrUnauthorized:
			return errors.New("The farm does not know this token. Check it, or create a new one in the dashboard")
		}
		return errors.New(ae.Error())
	}
	return fmt.Errorf("cannot reach the farm at %s: %v", base, err)
}

// removeShortcuts deletes the Startup shortcut and the one an early installer
// script made under another name.
func removeShortcuts(lnk string) error {
	if err := RemoveShortcut(lnk); err != nil {
		return err
	}
	return RemoveShortcut(filepath.Join(filepath.Dir(lnk), LegacyShortcutName))
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Logger writes to the console and to farm-llm.log (cut when it grows past 1 MB).
// The file is written first and in line. A real console is written from its own
// goroutine and a line is dropped when it does not take it: a Windows console
// that is paused (a click in it with QuickEdit on, a stuck window) blocks every
// write, and a log line must never stop the reports.
func (a *app) logger(p Paths) (func(string, ...any), func()) {
	if fi, err := os.Stat(p.Log()); err == nil && fi.Size() > 1<<20 {
		_ = os.Remove(p.Log())
	}
	f, _ := os.OpenFile(p.Log(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	var console io.Writer = a.env.Stdout
	if _, real := a.env.Stdout.(*os.File); real {
		console = newSoftWriter(a.env.Stdout)
	}
	return func(format string, args ...any) {
			line := a.env.Now().Format("2006-01-02 15:04:05 ") + clean(fmt.Sprintf(format, args...), 500) + "\n"
			if f != nil {
				io.WriteString(f, line)
			}
			io.WriteString(console, line)
		}, func() {
			if f != nil {
				f.Close()
			}
		}
}

// softWriter writes to w from its own goroutine and drops what does not fit in
// its queue, so a writer that blocks never blocks the caller.
type softWriter struct{ ch chan string }

func newSoftWriter(w io.Writer) *softWriter {
	s := &softWriter{ch: make(chan string, 64)}
	go func() {
		for line := range s.ch {
			io.WriteString(w, line)
		}
	}()
	return s
}

// Write never blocks.
func (s *softWriter) Write(b []byte) (int, error) {
	select {
	case s.ch <- string(b):
	default:
	}
	return len(b), nil
}

func (a *app) run(args []string) error {
	fs, home := a.flags("run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, _, err := a.paths(*home)
	if err != nil {
		return err
	}
	logf, closeLog := a.logger(p)
	defer closeLog()
	cfg, key, err := p.Load()
	if err != nil {
		logf("cannot start: %v", err)
		return err
	}
	n := NewNode(p, NewHost(cfg.ModelApp, cfg.ModelPort), NewFarm(cfg.Server, key, a.version), NewSharer(cfg.Server, cfg.SharePort, cfg.ShareURL))
	n.Now = a.env.Now
	n.Log = logf
	if a.env.Autostart { // a real run, not a test
		if msg := prepareConsole(); msg != "" {
			logf("%s", msg)
		}
	}
	logf("farm-llm %s: %q reports to %s, %s at 127.0.0.1:%d", a.version, cfg.Name, cfg.Server, HostName(cfg.ModelApp), cfg.ModelPort)
	ctx, cancel := a.env.NewContext()
	defer cancel()
	// the window is minimized and closes when this ends: the reason is kept in the log
	if err := n.Run(ctx); err != nil {
		logf("stopped: %v", err)
		return err
	}
	return nil
}

func (a *app) check(args []string) error {
	fs, home := a.flags("check")
	app := fs.String("model-app", "", "strata, ollama or openai (default: the saved one, else found by looking)")
	port := fs.Int("model-port", 0, "port of the model server (default: the saved one, else found by looking)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkApp(*app); err != nil {
		return err
	}
	p, _, err := a.paths(*home)
	if err != nil {
		return err
	}
	cfg, _, lerr := p.Load()
	if lerr != nil && !errors.Is(lerr, errNotSetUp) {
		return lerr
	}
	wantApp, wantPort := *app, *port
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "model-port" && err == nil {
			err = checkPort("model-port", wantPort)
		}
	})
	if err != nil {
		return err
	}
	if lerr == nil && wantApp == "" && wantPort == 0 {
		wantApp, wantPort = cfg.ModelApp, cfg.ModelPort
	}
	ctx, cancel := a.env.NewContext()
	defer cancel()
	bad := 0
	if lerr != nil {
		a.printf("Farm:     not set up yet (run: farm-llm setup --server URL --token TOKEN)\n")
	} else {
		a.printf("Farm:     %s\n", farmReach(ctx, cfg.Server))
		a.printf("Node:     %q, id %d\n", cfg.Name, cfg.ID)
	}
	kind, mport, rerr := resolveHost(ctx, wantApp, wantPort)
	if rerr != nil {
		bad++
		a.printf("Server:   not found\n          %s\n", rerr.Error())
	} else {
		bad += a.checkHost(ctx, kind, mport)
	}
	if lerr == nil {
		sh := NewSharer(cfg.Server, cfg.SharePort, cfg.ShareURL).Check(ctx, a.env.Now())
		switch {
		case sh.State == protocol.ShareOn:
			a.printf("Sharing:  on at %s\n", sh.URL)
		case sh.URL == "":
			a.printf("Sharing:  address unknown (pass --share-url when you run setup)\n")
		default:
			a.printf("Sharing:  off (nothing answers at %s/v1/models). %s\n", sh.URL, shareHint(cfg.ModelApp))
		}
	}
	if bad > 0 {
		return errors.New("something needs attention (see above)")
	}
	return nil
}

// shareHint is what to do when other machines cannot reach the server.
func shareHint(app string) string {
	fw := "and allow the port in your firewall."
	if runtime.GOOS == "windows" {
		fw = "and allow the port in the Windows firewall."
	}
	switch app {
	case protocol.HostStrata:
		return `Turn on "Share with other devices" in Strata ` + fw
	case protocol.HostOllama:
		return "Start Ollama with OLLAMA_HOST=0.0.0.0 " + fw
	}
	return "Start the server on 0.0.0.0 (all addresses, not only this machine) " + fw
}

// checkHost prints what the model server says and returns 1 when it needs attention.
func (a *app) checkHost(ctx context.Context, kind string, port int) int {
	name := HostName(kind)
	s := NewHost(kind, port).Snapshot(ctx)
	a.printf("%-9s %s\n", name+":", describeHost(kind, s, port))
	if s.State != protocol.HostOK {
		switch s.State {
		case protocol.HostNotRunning:
			a.printf("          Start it. If it uses another port, pass --model-port.\n")
		case protocol.HostNeedsKey:
			a.printf("          It asks for an API key. farm-llm sends none: turn the key off for this machine.\n")
		default:
			a.printf("          Another program may use this port, or this is a version farm-llm has not met.\n")
		}
		return 1
	}
	caps := protocol.LLMCaps(kind)
	if caps.Memory {
		a.printf("Memory:   VRAM %s, RAM %s\n", memText(s.VRAMUsedGB, s.VRAMTotalGB), memText(s.RAMUsedGB, s.RAMTotalGB))
	}
	if len(s.Loaded) == 0 {
		a.printf("Loaded:   nothing\n")
	}
	for _, l := range s.Loaded {
		a.printf("Loaded:   %s%s\n", l.Model, optText(" (", l.Status, ")"))
	}
	if caps.Installed {
		ready := 0
		for _, m := range s.Installed {
			if m.Ready {
				ready++
			}
		}
		a.printf("Models:   %d installed, %d ready to load\n", len(s.Installed), ready)
	}
	return 0
}

func memText(used, total *float64) string {
	switch {
	case used != nil && total != nil:
		return fmt.Sprintf("%.1f of %.1f GB used", *used, *total)
	case total != nil:
		return fmt.Sprintf("%.1f GB total, use unknown", *total)
	case used != nil:
		return fmt.Sprintf("%.1f GB used, total unknown", *used)
	}
	return "not reported by this server"
}

func optText(pre, s, post string) string {
	if s == "" {
		return ""
	}
	return pre + s + post
}

// farmReach says whether the farm's address answers over HTTP (any answer will do).
func farmReach(ctx context.Context, server string) string {
	u, err := url.Parse(server)
	if err != nil {
		return "bad address"
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	hc := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(req)
	if err != nil {
		return server + " does not answer: " + clean(err.Error(), 150)
	}
	resp.Body.Close()
	return server + " answers (the key is checked by the first report, not here)"
}

func (a *app) status(args []string) error {
	fs, home := a.flags("status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, _, err := a.paths(*home)
	if err != nil {
		return err
	}
	cfg, _, err := p.Load()
	if err != nil {
		return err
	}
	a.printf("Node:     %q, id %d, on %s\n", cfg.Name, cfg.ID, cfg.Server)
	if p.Running(a.env.Now()) {
		a.printf("Running:  yes\n")
	} else {
		a.printf("Running:  no (start it with: farm-llm run)\n")
	}
	ctx, cancel := a.env.NewContext()
	defer cancel()
	h := NewHost(cfg.ModelApp, cfg.ModelPort)
	a.printf("%-9s %s\n", HostName(cfg.ModelApp)+":", describeHost(cfg.ModelApp, h.Snapshot(ctx), cfg.ModelPort))
	if c := p.LoadState(); c.ID != 0 {
		a.printf("Command:  %d, %s %s: %s%s\n", c.ID, cmdKind(c.Kind), c.Model, c.State, optText(" (", cleanField(c.Message), ")"))
	} else {
		a.printf("Command:  none yet\n")
	}
	return nil
}

func (a *app) uninstall(args []string) error {
	fs, home := a.flags("uninstall")
	yes := fs.Bool("yes", false, "do not ask")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, _, err := a.paths(*home)
	if err != nil {
		return err
	}
	if p.Running(a.env.Now()) {
		return errors.New("farm-llm is running. Close its window first")
	}
	lnk := ""
	if sf := StartupFolder(a.env.Getenv); sf != "" {
		lnk = filepath.Join(sf, ShortcutName)
	}
	a.printf("This removes the saved key and settings in %s", p.Home)
	if lnk != "" {
		a.printf(" and the Startup shortcut")
	}
	a.printf(".\n")
	if !*yes {
		a.printf("Continue? [y/N] ")
		line, _ := bufio.NewReader(a.env.Stdin).ReadString('\n')
		if l := strings.ToLower(strings.TrimSpace(line)); l != "y" && l != "yes" {
			a.printf("Nothing was changed.\n")
			return nil
		}
	}
	if lnk != "" && a.env.Autostart {
		if err := removeShortcuts(lnk); err != nil {
			return err
		}
	}
	for _, f := range []string{p.Config(), p.Key(), p.State(), p.Lock(), p.Log()} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_ = os.Remove(p.Home) // only when empty
	a.printf("Removed. Also remove this machine in the dashboard (its LLM node page), and delete farm-llm.exe if you no longer want it.\n")
	return nil
}

// cmdKind is the word for a command in status ("load" for a state file from an older version).
func cmdKind(k string) string {
	if k == "" {
		return "load"
	}
	return k
}
