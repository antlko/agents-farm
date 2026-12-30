// Package config holds the worker's on-disk layout, config.yaml and the
// stored agent credentials (spec 7.1, 7.4).
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// EnvHome is the environment variable that moves the worker home.
const EnvHome = "FARM_NODE_HOME"

// DefaultHomeName is the folder under the user's home directory.
const DefaultHomeName = ".farm-node"

// Slots is the slot count: 0 means "auto".
type Slots int

// MarshalYAML writes "auto" or the number.
func (s Slots) MarshalYAML() (any, error) {
	if s <= 0 {
		return "auto", nil
	}
	return int(s), nil
}

// UnmarshalYAML accepts "auto" or a positive integer.
func (s *Slots) UnmarshalYAML(n *yaml.Node) error {
	v := strings.TrimSpace(n.Value)
	if v == "" || v == "auto" {
		*s = 0
		return nil
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 1 {
		return fmt.Errorf("slots must be \"auto\" or a number of 1 or more, got %q", v)
	}
	*s = Slots(i)
	return nil
}

// ParseSlots parses the --slots flag value.
func ParseSlots(v string) (Slots, error) {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" || v == "auto" {
		return 0, nil
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 1 {
		return 0, fmt.Errorf("--slots must be \"auto\" or a number of 1 or more, got %q", v)
	}
	return Slots(i), nil
}

// Profile is one agent profile (a name bound to a harness).
type Profile struct {
	Harness       string `yaml:"harness"`
	Model         string `yaml:"model"`
	MaxConcurrent int    `yaml:"max_concurrent,omitempty"`
	Path          string `yaml:"path,omitempty"` // script harness only
	// Endpoint makes the profile a local one: the address of a model server as
	// a container sees it (http://host.docker.internal:8080). Model is then the
	// model on that server and Context its window in tokens.
	Endpoint string `yaml:"endpoint,omitempty"`
	Context  int    `yaml:"context,omitempty"`
	// Effort is the reasoning effort of one step on a local model (the farm sends it with
	// the assignment: AssignmentLocal.Effort for a model machine, Assignment.Effort for a
	// local profile of the worker). "" = the server's choice. It is
	// never read from or written to the config file.
	Effort string `yaml:"-"`
}

// DefaultContext is the context window assumed for a local model, in tokens.
const DefaultContext = 65536

// Local reports whether the profile runs on a model served on a URL.
func (p Profile) Local() bool { return p.Endpoint != "" }

// LocalModelAuto is the model name that means "whatever the server has loaded":
// the worker asks the server for its first model before each step, so a model
// switched on the server does not break the profile.
const LocalModelAuto = "auto"

// AutoModel reports whether a local profile follows the server's loaded model.
func (p Profile) AutoModel() bool { return p.Local() && p.Model == LocalModelAuto }

// ContextTokens is the context window of a local profile.
func (p Profile) ContextTokens() int {
	if p.Context > 0 {
		return p.Context
	}
	return DefaultContext
}

// Runner selects the container image for steps.
type Runner struct {
	Image string `yaml:"image"`
	// Browser adds Chromium on top of the runner image for steps that need a
	// browser (set by `farm-node setup`: its question or --browser). Off until then; nothing is
	// downloaded until the user asks for it.
	Browser bool `yaml:"browser,omitempty"`
}

// BaseImage is the runner image steps use: runner.image, else the bundled one
// (bundled is its tag).
func (c Config) BaseImage(bundled string) string {
	if c.Runner.Image != "" {
		return c.Runner.Image
	}
	return bundled
}

// Retention controls the janitor.
type Retention struct {
	FailedStepHours     int `yaml:"failed_step_hours"`
	StepLogDays         int `yaml:"step_log_days"`
	CacheMaxDiskPercent int `yaml:"cache_max_disk_percent"`
}

// Config is config.yaml.
type Config struct {
	Server          string             `yaml:"server"`
	Name            string             `yaml:"name"`
	Slots           Slots              `yaml:"slots"`
	MinFreeDiskGB   int                `yaml:"min_free_disk_gb"`
	AllowLocalRepos bool               `yaml:"allow_local_repos"`
	Profiles        map[string]Profile `yaml:"profiles"`
	Runner          Runner             `yaml:"runner"`
	Retention       Retention          `yaml:"retention"`
	NoService       bool               `yaml:"no_service,omitempty"` // set by setup --no-service: a deliberate choice
}

// Default returns a config with the documented defaults.
func Default() Config {
	return Config{
		MinFreeDiskGB: 10,
		Profiles:      map[string]Profile{},
		Retention:     Retention{FailedStepHours: 24, StepLogDays: 7, CacheMaxDiskPercent: 80},
	}
}

// MaxConcurrentFor returns the effective max_concurrent of a profile.
func (c Config) MaxConcurrentFor(name string) int {
	p, ok := c.Profiles[name]
	if !ok || p.MaxConcurrent < 1 {
		if p.Local() {
			return 1 // a local server usually answers one request at a time
		}
		return 2
	}
	return p.MaxConcurrent
}

// Paths resolves every file under the worker home.
type Paths struct{ Home string }

// ResolveHome picks the home directory: --home, then FARM_NODE_HOME, then
// ~/.farm-node. userHome is the user's home directory (HOME).
func ResolveHome(flag string, getenv func(string) string, userHome string) (string, error) {
	h := strings.TrimSpace(flag)
	if h == "" {
		h = strings.TrimSpace(getenv(EnvHome))
	}
	if h == "" {
		if userHome == "" {
			return "", errors.New("cannot find your home directory. Set FARM_NODE_HOME or pass --home DIR")
		}
		h = filepath.Join(userHome, DefaultHomeName)
	}
	if strings.HasPrefix(h, "~/") && userHome != "" {
		h = filepath.Join(userHome, h[2:])
	}
	abs, err := filepath.Abs(h)
	if err != nil {
		return "", fmt.Errorf("bad home directory %q: %w", h, err)
	}
	return abs, nil
}

// File and directory locations.
func (p Paths) ConfigFile() string     { return filepath.Join(p.Home, "config.yaml") }
func (p Paths) KeyFile() string        { return filepath.Join(p.Home, "node.key") }
func (p Paths) StateDB() string        { return filepath.Join(p.Home, "state.db") }
func (p Paths) LockFile() string       { return filepath.Join(p.Home, "node.lock") }
func (p Paths) WorkDir() string        { return filepath.Join(p.Home, "work") }
func (p Paths) LogsDir() string        { return filepath.Join(p.Home, "logs") }
func (p Paths) NodeLog() string        { return filepath.Join(p.Home, "logs", "node.log") }
func (p Paths) StepLogsDir() string    { return filepath.Join(p.Home, "logs", "steps") }
func (p Paths) CacheGitDir() string    { return filepath.Join(p.Home, "cache", "git") }
func (p Paths) CredentialsDir() string { return filepath.Join(p.Home, "credentials") }

// StepDir is the folder of one step attempt: work/step-<id>-<attempt>.
func (p Paths) StepDir(stepID int64, attempt int) string {
	return filepath.Join(p.WorkDir(), fmt.Sprintf("step-%d-%d", stepID, attempt))
}

// StepLog is the local log file of one step attempt.
func (p Paths) StepLog(stepID int64, attempt int) string {
	return filepath.Join(p.StepLogsDir(), fmt.Sprintf("%d-%d.log", stepID, attempt))
}

// EnsureDirs creates the layout with private permissions.
func (p Paths) EnsureDirs() error {
	for _, d := range []string{p.Home, p.WorkDir(), p.LogsDir(), p.StepLogsDir(), p.CacheGitDir(), p.CredentialsDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("cannot create %s: %w", d, err)
		}
	}
	return os.Chmod(p.CredentialsDir(), 0o700)
}

// ErrNotSetUp means config.yaml or node.key is missing.
var ErrNotSetUp = errors.New("this machine is not set up as a worker")

// Load reads config.yaml. A missing file returns ErrNotSetUp.
func Load(p Paths) (Config, error) {
	b, err := os.ReadFile(p.ConfigFile())
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, ErrNotSetUp
	}
	if err != nil {
		return Config{}, fmt.Errorf("cannot read %s: %w", p.ConfigFile(), err)
	}
	c := Default()
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("%s is not valid: %v. Fix the file or run: farm-node setup", p.ConfigFile(), err)
	}
	if c.Profiles == nil {
		c.Profiles = map[string]Profile{}
	}
	for n, pr := range c.Profiles { // a hand-edited address: spaces, a trailing slash or /v1
		if u, err := ValidateEndpoint(pr.Endpoint); pr.Endpoint != "" && err == nil {
			pr.Endpoint = u
			c.Profiles[n] = pr
		}
	}
	if err := c.Validate(); err != nil {
		return Config{}, fmt.Errorf("%s: %v", p.ConfigFile(), err)
	}
	return c, nil
}

var profileName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Validate checks values that would break the daemon later.
func (c Config) Validate() error {
	if c.Server != "" {
		if _, err := ValidateServerURL(c.Server); err != nil {
			return err
		}
	}
	for n, p := range c.Profiles {
		if !profileName.MatchString(n) {
			return fmt.Errorf("profile name %q must be lowercase letters, digits, - or _", n)
		}
		if p.Endpoint != "" {
			if n == "claude" || n == "codex" {
				return fmt.Errorf("profile %q has an endpoint, but its name is the name of an agent whose sign-in it would share. Rename it, e.g. local", n)
			}
			if p.Harness == "script" {
				return fmt.Errorf("profile %q: a script profile cannot have an endpoint", n)
			}
			if _, err := ValidateEndpoint(p.Endpoint); err != nil {
				return fmt.Errorf("profile %q: %v", n, err)
			}
			// an empty model is allowed: setup asks the server for one when it can
			if err := ValidateModelName(p.Model); p.Model != "" && err != nil {
				return fmt.Errorf("profile %q: %v", n, err)
			}
			if p.Context < 0 {
				return fmt.Errorf("profile %q: context cannot be negative", n)
			}
		} else if p.Harness == "opencode" {
			return fmt.Errorf("profile %q uses the opencode harness, which needs an endpoint, e.g. endpoint: http://host.docker.internal:8080", n)
		}
		switch p.Harness {
		case "claude", "codex", "opencode":
		case "script":
			if !filepath.IsAbs(p.Path) {
				return fmt.Errorf("profile %q uses the script harness and needs an absolute path, e.g. path: /home/me/agent.sh", n)
			}
		default:
			return fmt.Errorf("profile %q has harness %q; use claude, codex, opencode or script", n, p.Harness)
		}
	}
	if c.MinFreeDiskGB < 0 {
		return errors.New("min_free_disk_gb cannot be negative")
	}
	return nil
}

// Save writes config.yaml atomically.
func Save(p Paths, c Config) error {
	if err := os.MkdirAll(p.Home, 0o700); err != nil {
		return err
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return WriteFileAtomic(p.ConfigFile(), b, 0o600)
}

// WriteFileAtomic writes via a temp file and rename, with the given mode.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// LoadKey reads node.key. A missing file returns ErrNotSetUp.
func LoadKey(p Paths) (string, error) {
	b, err := os.ReadFile(p.KeyFile())
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotSetUp
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// SaveKey writes node.key readable by the owner only.
func SaveKey(p Paths, key string) error {
	if err := os.MkdirAll(p.Home, 0o700); err != nil {
		return err
	}
	return WriteFileAtomic(p.KeyFile(), []byte(key+"\n"), 0o600)
}

// ValidateServerURL normalises the server address. Plain http is accepted
// for localhost only (spec 7.5 rule 7).
func ValidateServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme == "" {
		return "", fmt.Errorf("%q is not a server address. Use the address from the dashboard, like https://farm.example.ts.net", raw)
	}
	if u.User != nil {
		return "", errors.New("the server address must not contain a user name or password")
	}
	host := u.Hostname()
	switch u.Scheme {
	case "https":
	case "http":
		if !IsLocalHost(host) {
			return "", fmt.Errorf("%q uses plain http, which is only allowed for localhost. Use the https address of the server", raw)
		}
	default:
		return "", fmt.Errorf("%q must start with https://", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}

// ValidateEndpoint checks the address of a model server and returns it without
// a trailing slash and without a trailing /v1. Any host is allowed (this
// machine through host.docker.internal, another one on the LAN or Tailscale);
// plain http is expected. A user name, password, query or fragment is not.
func ValidateEndpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%q is not a model address. Use http:// or https:// and a host, like http://host.docker.internal:8080", raw)
	}
	if u.User != nil {
		return "", errors.New("the model address must not contain a user name or password; the key is stored with: farm-node login NAME")
	}
	if u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, " \t\r\n\"'`$\\") {
		return "", fmt.Errorf("%q is not a plain address (no spaces, quotes, query or fragment)", raw)
	}
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(p, "/v1")
	u.Path, u.RawPath = strings.TrimRight(p, "/"), ""
	return u.String(), nil
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$`)

// ValidateModelName checks a model name from a server: it goes into commands,
// files and JSON, so only plain characters are accepted.
func ValidateModelName(m string) error {
	if !modelName.MatchString(m) {
		return fmt.Errorf("the model name %q is not allowed: use letters, digits and . _ : / @ + - (at most 128)", m)
	}
	return nil
}

// IsLocalHost reports whether host is localhost or a loopback address.
func IsLocalHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
