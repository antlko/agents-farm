// Package gitx runs git on the host under the rules of spec 7.5:
//   - every call gets GIT_CONFIG_NOSYSTEM=1, GIT_CONFIG_GLOBAL=/dev/null,
//     GIT_TERMINAL_PROMPT=0 and core.hooksPath=/dev/null (plus fsmonitor off);
//   - the password goes through GIT_ASKPASS and an env var, never into a URL,
//     a config file, an argument or a log;
//   - pushes go only to refs under farm/.
//
// Host git must never run inside a folder an agent has touched. This package
// is only pointed at the bare cache and at fresh clones made by the worker.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"agent-farm/internal/protocol"
)

// Askpass environment: `farm-node` itself is the GIT_ASKPASS program in a
// hidden mode (spec 7.5 rule 3).
const (
	EnvAskpass     = "FARM_NODE_ASKPASS"
	EnvAskpassUser = "FARM_NODE_GIT_USER"
	EnvAskpassPass = "FARM_NODE_GIT_PASS"
	// EnvAskpassOrigin is the only origin (scheme://host:port) the helper
	// answers for. Git asks for the credential of whatever host a redirect
	// leads to; the account token must go to the account's own host only.
	EnvAskpassOrigin = "FARM_NODE_GIT_ORIGIN"
)

// Origin returns scheme://host:port of a repository address (default ports
// filled in, lower case), or "" when it has no http(s) origin.
func Origin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	switch {
	case scheme == "https" && port == "":
		port = "443"
	case scheme == "http" && port == "":
		port = "80"
	case scheme != "https" && scheme != "http":
		return ""
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func originEnv(repoURL string) []string { return []string{EnvAskpassOrigin + "=" + Origin(repoURL)} }

// Cred is a git username and password (a token).
type Cred struct{ Username, Password string }

// Git runs git commands.
type Git struct {
	Bin     string // default "git"
	AskPass string // executable used as GIT_ASKPASS (farm-node)
	// Timeout is the longest one git call may take (0 = DefaultTimeout). A fetch
	// from a server that never answers must not hold a step for ever.
	Timeout time.Duration

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	holds map[string]int // mirrors a step is about to use or is using: see Hold
}

// Error is a failed git command; Message is safe to show and log.
type Error struct {
	Args    string
	Message string
}

func (e *Error) Error() string { return e.Message }

var passEnv = []string{"PATH", "HOME", "LANG", "LC_ALL", "TMPDIR", "USER", "LOGNAME",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"}

// Env builds the sanitised environment for one git call.
func (g *Git) Env(cred *Cred) []string {
	env := make([]string, 0, 16)
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	env = append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=file:http:https",
		"GIT_OPTIONAL_LOCKS=0",
	)
	if cred != nil {
		env = append(env, "GIT_ASKPASS="+g.AskPass, EnvAskpass+"=1", EnvAskpassUser+"="+cred.Username, EnvAskpassPass+"="+cred.Password)
	}
	return env
}

// DefaultTimeout is how long one git call may run: the first fetch of a large
// repository on a slow line is the longest thing this does.
const DefaultTimeout = 30 * time.Minute

// baseArgs are put before every subcommand. They also give up a transfer that
// has stalled: less than 1000 bytes a second for 3 minutes (http.lowSpeedLimit,
// http.lowSpeedTime).
var baseArgs = []string{"-c", "http.lowSpeedLimit=1000", "-c", "http.lowSpeedTime=180", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
	"-c", "credential.helper=", "-c", "core.askPass=", "-c", "protocol.ext.allow=never", "-c", "core.sshCommand=false"}

func (g *Git) bin() string {
	if g.Bin != "" {
		return g.Bin
	}
	return "git"
}

// Run runs git in dir (empty = current) and returns stdout. A non-zero exit
// returns *Error with git's stderr (secrets removed).
func (g *Git) Run(ctx context.Context, dir string, cred *Cred, args ...string) (string, error) {
	return g.run(ctx, dir, cred, nil, args...)
}

func (g *Git) run(ctx context.Context, dir string, cred *Cred, extraEnv []string, args ...string) (string, error) {
	limit := g.Timeout
	if limit <= 0 {
		limit = DefaultTimeout
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	full := append(append([]string{}, baseArgs...), args...)
	cmd := exec.CommandContext(ctx, g.bin(), full...)
	cmd.Dir = dir
	cmd.Env = append(g.Env(cred), extraEnv...)
	cmd.WaitDelay = 5 * time.Second // a child that keeps the pipes open must not hold us
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = fmt.Sprintf("it took longer than %s and was stopped", limit.Round(time.Second))
		}
		msg = scrub(msg, cred)
		if len(msg) > 1500 {
			msg = msg[len(msg)-1500:]
		}
		return stdout.String(), &Error{Args: args[0], Message: fmt.Sprintf("git %s failed: %s", args[0], msg)}
	}
	return stdout.String(), nil
}

func scrub(s string, c *Cred) string {
	if c != nil && len(c.Password) >= 4 {
		s = strings.ReplaceAll(s, c.Password, "***")
	}
	return s
}

// Version returns `git --version` or an error when git is missing.
func (g *Git) Version(ctx context.Context) (string, error) {
	out, err := g.Run(ctx, "", nil, "--version")
	return strings.TrimSpace(out), err
}

// CacheDir is the bare mirror of a repository URL under root (cache/git).
func CacheDir(root, url string) string {
	return filepath.Join(root, protocol.MirrorName(url))
}

// Hold marks the mirror of url as in use until the returned function is called (it
// may be called more than once). A step holds it from before EnsureCache until its
// clones are made, which is longer than the lock of EnsureCache lasts, so a clear
// of the cache never removes a mirror between the two. Call it before EnsureCache.
func (g *Git) Hold(root, url string) (release func()) {
	dir := CacheDir(root, url)
	g.mu.Lock()
	if g.holds == nil {
		g.holds = map[string]int{}
	}
	g.holds[dir]++
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if g.holds[dir]--; g.holds[dir] <= 0 {
				delete(g.holds, dir)
			}
			g.mu.Unlock()
		})
	}
}

// RemoveMirror removes the mirror called name under root, but only if no step holds
// it: busy is true then and nothing is removed. A name that is not a mirror name,
// a missing mirror and anything that is not a real folder (a link, a file) are left
// alone. The folder is renamed first, under the same lock Hold takes, so a step that
// starts a moment later makes a new mirror instead of finding half a one.
func (g *Git) RemoveMirror(root, name string) (removed, busy bool, err error) {
	if !protocol.ValidMirrorName(name) {
		return false, false, fmt.Errorf("%q is not a mirror name", name)
	}
	dir := filepath.Join(root, name)
	g.mu.Lock()
	if g.holds[dir] > 0 {
		g.mu.Unlock()
		return false, true, nil
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		g.mu.Unlock()
		return false, false, nil
	}
	trash := dir + TrashSuffix
	_ = os.RemoveAll(trash)
	err = os.Rename(dir, trash)
	g.mu.Unlock()
	if err != nil {
		return false, false, err
	}
	return true, false, os.RemoveAll(trash)
}

// TrashSuffix ends the name of a mirror that was being removed when the worker stopped.
const TrashSuffix = ".deleting"

func (g *Git) lock(key string) *sync.Mutex {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.locks == nil {
		g.locks = map[string]*sync.Mutex{}
	}
	if g.locks[key] == nil {
		g.locks[key] = &sync.Mutex{}
	}
	return g.locks[key]
}

// EnsureCache creates or updates the bare mirror and returns its path.
func (g *Git) EnsureCache(ctx context.Context, root, url string, cred *Cred) (string, error) {
	dir := CacheDir(root, url)
	l := g.lock(dir)
	l.Lock()
	defer l.Unlock()
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		if _, err := g.Run(ctx, "", nil, "init", "--bare", "--quiet", "--template=", dir); err != nil {
			return "", err
		}
	}
	_, err := g.run(ctx, dir, cred, originEnv(url), "fetch", "--quiet", "--prune", "--force", "--no-tags", url, "+refs/heads/*:refs/heads/*")
	return dir, err
}

// ResolveBranch returns the commit a branch points at in the cache.
func (g *Git) ResolveBranch(ctx context.Context, cache, branch string) (string, error) {
	out, err := g.Run(ctx, cache, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("branch %q was not found in the repository", branch)
	}
	return strings.TrimSpace(out), nil
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// IsSHA reports whether s is a full commit id.
func IsSHA(s string) bool { return shaRe.MatchString(s) }

// Clone makes a full clone of the cache in dest with its own object store
// (--no-hardlinks) and checks out sha. bare=true makes a bare clone (no
// checkout), used as the pristine git directory.
func (g *Git) Clone(ctx context.Context, cache, dest, sha string, bare bool) error {
	if !IsSHA(sha) {
		return fmt.Errorf("%q is not a commit id", sha)
	}
	if bare {
		_, err := g.Run(ctx, "", nil, "clone", "--quiet", "--bare", "--no-hardlinks", "--template=", cache, dest)
		return err
	}
	if _, err := g.Run(ctx, "", nil, "clone", "--quiet", "--no-hardlinks", "--no-checkout", "--template=", cache, dest); err != nil {
		return err
	}
	_, err := g.Run(ctx, dest, nil, "checkout", "--quiet", "--detach", sha)
	return err
}

// Apply applies a patch file to the work tree in repo.
func (g *Git) Apply(ctx context.Context, repo, patchFile string) error {
	_, err := g.Run(ctx, repo, nil, "apply", "--binary", "--whitespace=nowarn", patchFile)
	return err
}

var branchRe = regexp.MustCompile(`^farm/[A-Za-z0-9][A-Za-z0-9._/-]{0,200}$`)

// ErrRefRefused is returned for any push target outside farm/.
var ErrRefRefused = errors.New("refusing to push: farm-node only pushes branches that start with farm/")

// CheckBranch validates a push target (spec 7.2: only farm/*).
func CheckBranch(branch string) error {
	if !strings.HasPrefix(branch, protocol.BranchPrefix) || !branchRe.MatchString(branch) ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") ||
		strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock") ||
		strings.Contains(branch, "/.") || strings.Contains(branch, "@{") {
		return ErrRefRefused
	}
	return nil
}

// Identity is the commit author and committer.
type Identity struct{ Name, Email string }

// CommitAll stages everything in repo and commits with hooks disabled.
func (g *Git) CommitAll(ctx context.Context, repo, message string, id Identity) (string, error) {
	if _, err := g.Run(ctx, repo, nil, "add", "-A"); err != nil {
		return "", err
	}
	env := []string{
		"GIT_AUTHOR_NAME=" + id.Name, "GIT_AUTHOR_EMAIL=" + id.Email,
		"GIT_COMMITTER_NAME=" + id.Name, "GIT_COMMITTER_EMAIL=" + id.Email,
	}
	if _, err := g.run(ctx, repo, nil, env, "-c", "commit.gpgsign=false", "commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", message); err != nil {
		return "", err
	}
	out, err := g.Run(ctx, repo, nil, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}

// Push force-pushes HEAD to refs/heads/<branch> of url. The branch must be
// under farm/. The credential travels through GIT_ASKPASS only.
func (g *Git) Push(ctx context.Context, repo, url, branch string, cred *Cred) error {
	if err := CheckBranch(branch); err != nil {
		return err
	}
	_, err := g.run(ctx, repo, cred, originEnv(url), "push", "--quiet", url, "+HEAD:refs/heads/"+branch)
	return err
}

// AskpassMain implements the hidden GIT_ASKPASS mode. git calls it with the
// prompt as the only argument; it prints the username or the password.
func AskpassMain(args []string, getenv func(string) string, out io.Writer) int {
	prompt := ""
	if len(args) > 0 {
		prompt = strings.ToLower(args[0])
	}
	if !askpassOriginOK(args, getenv(EnvAskpassOrigin)) {
		return 1
	}
	switch {
	case strings.HasPrefix(prompt, "username"):
		fmt.Fprintln(out, getenv(EnvAskpassUser))
	case strings.HasPrefix(prompt, "password"):
		fmt.Fprintln(out, getenv(EnvAskpassPass))
	default:
		return 1
	}
	return 0
}

// askpassOriginOK checks the URL git names in its prompt ("Username for
// 'https://host': ") against the origin this call was made for. No expected
// origin, no URL in the prompt or another origin: refuse.
func askpassOriginOK(args []string, want string) bool {
	if want == "" || len(args) == 0 {
		return false
	}
	p := args[0]
	i, j := strings.Index(p, "'"), strings.LastIndex(p, "'")
	if i < 0 || j <= i {
		return false
	}
	return Origin(p[i+1:j]) == want
}
