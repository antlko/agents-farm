package cli

import (
	"context"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/service"
)

func (a *app) cmdService() *cobra.Command {
	var print bool
	svc := &cobra.Command{
		Use:   "service",
		Short: "Run the worker in the background (systemd on Linux, launchd on macOS)",
		Long: `Install, start, stop and inspect the background service. The service starts the worker
and keeps it running. On Linux it is a systemd user unit that also runs while you are signed out
and starts with the machine (loginctl enable-linger); on macOS it is a LaunchAgent that starts at
login. The current PATH is stored in it so that "docker" is found.

To turn autostart off: farm-node service disable (the same as uninstall). "stop" only stops it
until the next login or restart.

Add --print to see the unit file and the commands without changing anything.`,
		Example: `  farm-node service disable
  farm-node service enable
  farm-node service status
  farm-node service install --print`,
	}
	svc.PersistentFlags().BoolVar(&print, "print", false, "show the file and commands instead of doing it")

	mk := func(use, short, example string, run func(cmd *cobra.Command, m service.Manager, print bool) error) *cobra.Command {
		return &cobra.Command{
			Use: use, Short: short, Example: example, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				paths, err := a.paths()
				if err != nil {
					return err
				}
				m, err := a.serviceManager(paths)
				if err != nil {
					return err
				}
				if m.GOOS != "linux" && m.GOOS != "darwin" {
					return fail(ExitError, "Background services are supported on Linux and macOS only.", "Run the worker in a terminal instead: farm-node run   (Windows: use WSL2)")
				}
				return run(cmd, m, print)
			},
		}
	}
	install := mk("install", "Install the service and start it: turns autostart on (safe to run again)", "  farm-node service install\n  farm-node service enable\n  farm-node service install --print",
		func(cmd *cobra.Command, m service.Manager, print bool) error {
			if print {
				return a.printServicePlan(m, true)
			}
			if err := a.installService(cmd.Context(), m); err != nil {
				return err
			}
			return a.rememberNoService(false)
		})
	install.Aliases = []string{"enable"}
	uninstall := mk("uninstall", "Stop and remove the service: turns autostart off", "  farm-node service uninstall\n  farm-node service disable",
		func(cmd *cobra.Command, m service.Manager, print bool) error {
			p, _ := m.UnitPath()
			if print {
				a.printf("Would stop the service and delete %s\n", p)
				return nil
			}
			if !m.Installed() {
				a.println("The background service is not installed. Nothing to do.")
				return a.rememberNoService(true)
			}
			if err := m.Uninstall(cmd.Context()); err != nil {
				return fail(ExitError, "Could not remove the service: "+err.Error(), "Delete "+p+" by hand, then run: farm-node service status")
			}
			a.println("The background service was removed. The worker no longer runs on its own.")
			a.next("farm-node service enable   (to bring it back)")
			return a.rememberNoService(true)
		})
	uninstall.Aliases = []string{"disable"}
	svc.AddCommand(
		install,
		uninstall,
		mk("start", "Start the installed service", "  farm-node service start",
			func(cmd *cobra.Command, m service.Manager, print bool) error {
				if print {
					a.println(m.Name() + ": would run " + startCommand(m))
					return nil
				}
				if err := m.Start(cmd.Context()); err != nil {
					if err == service.ErrNotInstalled {
						return fail(ExitError, "The background service is not installed.", "Install it: farm-node service install   (or run in a terminal: farm-node run)")
					}
					return fail(ExitError, "Could not start the service: "+err.Error(), "See what is wrong: farm-node doctor")
				}
				a.println("The background service is started.")
				// also here: updating the program restarts the service with "start"
				if hint := m.EnableLinger(cmd.Context(), a.userName()); hint != "" {
					a.println(hint)
				}
				a.next("farm-node status")
				return nil
			}),
		mk("stop", "Stop the service until the next login or restart (it stays installed)", "  farm-node service stop",
			func(cmd *cobra.Command, m service.Manager, print bool) error {
				if print {
					a.println(m.Name() + ": would stop the service")
					return nil
				}
				if err := m.Stop(cmd.Context()); err != nil {
					if err == service.ErrNotInstalled {
						return fail(ExitError, "The background service is not installed.", "Install it: farm-node service install")
					}
					return fail(ExitError, "Could not stop the service: "+err.Error(), "See what is wrong: farm-node doctor")
				}
				a.println("The background service is stopped. Steps that were running keep going in their containers and are picked up when the worker starts again.")
				a.next("farm-node service start")
				return nil
			}),
		mk("status", "Show whether the service is installed and running", "  farm-node service status",
			func(cmd *cobra.Command, m service.Manager, print bool) error {
				inst, run, detail := m.Status(cmd.Context())
				switch {
				case run:
					a.printf("The background service is running (%s).\n", detail)
					return nil
				case inst:
					a.printf("The background service is installed but not running (%s).\n", detail)
					a.next("farm-node service start")
					return &exitOnly{Code: ExitAttention}
				}
				a.println("The background service is not installed.")
				a.next("farm-node service install")
				return &exitOnly{Code: ExitError}
			}),
	)
	return svc
}

// rememberNoService records the choice, so that setup does not bring a disabled
// service back by default and the doctor does not warn about it. Before setup
// there is no config and nothing to record.
func (a *app) rememberNoService(v bool) error {
	paths, err := a.paths()
	if err != nil {
		return err
	}
	cfg, err := config.Load(paths)
	if err != nil || cfg.NoService == v {
		return nil
	}
	cfg.NoService = v
	if err := config.Update(paths, func(c *config.Config) error { c.NoService = cfg.NoService; return nil }); err != nil {
		return fail(ExitError, "Cannot write "+paths.ConfigFile()+": "+err.Error(), "Check the permissions of "+paths.Home)
	}
	return nil
}

func startCommand(m service.Manager) string {
	if m.GOOS == "darwin" {
		return "launchctl kickstart " + m.Label()
	}
	return "systemctl --user start " + m.Name() + ".service"
}

func (a *app) printServicePlan(m service.Manager, install bool) error {
	p, err := m.UnitPath()
	if err != nil {
		return fail(ExitError, err.Error(), "")
	}
	content, _ := m.Content()
	a.printf("Would write %s:\n\n%s\nand run:\n", p, content)
	for _, c := range m.Commands() {
		a.println("  " + c)
	}
	if u := a.userName(); m.GOOS == "linux" && u != "" {
		a.println("  loginctl enable-linger " + u)
	}
	a.println("\nNothing was changed.")
	return nil
}

// userName is the account the service runs under.
func (a *app) userName() string {
	if u := a.env.Getenv("USER"); u != "" {
		return u
	}
	return a.env.Getenv("LOGNAME")
}

func (a *app) installService(ctx context.Context, m service.Manager) error {
	if err := m.Install(ctx); err != nil {
		return fail(ExitError, "Could not install the background service: "+err.Error(),
			"See what would be installed: farm-node service install --print\nOr run the worker in a terminal: farm-node run")
	}
	p, _ := m.UnitPath()
	a.printf("The background service is installed and started (%s).\n", p)
	if hint := m.EnableLinger(ctx, a.userName()); hint != "" {
		a.println(hint)
	}
	a.next("farm-node status")
	return nil
}
