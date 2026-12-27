package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The lines install.sh adds to shell startup files so that `farm-node` is found.
// Keep them in step with internal/api/install.sh.
const (
	installerPathLine = `export PATH="$HOME/.local/bin:$PATH" # added by the farm-node installer`
	installerFishLine = `set -gx PATH "$HOME/.local/bin" $PATH # added by the farm-node installer`
)

func isInstallerLine(s string) bool { return s == installerPathLine || s == installerFishLine }

func (a *app) fishPathFile() string {
	dir := a.env.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(a.env.UserHome, ".config")
	}
	return filepath.Join(dir, "fish", "conf.d", "farm-node.fish")
}

// filesWithInstallerLine returns the startup files that hold a line of ours.
// All candidates are checked: the login shell may have changed since install.
func (a *app) filesWithInstallerLine() []string {
	if a.env.UserHome == "" {
		return nil
	}
	var candidates []string
	for _, n := range []string{".zshrc", ".bashrc", ".bash_profile", ".bash_login", ".profile"} {
		candidates = append(candidates, filepath.Join(a.env.UserHome, n))
	}
	if z := a.env.Getenv("ZDOTDIR"); z != "" && filepath.Clean(z) != filepath.Clean(a.env.UserHome) {
		candidates = append(candidates, filepath.Join(z, ".zshrc"))
	}
	candidates = append(candidates, a.fishPathFile())
	var found []string
	for _, f := range candidates {
		if b, err := os.ReadFile(f); err == nil && slices.ContainsFunc(strings.Split(string(b), "\n"), isInstallerLine) {
			found = append(found, f)
		}
	}
	return found
}

// sharedBinEmpty says whether ~/.local/bin holds nothing any more. Other tools
// install there too, and they need the PATH line as much as farm-node did.
func (a *app) sharedBinEmpty() bool {
	entries, err := os.ReadDir(filepath.Join(a.env.UserHome, ".local", "bin"))
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	return err == nil && len(entries) == 0
}

// removeInstallerLine drops our lines from file and leaves the rest byte for
// byte. It writes next to the real file and renames, so a symlinked dotfile
// stays a symlink and a failure cannot leave it half written.
func removeInstallerLine(file string) error {
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(real)
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(strings.Split(string(b), "\n"), isInstallerLine)
	out := strings.Join(kept, "\n")
	// the fish file is ours alone: do not leave an empty one behind
	if filepath.Base(file) == "farm-node.fish" && strings.TrimSpace(out) == "" {
		return os.Remove(file)
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), ".farm-node-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // does nothing after the rename
	_, werr := tmp.WriteString(out)
	if err := errors.Join(werr, tmp.Chmod(st.Mode().Perm()), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), real)
}

// cleanPath is the last part of uninstall: take the PATH line back out.
func (a *app) cleanPath(files []string) {
	if len(files) == 0 {
		return
	}
	if !a.sharedBinEmpty() {
		a.printf("Kept the PATH line in %s: ~/.local/bin holds other programs.\n", strings.Join(files, ", "))
		return
	}
	for _, f := range files {
		if err := removeInstallerLine(f); err != nil {
			a.printf("Could not edit %s: %v. Delete the line ending in \"added by the farm-node installer\" yourself.\n", f, err)
			continue
		}
		a.printf("Removed the PATH line from %s\n", f)
	}
}
