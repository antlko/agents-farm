package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type rec struct {
	calls []string
	fail  map[string]bool
	out   map[string]string
}

func (r *rec) Run(ctx context.Context, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, c)
	for k := range r.fail {
		if strings.HasPrefix(c, k) {
			return "boom", os.ErrInvalid
		}
	}
	for k, v := range r.out {
		if strings.HasPrefix(c, k) {
			return v, nil
		}
	}
	return "", nil
}

func mgr(goos string, r *rec) Manager {
	home := os.TempDir()
	return Manager{GOOS: goos, UserHome: filepath.Join(home, "svc-test-home-"+goos), WorkerHome: "/home/u/.farm-node", DefaultHome: "/home/u/.farm-node",
		Exe: "/home/u/.local/bin/farm-node", Path: "/usr/local/bin:/usr/bin:/opt/my dir/bin", UID: 501, Exec: r}
}

func mgrIn(t *testing.T, goos string, r *rec) Manager {
	m := mgr(goos, r)
	m.UserHome = t.TempDir()
	m.WorkerHome = filepath.Join(m.UserHome, ".farm-node")
	m.DefaultHome = m.WorkerHome
	return m
}

func TestSystemdUnitHasPathAndRestart(t *testing.T) {
	u := mgr("linux", &rec{}).systemdUnit()
	for _, want := range []string{`ExecStart="/home/u/.local/bin/farm-node" "--home" "/home/u/.farm-node" "run"`, `Environment="PATH=/usr/local/bin:/usr/bin:/opt/my dir/bin"`, "Restart=always", "WantedBy=default.target"} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q:\n%s", want, u)
		}
	}
}

func TestPlistHasPathKeepAliveAndEscapes(t *testing.T) {
	m := mgr("darwin", &rec{})
	m.Path = "/a&b:/usr/bin"
	p := m.plist()
	for _, want := range []string{"<string>dev.agent-farm.farm-node</string>", "<string>/a&amp;b:/usr/bin</string>", "<key>KeepAlive</key>", "<string>--home</string>", "<string>run</string>", "launchd.log"} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
}

func TestCustomHomeGetsOwnName(t *testing.T) {
	m := mgr("linux", &rec{})
	m.WorkerHome = "/tmp/other"
	if n := m.Name(); !strings.HasPrefix(n, "farm-node-") || n == mgr("linux", &rec{}).Name() {
		t.Fatalf("name %q", n)
	}
}

func TestInstallLinuxWritesUnitAndEnables(t *testing.T) {
	r := &rec{}
	m := mgrIn(t, "linux", r)
	if err := m.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, _ := m.UnitPath()
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(r.calls, "\n")
	if !strings.Contains(got, "systemctl --user daemon-reload") || !strings.Contains(got, "systemctl --user enable --now farm-node.service") {
		t.Fatalf("calls:\n%s", got)
	}
	if !m.Installed() {
		t.Fatal("must be installed")
	}
	if err := m.Uninstall(context.Background()); err != nil || m.Installed() {
		t.Fatalf("uninstall: %v installed=%v", err, m.Installed())
	}
}

func TestInstallDarwinUsesLaunchctl(t *testing.T) {
	r := &rec{}
	m := mgrIn(t, "darwin", r)
	if err := m.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(r.calls, "\n")
	if !strings.Contains(got, "launchctl bootstrap gui/501 ") || !strings.Contains(got, "launchctl kickstart -k gui/501/dev.agent-farm.farm-node") {
		t.Fatalf("calls:\n%s", got)
	}
}

func TestStartRequiresInstalledService(t *testing.T) {
	m := mgrIn(t, "linux", &rec{})
	if err := m.Start(context.Background()); err != ErrNotInstalled {
		t.Fatalf("err %v", err)
	}
}

func TestStatus(t *testing.T) {
	r := &rec{out: map[string]string{"systemctl --user is-active": "active"}}
	m := mgrIn(t, "linux", r)
	m.Install(context.Background())
	inst, run, _ := m.Status(context.Background())
	if !inst || !run {
		t.Fatalf("installed=%v running=%v", inst, run)
	}
}

// lingerExec is a loginctl that remembers whether lingering is on.
type lingerExec struct {
	on, refuse bool
	calls      []string
}

func (l *lingerExec) Run(ctx context.Context, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	l.calls = append(l.calls, c)
	switch {
	case c == "loginctl show-user anna --property=Linger":
		if l.on {
			return "Linger=yes", nil
		}
		return "Linger=no", nil
	case c == "loginctl --no-ask-password enable-linger anna" && !l.refuse:
		l.on = true
		return "", nil
	}
	return "Access denied", os.ErrPermission
}

func TestEnableLinger(t *testing.T) {
	ctx := context.Background()
	run := func(goos string, l *lingerExec) string {
		m := mgr(goos, &rec{})
		m.Exec = l
		return m.EnableLinger(ctx, "anna")
	}
	off := &lingerExec{}
	if h := run("linux", off); h != "" || !off.on {
		t.Fatalf("must turn lingering on: hint %q on=%v", h, off.on)
	}
	if h := run("linux", &lingerExec{refuse: true}); !strings.Contains(h, "sudo loginctl enable-linger anna") {
		t.Fatalf("a refusal must say what to run: %q", h)
	}
	on := &lingerExec{on: true}
	if h := run("linux", on); h != "" || len(on.calls) != 1 {
		t.Fatalf("already on: hint %q calls %v", h, on.calls)
	}
	mac := &lingerExec{}
	if h := run("darwin", mac); h != "" || len(mac.calls) != 0 {
		t.Fatalf("macOS has no lingering: hint %q calls %v", h, mac.calls)
	}
}

func TestLingerUnknownWhenLoginctlFails(t *testing.T) {
	m := mgr("linux", &rec{fail: map[string]bool{"loginctl": true}})
	if on, known := m.Linger(context.Background(), "anna"); on || known {
		t.Fatalf("on=%v known=%v", on, known)
	}
}

func TestUnsupportedOS(t *testing.T) {
	m := mgr("windows", &rec{})
	if _, err := m.UnitPath(); err != ErrUnsupported {
		t.Fatal(err)
	}
}
