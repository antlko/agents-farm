package llmnode

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ShortcutName is the file in the Windows Startup folder. Opening it starts the
// node minimized at sign-in; no admin and no service.
const ShortcutName = "Agent Farm LLM node.lnk"

// LegacyShortcutName is what the first installer script called its shortcut.
const LegacyShortcutName = "Farm LLM.lnk"

// shortcutScript makes the shortcut. Every value comes from the environment, so
// no path is ever put into the script text.
const shortcutScript = `$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:FARM_LLM_LNK)
$s.TargetPath = $env:FARM_LLM_EXE
$s.Arguments = $env:FARM_LLM_ARGS
$s.WorkingDirectory = Split-Path -Parent $env:FARM_LLM_EXE
$s.WindowStyle = 7
$s.Description = 'Agent Farm LLM node'
$s.Save()`

// startScript opens the shortcut (minimized) or the program itself.
const startScript = `if (Test-Path -LiteralPath $env:FARM_LLM_LNK) { Start-Process -FilePath $env:FARM_LLM_LNK } else { Start-Process -FilePath $env:FARM_LLM_EXE -ArgumentList $env:FARM_LLM_ARGS -WindowStyle Minimized }`

// RunArgs is the command line of the shortcut: "run", and --home when the data
// folder is not the default (quoted, as one string).
func RunArgs(home string, defaultHome bool) string {
	if defaultHome {
		return "run"
	}
	return `run --home "` + home + `"`
}

// StartupFolder is the current user's Startup folder ("" when it cannot be known).
func StartupFolder(getenv func(string) string) string {
	appData := getenv("APPDATA")
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
}

var errNotWindows = errors.New("the Startup shortcut is only made on Windows")

func powershell(script string, env map[string]string) error {
	if runtime.GOOS != "windows" {
		return errNotWindows
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errors.New(clean(strings.TrimSpace(string(out)+" "+err.Error()), 300))
	}
	return nil
}

// InstallShortcut creates the Startup shortcut for exe.
func InstallShortcut(lnk, exe, args string) error {
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	return powershell(shortcutScript, map[string]string{"FARM_LLM_LNK": lnk, "FARM_LLM_EXE": exe, "FARM_LLM_ARGS": args})
}

// StartNow starts the node minimized and detached from this console.
func StartNow(lnk, exe, args string) error {
	return powershell(startScript, map[string]string{"FARM_LLM_LNK": lnk, "FARM_LLM_EXE": exe, "FARM_LLM_ARGS": args})
}

// RemoveShortcut deletes the Startup shortcut (a missing one is fine).
func RemoveShortcut(lnk string) error {
	if err := os.Remove(lnk); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
