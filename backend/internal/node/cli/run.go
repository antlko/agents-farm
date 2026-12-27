package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/daemon"
)

func (a *app) cmdRun() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Run the worker in this terminal (the service does this in the background)",
		Long: `Run the worker in the foreground: it keeps a heartbeat with the server, takes steps when
slots are free and runs them in Docker. Press Ctrl-C to stop it. Steps that are running keep going
in their containers and are picked up the next time the worker starts.

Most people use the background service instead (farm-node service install).`,
		Example: `  farm-node run
  farm-node --home /srv/second-worker run`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if a.env.Euid() == 0 {
				return fail(ExitError, "farm-node refuses to run as root.", "Run it as a normal user, for example: su - YOUR_USER -c 'farm-node run'")
			}
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			unlock, err := daemon.Lock(s.paths.LockFile())
			if err != nil {
				var ar daemon.ErrAlreadyRunning
				if errors.As(err, &ar) {
					return fail(ExitError, capitalize(err.Error())+".", "See it: farm-node status\nTo stop the background one: farm-node service stop")
				}
				return fail(ExitError, "Cannot lock "+s.paths.LockFile()+": "+err.Error(), "Run: farm-node doctor")
			}
			defer unlock()
			if err := s.paths.EnsureDirs(); err != nil {
				return fail(ExitError, capitalize(err.Error()), "")
			}
			rf, err := daemon.NewRotatingFile(s.paths.NodeLog())
			if err != nil {
				return fail(ExitError, "Cannot open the node log: "+err.Error(), "Check the permissions of "+s.paths.LogsDir())
			}
			defer rf.Close()
			var w io.Writer = rf
			if a.env.IsTTY != nil && a.env.IsTTY(a.env.Stderr) {
				w = io.MultiWriter(rf, a.env.Stderr)
			}
			log := slog.New(&announceHandler{Handler: slog.NewTextHandler(w, nil), out: a.out()})
			exe, _ := a.env.Exe()
			d := &daemon.Daemon{Paths: s.paths, Cfg: s.cfg, Version: a.env.Version, Client: a.newClient(s), Docker: a.env.Docker,
				Git: a.env.Git(exe), State: s.st, Log: log, Now: a.env.Now, Geteuid: a.env.Euid}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			a.printf("farm-node %s is running as %q for %s.\n", a.env.Version, s.cfg.Name, s.cfg.Server)
			a.println("Ctrl-C stops it; running steps keep going in their containers.")
			a.println("From another terminal: farm-node status")
			if err := d.Run(ctx); err != nil {
				return fail(ExitError, capitalize(err.Error())+".", "Run: farm-node doctor")
			}
			return nil
		},
	}
}

var _ = fmt.Sprint

// announceHandler also prints one plain line to stdout when the worker takes
// a step and when it finishes one (ids and outcome only, never secrets).
type announceHandler struct {
	slog.Handler
	out io.Writer
}

func (h *announceHandler) Handle(ctx context.Context, r slog.Record) error {
	var line string
	switch r.Message {
	case "claimed a step", "step finished":
		at := map[string]string{}
		r.Attrs(func(a slog.Attr) bool { at[a.Key] = a.Value.String(); return true })
		if r.Message == "claimed a step" {
			line = fmt.Sprintf("Took task %s: %s step (attempt %s).", at["task"], at["type"], at["attempt"])
		} else {
			line = fmt.Sprintf("Finished step %s of task %s (attempt %s): %s.", at["step"], at["task"], at["attempt"], at["outcome"])
		}
	}
	if line != "" {
		fmt.Fprintln(h.out, line)
	}
	return h.Handler.Handle(ctx, r)
}

func (h *announceHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &announceHandler{Handler: h.Handler.WithAttrs(as), out: h.out}
}

func (h *announceHandler) WithGroup(n string) slog.Handler {
	return &announceHandler{Handler: h.Handler.WithGroup(n), out: h.out}
}
