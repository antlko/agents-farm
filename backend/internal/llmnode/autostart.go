package llmnode

import (
	"errors"
	"os"
	"path/filepath"
)

// ShortcutName is the file in the Windows Startup folder that starts the node
// minimized at sign-in. install-llm.ps1 makes it; this program only removes it. It
// starts no other program: an unsigned exe that runs PowerShell to put itself into
// the Startup folder looks like malware to an antivirus.
const ShortcutName = "Agent Farm LLM node.lnk"

// LegacyShortcutName is what the first installer script called its shortcut.
const LegacyShortcutName = "Farm LLM.lnk"

// StartupFolder is the current user's Startup folder ("" when it cannot be known).
// install-llm.ps1 builds the same path.
func StartupFolder(getenv func(string) string) string {
	appData := getenv("APPDATA")
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
}

// RemoveShortcuts deletes the shortcut and the one of the first installer from the
// Startup folder (a missing one is fine).
func RemoveShortcuts(startup string) error {
	for _, name := range []string{ShortcutName, LegacyShortcutName} {
		if err := os.Remove(filepath.Join(startup, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
