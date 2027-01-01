package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/daemon"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/janitor"
	"agent-farm/internal/node/sysinfo"
)

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func (a *app) runnerImage(cfg config.Config) string {
	if cfg.Runner.Image != "" {
		return cfg.Runner.Image
	}
	return container.RunnerTag()
}

func (a *app) cmdClean() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Delete the cache, old step folders and leftovers, after showing what is freed",
		Long: `Show what can be deleted on this machine and how much space it frees, then ask.
Included: step folders that are not running, step logs older than the retention, the git cache,
leftover containers and networks, old and untagged runner images (the current runner image and,
when the browser is on, its browser image are kept), and the service images this worker pulled
itself (an image a container uses is kept; an image that was on the machine before is not listed).
Docker's build cache is not included: it belongs to the whole machine. Clear it from the worker's
page in the dashboard. Running steps are never touched, and nothing is deleted on the server.`,
		Example: `  farm-node clean
  farm-node clean --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			ctx := cmd.Context()
			deps := janitor.Deps{Paths: s.paths, Cfg: s.cfg, State: s.st, Now: a.env.Now(), Image: a.runnerImage(s.cfg)}
			if s.cfg.Runner.Browser {
				deps.BrowserImage = container.BrowserTag(deps.Image)
			}
			if doctor.UsesOpenCode(s.cfg) {
				deps.OpenCodeImage = doctor.OpenCodeImage(s.cfg)
			}
			if _, err := a.env.Docker.Info(ctx); err == nil {
				deps.Docker = a.env.Docker
			} else {
				a.println("Docker is not running, so leftover containers and images are not listed.")
			}
			items, err := janitor.Plan(ctx, deps, janitor.Options{Manual: true})
			if err != nil {
				return fail(ExitError, "Cannot list what to clean: "+err.Error(), "Run: farm-node doctor")
			}
			if len(items) == 0 {
				a.printf("Nothing to clean. %s free on this disk.\n", fmtMB(sysinfo.DiskFreeMB(s.paths.Home)))
				a.next("farm-node status")
				return nil
			}
			a.printf("This frees %s:\n", humanBytes(janitor.Total(items)))
			for _, it := range items {
				a.printf("  %-18s %-34s %8s  %s\n", it.Kind, it.Name, humanBytes(it.Bytes), it.Reason)
			}
			a.println("Running steps are not touched. Nothing is deleted on the server.")
			if !yes {
				p := a.newPrompter(false)
				defer p.Close()
				if !p.Interactive() {
					return fail(ExitUsage, "Cannot ask for confirmation: there is no terminal here.", "To delete without asking run: farm-node clean --yes")
				}
				ok, err := p.Confirm("Delete these now?", false)
				if err != nil || !ok {
					a.println("Nothing deleted.")
					return nil
				}
			}
			freed, err := janitor.Apply(ctx, deps, items)
			if err != nil {
				a.printf("Freed %s. Some items could not be removed: %v\n", humanBytes(freed), err)
				return &exitOnly{Code: ExitError}
			}
			a.printf("Freed %s.\n", humanBytes(freed))
			a.next("farm-node doctor")
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "delete without asking")
	return cmd
}

func (a *app) cmdSetServer() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set-server <url>",
		Short: "Point this worker at a new server address (no reinstall)",
		Long: `Change the server address in the config, for example after the Tailscale name changed.
The worker keeps its key, so it must still be the same farm. For a different farm, reconnect with
a new token instead: farm-node setup --server URL --token reg_...`,
		Example: "  farm-node set-server https://farm.example.ts.net",
		Args:    argsRange(1, 1, "the new server address"),
		RunE: func(cmd *cobra.Command, args []string) error {
			url, err := config.ValidateServerURL(args[0])
			if err != nil {
				return usageErr(capitalize(err.Error())+".", "Example: farm-node set-server https://farm.example.ts.net")
			}
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			old := s.cfg.Server
			s.cfg.Server = url
			if err := config.Update(s.paths, func(c *config.Config) error { c.Server = url; return nil }); err != nil {
				return fail(ExitError, "Cannot write "+s.paths.ConfigFile()+": "+err.Error(), "Check the folder permissions, then run: farm-node set-server "+url)
			}
			a.printf("Server address changed from %s to %s.\n", old, url)
			ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
			defer cancel()
			if _, err := a.newClient(s).Healthz(ctx); err != nil {
				c := a.colors(a.out())
				a.println(c.yellow("The new address does not answer right now (" + shortErr(err) + "). It is saved anyway; check the network and the address."))
			}
			if m, err := a.serviceManager(s.paths); err == nil && m.Installed() {
				if err := m.Restart(cmd.Context()); err != nil {
					a.println("Restart the worker to use it: farm-node service stop && farm-node service start")
				} else {
					a.println("The background service was restarted.")
				}
				a.next("farm-node doctor")
				return nil
			}
			a.println("Restart the worker (Ctrl-C, then farm-node run) so it uses the new address.")
			a.next("farm-node doctor")
			return nil
		},
	}
	return cmd
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 100 {
		s = s[:100] + "..."
	}
	return s
}

func (a *app) cmdUninstall() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the service, the worker's files, the runner image and this program",
		Long: `Remove everything farm-node put on this machine: the background service, the folder
~/.farm-node (config, key, logs, cache), farm containers and runner images, the farm-node
program itself, and the PATH line the installer added to your shell startup file (that line stays
if ~/.local/bin holds other programs). Steps running here are lost; the server handles them like a lost worker.
It does not remove the worker from the dashboard: do that there afterwards.`,
		Example: `  farm-node uninstall
  farm-node uninstall --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := a.paths()
			if err != nil {
				return err
			}
			exe, _ := a.env.Exe()
			a.println("This removes:")
			a.printf("  - the background service (if installed)\n  - the folder %s (config, node.key, logs, cache, credentials)\n  - farm containers and agent-farm-runner images\n", paths.Home)
			if filepath.Base(exe) == "farm-node" {
				a.printf("  - the program %s\n", exe)
			}
			rcFiles := a.filesWithInstallerLine()
			if len(rcFiles) > 0 {
				a.printf("  - the PATH line the installer added to %s (kept if ~/.local/bin holds other programs)\n", strings.Join(rcFiles, ", "))
			}
			if !yes {
				p := a.newPrompter(false)
				defer p.Close()
				if !p.Interactive() {
					return fail(ExitUsage, "Cannot ask for confirmation: there is no terminal here.", "To uninstall without asking run: farm-node uninstall --yes")
				}
				if ok, err := p.Confirm("Remove all of it?", false); err != nil || !ok {
					a.println("Nothing removed.")
					return nil
				}
			}
			ctx := cmd.Context()
			name := ""
			if cfg, err := config.Load(paths); err == nil {
				name = cfg.Name
			}
			if m, err := a.serviceManager(paths); err == nil {
				_ = m.Uninstall(ctx)
			}
			if daemon.IsRunning(paths.LockFile()) {
				a.println("A farm-node process is still running (started with `farm-node run`). Stop it with Ctrl-C.")
			}
			if _, err := a.env.Docker.Info(ctx); err == nil {
				if cs, _ := a.env.Docker.ListContainers(ctx, paths.Home); len(cs) > 0 {
					for _, c := range cs {
						_ = a.env.Docker.Remove(ctx, c.ID)
					}
				}
				if ns, _ := a.env.Docker.ListNetworks(ctx, paths.Home); len(ns) > 0 {
					for _, n := range ns {
						_ = a.env.Docker.NetworkRemove(ctx, n.Name)
					}
				}
				if imgs, _ := a.env.Docker.Images(ctx, container.RunnerRepo); len(imgs) > 0 {
					for _, im := range imgs {
						_ = a.env.Docker.RemoveImage(ctx, im)
					}
				}
			}
			if err := removeAll(paths.Home); err != nil {
				return fail(ExitError, "Cannot remove "+paths.Home+": "+err.Error(), "Delete it by hand: rm -rf "+paths.Home)
			}
			if filepath.Base(exe) == "farm-node" {
				_ = os.Remove(exe)
			}
			a.cleanPath(rcFiles)
			a.println("Removed.")
			if name != "" {
				a.printf("Last step: remove the worker %q in the dashboard (Control room > Workers > %s > Remove).\n", name, name)
			} else {
				a.println("Last step: remove this worker in the dashboard (Control room > Workers > the worker > Remove).")
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "remove without asking")
	return cmd
}

func removeAll(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

var _ = strings.TrimSpace
