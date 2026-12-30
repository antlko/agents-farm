package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"agent-farm/internal/compose"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

// exit code of run.sh when the project's setup command fails.
const setupFailedExit = 197

var secretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// harnessFor is a variable so tests can stand in for an agent that hits its limit.
var harnessFor = harness.For

// checkSecretNames refuses secrets whose names could redirect or subvert the
// docker client or the tools around it (DOCKER_*, DYLD_*, LD_*, *_PROXY, ...).
// It also checks the plain variables of services (Env and the services' FarmEnv):
// the same rules, and no name may come from two sources.
func (s *Step) checkSecretNames() error {
	for _, n := range s.a.Secrets {
		if container.ReservedEnvName(n) {
			return fmt.Errorf("The secret %q has a reserved name and cannot be given to a step (names like PATH, HOME, DOCKER_*, LD_*, DYLD_*, SSL_*, GIT_* and *_PROXY are refused). Rename it in the project's secrets.", n)
		}
	}
	for _, n := range s.a.ServiceSecrets {
		if !secretName.MatchString(n) || container.ReservedEnvName(n) {
			return fmt.Errorf("The secret %q has a name a service cannot be given. Rename it in the project's secrets.", n)
		}
	}
	for _, n := range compose.SecretRefs(s.a.Services) {
		if !slices.Contains(s.a.Secrets, n) && !slices.Contains(s.a.ServiceSecrets, n) {
			return fmt.Errorf("A service uses the secret %s, but the farm did not hand it over. Update the farm, then run the step again.", n)
		}
	}
	from := map[string]string{}
	claim := func(n, where string) error {
		if !secretName.MatchString(n) || protocol.ReservedServiceEnv(n) {
			if protocol.ReservedServiceEnv(n) {
				return fmt.Errorf("The variable %q (%s) cannot be given to a step. %s", n, where, protocol.ReservedServiceEnvMessage(n))
			}
			return fmt.Errorf("The variable %q (%s) is not a name a step can be given: use capital letters, digits and _.", n, where)
		}
		if prev, ok := from[n]; ok {
			return fmt.Errorf("The variable %s is set twice for this step (%s and %s). Rename one of them.", n, prev, where)
		}
		from[n] = where
		return nil
	}
	for _, n := range s.a.Secrets {
		from[n] = "a secret"
	}
	for _, n := range sortedKeys(s.a.Env) {
		if err := claim(n, "a service's field"); err != nil {
			return err
		}
	}
	for _, sv := range s.a.Services {
		for _, n := range sortedKeys(sv.FarmEnv) {
			if err := claim(n, "service "+sv.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// runsAgent: plan, agent and reviewer steps run a harness (and get its
// credential), and so does a check that has a prompt (the tester). A check
// without a prompt and a pull_request step do not (spec 7.1).
func runsAgent(a protocol.Assignment) bool {
	switch a.Step.Type {
	case "agent", "reviewer", "plan":
		return true
	case "check":
		return strings.TrimSpace(a.Prompt) != ""
	}
	return false
}

// readOnlyWorkspace: what the step may do with the files. This
// is the worker's own check of what the server decided: a project function never
// writes, and a value this worker does not know is read-only. "" comes from an old
// server or an assignment.json of an old worker: then a reviewer, a plan step and a
// project function only read. (A tester may build and run things in the workspace;
// nothing it changes is kept.)
func readOnlyWorkspace(a protocol.Assignment) bool {
	if a.ReadOnly {
		return true
	}
	switch a.Workspace {
	case protocol.WorkspaceScratch, protocol.WorkspaceKeep:
		return false
	case "":
		return a.Step.Type == "reviewer" || a.Step.Type == "plan"
	}
	return true
}

// runsSetup: a read-only step never runs the project's setup script.
func runsSetup(a protocol.Assignment) bool { return !readOnlyWorkspace(a) }

// collectsPatch: only an agent step whose changes are kept has a patch.
func collectsPatch(a protocol.Assignment) bool {
	return a.Step.Type == "agent" && !readOnlyWorkspace(a) && a.Workspace != protocol.WorkspaceScratch
}

// strictVerdict: the author's code can run in the container of the step before its
// agent starts (a tester's script; the setup script in a workspace it may write)
// and can leave a verdict. So the file is removed before the agent starts, and a
// verdict counts only if the agent ended cleanly.
func strictVerdict(a protocol.Assignment) bool {
	return a.Step.Type == "check" || (a.Step.Type == "reviewer" && !readOnlyWorkspace(a))
}

// usesBrowser reports whether the step needs the browser image.
func usesBrowser(a protocol.Assignment) bool {
	for _, n := range a.Needs {
		if n == protocol.NeedBrowser {
			return true
		}
	}
	return false
}

// image is the Docker image of the step: the browser image when the step needs
// a browser, the runner image otherwise.
func (s *Step) image() string {
	if s.profile.Harness == protocol.HarnessOpenCode && runsAgent(s.a) {
		return s.r.openCodeImage()
	}
	if usesBrowser(s.a) {
		return s.r.browserImage()
	}
	return s.r.Image()
}

func (r *Runner) browserImage() string {
	if r.BrowserImage != nil {
		return r.BrowserImage()
	}
	return container.BrowserTag(r.Image())
}

func (r *Runner) openCodeImage() string {
	if r.OpenCodeImage != nil {
		return r.OpenCodeImage()
	}
	base := r.Image()
	if r.Config().Runner.Browser {
		base = r.browserImage()
	}
	return container.OpenCodeTag(base)
}

// loadHarness picks the harness, profile and stored credential for an
// agent or reviewer step. A missing sign-in is a release, not a failure.
func (s *Step) loadHarness() (*finish, bool) {
	a := s.a
	if a.Local != nil {
		return s.loadLocalAssignment()
	}
	cfg := s.r.Config()
	p, ok := cfg.Profiles[a.Profile]
	if !ok {
		f := s.fail(protocol.ReasonHarnessFailed, fmt.Sprintf("This worker has no agent profile named %q. Add it with: farm-node setup --agents %s", a.Profile, a.Profile))
		return &f, false
	}
	s.profile = p
	s.h = harnessFor(p.Harness)
	if s.h == nil {
		f := s.fail(protocol.ReasonHarnessFailed, fmt.Sprintf("Profile %q uses the unknown harness %q.", a.Profile, p.Harness))
		return &f, false
	}
	if p.Harness == protocol.HarnessScript {
		return nil, true
	}
	if p.Local() && p.Model == "" {
		f := s.fail(protocol.ReasonHarnessFailed, fmt.Sprintf("The local model %q has no model name. Run on the worker: farm-node setup --local-name %s --local-model NAME", a.Profile, a.Profile))
		return &f, false
	}
	if p.Local() {
		// a local profile is ready without a key; the key (if any) is stored under the profile's name
		c, _, err := config.LoadCredential(s.r.Paths, a.Profile)
		if err != nil {
			f := s.fail(protocol.ReasonHarnessFailed, err.Error())
			return &f, false
		}
		s.cred = c
		if a.Model != "" && a.Model != p.Model {
			s.log.Line("[farm] This profile runs on its own local model; the model named by the step was ignored.")
		}
		if a.Effort != "" {
			if !slices.Contains(protocol.LLMEfforts, a.Effort) {
				f := s.fail(protocol.ReasonHarnessFailed, "The farm sent an effort this worker refuses: "+a.Effort)
				return &f, false
			}
			s.profile.Effort = a.Effort
			s.log.Line("[farm] Effort of the local model: " + a.Effort)
		}
		return nil, true
	}
	c, ok, err := config.LoadCredential(s.r.Paths, p.Harness)
	if err != nil {
		f := s.fail(protocol.ReasonHarnessFailed, err.Error())
		return &f, false
	}
	if !ok {
		_ = s.r.State.SetSignInRequired(a.Profile, true)
		s.r.OnProfileChange()
		f := s.release(protocol.ReasonSignInRequired, fmt.Sprintf("%s is not signed in on this worker. Run on the worker: farm-node login %s", p.Harness, p.Harness))
		return &f, false
	}
	s.cred = c
	s.refreshCodexTokens()
	return nil, true
}

// loadLocalAssignment is loadHarness for a step on a model machine: the server
// names the endpoint, model and harness, so the worker needs no profile, sign-in
// or key (the placeholder key is sent). Nothing is stored in the worker's state:
// the profile name of the assignment is not a profile of this worker.
func (s *Step) loadLocalAssignment() (*finish, bool) {
	l := s.a.Local
	harnessName := l.Harness
	if harnessName == "" {
		harnessName = protocol.HarnessOpenCode
	}
	h := harnessFor(harnessName)
	if h == nil || (harnessName != protocol.HarnessOpenCode && harnessName != protocol.HarnessClaude && harnessName != protocol.HarnessCodex) {
		f := s.fail(protocol.ReasonHarnessFailed, "The farm sent a model machine step this worker cannot run (harness "+harnessName+").")
		return &f, false
	}
	endpoint, err := config.ValidateEndpoint(l.Endpoint)
	if err == nil {
		err = config.ValidateModelName(l.Model)
	}
	if err == nil && l.Context < 0 {
		err = fmt.Errorf("the context %d is not valid", l.Context)
	}
	if err != nil {
		f := s.fail(protocol.ReasonHarnessFailed, "The farm sent a model address this worker refuses: "+err.Error())
		return &f, false
	}
	if l.Effort != "" && !slices.Contains(protocol.LLMEfforts, l.Effort) {
		f := s.fail(protocol.ReasonHarnessFailed, "The farm sent an effort this worker refuses: "+l.Effort)
		return &f, false
	}
	l.Endpoint = endpoint
	s.profile = config.Profile{Harness: harnessName, Model: l.Model, Endpoint: l.Endpoint, Context: l.Context, Effort: l.Effort}
	s.h = h
	line := "[farm] Local model: " + l.Model + " on " + l.Endpoint
	if l.Effort != "" {
		line += ", effort " + l.Effort
	}
	s.log.Line(line)
	return nil, true
}

// ensureOpenCodeImage builds the OpenCode image when a step on a model machine
// needs it and the worker does not have it yet (a setup run did not make it).
func (s *Step) ensureOpenCodeImage(ctx context.Context) *finish {
	if s.a.Local == nil || s.profile.Harness != protocol.HarnessOpenCode {
		return nil
	}
	tag := s.r.openCodeImage()
	ok, err := s.r.Docker.ImageExists(ctx, tag)
	if err != nil {
		f := s.fail(protocol.ReasonHarnessFailed, "Docker did not answer when asked for the OpenCode image: "+err.Error())
		return &f
	}
	if ok {
		return nil
	}
	base := s.r.Image()
	if s.r.Config().Runner.Browser {
		base = s.r.browserImage()
	}
	s.log.Line("[farm] Preparing OpenCode for the first time (a few hundred MB)")
	var buf bytes.Buffer
	if err := s.r.Docker.BuildOpenCode(ctx, tag, base, &buf); err != nil {
		if ctx.Err() != nil {
			return &finish{interrupted: true}
		}
		tail := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		if len(tail) > 12 {
			tail = tail[len(tail)-12:]
		}
		f := s.fail(protocol.ReasonHarnessFailed, s.log.Mask("Building the OpenCode image failed.\n"+strings.Join(tail, "\n")))
		return &f
	}
	s.log.Line("[farm] OpenCode is ready")
	return nil
}

// modelMissing flags the local profile model_missing and releases the step (no
// attempt is used, the profile is not offered steps until the next hello). The daemon's own probe clears the flag as soon as
// the server lists a model again, so the step waits instead of looping.
func (s *Step) modelMissing(msg string) *finish {
	_ = s.r.State.SetModelMissing(s.a.Profile, true)
	s.r.OnProfileChange()
	s.log.Line("[farm] " + msg)
	f := s.release(protocol.ReasonModelMissing, s.log.Mask(msg))
	return &f
}

// resolveAutoModel replaces the model "auto" of a local profile by the first
// model the server lists now, asked from a container (the path the step will
// use). Nothing is stored: the next step asks again. A server that answers with
// an empty list, or a pinned model the last probe found missing, does not fail
// the step: the profile is flagged model_missing and the step is released, so it
// waits until a model is loaded without using up an attempt.
func (s *Step) resolveAutoModel(ctx context.Context) *finish {
	if s.a.Local == nil && s.profile.Local() && !s.profile.AutoModel() && s.r.State.ModelMissing(s.a.Profile) {
		return s.modelMissing("The local model " + s.profile.Model + " is not loaded on the model server. This step waits until it is.")
	}
	if !s.profile.AutoModel() {
		return nil
	}
	var pr doctor.Probe
	if s.r.Probe != nil {
		pr = s.r.Probe(ctx, s.image(), s.profile, s.cred.Value)
	} else {
		pr = doctor.ProbeEndpoint(ctx, s.r.Docker, s.image(), s.profile, s.cred.Value, "")
	}
	if ctx.Err() != nil {
		return &finish{interrupted: true}
	}
	if pr.Reached && pr.Status < 400 && len(pr.Models) > 0 {
		s.profile.Model = pr.Models[0]
		s.log.Line("[farm] Local model: " + pr.Models[0] + " (the first the server lists).")
		return nil
	}
	if pr.Missing(s.profile) {
		return s.modelMissing("The model server at " + s.profile.Endpoint + " has no model loaded. This step waits until one is.")
	}
	msg, _, _ := doctor.Explain(s.profile, s.a.Profile, pr, s.cred.Value != "")
	if pr.Reached && pr.Status < 400 {
		msg = "The server at " + s.profile.Endpoint + " has no model loaded"
	}
	f := s.fail(protocol.ReasonHarnessFailed, s.log.Mask(msg+". Load a model in the server, then run the step again. Check with: farm-node doctor"))
	return &f
}

// fetchSecrets asks the server for values (and the git credential) and tells
// the log masker about everything secret.
func (s *Step) fetchSecrets(ctx context.Context) error {
	a := s.a
	if len(a.Secrets) > 0 || len(a.ServiceSecrets) > 0 || (a.Repo.NeedsCredential && !s.resumed) {
		resp, err := s.r.Client.Secrets(ctx, a.StepID, a.Attempt)
		if err != nil {
			return err
		}
		for _, n := range a.Secrets { // only names this step asked for
			if v, ok := resp.Secrets[n]; ok && secretName.MatchString(n) && !container.ReservedEnvName(n) {
				s.secretVals[n] = v
			}
		}
		for _, n := range a.ServiceSecrets {
			if v, ok := resp.Secrets[n]; ok && secretName.MatchString(n) && !container.ReservedEnvName(n) {
				s.serviceVals[n] = v
			}
		}
		if resp.Git != nil && a.Repo.NeedsCredential {
			s.gitCred = &gitx.Cred{Username: resp.Git.Username, Password: resp.Git.Password}
		}
	}
	s.updateMasker()
	return nil
}

func (s *Step) updateMasker() {
	var all []string
	for _, v := range s.secretVals {
		all = append(all, v)
	}
	for _, v := range s.serviceVals {
		all = append(all, v)
	}
	if s.gitCred != nil {
		all = append(all, s.gitCred.Password)
	}
	if s.cred.Value != "" {
		all = append(all, s.cred.Value)
	}
	if s.farmPassword != "" {
		all = append(all, s.farmPassword)
	}
	s.tokMu.Lock()
	all = append(all, s.leftover...)
	all = append(all, s.codexTokens...)
	s.tokMu.Unlock()
	s.log.SetSecrets(all)
}

// repoURLAllowed enforces allow_local_repos for file:// repositories.
func (s *Step) repoURLAllowed() error {
	u := s.a.Repo.URL
	switch {
	case strings.HasPrefix(u, "https://"), strings.HasPrefix(u, "http://"):
		return nil
	case strings.HasPrefix(u, "file://"):
		if s.r.Config().AllowLocalRepos {
			return nil
		}
		return fmt.Errorf("this repository is on a machine path (%s) and this worker does not allow local repositories. Allow it with: farm-node setup --allow-local-repos (or set allow_local_repos: true in %s)", u, s.r.Paths.ConfigFile())
	}
	return fmt.Errorf("the repository address %q is not supported. Use an https:// address", u)
}

// prepare does step 1 of spec 7.2 for agent, reviewer and check steps.
func (s *Step) prepare(ctx context.Context) (*finish, bool) {
	a := s.a
	s.log.Line(fmt.Sprintf("[farm] Step %q of task %d (attempt %d) on this worker.", a.Step.Name, a.TaskID, a.Attempt))
	if runsAgent(a) {
		if f, ok := s.loadHarness(); !ok {
			return f, false
		}
		if f := s.resolveAutoModel(ctx); f != nil {
			return f, false
		}
		if f := s.ensureOpenCodeImage(ctx); f != nil {
			return f, false
		}
	}
	if err := s.checkSecretNames(); err != nil {
		s.log.Line("[farm] " + err.Error())
		f := s.fail(protocol.ReasonSetupFailed, err.Error())
		return &f, false
	}
	if err := s.fetchSecrets(ctx); err != nil {
		if ctx.Err() != nil {
			return &finish{interrupted: true}, false
		}
		f := s.fail(protocol.ReasonCloneFailed, "Could not get the repository credential or secrets from the server: "+err.Error())
		return &f, false
	}
	if err := s.repoURLAllowed(); err != nil {
		f := s.fail(protocol.ReasonCloneFailed, err.Error())
		return &f, false
	}
	s.log.Line("[farm] Fetching " + a.Repo.URL)
	// the mirror is held until the clones are made: a clear of the cache waits
	release := s.r.Git.Hold(s.r.Paths.CacheGitDir(), a.Repo.URL)
	defer release()
	cache, err := s.r.Git.EnsureCache(ctx, s.r.Paths.CacheGitDir(), a.Repo.URL, s.gitCred)
	if err != nil {
		f := s.fail(protocol.ReasonCloneFailed, s.log.Mask(err.Error()))
		return &f, false
	}
	sha := ""
	if a.Repo.BaseSHA != nil && *a.Repo.BaseSHA != "" {
		sha = *a.Repo.BaseSHA
	} else if sha, err = s.r.Git.ResolveBranch(ctx, cache, a.Repo.BaseBranch); err != nil {
		f := s.fail(protocol.ReasonCloneFailed, err.Error())
		return &f, false
	}
	s.baseSHA = sha
	_ = s.r.State.SetBaseSHA(a.StepID, a.Attempt, sha)
	repo := filepath.Join(s.dir, "repo")
	_ = ForceRemoveAll(repo)
	_ = ForceRemoveAll(filepath.Join(s.dir, "pristine.git"))
	if err := s.r.Git.Clone(ctx, cache, repo, sha, false); err != nil {
		f := s.fail(protocol.ReasonCloneFailed, s.log.Mask(err.Error()))
		return &f, false
	}
	if collectsPatch(a) {
		if err := s.r.Git.Clone(ctx, cache, filepath.Join(s.dir, "pristine.git"), sha, true); err != nil {
			f := s.fail(protocol.ReasonCloneFailed, s.log.Mask(err.Error()))
			return &f, false
		}
	}
	release()
	if a.HasPatch {
		patch, err := s.r.Client.GetPatch(ctx, a.StepID, a.Attempt)
		if err != nil {
			if ctx.Err() != nil {
				return &finish{interrupted: true}, false
			}
			f := s.fail(protocol.ReasonPatchFailed, "Could not download the earlier changes: "+err.Error())
			return &f, false
		}
		pf := filepath.Join(s.dir, "incoming.diff")
		if err := os.WriteFile(pf, patch, 0o600); err != nil {
			f := s.fail(protocol.ReasonPatchFailed, err.Error())
			return &f, false
		}
		if len(patch) > 0 {
			if err := s.r.Git.Apply(ctx, repo, pf); err != nil {
				f := s.fail(protocol.ReasonPatchFailed, "The earlier changes no longer apply to the repository: "+s.log.Mask(err.Error()))
				return &f, false
			}
			s.log.Line("[farm] Applied the changes from earlier steps.")
		}
	}
	for _, d := range []string{"in", "out", "home"} {
		if err := os.MkdirAll(filepath.Join(s.dir, d), 0o700); err != nil {
			f := s.fail(protocol.ReasonSetupFailed, err.Error())
			return &f, false
		}
	}
	if err := s.writeInputs(); err != nil {
		f := s.fail(protocol.ReasonSetupFailed, "Cannot write the step files: "+err.Error())
		return &f, false
	}
	if f := s.prepareServices(ctx); f != nil {
		return f, false
	}
	if err := s.r.Client.Started(ctx, a.StepID, a.Attempt, sha); err != nil {
		if ctx.Err() != nil {
			return &finish{interrupted: true}, false
		}
		if isStale(err) {
			return &finish{silent: true}, false
		}
		f := s.fail(protocol.ReasonSetupFailed, "The server did not accept the start of this step: "+err.Error())
		return &f, false
	}
	return nil, true
}

// scriptRunner is the shell function of run.sh that runs a user script from its
// own file: bash with -e and pipefail when the image has bash, otherwise sh -e.
const scriptRunner = `run_script() { if command -v bash >/dev/null 2>&1; then bash -eo pipefail "$1"; else sh -e "$1"; fi; }
`

// scriptFailedExit is the exit code of run.sh when the script of a test step
// that also has a prompt failed: the agent is not started (spec 7.2). The
// script's own exit code is in /farm/out/script.exit.
const scriptFailedExit = 198

// Files of a test step with a script and a prompt. The script's output goes
// through the named pipe scriptPipePath into script.log in the home folder (the
// tester can read it). A tail follows the file and hands it through the named pipe
// scriptLivePath to the reader that prints the live log. A failed script leaves its
// exit code in script.exit in /farm/out.
const (
	scriptLogPath  = protocol.ContainerHome + "/script.log"
	scriptPipePath = protocol.ContainerHome + "/.script-pipe"
	scriptLivePath = protocol.ContainerHome + "/.script-live"
	scriptExitFile = "script.exit"
	// scriptEndLine is the last line of script.log, followed by a value that is new
	// in every run, so a script that prints this text does not end the live log.
	scriptEndLine = "[farm] End of the script output"
	// scriptDrainTries is how often (0.2 s each) run.sh looks whether the reader has
	// reached the end line, about 30 s. After that the live log is cut, says so, and
	// shows the last lines of script.log.
	scriptDrainTries = 150
	scriptLateTail   = 200
	scriptLateBytes  = 200000
)

// scriptThenAgentPrefix is the part of run.sh of a test step with a script and a
// prompt that runs the script before the agent (spec 7.2, amendments 1, 37, 38).
//   - The output is shown live. The agent's log is parsed as JSON events, so a
//     line that starts with "{" gets one space in front and is never read as an
//     event. No other line is changed, so a secret that spans lines stays hidden.
//   - The script writes to a named pipe and a background cat appends the pipe to
//     script.log. A file on the script's stdout would be truncated when the script
//     writes to /dev/stderr by path ("echo x > /dev/stderr" reopens the file with
//     '>'), and the lines printed before would be gone. Something the script leaves
//     running in the background (a server) keeps writing to script.log, where the
//     tester can read it, and cannot hold the log pipe of the step open.
//   - Three open files on that pipe, never shared: the cat's, the script's (3) and
//     the one of the end line (4). Node makes a stdout that is a pipe non-blocking,
//     and the flag belongs to the open file: a reader that shares it stops at the
//     first empty read. Commands of the script itself still share theirs with a Node
//     server the script left running; that is so on every pipe and WORKER.md says
//     what to do. run.sh reads the flag from /proc and adds a hint: the error text of
//     the command that could not print is usually lost on the same pipe.
//   - The cat opens script.log before the pipe, and the script cannot start before
//     the pipe has a reader, so script.log is open when the script starts.
//   - Nothing is looked up in the home folder after the script: the pipes are open
//     and the process ids are in variables. A script that empties its home folder
//     may cost lines of the log, but run.sh always ends.
//   - The end line goes through the pipe after a line break, so it always starts
//     a line, also when the output has no final newline. It is written in the
//     background, so a full pipe that nobody reads cannot block run.sh. The reader
//     drops the blank lines before it and answers 0 only if it reached it.
//   - When the script has ended, run.sh waits for the reader (a shell read loop is
//     slower than a fast script), at most about 30 s, and not at all when the cat is
//     gone (a full disk). A cat that has closed the pipe can still count as running
//     for a moment; the end line cannot be written then, and that ends the wait too.
//     If the reader did not reach the end line, for whatever reason, the log says
//     that it is cut and shows the last lines from the file, so the error of a failed
//     script is never lost.
//   - The script runs without the agent's credential variables. This only stops
//     accidents; spec 9.2 says what remains.
//   - Only POSIX shell and BusyBox tools are used: it has to run in an Alpine image too.
func (s *Step) scriptThenAgentPrefix() string {
	var b strings.Builder
	b.WriteString("echo '[farm] Running the check'\n")
	fmt.Fprintf(&b, "S=%s; F=%s; L=%s; E='%s'\n", scriptLogPath, scriptPipePath, scriptLivePath, scriptEndLine)
	b.WriteString("M=\"$E $(cat /proc/sys/kernel/random/uuid 2>/dev/null || echo \"$$.$(date +%s)\")\"\n")
	b.WriteString(": > \"$S\"; rm -f \"$F\" \"$L\"; mkfifo \"$F\" \"$L\"\n")
	b.WriteString(`show() { n=0; while IFS= read -r l || [ -n "$l" ]; do case $l in "$M") printf '%s\n' "$E"; return 0;; '') n=$((n+1));; *) while [ $n -gt 0 ]; do echo; n=$((n-1)); done; case $l in '{'*) printf ' %s\n' "$l";; *) printf '%s\n' "$l";; esac;; esac; done; return 1; }` + "\n")
	b.WriteString("cat >> \"$S\" 2>/dev/null < \"$F\" & C=$!\n")
	// the end of the file; when it starts in the middle of a line, that line is left out
	fmt.Fprintf(&b, "last() { if [ \"$(wc -c < \"$S\")\" -gt %d ]; then tail -c %d \"$S\" | tail -n +2; else cat \"$S\"; fi 2>/dev/null; }\n", scriptLateBytes, scriptLateBytes)
	b.WriteString("tail -n +1 -f \"$S\" > \"$L\" 2>/dev/null & T=$!\n")
	b.WriteString("show < \"$L\" & P=$!\n")
	b.WriteString("exec 3>\"$F\" 4>\"$F\"\n")
	unset := ""
	if names := s.credentialNames(); len(names) > 0 {
		unset = "unset " + strings.Join(names, " ") + "; "
	}
	fmt.Fprintf(&b, "( %srun_script /farm/in/check.sh ) < /dev/null >&3 2>&3 3>&- 4>&-\n", unset)
	b.WriteString("rc=$?\n")
	b.WriteString("nb=; while read -r k v; do case $k$v in flags:*[4567]???) nb=1;; esac; done 2>/dev/null < /proc/$$/fdinfo/3\n")
	b.WriteString("full=; kill -0 $C 2>/dev/null || full=1\n")
	b.WriteString("( printf '\\n%s\\n' \"$M\" >&4 ) 2>/dev/null & W=$!\n")
	b.WriteString("exec 3>&- 4>&-\n")
	// w: the writer of the end line ($W) has not been checked yet
	fmt.Fprintf(&b, "i=0; w=1; while [ -z \"$full\" ] && kill -0 $P 2>/dev/null && [ $i -lt %d ]; do sleep 0.2 2>/dev/null || sleep 1; i=$((i+1)); if [ -n \"$w\" ] && ! kill -0 $W 2>/dev/null; then w=; wait $W 2>/dev/null || full=1; fi; done\n", scriptDrainTries)
	b.WriteString("kill $P $T $W 2>/dev/null; wait $P 2>/dev/null; seen=$?\n")
	b.WriteString("if [ -n \"$full\" ]; then echo '[farm] The script output could not be saved to the end. Is the disk full?'; fi\n")
	fmt.Fprintf(&b, "if [ $seen -ne 0 ]; then echo '[farm] The log is cut here. The last lines of the script output:'; last | tail -n %d | show; fi\n", scriptLateTail)
	b.WriteString("if [ -n \"$nb\" ]; then echo '[farm] A program the script left running (often a Node server) made the output non-blocking, so lines of other commands may be missing, or a command may have failed. Start it with its own log file: node server.js > /tmp/server.log 2>&1 &'; fi\n")
	b.WriteString("if [ \"$rc\" -ne 0 ]; then\n")
	fmt.Fprintf(&b, "  echo \"$rc\" > %s/%s; echo \"[farm] The script failed with exit code $rc\"; exit %d\nfi\n", protocol.ContainerOut, scriptExitFile, scriptFailedExit)
	return b.String()
}

// credentialNames are the variables the agent's credential may be in: the ones
// the harness sets and the ones it may have set earlier. Sorted, no repeats.
func (s *Step) credentialNames() []string {
	set := map[string]bool{}
	for _, n := range s.h.SecretEnv() {
		set[n] = true
	}
	for n := range s.h.Env(s.cred) {
		set[n] = true
	}
	return sortedSet(set)
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

const maxSkillBytes = 128 << 10

// writeInputs fills /farm/in: prompt.md, assignment.json, the scripts, the
// skills and the helper files. The user's text is written
// to its own file; it is never placed inside another script.
func (s *Step) writeInputs() error {
	a := s.a
	in := filepath.Join(s.dir, "in")
	aj, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	files := map[string]string{
		protocol.FilePrompt:     a.Prompt,
		protocol.FileAssignment: string(aj) + "\n",
	}
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\n# Generated by farm-node. Do not edit.\nexec 2>&1\ncd /workspace || exit 1\n")
	sb.WriteString(scriptRunner)
	if a.SetupCommand != "" && runsSetup(a) {
		files["setup.sh"] = a.SetupCommand + "\n"
		fmt.Fprintf(&sb, "echo '[farm] Running the setup script'\nrun_script /farm/in/setup.sh < /dev/null\nrc=$?\nif [ \"$rc\" -ne 0 ]; then echo \"[farm] The setup script failed with exit code $rc\"; exit %d; fi\n", setupFailedExit)
	}
	script := strings.TrimSpace(a.Run)
	switch {
	case a.Step.Type == "check" && !runsAgent(a):
		if script == "" {
			return fmt.Errorf("the check %q has no script", a.Step.Name)
		}
		files["check.sh"] = script + "\n"
		sb.WriteString("echo '[farm] Running the check'\nrun_script /farm/in/check.sh < /dev/null\nexit $?\n")
	default:
		if a.Step.Type == "check" && script != "" { // a tester: the script runs first (spec 7.2)
			files["check.sh"] = script + "\n"
			sb.WriteString(s.scriptThenAgentPrefix())
		}
		if strictVerdict(a) { // only the agent of this step writes the verdict
			sb.WriteString("rm -f /farm/out/review.json\n")
		}
		cmd := s.h.Command(a, s.profile)
		q := make([]string, len(cmd))
		for i, c := range cmd {
			q[i] = shQuote(c)
		}
		fmt.Fprintf(&sb, "exec %s < /farm/in/prompt.md\n", strings.Join(q, " "))
	}
	files["run.sh"] = sb.String()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(in, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	if runsAgent(a) && s.profile.Local() {
		for rel, body := range harness.LocalFiles(s.profile) {
			p := filepath.Join(s.dir, "home", filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				return err
			}
		}
	}
	if runsAgent(a) {
		if err := s.writeSkills(in); err != nil {
			return err
		}
		if err := s.writeHelpers(in); err != nil {
			return err
		}
	}
	return nil
}

// writeSkills writes /farm/in/skills/<name>/SKILL.md. The name is validated
// again here: it becomes a folder name.
func (s *Step) writeSkills(in string) error {
	for _, sk := range s.a.Skills {
		if !pipeline.SkillNamePattern.MatchString(sk.Name) {
			s.log.Line("[farm] A skill with an invalid name was skipped.")
			continue
		}
		if len(sk.Body) > maxSkillBytes {
			s.log.Line("[farm] The skill " + sk.Name + " is too large and was skipped.")
			continue
		}
		dir := filepath.Join(in, protocol.DirSkills, sk.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, protocol.FileSkill), []byte(sk.Body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// helperFileName is the name of a Codex helper file. Nothing else but this and
// agents.json is accepted: the name becomes a path on the worker.
var helperFileName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}\.toml$`)

// writeHelpers writes the step's helpers where its program reads them: agents.json
// in /farm/in for Claude, one file per helper in the agents folder of the Codex
// home. The server makes the files; an old server sends only the list, from which
// agents.json is built here. A bad name or too much text fails the step, because
// the prompt already names the helpers.
func (s *Step) writeHelpers(in string) error {
	files := s.a.HelperFiles
	if len(files) == 0 {
		return s.writeSubagents(in)
	}
	total := 0
	for _, f := range files {
		if f.Name != protocol.FileAgents && !helperFileName.MatchString(f.Name) {
			return fmt.Errorf("the server sent a helper file with a name that is not allowed: %q", f.Name)
		}
		total += len(f.Body)
	}
	if total > protocol.MaxHelperFilesBytes {
		return fmt.Errorf("the helper files are larger than %d MB together", protocol.MaxHelperFilesBytes>>20)
	}
	dir := in
	if s.profile.Harness == protocol.HarnessCodex {
		dir = filepath.Join(s.codexHome(), "agents")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	for _, f := range files {
		program := protocol.HarnessCodex
		if f.Name == protocol.FileAgents {
			program = protocol.HarnessClaude
		}
		if program != s.profile.Harness {
			s.log.Line("[farm] The helper file " + f.Name + " is not for this agent program and was left out.")
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, f.Name), []byte(f.Body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// codexHome is the folder on the worker that Codex uses as its home in the
// container: the step's copy of the login (CODEX_HOME), or .codex in the home
// folder when the step runs with an API key.
func (s *Step) codexHome() string {
	if s.cred.Kind == config.KindCodexAuth {
		return filepath.Join(s.dir, "codex-home")
	}
	return filepath.Join(s.dir, "home", ".codex")
}

// writeSubagents writes /farm/in/agents.json for Claude from the list an old
// server sends. Codex ignores subagents (with a log line); the script harness has
// none.
func (s *Step) writeSubagents(in string) error {
	subs := make([]protocol.Subagent, 0, len(s.a.Subagents))
	for _, sa := range s.a.Subagents {
		if sa.Name != "" {
			subs = append(subs, sa)
		}
	}
	if len(subs) == 0 {
		return nil
	}
	switch s.profile.Harness {
	case protocol.HarnessCodex:
		s.log.Line("[farm] Subagents are used only with Claude; this step runs without them.")
		return nil
	case protocol.HarnessClaude:
		b, err := harness.AgentsJSON(subs)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(in, protocol.FileAgents), append(b, '\n'), 0o644)
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	k := make([]string, 0, len(m))
	for n := range m {
		k = append(k, n)
	}
	sort.Strings(k)
	return k
}
