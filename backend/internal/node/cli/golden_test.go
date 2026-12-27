package cli

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/doctor"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name string, got string) {
	t.Helper()
	p := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("missing golden file %s (run go test ./internal/node/cli -update): %v", p, err)
	}
	if string(want) != got {
		t.Errorf("%s differs.\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

var goldenNow = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func goldenCfg() config.Config {
	c := config.Default()
	c.Name, c.Server = "pve-vm", "https://farm.example.ts.net"
	return c
}

func renderStatus(v *statusView) (string, int) {
	code := v.build()
	var b bytes.Buffer
	v.render(&b, colors{})
	return b.String(), code
}

func TestGoldenStatusBusy(t *testing.T) {
	v := &statusView{Cfg: goldenCfg(), HasSnap: true, Running: true, Now: goldenNow, Snap: state.Snapshot{
		StartedUnix: goldenNow.Unix() - 21600, Online: true, LatencyMS: 42, SlotsTotal: 2, SlotsUsed: 2,
		RAMTotalMB: 16000, RAMFreeMB: 9200, DiskFreeMB: 62400, FarmDiskMB: 3100,
		Running: []state.RunningInfo{
			{TaskID: 127, StepID: 456, StepName: "Tests", Profile: "claude", RunningS: 1080, IdleS: 9, Slots: 1},
			{TaskID: 128, StepID: 460, StepName: "Code", Profile: "codex", RunningS: 300, IdleS: 2, Slots: 1},
		},
		Profiles: []protocol.Profile{
			{Name: "claude", Harness: "claude", Model: "sonnet", Status: protocol.ProfileReady, Auth: protocol.AuthAPIKey},
			{Name: "codex", Harness: "codex", Status: protocol.ProfileSignInRequired, Auth: protocol.AuthNone},
		},
	}}
	got, code := renderStatus(v)
	golden(t, "status_busy", got)
	if code != ExitAttention {
		t.Fatalf("a sign-in waiting means exit 3, got %d", code)
	}
}

func TestGoldenStatusAllGood(t *testing.T) {
	v := &statusView{Cfg: goldenCfg(), HasSnap: true, Running: true, Now: goldenNow, Snap: state.Snapshot{
		StartedUnix: goldenNow.Unix() - 90, Online: true, LatencyMS: 8, SlotsTotal: 2, SlotsUsed: 0,
		RAMTotalMB: 16000, RAMFreeMB: 12000, DiskFreeMB: 500, FarmDiskMB: 0,
		Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Status: protocol.ProfileReady, Auth: protocol.AuthAPIKey}},
	}}
	got, code := renderStatus(v)
	golden(t, "status_idle", got)
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
}

func TestGoldenStatusPausedAndProblems(t *testing.T) {
	five := 7200
	v := &statusView{Cfg: goldenCfg(), HasSnap: true, Running: true, Now: goldenNow, Snap: state.Snapshot{
		StartedUnix: goldenNow.Unix() - 3600, Online: true, LatencyMS: 40, SlotsTotal: 1, SlotsUsed: 0, PausedMachine: true,
		RAMTotalMB: 8000, RAMFreeMB: 4000, DiskFreeMB: 8000, FarmDiskMB: 12000,
		Problems: []protocol.Problem{
			{Code: protocol.ProblemLowDisk, Message: "Low disk space: 7.8 GB free, 10 GB needed", Fix: "Run: farm-node clean", Blocking: true},
			{Code: protocol.ProblemSignInRequired, Message: "claude is not signed in", Fix: "Run: farm-node login claude"},
		},
		Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Status: protocol.ProfileLimitReached, AvailableInS: &five}},
	}}
	got, code := renderStatus(v)
	golden(t, "status_paused_problems", got)
	if code != ExitAttention {
		t.Fatalf("exit %d", code)
	}
}

func TestGoldenStatusOfflineAndNotRunning(t *testing.T) {
	v := &statusView{Cfg: goldenCfg(), HasSnap: true, Running: true, Now: goldenNow, Snap: state.Snapshot{
		StartedUnix: goldenNow.Unix() - 600, Online: false, LastError: "connection refused", SlotsTotal: 2, DiskFreeMB: 60000}}
	got, code := renderStatus(v)
	golden(t, "status_offline", got)
	if code != ExitUnreachable {
		t.Fatalf("exit %d", code)
	}
	v = &statusView{Cfg: goldenCfg(), Now: goldenNow}
	got, code = renderStatus(v)
	golden(t, "status_not_running", got)
	if code != ExitAttention {
		t.Fatalf("exit %d", code)
	}
}

func TestGoldenDoctor(t *testing.T) {
	rep := doctor.Report{Checks: []doctor.Check{
		{Name: "Setup", Level: doctor.OK, Message: "registered as pve-vm"},
		{Name: "Server", Level: doctor.OK, Message: "https://farm.example.ts.net answered in 42 ms; the key is accepted"},
		doctor.Catalogue(protocol.ProblemDockerDown, doctor.Error, "Docker", ""),
		{Name: "git", Level: doctor.OK, Message: "git version 2.49.0"},
		doctor.Catalogue(protocol.ProblemSignInRequired, doctor.Warn, "Agent codex", "codex is not signed in"),
		{Name: "User", Level: doctor.OK, Message: "not root"},
		{Code: protocol.ProblemDockerMemoryLow, Name: "WSL2 memory", Level: doctor.Warn, Message: "WSL2 has 4 GB RAM, 2 slots need 8 GB.", Fix: "Set memory=9GB in .wslconfig (in your Windows user folder), then run in PowerShell: wsl --shutdown"},
	}, Errors: 1, Warnings: 2}
	rep.Checks[4].Fix = "Run: farm-node login codex"
	var b bytes.Buffer
	renderDoctorText(&b, colors{}, "pve-vm", rep)
	golden(t, "doctor_problems", b.String())

	ok := doctor.Report{Checks: []doctor.Check{{Name: "Setup", Level: doctor.OK, Message: "registered as pve-vm"}, {Name: "Docker", Level: doctor.OK, Message: "running, 27.0"}}}
	b.Reset()
	renderDoctorText(&b, colors{}, "pve-vm", ok)
	golden(t, "doctor_ok", b.String())
}
