package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

const rootLong = `farm-node is the worker of your Agent Farm. It pulls steps from the farm server,
runs coding agents and checks in Docker containers on this machine, and reports back.
The dashboard shows it as a "worker".

First time on a machine: open the dashboard, click Control room > Connect worker and run the
command it shows (it installs farm-node and runs "farm-node setup"). Afterwards:

  farm-node status     what the worker is doing and what needs you
  farm-node doctor     check the machine and get the fix for each problem
  farm-node logs 127 -f   follow the log of task 127

Files live in ~/.farm-node (change it with --home DIR or FARM_NODE_HOME).
Exit codes: 0 ok, 1 error, 2 wrong usage, 3 needs attention, 4 server unreachable, 5 not set up.
Colour marks only errors and things waiting for you; NO_COLOR turns it off.`

func (a *app) root() *cobra.Command {
	cobra.EnableCommandSorting = false
	root := &cobra.Command{
		Use:   "farm-node",
		Short: "The Agent Farm worker: runs agent steps on this machine",
		Long:  rootLong,
		Example: `  farm-node setup --server https://farm.example.ts.net --token reg_...
  farm-node status
  farm-node doctor`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       a.env.Version,
		RunE:          func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	root.SetVersionTemplate("farm-node {{.Version}}\n")
	root.CompletionOptions.DisableDefaultCmd = true
	root.SuggestionsMinimumDistance = 2
	root.PersistentFlags().StringVar(&a.home, "home", "", "worker home directory (default ~/.farm-node, or $FARM_NODE_HOME)")
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return usageErr(capitalize(err.Error())+".", "Run: "+c.CommandPath()+" --help")
	})
	root.SetHelpCommand(&cobra.Command{
		Use:     "help [command]",
		Short:   "Show help for a command",
		Example: "  farm-node help setup",
		Run: func(c *cobra.Command, args []string) {
			cmd, _, e := c.Root().Find(args)
			if cmd == nil || e != nil {
				fmt.Fprintf(c.OutOrStdout(), "Unknown help topic %q. Run: farm-node --help\n", strings.Join(args, " "))
				return
			}
			_ = cmd.Help()
		},
	})
	root.AddGroup(
		&cobra.Group{ID: "start", Title: "Get started:"},
		&cobra.Group{ID: "daily", Title: "Day to day:"},
		&cobra.Group{ID: "agents", Title: "Agents and background service:"},
		&cobra.Group{ID: "maint", Title: "Maintenance:"},
	)
	root.SetHelpCommandGroupID("maint")
	add := func(group string, c *cobra.Command) {
		c.GroupID = group
		root.AddCommand(c)
	}
	add("start", a.cmdSetup())
	add("start", a.cmdRun())
	add("daily", a.cmdStatus())
	add("daily", a.cmdLogs())
	add("daily", a.cmdDoctor())
	add("daily", a.cmdPause())
	add("daily", a.cmdResume())
	add("daily", a.cmdStop())
	add("agents", a.cmdLogin())
	add("agents", a.cmdLogout())
	add("agents", a.cmdService())
	add("maint", a.cmdClean())
	add("maint", a.cmdSetServer())
	add("maint", a.cmdUninstall())
	add("maint", a.cmdVersion())
	return root
}

func (a *app) cmdVersion() *cobra.Command {
	return &cobra.Command{
		Use:     "version",
		Short:   "Print the farm-node version",
		Example: "  farm-node version",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			a.printf("farm-node %s (%s/%s)\n", a.env.Version, a.env.GOOS, a.env.GOARCH)
			return nil
		},
	}
}
