// Package service installs farm-node as a background service: a systemd
// user unit on Linux, a LaunchAgent on macOS (spec 7.6). Both store the
// current PATH so `docker` is found.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Executor runs external commands (systemctl, launchctl); tests fake it.
type Executor interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// OSExec runs real commands.
type OSExec struct{}

// Run implements Executor and returns combined output.
func (OSExec) Run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Manager manages the service of one worker home.
type Manager struct {
	GOOS        string
	UserHome    string // the user's home directory ($HOME)
	WorkerHome  string // ~/.farm-node or FARM_NODE_HOME
	Exe         string // absolute path of farm-node
	Path        string // PATH to store
	UID         int
	Exec        Executor
	DefaultHome string // the default worker home, to keep the plain name
}

// ErrUnsupported is returned on systems without a supported service manager.
var ErrUnsupported = errors.New("background services are supported on Linux (systemd) and macOS (launchd) only")

// Name is the service name: farm-node, or farm-node-<id> for a custom home so
// several workers can live on one machine.
func (m Manager) Name() string {
	if m.WorkerHome == "" || m.WorkerHome == m.DefaultHome {
		return "farm-node"
	}
	sum := sha256.Sum256([]byte(m.WorkerHome))
	return "farm-node-" + hex.EncodeToString(sum[:4])
}

// Label is the launchd label.
func (m Manager) Label() string { return "dev.agent-farm." + m.Name() }

// UnitPath is where the unit or plist lives.
func (m Manager) UnitPath() (string, error) {
	switch m.GOOS {
	case "linux":
		return filepath.Join(m.UserHome, ".config", "systemd", "user", m.Name()+".service"), nil
	case "darwin":
		return filepath.Join(m.UserHome, "Library", "LaunchAgents", m.Label()+".plist"), nil
	}
	return "", ErrUnsupported
}

func (m Manager) args() []string { return []string{"--home", m.WorkerHome, "run"} }

// Content returns the unit or plist text.
func (m Manager) Content() (string, error) {
	switch m.GOOS {
	case "linux":
		return m.systemdUnit(), nil
	case "darwin":
		return m.plist(), nil
	}
	return "", ErrUnsupported
}

func systemdQuote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s)
	return `"` + s + `"`
}

func (m Manager) systemdUnit() string {
	var exec strings.Builder
	exec.WriteString(systemdQuote(m.Exe))
	for _, a := range m.args() {
		exec.WriteString(" " + systemdQuote(a))
	}
	return fmt.Sprintf(`[Unit]
Description=Agent Farm worker (farm-node)

[Service]
Type=simple
ExecStart=%s
Environment=%s
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`, exec.String(), systemdQuote("PATH="+m.Path))
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func (m Manager) plist() string {
	var args strings.Builder
	for _, a := range append([]string{m.Exe}, m.args()...) {
		args.WriteString("\t\t<string>" + xmlEscape(a) + "</string>\n")
	}
	logFile := filepath.Join(m.WorkerHome, "logs", "launchd.log")
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
%s	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>%s</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, xmlEscape(m.Label()), args.String(), xmlEscape(m.Path), xmlEscape(logFile), xmlEscape(logFile))
}

func (m Manager) domain() string { return fmt.Sprintf("gui/%d", m.UID) }
func (m Manager) target() string { return m.domain() + "/" + m.Label() }

// Commands returns what Install would run, for --print.
func (m Manager) Commands() []string {
	switch m.GOOS {
	case "linux":
		return []string{"systemctl --user daemon-reload", "systemctl --user enable --now " + m.Name() + ".service"}
	case "darwin":
		p, _ := m.UnitPath()
		return []string{"launchctl bootstrap " + m.domain() + " " + p, "launchctl kickstart -k " + m.target()}
	}
	return nil
}

// Installed reports whether the unit file exists.
func (m Manager) Installed() bool {
	p, err := m.UnitPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func (m Manager) run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := m.Exec.Run(ctx, name, args...)
	if err != nil {
		return out, fmt.Errorf("%s %s failed: %s", name, strings.Join(args, " "), firstNonEmpty(out, err.Error()))
	}
	return out, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Install writes the unit and starts it. Safe to run again.
func (m Manager) Install(ctx context.Context) error {
	p, err := m.UnitPath()
	if err != nil {
		return err
	}
	content, _ := m.Content()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(m.WorkerHome, "logs"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return err
	}
	switch m.GOOS {
	case "linux":
		if _, err := m.run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
		_, err = m.run(ctx, "systemctl", "--user", "enable", "--now", m.Name()+".service")
		if err == nil {
			_, err = m.run(ctx, "systemctl", "--user", "restart", m.Name()+".service")
		}
		return err
	case "darwin":
		_, _ = m.Exec.Run(ctx, "launchctl", "bootout", m.target()) // unload an older copy; may not be loaded
		if _, err := m.run(ctx, "launchctl", "bootstrap", m.domain(), p); err != nil {
			return err
		}
		_, err = m.run(ctx, "launchctl", "kickstart", "-k", m.target())
		return err
	}
	return ErrUnsupported
}

// Uninstall stops and removes the unit.
func (m Manager) Uninstall(ctx context.Context) error {
	p, err := m.UnitPath()
	if err != nil {
		return err
	}
	switch m.GOOS {
	case "linux":
		_, _ = m.Exec.Run(ctx, "systemctl", "--user", "disable", "--now", m.Name()+".service")
	case "darwin":
		_, _ = m.Exec.Run(ctx, "launchctl", "bootout", m.target())
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if m.GOOS == "linux" {
		_, _ = m.Exec.Run(ctx, "systemctl", "--user", "daemon-reload")
	}
	return nil
}

// ErrNotInstalled is returned by Start/Stop when there is no service.
var ErrNotInstalled = errors.New("the background service is not installed")

// Start starts an installed service.
func (m Manager) Start(ctx context.Context) error {
	if !m.Installed() {
		return ErrNotInstalled
	}
	switch m.GOOS {
	case "linux":
		_, err := m.run(ctx, "systemctl", "--user", "start", m.Name()+".service")
		return err
	case "darwin":
		p, _ := m.UnitPath()
		if _, err := m.Exec.Run(ctx, "launchctl", "print", m.target()); err != nil {
			if _, err := m.run(ctx, "launchctl", "bootstrap", m.domain(), p); err != nil {
				return err
			}
		}
		_, err := m.run(ctx, "launchctl", "kickstart", m.target())
		return err
	}
	return ErrUnsupported
}

// Restart restarts an installed service.
func (m Manager) Restart(ctx context.Context) error {
	if !m.Installed() {
		return ErrNotInstalled
	}
	switch m.GOOS {
	case "linux":
		_, err := m.run(ctx, "systemctl", "--user", "restart", m.Name()+".service")
		return err
	case "darwin":
		if err := m.Start(ctx); err != nil {
			return err
		}
		_, err := m.run(ctx, "launchctl", "kickstart", "-k", m.target())
		return err
	}
	return ErrUnsupported
}

// Stop stops the service (it stays installed).
func (m Manager) Stop(ctx context.Context) error {
	if !m.Installed() {
		return ErrNotInstalled
	}
	switch m.GOOS {
	case "linux":
		_, err := m.run(ctx, "systemctl", "--user", "stop", m.Name()+".service")
		return err
	case "darwin":
		// KeepAlive would restart a killed process; bootout unloads it.
		_, err := m.run(ctx, "launchctl", "bootout", m.target())
		return err
	}
	return ErrUnsupported
}

// Status reports whether the service is installed and running.
func (m Manager) Status(ctx context.Context) (installed, running bool, detail string) {
	installed = m.Installed()
	if !installed {
		return false, false, "not installed"
	}
	switch m.GOOS {
	case "linux":
		out, _ := m.Exec.Run(ctx, "systemctl", "--user", "is-active", m.Name()+".service")
		out = strings.TrimSpace(out)
		return true, out == "active", out
	case "darwin":
		out, err := m.Exec.Run(ctx, "launchctl", "print", m.target())
		if err != nil {
			return true, false, "not loaded"
		}
		running = strings.Contains(out, "state = running")
		if running {
			return true, true, "running"
		}
		return true, false, "loaded, not running"
	}
	return true, false, "unknown"
}

// Linger reports whether systemd keeps the user's services running while the
// user is signed out. Without it a user unit starts at the first sign-in (SSH
// included) and stops at the last sign-out. known is false when the system does
// not say.
func (m Manager) Linger(ctx context.Context, user string) (on, known bool) {
	if m.GOOS != "linux" || user == "" {
		return false, false
	}
	out, err := m.Exec.Run(ctx, "loginctl", "show-user", user, "--property=Linger")
	if err != nil {
		return false, false
	}
	return strings.Contains(out, "Linger=yes"), strings.Contains(out, "Linger=")
}

// EnableLinger turns lingering on when it is off. It never asks for a password:
// many systems let a user do this for their own account. It returns "" when
// lingering is on (or does not apply), else what the user must run.
func (m Manager) EnableLinger(ctx context.Context, user string) string {
	if m.GOOS != "linux" || user == "" {
		return ""
	}
	if on, _ := m.Linger(ctx, user); on {
		return ""
	}
	_, _ = m.Exec.Run(ctx, "loginctl", "--no-ask-password", "enable-linger", user)
	if on, _ := m.Linger(ctx, user); on {
		return ""
	}
	return "The worker stops when you sign out of this machine, and does not start after a restart until you sign in. To keep it running, run once: " + LingerCommand(user)
}

// LingerCommand is the command that turns lingering on with administrator rights.
func LingerCommand(user string) string { return "sudo loginctl enable-linger " + user }
