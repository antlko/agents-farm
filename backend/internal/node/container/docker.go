// Package container drives the docker CLI (not the SDK, so Docker contexts
// are respected; spec 2). All containers carry farm.* labels.
package container

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"agent-farm/internal/protocol"
)

//go:embed runner.Dockerfile
var runnerDockerfile []byte

//go:embed browser.Dockerfile
var browserTemplate []byte

// RunnerDockerfile is the bundled runner image recipe.
func RunnerDockerfile() []byte { return runnerDockerfile }

// RunnerTag is the local tag of the bundled image: agent-farm-runner:<hash>.
func RunnerTag() string {
	sum := sha256.Sum256(runnerDockerfile)
	return "agent-farm-runner:" + hex.EncodeToString(sum[:6])
}

// browserBase is the placeholder of browser.Dockerfile for the base image.
const browserBase = "{{BASE}}"

// BrowserTemplate is the browser layer recipe with {{BASE}} not yet replaced.
func BrowserTemplate() []byte { return browserTemplate }

// BrowserDockerfile is the recipe of the browser image on top of base (the
// worker's runner image, bundled or its own).
func BrowserDockerfile(base string) []byte {
	return []byte(strings.ReplaceAll(string(browserTemplate), browserBase, base))
}

// BrowserTag is the local tag of the browser image for a base image:
// agent-farm-runner:<hash>-browser. The hash covers the base image name and the
// template, so a new base or a new template gives a new tag; the base's own tag
// does not change.
func BrowserTag(base string) string {
	sum := sha256.Sum256([]byte(base + "\n" + string(browserTemplate)))
	return "agent-farm-runner:" + hex.EncodeToString(sum[:6]) + "-browser"
}

//go:embed opencode.Dockerfile
var opencodeTemplate []byte

// OpenCodeTemplate is the OpenCode layer recipe with {{BASE}} not yet replaced.
func OpenCodeTemplate() []byte { return opencodeTemplate }

// OpenCodeDockerfile is the recipe of the OpenCode image on top of base.
func OpenCodeDockerfile(base string) []byte {
	return []byte(strings.ReplaceAll(string(opencodeTemplate), browserBase, base))
}

// OpenCodeTag is the local tag of the OpenCode image for a base image (the
// runner image, or its browser image): agent-farm-runner:<hash>-opencode.
func OpenCodeTag(base string) string {
	sum := sha256.Sum256([]byte(base + "\n" + string(opencodeTemplate)))
	return "agent-farm-runner:" + hex.EncodeToString(sum[:6]) + "-opencode"
}

// RunnerRepo is the repository part of RunnerTag (used to remove old builds).
const RunnerRepo = "agent-farm-runner"

// Docker runs docker commands.
type Docker struct {
	Bin string // default "docker"
}

// ErrNotInstalled means the docker binary was not found.
var ErrNotInstalled = errors.New("docker is not installed")

// ErrDown means the Docker daemon does not answer.
var ErrDown = errors.New("docker is not running")

func (d *Docker) bin() string {
	if d.Bin != "" {
		return d.Bin
	}
	return "docker"
}

func (d *Docker) cmd(ctx context.Context, extraEnv []string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, d.bin(), args...)
	c.Env = append(os.Environ(), extraEnv...)
	return c
}

// out runs a command and returns trimmed stdout; stderr goes into the error.
func (d *Docker) out(ctx context.Context, args ...string) (string, error) {
	c := d.cmd(ctx, nil, args...)
	var so, se bytes.Buffer
	c.Stdout, c.Stderr = &so, &se
	if err := c.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", ErrNotInstalled
		}
		msg := strings.TrimSpace(se.String())
		if msg == "" {
			msg = err.Error()
		}
		return so.String(), &CmdError{Args: args, Message: msg}
	}
	return strings.TrimSpace(so.String()), nil
}

// CmdError is a failed docker command.
type CmdError struct {
	Args    []string
	Message string
}

func (e *CmdError) Error() string {
	n := ""
	if len(e.Args) > 0 {
		n = e.Args[0]
	}
	return "docker " + n + " failed: " + e.Message
}

// IsNoSuchObject reports whether err says the container or network is gone.
func IsNoSuchObject(err error) bool {
	var ce *CmdError
	return errors.As(err, &ce) && strings.Contains(strings.ToLower(ce.Message), "no such")
}

// Info is what the worker needs from `docker info`.
type Info struct {
	NCPU          int    `json:"NCPU"`
	MemTotal      int64  `json:"MemTotal"`
	ServerVersion string `json:"ServerVersion"`
	OSType        string `json:"OSType"`
	OS            string `json:"OperatingSystem"`
}

// MemTotalMB is Docker's memory in MB.
func (i Info) MemTotalMB() int { return int(i.MemTotal / (1 << 20)) }

// Info runs `docker info`. ErrDown / ErrNotInstalled explain failures.
func (d *Docker) Info(ctx context.Context) (Info, error) {
	s, err := d.out(ctx, "info", "--format", "{{json .}}")
	if err != nil {
		if errors.Is(err, ErrNotInstalled) {
			return Info{}, err
		}
		return Info{}, fmt.Errorf("%w: %v", ErrDown, err)
	}
	var i Info
	if err := json.Unmarshal([]byte(s), &i); err != nil {
		return Info{}, fmt.Errorf("%w: unreadable answer from docker info", ErrDown)
	}
	return i, nil
}

// ImageExists reports whether an image is present locally. Only "no such
// image" means missing: any other failure (Docker down, a timeout, a
// permission error) is returned as an error, so it is reported as a Docker
// problem and not as a missing runner image.
func (d *Docker) ImageExists(ctx context.Context, image string) (bool, error) {
	_, err := d.out(ctx, "image", "inspect", "--format", "{{.Id}}", image)
	switch {
	case err == nil:
		return true, nil
	case IsNoSuchObject(err):
		return false, nil
	case errors.Is(err, ErrNotInstalled):
		return false, err
	}
	return false, fmt.Errorf("%w: %v", ErrDown, err)
}

// Pull downloads an image, streaming progress to w.
func (d *Docker) Pull(ctx context.Context, image string, w io.Writer) error {
	c := d.cmd(ctx, nil, "pull", image)
	c.Stdout, c.Stderr = w, w
	return c.Run()
}

// Build builds an image from a Dockerfile on stdin (no build context),
// streaming progress to w.
func (d *Docker) Build(ctx context.Context, tag string, dockerfile []byte, w io.Writer) error {
	c := d.cmd(ctx, nil, "build", "--progress=plain", "--label", "farm.image=runner", "-t", tag, "-")
	c.Stdin = bytes.NewReader(dockerfile)
	c.Stdout, c.Stderr = w, w
	return c.Run()
}

// BuildOpenCode builds the OpenCode image tag on top of base, writing the build
// log to w. Setup and a step on a model machine share it.
func (d *Docker) BuildOpenCode(ctx context.Context, tag, base string, w io.Writer) error {
	return d.Build(ctx, tag, OpenCodeDockerfile(base), w)
}

// RemoveImage deletes an image.
func (d *Docker) RemoveImage(ctx context.Context, image string) error {
	_, err := d.out(ctx, "image", "rm", "-f", image)
	return err
}

// Images lists image references (repo:tag) of a repository.
func (d *Docker) Images(ctx context.Context, repo string) ([]string, error) {
	s, err := d.out(ctx, "images", "--format", "{{.Repository}}:{{.Tag}}", repo)
	if err != nil || s == "" {
		return nil, err
	}
	return strings.Split(s, "\n"), nil
}

// Mount is a bind mount.
type Mount struct {
	Host, Container string
	ReadOnly        bool
}

// The container log options (see argsWith): at most two files of 50 MB each.
const (
	LogMaxSize = "max-size=50m"
	LogMaxFile = "max-file=2"
)

// RunSpec describes one container.
type RunSpec struct {
	Name        string
	Image       string
	Network     string // "" = default bridge; "none" = no network
	Labels      map[string]string
	User        string
	CPUs        int
	MemoryMB    int
	PidsLimit   int
	Mounts      []Mount
	Tmpfs       []string
	Env         map[string]string // values never reach argv (except HOME) nor the docker client's environment (except multi-line ones)
	Workdir     string
	Entrypoint  string
	Args        []string
	ReadOnlyFS  bool
	NoNewPrivs  bool
	DropAllCaps bool
	// AddHosts are extra host entries ("host.docker.internal:host-gateway"), so a
	// container on plain Linux Docker Engine reaches a server on the host.
	AddHosts []string
	// CapAdd are capabilities given back after DropAllCaps (a service container).
	CapAdd []string
	// NetworkAliases are extra names the container answers to on its network.
	NetworkAliases []string
	// Health sets the health check (nil: the image's own). See healthArgs.
	Health *protocol.ServiceHealth
}

// healthArgs turns a service's health check into docker flags. The test goes
// through --health-cmd, which Docker always runs in a shell: the words of CMD are
// quoted, CMD-SHELL is passed as it is. A test is only set when it is given; the
// times apply to the image's own check too. Disable (or NONE) turns the check off.
func healthArgs(h *protocol.ServiceHealth) []string {
	if h == nil {
		return nil
	}
	if h.Disable || (len(h.Test) > 0 && h.Test[0] == "NONE") {
		return []string{"--no-healthcheck"}
	}
	var a []string
	if len(h.Test) >= 2 {
		switch h.Test[0] {
		case "CMD":
			q := make([]string, 0, len(h.Test)-1)
			for _, w := range h.Test[1:] {
				q = append(q, shellQuote(w))
			}
			a = append(a, "--health-cmd", strings.Join(q, " "))
		case "CMD-SHELL":
			a = append(a, "--health-cmd", strings.Join(h.Test[1:], " "))
		}
	}
	if h.IntervalS > 0 {
		a = append(a, "--health-interval", strconv.Itoa(h.IntervalS)+"s")
	}
	if h.TimeoutS > 0 {
		a = append(a, "--health-timeout", strconv.Itoa(h.TimeoutS)+"s")
	}
	if h.StartPeriodS > 0 {
		a = append(a, "--health-start-period", strconv.Itoa(h.StartPeriodS)+"s")
	}
	if h.Retries > 0 {
		a = append(a, "--health-retries", strconv.Itoa(h.Retries))
	}
	return a
}

// shellQuote quotes one word for sh: plain words stay as they are.
func shellQuote(w string) string {
	if w != "" && strings.Trim(w, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./:=@%+,") == "" {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

// ReservedEnvName reports whether a container variable name could redirect
// or subvert the docker client or the programs around it. Project secrets may
// not use such names.
func ReservedEnvName(n string) bool { return protocol.ReservedSecretName(n) }

// ErrReservedEnv is returned for a multi-line value under a reserved name.
var ErrReservedEnv = errors.New("a container variable with a reserved name cannot hold a multi-line value")

func multiLine(v string) bool { return strings.ContainsAny(v, "\n\r") }

// args builds the docker argv. Variables go three ways: HOME on argv (it is
// not secret); single-line values into envFile (the caller writes it to a
// 0600 file and passes its path as --env-file; the content is returned in
// envFile and the path placeholder is envFilePath); multi-line values, which
// --env-file cannot carry, as `-e NAME` with the value in the client
// environment (env). Only names that are not reserved may take that last way.
func (s RunSpec) args(detached bool) (args []string, env []string, envFile []byte, err error) {
	return s.argsWith(detached, "")
}

func (s RunSpec) argsWith(detached bool, envFilePath string) (args []string, env []string, envFile []byte, err error) {
	args = []string{"run", "--init"}
	if detached {
		args = append(args, "-d")
	} else {
		args = append(args, "--rm")
	}
	// The container's output is kept by Docker on the worker's disk for as long as
	// the container exists: without a cap, a step that prints without end fills it.
	// The json-file driver is named so the options below always apply and
	// `docker logs --follow` keeps working; it follows the log across a rotation.
	args = append(args, "--log-driver", "json-file", "--log-opt", LogMaxSize, "--log-opt", LogMaxFile)
	if s.Name != "" {
		args = append(args, "--name", s.Name)
	}
	if s.Network != "" {
		args = append(args, "--network", s.Network)
	}
	for _, al := range s.NetworkAliases {
		args = append(args, "--network-alias", al)
	}
	keys := make([]string, 0, len(s.Labels))
	for k := range s.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+s.Labels[k])
	}
	if s.User != "" {
		args = append(args, "--user", s.User)
	}
	if s.CPUs > 0 {
		args = append(args, "--cpus", strconv.Itoa(s.CPUs))
	}
	if s.MemoryMB > 0 {
		m := strconv.Itoa(s.MemoryMB) + "m"
		args = append(args, "--memory", m, "--memory-swap", m)
	}
	if s.PidsLimit > 0 {
		args = append(args, "--pids-limit", strconv.Itoa(s.PidsLimit))
	}
	if s.DropAllCaps {
		args = append(args, "--cap-drop", "ALL")
	}
	for _, c := range s.CapAdd {
		args = append(args, "--cap-add", c)
	}
	if s.NoNewPrivs {
		args = append(args, "--security-opt", "no-new-privileges")
	}
	if s.ReadOnlyFS {
		args = append(args, "--read-only")
	}
	for _, t := range s.Tmpfs {
		args = append(args, "--tmpfs", t)
	}
	for _, m := range s.Mounts {
		v := m.Host + ":" + m.Container
		if m.ReadOnly {
			v += ":ro"
		}
		args = append(args, "-v", v)
	}
	names := make([]string, 0, len(s.Env))
	for k := range s.Env {
		names = append(names, k)
	}
	sort.Strings(names)
	var file bytes.Buffer
	for _, k := range names {
		v := s.Env[k]
		switch {
		case k == "HOME":
			args = append(args, "-e", "HOME="+v)
		case multiLine(v):
			// FARM_SECRET_* is the farm's own copy of a project secret in a service
			// container: no program reads it, so it may hold a private key.
			if ReservedEnvName(k) && !strings.HasPrefix(k, "FARM_SECRET_") {
				return nil, nil, nil, fmt.Errorf("%w (%s)", ErrReservedEnv, k)
			}
			args = append(args, "-e", k) // value comes from the client environment
			env = append(env, k+"="+v)
		default:
			file.WriteString(k + "=" + v + "\n")
		}
	}
	if file.Len() > 0 {
		envFile = file.Bytes()
		args = append(args, "--env-file", envFilePath)
	}
	for _, h := range s.AddHosts {
		args = append(args, "--add-host", h)
	}
	args = append(args, healthArgs(s.Health)...)
	if s.Workdir != "" {
		args = append(args, "-w", s.Workdir)
	}
	if s.Entrypoint != "" {
		args = append(args, "--entrypoint", s.Entrypoint)
	}
	args = append(args, s.Image)
	args = append(args, s.Args...)
	return args, env, envFile, nil
}

// Argv returns the docker argv for a spec (for tests: it never holds values).
func (s RunSpec) Argv(detached bool) []string { a, _, _, _ := s.args(detached); return a }

// prepared builds argv and writes the 0600 env file; done removes it.
func (s RunSpec) prepared(detached bool) (args, env []string, done func(), err error) {
	done = func() {}
	_, _, file, err := s.argsWith(detached, "")
	if err != nil {
		return nil, nil, done, err
	}
	path := ""
	if len(file) > 0 {
		f, err := os.CreateTemp("", "farm-env-*")
		if err != nil {
			return nil, nil, done, err
		}
		path = f.Name()
		done = func() { _ = os.Remove(path) }
		_ = f.Chmod(0o600)
		if _, err := f.Write(file); err != nil {
			f.Close()
			done()
			return nil, nil, func() {}, err
		}
		if err := f.Close(); err != nil {
			done()
			return nil, nil, func() {}, err
		}
	}
	args, env, _, err = s.argsWith(detached, path)
	if err != nil {
		done()
		return nil, nil, func() {}, err
	}
	return args, env, done, nil
}

// Start runs a detached container and returns its id.
func (d *Docker) Start(ctx context.Context, s RunSpec) (string, error) {
	args, env, done, err := s.prepared(true)
	if err != nil {
		return "", err
	}
	defer done()
	c := d.cmd(ctx, env, args...)
	var so, se bytes.Buffer
	c.Stdout, c.Stderr = &so, &se
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(se.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", &CmdError{Args: args, Message: msg}
	}
	lines := strings.Split(strings.TrimSpace(so.String()), "\n")
	return strings.TrimSpace(lines[len(lines)-1]), nil
}

// RunOnce runs a container in the foreground and removes it. It returns the
// exit code and the combined output.
func (d *Docker) RunOnce(ctx context.Context, s RunSpec) (int, string, error) {
	args, env, done, perr := s.prepared(false)
	if perr != nil {
		return 0, "", perr
	}
	defer done()
	c := d.cmd(ctx, env, args...)
	var buf bytes.Buffer
	c.Stdout, c.Stderr = &buf, &buf
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), buf.String(), nil
	}
	return 0, buf.String(), err
}

// State is the part of `docker inspect` the worker uses.
type State struct {
	Running   bool   `json:"Running"`
	Status    string `json:"Status"`
	ExitCode  int    `json:"ExitCode"`
	OOMKilled bool   `json:"OOMKilled"`
	Error     string `json:"Error"`
	// Health is set when the container has a health check (Status: starting,
	// healthy or unhealthy).
	Health *struct {
		Status string `json:"Status"`
	} `json:"Health"`
}

// Inspect returns the container state; IsNoSuchObject(err) when it is gone.
func (d *Docker) Inspect(ctx context.Context, id string) (State, error) {
	s, err := d.out(ctx, "inspect", "--format", "{{json .State}}", id)
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal([]byte(s), &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// ErrUnreadable means docker answered with something this program cannot read.
var ErrUnreadable = errors.New("unreadable answer from docker")

// Env returns the environment a container was created with;
// IsNoSuchObject(err) when it is gone. The values are secret: never log them.
func (d *Docker) Env(ctx context.Context, id string) (map[string]string, error) {
	s, err := d.out(ctx, "inspect", "--format", "{{json .Config.Env}}", id)
	if err != nil {
		return nil, err
	}
	var list []string
	if json.Unmarshal([]byte(s), &list) != nil {
		return nil, ErrUnreadable // without the text, which may hold values
	}
	env := make(map[string]string, len(list))
	for _, kv := range list {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	return env, nil
}

// LogStream is a following `docker logs` process.
type LogStream struct {
	R   io.ReadCloser
	cmd *exec.Cmd
	w   *os.File
}

// Wait waits for the process to end (after R reaches EOF or Close).
func (l *LogStream) Wait() error { return l.cmd.Wait() }

// Close stops the stream.
func (l *LogStream) Close() error {
	if l.cmd.Process != nil {
		_ = l.cmd.Process.Kill()
	}
	_ = l.R.Close()
	return nil
}

// Logs follows a container's output from the start (stdout and stderr in
// one ordered stream). It ends when the container stops.
func (d *Docker) Logs(ctx context.Context, id string) (*LogStream, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	c := d.cmd(ctx, nil, "logs", "--follow", id)
	c.Stdout, c.Stderr = w, w
	if err := c.Start(); err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	w.Close() // the child holds its own copy
	return &LogStream{R: r, cmd: c}, nil
}

// Kill stops a container immediately (no error if already gone).
func (d *Docker) Kill(ctx context.Context, id string) error {
	_, err := d.out(ctx, "kill", id)
	if err != nil && (IsNoSuchObject(err) || strings.Contains(err.Error(), "is not running")) {
		return nil
	}
	return err
}

// Remove force-removes a container (no error if already gone).
func (d *Docker) Remove(ctx context.Context, id string) error {
	_, err := d.out(ctx, "rm", "-f", "-v", id)
	if err != nil && IsNoSuchObject(err) {
		return nil
	}
	return err
}

// NetworkCreate makes a labelled bridge network.
func (d *Docker) NetworkCreate(ctx context.Context, name string, labels map[string]string) error {
	args := []string{"network", "create"}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+labels[k])
	}
	_, err := d.out(ctx, append(args, name)...)
	return err
}

// NetworkRemove deletes a network (no error if gone).
func (d *Docker) NetworkRemove(ctx context.Context, name string) error {
	_, err := d.out(ctx, "network", "rm", name)
	if err != nil && IsNoSuchObject(err) {
		return nil
	}
	return err
}

// Item is a listed container or network.
type Item struct {
	ID, Name string
	Step     int64
	Attempt  int
	// Service is the name of a service container (label farm.service); "" for a
	// step container.
	Service string
}

func parseItems(s string) []Item {
	var out []Item
	for _, ln := range strings.Split(s, "\n") {
		f := strings.Split(strings.TrimSpace(ln), "|")
		if len(f) < 2 || f[0] == "" {
			continue
		}
		it := Item{ID: f[0], Name: f[1]}
		if len(f) >= 4 {
			it.Step, _ = strconv.ParseInt(f[2], 10, 64)
			it.Attempt, _ = strconv.Atoi(f[3])
		}
		if len(f) >= 5 {
			it.Service = f[4]
		}
		out = append(out, it)
	}
	return out
}

// ListContainers lists all containers (running or not) labelled with home.
func (d *Docker) ListContainers(ctx context.Context, home string) ([]Item, error) {
	s, err := d.out(ctx, "ps", "-a", "--filter", "label="+protocol.LabelHome+"="+home, "--format",
		`{{.ID}}|{{.Names}}|{{.Label "`+protocol.LabelStep+`"}}|{{.Label "`+protocol.LabelAttempt+`"}}|{{.Label "`+protocol.LabelService+`"}}`)
	return parseItems(s), err
}

// FindContainer finds the step container of a step attempt by labels. A service
// container of the same attempt (label farm.service) is never returned.
func (d *Docker) FindContainer(ctx context.Context, home string, step int64, attempt int) (string, bool, error) {
	items, err := d.StepContainers(ctx, home, step, attempt)
	if err != nil {
		return "", false, err
	}
	for _, it := range items {
		if it.Service == "" {
			return it.ID, true, nil
		}
	}
	return "", false, nil
}

// StepContainers lists every container of a step attempt (running or not): its
// step container and its service containers.
func (d *Docker) StepContainers(ctx context.Context, home string, step int64, attempt int) ([]Item, error) {
	s, err := d.out(ctx, "ps", "-a",
		"--filter", "label="+protocol.LabelHome+"="+home,
		"--filter", "label="+protocol.LabelStep+"="+strconv.FormatInt(step, 10),
		"--filter", "label="+protocol.LabelAttempt+"="+strconv.Itoa(attempt),
		"--format", `{{.ID}}|{{.Names}}|{{.Label "`+protocol.LabelStep+`"}}|{{.Label "`+protocol.LabelAttempt+`"}}|{{.Label "`+protocol.LabelService+`"}}`)
	if err != nil {
		return nil, err
	}
	return parseItems(s), nil
}

// LogTail returns the last n lines of a container's output (stdout and stderr).
func (d *Docker) LogTail(ctx context.Context, id string, n int) (string, error) {
	c := d.cmd(ctx, nil, "logs", "--tail", strconv.Itoa(n), id)
	var buf bytes.Buffer
	c.Stdout, c.Stderr = &buf, &buf
	err := c.Run()
	return buf.String(), err
}

// ListNetworks lists networks labelled with home.
func (d *Docker) ListNetworks(ctx context.Context, home string) ([]Item, error) {
	s, err := d.out(ctx, "network", "ls", "--filter", "label="+protocol.LabelHome+"="+home, "--format", "{{.ID}}|{{.Name}}")
	return parseItems(s), err
}

// PeakMemoryMB samples a container's memory use (0 when unknown).
func (d *Docker) MemoryMB(ctx context.Context, id string) int {
	s, err := d.out(ctx, "stats", "--no-stream", "--format", "{{.MemUsage}}", id)
	if err != nil {
		return 0
	}
	return ParseMemUsage(s)
}

// ParseMemUsage parses "123.4MiB / 4GiB" into whole MB used.
func ParseMemUsage(s string) int {
	used := strings.TrimSpace(strings.SplitN(s, "/", 2)[0])
	units := []struct {
		suf string
		mul float64
	}{{"GiB", 1024}, {"MiB", 1}, {"KiB", 1.0 / 1024}, {"GB", 1000 * 1000 * 1000 / 1048576.0}, {"MB", 1000 * 1000 / 1048576.0}, {"kB", 1000 / 1048576.0}, {"B", 1 / 1048576.0}}
	for _, u := range units {
		if strings.HasSuffix(used, u.suf) {
			f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(used, u.suf)), 64)
			if err != nil {
				return 0
			}
			return int(f * u.mul)
		}
	}
	return 0
}
