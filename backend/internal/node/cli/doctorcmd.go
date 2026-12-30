package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/service"
)

func (a *app) doctorDeps(s *session, local bool) doctor.Deps {
	exe, _ := a.env.Exe()
	d := doctor.Deps{
		Paths: s.paths, Cfg: s.cfg, Key: s.key, SetUp: true, Docker: a.env.Docker, Git: a.env.Git(exe), State: s.st,
		Now: a.env.Now, Version: a.env.Version, Local: local, Geteuid: a.env.Euid,
	}
	c := a.newClient(s)
	d.Hello = func(ctx context.Context) (time.Duration, error) {
		start := time.Now()
		req, local := a.helloFor(ctx, s)
		_, _, _, err := doctor.SendHello(ctx, c, req, local)
		return time.Since(start), err
	}
	d.Service = func(ctx context.Context) doctor.ServiceState {
		m, err := a.serviceManager(s.paths)
		if err != nil {
			return doctor.ServiceState{}
		}
		inst, run, detail := m.Status(ctx)
		st := doctor.ServiceState{Installed: inst, Running: run, Detail: detail}
		if user := a.userName(); inst {
			if on, known := m.Linger(ctx, user); known && !on {
				st.LingerFix = service.LingerCommand(user)
			}
		}
		return st
	}
	return d
}

func (a *app) cmdDoctor() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine and get the fix for each problem",
		Long: `Check that the worker is set up, the server answers and accepts the key, Docker runs
with enough memory, git exists, the runner image is built, the disk has room, each agent is
signed in, the background service runs, and you are not root.

A problem that blocks the worker says so, and the worker takes no tasks until it is fixed.
Exit code: 0 all good, 3 something needs fixing, 4 server unreachable, 5 not set up.`,
		Example: `  farm-node doctor
  farm-node doctor --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := a.paths()
			if err != nil {
				return err
			}
			if _, err := config.Load(paths); errors.Is(err, config.ErrNotSetUp) {
				rep := doctor.Run(cmd.Context(), doctor.Deps{SetUp: false})
				a.renderDoctor(a.out(), "", rep, asJSON)
				return &exitOnly{Code: ExitNotSetUp}
			}
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			ctx, cancel := context.WithTimeout(cmd.Context(), 60*time.Second)
			defer cancel()
			rep := doctor.Run(ctx, a.doctorDeps(s, false))
			a.renderDoctor(a.out(), s.cfg.Name, rep, asJSON)
			switch {
			case rep.ServerUnreachable:
				return &exitOnly{Code: ExitUnreachable}
			case rep.Errors > 0 || rep.Warnings > 0:
				return &exitOnly{Code: ExitAttention}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print machine-readable JSON")
	return cmd
}

func (a *app) renderDoctor(w io.Writer, name string, rep doctor.Report, asJSON bool) {
	if asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Fprintln(w, string(b))
		return
	}
	renderDoctorText(w, a.colors(w), name, rep)
}

func renderDoctorText(w io.Writer, c colors, name string, rep doctor.Report) {
	if name != "" {
		fmt.Fprintf(w, "Checking worker %s\n\n", name)
	} else {
		fmt.Fprintln(w, "Checking this machine")
		fmt.Fprintln(w)
	}
	width := 0
	for _, ch := range rep.Checks {
		if len(ch.Name) > width {
			width = len(ch.Name)
		}
	}
	for _, ch := range rep.Checks {
		tag := "ok   "
		switch ch.Level {
		case doctor.Error:
			tag = c.red("error")
		case doctor.Warn:
			tag = c.yellow("warn ")
		}
		fmt.Fprintf(w, "  %s  %-*s  %s\n", tag, width, ch.Name, ch.Message)
		if ch.Level != doctor.OK && ch.Fix != "" {
			fmt.Fprintf(w, "         %s  %s\n", strings.Repeat(" ", width), ch.Fix)
		}
	}
	fmt.Fprintln(w)
	switch {
	case rep.Errors == 0 && rep.Warnings == 0:
		fmt.Fprintln(w, "All checks passed.")
		fmt.Fprintln(w, "\nNext: farm-node status")
	default:
		parts := []string{}
		if rep.Errors > 0 {
			parts = append(parts, plural(rep.Errors, "error"))
		}
		if rep.Warnings > 0 {
			parts = append(parts, plural(rep.Warnings, "warning"))
		}
		line := strings.Join(parts, ", ") + "."
		if rep.Blocking() {
			line += " The worker does not take tasks until the blocking error is fixed."
		}
		fmt.Fprintln(w, line)
		if rep.Errors > 0 {
			fmt.Fprintln(w, "\nNext: apply the fixes above, then run: farm-node doctor")
		} else {
			fmt.Fprintln(w, "\nNext: the worker works as it is. To clear the warnings, apply the suggestions above, then run: farm-node doctor")
		}
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (a *app) serviceManager(paths config.Paths) (service.Manager, error) {
	exe, err := a.env.Exe()
	if err != nil {
		return service.Manager{}, fail(ExitError, "Cannot find the farm-node program: "+err.Error(), "")
	}
	defHome, _ := config.ResolveHome("", func(string) string { return "" }, a.env.UserHome)
	return service.Manager{GOOS: a.env.GOOS, UserHome: a.env.UserHome, WorkerHome: paths.Home, DefaultHome: defHome, Exe: exe,
		Path: a.env.Getenv("PATH"), UID: os.Getuid(), Exec: a.env.Exec}, nil
}

var _ = client.IsUnauthorized
