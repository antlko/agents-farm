// Package cli is the farm-node command tree (cobra, spec 7.6). Every command
// has a one-sentence description and an example; every error says what
// happened and then what to do next, with a copyable command.
package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/service"
)

// Exit codes (spec 7.6).
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2
	ExitAttention   = 3
	ExitUnreachable = 4
	ExitNotSetUp    = 5
)

// Env holds everything the commands touch outside the process, so tests can
// replace it.
type Env struct {
	Version  string
	Stdout   io.Writer
	Stderr   io.Writer
	Stdin    io.Reader
	Getenv   func(string) string
	UserHome string
	Hostname func() (string, error)
	Now      func() time.Time
	GOOS     string
	GOARCH   string
	Euid     func() int
	Exe      func() (string, error)
	// IsTTY says whether a writer is a terminal (colour and prompts).
	IsTTY func(io.Writer) bool
	// OpenTTY opens /dev/tty for prompts: install.sh pipes the script into sh,
	// so stdin is not the keyboard.
	OpenTTY func() (io.ReadWriteCloser, error)
	// ReadSecret reads hidden input from the TTY (nil: use x/term on the TTY).
	ReadSecret func(tty io.ReadWriteCloser) (string, error)
	Docker     *container.Docker
	Git        func(askpass string) *gitx.Git
	HTTP       *http.Client
	Exec       service.Executor
	// RunInteractive runs a program attached to the terminal (codex login).
	RunInteractive func(name string, args ...string) error
}

// DefaultEnv is the production environment.
func DefaultEnv(version string, stdout, stderr io.Writer) *Env {
	home, _ := os.UserHomeDir()
	return &Env{
		Version: version, Stdout: stdout, Stderr: stderr, Stdin: os.Stdin, Getenv: os.Getenv, UserHome: home,
		Hostname: os.Hostname, Now: time.Now, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Euid: os.Geteuid,
		Exe:   os.Executable,
		IsTTY: func(w io.Writer) bool { f, ok := w.(*os.File); return ok && term.IsTerminal(int(f.Fd())) },
		OpenTTY: func() (io.ReadWriteCloser, error) {
			return os.OpenFile("/dev/tty", os.O_RDWR, 0)
		},
		Docker: &container.Docker{},
		Git:    func(askpass string) *gitx.Git { return &gitx.Git{AskPass: askpass} },
		HTTP:   &http.Client{Timeout: 30 * time.Second},
		Exec:   service.OSExec{},
		RunInteractive: func(name string, args ...string) error {
			c := exec.Command(name, args...)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			return c.Run()
		},
	}
}

// Execute runs farm-node with args and returns the process exit code.
func Execute(version string, args []string, stdout, stderr io.Writer) int {
	return ExecuteEnv(DefaultEnv(version, stdout, stderr), args)
}

// ExecuteEnv runs farm-node in a given environment.
func ExecuteEnv(env *Env, args []string) int {
	// Hidden mode: git calls this binary as GIT_ASKPASS (spec 7.5 rule 3).
	if env.Getenv(gitx.EnvAskpass) == "1" {
		return gitx.AskpassMain(args, env.Getenv, env.Stdout)
	}
	app := &app{env: env}
	root := app.root()
	root.SetArgs(args)
	root.SetOut(env.Stdout)
	root.SetErr(env.Stderr)
	err := root.Execute()
	if err == nil {
		return ExitOK
	}
	return app.report(err)
}

// userError is what every failure becomes: what happened, then what to do.
type userError struct {
	Msg  string // what happened
	Next string // what to do, with a copyable command (may be empty)
	Code int
}

func (e *userError) Error() string { return e.Msg }

func fail(code int, msg, next string) *userError {
	return &userError{Msg: msg, Next: next, Code: code}
}

// usageErr marks wrong arguments (exit 2).
func usageErr(msg, next string) *userError { return &userError{Msg: msg, Next: next, Code: ExitUsage} }

// exitOnly ends the process with a code after the command printed its own result.
type exitOnly struct{ Code int }

func (e *exitOnly) Error() string { return fmt.Sprintf("exit %d", e.Code) }

func (a *app) report(err error) int {
	var eo *exitOnly
	if errors.As(err, &eo) {
		return eo.Code
	}
	var ue *userError
	if !errors.As(err, &ue) {
		msg := err.Error()
		ue = &userError{Msg: capitalize(msg), Code: ExitError}
		if isCobraUsage(msg) {
			ue.Code = ExitUsage
			ue.Next = "Run: farm-node --help"
		}
	}
	c := a.colors(a.env.Stderr)
	lines := strings.Split(strings.TrimRight(ue.Msg, "\n"), "\n")
	fmt.Fprintln(a.env.Stderr, c.red(lines[0]))
	for _, l := range lines[1:] {
		fmt.Fprintln(a.env.Stderr, l)
	}
	if ue.Next != "" {
		fmt.Fprintln(a.env.Stderr, ue.Next)
	}
	return ue.Code
}

func isCobraUsage(msg string) bool {
	for _, p := range []string{"unknown command", "unknown flag", "unknown shorthand", "required flag", "accepts ", "invalid argument", "flag needs an argument", "unknown help topic", "requires at least", "requires at most"} {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// app carries the environment and per-run flags.
type app struct {
	env  *Env
	home string // --home
}

func (a *app) paths() (config.Paths, error) {
	h, err := config.ResolveHome(a.home, a.env.Getenv, a.env.UserHome)
	if err != nil {
		return config.Paths{}, fail(ExitError, capitalize(err.Error()), "")
	}
	return config.Paths{Home: h}, nil
}

type colors struct{ on bool }

func (a *app) colors(w io.Writer) colors {
	if a.env.Getenv("NO_COLOR") != "" || a.env.Getenv("TERM") == "dumb" {
		return colors{}
	}
	return colors{on: a.env.IsTTY != nil && a.env.IsTTY(w)}
}

func (c colors) wrap(code, s string) string {
	if !c.on || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// red marks errors; yellow marks things waiting for the user. Nothing else is coloured.
func (c colors) red(s string) string    { return c.wrap("31", s) }
func (c colors) yellow(s string) string { return c.wrap("33", s) }

func (a *app) out() io.Writer { return a.env.Stdout }

func (a *app) printf(format string, args ...any) { fmt.Fprintf(a.env.Stdout, format, args...) }
func (a *app) println(s string)                  { fmt.Fprintln(a.env.Stdout, s) }

// next prints the closing hint of a successful command.
func (a *app) next(cmd string) { fmt.Fprintf(a.env.Stdout, "\nNext: %s\n", cmd) }

func argsRange(min, max int, usage string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < min || len(args) > max {
			return usageErr(fmt.Sprintf("%q needs %s.", cmd.CommandPath(), usage), "Example: "+strings.SplitN(strings.TrimSpace(cmd.Example), "\n", 2)[0])
		}
		return nil
	}
}
