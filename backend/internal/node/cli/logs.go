package cli

import (
	"context"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

func (a *app) cmdLogs() *cobra.Command {
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs <task>",
		Short: "Show the log of a task's latest step on this worker",
		Long: `Print the log of the newest step this worker ran for a task (secrets are shown as ***).
With -f the command follows a running step until it ends. Logs are kept for 7 days.`,
		Example: `  farm-node logs 127
  farm-node logs 127 -f`,
		Args: argsRange(1, 1, "a task number"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id < 1 {
				return usageErr("\""+args[0]+"\" is not a task number.", "Example: farm-node logs 127   (the number is shown in the dashboard and in: farm-node status)")
			}
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			rows, _ := s.st.ForTask(id)
			if len(rows) == 0 {
				return fail(ExitError, "This worker has no log for task "+args[0]+".", "See what runs here: farm-node status\n(Other workers keep their own logs; the dashboard shows all of them.)")
			}
			row := rows[0]
			f, err := os.Open(row.LogPath)
			if err != nil {
				return fail(ExitError, "The log file of task "+args[0]+" was removed ("+row.LogPath+").", "Logs older than 7 days are deleted. The dashboard keeps its own copy.")
			}
			defer f.Close()
			w := newLogTranslator(newSafeWriter(a.out()))
			if _, err := io.Copy(w, f); err != nil {
				return err
			}
			if !follow {
				if row.Status == "running" {
					a.printf("\n(step %q is still running. Follow it: farm-node logs %d -f)\n", row.StepName, id)
				}
				return nil
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return a.follow(ctx, w, s, f, row.StepID, row.Attempt, id, row.StepName)
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep printing new output until the step ends")
	return cmd
}

func (a *app) follow(ctx context.Context, w io.Writer, s *session, f *os.File, stepID int64, attempt int, task int64, stepName string) error {
	for {
		_, _ = io.Copy(w, f)
		if row, ok, _ := s.st.Step(stepID, attempt); !ok || row.Status != "running" {
			time.Sleep(300 * time.Millisecond)
			_, _ = io.Copy(w, f) // the last lines
			a.printf("\n(step %q ended. The task may continue with another step: farm-node logs %d -f)\n", stepName, task)
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(400 * time.Millisecond):
		}
	}
}
