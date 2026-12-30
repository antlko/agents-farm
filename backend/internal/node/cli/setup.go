package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

type setupOpts struct {
	server, token, name, slots, agents, runnerImage string
	yes, noService, allowLocal                      bool
	browser, noBrowser                              bool
	minFree                                         int
	// a model served on a URL (see "Local model" in the help)
	localURL, localHarness, localModel, localName string
	localContext                                  int
}

// localName default and the harness choices of a local model.
const defaultLocalName = "local"

var localHarnesses = []string{protocol.HarnessOpenCode, protocol.HarnessClaude, protocol.HarnessCodex}

func (a *app) cmdSetup() *cobra.Command {
	o := &setupOpts{}
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Connect this machine to a farm and get it ready (safe to run again)",
		Long: `Set this machine up as a worker. It checks Docker and git, registers with the farm using the
one-time token from the dashboard, chooses the agents, builds the runner image, signs the agents in,
installs the background service and runs "doctor" at the end.

It is safe to run again: every step notices what is already done and continues where it stopped.
Run it again with a new token to reconnect after the worker was removed in the dashboard.

Questions are asked on the terminal (/dev/tty), so "curl ... | sh" works. For no questions at all
use --yes with the flags below; then agents are not signed in (do that later with: farm-node login).

Agents: claude, codex, opencode, or NAME=/absolute/path/to/script for the script harness (used in tests).
Separate several with commas: --agents claude,opencode. Run it again to add one later (--agents codex);
the agents that are there stay. opencode runs on your own model server: setup asks for its address, or
give it with --local-url (the profile is then named opencode). Steps on a model machine need no address.

Browser: agents need Chromium to look at a web page and take screenshots. The first setup asks whether to
add it (one more image on top of the runner image, about 1.1 GB, once). With --yes the first setup adds
it too, unless you give --no-browser or your own --runner-image. A later setup never changes the choice
by itself: --browser adds it, --no-browser turns it off.

Local model: --local-url adds an agent profile that runs on a model served on a URL by any local model server (Ollama, LM Studio, llama.cpp, vLLM, Strata, ...).
The URL is the one a container sees: http://host.docker.internal:PORT for a model on this machine
(Docker Desktop on Windows or macOS; plain Linux works too), or http://HOST:PORT for another machine.
--local-harness chooses the agent program (opencode, claude or codex; default opencode; OpenCode is built
into one extra image layer, a few hundred MB, once). The model is the first one the server lists,
unless --local-model names it; --local-model auto asks the server for its first model before every step, so a model switched on the server needs no change here. --local-context is the context window in tokens (default 65536; Claude
Code sends a large system prompt, so use 64K or more). If the server wants a key: farm-node login local.
It works on a worker that is already connected, without a token; other agents stay.`,
		Example: `  farm-node setup --server https://farm.example.ts.net --token reg_abc123
  farm-node setup --slots 1 --agents claude,codex
  farm-node setup --agents opencode --local-url http://host.docker.internal:11434
  farm-node setup --browser
  farm-node setup --local-url http://host.docker.internal:8080 --local-harness opencode
  farm-node setup --yes --no-service --server http://127.0.0.1:8080 --token reg_abc123 \
      --agents demo=/abs/agent.sh --allow-local-repos --runner-image my-small-image:1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runSetup(cmd, o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.server, "server", "", "farm address from the dashboard, like https://farm.example.ts.net")
	f.StringVar(&o.token, "token", "", "one-time registration token (reg_...) from the dashboard")
	f.StringVar(&o.name, "name", "", "name of this worker (default: the machine's host name)")
	f.StringVar(&o.slots, "slots", "", `starting number of steps to run at once for a new registration, or "auto" (default auto). Slots are changed on the worker's page in the dashboard`)
	f.StringVar(&o.agents, "agents", "", "agents to use: claude, codex, opencode, NAME=/path/to/script (comma separated)")
	f.BoolVarP(&o.yes, "yes", "y", false, "do not ask questions; take the defaults and the flags")
	f.BoolVar(&o.noService, "no-service", false, "do not install the background service")
	f.BoolVar(&o.allowLocal, "allow-local-repos", false, "let projects use file:// repositories on this machine")
	f.BoolVar(&o.browser, "browser", false, "add Chromium to the runner image, for tests that look at a page (about 1.1 GB, built once)")
	f.BoolVar(&o.noBrowser, "no-browser", false, "turn the browser off again (its image is removed by: farm-node clean)")
	f.StringVar(&o.runnerImage, "runner-image", "", "use this Docker image for steps instead of building the bundled one")
	f.StringVar(&o.localURL, "local-url", "", "address of a model server as a container sees it, like http://host.docker.internal:8080")
	f.StringVar(&o.localHarness, "local-harness", "", "agent program for the local model: opencode (default), claude or codex")
	f.StringVar(&o.localModel, "local-model", "", "model on the server, or auto (the first one it lists before each step); default: the first one it lists now, kept")
	f.IntVar(&o.localContext, "local-context", 0, "context window of the model in tokens (default 65536)")
	f.StringVar(&o.localName, "local-name", "", "profile name of the local model (default local, or opencode with --agents opencode)")
	f.IntVar(&o.minFree, "min-free-disk-gb", 0, "stop taking tasks below this much free disk (default 10)")
	return cmd
}

var hostSafe = regexp.MustCompile(`[^a-z0-9-]+`)

func (a *app) defaultName() string {
	h, _ := a.env.Hostname()
	h = strings.ToLower(h)
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	h = strings.Trim(hostSafe.ReplaceAllString(h, "-"), "-")
	if h == "" {
		h = "worker"
	}
	return h
}

// validate checks the flags before anything is changed or the token is used.
func (o *setupOpts) validate() error {
	if o.server != "" {
		if _, err := config.ValidateServerURL(o.server); err != nil {
			return usageErr(capitalize(err.Error())+".", "Example: farm-node setup --server https://farm.example.ts.net --token reg_...")
		}
	}
	if o.token != "" && !strings.HasPrefix(strings.TrimSpace(o.token), protocol.TokenPrefix) {
		return usageErr("That does not look like a registration token: they start with reg_.", "Copy the command from the dashboard: Control room > Connect worker.")
	}
	if o.slots != "" {
		if _, err := config.ParseSlots(o.slots); err != nil {
			return usageErr(capitalize(err.Error())+".", "Example: farm-node setup --slots 2")
		}
	}
	if o.agents != "" {
		if _, _, err := parseAgents(o.agents); err != nil {
			return usageErr(capitalize(err.Error())+".", "Example: farm-node setup --agents claude,codex")
		}
	}
	if o.minFree < 0 {
		return usageErr("--min-free-disk-gb cannot be negative.", "Example: farm-node setup --min-free-disk-gb 10")
	}
	if err := o.validateLocal(); err != nil {
		return err
	}
	if o.browser && o.noBrowser {
		return usageErr("--browser and --no-browser cannot be used together.", "Example: farm-node setup --browser")
	}
	return nil
}

func (o *setupOpts) validateLocal() error {
	ex := "Example: farm-node setup --local-url http://host.docker.internal:8080 --local-harness opencode"
	if o.localURL != "" {
		if _, err := config.ValidateEndpoint(o.localURL); err != nil {
			return usageErr(capitalize(err.Error())+".", ex)
		}
	}
	if o.localHarness != "" && !slices.Contains(localHarnesses, o.localHarness) {
		return usageErr(fmt.Sprintf("--local-harness %q is not known. Use opencode, claude or codex.", o.localHarness), ex)
	}
	if o.localModel != "" {
		if err := config.ValidateModelName(o.localModel); err != nil {
			return usageErr(capitalize(err.Error())+".", ex)
		}
	}
	if o.localContext != 0 && (o.localContext < 8192 || o.localContext > 4<<20) {
		return usageErr("--local-context must be between 8192 and 4194304 tokens.", "Example: farm-node setup --local-context 65536")
	}
	if o.localName != "" && (!scriptName.MatchString(o.localName) || o.localName == "claude" || o.localName == "codex") {
		return usageErr(fmt.Sprintf("--local-name %q is not a valid profile name (lowercase letters, digits, - and _; not claude or codex).", o.localName), ex)
	}
	if o.localURL == "" && (o.localHarness != "" || o.localModel != "" || o.localContext != 0 || o.localName != "") {
		return nil // changes an existing local profile; applySettings says if there is none
	}
	return nil
}

func (a *app) step(n, total int, title string) { a.printf("[%d/%d] %s\n", n, total, title) }

func (a *app) runSetup(cmd *cobra.Command, o *setupOpts) error {
	ctx := cmd.Context()
	paths, err := a.paths()
	if err != nil {
		return err
	}
	p := a.newPrompter(o.yes)
	defer p.Close()
	const total = 7
	// Check every flag first, so a typo never costs a one-time token.
	if err := o.validate(); err != nil {
		return err
	}
	a.println("Farm worker setup. It is safe to run this again; finished steps are skipped.\n")

	// 1. prerequisites, before the one-time token is used up
	a.step(1, total, "Checking this machine")
	if a.env.Euid() == 0 {
		return fail(ExitError, "farm-node refuses to run as root.", "Log in as a normal user and run the install command again.")
	}
	info, derr := a.env.Docker.Info(ctx)
	if derr != nil {
		if errors.Is(derr, container.ErrNotInstalled) {
			return fail(ExitError, "Docker is not installed.", "Install Docker (Docker Desktop on macOS, Docker Engine on Linux), then run: farm-node setup")
		}
		return fail(ExitError, protocol.ProblemCatalog[protocol.ProblemDockerDown].Message+".",
			"Start Docker Desktop (Linux: sudo systemctl start docker), then run: farm-node setup")
	}
	exe, _ := a.env.Exe()
	git := a.env.Git(exe)
	gv, gerr := git.Version(ctx)
	if gerr != nil {
		return fail(ExitError, protocol.ProblemCatalog[protocol.ProblemGitMissing].Message+".", "Install git (macOS: xcode-select --install; Debian/Ubuntu: sudo apt install git), then run: farm-node setup")
	}
	a.printf("      Docker %s with %d CPUs and %s memory; %s\n", info.ServerVersion, info.NCPU, fmtMB(info.MemTotalMB()), gv)

	// 2. registration
	a.step(2, total, "Connecting to the farm")
	if err := paths.EnsureDirs(); err != nil {
		return fail(ExitError, capitalize(err.Error()), "Check the permissions of "+paths.Home)
	}
	cfg, lerr := config.Load(paths)
	if lerr != nil && !errors.Is(lerr, config.ErrNotSetUp) {
		return fail(ExitError, capitalize(lerr.Error()), "")
	}
	if errors.Is(lerr, config.ErrNotSetUp) {
		cfg = config.Default()
	}
	base := cfg.Clone() // what the file held when setup began: only the difference is written back
	key, _ := config.LoadKey(paths)
	registered := lerr == nil && key != "" && cfg.Server != "" && cfg.Name != ""
	if err := a.register(ctx, p, paths, &cfg, o, registered); err != nil {
		return err
	}

	// 3. settings
	a.step(3, total, "Choosing slots and agents")
	if err := a.applySettings(p, &cfg, o); err != nil {
		return err
	}
	if err := config.SaveMerged(paths, base, cfg); err != nil {
		return fail(ExitError, "Cannot write "+paths.ConfigFile()+": "+err.Error(), "Check the permissions of "+paths.Home)
	}
	// a profile the farm added while setup waited is in the file now: carry on with the file
	if fresh, err := config.Load(paths); err == nil {
		cfg = fresh
	}
	st, err := state.Open(paths.StateDB())
	if err != nil {
		return fail(ExitError, "Cannot open "+paths.StateDB()+": "+err.Error(), "Check the permissions of "+paths.Home)
	}
	defer st.Close()
	key, _ = config.LoadKey(paths)
	sess := &session{paths: paths, cfg: cfg, key: key, st: st}
	cpus, mem := doctor.SlotSize(st)
	slots := doctor.Slots(cfg, info, cpus, mem)
	slotText := fmt.Sprintf("%d (auto)", slots)
	if cfg.Slots > 0 {
		slotText = fmt.Sprintf("%d", slots)
	}
	names := profileNames(cfg)
	a.printf("      slots: %s; agents: %s\n", slotText, strings.Join(names, ", "))
	a.println("      Slots are changed on the worker's page in the dashboard.")

	// 4. runner image
	a.step(4, total, "Preparing the runner image")
	if err := a.ensureImage(ctx, sess); err != nil {
		return err
	}
	if err := a.ensureBrowser(ctx, sess, o); err != nil {
		return err
	}
	if err := a.ensureOpenCode(ctx, sess); err != nil {
		return err
	}
	localWaiting := a.discoverLocalModels(ctx, sess)

	// 5. sign-in
	a.step(5, total, "Signing in agents")
	waiting := append(localWaiting, a.signIn(ctx, sess, p)...)

	// 6. service
	a.step(6, total, "Background service")
	if err := a.setupService(ctx, sess, p, o); err != nil {
		return err
	}

	// 7. doctor
	a.step(7, total, "Final check")
	rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	rep := doctor.Run(rctx, a.doctorDeps(sess, false))
	renderDoctorText(a.out(), a.colors(a.out()), cfg.Name, rep)
	a.println("")
	for _, w := range waiting {
		a.println(a.colors(a.out()).yellow(w))
	}
	switch {
	case rep.ServerUnreachable:
		return fail(ExitUnreachable, "Setup is done, but the farm does not answer.", "Check the network, then run: farm-node doctor")
	case rep.Errors > 0:
		return fail(ExitAttention, fmt.Sprintf("Setup is done, but %s must be fixed before the worker takes tasks.", plural(rep.Errors, "problem")), "Apply the fixes above, then run: farm-node setup")
	}
	a.printf("Worker %q is set up.\n", cfg.Name)
	a.next("farm-node status")
	return nil
}

// register exchanges the token for a node key unless this machine is
// already registered and no new token was given.
func (a *app) register(ctx context.Context, p *prompter, paths config.Paths, cfg *config.Config, o *setupOpts, registered bool) error {
	if registered && o.token == "" {
		a.printf("      already registered as %q on %s; skipping\n", cfg.Name, cfg.Server)
		if o.server != "" {
			if u, err := config.ValidateServerURL(o.server); err == nil && u != cfg.Server {
				a.println("      (--server is ignored here. To change the address: farm-node set-server " + u + ")")
			}
		}
		return nil
	}
	server, token := o.server, o.token
	if server == "" {
		server = cfg.Server
	}
	if server == "" || token == "" {
		if !p.Interactive() {
			return fail(ExitUsage, "A first setup needs the farm address and a one-time token.",
				"Copy the command from the dashboard (Control room > Connect worker), or run:\n  farm-node setup --server https://farm.example.ts.net --token reg_...")
		}
		var err error
		if server == "" {
			if server, err = p.Ask("Farm address (shown in the dashboard)", ""); err != nil {
				return fail(ExitError, "No answer received.", "Run: farm-node setup --server URL --token reg_...")
			}
		}
		if token == "" {
			if token, err = p.Ask("One-time token (starts with reg_; Control room > Connect worker)", ""); err != nil {
				return fail(ExitError, "No answer received.", "Run: farm-node setup --server URL --token reg_...")
			}
		}
	}
	url, err := config.ValidateServerURL(server)
	if err != nil {
		return usageErr(capitalize(err.Error())+".", "Example: farm-node setup --server https://farm.example.ts.net --token reg_...")
	}
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, protocol.TokenPrefix) {
		return usageErr("That does not look like a registration token: they start with reg_.", "Copy the command from the dashboard: Control room > Connect worker.")
	}
	name := o.name
	if name == "" {
		name = cfg.Name
	}
	if name == "" {
		name = a.defaultName()
	}
	c := client.New(url, "", a.env.Version)
	if a.env.HTTP != nil {
		c.HTTP = a.env.HTTP
	}
	resp, err := c.Register(ctx, protocol.RegisterRequest{Token: token, Name: name, OS: a.env.GOOS, Arch: a.env.GOARCH, NodeVersion: a.env.Version})
	if err != nil {
		return a.registerError(err, url)
	}
	if err := config.SaveKey(paths, resp.NodeKey); err != nil {
		return fail(ExitError, "Registered, but cannot save the key: "+err.Error(), "Check the permissions of "+paths.Home+", then run: farm-node setup --server "+url+" --token NEW_TOKEN")
	}
	cfg.Server, cfg.Name = url, resp.Name
	if err := config.Update(paths, func(c *config.Config) error { c.Server, c.Name = url, resp.Name; return nil }); err != nil {
		return fail(ExitError, "Cannot write "+paths.ConfigFile()+": "+err.Error(), "Check the permissions of "+paths.Home)
	}
	a.printf("      registered as %q on %s\n", resp.Name, url)
	return nil
}

func (a *app) registerError(err error, url string) error {
	var ae *client.APIError
	if errors.As(err, &ae) {
		switch {
		case ae.Code == protocol.ErrTokenExpired || ae.Code == protocol.ErrTokenUsed:
			msg := ae.Message
			if msg == "" {
				msg = "This token is no longer valid (it works once and expires after an hour)."
			}
			return fail(ExitError, msg, "Create a new one in the dashboard (Control room > Connect worker) and run the command it shows.")
		case ae.Status == 426:
			return fail(ExitError, "This farm-node is too old for the server. "+ae.Message, "Install the current version: run the install command from the dashboard (Control room > Connect worker).")
		}
		return fail(ExitError, "The server refused the registration: "+ae.Error(), "Check the address and the token (Control room > Connect worker), then run: farm-node setup --server "+url+" --token reg_...")
	}
	return fail(ExitUnreachable, "Cannot reach "+url+" ("+shortErr(err)+").",
		"Check that Tailscale is connected and the address is right, then run: farm-node setup --server "+url+" --token reg_...")
}

var scriptName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// agentList is the choice of agents as errors and questions name it.
const agentList = "claude, codex, opencode"

// parseAgents turns "claude,codex,demo=/abs/agent.sh" into profiles. OpenCode gets
// no profile here, because it needs the address of a model server: openCode says
// that it was named. "Open Code" and "Claude" are understood too.
func parseAgents(list string) (profiles map[string]config.Profile, openCode bool, err error) {
	out := map[string]config.Profile{}
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if name, path, ok := strings.Cut(item, "="); ok {
			if !scriptName.MatchString(name) || validAgent(name) || name == protocol.HarnessOpenCode {
				return nil, false, fmt.Errorf("%q is not a valid script agent name (lowercase letters, digits, - and _; not claude, codex or opencode)", name)
			}
			if !filepath.IsAbs(path) {
				return nil, false, fmt.Errorf("the script for %q must be an absolute path, got %q", name, path)
			}
			fi, err := os.Stat(path)
			if err != nil {
				return nil, false, fmt.Errorf("the script %s does not exist", path)
			}
			if fi.Mode()&0o111 == 0 {
				return nil, false, fmt.Errorf("the script %s is not executable. Run: chmod +x %s", path, path)
			}
			out[name] = config.Profile{Harness: protocol.HarnessScript, Path: path}
			continue
		}
		name := strings.ToLower(strings.ReplaceAll(item, " ", ""))
		switch {
		case name == protocol.HarnessOpenCode:
			openCode = true
		case validAgent(name):
			out[name] = config.Profile{Harness: name, MaxConcurrent: 2}
		default:
			return nil, false, fmt.Errorf("unknown agent %q. Use %s or NAME=/absolute/path/to/script, separated by commas", item, agentList)
		}
	}
	if len(out) == 0 && !openCode {
		return nil, false, errors.New("--agents is empty. Use " + agentList + " or NAME=/absolute/path/to/script")
	}
	return out, openCode, nil
}

// askAgents asks which agents the worker runs, again after a typo: the one-time
// token is used by now, so a typo must not end setup.
func askAgents(p *prompter) string {
	p.Say("      Agents: %s. Separate several with commas, for example claude,opencode.\n", agentList)
	p.Say("      opencode runs on your own model server. Add an agent later: farm-node setup --agents codex\n")
	for {
		ans, err := p.Ask("Agents for this worker", "claude")
		if err != nil {
			return "claude"
		}
		if _, _, err := parseAgents(ans); err != nil {
			p.Say("      %s.\n", capitalize(err.Error()))
			continue
		}
		return ans
	}
}

// askModelServer asks for the address OpenCode needs ("" = skipped).
func askModelServer(p *prompter) string {
	p.Say("      OpenCode needs the address of a model server, for example http://host.docker.internal:11434 (Ollama on this machine).\n")
	p.Say("      Press Enter to skip if you use a model machine.\n")
	for {
		ans, err := p.Ask("Model server address", "")
		if err != nil || ans == "" {
			return ""
		}
		u, err := config.ValidateEndpoint(ans)
		if err != nil {
			p.Say("      %s.\n", capitalize(err.Error()))
			continue
		}
		if pu, err := url.Parse(u); err == nil && config.IsLocalHost(pu.Hostname()) {
			p.Say("      In a container %s is the container itself. For this machine use host.docker.internal.\n", pu.Hostname())
			continue
		}
		return u
	}
}

// applyOpenCode gives the worker its own OpenCode profile when it has none and an
// address is known. Without one there is nothing to set up: a step on a model
// machine brings its address, and the worker builds OpenCode on the first one.
func (a *app) applyOpenCode(p *prompter, cfg *config.Config) error {
	if doctor.UsesOpenCode(*cfg) {
		return nil
	}
	addr := ""
	if p.Interactive() {
		addr = askModelServer(p)
	}
	if addr == "" {
		a.println("      opencode: no address, so only for steps on a model machine (it is built on the first one).")
		a.println("      To give it a model server: farm-node setup --agents opencode --local-url http://HOST:PORT")
		return nil
	}
	return a.applyLocal(cfg, &setupOpts{localURL: addr, localHarness: protocol.HarnessOpenCode, localName: protocol.HarnessOpenCode})
}

func profileNames(cfg config.Config) []string {
	n := make([]string, 0, len(cfg.Profiles))
	for k := range cfg.Profiles {
		n = append(n, k)
	}
	sort.Strings(n)
	if len(n) == 0 {
		return []string{"none"}
	}
	return n
}

func (a *app) applySettings(p *prompter, cfg *config.Config, o *setupOpts) error {
	first := len(cfg.Profiles) == 0 // also after a setup that stopped at the questions
	if o.slots != "" {
		sl, err := config.ParseSlots(o.slots)
		if err != nil {
			return usageErr(capitalize(err.Error())+".", "Example: farm-node setup --slots 2")
		}
		cfg.Slots = sl
	}
	if o.allowLocal {
		cfg.AllowLocalRepos = true
	}
	if o.runnerImage != "" {
		cfg.Runner.Image = o.runnerImage
	}
	if o.minFree > 0 {
		cfg.MinFreeDiskGB = o.minFree
	}
	if o.browser {
		cfg.Runner.Browser = true
	}
	if o.noBrowser {
		cfg.Runner.Browser = false
	}
	list := o.agents
	if _, openCode, err := parseAgents(list); err == nil && openCode && o.localURL != "" && o.localName == "" &&
		firstOf(o.localHarness, protocol.HarnessOpenCode) == protocol.HarnessOpenCode {
		o.localName = protocol.HarnessOpenCode // the same name as when setup asks for the address
	}
	if err := a.applyLocal(cfg, o); err != nil {
		return err
	}
	if list == "" && len(cfg.Profiles) == 0 {
		list = "claude"
		if p.Interactive() {
			list = askAgents(p)
		} else {
			a.println("      no --agents given, using claude (add more later: farm-node setup --agents codex)")
		}
	}
	if list != "" {
		profiles, openCode, err := parseAgents(list)
		if err != nil {
			return usageErr(capitalize(err.Error())+".", "Example: farm-node setup --agents claude,codex")
		}
		if openCode {
			if err := a.applyOpenCode(p, cfg); err != nil {
				return err
			}
		}
		for n, pr := range profiles {
			if old, ok := cfg.Profiles[n]; ok {
				pr.Model = old.Model
				if old.MaxConcurrent > 0 {
					pr.MaxConcurrent = old.MaxConcurrent
				}
			}
			cfg.Profiles[n] = pr
		}
	}
	if first && !o.browser && !o.noBrowser && !cfg.Runner.Browser && p.Interactive() {
		// an image of the user's own may not be Debian or Ubuntu with Node, so no is the default there
		yes, err := p.Confirm("Add a browser, so agents can open pages and take screenshots? About 1.1 GB", cfg.Runner.Image == "")
		cfg.Runner.Browser = err == nil && yes
	} else if first && !o.browser && !o.noBrowser && !cfg.Runner.Browser && !p.Interactive() && cfg.Runner.Image == "" {
		// no questions: the first setup turns the browser on too, except with an image of the
		// user's own (it may not be Debian or Ubuntu with Node). A later setup never decides it.
		cfg.Runner.Browser = true
	}
	return cfg.Validate()
}

// ensureImage builds or pulls the runner image unless it exists.
func (a *app) ensureImage(ctx context.Context, s *session) error {
	d := a.env.Docker
	image := a.runnerImage(s.cfg)
	ok, err := d.ImageExists(ctx, image)
	if err != nil {
		return fail(ExitError, "Docker did not answer when asked for the runner image: "+err.Error(), "Check that Docker is running (farm-node doctor), then run: farm-node setup")
	}
	if ok {
		a.printf("      %s is ready\n", image)
		return nil
	}
	if s.cfg.Runner.Image != "" {
		a.printf("      %s is not on this machine, pulling it\n", image)
		if err := d.Pull(ctx, image, a.env.Stderr); err != nil {
			return fail(ExitError, "Could not get the image "+image+": "+err.Error(),
				"Build or pull it yourself (docker pull "+image+"), or remove runner.image from "+s.paths.ConfigFile()+" to use the bundled one, then run: farm-node setup")
		}
		return nil
	}
	logPath := filepath.Join(s.paths.LogsDir(), "image-build.log")
	f, err := os.Create(logPath)
	if err != nil {
		return fail(ExitError, "Cannot write "+logPath+": "+err.Error(), "")
	}
	defer f.Close()
	a.printf("      building %s: this downloads about 1.5 GB and takes 5 to 15 minutes the first time\n", image)
	a.printf("      progress: tail -f %s\n", logPath)
	if err := d.Build(ctx, image, container.RunnerDockerfile(), f); err != nil {
		b, _ := os.ReadFile(logPath)
		tail := lastLinesOf(string(b), 12)
		return fail(ExitError, "Building the runner image failed.\n"+tail+"\nFull log: "+logPath,
			"Check your internet connection and free disk space, then run: farm-node setup\n(To use your own image instead: farm-node setup --runner-image NAME)")
	}
	a.printf("      built %s\n", image)
	return nil
}

// browserSizeText is said before the browser image is built.
const browserSizeText = "This adds Chromium, about 1.1 GB."

// ensureBrowser builds the browser image when the worker is set up for the
// browser and the image is missing. Nothing is downloaded when the browser is off
// (--no-browser, a no to the question, or your own runner image without --browser).
func (a *app) ensureBrowser(ctx context.Context, s *session, o *setupOpts) error {
	if !s.cfg.Runner.Browser {
		if o.noBrowser {
			a.println("      browser is off. Its image stays on this machine until: farm-node clean")
		}
		return nil
	}
	d := a.env.Docker
	tag := container.BrowserTag(a.runnerImage(s.cfg))
	ok, err := d.ImageExists(ctx, tag)
	if err != nil {
		return fail(ExitError, "Docker did not answer when asked for the browser image: "+err.Error(), "Check that Docker is running (farm-node doctor), then run: farm-node setup")
	}
	if ok {
		a.printf("      browser image %s is ready\n", tag)
		return nil
	}
	logPath := filepath.Join(s.paths.LogsDir(), "browser-build.log")
	f, err := os.Create(logPath)
	if err != nil {
		return fail(ExitError, "Cannot write "+logPath+": "+err.Error(), "")
	}
	defer f.Close()
	a.printf("      %s It takes a few minutes the first time.\n", browserSizeText)
	a.printf("      building %s\n", tag)
	a.printf("      progress: tail -f %s\n", logPath)
	if err := d.Build(ctx, tag, container.BrowserDockerfile(a.runnerImage(s.cfg)), f); err != nil {
		b, _ := os.ReadFile(logPath)
		return fail(ExitError, "Building the browser image failed.\n"+lastLinesOf(string(b), 12)+"\nFull log: "+logPath,
			"Check your internet connection and free disk space, then run: farm-node setup\n(The runner image must be Debian or Ubuntu with Node. To go without a browser: farm-node setup --no-browser)")
	}
	a.printf("      built %s\n", tag)
	return nil
}

func lastLinesOf(s string, n int) string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return "  " + strings.Join(ls, "\n  ")
}

// signIn offers the login flow for agents that are not signed in and returns
// the things left for the user.
func (a *app) signIn(ctx context.Context, s *session, p *prompter) []string {
	var waiting []string
	done := map[string]bool{}
	names := profileNames(s.cfg)
	for _, n := range names {
		pr, ok := s.cfg.Profiles[n]
		if pr.Local() {
			if _, ok, _ := config.LoadCredential(s.paths, n); ok {
				a.printf("      %s: key stored\n", n)
			} else {
				a.printf("      %s: no key needed unless the model server asks (then: farm-node login %s)\n", n, n)
			}
			done[n] = true
			continue
		}
		if !ok || pr.Harness == protocol.HarnessScript || done[pr.Harness] {
			continue
		}
		done[pr.Harness] = true
		if _, ok, _ := config.LoadCredential(s.paths, pr.Harness); ok {
			a.printf("      %s is signed in\n", pr.Harness)
			continue
		}
		if p.Interactive() {
			if ok, _ := p.Confirm("Sign in "+pr.Harness+" now?", true); ok {
				if err := a.loginAgent(ctx, s, p, pr.Harness, false, false); err == nil {
					continue
				} else {
					a.println("      " + strings.ReplaceAll(err.Error(), "\n", " "))
				}
			}
		}
		a.printf("      %s is not signed in yet\n", pr.Harness)
		waiting = append(waiting, fmt.Sprintf("Waiting for you: %s is not signed in. Run: farm-node login %s", pr.Harness, pr.Harness))
	}
	if len(done) == 0 {
		a.println("      nothing to sign in (script agents need no sign-in)")
	}
	return waiting
}

func (a *app) setupService(ctx context.Context, s *session, p *prompter, o *setupOpts) error {
	if o.noService {
		a.println("      skipped (--no-service). Start the worker yourself: farm-node run")
		s.cfg.NoService = true
		if m, err := a.serviceManager(s.paths); err == nil && m.Installed() {
			a.println("      the service installed earlier is still there. To turn it off: farm-node service disable")
		}
		return a.saveNoService(s, true)
	}
	m, err := a.serviceManager(s.paths)
	if err != nil {
		return err
	}
	if m.GOOS != "linux" && m.GOOS != "darwin" {
		a.println("      no background service on this system. Start the worker yourself: farm-node run")
		return nil
	}
	// a service turned off earlier stays off unless the user says yes now
	want := !s.cfg.NoService
	if p.Interactive() {
		want, _ = p.Confirm("Install the background service so the worker starts on its own and keeps running?", want)
	}
	if !want {
		a.println("      skipped. Start the worker yourself: farm-node run   (or later: farm-node service enable)")
		s.cfg.NoService = true
		return a.saveNoService(s, true)
	}
	if err := a.installService(ctx, m); err != nil {
		return err
	}
	return a.saveNoService(s, false)
}

// saveNoService remembers that the user chose to have no background service,
// so the doctor does not warn about it.
func (a *app) saveNoService(s *session, v bool) error {
	if s.cfg.NoService == v && !v {
		return nil
	}
	s.cfg.NoService = v
	if err := config.Update(s.paths, func(c *config.Config) error { c.NoService = v; return nil }); err != nil {
		return fail(ExitError, "Cannot write "+s.paths.ConfigFile()+": "+err.Error(), "Check the permissions of "+s.paths.Home)
	}
	return nil
}

// applyLocal adds or changes the local profile from the --local-* flags. The other
// profiles stay as they are.
func (a *app) applyLocal(cfg *config.Config, o *setupOpts) error {
	if o.localURL == "" && o.localHarness == "" && o.localModel == "" && o.localContext == 0 && o.localName == "" {
		return nil
	}
	name := o.localName
	if name == "" {
		name = defaultLocalName
	}
	old, had := cfg.Profiles[name]
	if had && !old.Local() {
		return usageErr(fmt.Sprintf("The profile %q already exists and is not a local model.", name), "Choose another name: --local-name NAME")
	}
	if o.localURL == "" && !had {
		return usageErr("There is no local model to change yet. Say where it is: --local-url http://host.docker.internal:8080", "Example: farm-node setup --local-url http://host.docker.internal:8080")
	}
	pr := old
	if o.localURL != "" {
		u, _ := config.ValidateEndpoint(o.localURL)
		if u != old.Endpoint && o.localModel == "" {
			pr.Model = "" // another server: the model is asked again
		}
		pr.Endpoint = u
	}
	if pr.Harness == "" || o.localHarness != "" {
		pr.Harness = firstOf(o.localHarness, protocol.HarnessOpenCode)
	}
	if o.localModel != "" {
		pr.Model = o.localModel
	}
	if o.localContext != 0 {
		pr.Context = o.localContext
	}
	cfg.Profiles[name] = pr
	return nil
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// discoverLocalModels asks each local profile without a model for the first one
// its server lists, from inside a container (the path steps will use), and saves
// it. What is left for the user is returned.
func (a *app) discoverLocalModels(ctx context.Context, s *session) []string {
	var waiting []string
	for _, n := range profileNames(s.cfg) {
		pr, ok := s.cfg.Profiles[n]
		if !ok || !pr.Local() {
			continue
		}
		if pr.Model != "" {
			a.printf("      %s: %s on %s\n", n, pr.Model, pr.Endpoint)
			continue
		}
		if w := a.pickLocalModel(ctx, s, n); w != "" {
			waiting = append(waiting, w)
		}
	}
	return waiting
}

// pickLocalModel asks the server of the local profile name for its models with the
// stored key and saves the first one. It prints what was chosen, or returns what
// is left for the user.
func (a *app) pickLocalModel(ctx context.Context, s *session, name string) string {
	pr := s.cfg.Profiles[name]
	key, hasKey, _ := config.LoadCredential(s.paths, name)
	probe := doctor.ProbeEndpoint(ctx, a.env.Docker, a.runnerImage(s.cfg), pr, key.Value, "")
	if probe.Reached && probe.Status < 400 && len(probe.Models) > 0 {
		pr.Model = probe.Models[0]
		s.cfg.Profiles[name] = pr
		if err := config.Update(s.paths, func(c *config.Config) error {
			if cur, ok := c.Profiles[name]; ok {
				cur.Model = pr.Model
				c.Profiles[name] = cur
			}
			return nil
		}); err == nil {
			a.printf("      %s: model %s (the first the server lists: %s) on %s\n", name, pr.Model, strings.Join(probe.Models[:min(len(probe.Models), 5)], ", "), pr.Endpoint)
			return ""
		}
	}
	msg, fix, _ := doctor.Explain(pr, name, probe, hasKey)
	switch {
	case probe.Reached && probe.Status < 400:
		msg, fix = pr.Endpoint+" lists no usable model", "Load a model in the server, then run: farm-node setup --local-name "+name
	case probe.Reached && probe.Status == 401:
		fix = "Run: farm-node login " + name + " (it then picks the model)"
	}
	a.printf("      %s: %s\n", name, msg)
	return fmt.Sprintf("Waiting for you: %s has no model yet (%s). %s", name, msg, fix)
}

// ensureOpenCode builds the OpenCode layer when a profile uses OpenCode and the
// image is missing: an extra image on top of the runner image (or its browser
// image), like the browser. Nothing is downloaded without such a profile.
func (a *app) ensureOpenCode(ctx context.Context, s *session) error {
	if !doctor.UsesOpenCode(s.cfg) {
		return nil
	}
	d := a.env.Docker
	tag := doctor.OpenCodeImage(s.cfg)
	ok, err := d.ImageExists(ctx, tag)
	if err != nil {
		return fail(ExitError, "Docker did not answer when asked for the OpenCode image: "+err.Error(), "Check that Docker is running (farm-node doctor), then run: farm-node setup")
	}
	if ok {
		a.printf("      OpenCode image %s is ready\n", tag)
		return nil
	}
	base := a.runnerImage(s.cfg)
	if s.cfg.Runner.Browser {
		base = container.BrowserTag(base)
	}
	logPath := filepath.Join(s.paths.LogsDir(), "opencode-build.log")
	f, err := os.Create(logPath)
	if err != nil {
		return fail(ExitError, "Cannot write "+logPath+": "+err.Error(), "")
	}
	defer f.Close()
	a.println("      This adds OpenCode (a few hundred MB) for the local model. It takes a minute the first time.")
	a.printf("      building %s\n", tag)
	a.printf("      progress: tail -f %s\n", logPath)
	if err := d.BuildOpenCode(ctx, tag, base, f); err != nil {
		b, _ := os.ReadFile(logPath)
		return fail(ExitError, "Building the OpenCode image failed.\n"+lastLinesOf(string(b), 12)+"\nFull log: "+logPath,
			"Check your internet connection and free disk space, then run: farm-node setup\n(The runner image must be Debian or Ubuntu with Node.)")
	}
	a.printf("      built %s\n", tag)
	return nil
}
