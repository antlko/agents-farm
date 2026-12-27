package llmnode

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/protocol"
)

// HomeEnv overrides the data folder (tests and unusual setups).
const HomeEnv = "FARM_LLM_HOME"

// ResolveHome is the data folder: --home, else FARM_LLM_HOME, else
// %LOCALAPPDATA%\FarmLLM on Windows (a per-user folder, no admin needed). Other
// systems get a folder in the user's config directory, for development only.
func ResolveHome(flag string, getenv func(string) string) (string, error) {
	if flag != "" {
		return filepath.Abs(flag)
	}
	if v := getenv(HomeEnv); v != "" {
		return filepath.Abs(v)
	}
	if runtime.GOOS == "windows" {
		if v := getenv("LOCALAPPDATA"); v != "" {
			return filepath.Join(v, "FarmLLM"), nil
		}
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", errors.New("cannot find a folder for the data; use --home DIR")
	}
	return filepath.Join(d, "farm-llm"), nil
}

// Paths are the files in the data folder.
type Paths struct{ Home string }

func (p Paths) Config() string { return filepath.Join(p.Home, "config.json") }
func (p Paths) Key() string    { return filepath.Join(p.Home, "node.key") }
func (p Paths) State() string  { return filepath.Join(p.Home, "state.json") }
func (p Paths) Lock() string   { return filepath.Join(p.Home, "run.lock") }
func (p Paths) Log() string    { return filepath.Join(p.Home, "farm-llm.log") }

// Config is config.json: where the farm is and where the model server is. The
// node key is a separate file (node.key), never in here.
type Config struct {
	Server    string `json:"server"`
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ModelApp  string `json:"model_app"` // strata, ollama or openai
	ModelPort int    `json:"model_port"`
	// StrataPort is the field of an earlier version (Strata only): read when
	// model_app is missing, never written.
	StrataPort int `json:"strata_port,omitempty"`
	// ShareURL overrides the address found for the sharing listener ("" = find it).
	ShareURL  string `json:"share_url,omitempty"`
	SharePort int    `json:"share_port"`
}

// DefaultSharePort is the port of the Strata sharing listener: the one after the
// app's own. Other servers share on their own port: the model port.
const DefaultSharePort = DefaultStrataPort + 1

// shareDefault is the share port a kind has unless --share-port says otherwise.
func shareDefault(app string, modelPort int) int {
	if app == protocol.HostStrata && modelPort < 65535 {
		return modelPort + 1
	}
	return modelPort
}

func (p Paths) Load() (Config, string, error) {
	b, err := os.ReadFile(p.Config())
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, "", errNotSetUp
	}
	if err != nil {
		return Config{}, "", err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, "", fmt.Errorf("%s is damaged: %v. Run: farm-llm setup", p.Config(), err)
	}
	if _, err := config.ValidateServerURL(c.Server); err != nil {
		return Config{}, "", fmt.Errorf("%s: %v. Run: farm-llm setup", p.Config(), err)
	}
	if c.ModelApp == "" { // saved by a version that knew Strata only
		c.ModelApp, c.ModelPort = protocol.HostStrata, c.StrataPort
	}
	c.StrataPort = 0
	if !protocol.ValidHostKind(c.ModelApp) {
		return Config{}, "", fmt.Errorf("%s: model_app %q is not strata, ollama or openai. Run: farm-llm setup", p.Config(), c.ModelApp)
	}
	if c.ModelPort < 1 || c.ModelPort > 65535 {
		if c.ModelPort = DefaultPort(c.ModelApp); c.ModelPort == 0 {
			return Config{}, "", fmt.Errorf("%s has no model_port. Run: farm-llm setup --model-port N", p.Config())
		}
	}
	if c.SharePort < 1 || c.SharePort > 65535 {
		c.SharePort = shareDefault(c.ModelApp, c.ModelPort)
	}
	kb, err := os.ReadFile(p.Key())
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, "", errNotSetUp
	}
	if err != nil {
		return Config{}, "", err
	}
	key := strings.TrimSpace(string(kb))
	if !strings.HasPrefix(key, protocol.LLMKeyPrefix) {
		return Config{}, "", fmt.Errorf("%s does not hold a key of this program. Run: farm-llm setup", p.Key())
	}
	return c, key, nil
}

var errNotSetUp = errors.New("this machine is not set up yet. Run: farm-llm setup --server URL --token TOKEN")

func (p Paths) Save(c Config, key string) error {
	if err := os.MkdirAll(p.Home, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := config.WriteFileAtomic(p.Config(), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return config.WriteFileAtomic(p.Key(), []byte(key+"\n"), 0o600)
}

// CmdState is the last command this node took, kept on disk so a restart never
// runs an id twice and a running load is followed to its end.
type CmdState struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"` // load or unload ("" in an old file: load)
	Model   string `json:"model"`
	Keep    bool   `json:"keep"`              // a load that keeps the loaded models
	Context int    `json:"context,omitempty"` // a load: the context length asked for (0: the server's own choice)
	// LoadAccepted: the host took the load request (with a context, after the old instance
	// was unloaded), so a ready instance of the model is the new one whatever context it has
	// (the host may load less than asked).
	LoadAccepted bool     `json:"load_accepted,omitempty"`
	Instances    []string `json:"instance_ids,omitempty"` // an unload: the host's ids of the instances being unloaded
	// A load that found the model in the status error at its start: that
	// instance (StaleErrID) is old news and does not fail the new load at once.
	StaleErr   bool   `json:"stale_error,omitempty"`
	StaleErrID string `json:"stale_error_id,omitempty"`
	// JobID is the host's job of a load (Strata runs a load as a job and answers 202
	// at once); JobsBefore is the ids of its jobs before the load was asked (the way
	// to find the job when the answer named none).
	JobID      string   `json:"job_id,omitempty"`
	JobsBefore []string `json:"jobs_before,omitempty"`
	BeforeSet  bool     `json:"before_set,omitempty"`
	Retries    int      `json:"retries,omitempty"`
	State      string   `json:"state"` // running, done, failed
	Message    string   `json:"message"`
	StartedAt  int64    `json:"started_at"` // unix seconds
}

// Report is the form the farm gets it in (nil when no command was ever taken).
func (c CmdState) Report() *protocol.LLMCommandReport {
	if c.ID == 0 {
		return nil
	}
	return &protocol.LLMCommandReport{ID: c.ID, State: c.State, Message: cleanField(c.Message)}
}

func (p Paths) LoadState() CmdState {
	var s CmdState
	if b, err := os.ReadFile(p.State()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	switch s.State {
	case protocol.LLMCmdRunning, protocol.LLMCmdDone, protocol.LLMCmdFailed:
	default:
		return CmdState{}
	}
	return s
}

func (p Paths) SaveState(s CmdState) error {
	if err := os.MkdirAll(p.Home, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(s)
	return config.WriteFileAtomic(p.State(), b, 0o600)
}

// lockStale is how long a lock file may go untouched before it is taken as left
// behind by a program that died.
const lockStale = 20 * time.Second

// lockHeld reports whether a live run holds the lock: the file was touched
// within lockStale AND the process named in it still exists. A run that was
// killed (Stop-Process -Force, a crash) leaves a fresh file behind; its dead pid
// frees it at once. A file without a readable pid counts by its age alone.
func (p Paths) lockHeld(now time.Time) bool {
	fi, err := os.Stat(p.Lock())
	if err != nil || now.Sub(fi.ModTime()) >= lockStale {
		return false
	}
	b, err := os.ReadFile(p.Lock())
	if err != nil {
		return true
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return true
	}
	return pid == os.Getpid() || pidAlive(pid)
}

// AcquireLock marks this run as the only one. The file is touched about every
// five seconds (TouchLock, from its own ticker, so a slow tick cannot let it go
// stale); another run finds it held and refuses to start.
func (p Paths) AcquireLock(now time.Time) error {
	if err := os.MkdirAll(p.Home, 0o700); err != nil {
		return err
	}
	if p.lockHeld(now) {
		return errors.New("farm-llm is already running on this machine (" + p.Lock() + "). Close the other window first")
	}
	return os.WriteFile(p.Lock(), []byte(fmt.Sprint(os.Getpid())), 0o600)
}

func (p Paths) TouchLock(now time.Time) { _ = os.Chtimes(p.Lock(), now, now) }
func (p Paths) ReleaseLock()            { _ = os.Remove(p.Lock()) }

// Running reports whether a run holds the lock now.
func (p Paths) Running(now time.Time) bool { return p.lockHeld(now) }
