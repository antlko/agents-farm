package cli

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/daemon"
	"agent-farm/internal/node/doctor"
)

func (a *app) cmdPause() *cobra.Command {
	return &cobra.Command{
		Use:   "pause",
		Short: "Stop taking new steps on this machine (running steps finish)",
		Long: `Stop this worker taking new steps. Steps that are already running finish normally.
The dashboard shows the worker as Paused by the machine. Pausing in the dashboard is separate:
resume there if you paused there.`,
		Example: `  farm-node pause
  farm-node resume`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			if err := s.st.SetPausedByMachine(true); err != nil {
				return fail(ExitError, "Cannot save the pause flag: "+err.Error(), "Run: farm-node doctor")
			}
			a.println("Paused. This worker takes no new steps; steps that are running finish.")
			if !daemon.IsRunning(s.paths.LockFile()) {
				a.println("(The worker is not running right now. The pause applies when it starts.)")
			}
			a.next("farm-node resume    (to take steps again)")
			return nil
		},
	}
}

func (a *app) cmdResume() *cobra.Command {
	return &cobra.Command{
		Use:   "resume",
		Short: "Take new steps again after farm-node pause",
		Long: `Clear the pause set with "farm-node pause". If the worker was also paused from the
dashboard, that pause stays until you resume it there.`,
		Example: "  farm-node resume",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			if err := s.st.SetPausedByMachine(false); err != nil {
				return fail(ExitError, "Cannot clear the pause flag: "+err.Error(), "Run: farm-node doctor")
			}
			a.println("Resumed on this machine.")
			if snap, ok, _ := s.st.LoadSnapshot(); ok && snap.PausedDashboard {
				c := a.colors(a.out())
				a.println(c.yellow("It is still paused from the dashboard. Resume it there: Control room > Workers > " + s.cfg.Name + " > Resume."))
			}
			if !daemon.IsRunning(s.paths.LockFile()) {
				a.println("The worker is not running. Start it: farm-node service start   (or: farm-node run)")
			}
			a.next("farm-node status")
			return nil
		},
	}
}

func (a *app) cmdStop() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <task>",
		Short: "Stop a task's running step on this machine",
		Long: `Stop the step this worker is running for a task. The container is killed and the
server is told the step was stopped on the worker; you decide in the dashboard what happens next.`,
		Example: "  farm-node stop 127",
		Args:    argsRange(1, 1, "a task number"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id < 1 {
				return usageErr("\""+args[0]+"\" is not a task number.", "Example: farm-node stop 127")
			}
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			rows, _ := s.st.ForTask(id)
			var running []int
			for i, r := range rows {
				if r.Status == "running" {
					running = append(running, i)
				}
			}
			if len(running) == 0 {
				return fail(ExitError, fmt.Sprintf("Task %d is not running on this worker.", id), "See what is running: farm-node status")
			}
			if !daemon.IsRunning(s.paths.LockFile()) {
				return fail(ExitError, fmt.Sprintf("The worker process is not running, so it cannot stop task %d.", id),
					"Start it first: farm-node service start   (or: farm-node run), then run: farm-node stop "+args[0])
			}
			for _, i := range running {
				_ = s.st.RequestStop(rows[i].StepID, rows[i].Attempt, "local")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			for ctx.Err() == nil {
				left := 0
				for _, i := range running {
					if row, ok, _ := s.st.Step(rows[i].StepID, rows[i].Attempt); ok && row.Status == "running" {
						left++
					}
				}
				if left == 0 {
					a.printf("Stopped task %d on this worker. The server shows the step as stopped on the worker.\n", id)
					a.next("farm-node status")
					return nil
				}
				time.Sleep(300 * time.Millisecond)
			}
			return fail(ExitError, fmt.Sprintf("The stop request for task %d was sent but the step is still running after 30 s.", id),
				"Check again with: farm-node status   (if it stays, run: farm-node doctor)")
		},
	}
}

var _ = doctor.OK
