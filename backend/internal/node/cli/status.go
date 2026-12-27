package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/daemon"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

// statusView is what status prints; tests build it by hand for golden output.
type statusView struct {
	Cfg       config.Config
	Snap      state.Snapshot
	HasSnap   bool
	Running   bool // a daemon holds the lock
	Now       time.Time
	Todo      []string
	StateWord string
}

func fmtMB(mb int) string {
	if mb >= 1024 {
		return fmt.Sprintf("%.1f GB", float64(mb)/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

func fmtUptime(s int) string {
	if s < 60 {
		return fmt.Sprintf("%d s", s)
	}
	if s < 3600 {
		return fmt.Sprintf("%d min", s/60)
	}
	return fmt.Sprintf("%d h %d min", s/3600, s%3600/60)
}

// build fills StateWord and Todo and returns the exit code.
func (v *statusView) build() int {
	code := ExitOK
	s := v.Snap
	name := v.Cfg.Name
	todo := []string{}
	switch {
	case !v.Running:
		v.StateWord = "not running"
		todo = append(todo, "The worker is not running, so it takes no tasks. Start it: farm-node service start   (or in a terminal: farm-node run)")
		code = ExitAttention
	case s.KeyRejected:
		v.StateWord = "offline, the server rejected this worker's key"
		code = ExitAttention
	case s.UpgradeRequired != "":
		v.StateWord = "offline, " + s.UpgradeRequired
		todo = append(todo, "The server needs a newer farm-node. Install it: run the install command from the dashboard (Control room > Connect worker)")
		code = ExitAttention
	case !s.Online:
		v.StateWord = "offline, cannot reach the server"
		if s.LastError != "" {
			v.StateWord += " (" + s.LastError + ")"
		}
		todo = append(todo, "Cannot reach "+v.Cfg.Server+". Check the network (is Tailscale connected?). If the address changed: farm-node set-server URL")
		code = ExitUnreachable
	case s.PausedMachine:
		v.StateWord = "paused on this machine"
		todo = append(todo, "Paused. It takes no new steps. Resume with: farm-node resume")
		code = ExitAttention
	case s.PausedDashboard:
		v.StateWord = "paused from the dashboard"
		todo = append(todo, "Paused from the dashboard. Resume it there: Control room > Workers > "+name+" > Resume")
		code = ExitAttention
	default:
		v.StateWord = "online, up " + fmtUptime(int(v.Now.Unix()-s.StartedUnix))
	}
	for _, p := range s.Problems {
		if p.Code == protocol.ProblemSignInRequired || p.Code == protocol.ProblemLimitReached {
			continue
		}
		todo = append(todo, strings.TrimRight(p.Message, ".")+". "+p.Fix)
		code = maxCode(code, ExitAttention)
	}
	for _, p := range s.Profiles {
		switch p.Status {
		case protocol.ProfileSignInRequired:
			who := p.Harness
			if p.Local {
				who = p.Name
			}
			todo = append(todo, fmt.Sprintf("%s: not signed in. Run: farm-node login %s", p.Name, who))
			code = maxCode(code, ExitAttention)
		case protocol.ProfileLimitReached:
			t := p.Name + ": usage limit reached"
			if p.AvailableInS != nil {
				t += ", resets in " + doctor.Duration(*p.AvailableInS)
			}
			todo = append(todo, t+". It resumes by itself")
		case protocol.ProfileModelMissing:
			todo = append(todo, p.Name+": the model is not loaded on the model server, so it gets no steps until it is. Load it there (the farm's LLM node page, or the server's own app); this clears by itself within about 2 minutes")
			code = maxCode(code, ExitAttention)
		case protocol.ProfileUnreachable:
			todo = append(todo, p.Name+": the model server does not answer, so it gets no steps. Check it with: farm-node doctor")
			code = maxCode(code, ExitAttention)
		}
	}
	v.Todo = todo
	return code
}

func maxCode(a, b int) int {
	if a == ExitUnreachable || b == ExitUnreachable {
		return ExitUnreachable
	}
	if a > b {
		return a
	}
	return b
}

func (v *statusView) render(w io.Writer, c colors) {
	s, cfg := v.Snap, v.Cfg
	head := cfg.Name + ": " + v.StateWord
	switch {
	case v.StateWord == "not running" || strings.HasPrefix(v.StateWord, "offline"):
		head = c.red(head)
	case strings.HasPrefix(v.StateWord, "paused"):
		head = c.yellow(head)
	}
	fmt.Fprintf(w, "Worker  %s\n", head)
	if v.HasSnap {
		server := cfg.Server
		if s.Online {
			server += fmt.Sprintf(", %d ms", s.LatencyMS)
		}
		fmt.Fprintf(w, "Server  %s\n", server)
		bar := strings.Repeat("#", clamp(s.SlotsUsed, 0, s.SlotsTotal)) + strings.Repeat(".", clamp(s.SlotsTotal-s.SlotsUsed, 0, 64))
		fmt.Fprintf(w, "Slots   [%s] %d of %d busy\n", bar, s.SlotsUsed, s.SlotsTotal)
		if s.RAMTotalMB > 0 {
			fmt.Fprintf(w, "RAM     %s free of %s\n", fmtMB(s.RAMFreeMB), fmtMB(s.RAMTotalMB))
		}
		if s.FarmDiskMB > 0 {
			fmt.Fprintf(w, "Disk    %s free, the farm uses %s\n", fmtMB(s.DiskFreeMB), fmtMB(s.FarmDiskMB))
		} else {
			fmt.Fprintf(w, "Disk    %s free\n", fmtMB(s.DiskFreeMB))
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, "RUNNING")
		if len(s.Running) == 0 {
			fmt.Fprintln(w, "  nothing right now")
		}
		running := append([]state.RunningInfo(nil), s.Running...)
		sort.Slice(running, func(i, j int) bool { return running[i].StepID < running[j].StepID })
		for _, r := range running {
			agent := r.Profile
			for _, p := range s.Profiles {
				if p.Name == r.Profile && p.Model != "" {
					agent += " (" + p.Model + ")"
				}
			}
			if agent != "" {
				agent = "  " + agent
			}
			fmt.Fprintf(w, "  task %d  %s%s  %s  last output %s ago\n", r.TaskID, r.StepName, agent, doctor.Duration(r.RunningS), doctor.Duration(r.IdleS))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w, "TO DO")
	if len(v.Todo) == 0 {
		fmt.Fprintln(w, "  nothing, all good")
	}
	for _, t := range v.Todo {
		fmt.Fprintln(w, "  "+c.yellow(t))
	}
	if v.HasSnap && len(s.Running) > 0 {
		id := s.Running[0].TaskID
		fmt.Fprintf(w, "\nLive log: farm-node logs %d -f\n", id)
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (a *app) cmdStatus() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show what this worker is doing and what needs you",
		Long: `Show the worker's state: whether it is online, how many slots are busy, what is
running, and a TO DO list of anything that needs you (sign-ins, problems, pause).
It reads the local state file, so it works even when the server is unreachable.

Exit code: 0 all good, 3 needs attention, 4 server unreachable, 5 not set up.`,
		Example: `  farm-node status
  farm-node status --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open()
			if err != nil {
				return err
			}
			defer s.Close()
			snap, has, _ := s.st.LoadSnapshot()
			v := &statusView{Cfg: s.cfg, Snap: snap, HasSnap: has, Running: daemon.IsRunning(s.paths.LockFile()), Now: a.env.Now()}
			code := v.build()
			if asJSON {
				b, _ := json.MarshalIndent(map[string]any{"name": s.cfg.Name, "server": s.cfg.Server, "state": v.StateWord,
					"running": v.Running, "todo": v.Todo, "snapshot": snap}, "", "  ")
				a.println(string(b))
			} else {
				v.render(a.out(), a.colors(a.out()))
			}
			if code != ExitOK {
				return &exitOnly{Code: code}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print machine-readable JSON")
	return cmd
}
